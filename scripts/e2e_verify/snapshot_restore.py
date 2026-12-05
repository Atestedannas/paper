# -*- coding: utf-8 -*-
"""公开模板非破坏性快照与 finally 回滚上下文管理器。

使用方式：
    with template_snapshot(client, admin_token, template_id) as snap:
        ... # 执行确认/修改操作
    # 退出 try/except/finally 时自动通过 PUT /api/v1/admin/templates/:id 还原原始 format_rules
"""

from contextlib import contextmanager
from dataclasses import dataclass
import json
import sys
from typing import Any, Iterator, Optional

from .http_client import HttpClient, HttpClientError


@dataclass
class TemplateSnapshot:
    """模板快照基线。"""

    template_id: str
    original_format_rules: str
    original_has_confirmed_overrides: bool
    restored: bool = False
    restore_status: Optional[int] = None
    restore_error: str = ""
    verified_consistent: bool = False


def _format_rules_to_str(raw: Any) -> str:
    if raw is None:
        return ""
    if isinstance(raw, str):
        return raw
    return json.dumps(raw, ensure_ascii=False)


def _compute_restore_payload(original_format_rules: str) -> str:
    """计算安全的恢复字符串。

    说明（详见 admin_template_handler.go:228）：
    后端仅在 req.FormatRules != "" 时写回 format_rules。
    若原始 format_rules 为空串，写回 "{}" 以清除 v2_confirmed_profile 键，
    使后续 GET /api/v2/templates/:id/profile 的 has_confirmed_overrides 恢复为 false。
    """
    if original_format_rules and original_format_rules.strip():
        return original_format_rules
    return "{}"


@contextmanager
def template_snapshot(
    client: HttpClient,
    admin_token: str,
    template_id: str,
    *,
    verify_after_restore: bool = True,
) -> Iterator[TemplateSnapshot]:
    """在执行公开模板确认测试前备份原规则，并在 finally 中强制恢复。"""
    if not admin_token:
        raise ValueError("template_snapshot 需要有效的管理员 Token")

    admin_resp = client.get(f"/api/v1/admin/templates/{template_id}", token=admin_token)
    if admin_resp.status != 200 or not isinstance(admin_resp.data, dict):
        raise RuntimeError(
            f"获取模板管理员快照失败 (status={admin_resp.status}, msg={admin_resp.msg})"
        )

    original_rules = _format_rules_to_str(admin_resp.data.get("format_rules"))

    profile_resp = client.get(f"/api/v2/templates/{template_id}/profile", token=admin_token)
    if profile_resp.status != 200 or not isinstance(profile_resp.data, dict):
        raise RuntimeError(
            f"获取模板画像基线失败 (status={profile_resp.status}, msg={profile_resp.msg})"
        )

    snapshot = TemplateSnapshot(
        template_id=template_id,
        original_format_rules=original_rules,
        original_has_confirmed_overrides=bool(profile_resp.data.get("has_confirmed_overrides")),
    )

    body_exc: Optional[BaseException] = None
    try:
        yield snapshot
    except BaseException as exc:
        body_exc = exc
        raise
    finally:
        restore_rules = _compute_restore_payload(snapshot.original_format_rules)
        try:
            put_resp = client.put(
                f"/api/v1/admin/templates/{template_id}",
                token=admin_token,
                json_data={"format_rules": restore_rules},
            )
            snapshot.restore_status = put_resp.status
            if put_resp.status == 200:
                snapshot.restored = True
                if verify_after_restore:
                    check_resp = client.get(
                        f"/api/v2/templates/{template_id}/profile",
                        token=admin_token,
                    )
                    if check_resp.status == 200 and isinstance(check_resp.data, dict):
                        after_overrides = bool(check_resp.data.get("has_confirmed_overrides"))
                        snapshot.verified_consistent = (
                            after_overrides == snapshot.original_has_confirmed_overrides
                        )
                        if not snapshot.verified_consistent:
                            snapshot.restore_error = (
                                f"回写后 has_confirmed_overrides={after_overrides} "
                                f"与基线 {snapshot.original_has_confirmed_overrides} 不一致"
                            )
                    else:
                        snapshot.restore_error = (
                            f"回写后复核 GET profile 失败: status={check_resp.status}"
                        )
                else:
                    snapshot.verified_consistent = True
            else:
                snapshot.restore_error = f"回写 PUT 失败: status={put_resp.status}, msg={put_resp.msg}"
        except HttpClientError as exc:
            snapshot.restored = False
            snapshot.verified_consistent = False
            snapshot.restore_error = f"还原请求网络异常: {exc}"
        except Exception as exc:  # noqa: BLE001
            snapshot.restored = False
            snapshot.verified_consistent = False
            snapshot.restore_error = f"还原过程异常: {exc}"

        if not snapshot.restored or not snapshot.verified_consistent:
            safe_err = client.redactor.redact_text(
                snapshot.restore_error or "snapshot restore verification failed"
            )
            snapshot.restore_error = safe_err
            if body_exc is not None:
                print(
                    f"[WARNING] template_snapshot({template_id}) 还原失败: {safe_err}",
                    file=sys.stderr,
                )
                if hasattr(body_exc, "add_note"):
                    body_exc.add_note(f"snapshot_restore_failed: {safe_err}")
                if isinstance(getattr(body_exc, "args", None), tuple) and body_exc.args:
                    first_arg = body_exc.args[0]
                    if isinstance(first_arg, str) and "snapshot_restore_warning" not in first_arg:
                        body_exc.args = (
                            f"{first_arg} [snapshot_restore_warning: {safe_err}]",
                            *body_exc.args[1:],
                        )
            else:
                raise RuntimeError(safe_err)
