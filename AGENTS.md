# Agent Guide — Fitness

Built on `modular-web-app-platform` (Go + CSS @layer + SvelteKit 5 + PostgreSQL 16 + Cloudflare Tunnel).

## Invariants
- Never commit personal emails, domains, OAuth secrets, tunnel tokens, or `.env` files.
- Never use `{@html}` or `innerHTML` in `web/src/`.
- Keep platform plumbing inside `modular-web-app-platform`; put custom domain logic in `internal/domain/` and `web/src/routes/`.
- Update `docs/DRIVE_ACCESS_GUIDE.md` and sync it to the app's Google Drive folder whenever UI routes or access instructions change.

## Local Checks
```bash
go vet ./...
go test -race ./...
npm --prefix web run lint && npm --prefix web run check && npm --prefix web run build
```
