# -*- coding: utf-8 -*-
"""E2E 测试调度器、上下文管理与脱敏报告生成器。"""

from dataclasses import asdict, dataclass
from datetime import datetime, timezone
import json
from pathlib import Path
import secrets
import time
import traceback
from typing import Any, Callable, Dict, List, Optional, Sequence, Tuple
from urllib import parse as urllib_parse

from .config import E2EConfig, SensitiveRedactor, generate_strong_password
from .http_client import HttpClient, HttpClientError
from .mock_server import MockServerCluster, build_minimal_docx_bytes


E2E_ISOLATED_UNIVERSITY_NAME = "E2E隔离测试学院"


class SkipCase(Exception):
    """当用例依赖的环境前提（如管理员凭据或前端服务）未启用时抛出。"""


@dataclass
class CaseResult:
    """单个测试用例执行结果。"""

    case_id: str
    tier: int
    feature: str
    description: str
    status: str  # PASS | FAIL | SKIP
    duration_ms: int
    detail: str = ""


@dataclass
class CaseSpec:
    """注册的测试用例规格。"""

    case_id: str
    tier: int
    feature: str
    description: str
    fn: Callable[["E2EContext"], str]


class E2EContext:
    """共享测试运行上下文：提供隔离账号工厂、Token 缓存、样本读取与安全脱敏。"""

    def __init__(self, config: E2EConfig) -> None:
        self.config = config
        self.redactor = SensitiveRedactor()
        self.config.register_secrets(self.redactor)
        self.backend = HttpClient(
            base_url=config.backend_url,
            timeout_seconds=config.timeout_seconds,
            redactor=self.redactor,
            login_min_interval_sec=config.login_min_interval_sec,
        )
        self.frontend = HttpClient(
            base_url=config.frontend_url,
            timeout_seconds=config.timeout_seconds,
            redactor=self.redactor,
            login_min_interval_sec=config.login_min_interval_sec,
        )
        # 共享同一 IP 的登录限流节流状态，避免 backend 与 frontend 连续登录触发 429
        self.frontend._login_state = self.backend._login_state
        self._admin_token: Optional[str] = None
        self._admin_role: Optional[str] = None
        self._primary_student: Optional[Dict[str, Any]] = None
        self._public_tpl_cache: Dict[str, Tuple[str, Optional[str]]] = {}
        self._minimal_docx_cache: Optional[bytes] = None
        self.private_template_ids: List[str] = []
        self.temp_university_ids: List[int] = []

    def minimal_docx(self, paragraphs: Optional[List[str]] = None) -> bytes:
        if paragraphs is None:
            if self._minimal_docx_cache is None:
                self._minimal_docx_cache = build_minimal_docx_bytes()
            return self._minimal_docx_cache
        return build_minimal_docx_bytes(paragraphs)

    def read_repo_file(self, relative_path: str) -> bytes:
        target = (self.config.repo_root / relative_path).resolve()
        if not target.is_file():
            raise AssertionError(f"工作区测试样本文件不存在: {target}")
        return target.read_bytes()

    def register_student(self, prefix: str = "e2e") -> Dict[str, Any]:
        """动态注册隔离普通学生账号，返回含 access_token 的会话信息（密码自动登记脱敏）。"""
        suffix = f"{int(time.time()) % 100000}_{secrets.token_hex(4)}"
        username = f"{prefix}_{suffix}"
        email = f"{username}@example.test"
        password = generate_strong_password(16)
        self.redactor.register(password)

        resp = self.backend.post(
            "/api/v1/auth/register",
            json_data={"username": username, "email": email, "password": password},
        )
        if resp.status != 201 or not isinstance(resp.data, dict):
            raise AssertionError(
                f"动态注册学生失败 (status={resp.status}, msg={self.redactor.redact_text(resp.msg)})"
            )
        access_token = str(resp.data.get("access_token") or "")
        refresh_token = str(resp.data.get("refresh_token") or "")
        self.redactor.register(access_token)
        self.redactor.register(refresh_token)
        if not access_token:
            raise AssertionError("注册响应缺少 data.access_token")
        return {
            "username": username,
            "email": email,
            "password": password,
            "access_token": access_token,
            "refresh_token": refresh_token,
            "user": resp.data.get("user") or {},
        }

    def get_primary_student(self) -> Dict[str, Any]:
        """获取可复用的只读/无计费消耗测试学生账号（减少注册/登录次数）。"""
        if self._primary_student is None:
            self._primary_student = self.register_student("e2e_ro")
        return self._primary_student

    def get_admin_session(self) -> Tuple[Optional[str], Optional[str]]:
        """获取管理员 Token 与角色（优先复用，无凭据则返回 None, None）。"""
        if self._admin_token:
            return self._admin_token, self._admin_role
        if self.config.admin_token:
            self.redactor.register(self.config.admin_token)
            prof = self.backend.get("/api/v1/auth/profile", token=self.config.admin_token)
            if prof.status == 200 and isinstance(prof.data, dict):
                role = str(prof.data.get("role") or "")
                self._admin_token = self.config.admin_token
                self._admin_role = role
                return self._admin_token, self._admin_role
            raise AssertionError(f"环境变量 E2E_ADMIN_TOKEN 无效或已过期 (status={prof.status})")

        if self.config.admin_account and self.config.admin_password:
            self.redactor.register(self.config.admin_password)
            resp = self.backend.post(
                "/api/v1/auth/login",
                json_data={
                    "email": self.config.admin_account,
                    "password": self.config.admin_password,
                },
            )
            if resp.status != 200 or not isinstance(resp.data, dict):
                raise AssertionError(
                    f"管理员登录失败 (status={resp.status}, msg={self.redactor.redact_text(resp.msg)})"
                )
            token = str(resp.data.get("access_token") or "")
            self.redactor.register(token)
            user_obj = resp.data.get("user") or {}
            role = str(user_obj.get("role") or "")
            if not role:
                prof = self.backend.get("/api/v1/auth/profile", token=token)
                if prof.status == 200 and isinstance(prof.data, dict):
                    role = str(prof.data.get("role") or "")
            self._admin_token = token
            self._admin_role = role
            return self._admin_token, self._admin_role

        return None, None

    def require_admin(self) -> Tuple[str, str]:
        token, role = self.get_admin_session()
        if not token:
            raise SkipCase(
                "未配置管理员凭据（E2E_ADMIN_TOKEN 或 E2E_ADMIN_ACCOUNT/E2E_ADMIN_PASSWORD）"
            )
        return token, (role or "")

    def require_frontend(self) -> None:
        if self.config.skip_frontend:
            raise SkipCase("已配置跳过前端 Vite 代理验证（--skip-frontend / E2E_SKIP_FRONTEND）")

    def upload_private_template(
        self,
        token: str,
        *,
        docx_bytes: Optional[bytes] = None,
        university_name: str = E2E_ISOLATED_UNIVERSITY_NAME,
        filename: str = "e2e_private_template.docx",
    ) -> str:
        payload = docx_bytes if docx_bytes is not None else self.minimal_docx()
        resp = self.backend.post_multipart(
            "/api/v1/paper/upload-template",
            token=token,
            fields={"university_name": university_name, "parse_mode": "sample"},
            files=[("file", filename, payload, None)],
        )
        if resp.status != 201 or not isinstance(resp.data, dict) or not resp.data.get("id"):
            raise AssertionError(
                f"上传私有模板失败 (status={resp.status}, msg={resp.msg})"
            )
        tpl_id = str(resp.data["id"])
        if tpl_id not in self.private_template_ids:
            self.private_template_ids.append(tpl_id)
        uni_id = resp.data.get("university_id")
        returned_uni_name = str(resp.data.get("university_name") or university_name)
        if uni_id is not None and (
            returned_uni_name == E2E_ISOLATED_UNIVERSITY_NAME
            or returned_uni_name.startswith("E2E")
        ):
            try:
                uni_int = int(uni_id)
                if uni_int > 0 and uni_int not in self.temp_university_ids:
                    self.temp_university_ids.append(uni_int)
            except (TypeError, ValueError):
                pass
        return tpl_id

    def cleanup_ephemeral_resources(self) -> Dict[str, int]:
        """尽力非破坏清理测试期间创建的私有模板与隔离测试学院记录（需管理员凭据）。"""
        counts = {"deleted_templates": 0, "deleted_universities": 0}
        if not self.private_template_ids and not self.temp_university_ids:
            return counts
        try:
            admin_token, _ = self.get_admin_session()
        except Exception:  # noqa: BLE001
            return counts
        if not admin_token:
            return counts

        for tpl_id in list(self.private_template_ids):
            try:
                safe_tid = urllib_parse.quote(str(tpl_id), safe="")
                resp = self.backend.delete(f"/api/v1/admin/templates/{safe_tid}", token=admin_token)
                if resp.status == 200:
                    counts["deleted_templates"] += 1
            except (HttpClientError, Exception):  # noqa: BLE001
                continue

        for uni_id in list(self.temp_university_ids):
            try:
                resp = self.backend.delete(f"/api/v1/admin/universities/{int(uni_id)}", token=admin_token)
                if resp.status == 200:
                    counts["deleted_universities"] += 1
            except (HttpClientError, Exception):  # noqa: BLE001
                continue

        return counts

    def discover_public_template(
        self,
        *,
        preferred_uuid: Optional[str] = None,
        university_query: Optional[str] = None,
        token: Optional[str] = None,
    ) -> Tuple[str, Optional[str]]:
        """发现可用的公开校级模板，返回 (template_uuid, template_code_or_none)。"""
        cache_key = f"{preferred_uuid or ''}|{university_query or ''}"
        if cache_key in self._public_tpl_cache:
            return self._public_tpl_cache[cache_key]

        auth_token = token or self.get_primary_student()["access_token"]
        if preferred_uuid:
            safe_pref = urllib_parse.quote(str(preferred_uuid), safe="")
            probe = self.backend.get(f"/api/v2/templates/{safe_pref}/profile", token=auth_token)
            if probe.status == 200 and isinstance(probe.data, dict):
                code = probe.data.get("template_code")
                res = (str(probe.data.get("template_id") or preferred_uuid), str(code) if code else None)
                self._public_tpl_cache[cache_key] = res
                return res

        page = 1
        page_size = 100
        while True:
            query_params: Dict[str, Any] = {"page": page, "page_size": page_size}
            if university_query:
                query_params["q"] = university_query
            uni_resp = self.backend.get("/api/v1/universities", query=query_params)
            if uni_resp.status != 200 or not isinstance(uni_resp.data, dict):
                raise AssertionError(f"查询公开高校列表失败 (status={uni_resp.status})")
            items = uni_resp.data.get("items") or []
            for item in items:
                tid = item.get("template_id")
                if tid:
                    safe_tid = urllib_parse.quote(str(tid), safe="")
                    prof = self.backend.get(f"/api/v2/templates/{safe_tid}/profile", token=auth_token)
                    code = prof.data.get("template_code") if prof.status == 200 and isinstance(prof.data, dict) else None
                    res = (str(tid), str(code) if code else None)
                    self._public_tpl_cache[cache_key] = res
                    return res
            total = int(uni_resp.data.get("total") or 0)
            if not items or page * page_size >= total:
                break
            page += 1
        raise AssertionError(f"未发现匹配的公开激活模板 (q={university_query or '*'})")

    def discover_public_university_id(self) -> int:
        page = 1
        page_size = 100
        while True:
            uni_resp = self.backend.get("/api/v1/universities", query={"page": page, "page_size": page_size})
            if uni_resp.status != 200 or not isinstance(uni_resp.data, dict):
                break
            items = uni_resp.data.get("items") or []
            for item in items:
                if item.get("id") and item.get("template_id"):
                    return int(item["id"])
            total = int(uni_resp.data.get("total") or 0)
            if not items or page * page_size >= total:
                break
            page += 1
        raise AssertionError("未在 /api/v1/universities 找到带 template_id 的公开高校")

    def is_system_check_free(self) -> bool:
        resp = self.backend.get("/api/config/public/paper-check")
        if resp.status == 200 and isinstance(resp.data, dict):
            if "is_paper_check_paid" in resp.data:
                return not bool(resp.data["is_paper_check_paid"])
            if "is_check_free" in resp.data:
                return bool(resp.data["is_check_free"])
        return False


def collect_cases(tiers: Optional[Sequence[int]] = None) -> List[CaseSpec]:
    """聚合 Tiers 1–4 全部用例并按指定 tier 过滤。"""
    from . import cases_tier1, cases_tier2, cases_tier3, cases_tier4

    all_specs: List[CaseSpec] = []
    all_specs.extend(cases_tier1.get_cases())
    all_specs.extend(cases_tier2.get_cases())
    all_specs.extend(cases_tier3.get_cases())
    all_specs.extend(cases_tier4.get_cases())

    if tiers:
        allowed = set(tiers)
        return [c for c in all_specs if c.tier in allowed]
    return all_specs


def run_suite(config: E2EConfig) -> Dict[str, Any]:
    """执行选定范围的 E2E 用例并返回严格脱敏后的汇总结果。"""
    started_at = datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")
    cases = collect_cases(config.tiers)

    if config.mode == "offline":
        with MockServerCluster() as cluster:
            offline_cfg = E2EConfig(
                mode="offline",
                backend_url=cluster.backend_url,
                frontend_url=cluster.frontend_url,
                skip_frontend=config.skip_frontend,
                timeout_seconds=config.timeout_seconds,
                tiers=list(config.tiers),
                strict_no_skip=config.strict_no_skip,
                admin_account=cluster.state.runtime_super_admin_account,
                admin_password=cluster.state.runtime_super_admin_password,
                admin_token="",
                report_json=config.report_json,
                report_md=config.report_md,
                repo_root=config.repo_root,
                login_min_interval_sec=0.0,
            )
            ctx = E2EContext(offline_cfg)
            try:
                results = _execute_cases(ctx, cases)
            finally:
                ctx.cleanup_ephemeral_resources()
    elif config.mode == "real":
        ctx = E2EContext(config)
        try:
            results = _execute_cases(ctx, cases)
        finally:
            ctx.cleanup_ephemeral_resources()
    else:
        raise ValueError(f"不支持的运行模式: {config.mode}（仅支持 offline | real）")

    summary = _build_summary(config, started_at, results, ctx.redactor)
    if config.report_json:
        Path(config.report_json).parent.mkdir(parents=True, exist_ok=True)
        Path(config.report_json).write_text(
            json.dumps(summary, ensure_ascii=False, indent=2), encoding="utf-8"
        )
    if config.report_md:
        Path(config.report_md).parent.mkdir(parents=True, exist_ok=True)
        Path(config.report_md).write_text(render_markdown_report(summary), encoding="utf-8")
    return summary


def _execute_cases(ctx: E2EContext, cases: Sequence[CaseSpec]) -> List[CaseResult]:
    results: List[CaseResult] = []
    for spec in cases:
        t0 = time.monotonic()
        try:
            detail = spec.fn(ctx) or "OK"
            status = "PASS"
        except SkipCase as exc:
            detail = str(exc)
            status = "SKIP"
        except Exception as exc:  # noqa: BLE001
            tb_tail = traceback.format_exc(limit=3)
            detail = f"{exc}\n{tb_tail}".strip()
            status = "FAIL"
        duration_ms = int((time.monotonic() - t0) * 1000)
        safe_detail = ctx.redactor.redact_text(detail)
        results.append(
            CaseResult(
                case_id=spec.case_id,
                tier=spec.tier,
                feature=spec.feature,
                description=spec.description,
                status=status,
                duration_ms=duration_ms,
                detail=safe_detail,
            )
        )
    return results


def _build_summary(
    config: E2EConfig,
    started_at: str,
    results: List[CaseResult],
    redactor: SensitiveRedactor,
) -> Dict[str, Any]:
    total = len(results)
    passed = sum(1 for r in results if r.status == "PASS")
    failed = sum(1 for r in results if r.status == "FAIL")
    skipped = sum(1 for r in results if r.status == "SKIP")

    by_tier: Dict[str, Dict[str, int]] = {}
    for r in results:
        tk = f"tier_{r.tier}"
        bucket = by_tier.setdefault(tk, {"total": 0, "pass": 0, "fail": 0, "skip": 0})
        bucket["total"] += 1
        bucket[r.status.lower()] += 1

    raw_summary: Dict[str, Any] = {
        "started_at": started_at,
        "finished_at": datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ"),
        "mode": config.mode,
        "backend_url": config.backend_url if config.mode == "real" else "mock://127.0.0.1",
        "frontend_url": config.frontend_url if config.mode == "real" else "mock://127.0.0.1",
        "skip_frontend": config.skip_frontend,
        "strict_no_skip": config.strict_no_skip,
        "counts": {
            "total": total,
            "pass": passed,
            "fail": failed,
            "skip": skipped,
        },
        "by_tier": by_tier,
        "results": [asdict(r) for r in results],
    }
    return redactor.redact_obj(raw_summary)


def render_markdown_report(summary: Dict[str, Any]) -> str:
    """生成已脱敏的 Markdown 验证报告。"""
    counts = summary["counts"]
    lines = [
        "# 论文格式系统 E2E 验证报告",
        "",
        f"- **运行模式**：`{summary['mode']}`",
        f"- **开始时间**：`{summary['started_at']}`",
        f"- **结束时间**：`{summary['finished_at']}`",
        f"- **总计**：`{counts['total']}` | **PASS**：`{counts['pass']}` | **FAIL**：`{counts['fail']}` | **SKIP**：`{counts['skip']}`",
        "",
        "## 各 Tier 统计",
        "",
        "| Tier | Total | PASS | FAIL | SKIP |",
        "|---|---:|---:|---:|---:|",
    ]
    for tk, stats in sorted(summary["by_tier"].items()):
        lines.append(
            f"| {tk} | {stats['total']} | {stats['pass']} | {stats['fail']} | {stats['skip']} |"
        )
    lines.extend(
        [
            "",
            "## 用例明细",
            "",
            "| Case ID | Tier | Feature | Status | Duration (ms) | Detail |",
            "|---|---|---|---|---:|---|",
        ]
    )
    for r in summary["results"]:
        detail_one_line = str(r.get("detail") or "").replace("\n", " ").replace("|", "/")
        if len(detail_one_line) > 160:
            detail_one_line = detail_one_line[:157] + "..."
        lines.append(
            f"| `{r['case_id']}` | T{r['tier']} | {r['feature']} | **{r['status']}** | {r['duration_ms']} | {detail_one_line} |"
        )
    return "\n".join(lines) + "\n"
