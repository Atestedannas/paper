# -*- coding: utf-8 -*-
"""Tier 2 负向与边界测试用例（26 个用例，E1–E5 每个 Feature 至少 5 个）。"""

import io
import secrets
from typing import List
import uuid
import zipfile

from .config import generate_strong_password
from .runner import CaseSpec, E2EContext, E2E_ISOLATED_UNIVERSITY_NAME, SkipCase


def _build_missing_document_xml_docx() -> bytes:
    """构造缺少 word/document.xml 的无效 DOCX 压缩包。"""
    buf = io.BytesIO()
    with zipfile.ZipFile(buf, "w", compression=zipfile.ZIP_DEFLATED) as zf:
        zf.writestr("[Content_Types].xml", b"<Types/>")
        zf.writestr("drs/downrev.xml", b"<downrev/>")
    return buf.getvalue()


def _t2_e1_01_wrong_password(ctx: E2EContext) -> str:
    sess = ctx.register_student("t2_wp")
    wrong_pw = generate_strong_password(14)
    ctx.redactor.register(wrong_pw)
    resp = ctx.backend.post(
        "/api/v1/auth/login",
        json_data={"email": sess["email"], "password": wrong_pw},
    )
    assert resp.status == 401, f"错误密码应返回 401，实际 {resp.status}"
    return "错误密码登录返回 401"


def _t2_e1_02_weak_password_register(ctx: E2EContext) -> str:
    suffix = secrets.token_hex(4)
    resp = ctx.backend.post(
        "/api/v1/auth/register",
        json_data={
            "username": f"t2_weak_{suffix}",
            "email": f"t2_weak_{suffix}@example.test",
            "password": "weakpassword123",  # 缺少大写字母与特殊字符
        },
    )
    assert resp.status == 400, f"弱密码注册应返回 400，实际 {resp.status}"
    return "弱密码注册被拦截并返回 400"


def _t2_e1_03_duplicate_register(ctx: E2EContext) -> str:
    sess = ctx.register_student("t2_dup")
    pw2 = generate_strong_password(16)
    ctx.redactor.register(pw2)
    resp = ctx.backend.post(
        "/api/v1/auth/register",
        json_data={"username": sess["username"], "email": sess["email"], "password": pw2},
    )
    assert resp.status == 400, f"重复用户名/邮箱注册应返回 400，实际 {resp.status}"
    return "重复账号注册返回 400"


def _t2_e1_04_missing_auth_header(ctx: E2EContext) -> str:
    resp = ctx.backend.get("/api/v1/auth/profile")
    assert resp.status == 401, f"无 Authorization 访问受保护接口应返回 401，实际 {resp.status}"
    return "缺失 Authorization 返回 401"


def _t2_e1_05_invalid_bearer_token(ctx: E2EContext) -> str:
    fake_token = f"invalid.jwt.{secrets.token_hex(8)}"
    ctx.redactor.register(fake_token)
    resp = ctx.backend.get("/api/v1/auth/profile", token=fake_token)
    assert resp.status == 401, f"伪造 Bearer Token 应返回 401，实际 {resp.status}"
    return "伪造 Bearer Token 返回 401"


def _t2_e2_01_profile_unauthenticated(ctx: E2EContext) -> str:
    tpl_uuid, _ = ctx.discover_public_template()
    resp = ctx.backend.get(f"/api/v2/templates/{tpl_uuid}/profile")
    assert resp.status == 401, f"未登录访问模板画像应返回 401，实际 {resp.status}"
    return "未登录 GET /profile 返回 401"


def _t2_e2_02_profile_numeric_university_id(ctx: E2EContext) -> str:
    student = ctx.get_primary_student()
    uni_id = ctx.discover_public_university_id()
    resp = ctx.backend.get(f"/api/v2/templates/{uni_id}/profile", token=student["access_token"])
    assert resp.status == 404, f"传入数字 university_id={uni_id} 应返回 404，实际 {resp.status}"
    return f"数字 university_id={uni_id} 返回 404（符合仅认 UUID/template_code 契约）"


def _t2_e2_03_profile_nonexistent_uuid(ctx: E2EContext) -> str:
    student = ctx.get_primary_student()
    missing_uuid = str(uuid.uuid4())
    resp = ctx.backend.get(f"/api/v2/templates/{missing_uuid}/profile", token=student["access_token"])
    assert resp.status == 404, f"不存在 UUID 应返回 404，实际 {resp.status}"
    return "不存在的模板 UUID 返回 404"


def _t2_e2_04_other_user_private_template(ctx: E2EContext) -> str:
    owner = ctx.register_student("t2_own")
    other = ctx.register_student("t2_oth")
    tpl_uuid = ctx.upload_private_template(
        owner["access_token"], university_name=E2E_ISOLATED_UNIVERSITY_NAME
    )
    resp = ctx.backend.get(f"/api/v2/templates/{tpl_uuid}/profile", token=other["access_token"])
    assert resp.status == 404, f"访问他人私有模板应返回 404，实际 {resp.status}"
    return "学生 B 访问学生 A 的私有模板画像被拦截返回 404"


def _t2_e2_05_template_missing_docx_422(ctx: E2EContext) -> str:
    if ctx.config.mode == "offline":
        student = ctx.get_primary_student()
        from .mock_server import MockBackendState

        resp = ctx.backend.get(
            f"/api/v2/templates/{MockBackendState.MISSING_DOCX_TEMPLATE_UUID}/profile",
            token=student["access_token"],
        )
        assert resp.status == 422, f"缺 DOCX 模板应返回 422，实际 {resp.status}"
        return "缺 DOCX 模板返回 422"

    admin_token, _ = ctx.get_admin_session()
    if not admin_token:
        raise SkipCase("real 模式创建无 DOCX 临时模板需要管理员凭据")
    create_resp = ctx.backend.post(
        "/api/v1/admin/templates",
        token=admin_token,
        json_data={
            "name": "E2E无DOCX测试模板",
            "university_id": None,
            "document_type": "本科论文",
            "version": "1.0.0",
            "is_public": True,
            "format_rules": "{}",
            "description": "E2E temp missing docx test",
        },
    )
    if create_resp.status != 200 or not isinstance(create_resp.data, dict) or not create_resp.data.get("id"):
        raise AssertionError(f"管理员创建无 DOCX 测试模板失败 status={create_resp.status}")
    temp_id = str(create_resp.data["id"])
    try:
        student = ctx.get_primary_student()
        resp = ctx.backend.get(f"/api/v2/templates/{temp_id}/profile", token=student["access_token"])
        assert resp.status == 422, f"缺 DOCX 模板应返回 422，实际 {resp.status}, msg={resp.msg}"
    finally:
        ctx.backend.delete(f"/api/v1/admin/templates/{temp_id}", token=admin_token)
    return "管理员临时无 DOCX 模板触发 422 且已在 finally 删除清理"


def _t2_e3_01_confirm_unauthenticated(ctx: E2EContext) -> str:
    tpl_uuid, _ = ctx.discover_public_template()
    resp = ctx.backend.put(
        f"/api/v2/templates/{tpl_uuid}/profile/confirm",
        json_data={"note": "unauth"},
    )
    assert resp.status == 401, f"未登录调用 confirm 应返回 401，实际 {resp.status}"
    return "未登录 PUT /profile/confirm 返回 401"


def _t2_e3_02_student_confirm_public_forbidden(ctx: E2EContext) -> str:
    student = ctx.get_primary_student()
    tpl_uuid, _ = ctx.discover_public_template(token=student["access_token"])
    resp = ctx.backend.put(
        f"/api/v2/templates/{tpl_uuid}/profile/confirm",
        token=student["access_token"],
        json_data={"note": "unauthorized student confirm"},
    )
    assert resp.status == 403, f"普通学生确认公开模板应返回 403，实际 {resp.status}"
    return "普通学生确认公开模板返回 403 Forbidden"


def _t2_e3_03_student_confirm_others_private_404(ctx: E2EContext) -> str:
    owner = ctx.register_student("t2_cown")
    other = ctx.register_student("t2_coth")
    tpl_uuid = ctx.upload_private_template(
        owner["access_token"], university_name=E2E_ISOLATED_UNIVERSITY_NAME
    )
    resp = ctx.backend.put(
        f"/api/v2/templates/{tpl_uuid}/profile/confirm",
        token=other["access_token"],
        json_data={"note": "cross user confirm"},
    )
    assert resp.status == 404, f"确认他人私有模板应返回 404，实际 {resp.status}"
    return "学生 B 确认学生 A 私有模板返回 404"


def _t2_e3_04_confirm_invalid_json(ctx: E2EContext) -> str:
    student = ctx.get_primary_student()
    tpl_uuid = ctx.upload_private_template(
        student["access_token"], university_name=E2E_ISOLATED_UNIVERSITY_NAME
    )
    resp = ctx.backend.put(
        f"/api/v2/templates/{tpl_uuid}/profile/confirm",
        token=student["access_token"],
        raw_body=b"{not-valid-json",
        content_type="application/json",
    )
    assert resp.status == 400, f"非法 JSON 载荷应返回 400，实际 {resp.status}"
    return "非法 JSON 调用 PUT /profile/confirm 返回 400"


def _t2_e3_05_bold_false_without_bold_set(ctx: E2EContext) -> str:
    student = ctx.get_primary_student()
    tpl_uuid = ctx.upload_private_template(
        student["access_token"], university_name=E2E_ISOLATED_UNIVERSITY_NAME
    )
    # 先确认置 bold=true
    r1 = ctx.backend.put(
        f"/api/v2/templates/{tpl_uuid}/profile/confirm",
        token=student["access_token"],
        json_data={"styles": {"heading_1": {"bold": True}}},
    )
    assert r1.status == 200, f"置 bold=true 失败 status={r1.status}"
    # 传入 bold=false 但故意省略 bold_set=true：后端 reflect.Value.IsZero() 不覆盖原 true 值
    r2 = ctx.backend.put(
        f"/api/v2/templates/{tpl_uuid}/profile/confirm",
        token=student["access_token"],
        json_data={"styles": {"heading_1": {"bold": False}}},
    )
    assert r2.status == 200 and isinstance(r2.data, dict), f"请求失败 status={r2.status}"
    h1_after_omit = (r2.data.get("profile") or {}).get("styles", {}).get("heading_1", {})
    assert h1_after_omit.get("bold") is True, (
        f"省略 bold_set=true 时 bold:false 不应覆盖既有 true，实际 {h1_after_omit}"
    )
    # 再显式带 bold_set=true 对比验证
    r3 = ctx.backend.put(
        f"/api/v2/templates/{tpl_uuid}/profile/confirm",
        token=student["access_token"],
        json_data={"styles": {"heading_1": {"bold": False, "bold_set": True}}},
    )
    assert r3.status == 200 and isinstance(r3.data, dict)
    h1_after_set = (r3.data.get("profile") or {}).get("styles", {}).get("heading_1", {})
    assert h1_after_set.get("bold") is False, f"携带 bold_set=true 后 bold 应为 false，实际 {h1_after_set}"
    return "bold:false 缺 bold_set 保留原值 vs 带 bold_set:true 成功置 false 对比验证通过"


def _t2_e4_01_upload_non_docx(ctx: E2EContext) -> str:
    student = ctx.get_primary_student()
    tpl_uuid, _ = ctx.discover_public_template(token=student["access_token"])
    resp = ctx.backend.post_multipart(
        "/api/v2/papers",
        token=student["access_token"],
        fields={"template_id": tpl_uuid},
        files=[("paper", "not_a_docx.txt", b"plain text paper", "text/plain")],
    )
    assert resp.status == 400, f"非 .docx 上传应返回 400，实际 {resp.status}"
    return "非 .docx 扩展名上传被拒绝并返回 400"


def _t2_e4_02_upload_invalid_template_id(ctx: E2EContext) -> str:
    student = ctx.get_primary_student()
    r_empty = ctx.backend.post_multipart(
        "/api/v2/papers",
        token=student["access_token"],
        fields={"template_id": ""},
        files=[("paper", "sample.docx", ctx.minimal_docx(), None)],
    )
    assert r_empty.status == 400, f"空 template_id 应返回 400，实际 {r_empty.status}"

    r_zero = ctx.backend.post_multipart(
        "/api/v2/papers",
        token=student["access_token"],
        fields={"template_id": "00000000-0000-0000-0000-000000000000"},
        files=[("paper", "sample.docx", ctx.minimal_docx(), None)],
    )
    assert r_zero.status == 400, f"全零 UUID 应返回 400，实际 {r_zero.status}"
    return "空 template_id 与全零 UUID 均返回 400"


def _t2_e4_03_upload_missing_document_xml_docx(ctx: E2EContext) -> str:
    student = ctx.get_primary_student()
    tpl_uuid, _ = ctx.discover_public_template(token=student["access_token"])
    # 1) 人工构造缺少 word/document.xml 的包
    broken_bytes = _build_missing_document_xml_docx()
    r1 = ctx.backend.post_multipart(
        "/api/v2/papers",
        token=student["access_token"],
        fields={"template_id": tpl_uuid},
        files=[("paper", "broken_missing_doc.docx", broken_bytes, None)],
    )
    assert r1.status == 400, f"缺失 word/document.xml 应返回 400，实际 {r1.status}"

    # 2) 若工作区真实降级封装样本存在，同步验证其同样被拦截返回 400
    real_downrev = ctx.read_repo_file("uploads/cq/199001016秦发强+毕业设计论文.docx")
    r2 = ctx.backend.post_multipart(
        "/api/v2/papers",
        token=student["access_token"],
        fields={"template_id": tpl_uuid},
        files=[("paper", "199001016秦发强+毕业设计论文.docx", real_downrev, None)],
    )
    assert r2.status == 400, f"真实降级封装样本应被 ooxmlpkg.Validate 拦截返回 400，实际 {r2.status}"
    return "缺 word/document.xml 构造包与真实降级封装样本均被拦截返回 400"


def _t2_e4_04_missing_or_invalid_job_id(ctx: E2EContext) -> str:
    student = ctx.get_primary_student()
    r_bad = ctx.backend.get("/api/v2/jobs/not-a-uuid", token=student["access_token"])
    assert r_bad.status == 400, f"非法 job_id 应返回 400，实际 {r_bad.status}"

    missing_job = str(uuid.uuid4())
    r_not_found = ctx.backend.post(f"/api/v2/jobs/{missing_job}/run", token=student["access_token"])
    assert r_not_found.status == 404, f"不存在 job_id 应返回 404，实际 {r_not_found.status}"
    return "非法 job_id 返回 400，不存在 job_id 返回 404"


def _t2_e4_05_cross_user_job_isolation(ctx: E2EContext) -> str:
    owner = ctx.register_student("t2_jown")
    other = ctx.register_student("t2_joth")
    tpl_uuid, _ = ctx.discover_public_template(token=owner["access_token"])
    create_r = ctx.backend.post_multipart(
        "/api/v2/papers",
        token=owner["access_token"],
        fields={"template_id": tpl_uuid},
        files=[("paper", "owner_paper.docx", ctx.minimal_docx(), None)],
    )
    assert create_r.status == 201 and isinstance(create_r.data, dict)
    job_id = str(create_r.data["job_id"])

    r_get = ctx.backend.get(f"/api/v2/jobs/{job_id}", token=other["access_token"])
    r_prev = ctx.backend.get(
        f"/api/v2/jobs/{job_id}/preview",
        token=other["access_token"],
        query={"side": "original"},
    )
    r_dl = ctx.backend.get(f"/api/v2/jobs/{job_id}/download", token=other["access_token"])
    assert r_get.status == 404, f"他人 GetJob 应返回 404，实际 {r_get.status}"
    assert r_prev.status == 404, f"他人 PreviewJob 应返回 404，实际 {r_prev.status}"
    assert r_dl.status == 404, f"他人 DownloadJob 应返回 404，实际 {r_dl.status}"
    return "学生 B 越权访问学生 A 的 Job/Preview/Download 均返回 404"


def _t2_e4_06_invalid_preview_side_and_quota_402(ctx: E2EContext) -> str:
    student = ctx.register_student("t2_quota")
    tpl_uuid, _ = ctx.discover_public_template(token=student["access_token"])

    def _make_run_job() -> str:
        c = ctx.backend.post_multipart(
            "/api/v2/papers",
            token=student["access_token"],
            fields={"template_id": tpl_uuid},
            files=[("paper", "quota.docx", ctx.minimal_docx(), None)],
        )
        assert c.status == 201 and isinstance(c.data, dict)
        jid = str(c.data["job_id"])
        rr = ctx.backend.post(f"/api/v2/jobs/{jid}/run", token=student["access_token"])
        assert rr.status == 200
        return jid

    j1 = _make_run_job()
    # 验证非法 side=invalid 返回 400
    bad_prev = ctx.backend.get(
        f"/api/v2/jobs/{j1}/preview",
        token=student["access_token"],
        query={"side": "invalid"},
    )
    assert bad_prev.status == 400, f"非法 preview side 应返回 400，实际 {bad_prev.status}"

    # 消耗第 1 次和第 2 次免费额度
    d1 = ctx.backend.get(f"/api/v2/jobs/{j1}/download", token=student["access_token"])
    assert d1.status == 200, f"第 1 个 job 下载应为 200，实际 {d1.status}"
    j2 = _make_run_job()
    d2 = ctx.backend.get(f"/api/v2/jobs/{j2}/download", token=student["access_token"])
    assert d2.status == 200, f"第 2 个 job 下载应为 200，实际 {d2.status}"

    j3 = _make_run_job()
    d3 = ctx.backend.get(f"/api/v2/jobs/{j3}/download", token=student["access_token"])
    if ctx.config.mode == "real" and ctx.is_system_check_free():
        assert d3.status == 200, f"全局免费配置开启时第 3 个 job 应返回 200，实际 {d3.status}"
        return "preview?side=invalid 返回 400；实网全局免付费(is_paper_check_paid=false)故第 3 次下载返回 200"
    assert d3.status == 402, f"耗尽 2 次免费额度后第 3 个不同 job 下载应返回 402，实际 {d3.status}"
    return "preview?side=invalid 返回 400，且第 3 个不同 job 触发 402 Payment Required"


def _t2_e5_01_proxy_unauth_401(ctx: E2EContext) -> str:
    ctx.require_frontend()
    resp = ctx.frontend.get(f"/api/v2/jobs/{uuid.uuid4()}")
    assert resp.status == 401, f"经 Vite 代理未鉴权应透传 401，实际 {resp.status}"
    return "经 Vite 代理未携带 Token 请求 /api/v2/jobs 返回 401"


def _t2_e5_02_proxy_public_confirm_403(ctx: E2EContext) -> str:
    ctx.require_frontend()
    student = ctx.get_primary_student()
    tpl_uuid, _ = ctx.discover_public_template(token=student["access_token"])
    resp = ctx.frontend.put(
        f"/api/v2/templates/{tpl_uuid}/profile/confirm",
        token=student["access_token"],
        json_data={"note": "proxy 403 check"},
    )
    assert resp.status == 403, f"经 Vite 代理普通学生确认公开模板应透传 403，实际 {resp.status}"
    return "经 Vite 代理普通学生确认公开模板透传 403"


def _t2_e5_03_proxy_not_found_404(ctx: E2EContext) -> str:
    ctx.require_frontend()
    student = ctx.get_primary_student()
    resp = ctx.frontend.get(f"/api/v2/templates/{uuid.uuid4()}/profile", token=student["access_token"])
    assert resp.status == 404, f"经 Vite 代理查询不存在模板应透传 404，实际 {resp.status}"
    return "经 Vite 代理查询不存在模板透传 404"


def _t2_e5_04_proxy_invalid_upload_400(ctx: E2EContext) -> str:
    ctx.require_frontend()
    student = ctx.get_primary_student()
    tpl_uuid, _ = ctx.discover_public_template(token=student["access_token"])
    resp = ctx.frontend.post_multipart(
        "/api/v2/papers",
        token=student["access_token"],
        fields={"template_id": tpl_uuid},
        files=[("paper", "bad.txt", b"invalid", "text/plain")],
    )
    assert resp.status == 400, f"经 Vite 代理上传非 docx 应透传 400，实际 {resp.status}"
    return "经 Vite 代理上传非 docx 透传 400"


def _t2_e5_05_proxy_preserves_custom_fields(ctx: E2EContext) -> str:
    ctx.require_frontend()
    student = ctx.get_primary_student()
    tpl_uuid, _ = ctx.discover_public_template(token=student["access_token"])
    resp = ctx.frontend.get(f"/api/v2/templates/{tpl_uuid}/profile", token=student["access_token"])
    assert resp.status == 200 and isinstance(resp.data, dict), f"代理查询失败 status={resp.status}"
    assert "has_confirmed_overrides" in resp.data, "响应丢失 has_confirmed_overrides 字段"
    assert "review_items" in resp.data, "响应丢失 review_items 字段"
    assert "profile" in resp.data, "响应丢失 profile 字段"
    return "Vite 代理完整保留 has_confirmed_overrides 与 review_items 等自定义字段"


def get_cases() -> List[CaseSpec]:
    return [
        CaseSpec("T2-E1-01", 2, "E1-Auth", "错误密码登录返回 401", _t2_e1_01_wrong_password),
        CaseSpec("T2-E1-02", 2, "E1-Auth", "弱密码注册返回 400", _t2_e1_02_weak_password_register),
        CaseSpec("T2-E1-03", 2, "E1-Auth", "重复用户名或邮箱注册返回 400", _t2_e1_03_duplicate_register),
        CaseSpec("T2-E1-04", 2, "E1-Auth", "未携带 Authorization 访问 profile 返回 401", _t2_e1_04_missing_auth_header),
        CaseSpec("T2-E1-05", 2, "E1-Auth", "伪造 Bearer Token 访问受保护接口返回 401", _t2_e1_05_invalid_bearer_token),
        CaseSpec("T2-E2-01", 2, "E2-TemplateProfile", "未登录访问 GET /profile 返回 401", _t2_e2_01_profile_unauthenticated),
        CaseSpec("T2-E2-02", 2, "E2-TemplateProfile", "传入数字 university_id 查询画像返回 404", _t2_e2_02_profile_numeric_university_id),
        CaseSpec("T2-E2-03", 2, "E2-TemplateProfile", "传入不存在的模板 UUID 返回 404", _t2_e2_03_profile_nonexistent_uuid),
        CaseSpec("T2-E2-04", 2, "E2-TemplateProfile", "学生 B 访问学生 A 的私有模板画像返回 404", _t2_e2_04_other_user_private_template),
        CaseSpec("T2-E2-05", 2, "E2-TemplateProfile", "模板缺少可用 DOCX 文件返回 422", _t2_e2_05_template_missing_docx_422),
        CaseSpec("T2-E3-01", 2, "E3-TemplateConfirm", "未登录调用 PUT /profile/confirm 返回 401", _t2_e3_01_confirm_unauthenticated),
        CaseSpec("T2-E3-02", 2, "E3-TemplateConfirm", "普通学生确认公开校级模板返回 403", _t2_e3_02_student_confirm_public_forbidden),
        CaseSpec("T2-E3-03", 2, "E3-TemplateConfirm", "学生 B 确认学生 A 私有模板返回 404", _t2_e3_03_student_confirm_others_private_404),
        CaseSpec("T2-E3-04", 2, "E3-TemplateConfirm", "非法 JSON 调用 PUT /profile/confirm 返回 400", _t2_e3_04_confirm_invalid_json),
        CaseSpec("T2-E3-05", 2, "E3-TemplateConfirm", "bold:false 省略 bold_set vs 携带 bold_set:true 边界对比", _t2_e3_05_bold_false_without_bold_set),
        CaseSpec("T2-E4-01", 2, "E4-Workflow", "上传非 .docx 文件创建 Job 返回 400", _t2_e4_01_upload_non_docx),
        CaseSpec("T2-E4-02", 2, "E4-Workflow", "空 template_id 或全零 UUID 创建 Job 返回 400", _t2_e4_02_upload_invalid_template_id),
        CaseSpec("T2-E4-03", 2, "E4-Workflow", "上传缺少 word/document.xml 的 DOCX（含真实降级样本）返回 400", _t2_e4_03_upload_missing_document_xml_docx),
        CaseSpec("T2-E4-04", 2, "E4-Workflow", "非法 job_id 返回 400 且不存在 job_id 返回 404", _t2_e4_04_missing_or_invalid_job_id),
        CaseSpec("T2-E4-05", 2, "E4-Workflow", "学生 B 跨用户访问 Job/Preview/Download 返回 404", _t2_e4_05_cross_user_job_isolation),
        CaseSpec("T2-E4-06", 2, "E4-Workflow", "非法 preview side 返回 400 与耗尽 2 次额度后第 3 次下载返回 402", _t2_e4_06_invalid_preview_side_and_quota_402),
        CaseSpec("T2-E5-01", 2, "E5-ViteProxy", "经 Vite 代理未携带 Token 请求受保护路由返回 401", _t2_e5_01_proxy_unauth_401),
        CaseSpec("T2-E5-02", 2, "E5-ViteProxy", "经 Vite 代理普通学生确认公开模板透传 403", _t2_e5_02_proxy_public_confirm_403),
        CaseSpec("T2-E5-03", 2, "E5-ViteProxy", "经 Vite 代理查询不存在模板透传 404", _t2_e5_03_proxy_not_found_404),
        CaseSpec("T2-E5-04", 2, "E5-ViteProxy", "经 Vite 代理上传非法文件透传 400", _t2_e5_04_proxy_invalid_upload_400),
        CaseSpec("T2-E5-05", 2, "E5-ViteProxy", "验证 Vite 代理响应完整保留自定义字段", _t2_e5_05_proxy_preserves_custom_fields),
    ]
