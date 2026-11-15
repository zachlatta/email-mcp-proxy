package proxy

import (
	"encoding/json"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func approveHTTP(t *testing.T, base, id, browser string, form url.Values) {
	t.Helper()
	r, _ := http.NewRequest("GET", base+"/proposals/"+id, nil)
	r.AddCookie(&http.Cookie{Name: "browser", Value: browser})
	resp, e := http.DefaultClient.Do(r)
	if e != nil {
		t.Fatal(e)
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatal("review status", resp.StatusCode)
	}
	var csrf *http.Cookie
	for _, c := range resp.Cookies() {
		if c.Name == "csrf" {
			csrf = c
		}
	}
	if csrf == nil {
		t.Fatal("missing csrf")
	}
	form.Set("csrf", csrf.Value)
	form.Set("decision", "approve")
	r, _ = http.NewRequest("POST", r.URL.String(), strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.AddCookie(&http.Cookie{Name: "browser", Value: browser})
	r.AddCookie(csrf)
	resp, e = http.DefaultClient.Do(r)
	if e != nil {
		t.Fatal(e)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("approval status %d: %s", resp.StatusCode, b)
	}
}

func TestM1HTTPAttachmentsAllOutboundTools(t *testing.T) {
	n, c, received, _, _ := newMailHarness(t)
	source := c
	source.Username = "sender@example.org"
	original := OutgoingAttachment{Filename: "original.bin", ContentType: "application/octet-stream", Data: "AAEC/w=="}
	extra := OutgoingAttachment{Filename: "extra.bin", Data: "aGVsbG8="}
	if _, e := n.Run(t.Context(), source, "save_draft", MailArgs{Destination: "INBOX", To: []string{c.Username}, Subject: "source", Body: "original", Attachments: []OutgoingAttachment{original}}); e != nil {
		t.Fatal(e)
	}
	if _, e := n.Run(t.Context(), c, "create_folder", MailArgs{Folder: "Drafts"}); e != nil {
		t.Fatal(e)
	}
	a := New("https://proxy.example", random(), NewMemory(), n)
	ac, token, browser := provision(t, a)
	b, _ := json.Marshal(c)
	blob, _ := seal(a.Key, keyOf(token), ac.ID, b)
	a.Store.Update(t.Context(), func(s *State) error { x := s.Accounts[ac.ID]; x.Blob = blob; s.Accounts[ac.ID] = x; return nil })
	web := httptest.NewServer(a.Handler())
	defer web.Close()
	client := mcp.NewClient(&mcp.Implementation{Name: "attachment-test", Version: "1"}, nil)
	sess, e := client.Connect(t.Context(), &mcp.StreamableClientTransport{Endpoint: web.URL + "/mcp", HTTPClient: &http.Client{Transport: bearerTransport{token}}}, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer sess.Close()
	for _, op := range []string{"send_email", "reply", "reply_all", "forward", "save_draft"} {
		t.Run(op, func(t *testing.T) {
			args := map[string]any{"body": "intro", "attachments": []OutgoingAttachment{extra}}
			switch op {
			case "send_email":
				args["to"] = []string{"to@example.com"}
			case "save_draft":
				args["to"] = []string{"to@example.com"}
				args["destination"] = "Drafts"
			default:
				args["uid"] = 7
				args["uid_validity"] = 1
				if op == "forward" {
					args["to"] = []string{"to@example.com"}
				}
			}
			res, e := sess.CallTool(t.Context(), &mcp.CallToolParams{Name: op, Arguments: args})
			if e != nil || res.IsError {
				t.Fatalf("%s %v %+v", op, e, res)
			}
			b, _ := json.Marshal(res.StructuredContent)
			var p map[string]any
			json.Unmarshal(b, &p)
			if p["status"] != "pending" {
				t.Fatal("no proposal", p)
			}
			id := p["id"].(string)
			state, e := a.proposal(t.Context(), ac.ID, keyOf(token), id, false)
			if e != nil {
				t.Fatal(e)
			}
			final := state.(map[string]any)["final_arguments"].(map[string]any)
			form := url.Values{"subject": {"approved"}, "body": {"approved body"}}
			for _, field := range []string{"to", "cc", "bcc"} {
				if xs, ok := final[field].([]any); ok {
					ss := []string{}
					for _, v := range xs {
						ss = append(ss, v.(string))
					}
					form.Set(field, strings.Join(ss, ", "))
				}
			}
			approveHTTP(t, web.URL, id, browser, form)
			if op == "save_draft" {
				for i, want := range []OutgoingAttachment{extra} {
					v, e := n.Run(t.Context(), c, "download_attachment", MailArgs{Folder: "Drafts", UID: 1, UIDValidity: 1, Attachment: i + 1})
					if e != nil || v.(Attachment).Data != want.Data {
						t.Fatal("draft bytes mismatch", v, e)
					}
				}
			} else {
				raw := <-received
				expected := []OutgoingAttachment{extra}
				if op == "forward" {
					expected = append(expected, original)
				}
				v, e := parseMessage(raw, MailArgs{}, false)
				if e != nil || len(v.(Message).Attachments) != len(expected) {
					t.Fatal("attachment count", v, e)
				}
				for i, want := range expected {
					v, e := parseMessage(raw, MailArgs{Attachment: i + 1}, true)
					if e != nil || v.(Attachment).Data != want.Data || v.(Attachment).Filename != want.Filename {
						t.Fatal("received bytes mismatch", v, e)
					}
				}
			}
			t.Log("approved MIME attachment bytes verified")
		})
	}
}

func TestM2PartialSendPersistsAndCannotReplay(t *testing.T) {
	n, c, received, count, fail := newMailHarness(t)
	fail.Store(true)
	a := New("https://proxy.example", random(), NewMemory(), n)
	ac, token, browser := provision(t, a)
	b, _ := json.Marshal(c)
	blob, _ := seal(a.Key, keyOf(token), ac.ID, b)
	a.Store.Update(t.Context(), func(s *State) error { x := s.Accounts[ac.ID]; x.Blob = blob; s.Accounts[ac.ID] = x; return nil })
	v, e := a.mutate(t.Context(), ac, keyOf(token), "send_email", MailArgs{To: []string{"to@example.com"}})
	if e != nil {
		t.Fatal(e)
	}
	id := v.(map[string]any)["id"].(string)
	web := httptest.NewServer(a.Handler())
	defer web.Close()
	approveHTTP(t, web.URL, id, browser, url.Values{"to": {"to@example.com"}})
	<-received
	p, e := a.proposal(t.Context(), ac.ID, keyOf(token), id, false)
	if e != nil || p.(map[string]any)["status"] != "sent_but_failed_to_save_sent" {
		t.Fatal("partial success not persisted", p, e)
	}
	r, _ := http.NewRequest("POST", web.URL+"/proposals/"+id, strings.NewReader("decision=approve"))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.AddCookie(&http.Cookie{Name: "browser", Value: browser})
	resp, e := http.DefaultClient.Do(r)
	if e != nil {
		t.Fatal(e)
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if count.Load() != 1 {
		t.Fatal("partial send was retried")
	}
	t.Log("SMTP accepted once; Sent failure persisted; replay did not resend")
}
