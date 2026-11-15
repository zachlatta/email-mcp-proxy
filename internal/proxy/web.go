package proxy

import (
	"context"
	"encoding/json"
	"errors"
	"html/template"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

type App struct {
	Base, Key string
	Store     Store
	Mail      Mailer
	mu        sync.Mutex
	rates     map[string][]time.Time
}

func New(base, key string, s Store, m Mailer) *App {
	return &App{Base: strings.TrimRight(base, "/"), Key: key, Store: s, Mail: m, rates: map[string][]time.Time{}}
}
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func fail(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
func (a *App) limited(r *http.Request) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	now := time.Now()
	v := a.rates[host]
	fresh := v[:0]
	for _, t := range v {
		if now.Sub(t) < time.Minute {
			fresh = append(fresh, t)
		}
	}
	if len(fresh) >= 20 {
		return true
	}
	if len(a.rates) > 10000 {
		for k, v := range a.rates {
			if len(v) == 0 || now.Sub(v[len(v)-1]) > time.Minute {
				delete(a.rates, k)
			}
		}
	}
	a.rates[host] = append(fresh, now)
	return false
}
func (a *App) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		e := a.Store.Update(r.Context(), func(*State) error { return nil })
		if e != nil {
			fail(w, 503, "storage unavailable")
			return
		}
		writeJSON(w, 200, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("GET /.well-known/oauth-authorization-server", a.metadata)
	mux.HandleFunc("GET /.well-known/oauth-protected-resource", a.resource)
	mux.HandleFunc("GET /.well-known/oauth-protected-resource/mcp", a.resource)
	mux.HandleFunc("POST /register", a.register)
	mux.HandleFunc("/authorize", a.authorize)
	mux.HandleFunc("POST /token", a.token)
	mux.HandleFunc("POST /revoke", a.revoke)
	mux.HandleFunc("/proposals/{id}", a.review)
	mux.HandleFunc("/settings", a.settings)
	mux.Handle("/mcp", a.mcpHandler())
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		a.page(w, "Email MCP Proxy", template.HTML(`<p>Connect your remote MCP client to <code>`+template.HTMLEscapeString(a.Base)+`/mcp</code>. Your client starts the secure connect flow.</p><p><a href="/settings">Account settings</a></p>`))
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
		if strings.HasPrefix(a.Base, "https:") {
			w.Header().Set("Strict-Transport-Security", "max-age=31536000")
		}
		r.Body = http.MaxBytesReader(w, r.Body, 10*1024*1024)
		mux.ServeHTTP(w, r)
	})
}
func (a *App) metadata(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, map[string]any{"issuer": a.Base, "authorization_endpoint": a.Base + "/authorize", "token_endpoint": a.Base + "/token", "registration_endpoint": a.Base + "/register", "revocation_endpoint": a.Base + "/revoke", "response_types_supported": []string{"code"}, "grant_types_supported": []string{"authorization_code", "refresh_token"}, "code_challenge_methods_supported": []string{"S256"}, "token_endpoint_auth_methods_supported": []string{"none"}, "scopes_supported": []string{"email"}})
}
func (a *App) resource(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, map[string]any{"resource": a.Base + "/mcp", "authorization_servers": []string{a.Base}, "scopes_supported": []string{"email"}, "bearer_methods_supported": []string{"header"}})
}
func validRedirect(s string) bool {
	u, e := url.Parse(s)
	return e == nil && u.Host != "" && !strings.ContainsAny(u.Host, ";'\"\\") && u.User == nil && u.Fragment == "" && (u.Scheme == "https" || (u.Scheme == "http" && (u.Hostname() == "127.0.0.1" || u.Hostname() == "::1" || u.Hostname() == "localhost")))
}
func (a *App) register(w http.ResponseWriter, r *http.Request) {
	if a.limited(r) {
		fail(w, 429, "rate_limited")
		return
	}
	var c Client
	if json.NewDecoder(r.Body).Decode(&c) != nil || len(c.Redirects) == 0 || len(c.Redirects) > 10 || len(c.Name) > 100 {
		fail(w, 400, "invalid_client_metadata")
		return
	}
	for _, s := range c.Redirects {
		if !validRedirect(s) {
			fail(w, 400, "invalid_redirect_uri")
			return
		}
	}
	id := random()
	e := a.Store.Update(r.Context(), func(s *State) error {
		if len(s.Clients) >= 10000 {
			return errors.New("registration capacity")
		}
		s.Clients[id] = c
		return nil
	})
	if e != nil {
		fail(w, 503, "registration_unavailable")
		return
	}
	writeJSON(w, 201, map[string]any{"client_id": id, "client_name": c.Name, "redirect_uris": c.Redirects, "token_endpoint_auth_method": "none", "grant_types": []string{"authorization_code", "refresh_token"}, "response_types": []string{"code"}})
}
func (a *App) cookie(w http.ResponseWriter, name, value string, seconds int) {
	http.SetCookie(w, &http.Cookie{Name: name, Value: value, Path: "/", Secure: strings.HasPrefix(a.Base, "https:"), HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: seconds})
}
func (a *App) csrf(w http.ResponseWriter, r *http.Request) string {
	c, e := r.Cookie("csrf")
	if e == nil && len(c.Value) == 43 {
		return c.Value
	}
	v := random()
	a.cookie(w, "csrf", v, 3600)
	return v
}
func (a *App) checkCSRF(r *http.Request) bool {
	c, e := r.Cookie("csrf")
	return e == nil && c.Value != "" && c.Value == r.FormValue("csrf") && (r.Header.Get("Origin") == "" || r.Header.Get("Origin") == a.Base)
}
func (a *App) authorize(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" && r.Method != "POST" {
		fail(w, 405, "method_not_allowed")
		return
	}
	q := r.URL.Query()
	var c Client
	e := a.Store.Update(r.Context(), func(s *State) error {
		var ok bool
		c, ok = s.Clients[q.Get("client_id")]
		if !ok {
			return errors.New("unknown client")
		}
		return nil
	})
	good := false
	for _, u := range c.Redirects {
		if u == q.Get("redirect_uri") {
			good = true
		}
	}
	challenge, ce := enc.DecodeString(q.Get("code_challenge"))
	if e != nil || !good || q.Get("response_type") != "code" || q.Get("code_challenge_method") != "S256" || ce != nil || len(challenge) != 32 || (q.Get("resource") != "" && q.Get("resource") != a.Base+"/mcp") || (q.Get("scope") != "" && q.Get("scope") != "email") {
		fail(w, 400, "invalid_authorization_request")
		return
	}
	redirect, _ := url.Parse(q.Get("redirect_uri"))
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self' "+redirect.Scheme+"://"+redirect.Host+"; frame-ancestors 'none'; base-uri 'none'")
	if r.Method == "GET" {
		a.connectPage(w, r, c.Name, "")
		return
	}
	if !a.checkCSRF(r) {
		fail(w, 403, "invalid_csrf")
		return
	}
	if a.limited(r) {
		fail(w, 429, "rate_limited")
		return
	}
	var creds Credentials
	preset := false
	for _, p := range Providers {
		if p.ID == r.FormValue("provider") {
			if p.Disabled {
				a.connectPage(w, r, c.Name, p.Instructions)
				return
			}
			creds = Credentials{Username: strings.TrimSpace(r.FormValue("username")), Password: r.FormValue("password"), IMAP: p.IMAP, SMTP: p.SMTP}
			preset = true
			if p.ID == "custom" {
				creds.IMAP = r.FormValue("imap")
				creds.SMTP = r.FormValue("smtp")
			}
		}
	}
	if !preset || creds.Username == "" || creds.Password == "" {
		a.connectPage(w, r, c.Name, "Choose a provider and enter your full email address and app password.")
		return
	}
	for _, addr := range []string{creds.IMAP, creds.SMTP} {
		_, port, err := net.SplitHostPort(addr)
		if err != nil || (port != "993" && port != "465" && port != "587") {
			a.connectPage(w, r, c.Name, "Use IMAP host:993 and SMTP host:465 or host:587.")
			return
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 40*time.Second)
	defer cancel()
	if e = a.Mail.Verify(ctx, creds); e != nil {
		a.connectPage(w, r, c.Name, "Could not verify both mail logins. Check the app password, provider access settings, host names and ports. No account was connected.")
		return
	}
	key, id := random(), random()
	b, _ := json.Marshal(creds)
	blob, _ := seal(a.Key, key, id, b)
	code, browser := capability(key), capability(key)
	e = a.Store.Update(r.Context(), func(s *State) error {
		s.Accounts[id] = Account{id, blob, r.FormValue("approval") == "on"}
		s.Grants[hash(code)] = Grant{Account: id, Client: q.Get("client_id"), Redirect: q.Get("redirect_uri"), Challenge: q.Get("code_challenge"), Kind: "code", Expires: time.Now().Add(5 * time.Minute)}
		s.Grants[hash(browser)] = Grant{Account: id, Kind: "browser", Expires: time.Now().Add(30 * 24 * time.Hour)}
		return nil
	})
	if e != nil {
		fail(w, 503, "storage_unavailable")
		return
	}
	a.cookie(w, "browser", browser, 30*24*3600)
	u, _ := url.Parse(q.Get("redirect_uri"))
	v := u.Query()
	v.Set("code", code)
	if q.Has("state") {
		v.Set("state", q.Get("state"))
	}
	u.RawQuery = v.Encode()
	http.Redirect(w, r, u.String(), 303)
}
func (a *App) token(w http.ResponseWriter, r *http.Request) {
	if a.limited(r) {
		fail(w, 429, "rate_limited")
		return
	}
	if r.ParseForm() != nil {
		fail(w, 400, "invalid_request")
		return
	}
	kind, raw := "code", r.Form.Get("code")
	switch r.Form.Get("grant_type") {
	case "authorization_code":
	case "refresh_token":
		kind = "refresh"
		raw = r.Form.Get("refresh_token")
	default:
		fail(w, 400, "unsupported_grant_type")
		return
	}
	key := keyOf(raw)
	access, refresh := capability(key), capability(key)
	replayed := false
	e := a.Store.Update(r.Context(), func(s *State) error {
		g, ok := s.Grants[hash(raw)]
		if ok && kind == "refresh" && g.Kind == "used_refresh" && g.Client == r.Form.Get("client_id") && time.Now().Before(g.Expires) {
			replayed = true
			for k, v := range s.Grants {
				if v.Account == g.Account && v.Client == g.Client {
					delete(s.Grants, k)
				}
			}
			return nil
		}
		if !ok || g.Kind != kind || time.Now().After(g.Expires) || key == "" || g.Client != r.Form.Get("client_id") {
			return errors.New("invalid grant")
		}
		if res := r.Form.Get("resource"); res != "" && res != a.Base+"/mcp" {
			return errors.New("invalid resource")
		}
		if kind == "code" && (g.Redirect != r.Form.Get("redirect_uri") || len(r.Form.Get("code_verifier")) < 43 || len(r.Form.Get("code_verifier")) > 128 || hash(r.Form.Get("code_verifier")) != g.Challenge) {
			return errors.New("invalid verifier")
		}
		delete(s.Grants, hash(raw))
		if kind == "refresh" {
			used := g
			used.Kind = "used_refresh"
			s.Grants[hash(raw)] = used
		}
		g.Kind = "access"
		g.Expires = time.Now().Add(time.Hour)
		g.Redirect = ""
		g.Challenge = ""
		s.Grants[hash(access)] = g
		g.Kind = "refresh"
		g.Expires = time.Now().Add(30 * 24 * time.Hour)
		s.Grants[hash(refresh)] = g
		return nil
	})
	if e != nil || replayed {
		fail(w, 400, "invalid_grant")
		return
	}
	writeJSON(w, 200, map[string]any{"access_token": access, "refresh_token": refresh, "token_type": "Bearer", "expires_in": 3600, "scope": "email"})
}
func (a *App) revoke(w http.ResponseWriter, r *http.Request) {
	if a.limited(r) {
		fail(w, 429, "rate_limited")
		return
	}
	_ = a.Store.Update(r.Context(), func(s *State) error {
		raw := r.FormValue("token")
		g, ok := s.Grants[hash(raw)]
		if ok && (g.Kind == "access" || g.Kind == "refresh") && g.Client == r.FormValue("client_id") {
			for k, v := range s.Grants {
				if v.Account == g.Account && v.Client == g.Client {
					delete(s.Grants, k)
				}
			}
		}
		return nil
	})
	writeJSON(w, 200, map[string]string{})
}
func (a *App) identity(ctx context.Context, raw, kind string) (Account, Credentials, error) {
	var ac Account
	var c Credentials
	e := a.Store.Update(ctx, func(s *State) error {
		g, ok := s.Grants[hash(raw)]
		if !ok || g.Kind != kind || time.Now().After(g.Expires) {
			return errors.New("session expired; reconnect your MCP client")
		}
		var found bool
		ac, found = s.Accounts[g.Account]
		if !found {
			return errors.New("account disconnected")
		}
		return nil
	})
	if e != nil {
		return ac, c, e
	}
	b, e := open(a.Key, keyOf(raw), ac.ID, ac.Blob)
	if e != nil {
		return ac, c, errors.New("cannot unlock account; reconnect")
	}
	e = json.Unmarshal(b, &c)
	return ac, c, e
}
func (a *App) browser(r *http.Request) (Account, Credentials, string, error) {
	cookie, e := r.Cookie("browser")
	if e != nil {
		return Account{}, Credentials{}, "", errors.New("Open this link in the browser used to connect your MCP client. If that session is lost, reconnect and create a new proposal.")
	}
	ac, c, e := a.identity(r.Context(), cookie.Value, "browser")
	return ac, c, cookie.Value, e
}
func (a *App) page(w http.ResponseWriter, title string, body template.HTML) {
	_ = pageTemplate.Execute(w, map[string]any{"Title": title, "Body": body})
}

var pageTemplate = template.Must(template.New("page").Parse(`<!doctype html><html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width"><title>{{.Title}}</title><style>body{font:17px system-ui;max-width:780px;margin:3rem auto;padding:0 1rem;color:#192634;background:#f7fafc}input,select,textarea,button{font:inherit;padding:.65rem;box-sizing:border-box;max-width:100%}input:not([type=checkbox]),textarea,select{width:100%}label{display:block;margin:1rem 0}button{background:#154d75;color:white;border:0;border-radius:6px;cursor:pointer}details{padding:.6rem;border-bottom:1px solid #cdd8e2}pre{white-space:pre-wrap;overflow-wrap:anywhere}.error{color:#a12020}a{color:#075985}</style><h1>{{.Title}}</h1>{{.Body}}</html>`))

func (a *App) connectPage(w http.ResponseWriter, r *http.Request, name, msg string) {
	var b strings.Builder
	_ = connectTemplate.Execute(&b, map[string]any{"Client": name, "Error": msg, "CSRF": a.csrf(w, r), "Providers": Providers})
	a.page(w, "Connect your email", template.HTML(b.String()))
}

var connectTemplate = template.Must(template.New("connect").Parse(`<p>Allow <strong>{{.Client}}</strong> to read your mail and propose changes. Mail content may be passed to your AI client. Both IMAP and SMTP logins are checked before connecting.</p>{{if .Error}}<p class="error" role="alert">{{.Error}}</p>{{end}}<form method="post"><input type="hidden" name="csrf" value="{{.CSRF}}"><label>Provider<select name="provider">{{range .Providers}}<option value="{{.ID}}">{{.Name}}{{if .Disabled}} (requires provider OAuth; unavailable){{end}}</option>{{end}}</select></label><label>Email address<input type="email" name="username" autocomplete="username" required></label><label>App password<input type="password" name="password" autocomplete="new-password" required></label><details><summary>Custom server details (only for Custom)</summary><label>IMAP host:port<input name="imap" placeholder="imap.example.com:993"></label><label>SMTP host:port<input name="smtp" placeholder="smtp.example.com:465"></label></details><label><input type="checkbox" name="approval" checked> Require my approval before any mail changes (recommended)</label><p>You can review and edit outgoing emails before approving. Disabling approval lets the connected agent send and modify mail immediately.</p><button>Verify logins and connect</button></form><h2>Generate an app password</h2>{{range .Providers}}<details {{if eq .ID "yahoo"}}open{{end}}><summary>{{.Name}}</summary><p>{{.Instructions}}</p>{{if .URL}}<a href="{{.URL}}" target="_blank" rel="noopener noreferrer">Official provider instructions</a>{{end}}</details>{{end}}`))
