#!/usr/bin/env bash
set -euo pipefail
APP="fitness"
docker compose -f "/mnt/user/appdata/${APP}/ops/compose.yml" --env-file "/mnt/user/appdata/${APP}/env/${APP}.env" pull
docker compose -f "/mnt/user/appdata/${APP}/ops/compose.yml" --env-file "/mnt/user/appdata/${APP}/env/${APP}.env" up -d
