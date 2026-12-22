#!/usr/bin/env bash
set -euo pipefail
APP="fitness"
BACKUP_DIR="/mnt/main/backups/${APP}"
mkdir -p "${BACKUP_DIR}"
TS="$(date -u +%Y%m%dT%H%M%SZ)"
docker compose -f "/mnt/user/appdata/${APP}/ops/compose.yml" --env-file "/mnt/user/appdata/${APP}/env/${APP}.env" \
  exec -T db pg_dump -U "${APP}_owner" "${APP}" | gzip > "${BACKUP_DIR}/${APP}-${TS}.sql.gz"
find "${BACKUP_DIR}" -name "${APP}-*.sql.gz" -mtime +30 -delete
