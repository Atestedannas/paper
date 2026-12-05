#!/usr/bin/env bash
# Runs on the production Linux server. Configuration is a root-owned shell file.
set -Eeuo pipefail
CONFIG="${PAPER_UPDATE_CONFIG:-/etc/paper-update.conf}"
[[ -f "$CONFIG" ]] || { echo "Missing $CONFIG" >&2; exit 1; }
source "$CONFIG"
: "${BACKEND_REPO:?}" "${BACKEND_BRANCH:?}" "${DEPLOY_DIR:?}"
STATE_DIR="${STATE_DIR:-/var/lib/paper-update}"
export DEPLOY_DIR SERVICE_NAME SERVER_PORT HEALTH_URL HEALTH_RETRIES
export GIT_TERMINAL_PROMPT=0
mkdir -p "$STATE_DIR"
exec 9>"$STATE_DIR/update.lock"
flock -n 9 || { echo 'Another update is running'; exit 0; }
for tool in git go curl systemctl tar; do command -v "$tool" >/dev/null; done

# Bare caches contain source only; every build uses a fresh archive.
fetch_commit() {
  local name="$1" url="$2" branch="$3" repo="$STATE_DIR/$1.git"
  git check-ref-format "refs/heads/$branch" >/dev/null
  if [[ ! -d "$repo" ]]; then git init --bare "$repo" >&2; fi
  git -C "$repo" fetch --no-tags "$url" "+refs/heads/$branch:refs/heads/deploy" >&2
  git -C "$repo" rev-parse refs/heads/deploy
}
backend=$(fetch_commit backend "$BACKEND_REPO" "$BACKEND_BRANCH")
frontend=disabled
if [[ -n "${FRONTEND_REPO:-}" ]]; then
  command -v pnpm >/dev/null
  frontend=$(fetch_commit frontend "$FRONTEND_REPO" "${FRONTEND_BRANCH:-main}")
fi
desired="$backend $frontend"
if [[ -f "$STATE_DIR/success" && "$(cat "$STATE_DIR/success")" == "$desired" ]]; then
  echo 'Already up to date'; exit 0
fi
work=$(mktemp -d "$STATE_DIR/build.XXXXXX")
trap 'rm -rf -- "$work"' EXIT
mkdir -p "$work/backend" "$work/artifact/config" "$work/artifact/uploads"
git -C "$STATE_DIR/backend.git" archive "$backend" | tar -x -C "$work/backend"
(
  cd "$work/backend"
  go test ./internal/eval ./internal/middleware ./internal/handler ./internal/service ./cmd/server
  CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o "$work/artifact/paper-server" ./cmd/server
)
cp "$work/backend/config/casbin_model.conf" "$work/artifact/config/"
if [[ -f "$work/backend/uploads/template.docx" ]]; then
  cp "$work/backend/uploads/template.docx" "$work/artifact/uploads/"
fi
if [[ "$frontend" != disabled ]]; then
  mkdir "$work/frontend"
  git -C "$STATE_DIR/frontend.git" archive "$frontend" | tar -x -C "$work/frontend"
  (cd "$work/frontend"; pnpm install --frozen-lockfile; pnpm run build)
  [[ -s "$work/frontend/dist/index.html" ]]
  # Only static output belongs here; never replace backend runtime directories.
  while IFS= read -r item; do
    case "$item" in assets|fonts|index.html|*.png|*.svg|*.ico|robots.txt|*.webmanifest) ;;
      *) echo "Unsupported frontend output: $item" >&2; exit 1;;
    esac
  done < <(find "$work/frontend/dist" -mindepth 1 -maxdepth 1 -printf '%f\n')
  [[ -z "$(find "$work/frontend/dist" -type l -print -quit)" ]]
fi
# Use the reviewed installed deploy helper, not a script fetched during this run.
bash /usr/local/lib/paper-update/deploy_backend_systemd.sh "$work/artifact/paper-server"
if [[ "$frontend" != disabled ]]; then
  # Retain hashed old assets for browsers still using the previous HTML.
  umask 0022
  for item in "$work/frontend/dist"/* "$work/frontend/dist"/.[!.]*; do
    [[ -e "$item" ]] || continue
    [[ "$(basename "$item")" == index.html ]] && continue
    cp -R --preserve=mode -- "$item" "$DEPLOY_DIR/"
  done
  install -m 0644 "$work/frontend/dist/index.html" "$DEPLOY_DIR/.index.html.new"
  mv -f "$DEPLOY_DIR/.index.html.new" "$DEPLOY_DIR/index.html"
fi
printf '%s\n' "$desired" >"$STATE_DIR/success.new"
mv "$STATE_DIR/success.new" "$STATE_DIR/success"
echo "Deployment successful: $desired"
