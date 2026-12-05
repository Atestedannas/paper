# -*- coding: utf-8 -*-
"""Tier 3 跨功能 Pairwise 组合测试用例（10 个用例）。"""

from typing import List
from urllib import parse as urllib_parse

from .docx_inspector import assert_valid_docx_bytes
from .runner import CaseSpec, E2EContext, E2E_ISOLATED_UNIVERSITY_NAME, SkipCase
from .snapshot_restore import template_snapshot


def _t3_01_admin_confirm_public_then_student_format(ctx: E2EContext) -> str:
    admin_token, _ = ctx.require_admin()
    student = ctx.register_student("t3_01")
    tpl_uuid, _ = ctx.discover_public_template(token=admin_token)

    with template_snapshot(ctx.backend, admin_token, tpl_uuid) as snap:
        confirm_r = ctx.backend.put(
            f"/api/v2/templates/{tpl_uuid}/profile/confirm",
            token=admin_token,
            json_data={
                "styles": {
                    "body": {
                        "font_east_asia": "宋体",
                        "font_size_half_pt": "24",
                        "bold": False,
                        "bold_set": True,
                    }
                },
                "note": "T3-01 组合确认",
            },
        )
        assert confirm_r.status == 200, f"管理员确认公开模板失败 status={confirm_r.status}, msg={confirm_r.msg}"

        stu_prof = ctx.backend.get(f"/api/v2/templates/{tpl_uuid}/profile", token=student["access_token"])
        assert stu_prof.status == 200 and isinstance(stu_prof.data, dict)
        assert stu_prof.data.get("has_confirmed_overrides") is True, "学生端未感知管理员已确认的覆盖"
        body_style = (stu_prof.data.get("profile") or {}).get("styles", {}).get("body", {})
        assert body_style.get("bold") is False, "学生端回读 body.bold 应为 false"

        create_r = ctx.backend.post_multipart(
            "/api/v2/papers",
            token=student["access_token"],
            fields={"template_id": tpl_uuid, "title": "T3-01组合论文"},
            files=[("paper", "t3_01.docx", ctx.minimal_docx(), None)],
        )
        assert create_r.status == 201 and isinstance(create_r.data, dict)
        job_id = str(create_r.data["job_id"])
        run_r = ctx.backend.post(f"/api/v2/jobs/{job_id}/run", token=student["access_token"])
        assert run_r.status == 200
        dl_r = ctx.backend.get(f"/api/v2/jobs/{job_id}/download", token=student["access_token"])
        assert dl_r.status == 200
        assert_valid_docx_bytes(dl_r.raw_body, context_label="t3_01_download")

    assert snap.restored and snap.verified_consistent, f"公开模板恢复异常: {snap.restore_error}"
    return "管理员确认公开模板->学生读取->格式化下载->快照还原全组合通过"


def _t3_02_private_template_confirm_and_full_workflow(ctx: E2EContext) -> str:
    student = ctx.register_student("t3_02")
    tpl_uuid = ctx.upload_private_template(
        student["access_token"], university_name=E2E_ISOLATED_UNIVERSITY_NAME
    )

    prof_r = ctx.backend.get(f"/api/v2/templates/{tpl_uuid}/profile", token=student["access_token"])
    assert prof_r.status == 200 and isinstance(prof_r.data, dict)

    conf_r = ctx.backend.put(
        f"/api/v2/templates/{tpl_uuid}/profile/confirm",
        token=student["access_token"],
        json_data={
            "styles": {"body": {"font_east_asia": "宋体", "font_size_half_pt": "24"}},
            "rule_pack": {"table_style": "three-line"},
        },
    )
    assert conf_r.status == 200 and conf_r.data.get("has_confirmed_overrides") is True

    create_r = ctx.backend.post_multipart(
        "/api/v2/papers",
        token=student["access_token"],
        fields={"template_id": tpl_uuid, "title": "T3-02私有模板论文"},
        files=[("paper", "t3_02.docx", ctx.minimal_docx(), None)],
    )
    assert create_r.status == 201 and isinstance(create_r.data, dict)
    job_id = str(create_r.data["job_id"])

    run_r = ctx.backend.post(f"/api/v2/jobs/{job_id}/run", token=student["access_token"])
    assert run_r.status == 200
    diff_r = ctx.backend.get(f"/api/v2/jobs/{job_id}/diff", token=student["access_token"])
    assert diff_r.status == 200
    prev_r = ctx.backend.get(
        f"/api/v2/jobs/{job_id}/preview", token=student["access_token"], query={"side": "corrected"}
    )
    assert prev_r.status == 200
    assert_valid_docx_bytes(prev_r.raw_body, context_label="t3_02_preview")

    patch_r = ctx.backend.patch(
        f"/api/v2/jobs/{job_id}/confirm", token=student["access_token"], json_data={"confirmed": True}
    )
    assert patch_r.status == 200 and patch_r.data.get("confirmed") is True

    dl_r = ctx.backend.get(f"/api/v2/jobs/{job_id}/download", token=student["access_token"])
    assert dl_r.status == 200
    assert_valid_docx_bytes(dl_r.raw_body, context_label="t3_02_download")
    return "私有模板上传->确认->格式化全流程->OOXML 校验通过"


def _t3_03_vite_proxy_end_to_end_workflow(ctx: E2EContext) -> str:
    ctx.require_frontend()
    student = ctx.register_student("t3_03")
    login_r = ctx.frontend.post(
        "/api/v1/auth/login",
        json_data={"email": student["email"], "password": student["password"]},
    )
    assert login_r.status == 200 and isinstance(login_r.data, dict)
    token = str(login_r.data.get("access_token") or "")
    ctx.redactor.register(token)

    tpl_uuid, _ = ctx.discover_public_template(token=token)
    prof_r = ctx.frontend.get(f"/api/v2/templates/{tpl_uuid}/profile", token=token)
    assert prof_r.status == 200

    create_r = ctx.frontend.post_multipart(
        "/api/v2/papers",
        token=token,
        fields={"template_id": tpl_uuid, "title": "T3-03代理全链路"},
        files=[("paper", "t3_03_proxy.docx", ctx.minimal_docx(), None)],
    )
    assert create_r.status == 201 and isinstance(create_r.data, dict)
    job_id = str(create_r.data["job_id"])

    assert ctx.frontend.post(f"/api/v2/jobs/{job_id}/run", token=token).status == 200
    assert ctx.frontend.get(f"/api/v2/jobs/{job_id}/diff", token=token).status == 200
    prev_r = ctx.frontend.get(f"/api/v2/jobs/{job_id}/preview", token=token, query={"side": "corrected"})
    assert prev_r.status == 200
    assert_valid_docx_bytes(prev_r.raw_body, context_label="t3_03_proxy_preview")

    dl_r = ctx.frontend.get(f"/api/v2/jobs/{job_id}/download", token=token)
    assert dl_r.status == 200
    assert_valid_docx_bytes(dl_r.raw_body, context_label="t3_03_proxy_download")
    return "经 Vite 5173 代理完整跑通 登录->画像->上传->运行->Diff->Preview->Download"


def _t3_04_vite_proxy_admin_confirm_and_restore(ctx: E2EContext) -> str:
    ctx.require_frontend()
    admin_token, role = ctx.require_admin()
    tpl_uuid, _ = ctx.discover_public_template(token=admin_token)

    with template_snapshot(ctx.backend, admin_token, tpl_uuid) as snap:
        resp = ctx.frontend.put(
            f"/api/v2/templates/{tpl_uuid}/profile/confirm",
            token=admin_token,
            json_data={"styles": {"body": {"font_east_asia": "宋体"}}, "note": "T3-04代理确认"},
        )
        assert resp.status == 200 and isinstance(resp.data, dict), (
            f"经 Vite 代理管理员({role})确认失败 status={resp.status}, msg={resp.msg}"
        )
        assert resp.data.get("has_confirmed_overrides") is True
    assert snap.restored and snap.verified_consistent, f"快照还原异常: {snap.restore_error}"
    return f"经 Vite 代理管理员({role})确认公开模板并成功还原"


def _t3_05_two_phase_incremental_confirm(ctx: E2EContext) -> str:
    student = ctx.get_primary_student()
    tpl_uuid = ctx.upload_private_template(
        student["access_token"], university_name=E2E_ISOLATED_UNIVERSITY_NAME
    )
    r1 = ctx.backend.put(
        f"/api/v2/templates/{tpl_uuid}/profile/confirm",
        token=student["access_token"],
        json_data={"styles": {"body": {"font_east_asia": "楷体", "font_size_half_pt": "24"}}},
    )
    assert r1.status == 200
    r2 = ctx.backend.put(
        f"/api/v2/templates/{tpl_uuid}/profile/confirm",
        token=student["access_token"],
        json_data={
            "styles": {"heading_1": {"font_east_asia": "黑体", "font_size_half_pt": "32"}},
            "page_setup": {"margin_top_twips": "1440", "margin_left_twips": "1800"},
        },
    )
    assert r2.status == 200 and isinstance(r2.data, dict)
    prof = r2.data.get("profile") or {}
    assert prof.get("styles", {}).get("body", {}).get("font_east_asia") == "楷体"
    assert prof.get("styles", {}).get("heading_1", {}).get("font_east_asia") == "黑体"
    assert prof.get("page_setup", {}).get("margin_left_twips") == "1800"
    return "两次增量 confirm 字段完整共存"


def _t3_06_idempotent_same_job_download(ctx: E2EContext) -> str:
    student = ctx.register_student("t3_06")
    tpl_uuid, _ = ctx.discover_public_template(token=student["access_token"])
    create_r = ctx.backend.post_multipart(
        "/api/v2/papers",
        token=student["access_token"],
        fields={"template_id": tpl_uuid},
        files=[("paper", "t3_06.docx", ctx.minimal_docx(), None)],
    )
    assert create_r.status == 201 and isinstance(create_r.data, dict)
    job_id = str(create_r.data["job_id"])
    assert ctx.backend.post(f"/api/v2/jobs/{job_id}/run", token=student["access_token"]).status == 200

    d1 = ctx.backend.get(f"/api/v2/jobs/{job_id}/download", token=student["access_token"])
    assert d1.status == 200
    assert_valid_docx_bytes(d1.raw_body, context_label="t3_06_dl1")

    d2 = ctx.backend.get(f"/api/v2/jobs/{job_id}/download", token=student["access_token"])
    assert d2.status == 200
    assert_valid_docx_bytes(d2.raw_body, context_label="t3_06_dl2")

    prof = ctx.backend.get("/api/v1/auth/profile", token=student["access_token"])
    assert prof.status == 200 and isinstance(prof.data, dict)
    if not ctx.is_system_check_free():
        assert prof.data.get("free_checks") == 1, (
            f"同一 job 重复下载只应扣 1 次额度(剩余应为 1)，实际 {prof.data.get('free_checks')}"
        )
    return f"同一 job 连续两次下载均 200，剩余 free_checks={prof.data.get('free_checks')}"


def _t3_07_preview_before_two_downloads(ctx: E2EContext) -> str:
    student = ctx.register_student("t3_07")
    tpl_uuid, _ = ctx.discover_public_template(token=student["access_token"])

    def _run_one(name: str) -> str:
        c = ctx.backend.post_multipart(
            "/api/v2/papers",
            token=student["access_token"],
            fields={"template_id": tpl_uuid},
            files=[("paper", name, ctx.minimal_docx(), None)],
        )
        assert c.status == 201 and isinstance(c.data, dict)
        jid = str(c.data["job_id"])
        assert ctx.backend.post(f"/api/v2/jobs/{jid}/run", token=student["access_token"]).status == 200
        return jid

    j1 = _run_one("t3_07_1.docx")
    assert ctx.backend.get(f"/api/v2/jobs/{j1}/preview", token=student["access_token"], query={"side": "original"}).status == 200
    assert ctx.backend.get(f"/api/v2/jobs/{j1}/preview", token=student["access_token"], query={"side": "corrected"}).status == 200

    j2 = _run_one("t3_07_2.docx")
    assert ctx.backend.get(f"/api/v2/jobs/{j1}/download", token=student["access_token"]).status == 200
    assert ctx.backend.get(f"/api/v2/jobs/{j2}/download", token=student["access_token"]).status == 200
    return "预览不扣减免费额度，后续 2 个不同 Job 均正常免费下载"


def _t3_08_super_admin_confirm_public_template(ctx: E2EContext) -> str:
    admin_token, role = ctx.require_admin()
    if role and role.lower() != "super_admin":
        raise SkipCase(f"当前管理员角色为 {role}，非 super_admin")
    tpl_uuid, _ = ctx.discover_public_template(token=admin_token)
    with template_snapshot(ctx.backend, admin_token, tpl_uuid) as snap:
        resp = ctx.backend.put(
            f"/api/v2/templates/{tpl_uuid}/profile/confirm",
            token=admin_token,
            json_data={"note": "T3-08 super_admin 权限校验"},
        )
        assert resp.status == 200, (
            f"super_admin 确认公开模板应返回 200，实际 {resp.status} ({resp.msg})"
        )
    assert snap.restored and snap.verified_consistent, f"公开模板恢复异常: {snap.restore_error}"
    return "super_admin 角色确认公开模板返回 200 并已恢复快照"


def _t3_09_uuid_vs_template_code_consistency(ctx: E2EContext) -> str:
    student = ctx.get_primary_student()
    tpl_uuid, tpl_code = ctx.discover_public_template(token=student["access_token"])
    if not tpl_code:
        raise SkipCase("公开模板未提供非空 template_code")
    encoded_code = urllib_parse.quote(str(tpl_code), safe="")
    r_uuid = ctx.backend.get(f"/api/v2/templates/{tpl_uuid}/profile", token=student["access_token"])
    r_code = ctx.backend.get(f"/api/v2/templates/{encoded_code}/profile", token=student["access_token"])
    assert r_uuid.status == 200 and r_code.status == 200
    assert r_uuid.data.get("template_id") == r_code.data.get("template_id") == tpl_uuid
    assert r_uuid.data.get("profile", {}).get("template_sha") == r_code.data.get("profile", {}).get("template_sha")
    return f"UUID({tpl_uuid}) 与 template_code({tpl_code}) 返回一致画像"


def _t3_10_snapshot_rollback_on_exception(ctx: E2EContext) -> str:
    admin_token, _ = ctx.require_admin()
    tpl_uuid, _ = ctx.discover_public_template(token=admin_token)
    captured_snap = None
    try:
        with template_snapshot(ctx.backend, admin_token, tpl_uuid) as snap:
            captured_snap = snap
            ctx.backend.put(
                f"/api/v2/templates/{tpl_uuid}/profile/confirm",
                token=admin_token,
                json_data={"note": "T3-10 异常注入前变更"},
            )
            raise RuntimeError("模拟测试断言中断")
    except RuntimeError:
        pass
    assert captured_snap is not None
    assert captured_snap.restored is True, f"异常中断后 finally 未完成恢复: {captured_snap.restore_error}"
    assert captured_snap.verified_consistent is True, (
        f"恢复后状态不一致: {captured_snap.restore_error}"
    )
    return "异常注入触发 finally 自动回滚并通过一致性复核"


def get_cases() -> List[CaseSpec]:
    return [
        CaseSpec("T3-01", 3, "Pairwise-E2E3E4", "管理员确认公开模板后学生读取并完成格式化与快照还原", _t3_01_admin_confirm_public_then_student_format),
        CaseSpec("T3-02", 3, "Pairwise-E2E3E4", "学生上传私有模板->核对确认->完整格式化链路", _t3_02_private_template_confirm_and_full_workflow),
        CaseSpec("T3-03", 3, "Pairwise-E4E5", "经 Vite 5173 代理串联登录->画像->上传->运行->Diff->Preview->Download", _t3_03_vite_proxy_end_to_end_workflow),
        CaseSpec("T3-04", 3, "Pairwise-E3E5", "经 Vite 5173 代理管理员确认公开模板与快照还原", _t3_04_vite_proxy_admin_confirm_and_restore),
        CaseSpec("T3-05", 3, "Pairwise-E3", "两次增量确认不同规则域共同保留", _t3_05_two_phase_incremental_confirm),
        CaseSpec("T3-06", 3, "Pairwise-E4", "同一 job_id 连续两次下载幂等且不重复扣减 free_checks", _t3_06_idempotent_same_job_download),
        CaseSpec("T3-07", 3, "Pairwise-E4", "Preview 先行不耗额度且后续 2 个 Job 均可免费下载", _t3_07_preview_before_two_downloads),
        CaseSpec("T3-08", 3, "Pairwise-E1E3", "super_admin 角色确认公开模板权限校验（返回 200）", _t3_08_super_admin_confirm_public_template),
        CaseSpec("T3-09", 3, "Pairwise-E2", "同模板按 UUID 与 template_code 查询画像完全一致", _t3_09_uuid_vs_template_code_consistency),
        CaseSpec("T3-10", 3, "Pairwise-NonDestructive", "异常注入情况下 template_snapshot finally 必回滚校验", _t3_10_snapshot_rollback_on_exception),
    ]
