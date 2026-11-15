# Email MCP Proxy

A Go remote MCP server that connects an AI client to IMAP and SMTP. Yahoo is the default provider. Mail changes require browser approval by default, including draft saves, flags and folder operations. Humans can edit To, Cc, Bcc, subject and body before approving a send, reply, forward or draft.

## Connect

1. Deploy with Postgres and HTTPS using [the deployment guide](docs/deploy.md).
2. Add `https://YOUR_HOST/mcp` as a remote MCP server in your client. The server supports Streamable HTTP and OAuth authorization-server/resource discovery, dynamic public-client registration, S256 PKCE, authorization codes and rotating refresh tokens.
3. The client's OAuth flow opens **Connect your email**. Choose Yahoo (default) or another provider, enter your full email address and an app password. Custom servers use IMAP TLS on 993 and SMTP TLS on 465 or STARTTLS on 587. Both logins must succeed before connecting.
4. Leave **Require my approval** checked. Keep this browser session: approval links require the browser used to connect. `/settings` toggles approval and disconnects/deletes stored credentials. Each new connection has independent credentials, settings and proposals.
5. Ask your agent to list folders and messages. A mutation normally returns `status: pending`, `approval_url`, and precise next steps. Open the link, edit if needed, then approve or reject. The agent uses `get_proposal` to learn the final status and edited arguments, or `withdraw_proposal` to cancel a pending request.

Approval pages expire after seven days. Browser and refresh sessions last 30 days; access tokens last one hour. Lost browser sessions cannot be recovered from database contents: reconnect and create a new proposal. Revocation invalidates all OAuth grants for that connection/client. Disconnect also deletes its proposals. Revoke the provider app password when retiring the connection.

## Tools

| Tools | Behavior |
|---|---|
| `list_folders` | Exact mailbox names for destinations |
| `list_messages` | TEXT search, compact summaries, 20 default/50 maximum, UID cursor paging |
| `read_message`, `download_attachment` | BODY.PEEK reads, decoded headers/text, HTML link targets, MIME attachment metadata/base64 |
| `send_email`, `reply`, `reply_all`, `forward` | Text plus MIME attachments; reply derives recipients and threading; reply-all removes self/duplicates; forward includes original attachments |
| `save_draft` | Append a draft to an explicit destination mailbox |
| `move_message`, `copy_message`, `trash_message` | Explicit destinations; moving requires UID MOVE |
| `set_flag`, `mark_read` | Set/clear flags or read state |
| `create_folder`, `rename_folder`, `delete_folder` | Reviewed folder changes; INBOX deletion refused |
| `get_proposal`, `withdraw_proposal` | Poll human edits/results or withdraw a pending proposal |

Message operations require `uid` and `uid_validity` from `list_messages`, plus the same `folder`. Cursor `next_before_uid: 0` ends paging. Reading never marks a message read. For example:

```json
{"folder":"INBOX","uid":42,"uid_validity":123456}
```

With approval disabled, mutation tools execute immediately and still create an audit/proposal record. `executed` means the mail server accepted the operation, not guaranteed end delivery. `failed_or_uncertain` means inspect mailbox state before proposing another change. Execution is claimed durably before contacting the mail server; retries of the approval page never send again. A process crash may leave `executing` indefinitely. Do not retry uncertain sends automatically.

All five outbound tools accept `attachments`, an array of `{filename, content_type, data_base64}`. Use standard base64; MIME type defaults to `application/octet-stream`. Limits: 10 files, 1 MiB decoded per file, 5 MiB decoded total, plus a 1 MiB text body. Forwarding snapshots original attachment bytes into the proposal alongside supplied attachments. Approval shows names and decoded sizes and lets the human remove files. Poll results return attachment metadata rather than large base64 payloads. Encrypted proposals retain their final attachment bytes after execution; disconnect deletes the account's proposals. Files removed during review are omitted from the stored final proposal.

After successful SMTP submission, the app saves the exact message to the IMAP mailbox flagged `\Sent`; if none is flagged it uses an existing Sent, Sent Messages or Sent Items folder. It checks Message-ID before APPEND to avoid an existing copy and never retries an ambiguous APPEND. Gmail SMTP [automatically saves Sent copies](https://support.google.com/mail/answer/78892?hl=en), so the app skips APPEND for Gmail. If submission succeeded but Sent storage failed, the terminal status is `sent_but_failed_to_save_sent`: **the email was sent; do not resend**. Inspect Sent before manually saving a copy. This status persists through proposal polling and approval replay cannot submit it again.

Incoming HTML link targets appear in `links` as `{text, url}`, including when a text/plain alternative is present. Common legacy charsets are decoded to UTF-8 for bodies and encoded headers, including Latin-1, Windows-1252 and Shift_JIS.

## Provider notes

The connect page includes presets and links to official app-password instructions for Yahoo, Gmail, iCloud, AOL, Fastmail and Zoho. Availability depends on provider account policies and plans. Google app passwords require 2-Step Verification and are unavailable for some managed/protected accounts. Fastmail Basic does not support IMAP. Zoho regional hosts may require Custom.

Outlook/Hotmail appears as an informational preset: Microsoft requires provider OAuth2 for IMAP and does not support this app-password flow. Provider OAuth is a follow-up; the app refuses Microsoft password connections. Remote MCP OAuth authenticates clients to this proxy and is separate from provider OAuth.

## Security

Credentials and proposal bodies are AES-256-GCM encrypted using a key derived from both the server envelope secret and a random client-held key. The latter travels in access/refresh capabilities and an independent HttpOnly browser session cookie. Only capability hashes are stored. A database plus configuration backup cannot unlock inactive accounts without a client capability. This does **not** make a live server compromise harmless: the app sees submitted credentials and active capabilities in memory. See [SECURITY.md](SECURITY.md) for boundaries and operational requirements.

## Development

Use Go 1.26.4 or later:

```sh
make test
make build
go test -v ./internal/proxy -run TestRealMailAndMCPHTTP
TEST_DATABASE_URL='postgres://localhost/disposable_proxy_test?sslmode=disable' make test
```

`make test` checks formatting, vets, and runs race-enabled tests. The HTTP MCP integration uses in-process TLS IMAP/SMTP servers, actual protocol clients, and a verified test CA. It exercises discovery of tools, listing/reading, stale UID errors, pending/withdrawn proposals and immediate SMTP execution. Browser tests cover OAuth/PKCE/replay, independent review sessions and edited approval. Postgres tests migrate a **dedicated disposable database** and skip explicitly when `TEST_DATABASE_URL` is unset.

## Current limits

Outgoing bodies are plain text with optional MIME attachments; HTML-only incoming messages have a text fallback. Attachment responses and incoming messages are limited to 10 MiB; search uses standard IMAP SEARCH, so very large mailboxes may have expensive server-side searches. No permanent message expunge, provider OAuth, multi-account picker or session recovery. Browser approvals have been tested through HTTP, not a graphical browser. Real Yahoo/Gmail and Claude/ChatGPT account connections still need deployment acceptance testing.

Storage is a transactionally locked JSONB state row for a small deployment, with encrypted payloads and hashed capabilities. It is not intended for large multi-tenant loads: registration is capped and edge rate limits are required. Expired grants are invalidated by expiry checks; there is no background retention purge yet. Keep database backups private and set a retention policy.
