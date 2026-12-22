# Fitness — Access & Operations Guide

*(Upload/update this document in the app's Google Drive folder for easy review — NEVER paste actual secret values here.)*

## 1. Live URLs
- **Production UI:** `https://fitness.<domain>`
- **Preview UI:** `https://fitness-preview.<domain>`
- **MCP Endpoint:** `https://fitness.<domain>/mcp`
- **Health Check:** `https://fitness.<domain>/healthz`

## 2. UI Routes & Access
| Route | Purpose |
|---|---|
| `/` | Main Fitness workspace |
| `/assistant` | AI Threads & Confirm/Deny action approvals |
| `/settings` | Theme picker, Connected AI & MCP Clients, Personal Access Tokens |

## 3. Google Cloud OAuth Checklist
- Authorized Redirect URI (Prod): `https://fitness.<domain>/auth/google/callback`
- Authorized Redirect URI (Preview): `https://fitness-preview.<domain>/auth/google/callback`

## 4. Cloudflare Tunnel Checklist
- Public Hostname: `fitness.<domain>` → Service: `http://app:8080`
- Cache Bypass: `/mcp`, `/auth/*`, `/authorize`, `/token`, `/register`, `/.well-known/*`, `/api/*`
- Cloudflare Access: **OFF** on `/mcp` and `/.well-known/*`

## 5. Required Host Environment Variables (`chmod 600`)
- `FITNESS_APP_URL`
- `FITNESS_SESSION_SECRET`
- `FITNESS_GOOGLE_CLIENT_ID`
- `FITNESS_GOOGLE_CLIENT_SECRET`
- `FITNESS_CLOUDFLARE_TUNNEL_TOKEN`
- `FITNESS_AUTH_ALLOWED_EMAILS`
- `FITNESS_AUTH_ADMIN_EMAILS`
- `FITNESS_DB_PASSWORD` / `FITNESS_DB_APP_PASSWORD`
