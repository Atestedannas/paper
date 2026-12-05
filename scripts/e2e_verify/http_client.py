# -*- coding: utf-8 -*-
"""纯标准库 HTTP / Multipart 客户端。

特性：
1. 基于 urllib.request，兼容 Python 3.10 与 3.13，零第三方依赖。
2. 正确捕获 HTTPError 并统一封装 HttpResponse（status, headers, raw_body, json_body, code, msg, data）。
3. Multipart/form-data 上传支持 UTF-8 中文文件名（如 "19软工9半卢堰鑫.docx"）。
4. 内置针对登录接口的轻量节流与异常消息脱敏。
"""

from dataclasses import dataclass
import json
import mimetypes
import threading
import time
from typing import Any, Dict, Iterable, Mapping, Optional, Tuple
from urllib import error as urllib_error
from urllib import parse as urllib_parse
from urllib import request as urllib_request
import uuid

from .config import SensitiveRedactor


@dataclass
class HttpResponse:
    """统一 HTTP 响应封装。"""

    status: int
    headers: Dict[str, str]
    raw_body: bytes
    json_body: Optional[Dict[str, Any]] = None
    url: str = ""

    @property
    def code(self) -> Optional[int]:
        if isinstance(self.json_body, dict) and "code" in self.json_body:
            val = self.json_body.get("code")
            return val if isinstance(val, int) else None
        return None

    @property
    def msg(self) -> str:
        if isinstance(self.json_body, dict):
            val = self.json_body.get("msg")
            if isinstance(val, str):
                return val
            err = self.json_body.get("error")
            if isinstance(err, str):
                return err
        return ""

    @property
    def data(self) -> Any:
        if isinstance(self.json_body, dict):
            return self.json_body.get("data")
        return None

    def header(self, name: str, default: str = "") -> str:
        target = name.lower()
        for k, v in self.headers.items():
            if k.lower() == target:
                return v
        return default

    def text(self) -> str:
        return self.raw_body.decode("utf-8", errors="replace")


class HttpClientError(RuntimeError):
    """带脱敏信息的 HTTP 客户端异常。"""


def _sanitize_header_param(value: Any) -> str:
    """剔除 CR/LF 并转义双引号，防止 Multipart Content-Disposition Header 注入。"""
    return str(value).replace("\r", "").replace("\n", "").replace('"', "'")


def encode_multipart_formdata(
    fields: Optional[Mapping[str, Any]] = None,
    files: Optional[Iterable[Tuple[str, str, bytes, Optional[str]]]] = None,
) -> Tuple[bytes, str]:
    """手动构造 RFC 7578 兼容的 multipart/form-data 请求体，完整保留 UTF-8 中文文件名。"""
    boundary = f"----E2EBoundary{uuid.uuid4().hex}"
    chunks: list[bytes] = []

    if fields:
        for key, value in fields.items():
            if value is None:
                continue
            safe_key = _sanitize_header_param(key)
            chunks.append(f"--{boundary}\r\n".encode("ascii"))
            chunks.append(
                f'Content-Disposition: form-data; name="{safe_key}"\r\n\r\n'.encode("utf-8")
            )
            chunks.append(str(value).encode("utf-8"))
            chunks.append(b"\r\n")

    if files:
        for field_name, filename, content, content_type in files:
            safe_field = _sanitize_header_param(field_name)
            safe_filename = _sanitize_header_param(filename)
            guessed_type = content_type
            if not guessed_type:
                if safe_filename.lower().endswith(".docx"):
                    guessed_type = (
                        "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
                    )
                else:
                    guessed_type = mimetypes.guess_type(safe_filename)[0] or "application/octet-stream"
            safe_type = str(guessed_type).replace("\r", "").replace("\n", "")
            chunks.append(f"--{boundary}\r\n".encode("ascii"))
            # 直接写入 UTF-8 文件名，供 Go net/http multipart.Reader 准确解析中文文件名
            disp = (
                f'Content-Disposition: form-data; name="{safe_field}"; '
                f'filename="{safe_filename}"\r\n'
            )
            chunks.append(disp.encode("utf-8"))
            chunks.append(f"Content-Type: {safe_type}\r\n\r\n".encode("ascii"))
            chunks.append(content)
            chunks.append(b"\r\n")

    chunks.append(f"--{boundary}--\r\n".encode("ascii"))
    body = b"".join(chunks)
    content_type_header = f"multipart/form-data; boundary={boundary}"
    return body, content_type_header


class HttpClient:
    """轻量级 REST / Multipart 客户端，支持基础 URL、自动节流、429 退避重试及响应解包。"""

    def __init__(
        self,
        base_url: str,
        timeout_seconds: float = 120.0,
        redactor: Optional[SensitiveRedactor] = None,
        login_min_interval_sec: float = 0.0,
        login_429_backoff_sec: float = 1.15,
    ) -> None:
        self.base_url = base_url.rstrip("/")
        self.timeout_seconds = timeout_seconds
        self.redactor = redactor or SensitiveRedactor()
        self.login_min_interval_sec = max(0.0, float(login_min_interval_sec))
        self.login_429_backoff_sec = max(0.0, float(login_429_backoff_sec))
        self._login_state: Dict[str, Any] = {"lock": threading.Lock(), "last_ts": 0.0}
        # 禁用环境代理，防止本地 127.0.0.1 / localhost 流量被系统代理劫持
        self._opener = urllib_request.build_opener(urllib_request.ProxyHandler({}))

    @staticmethod
    def _is_login_path(path: str) -> bool:
        parsed_path = urllib_parse.urlparse(path).path.rstrip("/")
        return parsed_path.endswith("/auth/login")

    def _build_url(self, path: str, query: Optional[Mapping[str, Any]] = None) -> str:
        if path.startswith("http://") or path.startswith("https://"):
            url = path
        else:
            rel = path if path.startswith("/") else f"/{path}"
            url = f"{self.base_url}{rel}"
        if query:
            filtered = {k: v for k, v in query.items() if v is not None and v != ""}
            if filtered:
                sep = "&" if "?" in url else "?"
                url = f"{url}{sep}{urllib_parse.urlencode(filtered)}"
        return url

    def _maybe_throttle_login(self, path: str) -> None:
        if self.login_min_interval_sec <= 0:
            return
        if self._is_login_path(path):
            with self._login_state["lock"]:
                last_ts = float(self._login_state["last_ts"])
                if last_ts > 0.0:
                    now = time.monotonic()
                    elapsed = now - last_ts
                    if elapsed < self.login_min_interval_sec:
                        time.sleep(self.login_min_interval_sec - elapsed)
                self._login_state["last_ts"] = time.monotonic()

    def _send_once(
        self,
        method: str,
        url: str,
        body_bytes: Optional[bytes],
        req_headers: Dict[str, str],
        effective_timeout: float,
    ) -> Tuple[int, Dict[str, str], bytes]:
        req = urllib_request.Request(
            url=url,
            data=body_bytes,
            headers=req_headers,
            method=method.upper(),
        )
        try:
            with self._opener.open(req, timeout=effective_timeout) as resp:
                resp_bytes = resp.read()
                resp_headers = {k: v for k, v in resp.headers.items()}
                status = int(resp.status)
                return status, resp_headers, resp_bytes
        except urllib_error.HTTPError as exc:
            resp_bytes = exc.read() if exc.fp else b""
            resp_headers = {k: v for k, v in exc.headers.items()} if exc.headers else {}
            status = int(exc.code)
            return status, resp_headers, resp_bytes
        except urllib_error.URLError as exc:
            safe_reason = self.redactor.redact_text(str(exc.reason))
            raise HttpClientError(f"HTTP 请求连接失败 [{method.upper()} {url}]: {safe_reason}") from exc
        except OSError as exc:
            safe_err = self.redactor.redact_text(str(exc))
            raise HttpClientError(f"HTTP 网络异常 [{method.upper()} {url}]: {safe_err}") from exc

    def request(
        self,
        method: str,
        path: str,
        *,
        token: Optional[str] = None,
        headers: Optional[Mapping[str, str]] = None,
        query: Optional[Mapping[str, Any]] = None,
        json_data: Any = None,
        raw_body: Optional[bytes] = None,
        content_type: Optional[str] = None,
        timeout: Optional[float] = None,
        retry_on_429: Optional[bool] = None,
    ) -> HttpResponse:
        self._maybe_throttle_login(path)
        url = self._build_url(path, query=query)
        req_headers: Dict[str, str] = {
            "Accept": "application/json, application/vnd.openxmlformats-officedocument.wordprocessingml.document, */*",
        }
        if token:
            req_headers["Authorization"] = f"Bearer {token}"
        if headers:
            for k, v in headers.items():
                req_headers[k] = v

        body_bytes: Optional[bytes] = raw_body
        if json_data is not None:
            body_bytes = json.dumps(json_data, ensure_ascii=False).encode("utf-8")
            req_headers.setdefault("Content-Type", "application/json; charset=utf-8")
        elif content_type:
            req_headers["Content-Type"] = content_type

        effective_timeout = timeout if timeout is not None else self.timeout_seconds
        status, resp_headers, resp_bytes = self._send_once(
            method, url, body_bytes, req_headers, effective_timeout
        )

        allow_429_retry = self._is_login_path(path) if retry_on_429 is None else bool(retry_on_429)
        if status == 429 and allow_429_retry:
            backoff = max(self.login_429_backoff_sec, self.login_min_interval_sec)
            if backoff > 0:
                time.sleep(backoff)
            with self._login_state["lock"]:
                self._login_state["last_ts"] = time.monotonic()
            status, resp_headers, resp_bytes = self._send_once(
                method, url, body_bytes, req_headers, effective_timeout
            )

        parsed_json: Optional[Dict[str, Any]] = None
        ct_lower = ""
        for hk, hv in resp_headers.items():
            if hk.lower() == "content-type":
                ct_lower = hv.lower()
                break
        if "json" in ct_lower or (resp_bytes.lstrip().startswith(b"{") and b"\x00" not in resp_bytes[:64]):
            try:
                loaded = json.loads(resp_bytes.decode("utf-8"))
                if isinstance(loaded, dict):
                    parsed_json = loaded
            except (UnicodeDecodeError, json.JSONDecodeError):
                parsed_json = None

        return HttpResponse(
            status=status,
            headers=resp_headers,
            raw_body=resp_bytes,
            json_body=parsed_json,
            url=url,
        )

    def get(self, path: str, **kwargs: Any) -> HttpResponse:
        return self.request("GET", path, **kwargs)

    def post(self, path: str, **kwargs: Any) -> HttpResponse:
        return self.request("POST", path, **kwargs)

    def put(self, path: str, **kwargs: Any) -> HttpResponse:
        return self.request("PUT", path, **kwargs)

    def patch(self, path: str, **kwargs: Any) -> HttpResponse:
        return self.request("PATCH", path, **kwargs)

    def delete(self, path: str, **kwargs: Any) -> HttpResponse:
        return self.request("DELETE", path, **kwargs)

    def post_multipart(
        self,
        path: str,
        *,
        token: Optional[str] = None,
        fields: Optional[Mapping[str, Any]] = None,
        files: Optional[Iterable[Tuple[str, str, bytes, Optional[str]]]] = None,
        headers: Optional[Mapping[str, str]] = None,
        timeout: Optional[float] = None,
    ) -> HttpResponse:
        body_bytes, ct = encode_multipart_formdata(fields=fields, files=files)
        return self.request(
            "POST",
            path,
            token=token,
            headers=headers,
            raw_body=body_bytes,
            content_type=ct,
            timeout=timeout,
        )
