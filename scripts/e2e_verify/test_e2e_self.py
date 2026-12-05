# -*- coding: utf-8 -*-
"""E2E 验证套件全量离线自检单元测试（纯 Python 标准库 unittest）。"""

from email.parser import BytesParser
import io
import json
from pathlib import Path
import shutil
import sys
import unittest
import zipfile

REPO_ROOT = Path(__file__).resolve().parents[2]
if str(REPO_ROOT) not in sys.path:
    sys.path.insert(0, str(REPO_ROOT))

from scripts.e2e_verify.config import (
    E2EConfig,
    REDACTED,
    SensitiveRedactor,
    generate_strong_password,
    redact_sensitive,
)
from scripts.e2e_verify.docx_inspector import inspect_docx_bytes
from scripts.e2e_verify.http_client import HttpClient, HttpResponse, encode_multipart_formdata
from scripts.e2e_verify.mock_server import MockServerCluster, build_minimal_docx_bytes
from scripts.e2e_verify.run_e2e import main as cli_main
from scripts.e2e_verify.runner import (
    E2EContext,
    E2E_ISOLATED_UNIVERSITY_NAME,
    render_markdown_report,
    run_suite,
)
from scripts.e2e_verify.snapshot_restore import template_snapshot


class TestDocxInspector(unittest.TestCase):
    """校验 docx_inspector 对工作区真实样本与负向恶意包的检测能力。"""

    def test_workspace_valid_docx_samples(self) -> None:
        valid_rel_paths = [
            "uploads/cq/template.docx",
            "uploads/cq/19软工9半卢堰鑫.docx",
            "uploads/user.docx",
            "uploads/templates/af53c666-6ed5-4a64-96a7-39f859c5d129/template.docx",
            "uploads/templates/3a9f23d3-b8b6-4ec8-afd8-de169387fcf0/template.docx",
        ]
        for rel in valid_rel_paths:
            path = REPO_ROOT / rel
            self.assertTrue(path.is_file(), f"缺少工作区样本 {rel}")
            report = inspect_docx_bytes(path.read_bytes())
            self.assertTrue(report.is_valid_ooxml, f"{rel} 应为合法 OOXML: {report.errors}")
            self.assertTrue(report.has_content_types)
            self.assertTrue(report.has_document_xml)
            self.assertGreater(report.non_empty_paragraph_count, 0)

    def test_workspace_downrev_sample_missing_document_xml(self) -> None:
        path = REPO_ROOT / "uploads/cq/199001016秦发强+毕业设计论文.docx"
        self.assertTrue(path.is_file(), "缺少降级封装负向样本")
        report = inspect_docx_bytes(path.read_bytes())
        self.assertTrue(report.valid_zip)
        self.assertFalse(report.has_document_xml)
        self.assertFalse(report.is_valid_ooxml)
        self.assertTrue(any("word/document.xml" in e for e in report.errors))

    def test_rejects_macro_and_xxe_docx(self) -> None:
        base_bytes = build_minimal_docx_bytes(["安全测试"])
        buf = io.BytesIO()
        with zipfile.ZipFile(io.BytesIO(base_bytes), "r") as zin, zipfile.ZipFile(
            buf, "w", compression=zipfile.ZIP_DEFLATED
        ) as zout:
            for item in zin.infolist():
                zout.writestr(item, zin.read(item.filename))
            zout.writestr("word/vbaProject.bin", b"FAKE_MACRO")
            zout.writestr("word/evil.xml", b"<!DOCTYPE foo><root/>")
        report = inspect_docx_bytes(buf.getvalue())
        self.assertFalse(report.is_valid_ooxml)
        self.assertTrue(any("macro" in e.lower() for e in report.errors))
        self.assertTrue(any("dtd" in e.lower() for e in report.errors))

    def test_rejects_corrupt_deflate_and_encrypted_zip_without_crashing(self) -> None:
        base_bytes = bytearray(build_minimal_docx_bytes(["压缩流异常测试"]))
        # 1) 破坏中间数据区引起 zlib.error / BadZipFile
        corrupted = bytearray(base_bytes)
        corrupted[len(corrupted) // 2] ^= 0xFF
        r_corrupt = inspect_docx_bytes(bytes(corrupted))
        self.assertFalse(r_corrupt.is_valid_ooxml)
        self.assertTrue(r_corrupt.errors)

        # 2) 置位 ZIP 加密标志 bit 0（触发 RuntimeError: encrypted）
        encrypted_buf = io.BytesIO()
        with zipfile.ZipFile(io.BytesIO(bytes(base_bytes)), "r") as zin, zipfile.ZipFile(
            encrypted_buf, "w", compression=zipfile.ZIP_DEFLATED
        ) as zout:
            for item in zin.infolist():
                zout.writestr(item, zin.read(item.filename))
        enc_bytes = bytearray(encrypted_buf.getvalue())
        # 将首个本地文件头与中央目录的 general purpose bit flag bit 0 置 1
        idx = 0
        while True:
            pos = enc_bytes.find(b"PK\x03\x04", idx)
            if pos == -1:
                break
            enc_bytes[pos + 6] |= 0x01
            idx = pos + 4
        idx = 0
        while True:
            pos = enc_bytes.find(b"PK\x01\x02", idx)
            if pos == -1:
                break
            enc_bytes[pos + 8] |= 0x01
            idx = pos + 4
        r_enc = inspect_docx_bytes(bytes(enc_bytes))
        self.assertFalse(r_enc.is_valid_ooxml)
        self.assertTrue(r_enc.errors)

    def test_rejects_utf16_xxe_variants(self) -> None:
        base_bytes = build_minimal_docx_bytes(["UTF16测试"])
        for encoding in ("utf-16", "utf-16-le", "utf-16-be"):
            buf = io.BytesIO()
            with zipfile.ZipFile(io.BytesIO(base_bytes), "r") as zin, zipfile.ZipFile(
                buf, "w", compression=zipfile.ZIP_DEFLATED
            ) as zout:
                for item in zin.infolist():
                    zout.writestr(item, zin.read(item.filename))
                zout.writestr(
                    f"word/evil_{encoding}.xml",
                    '<!DOCTYPE foo><!ENTITY xxe "bar"><r/>'.encode(encoding),
                )
            report = inspect_docx_bytes(buf.getvalue())
            self.assertFalse(report.is_valid_ooxml, f"{encoding} XXE 应被拦截")
            self.assertTrue(
                any("dtd" in e.lower() for e in report.errors),
                f"{encoding} 应命中 DTD/ENTITY 拦截: {report.errors}",
            )


class TestCredentialRedaction(unittest.TestCase):
    """校验凭据脱敏器及报告输出绝对不泄露敏感明文。"""

    def test_redacts_passwords_tokens_and_bearer_headers(self) -> None:
        pw = generate_strong_password(18)
        fake_jwt = "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiJ0ZXN0In0.sig1234567890"
        redactor = SensitiveRedactor([pw])
        payload = {
            "password": pw,
            "access_token": fake_jwt,
            "nested": {
                "Authorization": f"Bearer {fake_jwt}",
                "detail": f"login failed password={pw} token={fake_jwt}",
            },
            "safe_field": "normal_text",
        }
        cleaned = redactor.redact_obj(payload)
        dumped = json.dumps(cleaned, ensure_ascii=False)
        self.assertNotIn(pw, dumped)
        self.assertNotIn(fake_jwt, dumped)
        self.assertIn(REDACTED, dumped)
        self.assertEqual(cleaned["safe_field"], "normal_text")

        # 验证便捷函数 redact_sensitive
        text_out = redact_sensitive(f"Bearer {fake_jwt}", extra_secrets=[pw])
        self.assertNotIn(fake_jwt, text_out)

    def test_redacts_adversarial_formats_and_preserves_pass_words(self) -> None:
        redactor = SensitiveRedactor()

        # 1) Python 单引号 str(dict)
        py_dict_text = str({"api_key": "unreg_sk_12345678", "password": "UnregPassword!1"})
        red_py = redactor.redact_text(py_dict_text)
        self.assertNotIn("unreg_sk_12345678", red_py)
        self.assertNotIn("UnregPassword!1", red_py)

        # 2) 转义引号
        esc_json = '{"secret": "abc\\"with_quote_999"}'
        red_esc = redactor.redact_text(esc_json)
        self.assertNotIn("with_quote_999", red_esc)

        # 3) 含特殊字符 $ / : 的 Bearer Token
        bearer_sp = "Authorization: Bearer tok$special:123456"
        red_bearer = redactor.redact_text(bearer_sp)
        self.assertNotIn("tok$special:123456", red_bearer)

        # 4) 敏感键嵌套子 dict 值（对象及字符串形态）
        nested_obj = {"token": {"value": "nested_unreg_secret_888", "meta": {"k": "nested_inner_999"}}}
        cleaned_obj = redactor.redact_obj(nested_obj)
        self.assertNotIn("nested_unreg_secret_888", json.dumps(cleaned_obj))
        self.assertNotIn("nested_inner_999", json.dumps(cleaned_obj))
        cleaned_str = redactor.redact_text(str(nested_obj))
        self.assertNotIn("nested_unreg_secret_888", cleaned_str)
        self.assertNotIn("nested_inner_999", cleaned_str)

        # 5) 正常状态词汇不得误伤
        normal = 'PASS passed bypass verified_pass counts["pass"]=68'
        self.assertEqual(redactor.redact_text(normal), normal)


class TestHttpClientAndRateLimit(unittest.TestCase):
    """校验 Multipart CRLF 防注入、真实模式登录节流配置与 429 退避重试。"""

    def test_multipart_filename_strips_crlf_prevents_header_injection(self) -> None:
        body, content_type = encode_multipart_formdata(
            fields={"template_id": "tpl_1"},
            files=[("paper", 'evil.docx"\r\nX-Injected: pwned', b"PK\x03\x04test", None)],
        )
        raw_msg = f"Content-Type: {content_type}\r\nMIME-Version: 1.0\r\n\r\n".encode("utf-8") + body
        msg = BytesParser().parsebytes(raw_msg)
        parts = msg.get_payload()
        self.assertEqual(len(parts), 2)
        paper_part = parts[1]
        self.assertIsNone(paper_part.get("X-Injected"))
        self.assertNotIn("\r", paper_part.get_filename() or "")
        self.assertNotIn("\n", paper_part.get_filename() or "")

    def test_real_mode_login_interval_and_429_backoff_retry(self) -> None:
        real_cfg = E2EConfig.from_env(mode="real")
        self.assertGreaterEqual(real_cfg.login_min_interval_sec, 1.05)
        offline_cfg = E2EConfig.from_env(mode="offline")
        self.assertEqual(offline_cfg.login_min_interval_sec, 0.0)

        with MockServerCluster(
            enable_login_rate_limit=True,
            login_rate_per_sec=1.0,
            login_capacity=5.0,
        ) as cluster:
            creds = {
                "email": cluster.state.runtime_super_admin_account,
                "password": cluster.state.runtime_super_admin_password,
            }
            # 1) 显式关闭 429 重试时可观测到原生 429 限流响应
            raw_client = HttpClient(cluster.backend_url, login_min_interval_sec=0.0)
            r1 = raw_client.post("/api/v1/auth/login", json_data=creds, retry_on_429=False)
            self.assertEqual(r1.status, 200)
            r2 = raw_client.post("/api/v1/auth/login", json_data=creds, retry_on_429=False)
            self.assertEqual(r2.status, 429)

            # 2) 默认启用 429 退避重试时，第 3 次紧邻请求触发 429 后自动退避重发并成功 200
            r3 = raw_client.post("/api/v1/auth/login", json_data=creds)
            self.assertEqual(r3.status, 200)

            # 3) 配置 >= 1.05s 节流时连续两次登录均不会触发 429
            import time

            time.sleep(1.05)
            paced_client = HttpClient(
                cluster.backend_url,
                login_min_interval_sec=real_cfg.login_min_interval_sec,
            )
            r4 = paced_client.post("/api/v1/auth/login", json_data=creds, retry_on_429=False)
            self.assertEqual(r4.status, 200)
            r5 = paced_client.post("/api/v1/auth/login", json_data=creds, retry_on_429=False)
            self.assertEqual(r5.status, 200)


class TestContractAndIsolation(unittest.TestCase):
    """校验 is_paper_check_paid 契约、私有模板隔离清理及分页查询。"""

    def test_is_paper_check_paid_contract_and_cleanup(self) -> None:
        with MockServerCluster() as cluster:
            cfg = E2EConfig(
                mode="real",
                backend_url=cluster.backend_url,
                frontend_url=cluster.frontend_url,
                admin_account=cluster.state.runtime_super_admin_account,
                admin_password=cluster.state.runtime_super_admin_password,
                login_min_interval_sec=0.0,
            )
            ctx = E2EContext(cfg)
            # 1) 公开配置接口返回 is_paper_check_paid 且不含旧键 is_check_free
            pub_resp = ctx.backend.get("/api/config/public/paper-check")
            self.assertEqual(pub_resp.status, 200)
            self.assertIn("is_paper_check_paid", pub_resp.data)
            self.assertNotIn("is_check_free", pub_resp.data)
            self.assertFalse(ctx.is_system_check_free())

            cluster.state.is_check_free = True
            self.assertTrue(ctx.is_system_check_free())

            # 2) 私有模板上传复用隔离学院名并支持收尾清理
            stu = ctx.register_student("iso_test")
            tpl_id = ctx.upload_private_template(stu["access_token"])
            self.assertIn(tpl_id, ctx.private_template_ids)
            self.assertEqual(len(ctx.temp_university_ids), 1)
            self.assertTrue(
                any(u["name"] == E2E_ISOLATED_UNIVERSITY_NAME for u in cluster.state.universities)
            )
            cleaned = ctx.cleanup_ephemeral_resources()
            self.assertEqual(cleaned["deleted_templates"], 1)
            self.assertEqual(cleaned["deleted_universities"], 1)
            self.assertFalse(
                any(u["name"] == E2E_ISOLATED_UNIVERSITY_NAME for u in cluster.state.universities)
            )

    def test_pagination_and_url_escaped_template_code(self) -> None:
        with MockServerCluster() as cluster:
            # 在已有公开高校前插入 25 条无 template_id 的占位高校，验证分页放大与翻页能正确发现公开模板
            dummy_unis = [
                {"id": 1000 + i, "name": f"占位高校_{i}", "code": f"DUMMY_{i}", "template_id": None, "tags": []}
                for i in range(25)
            ]
            cluster.state.universities = dummy_unis + cluster.state.universities
            # 将公开模板 code 设为含空格与中文的特殊字符，验证 URL 转义
            special_code = "cqiec 模板#2026"
            cluster.state.templates[cluster.state.PUBLIC_CQ_IEC_UUID]["template_id"] = special_code

            cfg = E2EConfig(
                mode="real",
                backend_url=cluster.backend_url,
                frontend_url=cluster.frontend_url,
                login_min_interval_sec=0.0,
            )
            ctx = E2EContext(cfg)
            tpl_uuid, tpl_code = ctx.discover_public_template()
            self.assertEqual(tpl_uuid, cluster.state.PUBLIC_CQ_IEC_UUID)
            self.assertEqual(tpl_code, special_code)

            from urllib import parse as urllib_parse

            stu = ctx.get_primary_student()
            encoded = urllib_parse.quote(str(tpl_code), safe="")
            prof_r = ctx.backend.get(f"/api/v2/templates/{encoded}/profile", token=stu["access_token"])
            self.assertEqual(prof_r.status, 200)
            self.assertEqual(prof_r.data["template_id"], tpl_uuid)


class TestSnapshotRestore(unittest.TestCase):
    """校验 template_snapshot 在正常与异常注入路径下均严格还原状态。"""

    def test_snapshot_restores_on_exception(self) -> None:
        with MockServerCluster() as cluster:
            client = HttpClient(cluster.backend_url)
            login_r = client.post(
                "/api/v1/auth/login",
                json_data={
                    "email": cluster.state.runtime_super_admin_account,
                    "password": cluster.state.runtime_super_admin_password,
                },
            )
            self.assertEqual(login_r.status, 200)
            admin_token = login_r.data["access_token"]
            tpl_id = cluster.state.PUBLIC_CQ_IEC_UUID

            before_r = client.get(f"/api/v2/templates/{tpl_id}/profile", token=admin_token)
            self.assertEqual(before_r.status, 200)
            self.assertFalse(before_r.data["has_confirmed_overrides"])

            captured = None
            with self.assertRaises(RuntimeError):
                with template_snapshot(client, admin_token, tpl_id) as snap:
                    captured = snap
                    put_r = client.put(
                        f"/api/v2/templates/{tpl_id}/profile/confirm",
                        token=admin_token,
                        json_data={"styles": {"body": {"font_east_asia": "黑体"}}},
                    )
                    self.assertEqual(put_r.status, 200)
                    self.assertTrue(put_r.data["has_confirmed_overrides"])
                    raise RuntimeError("injected failure")

            self.assertIsNotNone(captured)
            self.assertTrue(captured.restored)
            self.assertTrue(captured.verified_consistent)

            after_r = client.get(f"/api/v2/templates/{tpl_id}/profile", token=admin_token)
            self.assertEqual(after_r.status, 200)
            self.assertFalse(after_r.data["has_confirmed_overrides"])

    def test_snapshot_raises_on_restore_failure_or_inconsistency_and_preserves_body_exc(self) -> None:
        with MockServerCluster() as cluster:
            client = HttpClient(cluster.backend_url)
            login_r = client.post(
                "/api/v1/auth/login",
                json_data={
                    "email": cluster.state.runtime_super_admin_account,
                    "password": cluster.state.runtime_super_admin_password,
                },
            )
            admin_token = login_r.data["access_token"]
            client.redactor.register(admin_token)
            tpl_id = cluster.state.PUBLIC_CQ_IEC_UUID

            orig_put = client.put
            orig_get = client.get

            # 1) with 正常结束但 PUT 还原返回 500 -> 必须显式抛出 RuntimeError
            def fake_put_500(path, **kwargs):
                if path.startswith("/api/v1/admin/templates/"):
                    return HttpResponse(status=500, headers={}, raw_body=b"{}", json_body={"msg": "boom"})
                return orig_put(path, **kwargs)

            client.put = fake_put_500  # type: ignore[method-assign]
            try:
                with self.assertRaises(RuntimeError):
                    with template_snapshot(client, admin_token, tpl_id):
                        pass
            finally:
                client.put = orig_put  # type: ignore[method-assign]

            # 2) with 正常结束且 PUT 返回 200 但复核状态不一致 -> 必须显式抛出 RuntimeError
            def fake_put_noop(path, **kwargs):
                if path.startswith("/api/v1/admin/templates/"):
                    return HttpResponse(status=200, headers={}, raw_body=b"{}", json_body={"code": 200})
                return orig_put(path, **kwargs)

            client.put = fake_put_noop  # type: ignore[method-assign]
            try:
                with self.assertRaises(RuntimeError):
                    with template_snapshot(client, admin_token, tpl_id):
                        orig_put(
                            f"/api/v2/templates/{tpl_id}/profile/confirm",
                            token=admin_token,
                            json_data={"note": "silent ignore test"},
                        )
            finally:
                client.put = orig_put  # type: ignore[method-assign]
                # 清理回基线
                orig_put(
                    f"/api/v1/admin/templates/{tpl_id}",
                    token=admin_token,
                    json_data={"format_rules": "{}"},
                )

            # 3) with 体内先抛 AssertionError 且还原时网络异常 -> 绝不掩盖原业务异常
            def fake_put_conn_drop(path, **kwargs):
                if path.startswith("/api/v1/admin/templates/"):
                    from scripts.e2e_verify.http_client import HttpClientError

                    raise HttpClientError(f"connection reset token={admin_token}")
                return orig_put(path, **kwargs)

            client.put = fake_put_conn_drop  # type: ignore[method-assign]
            stderr_buf = io.StringIO()
            old_stderr = sys.stderr
            try:
                sys.stderr = stderr_buf
                with self.assertRaises(AssertionError) as ctx_err:
                    with template_snapshot(client, admin_token, tpl_id):
                        raise AssertionError("ORIGINAL_TEST_ASSERTION")
                self.assertIn("ORIGINAL_TEST_ASSERTION", str(ctx_err.exception))
                self.assertIn("snapshot_restore_warning", str(ctx_err.exception))
                self.assertNotIn(admin_token, str(ctx_err.exception))
                self.assertNotIn(admin_token, stderr_buf.getvalue())
                self.assertIn("WARNING", stderr_buf.getvalue())
            finally:
                sys.stderr = old_stderr
                client.put = orig_put  # type: ignore[method-assign]
                client.get = orig_get  # type: ignore[method-assign]


class TestOfflineFullSuite(unittest.TestCase):
    """使用内置 MockServerCluster 运行全部 68 个 Tiers 1–4 用例并核验 100% 通过。"""

    def test_all_68_cases_pass_in_offline_mode(self) -> None:
        tmp_dir = Path(__file__).resolve().parent / "_tmp_self_test"
        tmp_dir.mkdir(parents=True, exist_ok=True)
        try:
            json_report = tmp_dir / "report.json"
            md_report = tmp_dir / "report.md"
            cfg = E2EConfig.from_env(
                mode="offline",
                tiers=[1, 2, 3, 4],
                strict_no_skip=True,
                report_json=str(json_report),
                report_md=str(md_report),
            )
            summary = run_suite(cfg)
            counts = summary["counts"]
            self.assertEqual(counts["total"], 68, f"总用例数应为 68，实际 {counts}")
            self.assertEqual(counts["fail"], 0, f"存在失败用例: {[r for r in summary['results'] if r['status'] == 'FAIL']}")
            self.assertEqual(counts["skip"], 0, f"存在跳过用例: {[r for r in summary['results'] if r['status'] == 'SKIP']}")
            self.assertEqual(counts["pass"], 68)
            self.assertEqual(summary["by_tier"]["tier_1"]["pass"], 26)
            self.assertEqual(summary["by_tier"]["tier_2"]["pass"], 26)
            self.assertEqual(summary["by_tier"]["tier_3"]["pass"], 10)
            self.assertEqual(summary["by_tier"]["tier_4"]["pass"], 6)

            self.assertTrue(json_report.is_file())
            self.assertTrue(md_report.is_file())
            md_text = md_report.read_text(encoding="utf-8")
            self.assertIn("68", md_text)
            self.assertNotIn("e2e_mock_at_", md_text)
            self.assertIn("论文格式系统 E2E 验证报告", render_markdown_report(summary))
        finally:
            shutil.rmtree(tmp_dir, ignore_errors=True)

    def test_cli_offline_strict_exit_zero(self) -> None:
        exit_code = cli_main(["--mode", "offline", "--tiers", "1,2,3,4", "--strict-no-skip"])
        self.assertEqual(exit_code, 0)


if __name__ == "__main__":
    unittest.main()
