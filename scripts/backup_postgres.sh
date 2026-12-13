#!/usr/bin/env bash
set -euo pipefail

# PostgreSQL 每日轮转备份脚本（pg_dump -Fc 自定义压缩格式，默认保留最近 7 天）
# 用法：
#   1. 手动执行：/opt/paper/scripts/backup_postgres.sh
#   2. 定时任务（crontab -e，每天凌晨 03:15 执行）：
#      15 3 * * * /opt/paper/scripts/backup_postgres.sh >> /var/log/paper-pg-backup.log 2>&1
#   3. 可选环境变量（也可放在 ENV_FILE 指定的 .env 中）：
#      BACKUP_DIR=/var/backups/paper-postgres
#      BACKUP_RETENTION_DAYS=7
#      DB_HOST=127.0.0.1 DB_PORT=5432 DB_NAME=paper_checker DB_USER=postgres DB_PASSWORD=...
#      或 DATABASE_URL=postgres://user:pass@127.0.0.1:5432/paper_checker?sslmode=disable

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ENV_FILE="${ENV_FILE:-/opt/paper/.env}"

if [[ -f "$ENV_FILE" ]]; then
  set -a
  # shellcheck disable=SC1090
  source "$ENV_FILE"
  set +a
elif [[ -f "${SCRIPT_DIR}/../.env" ]]; then
  set -a
  # shellcheck disable=SC1091
  source "${SCRIPT_DIR}/../.env"
  set +a
fi

BACKUP_DIR="${BACKUP_DIR:-/var/backups/paper-postgres}"
RETENTION_DAYS="${BACKUP_RETENTION_DAYS:-7}"
DB_HOST="${DB_HOST:-127.0.0.1}"
DB_PORT="${DB_PORT:-5432}"
DB_NAME="${DB_NAME:-paper_checker}"
DB_USER="${DB_USER:-postgres}"

mkdir -p "$BACKUP_DIR"

TIMESTAMP="$(date +%Y%m%d_%H%M%S)"
TARGET_FILE="${BACKUP_DIR}/${DB_NAME}_${TIMESTAMP}.dump"
TMP_FILE="${TARGET_FILE}.tmp"

cleanup() {
  rm -f "$TMP_FILE"
}
trap cleanup EXIT

if ! command -v pg_dump >/dev/null 2>&1; then
  echo "[ERROR] pg_dump 未安装或不在 PATH 中" >&2
  exit 1
fi

echo "[$(date -Is)] 开始备份 PostgreSQL -> ${TARGET_FILE}"

if [[ -n "${DATABASE_URL:-}" ]]; then
  pg_dump "$DATABASE_URL" -Fc --no-owner --no-acl -f "$TMP_FILE"
else
  if [[ -n "${DB_PASSWORD:-}" ]]; then
    export PGPASSWORD="$DB_PASSWORD"
  fi
  pg_dump -h "$DB_HOST" -p "$DB_PORT" -U "$DB_USER" -d "$DB_NAME" -Fc --no-owner --no-acl -f "$TMP_FILE"
fi

if [[ ! -s "$TMP_FILE" ]]; then
  echo "[ERROR] 备份产物为空：${TMP_FILE}" >&2
  exit 1
fi

mv "$TMP_FILE" "$TARGET_FILE"
chmod 600 "$TARGET_FILE"

echo "[$(date -Is)] 备份完成：${TARGET_FILE} ($(du -h "$TARGET_FILE" | awk '{print $1}'))"

if [[ "$RETENTION_DAYS" =~ ^[0-9]+$ ]] && (( RETENTION_DAYS > 0 )); then
  find "$BACKUP_DIR" -type f -name "${DB_NAME}_*.dump" -mtime "+${RETENTION_DAYS}" -delete
  echo "[$(date -Is)] 已清理超过 ${RETENTION_DAYS} 天的历史备份"
fi
