package proxy

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func provision(t *testing.T, a *App) (Account, string, string) {
	t.Helper()
	key, id := random(), random()
	blob, _ := seal(a.Key, key, id, []byte(`{"Username":"me@example.com","Password":"secret"}`))
	ac := Account{id, blob, true}
	token, browser := capability(key), capability(key)
	e := a.Store.Update(context.Background(), func(s *State) error {
		s.Accounts[id] = ac
		s.Grants[hash(token)] = Grant{Account: id, Kind: "access", Expires: time.Now().Add(time.Hour)}
		s.Grants[hash(browser)] = Grant{Account: id, Kind: "browser", Expires: time.Now().Add(time.Hour)}
		return nil
	})
	if e != nil {
		t.Fatal(e)
	}
	return ac, token, browser
}
func TestProposalBrowserEditsAndNoReplay(t *testing.T) {
	f := &fakeMail{}
	a := New("https://proxy.example", random(), NewMemory(), f)
	ac, token, browser := provision(t, a)
	res, e := a.mutate(context.Background(), ac, keyOf(token), "send_email", MailArgs{To: []string{"original@example.com"}, Subject: "Old", Body: "Old body"})
	if e != nil || f.Calls != 0 {
		t.Fatal(e, "mail sent before review")
	}
	b, _ := json.Marshal(res)
	var info map[string]any
	json.Unmarshal(b, &info)
	id := info["id"].(string)
	h := a.Handler()
	get := httptest.NewRequest("GET", "https://proxy.example/proposals/"+id, nil)
	get.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, get)
	if w.Code != 401 {
		t.Fatal("agent could review")
	}
	get.Header.Del("Authorization")
	get.AddCookie(&http.Cookie{Name: "browser", Value: browser})
	w = httptest.NewRecorder()
	h.ServeHTTP(w, get)
	var csrf *http.Cookie
	for _, c := range w.Result().Cookies() {
		if c.Name == "csrf" {
			csrf = c
		}
	}
	if csrf == nil {
		t.Fatal("no csrf")
	}
	form := url.Values{"csrf": {csrf.Value}, "decision": {"approve"}, "to": {"edited@example.com"}, "subject": {"Edited"}, "body": {"Edited body"}}
	post := func() *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", get.URL.String(), strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.AddCookie(&http.Cookie{Name: "browser", Value: browser})
		r.AddCookie(csrf)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	if w = post(); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	if f.Calls != 1 || f.Last.Subject != "Edited" || !strings.Contains(f.Last.To[0], "edited@example.com") {
		t.Fatal("edit was not applied")
	}
	post()
	if f.Calls != 1 {
		t.Fatal("duplicate execution")
	}
	other, _, _ := provision(t, a)
	if _, e = a.proposal(context.Background(), other.ID, keyOf(token), id, false); e == nil {
		t.Fatal("cross-account read")
	}
}

func TestUnreadProposalShowsFalse(t *testing.T) {
	a := New("https://proxy.example", random(), NewMemory(), &fakeMail{})
	ac, token, _ := provision(t, a)
	v, e := a.mutate(t.Context(), ac, keyOf(token), "mark_read", MailArgs{UID: 1, UIDValidity: 1, Enabled: false})
	if e != nil {
		t.Fatal(e)
	}
	p, e := a.proposal(t.Context(), ac.ID, keyOf(token), v.(map[string]any)["id"].(string), false)
	if e != nil {
		t.Fatal(e)
	}
	b, _ := json.Marshal(p)
	if !strings.Contains(string(b), `"enabled":false`) {
		t.Fatal("reviewer cannot distinguish mark unread", string(b))
	}
}
