package proxy

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	imap "github.com/emersion/go-imap"
	"github.com/emersion/go-imap/client"
	_ "github.com/emersion/go-message/charset"
	message "github.com/emersion/go-message/mail"
	"golang.org/x/net/html"
	"io"
	"mime"
	"net"
	"net/mail"
	"net/netip"
	"net/smtp"
	"net/url"
	"sort"
	"strings"
	"time"
)

type Credentials struct{ Username, Password, IMAP, SMTP string }
type MailArgs struct {
	Folder      string               `json:"folder,omitempty" jsonschema:"Mailbox name; defaults to INBOX"`
	UID         uint32               `json:"uid,omitempty" jsonschema:"Message UID from list_messages; never a sequence number"`
	UIDValidity uint32               `json:"uid_validity,omitempty" jsonschema:"Required for message operations; copy from list_messages"`
	Query       string               `json:"query,omitempty" jsonschema:"IMAP TEXT search; empty lists all messages"`
	BeforeUID   uint32               `json:"before_uid,omitempty" jsonschema:"Pagination cursor; return UIDs below this value"`
	Limit       int                  `json:"limit,omitempty" jsonschema:"Page size 1-50; defaults to 20"`
	Destination string               `json:"destination,omitempty" jsonschema:"Target mailbox for move/copy/rename or draft storage"`
	To          []string             `json:"to,omitempty"`
	Cc          []string             `json:"cc,omitempty"`
	Bcc         []string             `json:"bcc,omitempty"`
	Subject     string               `json:"subject,omitempty"`
	Body        string               `json:"body,omitempty" jsonschema:"Plain text email body"`
	Flag        string               `json:"flag,omitempty" jsonschema:"Flagged, Seen, Answered or Draft"`
	Enabled     bool                 `json:"enabled,omitempty" jsonschema:"true sets a flag; false clears it"`
	Attachment  int                  `json:"attachment,omitempty" jsonschema:"1-based attachment index from read_message"`
	InReplyTo   string               `json:"in_reply_to,omitempty"`
	Attachments []OutgoingAttachment `json:"attachments,omitempty"`
}
type Message struct {
	UID         uint32       `json:"uid"`
	UIDValidity uint32       `json:"uid_validity"`
	Subject     string       `json:"subject"`
	From        []string     `json:"from"`
	To          []string     `json:"to"`
	Cc          []string     `json:"cc"`
	ReplyTo     []string     `json:"reply_to,omitempty"`
	MessageID   string       `json:"message_id"`
	InReplyTo   string       `json:"in_reply_to,omitempty"`
	Date        string       `json:"date"`
	Body        string       `json:"body"`
	Links       []Link       `json:"links,omitempty"`
	Attachments []Attachment `json:"attachments,omitempty"`
}

type Link struct {
	Text string `json:"text"`
	URL  string `json:"url"`
}

func htmlLinks(s string) []Link {
	doc, e := html.Parse(strings.NewReader(s))
	if e != nil {
		return nil
	}
	out := []Link{}
	var visit func(*html.Node)
	var text func(*html.Node) string
	text = func(n *html.Node) string {
		if n.Type == html.TextNode {
			return n.Data
		}
		var b strings.Builder
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			b.WriteString(text(c))
		}
		return b.String()
	}
	visit = func(n *html.Node) {
		if n.Type == html.ElementNode && (n.Data == "script" || n.Data == "style") {
			return
		}
		if n.Type == html.ElementNode && n.Data == "a" {
			for _, a := range n.Attr {
				if a.Key == "href" {
					u, e := url.Parse(strings.TrimSpace(a.Val))
					if e == nil && (u.Scheme == "https" || u.Scheme == "http" || u.Scheme == "mailto") {
						out = append(out, Link{Text: strings.TrimSpace(text(n)), URL: u.String()})
					}
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			visit(c)
		}
	}
	visit(doc)
	return out
}

type Attachment struct {
	Index       int    `json:"index"`
	Filename    string `json:"filename"`
	ContentType string `json:"content_type"`
	Size        int    `json:"size"`
	Data        string `json:"data_base64,omitempty"`
}
type Mailer interface {
	Verify(context.Context, Credentials) error
	Run(context.Context, Credentials, string, MailArgs) (any, error)
}
type NetworkMail struct {
	Dial      func(context.Context, string) (net.Conn, error)
	TLSConfig *tls.Config
}

func publicDial(ctx context.Context, address string) (net.Conn, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	host, _, e := net.SplitHostPort(address)
	if e != nil {
		return nil, e
	}
	ips, e := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if e != nil {
		return nil, e
	}
	if len(ips) == 0 {
		return nil, errors.New("mail host has no addresses")
	}
	for _, ip := range ips {
		ip = ip.Unmap()
		if !isPublicIP(ip) {
			return nil, errors.New("mail host must use public addresses")
		}
	}
	_, port, _ := net.SplitHostPort(address)
	return (&net.Dialer{Timeout: 15 * time.Second}).DialContext(ctx, "tcp", net.JoinHostPort(ips[0].String(), port))
}

func isPublicIP(ip netip.Addr) bool {
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
		return false
	}
	for _, s := range []string{"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4", "64:ff9b::/96", "64:ff9b:1::/48", "2001:db8::/32", "2001::/32", "2002::/16"} {
		if netip.MustParsePrefix(s).Contains(ip) {
			return false
		}
	}
	return true
}
func (n NetworkMail) connect(ctx context.Context, address string, startTLS bool) (net.Conn, error) {
	dial := n.Dial
	if dial == nil {
		dial = publicDial
	}
	c, e := dial(ctx, address)
	if e != nil {
		return nil, e
	}
	_ = c.SetDeadline(time.Now().Add(30 * time.Second))
	if startTLS {
		return c, nil
	}
	host, _, _ := net.SplitHostPort(address)
	cfg := &tls.Config{MinVersion: tls.VersionTLS12, ServerName: host}
	if n.TLSConfig != nil {
		cfg = n.TLSConfig.Clone()
		cfg.ServerName = host
	}
	t := tls.Client(c, cfg)
	if e = t.HandshakeContext(ctx); e != nil {
		c.Close()
		return nil, e
	}
	return t, nil
}
func (n NetworkMail) imap(ctx context.Context, c Credentials) (*client.Client, error) {
	conn, e := n.connect(ctx, c.IMAP, false)
	if e != nil {
		return nil, e
	}
	cl, e := client.New(conn)
	if e != nil {
		conn.Close()
		return nil, e
	}
	if e = cl.Login(c.Username, c.Password); e != nil {
		cl.Terminate()
		return nil, errors.New("IMAP login failed; check username, app password and IMAP access")
	}
	return cl, nil
}
func (n NetworkMail) smtp(ctx context.Context, c Credentials) (*smtp.Client, error) {
	host, port, e := net.SplitHostPort(c.SMTP)
	if e != nil {
		return nil, e
	}
	conn, e := n.connect(ctx, c.SMTP, port == "587")
	if e != nil {
		return nil, e
	}
	cl, e := smtp.NewClient(conn, host)
	if e != nil {
		conn.Close()
		return nil, e
	}
	if port == "587" {
		cfg := &tls.Config{MinVersion: tls.VersionTLS12, ServerName: host}
		if n.TLSConfig != nil {
			cfg = n.TLSConfig.Clone()
			cfg.ServerName = host
		}
		if e = cl.StartTLS(cfg); e != nil {
			cl.Close()
			return nil, errors.New("SMTP requires STARTTLS")
		}
	}
	if e = cl.Auth(smtp.PlainAuth("", c.Username, c.Password, host)); e != nil {
		cl.Close()
		return nil, errors.New("SMTP login failed; check app password and SMTP access")
	}
	return cl, nil
}
func (n NetworkMail) Verify(ctx context.Context, c Credentials) error {
	cl, e := n.imap(ctx, c)
	if e != nil {
		return e
	}
	cl.Logout()
	s, e := n.smtp(ctx, c)
	if e != nil {
		return e
	}
	return s.Quit()
}
func compose(c Credentials, a MailArgs) ([]byte, []string, error) {
	if len(a.Body) > 1024*1024 {
		return nil, nil, errors.New("body exceeds 1 MiB")
	}
	if strings.ContainsAny(a.Subject+a.InReplyTo, "\r\n") {
		return nil, nil, errors.New("headers cannot contain newlines")
	}
	from, e := mail.ParseAddress(c.Username)
	if e != nil {
		return nil, nil, errors.New("username must be an email address")
	}
	rec := []string{}
	format := func(v []string) (string, error) {
		out := []string{}
		for _, s := range v {
			if strings.ContainsAny(s, "\r\n") {
				return "", errors.New("invalid recipient")
			}
			m, e := mail.ParseAddress(s)
			if e != nil {
				return "", errors.New("invalid recipient address")
			}
			rec = append(rec, m.Address)
			out = append(out, m.String())
		}
		return strings.Join(out, ", "), nil
	}
	to, e := format(a.To)
	if e != nil {
		return nil, nil, e
	}
	cc, e := format(a.Cc)
	if e != nil {
		return nil, nil, e
	}
	if _, e = format(a.Bcc); e != nil {
		return nil, nil, e
	}
	if len(rec) == 0 {
		return nil, nil, errors.New("at least one recipient is required")
	}
	var b bytes.Buffer
	fmt.Fprintf(&b, "From: %s\r\nTo: %s\r\nCc: %s\r\nSubject: %s\r\nDate: %s\r\nMessage-ID: <%s@email-mcp-proxy.invalid>\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\nContent-Transfer-Encoding: base64\r\n", from.String(), to, cc, mime.QEncoding.Encode("utf-8", a.Subject), time.Now().Format(time.RFC1123Z), random())
	if a.InReplyTo != "" {
		fmt.Fprintf(&b, "In-Reply-To: %s\r\nReferences: %s\r\n", a.InReplyTo, a.InReplyTo)
	}
	b.WriteString("\r\n")
	s := base64.StdEncoding.EncodeToString([]byte(a.Body))
	for len(s) > 76 {
		b.WriteString(s[:76] + "\r\n")
		s = s[76:]
	}
	b.WriteString(s + "\r\n")
	raw, e := attachMIME(b.Bytes(), a.Attachments)
	return raw, rec, e
}

func composeDraft(c Credentials, a MailArgs) ([]byte, error) {
	b, _, e := compose(c, a)
	if e != nil {
		return nil, e
	}
	if len(a.Bcc) == 0 {
		return b, nil
	}
	addresses := []string{}
	for _, v := range a.Bcc {
		m, e := mail.ParseAddress(v)
		if e != nil {
			return nil, e
		}
		addresses = append(addresses, m.String())
	}
	return bytes.Replace(b, []byte("\r\n\r\n"), []byte("\r\nBcc: "+strings.Join(addresses, ", ")+"\r\n\r\n"), 1), nil
}

func htmlText(s string) string {
	z := html.NewTokenizer(strings.NewReader(s))
	var b strings.Builder
	hidden := 0
	for {
		switch z.Next() {
		case html.ErrorToken:
			return strings.TrimSpace(b.String())
		case html.StartTagToken:
			t := z.Token()
			switch t.Data {
			case "script", "style":
				hidden++
			case "p", "div", "br", "li", "tr":
				if hidden == 0 {
					b.WriteString("\n")
				}
			}
		case html.EndTagToken:
			t := z.Token()
			if (t.Data == "script" || t.Data == "style") && hidden > 0 {
				hidden--
			}
		case html.TextToken:
			if hidden == 0 {
				b.Write(z.Text())
			}
		}
	}
}
func (n NetworkMail) Run(ctx context.Context, c Credentials, op string, a MailArgs) (any, error) {
	if op == "send_email" || op == "reply" || op == "reply_all" || op == "forward" {
		b, rec, e := compose(c, a)
		if e != nil {
			return nil, e
		}
		s, e := n.smtp(ctx, c)
		if e != nil {
			return nil, e
		}
		defer s.Close()
		if e = s.Mail(c.Username); e != nil {
			return nil, e
		}
		for _, r := range rec {
			if e = s.Rcpt(r); e != nil {
				return nil, e
			}
		}
		w, e := s.Data()
		if e != nil {
			return nil, e
		}
		if _, e = w.Write(b); e != nil {
			return nil, e
		}
		if e = w.Close(); e != nil {
			return nil, errors.New("SMTP outcome uncertain; inspect Sent before proposing another send")
		}
		copyStatus, copyErr := n.saveSent(ctx, c, b)
		if copyErr != nil {
			return map[string]any{"status": "sent_but_failed_to_save_sent", "recipient_count": len(rec), "sent_copy": "failed_or_uncertain", "detail": "SMTP accepted the email, but the Sent copy could not be confirmed. Do not resend. Inspect Sent before manually saving a copy."}, nil
		}
		return map[string]any{"status": "sent", "recipient_count": len(rec), "sent_copy": copyStatus}, nil
	}
	cl, e := n.imap(ctx, c)
	if e != nil {
		return nil, e
	}
	defer cl.Logout()
	if a.Folder == "" {
		a.Folder = "INBOX"
	}
	switch op {
	case "list_folders":
		ch := make(chan *imap.MailboxInfo, 128)
		done := make(chan error, 1)
		go func() { done <- cl.List("", "*", ch) }()
		out := []string{}
		for m := range ch {
			out = append(out, m.Name)
		}
		return map[string]any{"folders": out}, <-done
	case "create_folder":
		return nil, cl.Create(a.Folder)
	case "rename_folder":
		return nil, cl.Rename(a.Folder, a.Destination)
	case "delete_folder":
		if strings.EqualFold(a.Folder, "INBOX") {
			return nil, errors.New("cannot delete INBOX")
		}
		return nil, cl.Delete(a.Folder)
	case "save_draft":
		b, e := composeDraft(c, a)
		if e != nil {
			return nil, e
		}
		if a.Destination == "" {
			return nil, errors.New("destination draft mailbox is required; use list_folders")
		}
		return nil, cl.Append(a.Destination, []string{imap.DraftFlag}, time.Now(), bytes.NewReader(b))
	}
	box, e := cl.Select(a.Folder, op == "list_messages" || op == "read_message" || op == "download_attachment")
	if e != nil {
		return nil, e
	}
	if op == "list_messages" {
		limit := a.Limit
		if limit == 0 {
			limit = 20
		}
		if limit < 1 || limit > 50 {
			return nil, errors.New("limit must be between 1 and 50")
		}
		criteria := imap.NewSearchCriteria()
		if a.Query != "" {
			criteria.Text = []string{a.Query}
		}
		uids, e := cl.UidSearch(criteria)
		if e != nil {
			return nil, e
		}
		chosen := []uint32{}
		for i := len(uids) - 1; i >= 0 && len(chosen) < limit; i-- {
			if a.BeforeUID == 0 || uids[i] < a.BeforeUID {
				chosen = append(chosen, uids[i])
			}
		}
		out := []map[string]any{}
		if len(chosen) > 0 {
			set := new(imap.SeqSet)
			set.AddNum(chosen...)
			ch := make(chan *imap.Message, limit)
			done := make(chan error, 1)
			go func() {
				done <- cl.UidFetch(set, []imap.FetchItem{imap.FetchUid, imap.FetchEnvelope, imap.FetchFlags}, ch)
			}()
			for m := range ch {
				from := []string{}
				for _, v := range m.Envelope.From {
					from = append(from, v.MailboxName+"@"+v.HostName)
				}
				out = append(out, map[string]any{"uid": m.Uid, "subject": m.Envelope.Subject, "from": from, "date": m.Envelope.Date, "flags": m.Flags})
			}
			if e = <-done; e != nil {
				return nil, e
			}
		}
		sort.Slice(out, func(i, j int) bool { return out[i]["uid"].(uint32) > out[j]["uid"].(uint32) })
		var cursor uint32
		if len(chosen) == limit {
			cursor = chosen[len(chosen)-1]
		}
		return map[string]any{"folder": a.Folder, "uid_validity": box.UidValidity, "messages": out, "next_before_uid": cursor, "hint": "Use folder, uid and uid_validity for reads and mutations. next_before_uid=0 ends paging."}, nil
	}
	if a.UID == 0 || a.UIDValidity == 0 || a.UIDValidity != box.UidValidity {
		return nil, errors.New("missing or stale uid_validity/uid; call list_messages again")
	}
	set := new(imap.SeqSet)
	set.AddNum(a.UID)
	switch op {
	case "read_message", "download_attachment":
		section := &imap.BodySectionName{Peek: true}
		ch := make(chan *imap.Message, 1)
		done := make(chan error, 1)
		go func() { done <- cl.UidFetch(set, []imap.FetchItem{imap.FetchUid, section.FetchItem()}, ch) }()
		var raw []byte
		for m := range ch {
			if r := m.GetBody(section); r != nil {
				raw, e = io.ReadAll(io.LimitReader(r, 10*1024*1024+1))
			}
		}
		if err := <-done; err != nil {
			return nil, err
		}
		if e != nil {
			return nil, e
		}
		if len(raw) == 0 {
			return nil, errors.New("message no longer exists")
		}
		if len(raw) > 10*1024*1024 {
			return nil, errors.New("message exceeds 10 MiB download limit")
		}
		return parseMessage(raw, a, op == "download_attachment")
	case "copy_message", "move_message", "trash_message":
		if a.Destination == "" {
			return nil, errors.New("destination required; use list_folders to find Trash")
		}
		if op != "copy_message" {
			ok, _ := cl.Support("MOVE")
			if !ok {
				return nil, errors.New("server lacks UID MOVE; automatic copy/delete fallback is disabled to avoid data loss")
			}
			return nil, cl.UidMove(set, a.Destination)
		}
		return nil, cl.UidCopy(set, a.Destination)
	case "set_flag", "mark_read":
		flag := "\\" + a.Flag
		if op == "mark_read" {
			flag = imap.SeenFlag
		}
		allowed := map[string]bool{imap.SeenFlag: true, imap.FlaggedFlag: true, imap.AnsweredFlag: true, imap.DraftFlag: true}
		if !allowed[flag] {
			return nil, errors.New("flag must be Seen, Flagged, Answered or Draft")
		}
		action := imap.FlagsOp(imap.RemoveFlags)
		if a.Enabled {
			action = imap.AddFlags
		}
		return nil, cl.UidStore(set, imap.FormatFlagsOp(action, true), []interface{}{flag}, nil)
	}
	return nil, errors.New("unsupported mail operation")
}
func parseMessage(raw []byte, a MailArgs, download bool) (any, error) {
	r, e := message.CreateReader(bytes.NewReader(raw))
	if e != nil {
		return nil, e
	}
	sub, _ := r.Header.Subject()
	date, _ := r.Header.Date()
	m := Message{UID: a.UID, UIDValidity: a.UIDValidity, Subject: sub, Date: date.Format(time.RFC3339), MessageID: r.Header.Get("Message-ID"), InReplyTo: r.Header.Get("In-Reply-To")}
	for _, field := range []string{"From", "To", "Cc", "Reply-To"} {
		v, _ := r.Header.AddressList(field)
		ss := []string{}
		for _, x := range v {
			ss = append(ss, x.Address)
		}
		switch field {
		case "From":
			m.From = ss
		case "To":
			m.To = ss
		case "Cc":
			m.Cc = ss
		case "Reply-To":
			m.ReplyTo = ss
		}
	}
	var htmlBody strings.Builder
	for {
		p, e := r.NextPart()
		if e == io.EOF {
			break
		}
		if e != nil {
			return nil, e
		}
		b, e := io.ReadAll(io.LimitReader(p.Body, 10*1024*1024))
		if e != nil {
			return nil, e
		}
		switch h := p.Header.(type) {
		case *message.InlineHeader:
			ct, _, _ := h.ContentType()
			if ct == "text/plain" {
				m.Body += string(b)
			}
			if ct == "text/html" {
				htmlBody.Write(b)
			}
		case *message.AttachmentHeader:
			name, _ := h.Filename()
			ct, _, _ := h.ContentType()
			att := Attachment{Index: len(m.Attachments) + 1, Filename: name, ContentType: ct, Size: len(b)}
			if download && att.Index == a.Attachment {
				att.Data = base64.StdEncoding.EncodeToString(b)
				return att, nil
			}
			m.Attachments = append(m.Attachments, att)
		}
	}
	if m.Body == "" {
		m.Body = htmlText(htmlBody.String())
	}
	m.Links = htmlLinks(htmlBody.String())
	if download {
		return nil, errors.New("attachment index not found; call read_message")
	}
	return m, nil
}
