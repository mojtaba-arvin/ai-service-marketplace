#!/usr/bin/env bash
set -Eeuo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
command -v docker >/dev/null
command -v python3 >/dev/null

docker compose up -d --wait postgres
DB_SUFFIX="$(python3 -c 'import uuid; print(uuid.uuid4().hex[:12])')"
DB_NAME="growth_e2e_${DB_SUFFIX}"
DATABASE_URL="postgres://marketplace:marketplace@localhost:5432/${DB_NAME}?sslmode=disable"
DB_CREATED=0

cleanup() {
  local status=$?
  trap - EXIT INT TERM
  if [[ "$DB_CREATED" == "1" ]]; then
    docker compose exec -T postgres dropdb -U marketplace --if-exists "$DB_NAME" >/dev/null 2>&1 || true
  fi
  exit "$status"
}
trap cleanup EXIT INT TERM

DB_CREATED=1
docker compose exec -T postgres createdb -U marketplace "$DB_NAME"
DATABASE_URL="$DATABASE_URL" bash "$ROOT/scripts/e2e-browser.sh"
