package proxy

import (
	"context"
	"encoding/json"
	"errors"
	"html/template"
	"net/http"
	"net/mail"
	"strconv"
	"strings"
	"time"
)

type Mutation struct {
	Operation string   `json:"operation"`
	Args      MailArgs `json:"args"`
}

func mutationArguments(m Mutation) map[string]any {
	b, _ := json.Marshal(m.Args)
	var out map[string]any
	_ = json.Unmarshal(b, &out)
	if len(m.Args.Attachments) > 0 {
		out["attachments"] = attachmentSummaries(m.Args.Attachments)
	}
	if m.Operation == "mark_read" || m.Operation == "set_flag" {
		out["enabled"] = m.Args.Enabled
	}
	return out
}

func outbound(op string) bool {
	return op == "send_email" || op == "reply" || op == "reply_all" || op == "forward" || op == "save_draft"
}
func validate(op string, a MailArgs) error {
	if len(a.Body) > 1024*1024 {
		return errors.New("body exceeds 1 MiB")
	}
	if a.Folder == "" {
		a.Folder = "INBOX"
	}
	switch op {
	case "send_email", "reply", "reply_all", "forward", "save_draft":
		if op == "save_draft" && a.Destination == "" {
			return errors.New("destination draft mailbox required; call list_folders")
		}
		_, _, e := compose(Credentials{Username: "check@example.com"}, a)
		return e
	case "create_folder", "delete_folder":
		if a.Folder == "INBOX" {
			return errors.New("choose a folder other than INBOX")
		}
	case "rename_folder":
		if a.Destination == "" {
			return errors.New("destination required")
		}
	case "move_message", "copy_message", "trash_message":
		if a.Destination == "" {
			return errors.New("destination required; call list_folders")
		}
		fallthrough
	case "set_flag", "mark_read":
		if a.UID == 0 || a.UIDValidity == 0 {
			return errors.New("uid and uid_validity required; call list_messages")
		}
		if op == "set_flag" && a.Flag != "Seen" && a.Flag != "Flagged" && a.Flag != "Answered" && a.Flag != "Draft" {
			return errors.New("flag must be Seen, Flagged, Answered or Draft")
		}
	default:
		return errors.New("unsupported mutation")
	}
	return nil
}
func (a *App) mutate(ctx context.Context, ac Account, key, op string, args MailArgs) (any, error) {
	if e := validate(op, args); e != nil {
		return nil, e
	}
	id := random()
	b, _ := json.Marshal(Mutation{op, args})
	blob, _ := seal(a.Key, key, ac.ID, b)
	p := Proposal{ID: id, Account: ac.ID, Blob: blob, Status: "pending", Expires: time.Now().Add(7 * 24 * time.Hour)}
	required := true
	e := a.Store.Update(ctx, func(s *State) error {
		current, ok := s.Accounts[ac.ID]
		if !ok {
			return errors.New("account disconnected")
		}
		required = current.Approval
		if !required {
			p.Status = "executing"
		}
		s.Proposals[id] = p
		return nil
	})
	if e != nil {
		return nil, e
	}
	if !required {
		var c Credentials
		b, e := open(a.Key, key, ac.ID, ac.Blob)
		if e != nil {
			return nil, e
		}
		if e = json.Unmarshal(b, &c); e != nil {
			return nil, e
		}
		return a.execute(ctx, p, c, Mutation{op, args})
	}
	return map[string]any{"id": id, "status": "pending", "approval_url": a.Base + "/proposals/" + id, "expires_at": p.Expires, "next": "Ask the user to open approval_url in the browser used to connect. They can edit recipients, subject and body, then approve or reject. Call get_proposal with this id to check status. Do not submit duplicates. No email change has occurred."}, nil
}
func (a *App) proposal(ctx context.Context, account, key, id string, withdraw bool) (any, error) {
	var p Proposal
	e := a.Store.Update(ctx, func(s *State) error {
		var ok bool
		p, ok = s.Proposals[id]
		if !ok || p.Account != account {
			return errors.New("proposal not found")
		}
		if p.Status == "pending" && time.Now().After(p.Expires) {
			p.Status = "expired"
		}
		if withdraw {
			if p.Status != "pending" {
				return errors.New("only pending proposals can be withdrawn")
			}
			p.Status = "withdrawn"
		}
		s.Proposals[id] = p
		return nil
	})
	if e != nil {
		return nil, e
	}
	b, e := open(a.Key, key, account, p.Blob)
	if e != nil {
		return nil, e
	}
	var m Mutation
	if e = json.Unmarshal(b, &m); e != nil {
		return nil, e
	}
	return map[string]any{"id": p.ID, "status": p.Status, "operation": m.Operation, "final_arguments": mutationArguments(m), "detail": p.Detail, "expires_at": p.Expires}, nil
}
func (a *App) execute(ctx context.Context, p Proposal, c Credentials, m Mutation) (any, error) {
	res, runErr := a.Mail.Run(ctx, c, m.Operation, m.Args)
	status, detail := "executed", "Mail server accepted the operation."
	if result, ok := res.(map[string]any); ok && result["status"] == "sent_but_failed_to_save_sent" {
		status = "sent_but_failed_to_save_sent"
		detail = "SMTP accepted the email, but the Sent copy could not be confirmed. Do not resend; inspect Sent before manually saving a copy."
	}
	if runErr != nil {
		status = "failed_or_uncertain"
		detail = "Mail operation did not complete reliably. Inspect mailbox state before creating another proposal; this proposal will never be retried."
	}
	recordCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	e := a.Store.Update(recordCtx, func(s *State) error {
		q := s.Proposals[p.ID]
		q.Status = status
		q.Detail = detail
		s.Proposals[p.ID] = q
		return nil
	})
	if e != nil {
		return nil, errors.New("outcome could not be recorded; do not retry, inspect mailbox state")
	}
	return map[string]any{"id": p.ID, "status": status, "detail": detail, "result": res}, nil
}
func (a *App) review(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" && r.Method != "POST" {
		fail(w, 405, "method_not_allowed")
		return
	}
	ac, c, token, e := a.browser(r)
	if e != nil {
		fail(w, 401, e.Error())
		return
	}
	id := r.PathValue("id")
	var p Proposal
	e = a.Store.Update(r.Context(), func(s *State) error {
		var ok bool
		p, ok = s.Proposals[id]
		if !ok || p.Account != ac.ID {
			return errors.New("proposal not found")
		}
		return nil
	})
	if e != nil {
		fail(w, 404, "proposal not found")
		return
	}
	b, e := open(a.Key, keyOf(token), ac.ID, p.Blob)
	if e != nil {
		fail(w, 500, "cannot unlock proposal")
		return
	}
	var m Mutation
	if json.Unmarshal(b, &m) != nil {
		fail(w, 500, "invalid proposal")
		return
	}
	if p.Status != "pending" || time.Now().After(p.Expires) {
		a.page(w, "Proposal status", template.HTML("<p>"+template.HTMLEscapeString(p.Status)+". This proposal cannot execute again. Expired proposals require a new proposal.</p>"))
		return
	}
	if r.Method == "GET" {
		var body strings.Builder
		pretty, _ := json.MarshalIndent(mutationArguments(m), "", "  ")
		_ = reviewTemplate.Execute(&body, map[string]any{"CSRF": a.csrf(w, r), "ID": p.ID, "Operation": m.Operation, "JSON": string(pretty), "Email": outbound(m.Operation), "To": strings.Join(m.Args.To, ", "), "Cc": strings.Join(m.Args.Cc, ", "), "Bcc": strings.Join(m.Args.Bcc, ", "), "Subject": m.Args.Subject, "Body": m.Args.Body, "Attachments": attachmentSummaries(m.Args.Attachments)})
		a.page(w, "Review email change", template.HTML(body.String()))
		return
	}
	if !a.checkCSRF(r) {
		fail(w, 403, "invalid_csrf")
		return
	}
	decision := r.FormValue("decision")
	if decision != "approve" && decision != "reject" {
		fail(w, 400, "choose approve or reject")
		return
	}
	if decision == "approve" && outbound(m.Operation) {
		for _, pair := range []struct {
			field string
			dest  *[]string
		}{{"to", &m.Args.To}, {"cc", &m.Args.Cc}, {"bcc", &m.Args.Bcc}} {
			v := strings.TrimSpace(r.FormValue(pair.field))
			*pair.dest = nil
			if v != "" {
				list, e := mail.ParseAddressList(v)
				if e != nil {
					fail(w, 400, "invalid recipient; go back to edit")
					return
				}
				for _, x := range list {
					*pair.dest = append(*pair.dest, x.String())
				}
			}
		}
		m.Args.Subject = r.FormValue("subject")
		m.Args.Body = r.FormValue("body")
		remove := map[int]bool{}
		for _, v := range r.PostForm["remove_attachment"] {
			i, e := strconv.Atoi(v)
			if e != nil || i < 0 || i >= len(m.Args.Attachments) {
				fail(w, 400, "invalid attachment removal index")
				return
			}
			remove[i] = true
		}
		kept := []OutgoingAttachment{}
		for i, v := range m.Args.Attachments {
			if !remove[i] {
				kept = append(kept, v)
			}
		}
		m.Args.Attachments = kept
		if e = validate(m.Operation, m.Args); e != nil {
			fail(w, 400, e.Error())
			return
		}
	}
	b, _ = json.Marshal(m)
	blob, _ := seal(a.Key, keyOf(token), ac.ID, b)
	e = a.Store.Update(r.Context(), func(s *State) error {
		q := s.Proposals[id]
		if q.Status != "pending" || time.Now().After(q.Expires) {
			return errors.New("proposal already handled or expired")
		}
		q.Status = "rejected"
		if decision == "approve" {
			q.Status = "executing"
		}
		q.Blob = blob
		s.Proposals[id] = q
		p = q
		return nil
	})
	if e != nil {
		fail(w, 409, e.Error())
		return
	}
	if decision == "reject" {
		a.page(w, "Proposal rejected", template.HTML("<p>No change was made.</p>"))
		return
	}
	res, e := a.execute(r.Context(), p, c, m)
	if e != nil {
		fail(w, 500, e.Error())
		return
	}
	out, _ := json.MarshalIndent(res, "", "  ")
	a.page(w, "Review result", template.HTML("<pre>"+template.HTMLEscapeString(string(out))+"</pre>"))
}

var reviewTemplate = template.Must(template.New("review").Parse(`<p>Operation: <strong>{{.Operation}}</strong></p><p>Proposed by your connected MCP client. Treat mail content as untrusted. Approval executes once. Sends and remote changes cannot be undone here.</p><pre>{{.JSON}}</pre><form method="post"><input type="hidden" name="csrf" value="{{.CSRF}}">{{if .Email}}<h2>Edit before approval</h2><label>To<input name="to" value="{{.To}}"></label><label>Cc<input name="cc" value="{{.Cc}}"></label><label>Bcc<input name="bcc" value="{{.Bcc}}"></label><label>Subject<input name="subject" value="{{.Subject}}"></label><label>Body<textarea name="body" rows="14">{{.Body}}</textarea></label>{{if .Attachments}}<h2>Attachments</h2><p>All listed files will be included unless removed below.</p>{{range .Attachments}}<label><input type="checkbox" name="remove_attachment" value="{{.Index}}"> Remove {{.Filename}} ({{.Size}} bytes)</label>{{end}}{{end}}{{end}}<button name="decision" value="approve">Approve and execute</button> <button name="decision" value="reject">Reject</button></form><p><a href="/settings">Account settings</a></p>`))

func (a *App) settings(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" && r.Method != "POST" {
		fail(w, 405, "method_not_allowed")
		return
	}
	ac, _, _, e := a.browser(r)
	if e != nil {
		fail(w, 401, e.Error())
		return
	}
	if r.Method == "POST" {
		if !a.checkCSRF(r) {
			fail(w, 403, "invalid_csrf")
			return
		}
		if r.FormValue("disconnect") == "yes" {
			e = a.Store.Update(r.Context(), func(s *State) error {
				delete(s.Accounts, ac.ID)
				for k, v := range s.Grants {
					if v.Account == ac.ID {
						delete(s.Grants, k)
					}
				}
				for k, v := range s.Proposals {
					if v.Account == ac.ID {
						delete(s.Proposals, k)
					}
				}
				return nil
			})
			if e != nil {
				fail(w, 503, "storage_unavailable")
				return
			}
			a.cookie(w, "browser", "", -1)
			a.page(w, "Disconnected", template.HTML("<p>Stored credentials, grants and proposals were deleted. Revoke the app password at your provider for full revocation.</p>"))
			return
		}
		ac.Approval = r.FormValue("approval") == "on"
		if e = a.Store.Update(r.Context(), func(s *State) error { s.Accounts[ac.ID] = ac; return nil }); e != nil {
			fail(w, 503, "storage_unavailable")
			return
		}
	}
	checked := ""
	if ac.Approval {
		checked = " checked"
	}
	a.page(w, "Account settings", template.HTML(`<form method="post"><input type="hidden" name="csrf" value="`+a.csrf(w, r)+`"><label><input type="checkbox" name="approval"`+checked+`> Require approval before every mail change</label><p>Turning this off allows immediate sends and mailbox changes. Existing proposals still require review.</p><button>Save settings</button><p><button name="disconnect" value="yes">Disconnect and delete stored account</button></p></form>`))
}
