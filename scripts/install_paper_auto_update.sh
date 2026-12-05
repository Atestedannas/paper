#!/usr/bin/env bash
set -euo pipefail
[[ "$(id -u)" == 0 ]] || { echo 'Run with sudo' >&2; exit 1; }
root=$(cd "$(dirname "$0")/.." && pwd)
install -d -m 0755 /usr/local/lib/paper-update
install -m 0755 "$root/scripts/paper-auto-update.sh" "$root/scripts/deploy_backend_systemd.sh" /usr/local/lib/paper-update/
if [[ ! -f /etc/paper-update.conf ]]; then
  install -m 0600 "$root/deploy/paper-update.conf.example" /etc/paper-update.conf
fi
install -m 0644 "$root/deploy/paper-update.service" "$root/deploy/paper-update.timer" /etc/systemd/system/
systemctl daemon-reload
echo 'Installed. Review /etc/paper-update.conf, run systemctl start paper-update, then enable the timer after success.'
