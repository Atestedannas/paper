# -*- coding: utf-8 -*-
"""E2E 运行配置、凭据生成与日志/报告脱敏模块。

严格遵循安全红线：
1. 禁止硬编码任何管理员账号、密码、Token、API Key 或 Secret。
2. 管理员凭据仅从进程环境变量读取。
3. 动态注册学生账号使用 secrets 生成强随机密码，并注册至 SensitiveRedactor 保证永不泄露明文。
"""

from dataclasses import dataclass, field
import os
from pathlib import Path
import re
import secrets
import string
from typing import Any, Dict, Iterable, List, Optional, Set


REDACTED = "***REDACTED***"

# 常见敏感键名（忽略大小写）
SENSITIVE_KEY_NAMES: Set[str] = {
    "password",
    "passwd",
    "pwd",
    "secret",
    "jwt_secret",
    "api_key",
    "apikey",
    "access_token",
    "refresh_token",
    "token",
    "authorization",
    "cookie",
    "set-cookie",
    "e2e_admin_password",
    "e2e_admin_token",
}

# 匹配 Bearer Token、JWT、JSON/Python dict 内敏感键值对（含单双引号与转义引号）及 key=value 形式
_SENSITIVE_KEY_ALT = "|".join(sorted(SENSITIVE_KEY_NAMES))
_BEARER_RE = re.compile(r"(?i)(Bearer\s+)[^\s,;\"']+")
_JWT_RE = re.compile(r"\beyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\b")
_DQ_DICT_SENSITIVE_RE = re.compile(
    r'(?i)(["\'](?:' + _SENSITIVE_KEY_ALT + r')["\']\s*:\s*)"((?:\\.|[^"\\])*)"'
)
_SQ_DICT_SENSITIVE_RE = re.compile(
    r"(?i)([\"'](?:" + _SENSITIVE_KEY_ALT + r")[\"']\s*:\s*)'((?:\\.|[^'\\])*)'"
)
_NESTED_DICT_KEY_RE = re.compile(
    r"(?i)([\"'](?:" + _SENSITIVE_KEY_ALT + r")[\"']\s*:\s*)\{"
)
_NESTED_SUB_DQ_RE = re.compile(r'(:\s*)"((?:\\.|[^"\\])*)"')
_NESTED_SUB_SQ_RE = re.compile(r"(:\s*)'((?:\\.|[^'\\])*)'")
_KV_SENSITIVE_RE = re.compile(
    r"(?i)(\b(?:" + _SENSITIVE_KEY_ALT + r")\s*[=:]\s*)([^\s,;\"']+)"
)


def _redact_nested_dict_values(text: str) -> str:
    """对文本中敏感键对应嵌套子字典内的字面字符串值进行脱敏。"""
    if "{" not in text:
        return text
    out: List[str] = []
    pos = 0
    n = len(text)
    for match in _NESTED_DICT_KEY_RE.finditer(text):
        brace_start = match.end() - 1
        if brace_start < pos:
            continue
        depth = 0
        in_quote: Optional[str] = None
        escaped = False
        end_idx = -1
        for i in range(brace_start, n):
            ch = text[i]
            if in_quote is not None:
                if escaped:
                    escaped = False
                elif ch == "\\":
                    escaped = True
                elif ch == in_quote:
                    in_quote = None
                continue
            if ch in ('"', "'"):
                in_quote = ch
            elif ch == "{":
                depth += 1
            elif ch == "}":
                depth -= 1
                if depth == 0:
                    end_idx = i
                    break
        if end_idx == -1:
            continue
        out.append(text[pos : brace_start + 1])
        inner = text[brace_start + 1 : end_idx]
        inner = _NESTED_SUB_DQ_RE.sub(r'\1"' + REDACTED + '"', inner)
        inner = _NESTED_SUB_SQ_RE.sub(r"\1'" + REDACTED + "'", inner)
        out.append(inner)
        out.append("}")
        pos = end_idx + 1
    if pos == 0:
        return text
    out.append(text[pos:])
    return "".join(out)


class SensitiveRedactor:
    """递归与正则凭据脱敏器，支持动态登记运行时生成的敏感明文。"""

    def __init__(self, extra_secrets: Optional[Iterable[str]] = None) -> None:
        self._literals: Set[str] = set()
        if extra_secrets:
            for item in extra_secrets:
                self.register(item)

    def register(self, value: Optional[str]) -> None:
        """登记需在所有输出中彻底替换的敏感明文。"""
        if not value or not isinstance(value, str):
            return
        stripped = value.strip()
        # 避免将过短的普通词汇（如 "ok"）误加入字面替换列表
        if len(stripped) >= 6:
            self._literals.add(stripped)

    def redact_text(self, text: str) -> str:
        """对纯文本执行精确字面替换与正则模式脱敏。"""
        if not text:
            return text
        result = text
        # 先按长度降序替换已登记的敏感字面量
        for secret_val in sorted(self._literals, key=len, reverse=True):
            if secret_val in result:
                result = result.replace(secret_val, REDACTED)
        result = _BEARER_RE.sub(r"\1" + REDACTED, result)
        result = _JWT_RE.sub(REDACTED, result)
        result = _redact_nested_dict_values(result)
        result = _DQ_DICT_SENSITIVE_RE.sub(r'\1"' + REDACTED + '"', result)
        result = _SQ_DICT_SENSITIVE_RE.sub(r"\1'" + REDACTED + "'", result)
        result = _KV_SENSITIVE_RE.sub(r"\1" + REDACTED, result)
        return result

    def redact_obj(
        self,
        obj: Any,
        parent_key: Optional[str] = None,
        *,
        _in_sensitive: bool = False,
    ) -> Any:
        """递归脱敏字典、列表、元组与字符串对象。"""
        key_is_sensitive = bool(parent_key and parent_key.strip().lower() in SENSITIVE_KEY_NAMES)
        is_sensitive = _in_sensitive or key_is_sensitive
        if is_sensitive:
            if obj is None or obj == "" or isinstance(obj, (bool, int, float)):
                return obj
            if isinstance(obj, str):
                return REDACTED
        if isinstance(obj, dict):
            return {
                k: self.redact_obj(v, str(k), _in_sensitive=is_sensitive)
                for k, v in obj.items()
            }
        if isinstance(obj, list):
            return [
                self.redact_obj(item, parent_key, _in_sensitive=is_sensitive)
                for item in obj
            ]
        if isinstance(obj, tuple):
            return tuple(
                self.redact_obj(item, parent_key, _in_sensitive=is_sensitive)
                for item in obj
            )
        if isinstance(obj, str):
            return self.redact_text(obj)
        return obj


def redact_sensitive(value: Any, extra_secrets: Optional[Iterable[str]] = None) -> Any:
    """便捷脱敏入口函数，同时支持字符串和嵌套结构。"""
    redactor = SensitiveRedactor(extra_secrets=extra_secrets)
    return redactor.redact_obj(value)


def generate_strong_password(length: int = 16) -> str:
    """使用 secrets 生成满足后端复杂度要求（大小写+数字+特殊字符）的随机密码。"""
    actual_len = max(length, 12)
    lowers = string.ascii_lowercase
    uppers = string.ascii_uppercase
    digits = string.digits
    specials = "!@#$%^&*()-_=+"
    all_chars = lowers + uppers + digits + specials
    chars = [
        secrets.choice(lowers),
        secrets.choice(uppers),
        secrets.choice(digits),
        secrets.choice(specials),
    ]
    chars.extend(secrets.choice(all_chars) for _ in range(actual_len - len(chars)))
    # 使用密码学随机打乱顺序
    for i in range(len(chars) - 1, 0, -1):
        j = secrets.randbelow(i + 1)
        chars[i], chars[j] = chars[j], chars[i]
    return "".join(chars)


def _parse_bool_env(name: str, default: bool = False) -> bool:
    raw = os.environ.get(name, "").strip().lower()
    if not raw:
        return default
    return raw in {"1", "true", "yes", "on"}


def resolve_repo_root() -> Path:
    """定位后端项目根目录（即 scripts/e2e_verify 的上两级目录）。"""
    return Path(__file__).resolve().parents[2]


@dataclass
class E2EConfig:
    """E2E 测试运行配置（全部敏感字段禁止出现在 __repr__ 或报告中）。"""

    mode: str = "real"  # "offline" | "real"
    backend_url: str = "http://localhost:8002"
    frontend_url: str = "http://localhost:5173"
    skip_frontend: bool = False
    timeout_seconds: float = 120.0
    tiers: List[int] = field(default_factory=lambda: [1, 2, 3, 4])
    strict_no_skip: bool = False
    admin_account: str = ""
    admin_password: str = field(default="", repr=False)
    admin_token: str = field(default="", repr=False)
    db_backup_cmd: str = ""
    db_restore_cmd: str = ""
    report_json: Optional[str] = None
    report_md: Optional[str] = None
    repo_root: Path = field(default_factory=resolve_repo_root)
    login_min_interval_sec: float = 0.0

    def has_admin_credentials(self) -> bool:
        """判断是否已配置可用管理员凭据（Token 或 账号+密码）。"""
        return bool(self.admin_token.strip() or (self.admin_account.strip() and self.admin_password))

    def register_secrets(self, redactor: SensitiveRedactor) -> None:
        """将当前配置中的管理员敏感信息注册到脱敏器。"""
        redactor.register(self.admin_password)
        redactor.register(self.admin_token)

    @classmethod
    def from_env(
        cls,
        *,
        mode: Optional[str] = None,
        backend_url: Optional[str] = None,
        frontend_url: Optional[str] = None,
        skip_frontend: Optional[bool] = None,
        timeout_seconds: Optional[float] = None,
        tiers: Optional[List[int]] = None,
        strict_no_skip: Optional[bool] = None,
        report_json: Optional[str] = None,
        report_md: Optional[str] = None,
    ) -> "E2EConfig":
        """从环境变量加载默认配置，并应用显式 CLI 覆盖参数。"""
        env_backend = os.environ.get("E2E_BACKEND_URL", "http://localhost:8002").strip().rstrip("/")
        env_frontend = os.environ.get("E2E_FRONTEND_URL", "http://localhost:5173").strip().rstrip("/")
        env_timeout = os.environ.get("E2E_TIMEOUT_SECONDS", "").strip()
        resolved_timeout = float(env_timeout) if env_timeout else 120.0
        if timeout_seconds is not None:
            resolved_timeout = float(timeout_seconds)

        resolved_mode = (mode or "real").strip().lower()
        resolved_skip_frontend = (
            skip_frontend if skip_frontend is not None else _parse_bool_env("E2E_SKIP_FRONTEND", False)
        )
        # 实网模式下后端 NewRateLimiter(1, 5) 初始仅 1.0 个令牌且每秒仅恢复 1.0 个令牌，
        # 因此需保证间隔 >= 1.05 秒以避免触发 POST /api/v1/auth/login 429 限流
        default_interval = 0.0 if resolved_mode == "offline" else 1.05

        return cls(
            mode=resolved_mode,
            backend_url=(backend_url or env_backend).strip().rstrip("/"),
            frontend_url=(frontend_url or env_frontend).strip().rstrip("/"),
            skip_frontend=resolved_skip_frontend,
            timeout_seconds=resolved_timeout,
            tiers=list(tiers) if tiers else [1, 2, 3, 4],
            strict_no_skip=bool(strict_no_skip) if strict_no_skip is not None else False,
            admin_account=os.environ.get("E2E_ADMIN_ACCOUNT", "").strip(),
            admin_password=os.environ.get("E2E_ADMIN_PASSWORD", ""),
            admin_token=os.environ.get("E2E_ADMIN_TOKEN", "").strip(),
            db_backup_cmd=os.environ.get("E2E_DB_BACKUP_CMD", "").strip(),
            db_restore_cmd=os.environ.get("E2E_DB_RESTORE_CMD", "").strip(),
            report_json=report_json,
            report_md=report_md,
            login_min_interval_sec=default_interval,
        )
