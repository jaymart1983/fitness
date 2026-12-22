# Setup Guide — Fitness

1. Create a dedicated Google OAuth 2.0 Web Client with redirect URI `https://fitness.<your-domain>/auth/google/callback`.
2. Create a dedicated Cloudflare Tunnel routing `fitness.<your-domain>` to `http://app:8080` with cache bypass on `/mcp`, `/auth/*`, `/authorize`, `/token`, `/register`, `/.well-known/*`, `/api/*`.
3. Populate `/mnt/user/appdata/fitness/env/fitness.env` (`chmod 600`) from `ops/env/app.env.example`.
4. Run `ops/deploy.sh`.
