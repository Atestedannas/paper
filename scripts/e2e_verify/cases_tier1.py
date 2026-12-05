# -*- coding: utf-8 -*-
"""Tier 1 核心正向路径测试用例（26 个用例，E1–E5 每个 Feature 至少 5 个）。"""

from typing import List
from urllib import parse as urllib_parse

from .docx_inspector import assert_valid_docx_bytes
from .runner import CaseSpec, E2EContext, E2E_ISOLATED_UNIVERSITY_NAME, SkipCase
from .snapshot_restore import template_snapshot


def _t1_e1_01_register_student(ctx: E2EContext) -> str:
    sess = ctx.register_student("t1_reg")
    user = sess["user"]
    assert user.get("username") == sess["username"], "用户名不一致"
    free_checks = user.get("free_checks")
    assert free_checks == 2, f"新注册学生默认 free_checks 应为 2，实际 {free_checks}"
    return f"注册成功 user={sess['username']} free_checks={free_checks}"


def _t1_e1_02_login_with_email(ctx: E2EContext) -> str:
    sess = ctx.register_student("t1_email")
    resp = ctx.backend.post(
        "/api/v1/auth/login",
        json_data={"email": sess["email"], "password": sess["password"]},
    )
    assert resp.status == 200 and isinstance(resp.data, dict), f"邮箱登录失败 status={resp.status}"
    token = str(resp.data.get("access_token") or "")
    ctx.redactor.register(token)
    assert token, "登录响应缺少 access_token"
    return "邮箱登录返回 200 且获取有效 access_token"


def _t1_e1_03_login_with_username(ctx: E2EContext) -> str:
    sess = ctx.register_student("t1_uname")
    resp = ctx.backend.post(
        "/api/v1/auth/login",
        json_data={"email": sess["username"], "password": sess["password"]},
    )
    assert resp.status == 200 and isinstance(resp.data, dict), f"用户名登录失败 status={resp.status}"
    token = str(resp.data.get("access_token") or "")
    ctx.redactor.register(token)
    assert token, "用户名登录响应缺少 access_token"
    return "通过 email 字段传入用户名登录成功"


def _t1_e1_04_get_profile(ctx: E2EContext) -> str:
    sess = ctx.get_primary_student()
    resp = ctx.backend.get("/api/v1/auth/profile", token=sess["access_token"])
    assert resp.status == 200 and isinstance(resp.data, dict), f"获取个人资料失败 status={resp.status}"
    assert resp.data.get("username") == sess["username"], "返回用户名与当前会话不一致"
    return f"GET /api/v1/auth/profile 校验通过 username={sess['username']}"


def _t1_e1_05_refresh_token(ctx: E2EContext) -> str:
    sess = ctx.register_student("t1_ref")
    resp = ctx.backend.post(
        "/api/v1/auth/refresh",
        json_data={"refresh_token": sess["refresh_token"], "access_token": sess["access_token"]},
    )
    assert resp.status == 200 and isinstance(resp.data, dict), f"刷新令牌失败 status={resp.status}"
    new_access = str(resp.data.get("access_token") or "")
    new_refresh = str(resp.data.get("refresh_token") or "")
    ctx.redactor.register(new_access)
    ctx.redactor.register(new_refresh)
    assert new_access, "刷新响应缺少新 access_token"
    prof = ctx.backend.get("/api/v1/auth/profile", token=new_access)
    assert prof.status == 200, f"使用新 access_token 访问 profile 失败 status={prof.status}"
    return "刷新令牌成功且新 token 可正常访问受保护接口"


def _t1_e2_01_get_public_profile_by_uuid(ctx: E2EContext) -> str:
    student = ctx.get_primary_student()
    tpl_uuid, _ = ctx.discover_public_template(token=student["access_token"])
    resp = ctx.backend.get(f"/api/v2/templates/{tpl_uuid}/profile", token=student["access_token"])
    assert resp.status == 200 and isinstance(resp.data, dict), f"查询模板画像失败 status={resp.status}"
    data = resp.data
    assert str(data.get("template_id")) == tpl_uuid, "template_id 不匹配"
    profile = data.get("profile")
    assert isinstance(profile, dict) and isinstance(profile.get("styles"), dict), "缺少 profile.styles"
    assert isinstance(profile.get("page_setup"), dict), "缺少 profile.page_setup"
    assert isinstance(data.get("review_items"), list), "review_items 应为列表"
    return f"UUID={tpl_uuid} 模板画像结构完整"


def _t1_e2_02_get_public_profile_by_code(ctx: E2EContext) -> str:
    student = ctx.get_primary_student()
    tpl_uuid, tpl_code = ctx.discover_public_template(token=student["access_token"])
    if not tpl_code:
        raise SkipCase("公开模板未配置非空 template_code")
    encoded_code = urllib_parse.quote(str(tpl_code), safe="")
    resp = ctx.backend.get(f"/api/v2/templates/{encoded_code}/profile", token=student["access_token"])
    assert resp.status == 200 and isinstance(resp.data, dict), f"template_code 查询失败 status={resp.status}"
    assert str(resp.data.get("template_id")) == tpl_uuid, "按 template_code 与按 UUID 定位模板不一致"
    return f"template_code={tpl_code} 定位至同一 template_id={tpl_uuid}"


def _t1_e2_03_get_private_template_profile(ctx: E2EContext) -> str:
    student = ctx.get_primary_student()
    tpl_uuid = ctx.upload_private_template(
        student["access_token"], university_name=E2E_ISOLATED_UNIVERSITY_NAME
    )
    resp = ctx.backend.get(f"/api/v2/templates/{tpl_uuid}/profile", token=student["access_token"])
    assert resp.status == 200 and isinstance(resp.data, dict), f"读取私有模板画像失败 status={resp.status}"
    assert str(resp.data.get("template_id")) == tpl_uuid, "私有模板 template_id 不匹配"
    return f"私有模板 {tpl_uuid} 画像读取成功"


def _t1_e2_04_admin_get_public_profile(ctx: E2EContext) -> str:
    admin_token, role = ctx.require_admin()
    tpl_uuid, _ = ctx.discover_public_template(token=admin_token)
    resp = ctx.backend.get(f"/api/v2/templates/{tpl_uuid}/profile", token=admin_token)
    assert resp.status == 200 and isinstance(resp.data, dict), f"管理员查询画像失败 status={resp.status}"
    assert isinstance(resp.data.get("confidence"), (int, float)), "confidence 应为数值"
    assert isinstance(resp.data.get("has_confirmed_overrides"), bool), "has_confirmed_overrides 应为布尔值"
    return f"管理员({role})读取公开模板 confidence={resp.data.get('confidence')}"


def _t1_e2_05_review_items_schema(ctx: E2EContext) -> str:
    student = ctx.get_primary_student()
    tpl_uuid, _ = ctx.discover_public_template(token=student["access_token"])
    resp = ctx.backend.get(f"/api/v2/templates/{tpl_uuid}/profile", token=student["access_token"])
    assert resp.status == 200 and isinstance(resp.data, dict), f"查询失败 status={resp.status}"
    items = resp.data.get("review_items")
    assert isinstance(items, list), "review_items 必须为数组"
    for idx, item in enumerate(items):
        assert isinstance(item, dict), f"review_items[{idx}] 必须为对象"
        for required_key in ("category", "key", "field", "status"):
            assert item.get(required_key), f"review_items[{idx}] 缺少字段 {required_key}"
    return f"review_items 共 {len(items)} 项，字段契约全部有效"


def _t1_e3_01_private_confirm_font_size(ctx: E2EContext) -> str:
    student = ctx.get_primary_student()
    tpl_uuid = ctx.upload_private_template(
        student["access_token"], university_name=E2E_ISOLATED_UNIVERSITY_NAME
    )
    resp = ctx.backend.put(
        f"/api/v2/templates/{tpl_uuid}/profile/confirm",
        token=student["access_token"],
        json_data={
            "styles": {
                "body": {
                    "label": "正文",
                    "font_east_asia": "宋体",
                    "font_ascii": "Times New Roman",
                    "font_size_half_pt": "24",
                }
            },
            "note": "T1-E3-01 确认正文样式",
        },
    )
    assert resp.status == 200 and isinstance(resp.data, dict), f"确认失败 status={resp.status}, msg={resp.msg}"
    assert resp.data.get("has_confirmed_overrides") is True, "has_confirmed_overrides 应为 True"
    body_style = (resp.data.get("profile") or {}).get("styles", {}).get("body", {})
    assert body_style.get("font_east_asia") == "宋体", "font_east_asia 未生效"
    assert body_style.get("font_size_half_pt") == "24", "font_size_half_pt 未生效"
    return "私有模板确认正文字体与字号成功"


def _t1_e3_02_bold_italic_set_flags(ctx: E2EContext) -> str:
    student = ctx.get_primary_student()
    tpl_uuid = ctx.upload_private_template(
        student["access_token"], university_name=E2E_ISOLATED_UNIVERSITY_NAME
    )
    # 先确认置为 true
    r1 = ctx.backend.put(
        f"/api/v2/templates/{tpl_uuid}/profile/confirm",
        token=student["access_token"],
        json_data={"styles": {"heading_1": {"bold": True, "italic": True}}},
    )
    assert r1.status == 200, f"前置置 true 失败 status={r1.status}"
    # 显式使用 bold_set / italic_set 将其重置为 false
    r2 = ctx.backend.put(
        f"/api/v2/templates/{tpl_uuid}/profile/confirm",
        token=student["access_token"],
        json_data={
            "styles": {
                "heading_1": {
                    "bold": False,
                    "bold_set": True,
                    "italic": False,
                    "italic_set": True,
                }
            }
        },
    )
    assert r2.status == 200 and isinstance(r2.data, dict), f"置 false 失败 status={r2.status}"
    get_r = ctx.backend.get(f"/api/v2/templates/{tpl_uuid}/profile", token=student["access_token"])
    assert get_r.status == 200 and isinstance(get_r.data, dict), f"回读失败 status={get_r.status}"
    h1 = (get_r.data.get("profile") or {}).get("styles", {}).get("heading_1", {})
    assert h1.get("bold") is False, f"bold_set=true 未将 bold 置为 false: {h1}"
    assert h1.get("italic") is False, f"italic_set=true 未将 italic 置为 false: {h1}"
    return "bold_set/italic_set 置 false 并经 GET profile 回读验证通过"


def _t1_e3_03_confirm_page_setup_and_rule_pack(ctx: E2EContext) -> str:
    student = ctx.get_primary_student()
    tpl_uuid = ctx.upload_private_template(
        student["access_token"], university_name=E2E_ISOLATED_UNIVERSITY_NAME
    )
    resp = ctx.backend.put(
        f"/api/v2/templates/{tpl_uuid}/profile/confirm",
        token=student["access_token"],
        json_data={
            "page_setup": {
                "margin_top_twips": "1440",
                "margin_bottom_twips": "1440",
                "margin_left_twips": "1800",
                "margin_right_twips": "1800",
            },
            "rule_pack": {
                "table_style": "three-line",
                "citation_style": "GB/T 7714-2015",
            },
        },
    )
    assert resp.status == 200 and isinstance(resp.data, dict), f"确认 page_setup/rule_pack 失败 status={resp.status}"
    prof = resp.data.get("profile") or {}
    assert prof.get("rule_pack", {}).get("table_style") == "three-line", "table_style 未更新"
    assert prof.get("page_setup", {}).get("margin_left_twips") == "1800", "margin_left_twips 未更新"
    missing_table = [
        item for item in (resp.data.get("review_items") or [])
        if item.get("key") == "table_style" and item.get("status") == "missing"
    ]
    assert not missing_table, "确认 table_style 后不应仍存在 table_style missing 项"
    return "page_setup 与 rule_pack 确认及 review_items 消缺验证通过"


def _t1_e3_04_admin_confirm_public_with_snapshot(ctx: E2EContext) -> str:
    admin_token, role = ctx.require_admin()
    tpl_uuid, _ = ctx.discover_public_template(token=admin_token)
    with template_snapshot(ctx.backend, admin_token, tpl_uuid) as snap:
        resp = ctx.backend.put(
            f"/api/v2/templates/{tpl_uuid}/profile/confirm",
            token=admin_token,
            json_data={
                "styles": {"body": {"font_east_asia": "宋体", "font_size_half_pt": "24"}},
                "note": "T1-E3-04 管理员公开模板确认验证",
            },
        )
        assert resp.status == 200 and isinstance(resp.data, dict), (
            f"管理员({role})确认公开模板失败 status={resp.status}, msg={resp.msg}"
        )
        assert resp.data.get("has_confirmed_overrides") is True, "has_confirmed_overrides 应为 True"
    assert snap.restored and snap.verified_consistent, f"公开模板快照恢复异常: {snap.restore_error}"
    return f"管理员({role})确认公开模板成功且快照已还原"


def _t1_e3_05_incremental_confirm_merge(ctx: E2EContext) -> str:
    student = ctx.get_primary_student()
    tpl_uuid = ctx.upload_private_template(
        student["access_token"], university_name=E2E_ISOLATED_UNIVERSITY_NAME
    )
    r1 = ctx.backend.put(
        f"/api/v2/templates/{tpl_uuid}/profile/confirm",
        token=student["access_token"],
        json_data={"styles": {"body": {"font_east_asia": "仿宋", "font_size_half_pt": "24"}}},
    )
    assert r1.status == 200, f"首次确认失败 status={r1.status}"
    r2 = ctx.backend.put(
        f"/api/v2/templates/{tpl_uuid}/profile/confirm",
        token=student["access_token"],
        json_data={"styles": {"heading_1": {"font_east_asia": "黑体", "bold": True, "bold_set": True}}},
    )
    assert r2.status == 200 and isinstance(r2.data, dict), f"二次确认失败 status={r2.status}"
    styles = (r2.data.get("profile") or {}).get("styles", {})
    assert styles.get("body", {}).get("font_east_asia") == "仿宋", "二次确认覆盖丢失了首次确认的 body"
    assert styles.get("heading_1", {}).get("font_east_asia") == "黑体", "二次确认的 heading_1 未生效"
    return "增量合并两次不同角色确认成功，历史字段未丢失"


def _create_and_run_job(ctx: E2EContext, token: str, template_id: str, *, run: bool = True) -> str:
    create_resp = ctx.backend.post_multipart(
        "/api/v2/papers",
        token=token,
        fields={"template_id": template_id, "title": "T1测试论文"},
        files=[("paper", "t1_sample.docx", ctx.minimal_docx(), None)],
    )
    assert create_resp.status == 201 and isinstance(create_resp.data, dict), (
        f"创建论文任务失败 status={create_resp.status}, msg={create_resp.msg}"
    )
    job_id = str(create_resp.data.get("job_id") or "")
    assert job_id, "缺少 job_id"
    if not run:
        return job_id
    run_resp = ctx.backend.post(f"/api/v2/jobs/{job_id}/run", token=token)
    assert run_resp.status == 200 and isinstance(run_resp.data, dict), (
        f"运行任务失败 status={run_resp.status}, msg={run_resp.msg}"
    )
    return job_id


def _t1_e4_01_create_paper_job(ctx: E2EContext) -> str:
    student = ctx.get_primary_student()
    tpl_uuid, _ = ctx.discover_public_template(token=student["access_token"])
    resp = ctx.backend.post_multipart(
        "/api/v2/papers",
        token=student["access_token"],
        fields={"template_id": tpl_uuid, "title": "T1-E4-01 论文"},
        files=[("paper", "sample_paper.docx", ctx.minimal_docx(), None)],
    )
    assert resp.status == 201 and isinstance(resp.data, dict), f"创建失败 status={resp.status}, msg={resp.msg}"
    job = resp.data.get("job") or {}
    assert job.get("status") == "uploaded", f"初始状态应为 uploaded，实际 {job.get('status')}"
    assert job.get("stage") == "queued", f"初始 stage 应为 queued，实际 {job.get('stage')}"
    return f"POST /api/v2/papers 创建 job_id={resp.data.get('job_id')} 成功"


def _t1_e4_02_run_job(ctx: E2EContext) -> str:
    student = ctx.get_primary_student()
    tpl_uuid, _ = ctx.discover_public_template(token=student["access_token"])
    job_id = _create_and_run_job(ctx, student["access_token"], tpl_uuid, run=False)
    run_resp = ctx.backend.post(f"/api/v2/jobs/{job_id}/run", token=student["access_token"])
    assert run_resp.status == 200 and isinstance(run_resp.data, dict), f"运行失败 status={run_resp.status}"
    job = run_resp.data.get("job") or {}
    assert job.get("status") in {"verified_pass", "manual_review", "patched"}, f"非预期状态 {job.get('status')}"
    assert job.get("download_ready") is True, "运行完成后 download_ready 应为 True"
    return f"RunJob 完成 status={job.get('status')} download_ready=True"


def _t1_e4_03_get_job_and_diff(ctx: E2EContext) -> str:
    student = ctx.get_primary_student()
    tpl_uuid, _ = ctx.discover_public_template(token=student["access_token"])
    job_id = _create_and_run_job(ctx, student["access_token"], tpl_uuid, run=True)
    get_resp = ctx.backend.get(f"/api/v2/jobs/{job_id}", token=student["access_token"])
    assert get_resp.status == 200 and isinstance(get_resp.data, dict), f"查询 Job 失败 status={get_resp.status}"
    assert get_resp.data.get("id") == job_id, "GET /api/v2/jobs/:id 的 data 应直接为 WorkflowJobView"

    diff_resp = ctx.backend.get(
        f"/api/v2/jobs/{job_id}/diff",
        token=student["access_token"],
        query={"page": 1, "page_size": 20},
    )
    assert diff_resp.status == 200 and isinstance(diff_resp.data, dict), f"查询 Diff 失败 status={diff_resp.status}"
    assert isinstance(diff_resp.data.get("entries"), list), "diff.entries 应为数组"
    assert "total" in diff_resp.data, "diff 缺少 total 字段"
    return f"Job 与 Diff 分页查询通过 (total={diff_resp.data.get('total')})"


def _t1_e4_04_preview_original_and_corrected(ctx: E2EContext) -> str:
    student = ctx.register_student("t1_prev")
    tpl_uuid, _ = ctx.discover_public_template(token=student["access_token"])
    job_id = _create_and_run_job(ctx, student["access_token"], tpl_uuid, run=True)

    orig_resp = ctx.backend.get(
        f"/api/v2/jobs/{job_id}/preview",
        token=student["access_token"],
        query={"side": "original"},
    )
    assert orig_resp.status == 200, f"原稿预览失败 status={orig_resp.status}"
    assert "inline" in orig_resp.header("Content-Disposition").lower(), "原稿预览应为 inline"
    assert_valid_docx_bytes(orig_resp.raw_body, context_label="preview_original")

    corr_resp = ctx.backend.get(
        f"/api/v2/jobs/{job_id}/preview",
        token=student["access_token"],
        query={"side": "corrected"},
    )
    assert corr_resp.status == 200, f"修正稿预览失败 status={corr_resp.status}"
    assert "inline" in corr_resp.header("Content-Disposition").lower(), "修正稿预览应为 inline"
    assert_valid_docx_bytes(corr_resp.raw_body, context_label="preview_corrected")

    prof = ctx.backend.get("/api/v1/auth/profile", token=student["access_token"])
    assert prof.status == 200 and prof.data.get("free_checks") == 2, "预览不应扣减免费额度"
    return "Preview(original|corrected) 均返回合法 DOCX 且未扣减免费额度"


def _t1_e4_05_confirm_job(ctx: E2EContext) -> str:
    student = ctx.get_primary_student()
    tpl_uuid, _ = ctx.discover_public_template(token=student["access_token"])
    job_id = _create_and_run_job(ctx, student["access_token"], tpl_uuid, run=True)
    resp = ctx.backend.patch(
        f"/api/v2/jobs/{job_id}/confirm",
        token=student["access_token"],
        json_data={"confirmed": True},
    )
    assert resp.status == 200 and isinstance(resp.data, dict), f"确认任务失败 status={resp.status}"
    assert resp.data.get("confirmed") is True, "confirmed 应更新为 True"
    assert (resp.data.get("job") or {}).get("confirmed") is True, "job.confirmed 应为 True"
    return "PATCH /api/v2/jobs/:id/confirm 更新为 True 成功"


def _t1_e4_06_download_and_inspect_docx(ctx: E2EContext) -> str:
    student = ctx.register_student("t1_dl")
    tpl_uuid, _ = ctx.discover_public_template(token=student["access_token"])
    job_id = _create_and_run_job(ctx, student["access_token"], tpl_uuid, run=True)
    dl_resp = ctx.backend.get(f"/api/v2/jobs/{job_id}/download", token=student["access_token"])
    assert dl_resp.status == 200, f"下载失败 status={dl_resp.status}, msg={dl_resp.msg}"
    assert "attachment" in dl_resp.header("Content-Disposition").lower(), "下载响应应含 attachment"
    report = assert_valid_docx_bytes(dl_resp.raw_body, context_label="downloaded_final_docx")
    return f"下载成功且 OOXML 合法（段落={report.non_empty_paragraph_count}）"


def _t1_e5_01_frontend_root_html(ctx: E2EContext) -> str:
    ctx.require_frontend()
    resp = ctx.frontend.get(
        "/",
        headers={"Accept": "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8"},
    )
    assert resp.status == 200, f"前端首页访问失败 status={resp.status}"
    html = resp.text()
    assert "<div id=\"app\">" in html or "<div id='app'>" in html, "首页 HTML 缺少 #app 挂载节点"
    return "前端 Vite 5173 首页 HTML 可达"


def _t1_e5_02_proxy_public_config(ctx: E2EContext) -> str:
    ctx.require_frontend()
    resp = ctx.frontend.get("/api/config/public/paper-check")
    assert resp.status == 200 and isinstance(resp.json_body, dict), f"代理公开配置失败 status={resp.status}"
    assert resp.code == 200, f"响应包络 code 应为 200，实际 {resp.code}"
    return "Vite /api/config/public/paper-check 代理转发成功"


def _t1_e5_03_proxy_login_and_universities(ctx: E2EContext) -> str:
    ctx.require_frontend()
    sess = ctx.register_student("t1_vite")
    login_resp = ctx.frontend.post(
        "/api/v1/auth/login",
        json_data={"email": sess["email"], "password": sess["password"]},
    )
    assert login_resp.status == 200 and isinstance(login_resp.data, dict), f"经 Vite 登录失败 status={login_resp.status}"
    token = str(login_resp.data.get("access_token") or "")
    ctx.redactor.register(token)
    assert token, "经 Vite 登录缺少 access_token"
    uni_resp = ctx.frontend.get("/api/v1/universities", token=token)
    assert uni_resp.status == 200 and isinstance(uni_resp.data, dict), f"经 Vite 查询高校失败 status={uni_resp.status}"
    return "经 Vite 代理完成登录与高校列表查询"


def _t1_e5_04_proxy_template_profile(ctx: E2EContext) -> str:
    ctx.require_frontend()
    student = ctx.get_primary_student()
    tpl_uuid, _ = ctx.discover_public_template(token=student["access_token"])
    resp = ctx.frontend.get(f"/api/v2/templates/{tpl_uuid}/profile", token=student["access_token"])
    assert resp.status == 200 and isinstance(resp.data, dict), f"经 Vite 查询模板画像失败 status={resp.status}"
    assert str(resp.data.get("template_id")) == tpl_uuid, "代理返回 template_id 不匹配"
    return f"经 Vite 代理查询模板画像 {tpl_uuid} 成功"


def _t1_e5_05_proxy_universities_template_id(ctx: E2EContext) -> str:
    ctx.require_frontend()
    with_tpl = []
    page = 1
    page_size = 100
    while True:
        resp = ctx.frontend.get("/api/v1/universities", query={"page": page, "page_size": page_size})
        assert resp.status == 200 and isinstance(resp.data, dict), f"查询失败 status={resp.status}"
        items = resp.data.get("items") or []
        with_tpl.extend(u for u in items if u.get("template_id"))
        total = int(resp.data.get("total") or 0)
        if with_tpl or not items or page * page_size >= total:
            break
        page += 1
    assert with_tpl, "高校列表中未返回任何含 template_id 的激活公开模板"
    return f"经 Vite 代理发现 {len(with_tpl)} 所带激活公开模板的高校"


def get_cases() -> List[CaseSpec]:
    return [
        CaseSpec("T1-E1-01", 1, "E1-Auth", "动态注册新学生账号返回 201 与 FreeChecks=2", _t1_e1_01_register_student),
        CaseSpec("T1-E1-02", 1, "E1-Auth", "使用注册邮箱登录返回 200 与 access_token", _t1_e1_02_login_with_email),
        CaseSpec("T1-E1-03", 1, "E1-Auth", "使用注册用户名经 email 字段登录成功", _t1_e1_03_login_with_username),
        CaseSpec("T1-E1-04", 1, "E1-Auth", "携带 Bearer Token 查询个人资料成功", _t1_e1_04_get_profile),
        CaseSpec("T1-E1-05", 1, "E1-Auth", "使用 refresh_token 刷新访问令牌成功", _t1_e1_05_refresh_token),
        CaseSpec("T1-E2-01", 1, "E2-TemplateProfile", "学生按 UUID 查询公开模板画像结构完整", _t1_e2_01_get_public_profile_by_uuid),
        CaseSpec("T1-E2-02", 1, "E2-TemplateProfile", "学生按 template_code 查询公开模板画像一致", _t1_e2_02_get_public_profile_by_code),
        CaseSpec("T1-E2-03", 1, "E2-TemplateProfile", "学生上传私有模板并读取自身模板画像", _t1_e2_03_get_private_template_profile),
        CaseSpec("T1-E2-04", 1, "E2-TemplateProfile", "管理员读取公开模板画像及置信度字段", _t1_e2_04_admin_get_public_profile),
        CaseSpec("T1-E2-05", 1, "E2-TemplateProfile", "校验 review_items 元素结构字段完整性", _t1_e2_05_review_items_schema),
        CaseSpec("T1-E3-01", 1, "E3-TemplateConfirm", "私有模板确认正文字体与字号置 has_confirmed_overrides=true", _t1_e3_01_private_confirm_font_size),
        CaseSpec("T1-E3-02", 1, "E3-TemplateConfirm", "显式 bold_set/italic_set=true 将加粗斜体置为 false 并持久化", _t1_e3_02_bold_italic_set_flags),
        CaseSpec("T1-E3-03", 1, "E3-TemplateConfirm", "确认 page_setup 与 rule_pack 并消除对应缺失 review_item", _t1_e3_03_confirm_page_setup_and_rule_pack),
        CaseSpec("T1-E3-04", 1, "E3-TemplateConfirm", "管理员确认公开模板并在 finally 中快照还原", _t1_e3_04_admin_confirm_public_with_snapshot),
        CaseSpec("T1-E3-05", 1, "E3-TemplateConfirm", "两次增量确认不同角色样式保留历史字段合并", _t1_e3_05_incremental_confirm_merge),
        CaseSpec("T1-E4-01", 1, "E4-Workflow", "上传合法 DOCX 创建论文任务返回 201 与 uploaded", _t1_e4_01_create_paper_job),
        CaseSpec("T1-E4-02", 1, "E4-Workflow", "同步运行格式化任务后 download_ready=true", _t1_e4_02_run_job),
        CaseSpec("T1-E4-03", 1, "E4-Workflow", "查询任务详情与分页差异接口数据结构正确", _t1_e4_03_get_job_and_diff),
        CaseSpec("T1-E4-04", 1, "E4-Workflow", "Preview original/corrected 返回合法 DOCX 且不扣免费额度", _t1_e4_04_preview_original_and_corrected),
        CaseSpec("T1-E4-05", 1, "E4-Workflow", "PATCH /api/v2/jobs/:id/confirm 更新确认状态", _t1_e4_05_confirm_job),
        CaseSpec("T1-E4-06", 1, "E4-Workflow", "下载修正稿并通过 docx_inspector 验证 OOXML 合法性", _t1_e4_06_download_and_inspect_docx),
        CaseSpec("T1-E5-01", 1, "E5-ViteProxy", "访问前端 Vite 根路径返回 200 HTML", _t1_e5_01_frontend_root_html),
        CaseSpec("T1-E5-02", 1, "E5-ViteProxy", "经 Vite 代理请求公开配置接口返回 200", _t1_e5_02_proxy_public_config),
        CaseSpec("T1-E5-03", 1, "E5-ViteProxy", "经 Vite 代理完成登录与高校列表查询", _t1_e5_03_proxy_login_and_universities),
        CaseSpec("T1-E5-04", 1, "E5-ViteProxy", "经 Vite 代理查询模板画像接口成功", _t1_e5_04_proxy_template_profile),
        CaseSpec("T1-E5-05", 1, "E5-ViteProxy", "经 Vite 代理发现含激活 template_id 的高校", _t1_e5_05_proxy_universities_template_id),
    ]
