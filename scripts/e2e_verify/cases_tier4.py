# -*- coding: utf-8 -*-
"""Tier 4 真实样本端到端场景测试用例（6 个真实工作负载场景）。"""

from typing import List

from .docx_inspector import assert_valid_docx_bytes
from .runner import CaseSpec, E2EContext, E2E_ISOLATED_UNIVERSITY_NAME
from .snapshot_restore import template_snapshot


CQ_IEC_DEFAULT_UUID = "af53c666-6ed5-4a64-96a7-39f859c5d129"
CQ_RWST_DEFAULT_UUID = "3a9f23d3-b8b6-4ec8-afd8-de169387fcf0"


def _run_full_paper_pipeline(
    ctx: E2EContext,
    *,
    client,
    token: str,
    template_id: str,
    paper_filename: str,
    paper_bytes: bytes,
    title: str,
) -> dict:
    """执行上传->运行->状态->Diff->Preview->Confirm->Download 全链路并深度检查输出 DOCX。"""
    create_r = client.post_multipart(
        "/api/v2/papers",
        token=token,
        fields={"template_id": template_id, "title": title},
        files=[("paper", paper_filename, paper_bytes, None)],
    )
    assert create_r.status == 201 and isinstance(create_r.data, dict), (
        f"上传论文失败 status={create_r.status}, msg={create_r.msg}"
    )
    job_id = str(create_r.data.get("job_id") or "")
    assert job_id, "缺少 job_id"

    run_r = client.post(f"/api/v2/jobs/{job_id}/run", token=token)
    assert run_r.status == 200 and isinstance(run_r.data, dict), (
        f"运行格式化失败 status={run_r.status}, msg={run_r.msg}"
    )

    get_r = client.get(f"/api/v2/jobs/{job_id}", token=token)
    assert get_r.status == 200 and isinstance(get_r.data, dict)
    job_view = get_r.data
    assert job_view.get("status") in {"verified_pass", "manual_review", "patched"}, (
        f"非预期最终状态 {job_view.get('status')}"
    )
    assert job_view.get("download_ready") is True, "download_ready 应为 True"

    diff_r = client.get(
        f"/api/v2/jobs/{job_id}/diff",
        token=token,
        query={"page": 1, "page_size": 20},
    )
    assert diff_r.status == 200 and isinstance(diff_r.data, dict)

    prev_orig = client.get(
        f"/api/v2/jobs/{job_id}/preview", token=token, query={"side": "original"}
    )
    assert prev_orig.status == 200
    assert_valid_docx_bytes(prev_orig.raw_body, context_label=f"{title}_preview_original")

    prev_corr = client.get(
        f"/api/v2/jobs/{job_id}/preview", token=token, query={"side": "corrected"}
    )
    assert prev_corr.status == 200
    assert_valid_docx_bytes(prev_corr.raw_body, context_label=f"{title}_preview_corrected")

    conf_r = client.patch(
        f"/api/v2/jobs/{job_id}/confirm",
        token=token,
        json_data={"confirmed": True},
    )
    assert conf_r.status == 200 and conf_r.data.get("confirmed") is True

    dl_r = client.get(f"/api/v2/jobs/{job_id}/download", token=token)
    assert dl_r.status == 200, f"下载结果 DOCX 失败 status={dl_r.status}, msg={dl_r.msg}"
    report = assert_valid_docx_bytes(dl_r.raw_body, context_label=f"{title}_download")
    assert report.has_sect_pr, f"{title} 输出 DOCX 缺少 w:sectPr 节属性"
    return {
        "job_id": job_id,
        "status": job_view.get("status"),
        "paragraphs": report.non_empty_paragraph_count,
        "diff_total": diff_r.data.get("total"),
    }


def _t4_01_cq_template_and_student_paper(ctx: E2EContext) -> str:
    student = ctx.register_student("t4_cq1")
    cq_tpl_bytes = ctx.read_repo_file("uploads/cq/template.docx")
    cq_paper_bytes = ctx.read_repo_file("uploads/cq/19软工9半卢堰鑫.docx")

    tpl_uuid = ctx.upload_private_template(
        student["access_token"],
        docx_bytes=cq_tpl_bytes,
        university_name=E2E_ISOLATED_UNIVERSITY_NAME,
        filename="template.docx",
    )
    prof_r = ctx.backend.get(f"/api/v2/templates/{tpl_uuid}/profile", token=student["access_token"])
    assert prof_r.status == 200

    res = _run_full_paper_pipeline(
        ctx,
        client=ctx.backend,
        token=student["access_token"],
        template_id=tpl_uuid,
        paper_filename="19软工9半卢堰鑫.docx",
        paper_bytes=cq_paper_bytes,
        title="CQ主闭环论文",
    )
    return (
        f"CQ模板+19软工9半卢堰鑫.docx 全链路通过 status={res['status']} "
        f"paragraphs={res['paragraphs']} diff={res['diff_total']}"
    )


def _t4_02_public_cqiec_template_and_paper(ctx: E2EContext) -> str:
    student = ctx.register_student("t4_cqiec")
    cq_paper_bytes = ctx.read_repo_file("uploads/cq/19软工9半卢堰鑫.docx")
    tpl_uuid, _ = ctx.discover_public_template(
        preferred_uuid=CQ_IEC_DEFAULT_UUID,
        university_query="重庆工程学院",
        token=student["access_token"],
    )

    admin_note = "未配置管理员凭据（跳过可选快照确认子步骤）"
    admin_token, _ = ctx.get_admin_session()
    if admin_token:
        with template_snapshot(ctx.backend, admin_token, tpl_uuid) as snap:
            conf_r = ctx.backend.put(
                f"/api/v2/templates/{tpl_uuid}/profile/confirm",
                token=admin_token,
                json_data={"note": "T4-02 重庆工程学院快照确认"},
            )
            assert conf_r.status == 200, f"T4-02 管理员确认失败 status={conf_r.status}"
            res = _run_full_paper_pipeline(
                ctx,
                client=ctx.backend,
                token=student["access_token"],
                template_id=tpl_uuid,
                paper_filename="19软工9半卢堰鑫.docx",
                paper_bytes=cq_paper_bytes,
                title="重庆工程学院公开模板论文",
            )
        assert snap.restored and snap.verified_consistent, f"公开模板恢复异常: {snap.restore_error}"
        admin_note = "含管理员快照确认与回滚"
    else:
        res = _run_full_paper_pipeline(
            ctx,
            client=ctx.backend,
            token=student["access_token"],
            template_id=tpl_uuid,
            paper_filename="19软工9半卢堰鑫.docx",
            paper_bytes=cq_paper_bytes,
            title="重庆工程学院公开模板论文",
        )

    return f"重庆工程学院({tpl_uuid}) 全链路通过 [{admin_note}] status={res['status']} paragraphs={res['paragraphs']}"


def _t4_03_public_cqrwst_template_and_user_docx(ctx: E2EContext) -> str:
    student = ctx.register_student("t4_cqrwst")
    user_paper_bytes = ctx.read_repo_file("uploads/user.docx")
    tpl_uuid, _ = ctx.discover_public_template(
        preferred_uuid=CQ_RWST_DEFAULT_UUID,
        university_query="重庆人文科技学院",
        token=student["access_token"],
    )
    res = _run_full_paper_pipeline(
        ctx,
        client=ctx.backend,
        token=student["access_token"],
        template_id=tpl_uuid,
        paper_filename="user.docx",
        paper_bytes=user_paper_bytes,
        title="重庆人文科技学院论文",
    )
    return f"重庆人文科技学院({tpl_uuid})+user.docx 全链路通过 status={res['status']} paragraphs={res['paragraphs']}"


def _t4_04_downrev_negative_sample(ctx: E2EContext) -> str:
    student = ctx.get_primary_student()
    tpl_uuid, _ = ctx.discover_public_template(token=student["access_token"])
    bad_bytes = ctx.read_repo_file("uploads/cq/199001016秦发强+毕业设计论文.docx")
    resp = ctx.backend.post_multipart(
        "/api/v2/papers",
        token=student["access_token"],
        fields={"template_id": tpl_uuid, "title": "降级封装负向样本"},
        files=[("paper", "199001016秦发强+毕业设计论文.docx", bad_bytes, None)],
    )
    assert resp.status == 400, (
        f"缺少 word/document.xml 的降级封装 DOCX 应被安全拦截返回 400，实际 {resp.status}"
    )
    health_r = ctx.backend.get("/health")
    assert health_r.status == 200, f"负向拦截后服务健康检查异常 status={health_r.status}"
    return "真实降级封装样本被 ooxmlpkg.Validate 拦截返回 400 且服务健康"


def _t4_05_cq_private_confirm_then_user_docx(ctx: E2EContext) -> str:
    student = ctx.register_student("t4_05")
    cq_tpl_bytes = ctx.read_repo_file("uploads/cq/template.docx")
    user_paper_bytes = ctx.read_repo_file("uploads/user.docx")

    tpl_uuid = ctx.upload_private_template(
        student["access_token"],
        docx_bytes=cq_tpl_bytes,
        university_name=E2E_ISOLATED_UNIVERSITY_NAME,
        filename="template.docx",
    )
    conf_r = ctx.backend.put(
        f"/api/v2/templates/{tpl_uuid}/profile/confirm",
        token=student["access_token"],
        json_data={
            "styles": {
                "heading_1": {"font_east_asia": "黑体", "bold": True, "bold_set": True},
                "body": {"font_east_asia": "宋体", "bold": False, "bold_set": True},
            },
            "note": "T4-05 私有模板规则确认",
        },
    )
    assert conf_r.status == 200 and conf_r.data.get("has_confirmed_overrides") is True

    res = _run_full_paper_pipeline(
        ctx,
        client=ctx.backend,
        token=student["access_token"],
        template_id=tpl_uuid,
        paper_filename="user.docx",
        paper_bytes=user_paper_bytes,
        title="CQ私有规则+user.docx",
    )
    return f"CQ私有确认+user.docx 闭环通过 status={res['status']} paragraphs={res['paragraphs']}"


def _t4_06_vite_proxy_real_user_docx(ctx: E2EContext) -> str:
    ctx.require_frontend()
    student = ctx.register_student("t4_vite")
    user_paper_bytes = ctx.read_repo_file("uploads/user.docx")

    tpl_uuid = ""
    page = 1
    page_size = 100
    while True:
        uni_r = ctx.frontend.get("/api/v1/universities", query={"page": page, "page_size": page_size})
        assert uni_r.status == 200 and isinstance(uni_r.data, dict)
        items = uni_r.data.get("items") or []
        tpl_uuid = next((str(u["template_id"]) for u in items if u.get("template_id")), "")
        total = int(uni_r.data.get("total") or 0)
        if tpl_uuid or not items or page * page_size >= total:
            break
        page += 1
    assert tpl_uuid, "经 Vite 代理未在高校列表找到有效 template_id"

    prof_r = ctx.frontend.get(f"/api/v2/templates/{tpl_uuid}/profile", token=student["access_token"])
    assert prof_r.status == 200

    res = _run_full_paper_pipeline(
        ctx,
        client=ctx.frontend,
        token=student["access_token"],
        template_id=tpl_uuid,
        paper_filename="user.docx",
        paper_bytes=user_paper_bytes,
        title="Vite代理真实论文闭环",
    )
    return f"经 Vite 代理串联高校->画像->user.docx 格式化成功 status={res['status']} paragraphs={res['paragraphs']}"


def get_cases() -> List[CaseSpec]:
    return [
        CaseSpec("T4-01", 4, "E7-RealSamples", "uploads/cq/template.docx + 19软工9半卢堰鑫.docx 全链路格式化", _t4_01_cq_template_and_student_paper),
        CaseSpec("T4-02", 4, "E7-RealSamples", "重庆工程学院公开模板 + 19软工9半卢堰鑫.docx 全链路格式化", _t4_02_public_cqiec_template_and_paper),
        CaseSpec("T4-03", 4, "E7-RealSamples", "重庆人文科技学院公开模板 + uploads/user.docx 全链路格式化", _t4_03_public_cqrwst_template_and_user_docx),
        CaseSpec("T4-04", 4, "E7-RealSamples", "真实降级封装负向样本 199001016秦发强+毕业设计论文.docx 拦截返回 400", _t4_04_downrev_negative_sample),
        CaseSpec("T4-05", 4, "E7-RealSamples", "uploads/cq/template.docx 私有确认规则后格式化 uploads/user.docx", _t4_05_cq_private_confirm_then_user_docx),
        CaseSpec("T4-06", 4, "E7-RealSamples", "经前端 Vite 5173 代理串联高校->画像->uploads/user.docx 闭环", _t4_06_vite_proxy_real_user_docx),
    ]
