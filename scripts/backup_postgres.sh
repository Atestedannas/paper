#!/usr/bin/env bash
set -euo pipefail

# PostgreSQL 每日轮转备份脚本（pg_dump -Fc 自定义压缩格式，默认保留最近 7 天）
# 用法：
#   1. 手动执行：/opt/paper/scripts/backup_postgres.sh
#   2. 定时任务（crontab -e，每天凌晨 03:15 执行）：
#      15 3 * * * /opt/paper/scripts/backup_postgres.sh >> /var/log/paper-pg-backup.log 2>&1
#   3. 备份方式：在 PostgreSQL 容器内执行 pg_dump，经 stdout 重定向落盘到宿主
#      （宿主无需安装 pg_dump；容器用户/库名默认读容器 POSTGRES_USER/POSTGRES_DB）
#   4. 可选环境变量（也可放在 ENV_FILE 指定的 .env 中）：
#      PG_CONTAINER=paper-postgres
#      BACKUP_DIR=/var/backups/paper-postgres
#      BACKUP_RETENTION_DAYS=7
#      DB_NAME=paper_checker DB_USER=user_SjWY7y（留空则自动读容器环境变量）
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
PG_CONTAINER="${PG_CONTAINER:-paper-postgres}"

# 容器是否可用（数据库实际运行在 Docker 内）
if ! command -v docker >/dev/null 2>&1; then
  echo "[ERROR] docker 命令不可用，无法访问 PostgreSQL 容器" >&2
  exit 1
fi
if ! docker inspect "$PG_CONTAINER" >/dev/null 2>&1; then
  echo "[ERROR] PostgreSQL 容器不存在：${PG_CONTAINER}" >&2
  exit 1
fi
if ! docker exec "$PG_CONTAINER" pg_dump --version >/dev/null 2>&1; then
  echo "[ERROR] 容器 ${PG_CONTAINER} 内 pg_dump 不可用" >&2
  exit 1
fi

# 库名/用户名默认从容器环境变量读取（线上 .env 不含 DB_* 配置）
DB_NAME="${DB_NAME:-$(docker exec "$PG_CONTAINER" printenv POSTGRES_DB 2>/dev/null || true)}"
DB_USER="${DB_USER:-$(docker exec "$PG_CONTAINER" printenv POSTGRES_USER 2>/dev/null || true)}"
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

echo "[$(date -Is)] 开始备份 PostgreSQL(容器 ${PG_CONTAINER}, 库 ${DB_NAME}, 用户 ${DB_USER}) -> ${TARGET_FILE}"

# 容器内 pg_dump 输出到 stdout，由宿主重定向落盘（避开容器内路径与宿主路径不一致）
if [[ -n "${DATABASE_URL:-}" ]]; then
  docker exec "$PG_CONTAINER" pg_dump "$DATABASE_URL" -Fc --no-owner --no-acl > "$TMP_FILE"
else
  docker exec "$PG_CONTAINER" pg_dump -U "$DB_USER" -d "$DB_NAME" -Fc --no-owner --no-acl > "$TMP_FILE"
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
