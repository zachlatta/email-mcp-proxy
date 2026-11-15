package proxy

import (
	"bytes"
	"context"
	"errors"
	imap "github.com/emersion/go-imap"
	"net"
	"net/mail"
	"strings"
	"time"
)

// saveSent never submits SMTP. An APPEND timeout can be ambiguous, so it is not retried.
func (n NetworkMail) saveSent(ctx context.Context, c Credentials, raw []byte) (string, error) {
	host, _, _ := net.SplitHostPort(c.SMTP)
	if strings.EqualFold(host, "smtp.gmail.com") || strings.EqualFold(host, "smtp.googlemail.com") {
		return "provider_auto_saved", nil
	}
	cl, e := n.imap(ctx, c)
	if e != nil {
		return "", e
	}
	defer cl.Logout()
	ch := make(chan *imap.MailboxInfo, 128)
	done := make(chan error, 1)
	go func() { done <- cl.List("", "*", ch) }()
	special := []string{}
	fallback := map[string]string{}
	for box := range ch {
		for _, attr := range box.Attributes {
			if strings.EqualFold(attr, "\\Sent") {
				special = append(special, box.Name)
			}
		}
		for _, name := range []string{"Sent", "Sent Messages", "Sent Items"} {
			if strings.EqualFold(box.Name, name) {
				fallback[name] = box.Name
			}
		}
	}
	if e = <-done; e != nil {
		return "", e
	}
	folder := ""
	if len(special) > 1 {
		return "", errors.New("multiple Sent mailboxes; cannot choose safely")
	}
	if len(special) == 1 {
		folder = special[0]
	} else {
		for _, name := range []string{"Sent", "Sent Messages", "Sent Items"} {
			if v := fallback[name]; v != "" {
				folder = v
				break
			}
		}
	}
	if folder == "" {
		return "", errors.New("no Sent mailbox found")
	}
	if _, e = cl.Select(folder, false); e != nil {
		return "", e
	}
	m, e := mail.ReadMessage(bytes.NewReader(raw))
	if e != nil {
		return "", e
	}
	id := m.Header.Get("Message-ID")
	if id == "" {
		return "", errors.New("missing Message-ID")
	}
	criteria := imap.NewSearchCriteria()
	criteria.Header.Set("Message-ID", id)
	uids, e := cl.UidSearch(criteria)
	if e != nil {
		return "", e
	}
	if len(uids) > 0 {
		return "already_saved", nil
	}
	if e = cl.Append(folder, []string{imap.SeenFlag}, time.Now(), bytes.NewReader(raw)); e != nil {
		return "", e
	}
	return "saved", nil
}
