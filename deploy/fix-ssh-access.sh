#!/usr/bin/env bash
# 在服务器上以 root 执行，诊断并解除对当前开发机出口 IP 的 SSH 封锁。
# 用法: bash fix-ssh-access.sh [客户端IP]
# 默认客户端 IP: 23.186.200.84（本次开发机出口 IP）
set -uo pipefail

CLIENT_IP="${1:-23.186.200.84}"
echo "========================================="
echo "  SSH 访问修复脚本 - 客户端: $CLIENT_IP"
echo "========================================="

if [ "$(id -u)" -ne 0 ]; then
    echo "ERROR: 必须以 root 运行"
    exit 1
fi

echo ""
echo "=== 1. fail2ban 状态 ==="
if command -v fail2ban-client >/dev/null 2>&1; then
    systemctl is-active fail2ban 2>/dev/null || true
    echo "--- 被封禁的 jail ---"
    for jail in $(fail2ban-client status 2>/dev/null | sed -n '/Jail list:/s/.*Jail list:[[:space:]]*//p' | tr ',' ' '); do
        echo "[$jail]"
        fail2ban-client status "$jail" 2>/dev/null | grep -E "Banned IP|Currently banned" || true
    done
    echo "--- 解封 $CLIENT_IP ---"
    for jail in sshd sshd-ddos recidive docker-iptables all; do
        fail2ban-client set "$jail" unbanip "$CLIENT_IP" 2>/dev/null && echo "unbanned in $jail" || true
    done
else
    echo "fail2ban 未安装"
fi

echo ""
echo "=== 2. sshd 访问控制 ==="
SSHD_CONFIG="${SSHD_CONFIG:-/etc/ssh/sshd_config}"
grep -nE '^\s*(AllowUsers|DenyUsers|AllowGroups|DenyGroups|MaxStartups|ListenAddress)' "$SSHD_CONFIG" 2>/dev/null || echo "无显式访问控制指令"
echo "--- /etc/hosts.deny ---"
grep -v '^\s*#' /etc/hosts.deny 2>/dev/null | grep -v '^\s*$' || echo "空"
echo "--- /etc/hosts.allow ---"
grep -v '^\s*#' /etc/hosts.allow 2>/dev/null | grep -v '^\s*$' || echo "空"

echo ""
echo "=== 3. 防火墙规则 ==="
if command -v firewall-cmd >/dev/null 2>&1 && systemctl is-active firewalld >/dev/null 2>&1; then
    echo "--- firewalld rich rules ---"
    firewall-cmd --list-rich-rules 2>/dev/null || true
elif command -v ufw >/dev/null 2>&1 && ufw status 2>/dev/null | grep -q active; then
    echo "--- ufw status ---"
    ufw status numbered 2>/dev/null || true
fi
echo "--- iptables 丢弃/拒绝规则 ---"
iptables -L INPUT -n --line-numbers 2>/dev/null | grep -iE 'DROP|REJECT' | head -20 || true

echo ""
echo "=== 4. sshd 服务状态 ==="
systemctl status sshd --no-pager 2>/dev/null | head -12 || systemctl status ssh --no-pager 2>/dev/null | head -12 || true

echo ""
echo "=== 5. 最近 SSH 认证/拒绝日志 ==="
journalctl -u sshd --since '-2 hours' --no-pager 2>/dev/null | grep -iE "$CLIENT_IP|refused|failed|invalid|too many" | tail -30 || \
grep -iE "$CLIENT_IP|refused|failed|invalid|too many" /var/log/secure 2>/dev/null | tail -30 || true

echo ""
echo "========================================="
echo "  处理建议"
echo "========================================="
echo "1. 若 fail2ban 封禁了 $CLIENT_IP -> 上面已自动解封"
echo "2. 若 see 'Too many authentication failures' -> 等待 10-30 分钟或重启 sshd"
echo "3. 若 MaxStartups 已满 -> systemctl restart sshd"
echo "4. 若有 IP 白名单 -> 把 $CLIENT_IP 加入允许列表"
echo "5. 云安全组 -> 在云厂商控制台确认 22222/22 对该 IP 放行"
echo ""
echo "验证：在开发机执行 ssh -p 22222 -i deploy_keys/paper_deploy_key root@119.91.157.252 echo OK"
