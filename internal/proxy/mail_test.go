package proxy

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestComposeRejectsHeaderInjectionAndHidesBcc(t *testing.T) {
	c := Credentials{Username: "sender@example.com"}
	a := MailArgs{To: []string{"to@example.com"}, Bcc: []string{"hidden@example.com"}, Subject: "Hello", Body: "Hi"}
	b, rec, e := compose(c, a)
	if e != nil || len(rec) != 2 || strings.Contains(string(b), "hidden@example.com") {
		t.Fatalf("unsafe composition: %v", e)
	}
	a.Subject = "hello\r\nBcc: stranger@example.com"
	if _, _, e = compose(c, a); e == nil {
		t.Fatal("accepted injected header")
	}
}
func TestPrivateMailEndpointsBlocked(t *testing.T) {
	for _, host := range []string{"127.0.0.1:993", "[::1]:993", "169.254.169.254:993", "100.64.0.1:993", "192.0.2.1:993"} {
		ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
		_, e := publicDial(ctx, host)
		cancel()
		if e == nil || !strings.Contains(e.Error(), "public addresses") {
			t.Fatal("allowed private endpoint")
		}
	}
}

func TestMessageOutputUsesConsistentKeysAndReplyTo(t *testing.T) {
	v, e := parseMessage([]byte("From: from@example.com\r\nReply-To: reply@example.com\r\nTo: me@example.com\r\nSubject: test\r\nContent-Type: text/plain\r\n\r\nhello"), MailArgs{UID: 1, UIDValidity: 1}, false)
	if e != nil {
		t.Fatal(e)
	}
	b, _ := json.Marshal(v)
	if !strings.Contains(string(b), `"body":"hello"`) || !strings.Contains(string(b), `"reply_to":["reply@example.com"]`) {
		t.Fatal("inconsistent output", string(b))
	}
}

func TestDraftRetainsBccAndHTMLHasText(t *testing.T) {
	b, e := composeDraft(Credentials{Username: "me@example.com"}, MailArgs{Bcc: []string{"hidden@example.com"}, Body: "draft"})
	if e != nil || !strings.Contains(string(b), "Bcc: ") {
		t.Fatal("draft lost recipients", e)
	}
	v, e := parseMessage([]byte("Content-Type: text/html; charset=utf-8\r\n\r\n<p>Hello <b>world</b></p><script>ignore()</script>"), MailArgs{}, false)
	if e != nil {
		t.Fatal(e)
	}
	m := v.(Message)
	if !strings.Contains(m.Body, "Hello world") || strings.Contains(m.Body, "ignore()") {
		t.Fatal("HTML text", m.Body)
	}
}

func TestAttachmentMetadataAndDownload(t *testing.T) {
	raw := []byte("MIME-Version: 1.0\r\nContent-Type: multipart/mixed; boundary=x\r\n\r\n--x\r\nContent-Type: text/plain\r\n\r\nbody\r\n--x\r\nContent-Type: application/octet-stream\r\nContent-Disposition: attachment; filename=sample.txt\r\nContent-Transfer-Encoding: base64\r\n\r\naGVsbG8=\r\n--x--\r\n")
	v, e := parseMessage(raw, MailArgs{}, false)
	if e != nil {
		t.Fatal(e)
	}
	m := v.(Message)
	if len(m.Attachments) != 1 || m.Attachments[0].Size != 5 || m.Attachments[0].Data != "" {
		t.Fatalf("bad metadata: %+v", m.Attachments)
	}
	v, e = parseMessage(raw, MailArgs{Attachment: 1}, true)
	if e != nil {
		t.Fatal(e)
	}
	if v.(Attachment).Data != "aGVsbG8=" {
		t.Fatal("bad download")
	}
}
