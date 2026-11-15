# Repository guidelines

Use Go and gofmt. Write a failing behavioral test before implementation, then refactor with tests green. Run `make test` and exercise MCP over HTTP before finishing.

This repository is public. Never commit credentials, tokens, personal mail, internal reports, private URLs, or .factory-scratch/. Review staged files and the full diff before committing.

All mail mutations must go through the proposal service. Browser review requires an independent browser session; an MCP bearer token must never authorize approval. Keep approval on by default. Never log passwords, authorization codes, cookies, bearer tokens, or mail content. Preserve TLS verification and public-address-only outbound dialing.

Use UIDs plus UIDVALIDITY, never sequence numbers as durable message references. Reads must use BODY.PEEK. Sending is not idempotent: uncertain outcomes must never be retried automatically.

Commit verified work on main. Publishing and deployment require their own authorized workflow step.
