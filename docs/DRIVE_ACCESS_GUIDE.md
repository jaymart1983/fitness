# Fitness — Access & Operations Guide

> **Security Note:** This guide contains **zero secret values** — only URLs, webhook paths, OAuth redirect URIs, and required host environment variable names (`chmod 600`).

---

## 1. Live URLs & Endpoints

| Purpose | URL |
|---|---|
| **Production PWA** | `https://fitness.example.com` |
| **Preview / Testing PWA** | `https://fitness-preview.example.com` |
| **MCP Endpoint (Streamable HTTP)** | `https://fitness.example.com/mcp` |
| **Health Check** | `https://fitness.example.com/healthz` |
| **Telnyx Inbound SMS/WhatsApp Webhook** | `https://fitness.example.com/webhooks/comms/sms` |
| **Telnyx Inbound Email Webhook (`email.received`)** | `https://fitness.example.com/webhooks/comms/email` |
| **WebRTC Signaling WebSocket** | `wss://fitness.example.com/ws/rtc/{callID}` |

---

## 2. Key UI Routes & Capabilities

| Route | Purpose |
|---|---|
| `/` | Dashboard, role switcher (`Trainer` / `Client`), upcoming sessions, live video call button |
| `/workouts` | Workout Library + **Multi-Clip Video Studio** (record/import clips, stitch, trim, timed text overlays, voiceover, export) |
| `/programs` | Multi-week training programs & client calendar scheduler |
| `/equipment` | **Zero-Typing Client Equipment Profile** (upload gym photos/walkthrough video → Gemini multimodal parses equipment) |
| `/chat` | Real-time Trainer↔Client Chat (with Telnyx SMS/Email/WhatsApp reply sync), **Trainer AI Copilot** (draft-and-approve + per-client auto-reply toggle), and **Form Check Uploads & AI Evaluation** |
| `/reminders` | Recurring SMS, Email (All-in-One Telnyx), and PWA Push reminders for sessions, hydration, and nutrition |
| `/settings` | Connected AI & MCP Clients, Personal Access Tokens (`fitness_pat_*`) |

---

## 3. Google Cloud OAuth Setup

Add these Authorized Redirect URIs to the shared **Homelab Google OAuth 2.0 Web Client** (`HOMELAB_GOOGLE_CLIENT_ID`):
- **Authorized JavaScript Origin:** `https://fitness.example.com`
- **Authorized Redirect URIs:**
  - `https://fitness.example.com/auth/google/callback`
  - `https://fitness.example.com/api/comms/gmail/callback` *(for optional Trainer "Connect Gmail")*
  - `https://fitness-preview.example.com/auth/google/callback`

---

## 4. Cloudflare Tunnel & Rules Checklist

- **Tunnel Ingress:** `fitness.example.com` → `http://app:8080` (zero published host ports)
- **Cache Bypass Paths:** `/mcp`, `/auth/*`, `/authorize`, `/token`, `/register`, `/revoke`, `/.well-known/*`, `/api/*`, `/api/events/stream`, `/ws/*`, `/webhooks/*`
- **Cloudflare Access:** Do NOT place Cloudflare Access in front of `/mcp`, `/.well-known/*`, or `/webhooks/*`
- **Cloudflare Calls TURN (Optional for strict gym Wi-Fi):** Create a TURN Key in Cloudflare Dashboard → Calls → TURN, then set `FITNESS_RTC_TURN_TOKEN_ID` and `FITNESS_RTC_TURN_API_TOKEN`

---

## 5. Required Host Environment Variables (`/mnt/user/appdata/fitness/env/fitness.env`, `chmod 600`)

```bash
FITNESS_APP_URL=https://fitness.example.com
FITNESS_SESSION_SECRET=          # >= 32 random bytes
HOMELAB_GOOGLE_CLIENT_ID=        # Shared Homelab Google OIDC Client ID
HOMELAB_GOOGLE_CLIENT_SECRET=    # Shared Homelab Google OIDC Client Secret
FITNESS_AUTH_ALLOWED_EMAILS=     # Seed from /path/to/auth-allowlist.env + trainer email
FITNESS_AUTH_ADMIN_EMAILS=
FITNESS_DB_PASSWORD=             # fitness_owner (migrations & backups)
FITNESS_DB_APP_PASSWORD=         # fitness_app (least-privilege runtime)
FITNESS_CLOUDFLARE_TUNNEL_TOKEN=
FITNESS_GEMINI_API_KEY=          # Multimodal equipment scan, form check & trainer AI drafts

# All-in-One Telnyx (SMS, MMS, WhatsApp, and Email under 1 API key)
FITNESS_COMMS_SMS_PROVIDER=telnyx
FITNESS_COMMS_EMAIL_PROVIDER=telnyx
FITNESS_TELNYX_API_KEY=
FITNESS_TELNYX_FROM_NUMBER=      # E.164 e.g. +15551234567
FITNESS_TELNYX_FROM_EMAIL=       # e.g. coach@fitness.example.com
FITNESS_TELNYX_PUBLIC_KEY=       # Ed25519 Public Key from Telnyx Mission Control -> Keys & Credentials

# Optional WebRTC TURN (Cloudflare Calls TURN)
FITNESS_RTC_TURN_TOKEN_ID=
FITNESS_RTC_TURN_API_TOKEN=
```

---

## 6. Unraid Deployment & Backup Paths

- **Compose Stack:** `/mnt/user/appdata/fitness/ops/compose.yml`
- **Env File (`chmod 600`):** `/mnt/user/appdata/fitness/env/fitness.env`
- **NVMe Postgres Data:** `/mnt/cache/appdata/fitness/pgdata`
- **SSD Media (Workout Videos & Form Checks):** `/mnt/main/data/fitness`
- **Backups:** `/mnt/main/backups/fitness`
