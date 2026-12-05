# -*- coding: utf-8 -*-
"""纯标准库离线仿真服务器（Mock Backend + Mock Vite Proxy）。

特性：
1. 零第三方依赖，且不依赖 Python 3.13 已移除的 cgi 模块（内置精确 boundary multipart 解析器）。
2. 真实复现后端认证、模板画像、bold_set/italic_set 置位、OOXML 校验、FreeChecks=2 计费闸口与 DOCX 输出生成。
3. 支持双端口监听（127.0.0.1:0）：Mock 后端 + Mock Vite 代理（转发 /api/* 至 Mock 后端并服务前端入口 HTML）。
4. 测试管理员凭据在运行时使用 secrets 动态生成于内存中，不在源码中硬编码任何密码或固定密钥。
"""

from copy import deepcopy
from datetime import datetime, timezone
import hashlib
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import io
import json
import re
import secrets
import threading
import time
from typing import Any, Dict, List, Optional, Tuple
from urllib import parse as urllib_parse
from urllib import request as urllib_request
from urllib import error as urllib_error
import uuid
import xml.etree.ElementTree as ET
import zipfile

from .config import generate_strong_password
from .docx_inspector import inspect_docx_bytes


DOCX_CONTENT_TYPE = "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
_UUID_RE = re.compile(
    r"^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$"
)


def _utc_iso() -> str:
    return datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")


def _is_valid_uuid(val: str) -> bool:
    return bool(_UUID_RE.match((val or "").strip()))


def _is_password_complex(password: str) -> bool:
    """对齐 internal/handler/auth_handler.go:872-895 的密码复杂度校验。"""
    if not password or len(password) < 6:
        return False
    has_lower = any("a" <= c <= "z" for c in password)
    has_upper = any("A" <= c <= "Z" for c in password)
    has_digit = any("0" <= c <= "9" for c in password)
    special_set = set("!@#$%^&*()-_=+{}[]|\\:;\"'<>,.?/")
    has_special = any(c in special_set for c in password)
    return has_lower and has_upper and has_digit and has_special


def build_minimal_docx_bytes(paragraphs: Optional[List[str]] = None) -> bytes:
    """构造一个真实合法的最小 OOXML .docx 字节流。"""
    paras = paragraphs or ["论文标题示例", "摘要：本文基于离线仿真服务生成标准化排版文档。"]
    p_xml = "".join(
        f"<w:p><w:r><w:t>{_escape_xml(text)}</w:t></w:r></w:p>" for text in paras
    )
    content_types = (
        '<?xml version="1.0" encoding="UTF-8" standalone="yes"?>'
        '<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">'
        '<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>'
        '<Default Extension="xml" ContentType="application/xml"/>'
        '<Override PartName="/word/document.xml" '
        'ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/>'
        '<Override PartName="/word/styles.xml" '
        'ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.styles+xml"/>'
        "</Types>"
    )
    rels = (
        '<?xml version="1.0" encoding="UTF-8" standalone="yes"?>'
        '<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">'
        '<Relationship Id="rId1" '
        'Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" '
        'Target="word/document.xml"/>'
        "</Relationships>"
    )
    doc_rels = (
        '<?xml version="1.0" encoding="UTF-8" standalone="yes"?>'
        '<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">'
        '<Relationship Id="rId1" '
        'Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/styles" '
        'Target="styles.xml"/>'
        "</Relationships>"
    )
    document_xml = (
        '<?xml version="1.0" encoding="UTF-8" standalone="yes"?>'
        '<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">'
        f"<w:body>{p_xml}"
        '<w:sectPr><w:pgSz w:w="11906" w:h="16838"/>'
        '<w:pgMar w:top="1440" w:right="1800" w:bottom="1440" w:left="1800"/></w:sectPr>'
        "</w:body></w:document>"
    )
    styles_xml = (
        '<?xml version="1.0" encoding="UTF-8" standalone="yes"?>'
        '<w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">'
        '<w:style w:type="paragraph" w:default="1" w:styleId="Normal">'
        '<w:name w:val="Normal"/></w:style>'
        '<w:style w:type="paragraph" w:styleId="Heading1">'
        '<w:name w:val="heading 1"/><w:rPr><w:b/></w:rPr></w:style>'
        "</w:styles>"
    )
    buf = io.BytesIO()
    with zipfile.ZipFile(buf, "w", compression=zipfile.ZIP_DEFLATED) as zf:
        zf.writestr("[Content_Types].xml", content_types.encode("utf-8"))
        zf.writestr("_rels/.rels", rels.encode("utf-8"))
        zf.writestr("word/_rels/document.xml.rels", doc_rels.encode("utf-8"))
        zf.writestr("word/document.xml", document_xml.encode("utf-8"))
        zf.writestr("word/styles.xml", styles_xml.encode("utf-8"))
    return buf.getvalue()


def _escape_xml(text: str) -> str:
    return (
        text.replace("&", "&amp;")
        .replace("<", "&lt;")
        .replace(">", "&gt;")
        .replace('"', "&quot;")
        .replace("'", "&apos;")
    )


def _patch_docx_with_marker(original_bytes: bytes, marker_text: str) -> bytes:
    """基于原 DOCX 字节流生成修正后可解析的 DOCX（保留原始正文并追加修订标记）。"""
    report = inspect_docx_bytes(original_bytes, require_non_empty_text=False)
    if not report.is_valid_ooxml:
        return build_minimal_docx_bytes([marker_text])
    src_buf = io.BytesIO(original_bytes)
    out_buf = io.BytesIO()
    with zipfile.ZipFile(src_buf, "r") as zin, zipfile.ZipFile(
        out_buf, "w", compression=zipfile.ZIP_DEFLATED
    ) as zout:
        seen_names: set[str] = set()
        for item in zin.infolist():
            if item.filename in seen_names:
                continue
            seen_names.add(item.filename)
            content = zin.read(item.filename)
            if item.filename.lower() == "word/document.xml":
                try:
                    w_ns = "http://schemas.openxmlformats.org/wordprocessingml/2006/main"
                    ET.register_namespace("w", w_ns)
                    root = ET.fromstring(content)
                    body = root.find(f"{{{w_ns}}}body")
                    if body is not None:
                        p = ET.Element(f"{{{w_ns}}}p")
                        r = ET.SubElement(p, f"{{{w_ns}}}r")
                        t = ET.SubElement(r, f"{{{w_ns}}}t")
                        t.text = marker_text
                        sect = body.find(f"{{{w_ns}}}sectPr")
                        if sect is not None:
                            idx = list(body).index(sect)
                            body.insert(idx, p)
                        else:
                            body.append(p)
                        content = ET.tostring(root, encoding="utf-8", xml_declaration=True)
                except ET.ParseError:
                    pass
            zout.writestr(item, content)
    return out_buf.getvalue()


def _parse_multipart(content_type: str, body: bytes) -> Tuple[Dict[str, str], Dict[str, Tuple[str, bytes]]]:
    """纯标准库 multipart/form-data 解析器（兼容 Python 3.10 与 3.13）。"""
    fields: Dict[str, str] = {}
    files: Dict[str, Tuple[str, bytes]] = {}
    if not content_type or "boundary=" not in content_type.lower():
        return fields, files
    m = re.search(r'boundary=(?:"([^"]+)"|([^\s;]+))', content_type, flags=re.IGNORECASE)
    if not m:
        return fields, files
    boundary = (m.group(1) or m.group(2)).encode("ascii", errors="ignore")
    delim = b"--" + boundary
    parts = body.split(delim)
    for part in parts[1:]:
        if part.startswith(b"--"):
            break
        if part.startswith(b"\r\n"):
            part = part[2:]
        elif part.startswith(b"\n"):
            part = part[1:]
        sep_idx = part.find(b"\r\n\r\n")
        sep_len = 4
        if sep_idx == -1:
            sep_idx = part.find(b"\n\n")
            sep_len = 2
        if sep_idx == -1:
            continue
        header_bytes = part[:sep_idx]
        payload = part[sep_idx + sep_len :]
        if payload.endswith(b"\r\n"):
            payload = payload[:-2]
        elif payload.endswith(b"\n"):
            payload = payload[:-1]

        header_text = header_bytes.decode("utf-8", errors="replace")
        name_m = re.search(r'name="([^"]+)"', header_text)
        if not name_m:
            continue
        field_name = name_m.group(1)
        fn_m = re.search(r'filename="([^"]*)"', header_text)
        if fn_m:
            files[field_name] = (fn_m.group(1), payload)
        else:
            fields[field_name] = payload.decode("utf-8", errors="replace")
    return fields, files


class MockBackendState:
    """离线仿真后端核心状态机。"""

    PUBLIC_CQ_IEC_UUID = "af53c666-6ed5-4a64-96a7-39f859c5d129"
    PUBLIC_CQ_RWST_UUID = "3a9f23d3-b8b6-4ec8-afd8-de169387fcf0"
    MISSING_DOCX_TEMPLATE_UUID = "99999999-0000-4000-8000-000000000422"

    def __init__(
        self,
        *,
        enable_login_rate_limit: bool = False,
        login_rate_per_sec: float = 1.0,
        login_capacity: float = 5.0,
    ) -> None:
        self.lock = threading.Lock()
        self.enable_login_rate_limit = bool(enable_login_rate_limit)
        self.login_rate_per_sec = float(login_rate_per_sec)
        self.login_capacity = float(login_capacity)
        self._login_buckets: Dict[str, Tuple[float, float]] = {}
        self.users_by_id: Dict[str, Dict[str, Any]] = {}
        self.users_by_username: Dict[str, str] = {}
        self.users_by_email: Dict[str, str] = {}
        self.access_tokens: Dict[str, str] = {}
        self.refresh_tokens: Dict[str, str] = {}

        self.universities: List[Dict[str, Any]] = [
            {
                "id": 1,
                "name": "重庆工程学院",
                "code": "CQIEC",
                "template_id": self.PUBLIC_CQ_IEC_UUID,
                "tags": ["本科", "工科"],
            },
            {
                "id": 2,
                "name": "重庆人文科技学院",
                "code": "CQRWST",
                "template_id": self.PUBLIC_CQ_RWST_UUID,
                "tags": ["本科", "综合"],
            },
        ]

        sample_docx_1 = build_minimal_docx_bytes(["重庆工程学院本科毕业设计模板", "第一章 绪论", "正文样式示例。"])
        sample_docx_2 = build_minimal_docx_bytes(["重庆人文科技学院毕业论文模板", "摘要", "正文样式示例。"])

        self.templates: Dict[str, Dict[str, Any]] = {
            self.PUBLIC_CQ_IEC_UUID: {
                "id": self.PUBLIC_CQ_IEC_UUID,
                "template_id": "cqiec_bachelor_2026",
                "name": "重庆工程学院本科毕业设计模板",
                "university_id": 1,
                "university_name": "重庆工程学院",
                "document_type": "本科论文",
                "version": "1.0.0",
                "owner_user_id": None,
                "is_public": True,
                "is_active": True,
                "file_path": f"uploads/templates/{self.PUBLIC_CQ_IEC_UUID}/template.docx",
                "docx_bytes": sample_docx_1,
                "format_rules": "",
                "parse_confidence": 0.78,
                "updated_at": _utc_iso(),
            },
            self.PUBLIC_CQ_RWST_UUID: {
                "id": self.PUBLIC_CQ_RWST_UUID,
                "template_id": "cqrwst_bachelor_2026",
                "name": "重庆人文科技学院本科毕业论文模板",
                "university_id": 2,
                "university_name": "重庆人文科技学院",
                "document_type": "本科论文",
                "version": "1.0.0",
                "owner_user_id": None,
                "is_public": True,
                "is_active": True,
                "file_path": f"uploads/templates/{self.PUBLIC_CQ_RWST_UUID}/template.docx",
                "docx_bytes": sample_docx_2,
                "format_rules": "",
                "parse_confidence": 0.81,
                "updated_at": _utc_iso(),
            },
            self.MISSING_DOCX_TEMPLATE_UUID: {
                "id": self.MISSING_DOCX_TEMPLATE_UUID,
                "template_id": "text_only_missing_docx",
                "name": "纯文本规则无DOCX模板",
                "university_id": 1,
                "university_name": "重庆工程学院",
                "document_type": "本科论文",
                "version": "1.0.0",
                "owner_user_id": None,
                "is_public": True,
                "is_active": True,
                "file_path": "",
                "docx_bytes": b"",
                "format_rules": "{}",
                "parse_confidence": 0.5,
                "updated_at": _utc_iso(),
            },
        }

        self.jobs: Dict[str, Dict[str, Any]] = {}
        self.download_grants: set[Tuple[str, str]] = set()
        self.is_check_free: bool = False

        # 运行时动态生成测试用管理员与普通 admin（严禁硬编码密码）
        self.runtime_super_admin_account = f"e2e_super_{secrets.token_hex(4)}"
        self.runtime_super_admin_password = generate_strong_password(18)
        self._create_user_unlocked(
            username=self.runtime_super_admin_account,
            email=f"{self.runtime_super_admin_account}@example.test",
            password=self.runtime_super_admin_password,
            role="super_admin",
            free_checks=9999,
        )

    def allow_login_request(self, client_ip: str) -> bool:
        """模拟后端 middleware.LoginRateLimiter(1, 5) 令牌桶（初始 min(rate, capacity)）。"""
        if not self.enable_login_rate_limit:
            return True
        now = time.monotonic()
        with self.lock:
            bucket = self._login_buckets.get(client_ip)
            if bucket is None:
                tokens = min(self.login_rate_per_sec, self.login_capacity)
                last = now
            else:
                tokens, last = bucket
            tokens = min(
                self.login_capacity,
                tokens + max(0.0, now - last) * self.login_rate_per_sec,
            )
            last = now
            if tokens < 1.0:
                self._login_buckets[client_ip] = (tokens, last)
                return False
            self._login_buckets[client_ip] = (tokens - 1.0, last)
            return True

    def _create_user_unlocked(
        self,
        *,
        username: str,
        email: str,
        password: str,
        role: str = "user",
        free_checks: int = 2,
    ) -> Dict[str, Any]:
        uid = str(uuid.uuid4())
        user = {
            "id": uid,
            "username": username,
            "email": email,
            "password_hash": hashlib.sha256(password.encode("utf-8")).hexdigest(),
            "role": role,
            "status": "active",
            "free_checks": free_checks,
            "created_at": _utc_iso(),
        }
        self.users_by_id[uid] = user
        self.users_by_username[username.lower()] = uid
        self.users_by_email[email.lower()] = uid
        return user

    def _issue_tokens_unlocked(self, user: Dict[str, Any]) -> Dict[str, Any]:
        access = f"e2e_mock_at_{secrets.token_urlsafe(24)}"
        refresh = f"e2e_mock_rt_{secrets.token_urlsafe(24)}"
        self.access_tokens[access] = user["id"]
        self.refresh_tokens[refresh] = user["id"]
        safe_user = {k: v for k, v in user.items() if k != "password_hash"}
        return {
            "access_token": access,
            "refresh_token": refresh,
            "token_type": "Bearer",
            "expires_in": 7200,
            "user": safe_user,
        }

    def auth_user(self, headers: Any) -> Optional[Dict[str, Any]]:
        auth_header = ""
        for k, v in headers.items():
            if k.lower() == "authorization":
                auth_header = v
                break
        if not auth_header.startswith("Bearer "):
            return None
        token = auth_header[7:].strip()
        with self.lock:
            uid = self.access_tokens.get(token)
            if not uid:
                return None
            return self.users_by_id.get(uid)

    def _lookup_template_unlocked(self, raw_id: str) -> Optional[Dict[str, Any]]:
        cleaned = (raw_id or "").strip()
        if not cleaned:
            return None
        if _is_valid_uuid(cleaned):
            tpl = self.templates.get(cleaned.lower()) or self.templates.get(cleaned)
            if tpl and tpl.get("is_active"):
                return tpl
        for tpl in self.templates.values():
            if tpl.get("is_active") and tpl.get("template_id") == cleaned:
                return tpl
        return None

    def _build_base_profile(self, tpl: Dict[str, Any]) -> Dict[str, Any]:
        docx_bytes = tpl.get("docx_bytes") or b""
        sha = hashlib.sha256(docx_bytes).hexdigest()
        return {
            "version": tpl.get("version") or "1.0.0",
            "source": "mock_ooxml_extractor",
            "template_sha": sha,
            "confidence": float(tpl.get("parse_confidence") or 0.78),
            "sections": {
                "abstract": {"label": "摘要", "page_break_before": True, "section_break": False, "detected_from": "sample"},
                "body": {"label": "正文", "page_break_before": False, "section_break": True, "detected_from": "sample"},
            },
            "styles": {
                "body": {
                    "label": "正文",
                    "font_east_asia": "宋体",
                    "font_ascii": "Times New Roman",
                    "font_size_half_pt": "24",
                    "bold": False,
                    "italic": False,
                    "line": "360",
                    "confidence": 0.9,
                },
                "heading_1": {
                    "label": "一级标题",
                    "font_east_asia": "黑体",
                    "font_ascii": "Times New Roman",
                    "font_size_half_pt": "32",
                    "bold": True,
                    "italic": False,
                    "alignment": "center",
                    "confidence": 0.85,
                },
            },
            "page_setup": {
                "page_width_twips": "11906",
                "page_height_twips": "16838",
                "margin_top_twips": "1440",
                "margin_bottom_twips": "1440",
                "orientation": "portrait",
            },
            "rule_pack": {
                "citation_style": "GB/T 7714-2015",
                "table_style": "",
            },
            "header": {"exists": True, "text": tpl.get("university_name", "") + "毕业设计"},
            "header_even": {"exists": False},
            "footer": {"exists": True, "has_page_field": True},
        }

    def _load_overrides(self, tpl: Dict[str, Any]) -> Tuple[Dict[str, Any], bool]:
        raw = tpl.get("format_rules") or ""
        if not raw.strip():
            return {}, False
        try:
            obj = json.loads(raw)
        except json.JSONDecodeError:
            return {}, False
        if isinstance(obj, dict) and isinstance(obj.get("v2_confirmed_profile"), dict):
            return deepcopy(obj["v2_confirmed_profile"]), True
        return {}, False

    def _apply_overrides(self, profile: Dict[str, Any], overrides: Dict[str, Any]) -> None:
        if not overrides:
            return
        if isinstance(overrides.get("styles"), dict):
            for role, rule in overrides["styles"].items():
                if not isinstance(rule, dict):
                    continue
                target = dict(profile["styles"].get(role, {"label": role}))
                for k, v in rule.items():
                    if k in {"bold", "italic"}:
                        continue
                    if k in {"bold_set", "italic_set"}:
                        continue
                    if v not in (None, "", []):
                        target[k] = v
                if rule.get("bold_set"):
                    target["bold"] = bool(rule.get("bold", False))
                    target["bold_set"] = True
                elif rule.get("bold"):
                    target["bold"] = True
                if rule.get("italic_set"):
                    target["italic"] = bool(rule.get("italic", False))
                    target["italic_set"] = True
                elif rule.get("italic"):
                    target["italic"] = True
                profile["styles"][role] = target
        if isinstance(overrides.get("page_setup"), dict):
            for k, v in overrides["page_setup"].items():
                if v not in (None, ""):
                    profile["page_setup"][k] = v
        if isinstance(overrides.get("rule_pack"), dict):
            for k, v in overrides["rule_pack"].items():
                if v not in (None, "", []):
                    profile["rule_pack"][k] = v
        if isinstance(overrides.get("sections"), dict):
            for k, v in overrides["sections"].items():
                if isinstance(v, dict):
                    profile["sections"][k] = {**profile["sections"].get(k, {}), **v}

    def _collect_review_items(self, profile: Dict[str, Any]) -> List[Dict[str, Any]]:
        items: List[Dict[str, Any]] = []
        for role in ("body", "heading_1", "heading_2", "abstract_title"):
            if role not in profile["styles"]:
                items.append(
                    {
                        "category": "style",
                        "key": role,
                        "field": "font_east_asia",
                        "status": "missing",
                        "suggestions": ["宋体", "黑体"],
                    }
                )
        if not profile.get("rule_pack", {}).get("table_style"):
            items.append(
                {
                    "category": "rule_pack",
                    "key": "table_style",
                    "field": "table_style",
                    "status": "missing",
                    "suggestions": ["three-line"],
                }
            )
        if not profile.get("page_setup", {}).get("margin_left_twips"):
            items.append(
                {
                    "category": "page_setup",
                    "key": "margin_left_twips",
                    "field": "margin_left_twips",
                    "status": "low_confidence",
                    "current_value": "",
                    "suggestions": ["1800"],
                }
            )
        return items

    def _build_profile_view(self, tpl: Dict[str, Any]) -> Dict[str, Any]:
        profile = self._build_base_profile(tpl)
        overrides, has_confirmed = self._load_overrides(tpl)
        if has_confirmed:
            self._apply_overrides(profile, overrides)
            profile["confidence"] = min(0.99, max(float(profile["confidence"]), 0.92))
        review_items = self._collect_review_items(profile)
        return {
            "template_id": tpl["id"],
            "template_code": tpl["template_id"],
            "template_name": tpl["name"],
            "version": tpl["version"],
            "source_file_path": tpl["file_path"],
            "confidence": profile["confidence"],
            "has_confirmed_overrides": has_confirmed,
            "updated_at": tpl["updated_at"],
            "profile": profile,
            "review_items": review_items,
        }


class _MockBackendHandler(BaseHTTPRequestHandler):
    server_version = "E2EMockBackend/1.0"

    def log_message(self, format: str, *args: Any) -> None:
        # 静默标准输出日志，防止干扰测试输出或泄露信息
        return

    def _state(self) -> MockBackendState:
        return self.server.state  # type: ignore[attr-defined]

    def _read_body(self) -> bytes:
        length = int(self.headers.get("Content-Length") or 0)
        return self.rfile.read(length) if length > 0 else b""

    def _send_json(self, status: int, payload: Dict[str, Any], extra_headers: Optional[Dict[str, str]] = None) -> None:
        raw = json.dumps(payload, ensure_ascii=False).encode("utf-8")
        self.send_response(status)
        self.send_header("Content-Type", "application/json; charset=utf-8")
        self.send_header("Content-Length", str(len(raw)))
        if extra_headers:
            for k, v in extra_headers.items():
                self.send_header(k, v)
        self.end_headers()
        self.wfile.write(raw)

    def _send_bytes(self, status: int, content_type: str, data: bytes, disposition: str) -> None:
        self.send_response(status)
        self.send_header("Content-Type", content_type)
        self.send_header("Content-Disposition", disposition)
        self.send_header("Cache-Control", "private, no-store")
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)

    def do_GET(self) -> None:
        self._dispatch("GET")

    def do_POST(self) -> None:
        self._dispatch("POST")

    def do_PUT(self) -> None:
        self._dispatch("PUT")

    def do_PATCH(self) -> None:
        self._dispatch("PATCH")

    def do_DELETE(self) -> None:
        self._dispatch("DELETE")

    def _dispatch(self, method: str) -> None:
        parsed = urllib_parse.urlparse(self.path)
        path = parsed.path
        query = urllib_parse.parse_qs(parsed.query)
        st = self._state()

        if method == "GET" and path == "/health":
            self._send_json(200, {"status": "ok", "rbac": "ready"})
            return

        if method == "GET" and path == "/api/config/public/paper-check":
            is_paid = not st.is_check_free
            self._send_json(
                200,
                {
                    "code": 200,
                    "msg": "success",
                    "data": {
                        "is_paper_check_paid": is_paid,
                        "max_free_checks": 999 if st.is_check_free else 2,
                        "max_file_size": 52428800,
                        "allowed_file_types": "pdf,docx",
                        "check_timeout": 300 if st.is_check_free else "",
                        "enable_pdf_check": True,
                        "enable_docx_check": True,
                        "paper_download_price": 9.9,
                    },
                },
            )
            return

        # Auth endpoints
        if path in {"/api/auth/register", "/api/v1/auth/register"} and method == "POST":
            self._handle_register()
            return
        if path in {"/api/auth/login", "/api/v1/auth/login"} and method == "POST":
            self._handle_login()
            return
        if path in {"/api/auth/profile", "/api/v1/auth/profile"} and method == "GET":
            user = st.auth_user(self.headers)
            if not user:
                self._send_json(401, {"code": 401, "msg": "user not authenticated"})
                return
            safe = {k: v for k, v in user.items() if k != "password_hash"}
            self._send_json(200, {"code": 200, "msg": "success", "data": safe})
            return
        if path in {"/api/auth/refresh", "/api/v1/auth/refresh"} and method == "POST":
            self._handle_refresh()
            return

        # Universities
        if path == "/api/v1/universities" and method == "GET":
            q = (query.get("q", [""])[0] or "").strip()
            page = max(1, int(query.get("page", ["1"])[0] or "1"))
            page_size = min(100, max(1, int(query.get("page_size", ["20"])[0] or "20")))
            with st.lock:
                filtered = [
                    u
                    for u in st.universities
                    if not q or q in u["name"] or q.lower() in (u.get("code") or "").lower()
                ]
            total = len(filtered)
            start = (page - 1) * page_size
            items = filtered[start : start + page_size]
            self._send_json(
                200,
                {
                    "code": 200,
                    "msg": "获取成功",
                    "data": {"page": page, "page_size": page_size, "total": total, "items": items},
                },
            )
            return

        m_admin_uni = re.match(r"^/api/v1/admin/universities/([^/]+)$", path)
        if m_admin_uni and method == "DELETE":
            self._handle_admin_delete_university(m_admin_uni.group(1))
            return

        # Upload private template
        if path in {"/api/paper/upload-template", "/api/v1/paper/upload-template"} and method == "POST":
            self._handle_upload_private_template()
            return

        # Admin templates
        if path == "/api/v1/admin/templates" and method in {"GET", "POST"}:
            self._handle_admin_templates_collection(method)
            return
        m_admin_tpl = re.match(r"^/api/v1/admin/templates/([^/]+)$", path)
        if m_admin_tpl and method in {"GET", "PUT", "DELETE"}:
            self._handle_admin_template_item(method, m_admin_tpl.group(1))
            return

        # Template Profile v2
        m_prof_confirm = re.match(r"^/api/v2/templates/([^/]+)/profile/confirm$", path)
        if m_prof_confirm and method == "PUT":
            self._handle_confirm_template_profile(urllib_parse.unquote(m_prof_confirm.group(1)))
            return
        m_prof = re.match(r"^/api/v2/templates/([^/]+)/profile$", path)
        if m_prof and method == "GET":
            self._handle_get_template_profile(urllib_parse.unquote(m_prof.group(1)))
            return

        # Papers & Jobs v2
        if path == "/api/v2/papers" and method == "POST":
            self._handle_create_paper_job()
            return
        m_job_run = re.match(r"^/api/v2/jobs/([^/]+)/run$", path)
        if m_job_run and method == "POST":
            self._handle_run_job(m_job_run.group(1))
            return
        m_job_diff = re.match(r"^/api/v2/jobs/([^/]+)/diff$", path)
        if m_job_diff and method == "GET":
            self._handle_job_diff(m_job_diff.group(1), query)
            return
        m_job_preview = re.match(r"^/api/v2/jobs/([^/]+)/preview$", path)
        if m_job_preview and method == "GET":
            self._handle_job_preview(m_job_preview.group(1), query)
            return
        m_job_confirm = re.match(r"^/api/v2/jobs/([^/]+)/confirm$", path)
        if m_job_confirm and method == "PATCH":
            self._handle_job_confirm(m_job_confirm.group(1))
            return
        m_job_download = re.match(r"^/api/v2/jobs/([^/]+)/download$", path)
        if m_job_download and method == "GET":
            self._handle_job_download(m_job_download.group(1))
            return
        m_job_get = re.match(r"^/api/v2/jobs/([^/]+)$", path)
        if m_job_get and method == "GET":
            self._handle_get_job(m_job_get.group(1))
            return

        self._send_json(404, {"code": 404, "msg": "route not found"})

    def _read_json_body(self) -> Tuple[Optional[Dict[str, Any]], bool]:
        raw = self._read_body()
        if not raw.strip():
            return None, False
        try:
            obj = json.loads(raw.decode("utf-8"))
        except (UnicodeDecodeError, json.JSONDecodeError):
            return None, False
        if not isinstance(obj, dict):
            return None, False
        return obj, True

    def _handle_register(self) -> None:
        st = self._state()
        payload, ok = self._read_json_body()
        if not ok or payload is None:
            self._send_json(400, {"code": 400, "msg": "invalid register payload"})
            return
        username = str(payload.get("username") or "").strip()
        email = str(payload.get("email") or "").strip()
        password = str(payload.get("password") or "")
        if not username or "@" not in email or not _is_password_complex(password):
            self._send_json(400, {"code": 400, "msg": "invalid registration parameters or weak password"})
            return
        with st.lock:
            if username.lower() in st.users_by_username or email.lower() in st.users_by_email:
                self._send_json(400, {"code": 400, "msg": "username or email already exists"})
                return
            user = st._create_user_unlocked(username=username, email=email, password=password)
            tokens = st._issue_tokens_unlocked(user)
        self._send_json(
            201,
            {"code": 201, "msg": "created", "data": tokens},
            extra_headers={"Set-Cookie": f"refresh_token={tokens['refresh_token']}; HttpOnly; SameSite=Lax"},
        )

    def _handle_login(self) -> None:
        st = self._state()
        client_ip = self.client_address[0] if self.client_address else "127.0.0.1"
        if not st.allow_login_request(client_ip):
            self._send_json(429, {"error": "rate limit exceeded"})
            return
        payload, ok = self._read_json_body()
        if not ok or payload is None:
            self._send_json(400, {"code": 400, "msg": "invalid login payload"})
            return
        account = str(payload.get("email") or "").strip()
        password = str(payload.get("password") or "")
        if not account or not password:
            self._send_json(400, {"code": 400, "msg": "email and password are required"})
            return
        pwd_hash = hashlib.sha256(password.encode("utf-8")).hexdigest()
        with st.lock:
            uid = (
                st.users_by_email.get(account.lower())
                if "@" in account
                else st.users_by_username.get(account.lower())
            )
            user = st.users_by_id.get(uid) if uid else None
            if not user or user["password_hash"] != pwd_hash or user["status"] != "active":
                self._send_json(401, {"code": 401, "msg": "invalid credentials"})
                return
            tokens = st._issue_tokens_unlocked(user)
        self._send_json(
            200,
            {"code": 200, "msg": "success", "data": tokens},
            extra_headers={"Set-Cookie": f"refresh_token={tokens['refresh_token']}; HttpOnly; SameSite=Lax"},
        )

    def _handle_refresh(self) -> None:
        st = self._state()
        raw = self._read_body()
        rt = ""
        if raw.strip():
            try:
                obj = json.loads(raw.decode("utf-8"))
                if isinstance(obj, dict):
                    rt = str(obj.get("refresh_token") or "").strip()
            except (UnicodeDecodeError, json.JSONDecodeError):
                pass
        if not rt:
            cookie_hdr = self.headers.get("Cookie") or ""
            m = re.search(r"refresh_token=([^;\s]+)", cookie_hdr)
            if m:
                rt = m.group(1)
        if not rt:
            self._send_json(401, {"code": 401, "msg": "refresh token required"})
            return
        with st.lock:
            uid = st.refresh_tokens.pop(rt, None)
            user = st.users_by_id.get(uid) if uid else None
            if not user:
                self._send_json(401, {"code": 401, "msg": "invalid refresh token"})
                return
            tokens = st._issue_tokens_unlocked(user)
        self._send_json(200, {"code": 200, "msg": "success", "data": tokens})

    def _handle_upload_private_template(self) -> None:
        st = self._state()
        user = st.auth_user(self.headers)
        if not user:
            self._send_json(401, {"code": 401, "msg": "user not authenticated"})
            return
        raw = self._read_body()
        fields, files = _parse_multipart(self.headers.get("Content-Type", ""), raw)
        file_entry = files.get("file")
        if not file_entry:
            self._send_json(400, {"code": 400, "msg": "template file is required"})
            return
        filename, file_bytes = file_entry
        if not filename.lower().endswith(".docx"):
            self._send_json(400, {"code": 400, "msg": "only .docx files are supported"})
            return
        if not inspect_docx_bytes(file_bytes, require_non_empty_text=False).is_valid_ooxml:
            self._send_json(400, {"code": 400, "msg": "unsafe or invalid DOCX"})
            return
        univ_name = (fields.get("university_name") or "").strip()
        if not univ_name:
            self._send_json(400, {"code": 400, "msg": "university_name is required"})
            return

        tpl_uuid = str(uuid.uuid4())
        tpl_code = f"priv_{tpl_uuid[:8]}"
        with st.lock:
            uni = next((u for u in st.universities if u["name"] == univ_name), None)
            if uni is None:
                next_id = max((int(u["id"]) for u in st.universities), default=0) + 1
                uni = {
                    "id": next_id,
                    "name": univ_name,
                    "code": f"E2E_{next_id}",
                    "template_id": None,
                    "tags": [],
                }
                st.universities.append(uni)
            uni_id = int(uni["id"])
            st.templates[tpl_uuid] = {
                "id": tpl_uuid,
                "template_id": tpl_code,
                "name": f"{univ_name}私有模板",
                "university_id": uni_id,
                "university_name": univ_name,
                "document_type": fields.get("document_type") or "本科论文",
                "version": "1.0.0",
                "owner_user_id": user["id"],
                "is_public": False,
                "is_active": True,
                "file_path": f"private/template_uploads/{tpl_uuid}/template.docx",
                "docx_bytes": file_bytes,
                "format_rules": "",
                "parse_confidence": 0.72,
                "updated_at": _utc_iso(),
            }
        self._send_json(
            201,
            {
                "code": 201,
                "msg": "created",
                "data": {
                    "message": "template uploaded",
                    "id": tpl_uuid,
                    "university_id": uni_id,
                    "university_name": univ_name,
                    "document_type": fields.get("document_type") or "本科论文",
                    "subject": fields.get("subject") or "综合",
                },
            },
        )

    def _require_admin(self) -> Optional[Dict[str, Any]]:
        st = self._state()
        user = st.auth_user(self.headers)
        if not user:
            self._send_json(401, {"code": 401, "msg": "user not authenticated"})
            return None
        if user.get("role") not in {"admin", "super_admin"}:
            self._send_json(403, {"code": 403, "msg": "权限不足", "data": {"detail": "需要管理员权限"}})
            return None
        return user

    def _handle_admin_delete_university(self, raw_id: str) -> None:
        st = self._state()
        if not self._require_admin():
            return
        try:
            uid = int(raw_id)
        except ValueError:
            self._send_json(400, {"code": 400, "msg": "无效的高校ID"})
            return
        with st.lock:
            idx = next((i for i, u in enumerate(st.universities) if int(u["id"]) == uid), None)
            if idx is None:
                self._send_json(404, {"code": 404, "msg": "高校不存在"})
                return
            st.universities.pop(idx)
            to_del = [tid for tid, tpl in st.templates.items() if tpl.get("university_id") == uid]
            for tid in to_del:
                st.templates.pop(tid, None)
        self._send_json(200, {"code": 200, "msg": "删除成功", "data": {"id": uid}})

    def _handle_admin_templates_collection(self, method: str) -> None:
        st = self._state()
        if not self._require_admin():
            return
        if method == "GET":
            with st.lock:
                items = [
                    {k: v for k, v in tpl.items() if k != "docx_bytes"}
                    for tpl in st.templates.values()
                ]
            self._send_json(
                200,
                {"code": 200, "msg": "success", "data": {"items": items, "templates": items, "total": len(items), "page": 1, "page_size": 20}},
            )
            return
        payload, ok = self._read_json_body()
        if not ok or payload is None:
            self._send_json(400, {"code": 400, "msg": "请求参数错误"})
            return
        tpl_uuid = str(uuid.uuid4())
        with st.lock:
            tpl = {
                "id": tpl_uuid,
                "template_id": payload.get("template_id") or f"tpl_{tpl_uuid[:8]}",
                "name": payload.get("name") or "临时管理员模板",
                "university_id": payload.get("university_id"),
                "university_name": "测试高校",
                "document_type": payload.get("document_type") or "本科论文",
                "version": payload.get("version") or "1.0.0",
                "owner_user_id": None,
                "is_public": bool(payload.get("is_public", True)),
                "is_active": bool(payload.get("is_active", True)),
                "file_path": payload.get("file_path") or "",
                "docx_bytes": b"",
                "format_rules": payload.get("format_rules") or "",
                "parse_confidence": 0.5,
                "updated_at": _utc_iso(),
            }
            st.templates[tpl_uuid] = tpl
            out = {k: v for k, v in tpl.items() if k != "docx_bytes"}
        self._send_json(200, {"code": 200, "msg": "创建成功", "data": out})

    def _handle_admin_template_item(self, method: str, raw_id: str) -> None:
        st = self._state()
        if not self._require_admin():
            return
        if not _is_valid_uuid(raw_id):
            self._send_json(400, {"code": 400, "msg": "无效的模板ID"})
            return
        with st.lock:
            tpl = st.templates.get(raw_id.lower()) or st.templates.get(raw_id)
            if not tpl:
                self._send_json(404, {"code": 404, "msg": "模板不存在"})
                return
            if method == "GET":
                out = {k: v for k, v in tpl.items() if k != "docx_bytes"}
                self._send_json(200, {"code": 200, "msg": "success", "data": out})
                return
            if method == "DELETE":
                st.templates.pop(tpl["id"], None)
                self._send_json(200, {"code": 200, "msg": "删除成功", "data": {"id": tpl["id"]}})
                return
            payload, ok = self._read_json_body()
            if not ok or payload is None:
                self._send_json(400, {"code": 400, "msg": "请求参数错误"})
                return
            if isinstance(payload.get("format_rules"), str) and payload["format_rules"] != "":
                tpl["format_rules"] = payload["format_rules"]
            if "name" in payload and payload["name"]:
                tpl["name"] = str(payload["name"])
            if "is_active" in payload and isinstance(payload["is_active"], bool):
                tpl["is_active"] = payload["is_active"]
            tpl["updated_at"] = _utc_iso()
            out = {k: v for k, v in tpl.items() if k != "docx_bytes"}
            self._send_json(200, {"code": 200, "msg": "更新成功", "data": out})

    def _handle_get_template_profile(self, template_id: str) -> None:
        st = self._state()
        user = st.auth_user(self.headers)
        if not user:
            self._send_json(401, {"code": 401, "msg": "user not authenticated"})
            return
        with st.lock:
            tpl = st._lookup_template_unlocked(template_id)
            if not tpl:
                self._send_json(404, {"code": 404, "msg": "job not found"})
                return
            owner = tpl.get("owner_user_id")
            if owner is not None and owner != user["id"]:
                self._send_json(404, {"code": 404, "msg": "job not found"})
                return
            if not tpl.get("file_path") or not tpl.get("docx_bytes"):
                self._send_json(422, {"code": 422, "msg": "template docx missing"})
                return
            view = st._build_profile_view(tpl)
        self._send_json(200, {"code": 200, "msg": "success", "data": view})

    def _handle_confirm_template_profile(self, template_id: str) -> None:
        st = self._state()
        user = st.auth_user(self.headers)
        if not user:
            self._send_json(401, {"code": 401, "msg": "user not authenticated"})
            return
        payload, ok = self._read_json_body()
        if not ok or payload is None:
            self._send_json(400, {"code": 400, "msg": "invalid template profile confirmation payload"})
            return

        is_admin = user.get("role") in {"admin", "super_admin"}
        with st.lock:
            tpl = st._lookup_template_unlocked(template_id)
            if not tpl:
                self._send_json(404, {"code": 404, "msg": "job not found"})
                return
            owner = tpl.get("owner_user_id")
            if owner is not None and owner != user["id"]:
                self._send_json(404, {"code": 404, "msg": "job not found"})
                return
            if owner is None and not is_admin:
                self._send_json(403, {"code": 403, "msg": "forbidden to confirm rules for this template"})
                return
            if not tpl.get("file_path") or not tpl.get("docx_bytes"):
                self._send_json(422, {"code": 422, "msg": "template docx missing"})
                return

            existing_overrides, _ = st._load_overrides(tpl)
            merged = deepcopy(existing_overrides)
            merged["confirmed_by"] = user["id"]
            merged["confirmed_at"] = _utc_iso()
            if isinstance(payload.get("note"), str):
                merged["note"] = payload["note"]

            if isinstance(payload.get("styles"), dict):
                merged.setdefault("styles", {})
                for role, rule in payload["styles"].items():
                    if not isinstance(rule, dict):
                        continue
                    cur = dict(merged["styles"].get(role, {}))
                    for k, v in rule.items():
                        if k in {"bold", "italic"}:
                            continue
                        if k in {"bold_set", "italic_set"}:
                            continue
                        if v not in (None, "", []):
                            cur[k] = v
                    if rule.get("bold_set"):
                        cur["bold"] = bool(rule.get("bold", False))
                        cur["bold_set"] = True
                    elif rule.get("bold"):
                        cur["bold"] = True
                    if rule.get("italic_set"):
                        cur["italic"] = bool(rule.get("italic", False))
                        cur["italic_set"] = True
                    elif rule.get("italic"):
                        cur["italic"] = True
                    merged["styles"][role] = cur

            for sec_key in ("page_setup", "rule_pack", "header", "header_even", "footer"):
                if isinstance(payload.get(sec_key), dict):
                    cur_sec = dict(merged.get(sec_key, {}))
                    for k, v in payload[sec_key].items():
                        if v not in (None, "", []):
                            cur_sec[k] = v
                    merged[sec_key] = cur_sec

            if isinstance(payload.get("sections"), dict):
                merged.setdefault("sections", {})
                for k, v in payload["sections"].items():
                    if isinstance(v, dict):
                        merged["sections"][k] = {**merged["sections"].get(k, {}), **v}

            raw_rules: Dict[str, Any] = {}
            if (tpl.get("format_rules") or "").strip():
                try:
                    loaded = json.loads(tpl["format_rules"])
                    if isinstance(loaded, dict):
                        raw_rules = loaded
                except json.JSONDecodeError:
                    raw_rules = {}
            raw_rules["v2_confirmed_profile"] = merged
            tpl["format_rules"] = json.dumps(raw_rules, ensure_ascii=False)
            tpl["updated_at"] = _utc_iso()
            view = st._build_profile_view(tpl)
        self._send_json(200, {"code": 200, "msg": "template profile confirmed", "data": view})

    def _handle_create_paper_job(self) -> None:
        st = self._state()
        user = st.auth_user(self.headers)
        if not user:
            self._send_json(401, {"code": 401, "msg": "user not authenticated"})
            return
        raw = self._read_body()
        fields, files = _parse_multipart(self.headers.get("Content-Type", ""), raw)
        file_entry = files.get("paper") or files.get("file")
        if not file_entry:
            self._send_json(400, {"code": 400, "msg": "paper file is required"})
            return
        filename, paper_bytes = file_entry
        if not filename.lower().endswith(".docx"):
            self._send_json(400, {"code": 400, "msg": "only .docx files are supported"})
            return
        if not paper_bytes or not inspect_docx_bytes(paper_bytes, require_non_empty_text=False).is_valid_ooxml:
            self._send_json(400, {"code": 400, "msg": "unsafe or invalid DOCX"})
            return

        raw_tpl_id = (fields.get("template_id") or "").strip()
        if not raw_tpl_id:
            self._send_json(400, {"code": 400, "msg": "请选择学校模板"})
            return
        if raw_tpl_id == "00000000-0000-0000-0000-000000000000":
            self._send_json(400, {"code": 400, "msg": "invalid template_id"})
            return

        with st.lock:
            tpl: Optional[Dict[str, Any]] = None
            if raw_tpl_id.isdigit() and int(raw_tpl_id) > 0:
                uid_int = int(raw_tpl_id)
                uni = next((u for u in st.universities if u["id"] == uid_int), None)
                if uni and uni.get("template_id"):
                    tpl = st.templates.get(uni["template_id"])
            elif _is_valid_uuid(raw_tpl_id):
                tpl = st.templates.get(raw_tpl_id.lower()) or st.templates.get(raw_tpl_id)
            else:
                self._send_json(400, {"code": 400, "msg": "invalid template_id"})
                return

            if not tpl or not tpl.get("is_active"):
                self._send_json(404, {"code": 404, "msg": "job not found"})
                return
            if tpl.get("owner_user_id") is not None and tpl["owner_user_id"] != user["id"]:
                self._send_json(404, {"code": 404, "msg": "job not found"})
                return
            if not tpl.get("file_path") or not tpl.get("docx_bytes"):
                self._send_json(422, {"code": 422, "msg": "template docx missing"})
                return

            job_id = str(uuid.uuid4())
            job = {
                "id": job_id,
                "user_id": user["id"],
                "template_id": tpl["id"],
                "title": (fields.get("title") or filename).strip(),
                "status": "uploaded",
                "stage": "queued",
                "confirmed": False,
                "download_ready": False,
                "created_at": _utc_iso(),
                "updated_at": _utc_iso(),
            }
            st.jobs[job_id] = {
                "view": job,
                "original_bytes": paper_bytes,
                "corrected_bytes": b"",
                "diff_entries": [],
            }
        self._send_json(
            201,
            {
                "code": 201,
                "msg": "paper job created",
                "data": {"job": job, "job_id": job_id},
            },
        )

    def _get_owned_job(self, job_id: str) -> Optional[Tuple[Dict[str, Any], Dict[str, Any]]]:
        st = self._state()
        user = st.auth_user(self.headers)
        if not user:
            self._send_json(401, {"code": 401, "msg": "user not authenticated"})
            return None
        if not _is_valid_uuid(job_id):
            self._send_json(400, {"code": 400, "msg": "invalid job_id"})
            return None
        with st.lock:
            record = st.jobs.get(job_id.lower()) or st.jobs.get(job_id)
            if not record or record["view"]["user_id"] != user["id"]:
                self._send_json(404, {"code": 404, "msg": "job not found"})
                return None
            return user, record

    def _handle_run_job(self, job_id: str) -> None:
        st = self._state()
        res = self._get_owned_job(job_id)
        if not res:
            return
        _, record = res
        with st.lock:
            tpl = st.templates.get(record["view"]["template_id"])
            tpl_name = tpl["name"] if tpl else "默认模板"
            marker = f"[E2E格式化校验完成] 已按模板「{tpl_name}」完成段落与样式对齐。"
            corrected = _patch_docx_with_marker(record["original_bytes"], marker)
            record["corrected_bytes"] = corrected
            record["diff_entries"] = [
                {
                    "id": "diff-1",
                    "category": "style",
                    "severity": "info",
                    "location": "body",
                    "before": "默认字体",
                    "after": "宋体 12pt",
                    "message": "已统一正文字体字号",
                },
                {
                    "id": "diff-2",
                    "category": "page_setup",
                    "severity": "warning",
                    "location": "section_1",
                    "before": "默认页边距",
                    "after": "A4 标准页边距",
                    "message": "已调整页面设置",
                },
            ]
            view = record["view"]
            view["status"] = "verified_pass"
            view["stage"] = "verified"
            view["download_ready"] = True
            view["updated_at"] = _utc_iso()
            out_view = deepcopy(view)
        self._send_json(
            200,
            {
                "code": 200,
                "msg": "job run completed",
                "data": {
                    "job": out_view,
                    "job_id": out_view["id"],
                    "download_url": f"/api/v2/jobs/{out_view['id']}/download",
                },
            },
        )

    def _handle_get_job(self, job_id: str) -> None:
        res = self._get_owned_job(job_id)
        if not res:
            return
        _, record = res
        self._send_json(200, {"code": 200, "msg": "job found", "data": deepcopy(record["view"])})

    def _handle_job_diff(self, job_id: str, query: Dict[str, List[str]]) -> None:
        res = self._get_owned_job(job_id)
        if not res:
            return
        _, record = res
        page = max(1, int(query.get("page", ["1"])[0] or "1"))
        page_size = min(200, max(1, int(query.get("page_size", ["20"])[0] or "20")))
        category = (query.get("category", [""])[0] or "").strip()
        severity = (query.get("severity", [""])[0] or "").strip()
        entries = list(record["diff_entries"])
        if category:
            entries = [e for e in entries if e["category"] == category]
        if severity:
            entries = [e for e in entries if e["severity"] == severity]
        total = len(entries)
        start = (page - 1) * page_size
        sliced = entries[start : start + page_size]
        self._send_json(
            200,
            {
                "code": 200,
                "msg": "job diff",
                "data": {
                    "job_id": record["view"]["id"],
                    "total": total,
                    "page": page,
                    "page_size": page_size,
                    "total_pages": max(1, (total + page_size - 1) // page_size),
                    "categories": ["style", "page_setup"],
                    "severities": ["info", "warning"],
                    "entries": sliced,
                    "summary": {"total_changes": total},
                },
            },
        )

    def _handle_job_preview(self, job_id: str, query: Dict[str, List[str]]) -> None:
        res = self._get_owned_job(job_id)
        if not res:
            return
        _, record = res
        side = (query.get("side", ["original"])[0] or "original").strip()
        if side not in {"original", "corrected"}:
            self._send_json(400, {"code": 400, "msg": "invalid side"})
            return
        if side == "corrected":
            if not record["view"]["download_ready"] or not record["corrected_bytes"]:
                self._send_json(409, {"code": 409, "msg": "job not ready for download"})
                return
            data = record["corrected_bytes"]
            disp = 'inline; filename="corrected.docx"'
        else:
            data = record["original_bytes"]
            disp = 'inline; filename="original.docx"'
        self._send_bytes(200, DOCX_CONTENT_TYPE, data, disp)

    def _handle_job_confirm(self, job_id: str) -> None:
        st = self._state()
        res = self._get_owned_job(job_id)
        if not res:
            return
        _, record = res
        payload, ok = self._read_json_body()
        if not ok or payload is None:
            self._send_json(400, {"code": 400, "msg": "invalid request body"})
            return
        confirmed = bool(payload.get("confirmed", False))
        with st.lock:
            record["view"]["confirmed"] = confirmed
            record["view"]["updated_at"] = _utc_iso()
            out_view = deepcopy(record["view"])
        self._send_json(
            200,
            {"code": 200, "msg": "job confirmation updated", "data": {"job": out_view, "confirmed": confirmed}},
        )

    def _handle_job_download(self, job_id: str) -> None:
        st = self._state()
        res = self._get_owned_job(job_id)
        if not res:
            return
        user, record = res
        with st.lock:
            if not record["view"]["download_ready"] or not record["corrected_bytes"]:
                self._send_json(409, {"code": 409, "msg": "job not ready for download"})
                return
            grant_key = (user["id"], record["view"]["id"])
            if grant_key not in st.download_grants:
                if not st.is_check_free and user.get("role") not in {"admin", "super_admin"}:
                    if int(user.get("free_checks", 0)) > 0:
                        user["free_checks"] = int(user["free_checks"]) - 1
                        st.download_grants.add(grant_key)
                    else:
                        self._send_json(
                            402,
                            {
                                "code": 402,
                                "msg": "免费额度已用完，请支付后下载",
                                "error": "payment_required",
                                "service_type": "paper_download",
                                "price": 9.9,
                                "job_id": record["view"]["id"],
                                "free_remaining": 0,
                                "accepts": ["wechat", "alipay"],
                            },
                        )
                        return
                else:
                    st.download_grants.add(grant_key)
            data = record["corrected_bytes"]
        self._send_bytes(200, DOCX_CONTENT_TYPE, data, 'attachment; filename="final.docx"')


class _MockViteProxyHandler(BaseHTTPRequestHandler):
    """仿真 Vite 5173 开发服务器：服务首页 HTML 并将 /api/* 代理至 Mock 后端。"""

    server_version = "E2EMockVite/1.0"

    def log_message(self, format: str, *args: Any) -> None:
        return

    def do_GET(self) -> None:
        self._handle("GET")

    def do_POST(self) -> None:
        self._handle("POST")

    def do_PUT(self) -> None:
        self._handle("PUT")

    def do_PATCH(self) -> None:
        self._handle("PATCH")

    def do_DELETE(self) -> None:
        self._handle("DELETE")

    def _handle(self, method: str) -> None:
        parsed = urllib_parse.urlparse(self.path)
        if parsed.path in {"/", "/index.html"} and method == "GET":
            html = (
                "<!doctype html><html lang='zh-CN'><head><meta charset='UTF-8'>"
                "<title>论文格式检查系统</title></head>"
                "<body><div id='app'></div>"
                "<script type='module' src='/src/main.js'></script></body></html>"
            ).encode("utf-8")
            self.send_response(200)
            self.send_header("Content-Type", "text/html; charset=utf-8")
            self.send_header("Content-Length", str(len(html)))
            self.end_headers()
            self.wfile.write(html)
            return
        if parsed.path in {"/favicon.svg", "/favicon1.svg"} and method == "GET":
            svg = b"<svg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 16 16'></svg>"
            self.send_response(200)
            self.send_header("Content-Type", "image/svg+xml")
            self.send_header("Content-Length", str(len(svg)))
            self.end_headers()
            self.wfile.write(svg)
            return
        if parsed.path.startswith("/api/") or parsed.path.startswith("/uploads/"):
            self._proxy_to_backend(method)
            return
        self.send_response(404)
        self.end_headers()

    def _proxy_to_backend(self, method: str) -> None:
        backend_url: str = self.server.backend_url  # type: ignore[attr-defined]
        target = f"{backend_url}{self.path}"
        length = int(self.headers.get("Content-Length") or 0)
        body = self.rfile.read(length) if length > 0 else None
        fwd_headers: Dict[str, str] = {}
        for k, v in self.headers.items():
            if k.lower() in {"host", "content-length", "connection"}:
                continue
            fwd_headers[k] = v

        opener = urllib_request.build_opener(urllib_request.ProxyHandler({}))
        req = urllib_request.Request(url=target, data=body, headers=fwd_headers, method=method)
        try:
            with opener.open(req, timeout=30.0) as resp:
                resp_body = resp.read()
                status = int(resp.status)
                resp_headers = list(resp.headers.items())
        except urllib_error.HTTPError as exc:
            resp_body = exc.read() if exc.fp else b""
            status = int(exc.code)
            resp_headers = list(exc.headers.items()) if exc.headers else []

        self.send_response(status)
        for hk, hv in resp_headers:
            if hk.lower() in {"transfer-encoding", "connection", "content-length", "server", "date"}:
                continue
            self.send_header(hk, hv)
        self.send_header("Content-Length", str(len(resp_body)))
        self.end_headers()
        self.wfile.write(resp_body)


class MockServerCluster:
    """管理 Mock Backend + Mock Vite Proxy 生命周期的上下文管理器。"""

    def __init__(
        self,
        *,
        enable_login_rate_limit: bool = False,
        login_rate_per_sec: float = 1.0,
        login_capacity: float = 5.0,
    ) -> None:
        self.state = MockBackendState(
            enable_login_rate_limit=enable_login_rate_limit,
            login_rate_per_sec=login_rate_per_sec,
            login_capacity=login_capacity,
        )
        self.backend_server = ThreadingHTTPServer(("127.0.0.1", 0), _MockBackendHandler)
        self.backend_server.state = self.state  # type: ignore[attr-defined]
        self.backend_url = f"http://127.0.0.1:{self.backend_server.server_address[1]}"

        self.frontend_server = ThreadingHTTPServer(("127.0.0.1", 0), _MockViteProxyHandler)
        self.frontend_server.backend_url = self.backend_url  # type: ignore[attr-defined]
        self.frontend_url = f"http://127.0.0.1:{self.frontend_server.server_address[1]}"

        self._threads: List[threading.Thread] = []

    def __enter__(self) -> "MockServerCluster":
        for srv, name in ((self.backend_server, "MockBackend"), (self.frontend_server, "MockVite")):
            t = threading.Thread(target=srv.serve_forever, name=name, daemon=True)
            t.start()
            self._threads.append(t)
        return self

    def __exit__(self, exc_type: Any, exc: Any, tb: Any) -> None:
        self.backend_server.shutdown()
        self.backend_server.server_close()
        self.frontend_server.shutdown()
        self.frontend_server.server_close()
        for t in self._threads:
            t.join(timeout=2.0)
