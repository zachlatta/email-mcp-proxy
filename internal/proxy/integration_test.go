package proxy

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	imap "github.com/emersion/go-imap"
	"github.com/emersion/go-imap/backend"
	"github.com/emersion/go-imap/backend/memory"
	"github.com/emersion/go-imap/server"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type testBackend struct{ *memory.Backend }

func (b testBackend) Login(info *imap.ConnInfo, username, password string) (backend.User, error) {
	return b.Backend.Login(info, "username", password)
}

type bearerTransport struct{ token string }

func (b bearerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	return http.DefaultTransport.RoundTrip(r)
}
func newMailHarness(t *testing.T) (NetworkMail, Credentials, chan []byte, *atomic.Int32, *atomic.Bool) {
	// Reuse an httptest-generated certificate, trusting its CA, without disabling verification.
	certServer := httptest.NewTLSServer(http.NotFoundHandler())
	cert := certServer.TLS.Certificates[0]
	pool := x509.NewCertPool()
	pool.AddCert(certServer.Certificate())
	certServer.Close()
	tlsConfig := &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}
	listener, e := tls.Listen("tcp", "127.0.0.1:0", tlsConfig)
	if e != nil {
		t.Fatal(e)
	}
	be := memory.New()
	u, _ := be.Login(nil, "username", "password")
	u.CreateMailbox("Sent")
	u.CreateMailbox("Localized sent")
	failAppend := &atomic.Bool{}
	imapServer := server.New(sentTestBackend{be, failAppend})
	go imapServer.Serve(listener)
	t.Cleanup(func() { imapServer.Close(); listener.Close() })
	smtpListener, e := tls.Listen("tcp", "127.0.0.1:0", tlsConfig)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { smtpListener.Close() })
	delivered := &atomic.Int32{}
	received := make(chan []byte, 30)
	go func() {
		for {
			conn, e := smtpListener.Accept()
			if e != nil {
				return
			}
			go func() {
				defer conn.Close()
				io.WriteString(conn, "220 fake ESMTP\r\n")
				br := bufio.NewReader(conn)
				for {
					line, e := br.ReadString('\n')
					if e != nil {
						return
					}
					switch {
					case strings.HasPrefix(line, "EHLO"):
						io.WriteString(conn, "250-fake\r\n250 AUTH PLAIN\r\n")
					case strings.HasPrefix(line, "AUTH"):
						io.WriteString(conn, "235 authenticated\r\n")
					case strings.HasPrefix(line, "MAIL"), strings.HasPrefix(line, "RCPT"):
						io.WriteString(conn, "250 ok\r\n")
					case strings.HasPrefix(line, "DATA"):
						io.WriteString(conn, "354 continue\r\n")
						var data bytes.Buffer
						for {
							line, e = br.ReadString('\n')
							if e != nil {
								return
							}
							if line == ".\r\n" {
								break
							}
							data.WriteString(strings.TrimPrefix(line, "."))
						}
						delivered.Add(1)
						received <- data.Bytes()
						io.WriteString(conn, "250 queued\r\n")
					case strings.HasPrefix(line, "QUIT"):
						io.WriteString(conn, "221 bye\r\n")
						return
					default:
						io.WriteString(conn, "500 unsupported\r\n")
					}
				}
			}()
		}
	}()
	mailer := NetworkMail{TLSConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}, Dial: func(ctx context.Context, addr string) (net.Conn, error) {
		target := listener.Addr().String()
		if strings.HasSuffix(addr, ":465") {
			target = smtpListener.Addr().String()
		}
		return (&net.Dialer{}).DialContext(ctx, "tcp", target)
	}}
	creds := Credentials{Username: "me@example.com", Password: "password", IMAP: "127.0.0.1:993", SMTP: "127.0.0.1:465"}
	if e = mailer.Verify(t.Context(), creds); e != nil {
		t.Fatal(e)
	}
	return mailer, creds, received, delivered, failAppend
}
func TestRealMailAndMCPHTTP(t *testing.T) {
	mailer, creds, _, delivered, _ := newMailHarness(t)
	a := New("https://proxy.example", random(), NewMemory(), mailer)
	ac, token, browser := provision(t, a)
	b, _ := json.Marshal(creds)
	blob, _ := seal(a.Key, keyOf(token), ac.ID, b)
	a.Store.Update(t.Context(), func(s *State) error { x := s.Accounts[ac.ID]; x.Blob = blob; s.Accounts[ac.ID] = x; return nil })
	web := httptest.NewServer(a.Handler())
	defer web.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	cl := mcp.NewClient(&mcp.Implementation{Name: "UX-test-agent", Version: "1"}, nil)
	sess, e := cl.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: web.URL + "/mcp", HTTPClient: &http.Client{Transport: bearerTransport{token}}}, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer sess.Close()
	catalog, e := sess.ListTools(ctx, nil)
	if e != nil || len(catalog.Tools) != 19 {
		t.Fatalf("tools=%v error=%v", len(catalog.Tools), e)
	}
	call := func(name string, args any) map[string]any {
		t.Helper()
		res, e := sess.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if e != nil || res.IsError {
			t.Fatalf("%s: %v %+v", name, e, res)
		}
		bb, _ := json.Marshal(res.StructuredContent)
		t.Logf("%s => %s", name, bb)
		var out map[string]any
		json.Unmarshal(bb, &out)
		return out
	}
	call("list_folders", map[string]any{})
	listed := call("list_messages", map[string]any{})
	valid := uint32(listed["uid_validity"].(float64))
	read := call("read_message", MailArgs{UID: 6, UIDValidity: valid})
	if !strings.Contains(read["body"].(string), "Hi there") {
		t.Fatal("missing body")
	}
	res, e := sess.CallTool(ctx, &mcp.CallToolParams{Name: "read_message", Arguments: MailArgs{UID: 6, UIDValidity: 999}})
	if e != nil || !res.IsError {
		t.Fatal("stale UIDVALIDITY accepted")
	}
	proposed := call("send_email", MailArgs{To: []string{"recipient@example.com"}, Subject: "test", Body: "hello"})
	if delivered.Load() != 0 || proposed["status"] != "pending" {
		t.Fatal("sent before approval")
	}
	call("get_proposal", ProposalArgs{ID: proposed["id"].(string)})
	call("withdraw_proposal", ProposalArgs{ID: proposed["id"].(string)})
	approved := call("send_email", MailArgs{To: []string{"recipient@example.com"}, Subject: "Edit me", Body: "draft"})
	pageURL := web.URL + "/proposals/" + approved["id"].(string)
	request, _ := http.NewRequestWithContext(ctx, "GET", pageURL, nil)
	request.AddCookie(&http.Cookie{Name: "browser", Value: browser})
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, response.Body)
	response.Body.Close()
	if response.StatusCode != 200 {
		t.Fatal("review page", response.StatusCode)
	}
	var csrf *http.Cookie
	for _, cookie := range response.Cookies() {
		if cookie.Name == "csrf" {
			csrf = cookie
		}
	}
	if csrf == nil {
		t.Fatal("missing csrf cookie")
	}
	form := url.Values{"csrf": {csrf.Value}, "decision": {"approve"}, "to": {"edited@example.com"}, "subject": {"Edited approved"}, "body": {"Edited body"}}
	request, _ = http.NewRequestWithContext(ctx, "POST", pageURL, strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.AddCookie(&http.Cookie{Name: "browser", Value: browser})
	request.AddCookie(csrf)
	response, err = http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, response.Body)
	response.Body.Close()
	if response.StatusCode != 200 || delivered.Load() != 1 {
		t.Fatal("approved SMTP delivery", response.StatusCode, delivered.Load())
	}
	final := call("get_proposal", ProposalArgs{ID: approved["id"].(string)})
	if final["status"] != "executed" || final["final_arguments"].(map[string]any)["subject"] != "Edited approved" {
		t.Fatal("edited outcome missing")
	}
	a.Store.Update(ctx, func(s *State) error { x := s.Accounts[ac.ID]; x.Approval = false; s.Accounts[ac.ID] = x; return nil })
	sent := call("send_email", MailArgs{To: []string{"recipient@example.com"}, Subject: "test", Body: "hello"})
	if sent["status"] != "executed" || delivered.Load() != 2 {
		t.Fatal("SMTP did not receive exactly the approved and immediate emails")
	}
	call("create_folder", map[string]any{"folder": "Drafts"})
	call("save_draft", MailArgs{Destination: "Drafts", To: []string{"recipient@example.com"}, Subject: "draft", Body: "draft"})
	call("mark_read", map[string]any{"uid": 6, "uid_validity": valid, "enabled": false})
	call("copy_message", MailArgs{UID: 6, UIDValidity: valid, Destination: "Drafts"})
	call("rename_folder", MailArgs{Folder: "Drafts", Destination: "Saved"})
	call("delete_folder", MailArgs{Folder: "Saved"})
}
