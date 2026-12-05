# -*- coding: utf-8 -*-
"""E2E 验证套件 CLI 主入口。

示例：
  python -m scripts.e2e_verify.run_e2e --mode offline --tiers 1,2,3,4 --strict-no-skip
  python -m scripts.e2e_verify.run_e2e --mode real --tiers 1,2,3,4 --skip-frontend
"""

import argparse
import sys
from typing import List, Optional, Sequence

from .config import E2EConfig
from .runner import run_suite


def _parse_tiers(raw: str) -> List[int]:
    tiers: List[int] = []
    for part in (raw or "").split(","):
        cleaned = part.strip()
        if not cleaned:
            continue
        val = int(cleaned)
        if val not in {1, 2, 3, 4}:
            raise argparse.ArgumentTypeError(f"无效 tier={val}，仅支持 1,2,3,4")
        if val not in tiers:
            tiers.append(val)
    if not tiers:
        raise argparse.ArgumentTypeError("至少需要指定一个 tier（1,2,3,4）")
    return tiers


def build_parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(
        prog="python -m scripts.e2e_verify.run_e2e",
        description="论文格式系统阶段 1/2 独立不透明盒 E2E 验证套件",
    )
    parser.add_argument(
        "--mode",
        choices=["offline", "real"],
        default="real",
        help="运行模式：offline（内置 Mock 后端与 Vite 代理）或 real（连接真实服务）",
    )
    parser.add_argument(
        "--tiers",
        type=_parse_tiers,
        default=[1, 2, 3, 4],
        help="逗号分隔的 Tier 列表（如 1,2,3,4）",
    )
    parser.add_argument(
        "--backend-url",
        default=None,
        help="后端服务 URL（默认读取 E2E_BACKEND_URL 或 http://localhost:8002）",
    )
    parser.add_argument(
        "--frontend-url",
        default=None,
        help="前端 Vite URL（默认读取 E2E_FRONTEND_URL 或 http://localhost:5173）",
    )
    parser.add_argument(
        "--skip-frontend",
        action="store_true",
        default=None,
        help="跳过依赖前端 Vite 代理的用例",
    )
    parser.add_argument(
        "--timeout-seconds",
        type=float,
        default=None,
        help="单次 HTTP 请求超时秒数（默认 120）",
    )
    parser.add_argument(
        "--strict-no-skip",
        action="store_true",
        default=False,
        help="严格模式：若存在任何 SKIP 用例则返回非 0 退出码",
    )
    parser.add_argument(
        "--report-json",
        default=None,
        help="导出脱敏后的 JSON 报告路径",
    )
    parser.add_argument(
        "--report-md",
        default=None,
        help="导出脱敏后的 Markdown 报告路径",
    )
    return parser


def main(argv: Optional[Sequence[str]] = None) -> int:
    parser = build_parser()
    args = parser.parse_args(argv)
    config = E2EConfig.from_env(
        mode=args.mode,
        backend_url=args.backend_url,
        frontend_url=args.frontend_url,
        skip_frontend=args.skip_frontend,
        timeout_seconds=args.timeout_seconds,
        tiers=args.tiers,
        strict_no_skip=args.strict_no_skip,
        report_json=args.report_json,
        report_md=args.report_md,
    )

    summary = run_suite(config)
    counts = summary["counts"]
    print(
        f"[E2E Summary] mode={summary['mode']} total={counts['total']} "
        f"PASS={counts['pass']} FAIL={counts['fail']} SKIP={counts['skip']}"
    )
    for tier_key, stats in sorted(summary["by_tier"].items()):
        print(
            f"  - {tier_key}: total={stats['total']} pass={stats['pass']} "
            f"fail={stats['fail']} skip={stats['skip']}"
        )
    for r in summary["results"]:
        if r["status"] != "PASS":
            one_line = str(r["detail"]).replace("\n", " | ")
            print(f"  [{r['status']}] {r['case_id']} ({r['feature']}): {one_line}")

    if counts["fail"] > 0:
        return 1
    if config.strict_no_skip and counts["skip"] > 0:
        return 2
    return 0


if __name__ == "__main__":
    sys.exit(main())
