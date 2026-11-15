# Coolify deployment

Choose a public hostname and confirm DNS and the chosen Coolify server before provisioning. This guide uses `email-mcp-proxy.example.com`; replace it with your hostname. No DNS or external resources are created by this repository.

1. Create the public repository, review its complete history for secrets, and push main.
2. In Coolify, provision a dedicated Postgres database on a private network. Create a least-privilege application role. Keep its public port disabled. Arrange encrypted backups and retention independently from the envelope key.
3. Create an application from this repository using its Dockerfile. Internal HTTP port is 8080. Publish only through the HTTPS proxy, without stripping `/mcp` or `.well-known` paths. Redirect HTTP to HTTPS. Allow OAuth callbacks and streamable MCP POST/GET. Never cache these routes.
4. Set environment variables:

| Variable | Value |
|---|---|
| `PUBLIC_URL` | `https://email-mcp-proxy.example.com` (origin only) |
| `DATABASE_URL` | Dedicated Postgres URL; TLS with certificate validation where supported |
| `ENVELOPE_KEY` | 32 cryptographically random bytes, unpadded base64url, generated in a secure secret store |
| `ADDR` | `0.0.0.0:8080` |

5. Run the image once with argument `migrate`, using the same database configuration. The embedded initial migration is idempotent; run it before starting service. Future migrations must be reviewed before deployment.
6. Deploy one replica initially. Set health probe `/healthz` on port 8080. It checks database access. Use request timeouts of at least 90 seconds at the proxy and sufficient body limits for 10 MiB requests (base64 attachments plus body). Set edge rate/connection limits on registration, login and token endpoints and restrict outbound traffic to mail/DNS/Postgres needs. Ensure the app resolves and reaches provider IMAP/SMTP ports.
7. Create the DNS record to the selected Coolify ingress and issue its TLS certificate in the authorized landing step. Check `/healthz`, authorization-server discovery, protected-resource discovery, and unauthenticated `/mcp` (401 with resource_metadata challenge).
8. Connect a real remote MCP client by URL. Use a dedicated test mailbox/app password. Verify Yahoo connect, list/read/attachment, proposal status/withdrawal, editable approval, rejection, read flag, folder operations, approval toggle, refresh and disconnect. Only send to a test recipient you control. Verify one approved send arrives exactly once.
9. Check proxy/application logs for accidental query-string/token exposure. Disable authorization query/header/cookie logging. Do not capture mail bodies in monitoring. Remove test accounts and revoke test app passwords.

## Local database tests

Use a dedicated disposable Postgres database, never production. `TEST_DATABASE_URL` runs the embedded migration and inserts/removes a random test account in that database. Without it, the Postgres test skips with instructions. In-process TLS IMAP/SMTP and HTTP MCP tests do not need containers, a database or real provider credentials.

## Rollback and incidents

Redeploy the previous image against the unchanged v1 schema. Preserve ENVELOPE_KEY securely. If a process dies during execution, leave the proposal as executing: inspect the provider mailbox before replacing it. Never reset executing proposals to pending automatically. During compromise, stop traffic, revoke provider app passwords, invalidate OAuth connections, rotate infrastructure credentials and rebuild; rotating only the envelope key is insufficient.
