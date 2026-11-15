package proxy

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestM1ComposeAttachmentBytesAndLimits(t *testing.T) {
	data := []byte{0, 1, 2, 255, 13, 10}
	a := MailArgs{To: []string{"to@example.com"}, Body: "hello", Attachments: []OutgoingAttachment{{Filename: "sample.bin", ContentType: "application/octet-stream", Data: base64.StdEncoding.EncodeToString(data)}}}
	for _, draft := range []bool{false, true} {
		var b []byte
		var e error
		if draft {
			b, e = composeDraft(Credentials{Username: "me@example.com"}, a)
		} else {
			b, _, e = compose(Credentials{Username: "me@example.com"}, a)
		}
		if e != nil {
			t.Fatal(e)
		}
		v, e := parseMessage(b, MailArgs{Attachment: 1}, true)
		if e != nil {
			t.Fatal(e)
		}
		att := v.(Attachment)
		if att.Data != a.Attachments[0].Data || att.Filename != "sample.bin" {
			t.Fatal("attachment changed", att)
		}
	}
	for _, attachments := range [][]OutgoingAttachment{make([]OutgoingAttachment, 11), {{Filename: "bad\r\nHeader: x", Data: "aGVsbG8="}}, {{Filename: "x", Data: "not base64"}}, {{Filename: "x", Data: base64.StdEncoding.EncodeToString(make([]byte, 1024*1024+1))}}} {
		a.Attachments = attachments
		if _, _, e := compose(Credentials{Username: "me@example.com"}, a); e == nil {
			t.Fatal("accepted invalid/oversize attachment")
		}
	}
	a.Attachments = nil
	large := base64.StdEncoding.EncodeToString(make([]byte, MaxAttachmentBytes))
	for i := 0; i < 6; i++ {
		a.Attachments = append(a.Attachments, OutgoingAttachment{Filename: "large.bin", Data: large})
	}
	if _, _, e := compose(Credentials{Username: "me@example.com"}, a); e == nil || !strings.Contains(e.Error(), "5 MiB") {
		t.Fatal("total size limit not enforced", e)
	}
}

func TestM1ProposalAttachmentReviewRemoval(t *testing.T) {
	f := &fakeMail{}
	a := New("https://proxy.example", random(), NewMemory(), f)
	ac, token, browser := provision(t, a)
	res, e := a.mutate(t.Context(), ac, keyOf(token), "send_email", MailArgs{To: []string{"to@example.com"}, Attachments: []OutgoingAttachment{{Filename: "keep.bin", Data: "AAEC/w=="}, {Filename: "remove.txt", Data: "aGVsbG8="}}})
	if e != nil {
		t.Fatal(e)
	}
	id := res.(map[string]any)["id"].(string)
	h := a.Handler()
	r := httptest.NewRequest("GET", "https://proxy.example/proposals/"+id, nil)
	r.AddCookie(&http.Cookie{Name: "browser", Value: browser})
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	body := w.Body.String()
	if !strings.Contains(body, "keep.bin") || !strings.Contains(body, "4 bytes") || !strings.Contains(body, "remove_attachment") || strings.Contains(body, "AAEC/w==") {
		t.Fatal("unsafe/incomplete attachment preview", body)
	}
	csrf := w.Result().Cookies()[0]
	form := url.Values{"csrf": {csrf.Value}, "decision": {"approve"}, "to": {"to@example.com"}, "remove_attachment": {"1"}}
	r = httptest.NewRequest("POST", r.URL.String(), strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.AddCookie(&http.Cookie{Name: "browser", Value: browser})
	r.AddCookie(csrf)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 200 || len(f.Last.Attachments) != 1 || f.Last.Attachments[0].Data != "AAEC/w==" {
		t.Fatal("removal/bytes failed", w.Code, f.Last)
	}
}
