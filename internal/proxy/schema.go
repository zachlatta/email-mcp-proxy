package proxy

import "strings"

func mailSchema(name string) map[string]any {
	fields := map[string]string{
		"list_folders": "", "list_messages": "folder query before_uid limit", "read_message": "folder uid uid_validity", "download_attachment": "folder uid uid_validity attachment",
		"send_email": "to cc bcc subject body", "reply": "folder uid uid_validity body", "reply_all": "folder uid uid_validity body", "forward": "folder uid uid_validity to cc bcc body",
		"save_draft": "destination to cc bcc subject body", "move_message": "folder uid uid_validity destination", "copy_message": "folder uid uid_validity destination", "trash_message": "folder uid uid_validity destination",
		"set_flag": "folder uid uid_validity flag enabled", "mark_read": "folder uid uid_validity enabled", "create_folder": "folder", "rename_folder": "folder destination", "delete_folder": "folder",
	}
	required := map[string]string{"read_message": "uid uid_validity", "download_attachment": "uid uid_validity attachment", "reply": "uid uid_validity body", "reply_all": "uid uid_validity body", "forward": "uid uid_validity", "save_draft": "destination", "move_message": "uid uid_validity destination", "copy_message": "uid uid_validity destination", "trash_message": "uid uid_validity destination", "set_flag": "uid uid_validity flag enabled", "mark_read": "uid uid_validity enabled", "create_folder": "folder", "rename_folder": "folder destination", "delete_folder": "folder"}
	descriptions := map[string]string{"folder": "Exact IMAP mailbox name; defaults to INBOX for message operations", "uid": "Message UID returned by list_messages", "uid_validity": "Mailbox UIDVALIDITY from list_messages; stale values are refused", "query": "IMAP TEXT search; empty matches all messages", "before_uid": "Pagination cursor: next_before_uid from previous page", "limit": "Page size 1-50; default 20", "destination": "Exact destination mailbox from list_folders (or new name for rename)", "to": "To email addresses", "cc": "Cc email addresses", "bcc": "Bcc email addresses (not included in SMTP headers)", "subject": "Subject, no newlines", "body": "Plain text email body, maximum 1 MiB", "flag": "Seen, Flagged, Answered or Draft", "enabled": "true sets flag/read; false clears flag/marks unread", "attachment": "1-based attachment index from read_message"}
	props := map[string]any{}
	for _, f := range strings.Fields(fields[name]) {
		typ := "string"
		switch f {
		case "uid", "uid_validity", "before_uid", "limit", "attachment":
			typ = "integer"
		case "enabled":
			typ = "boolean"
		case "to", "cc", "bcc":
			typ = "array"
		}
		p := map[string]any{"type": typ, "description": descriptions[f]}
		if typ == "array" {
			p["items"] = map[string]string{"type": "string"}
		}
		if f == "flag" {
			p["enum"] = []string{"Seen", "Flagged", "Answered", "Draft"}
		}
		props[f] = p
	}
	return map[string]any{"type": "object", "additionalProperties": false, "properties": props, "required": strings.Fields(required[name])}
}
