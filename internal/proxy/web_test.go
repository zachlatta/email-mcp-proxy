package proxy

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

type fakeMail struct {
	Calls int
	Last  MailArgs
}

func (f *fakeMail) Verify(context.Context, Credentials) error { return nil }
func (f *fakeMail) Run(_ context.Context, _ Credentials, _ string, a MailArgs) (any, error) {
	f.Calls++
	f.Last = a
	return map[string]string{"status": "sent"}, nil
}
func TestOAuthPKCEAndRefreshRotation(t *testing.T) {
	a := New("https://proxy.example", random(), NewMemory(), &fakeMail{})
	h := a.Handler()
	req := httptest.NewRequest("POST", "https://proxy.example/register", strings.NewReader(`{"redirect_uris":["https://client.example/callback"],"client_name":"Example"}`))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != 201 {
		t.Fatal(w.Code, w.Body.String())
	}
	var client map[string]any
	json.Unmarshal(w.Body.Bytes(), &client)
	verifier := random() + random()
	q := url.Values{"client_id": {client["client_id"].(string)}, "redirect_uri": {"https://client.example/callback"}, "response_type": {"code"}, "code_challenge_method": {"S256"}, "code_challenge": {hash(verifier)}, "resource": {"https://proxy.example/mcp"}, "state": {"abc"}}
	u := "https://proxy.example/authorize?" + q.Encode()
	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", u, nil))
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	if !strings.Contains(w.Header().Get("Content-Security-Policy"), "https://client.example") {
		t.Fatal("CSP would block the OAuth form redirect")
	}
	var csrf *http.Cookie
	for _, c := range w.Result().Cookies() {
		if c.Name == "csrf" {
			csrf = c
		}
	}
	if csrf == nil {
		t.Fatal("no csrf cookie")
	}
	form := url.Values{"csrf": {csrf.Value}, "provider": {"yahoo"}, "username": {"user@example.com"}, "password": {"app-password"}, "approval": {"on"}}
	post := httptest.NewRequest("POST", u, strings.NewReader(form.Encode()))
	post.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	post.AddCookie(csrf)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, post)
	if w.Code != 303 {
		t.Fatal(w.Code, w.Body.String())
	}
	redirect, _ := url.Parse(w.Header().Get("Location"))
	code := redirect.Query().Get("code")
	if code == "" {
		t.Fatal("no code")
	}
	exchange := func(v url.Values) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "https://proxy.example/token", strings.NewReader(v.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	values := url.Values{"grant_type": {"authorization_code"}, "code": {code}, "client_id": {q.Get("client_id")}, "redirect_uri": {q.Get("redirect_uri")}, "code_verifier": {"wrong"}}
	if exchange(values).Code != 400 {
		t.Fatal("bad PKCE accepted")
	}
	values.Set("code_verifier", verifier)
	w = exchange(values)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	var tokens map[string]any
	json.Unmarshal(w.Body.Bytes(), &tokens)
	if exchange(values).Code != 400 {
		t.Fatal("code replay accepted")
	}
	refresh := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {tokens["refresh_token"].(string)}, "client_id": {q.Get("client_id")}}
	rotated := exchange(refresh)
	if rotated.Code != 200 || exchange(refresh).Code != 400 {
		t.Fatal("refresh not rotated")
	}
	var next map[string]any
	json.Unmarshal(rotated.Body.Bytes(), &next)
	refresh.Set("refresh_token", next["refresh_token"].(string))
	if exchange(refresh).Code != 400 {
		t.Fatal("refresh replay did not revoke the token family")
	}
}
