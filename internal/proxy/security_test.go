package proxy

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestApprovalCSRFExpiryAndRejection(t *testing.T) {
	a := New("https://proxy.example", random(), NewMemory(), &fakeMail{})
	ac, token, browser := provision(t, a)
	res, e := a.mutate(t.Context(), ac, keyOf(token), "send_email", MailArgs{To: []string{"x@example.com"}})
	if e != nil {
		t.Fatal(e)
	}
	id := res.(map[string]any)["id"].(string)
	h := a.Handler()
	r := httptest.NewRequest("POST", "https://proxy.example/proposals/"+id, strings.NewReader("decision=approve"))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.AddCookie(&http.Cookie{Name: "browser", Value: browser})
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatal("CSRF missing accepted")
	}
	get := httptest.NewRequest("GET", r.URL.String(), nil)
	get.AddCookie(&http.Cookie{Name: "browser", Value: browser})
	w = httptest.NewRecorder()
	h.ServeHTTP(w, get)
	csrf := w.Result().Cookies()[0]
	form := url.Values{"decision": {"reject"}, "csrf": {csrf.Value}}
	r = httptest.NewRequest("POST", r.URL.String(), strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.AddCookie(&http.Cookie{Name: "browser", Value: browser})
	r.AddCookie(csrf)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatal(w.Code)
	}
	v, e := a.proposal(t.Context(), ac.ID, keyOf(token), id, false)
	if e != nil || v.(map[string]any)["status"] != "rejected" {
		t.Fatal("rejection not recorded")
	}
	a.Store.Update(context.Background(), func(s *State) error {
		p := s.Proposals[id]
		p.Status = "pending"
		p.Expires = time.Now().Add(-time.Second)
		s.Proposals[id] = p
		return nil
	})
	if _, e = a.proposal(t.Context(), ac.ID, keyOf(token), id, true); e == nil {
		t.Fatal("expired proposal withdrawn")
	}
}
func TestMCPRequiresBearerScheme(t *testing.T) {
	a := New("https://proxy.example", random(), NewMemory(), &fakeMail{})
	_, token, _ := provision(t, a)
	r := httptest.NewRequest("GET", "https://proxy.example/mcp", nil)
	r.Header.Set("Authorization", token)
	w := httptest.NewRecorder()
	a.Handler().ServeHTTP(w, r)
	if w.Code != 401 {
		t.Fatal("accepted non-Bearer authorization", w.Code)
	}
}
func TestDraftRequiresDestinationBeforeProposal(t *testing.T) {
	a := New("https://proxy.example", random(), NewMemory(), &fakeMail{})
	ac, token, _ := provision(t, a)
	if _, e := a.mutate(t.Context(), ac, keyOf(token), "save_draft", MailArgs{To: []string{"x@example.com"}}); e == nil {
		t.Fatal("queued unusable draft")
	}
}
