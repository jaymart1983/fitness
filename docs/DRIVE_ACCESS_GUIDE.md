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
| `/` | Dashboard, **Client 4-Step Account Setup Checklist** (Profile, Goals, Health Concerns + Privacy Notice, My Gym) & Assigned Trainer banner (unlinked clients stay focused on Home, My Gym, and Messages until matched), selected client profile with **Trainer-only Client Notes**, upcoming sessions (with quick In-Person launch), active workout auto-launch, and live video call button |
| `/worklist` | **Trainer Work List** (trainer/admin-only): next 7–14 day queue of upcoming workouts to review before completion, unanswered Email/SMS/Chat messages, 90-day program reviews due, and pending form checks / equipment scans |
| `/messages` | Omnichannel Trainer↔Client messaging (In-App Chat, Telnyx SMS, Email), **Pre-Match Intake Chat** for unlinked clients (routed to Admin/Trainer Matching queue and transferred seamlessly on match), scheduled broadcasts, and AI coaching drafts |
| `/program` | Reverse-chronological training program timeline, client goals, and recurring session rules |
| `/schedule` | Monthly calendar & list schedule, **Trainer In-Person Training Mode** (on-the-fly add/remove & set logging), client flexible exercise add & skip-with-reason, GPS gym check-in, and AI self-scheduled workouts |
| `/workouts` | Global/private Workout Library + **Multi-Clip Video Studio** (record/import clips, stitch, trim, timed text overlays, voiceover, export) |
| `/equipment` | **Client "My Gym" Workspace** (Commercial/Home toggle, **Local Gym Search autocomplete**, address/GPS, catalog equipment picker + custom items, uploaded/recorded gym photos & walkthrough videos, optional AI scanner) & Trainer/Admin Global/Override Equipment Catalog |
| `/account` | Single-source-of-truth Personal Profile (display name, phone, address, about me, selectable/auto-detected timezone), notification inbox, Messaging & Notification Preferences (channel opt-outs & chat mirroring), security login history, and connected Gmail |
| `/admin` | **Administrator Console** (admin-only nav item): view Trainer & Client directories, provision Trainer/Client/Support accounts, and manage trainer-client assignments |
| `/settings` | Connected AI & MCP Clients, Personal Access Tokens (`fitness_pat_*`) |

---

## 3. Google Cloud OAuth Setup

Add these Authorized Redirect URIs to the shared **Google OAuth 2.0 Web Client** (`HOMELAB_GOOGLE_CLIENT_ID`):
- **Authorized JavaScript Origin:** `https://fitness.example.com`
- **Authorized Redirect URIs:**
  - `https://fitness.example.com/auth/google/callback`
  - `https://fitness.example.com/api/comms/gmail/callback` *(for optional Trainer "Connect Gmail")*
  - `https://fitness-preview.example.com/auth/google/callback`
- **Open Self-Registration Prerequisite (`FITNESS_AUTH_ALLOW_PUBLIC_SIGNUP=true`):**
  - The Google Cloud **OAuth Consent Screen** MUST be **Published ("In Production")** so non-Test-User Gmail accounts can sign in and self-register.
  - Both `FITNESS_TURNSTILE_SITE_KEY` and `FITNESS_TURNSTILE_SECRET_KEY` are **required** when `FITNESS_AUTH_ALLOW_PUBLIC_SIGNUP=true` (fail-closed startup guard).
  - Self-registered Google-verified users are inserted into `auth.users` with canonical role `member` and automatically created in `fitness.profiles` as `client` (`unlinked = true`), appearing under **Unlinked Clients** for Trainers/Admins to claim.
- **Email + Password Registration (`FITNESS_AUTH_PASSWORD_ENABLED=true`):**
  - Allows any non-Google email user to register and sign in with PBKDF2-SHA256 passwords after proving email ownership via a single-use verification link or 6-digit code delivered through the live **Telnyx Email (`comms`)** integration.
  - Requires Cloudflare Turnstile (`FITNESS_TURNSTILE_SITE_KEY` + `FITNESS_TURNSTILE_SECRET_KEY`) and live Telnyx email env vars (`FITNESS_TELNYX_API_KEY`, `FITNESS_TELNYX_FROM_EMAIL`).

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
HOMELAB_GOOGLE_CLIENT_ID=        # Google OIDC Client ID
HOMELAB_GOOGLE_CLIENT_SECRET=    # Google OIDC Client Secret
FITNESS_AUTH_ALLOWED_EMAILS=     # Comma-separated allowed user, trainer, and admin emails (optional when FITNESS_AUTH_ALLOW_PUBLIC_SIGNUP=true and FITNESS_AUTH_ADMIN_EMAILS is set)
FITNESS_AUTH_ADMIN_EMAILS=       # Comma-separated initial Administrator emails (grants Fitness admin role automatically on login)
FITNESS_AUTH_ALLOW_PUBLIC_SIGNUP=false # Set to true (requires Turnstile keys + Google OAuth Consent Screen Published 'In Production') to allow any verified Google account to self-register as an unlinked Fitness client
FITNESS_AUTH_PASSWORD_ENABLED=false    # Set to true (requires Turnstile keys + Telnyx email) to enable email verification (link + 6-digit code) + PBKDF2 password sign-in/registration
FITNESS_AUTH_PASSKEY_ENABLED=false     # Set to true to enable discoverable FIDO2/WebAuthn passkeys (Bitwarden / Face ID / Touch ID / YubiKey)
FITNESS_AUTH_EMAIL_OTP_ENABLED=false   # Set to true (requires Telnyx email) to enable passwordless email 6-digit code / magic-link sign-in
FITNESS_AUTH_SMS_OTP_ENABLED=false     # Set to true (requires Telnyx SMS) to enable passwordless SMS 6-digit code sign-in
FITNESS_AUTH_TOTP_ENABLED=false        # Set to true to enable optional RFC 6238 TOTP authenticator app MFA + recovery codes in /account
FITNESS_AUTH_DEFAULT_ROLE=member # Canonical auth.users base role (must remain 'member'; Fitness profiles default non-admins to 'client')
FITNESS_ADMIN_EMAILS=            # Optional additional comma-separated Fitness Administrator emails (same auto-promotion)
FITNESS_AUTH_SSO_TRUSTED_ISSUERS= # Optional comma-separated trusted Ed25519 SSO issuer origins for /auth/sso/handoff
FITNESS_AUTH_SSO_ALLOWED_TARGETS= # Optional comma-separated peer app origins for admin-only App Switcher SSO launch
FITNESS_AUTH_SSO_APPS=           # Optional JSON array of peer apps for admin-only App Switcher (never exposed to Trainers/Clients/Support)
FITNESS_AUTH_SSO_ISSUER_ENABLED=false
FITNESS_TURNSTILE_SITE_KEY=      # Optional Cloudflare Turnstile site key for human sign-in (/auth/google/start only)
FITNESS_TURNSTILE_SECRET_KEY=    # Optional Cloudflare Turnstile secret key (never enforced on /mcp or /.well-known/*)
FITNESS_DB_PASSWORD=             # fitness_owner (migrations & backups)
FITNESS_DB_APP_PASSWORD=         # fitness_app (least-privilege runtime)
FITNESS_CLOUDFLARE_TUNNEL_TOKEN=
AI_PROVIDER=auto                 # auto (default: agy bridge with Gemini fallback) | agy | gemini
AI_BRIDGE_URL=                   # Optional internal agy-chat-bridge URL (e.g. http://agy-homelab:8787)
AI_BRIDGE_TOKEN=                 # Optional Bearer token for AI_BRIDGE_URL
FITNESS_GEMINI_API_KEY=          # Fallback / standalone Gemini key for multimodal scan, form check & AI drafts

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
