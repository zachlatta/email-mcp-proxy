# Security model

## At rest

Each connection generates a random 256-bit client key and a separate random account ID. AES-256-GCM keys derive from HMAC-SHA256(server envelope key, versioned context + client key). Fresh nonces protect each credentials/proposal write; account IDs are authenticated additional data. Both independent keys are necessary. Account metadata, proposal status/expiry and client registrations remain visible in Postgres; credentials, recipient lists, subjects and proposal bodies are encrypted.

Access/refresh/code/browser capabilities combine independent random identifiers with the client key. The database stores SHA-256 hashes of complete capabilities, never raw capabilities or client keys. One-time codes are PKCE-bound to an exact registered redirect URI and client ID; refresh tokens rotate, and replay of a consumed refresh token revokes the connection's OAuth token family. Access tokens authorize only MCP, and browser cookies authorize only browser review. An MCP token alone cannot approve or change the approval setting. OAuth revocation removes that client connection's access/refresh grants; disconnect removes credentials, grants and proposals.

## Threat boundaries

* Database theft alone, or database plus envelope-key theft without a client capability, cannot decrypt the encrypted records.
* An access or refresh capability **plus** server key and ciphertext can decrypt its account. Access and refresh capabilities contain the same client key; old stolen capabilities therefore remain relevant to offline decryption even after expiry. Rotation is not forward secrecy.
* A running-server compromise can capture credentials on connect, active tokens/cookies, plaintext during use, or alter approval pages. It can steal/use provider passwords. This design cannot promise that a server hack is harmless. Revoke affected provider app passwords and reconnect from a clean system.
* Browser cookies contain key material and approve actions. Protect browser profiles, HTTPS termination, and client token stores. Losing the browser profile requires reconnecting; there is no server escrow recovery.
* A malicious agent can read mail and propose harmful content; with approval off it can send/change mail directly. Mail content is untrusted. Review recipients (including Bcc), body and operation before approving.
* Remote SMTP and IMAP operations are not atomic with Postgres. Claims prevent repeated execution, but network loss or a process crash can leave uncertain or executing results. Inspect remote state before any replacement proposal.

## Controls

TLS certificate validation is mandatory for IMAP and SMTP. Custom endpoints resolve to public global-unicast addresses and are dialed by the checked IP to prevent DNS rebinding into private networks. SMTP on 587 requires STARTTLS. Connect/register/token/revoke attempts are limited per direct peer IP; forwarded headers are not trusted. Place deployment behind edge abuse controls (especially with a reverse proxy, where peer IP limits are shared).

Browser writes require a SameSite Lax HttpOnly cookie and double-submit CSRF token; supplied Origin must match. HTML escapes untrusted mail and client names. CSP blocks scripts/framing/external resources. Review links contain IDs, not bearer keys. Authorization responses use exact redirects, no-store and no-referrer. No app request/body/access logging is enabled. Configure the reverse proxy not to log authorization query strings, cookies or headers.

Use a dedicated low-privilege Postgres role with TLS, private networking, encrypted backups and limited retention. Keep ENVELOPE_KEY outside the database, back it up separately, and never rotate it by simply replacing the variable: existing records become inaccessible. Key migration needs an active client key or reconnection. Monitor health without collecting tokens or mail. Do not enable protocol debug logging.

There is no external security audit. Before a broad public launch, audit OAuth/client interoperability, abuse limits, retention and cryptography independently. Report security issues privately to the repository owner rather than posting credentials or exploit data in public issues.
