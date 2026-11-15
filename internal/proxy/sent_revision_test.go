package proxy

import (
	"errors"
	imap "github.com/emersion/go-imap"
	"github.com/emersion/go-imap/backend"
	"github.com/emersion/go-imap/backend/memory"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type sentTestBackend struct {
	*memory.Backend
	fail *atomic.Bool
}

func (b sentTestBackend) Login(info *imap.ConnInfo, username, password string) (backend.User, error) {
	u, e := b.Backend.Login(info, "username", password)
	return sentTestUser{u, b.fail}, e
}

type sentTestUser struct {
	backend.User
	fail *atomic.Bool
}

func (u sentTestUser) ListMailboxes(sub bool) ([]backend.Mailbox, error) {
	boxes, e := u.User.ListMailboxes(sub)
	for i, b := range boxes {
		boxes[i] = sentTestBox{b, u.fail}
	}
	return boxes, e
}
func (u sentTestUser) GetMailbox(name string) (backend.Mailbox, error) {
	b, e := u.User.GetMailbox(name)
	if e != nil {
		return nil, e
	}
	return sentTestBox{b, u.fail}, nil
}

type sentTestBox struct {
	backend.Mailbox
	fail *atomic.Bool
}

func (b sentTestBox) Info() (*imap.MailboxInfo, error) {
	v, e := b.Mailbox.Info()
	if e == nil && b.Name() == "Localized sent" {
		v.Attributes = append(v.Attributes, "\\Sent")
	}
	return v, e
}
func (b sentTestBox) CreateMessage(flags []string, date time.Time, body imap.Literal) error {
	if b.Name() == "Localized sent" && b.fail.Load() {
		return errors.New("injected append failure")
	}
	return b.Mailbox.CreateMessage(flags, date, body)
}

func TestM2SentSpecialUseAndPartialFailure(t *testing.T) {
	n, c, received, count, fail := newMailHarness(t)
	args := MailArgs{To: []string{"to@example.com"}, Body: "sent body"}
	v, e := n.Run(t.Context(), c, "send_email", args)
	if e != nil {
		t.Fatal(e)
	}
	result := v.(map[string]any)
	if result["sent_copy"] != "saved" {
		t.Fatal("missing saved sent copy", result)
	}
	raw := <-received
	listed, e := n.Run(t.Context(), c, "list_messages", MailArgs{Folder: "Localized sent"})
	if e != nil {
		t.Fatal(e)
	}
	list := listed.(map[string]any)
	messages := list["messages"].([]map[string]any)
	if len(messages) != 1 {
		t.Fatal("wrong special-use sent count", messages)
	}
	uid := messages[0]["uid"].(uint32)
	read, e := n.Run(t.Context(), c, "read_message", MailArgs{Folder: "Localized sent", UID: uid, UIDValidity: list["uid_validity"].(uint32)})
	if e != nil || !strings.Contains(read.(Message).Body, "sent body") {
		t.Fatal("bad stored sent copy", e)
	}
	// Re-saving identical bytes must not append a second copy.
	if _, e = n.saveSent(t.Context(), c, raw); e != nil {
		t.Fatal(e)
	}
	listed, _ = n.Run(t.Context(), c, "list_messages", MailArgs{Folder: "Localized sent"})
	if len(listed.(map[string]any)["messages"].([]map[string]any)) != 1 {
		t.Fatal("duplicate sent copy")
	}
	fail.Store(true)
	v, e = n.Run(t.Context(), c, "send_email", args)
	if e != nil {
		t.Fatal(e)
	}
	result = v.(map[string]any)
	if result["status"] != "sent_but_failed_to_save_sent" || count.Load() != 2 {
		t.Fatal("lost partial success", result, count.Load())
	}
	<-received
	// Gmail auto-saves; no APPEND even though the fake Sent folder rejects writes.
	c.SMTP = "smtp.gmail.com:465"
	copyStatus, e := n.saveSent(t.Context(), c, raw)
	if e != nil || copyStatus != "provider_auto_saved" {
		t.Fatal("Gmail duplicate prevention failed", copyStatus, e)
	}
	if count.Load() != 2 {
		t.Fatal("SMTP resent")
	}
}
