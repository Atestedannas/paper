"""基于人工标注 dev 集统计校准角色置信度并反推基于风险的门槛。

全程仅使用 Python 标准库：
- 样本数 >= 200 的分组使用 PAV（Pool Adjacent Violators）保序回归。
- 样本数 < 200 的分组使用带目标平滑与阻尼牛顿法的 Platt 缩放。
- 门槛选取依据：自动执行子集错误率的 95% Wilson 双侧置信区间上界 <= target_error_upper
  的最低阈值；不满足或样本不足的分组标记 calibrated=False 并回退 default_threshold（0.85）。
"""

from __future__ import annotations

import argparse
import json
import math
from collections import defaultdict
from statistics import NormalDist
from typing import Any, Dict, List, Optional, Sequence, Tuple


def wilson(passed: int, total: int, confidence: float = 0.95) -> Tuple[float, float]:
    """计算二项比例的双侧 Wilson 置信区间（与 accuracy_confidence.py 口径一致）。"""
    if not 0 <= passed <= total or total <= 0 or not 0 < confidence < 1:
        raise ValueError("require 0 <= passed <= total, total > 0, 0 < confidence < 1")
    z = NormalDist().inv_cdf((1.0 + confidence) / 2.0)
    p = passed / total
    z2 = z * z
    denom = 1.0 + z2 / total
    center = (p + z2 / (2.0 * total)) / denom
    width = z * math.sqrt(p * (1.0 - p) / total + z2 / (4.0 * total * total)) / denom
    return max(0.0, center - width), min(1.0, center + width)


def pav_isotonic(scores: Sequence[float], labels: Sequence[int]) -> List[Tuple[float, float]]:
    """使用 Pool Adjacent Violators 算法拟合非降保序校准映射。

    返回单调递增的 (score, calibrated_prob) 断点序列（相同 score 会先聚合为加权块）。
    """
    if len(scores) != len(labels):
        raise ValueError("scores and labels length mismatch")
    if not scores:
        return []

    grouped: Dict[float, List[int]] = defaultdict(list)
    for s, y in zip(scores, labels):
        grouped[float(s)].append(1 if y else 0)

    # 每个块为 [sum_y, count, min_score, max_score]
    blocks: List[List[float]] = []
    for s in sorted(grouped):
        ys = grouped[s]
        blocks.append([float(sum(ys)), float(len(ys)), s, s])
        while len(blocks) >= 2:
            prev = blocks[-2]
            curr = blocks[-1]
            prev_mean = prev[0] / prev[1]
            curr_mean = curr[0] / curr[1]
            if prev_mean <= curr_mean:
                break
            prev[0] += curr[0]
            prev[1] += curr[1]
            prev[3] = curr[3]
            blocks.pop()

    points: List[Tuple[float, float]] = []
    for sum_y, cnt, min_s, max_s in blocks:
        prob = min(1.0, max(0.0, sum_y / cnt))
        points.append((min_s, prob))
        if max_s != min_s:
            points.append((max_s, prob))
    return points


def predict_isotonic(points: Sequence[Tuple[float, float]], score: float) -> float:
    """在 PAV 单调阶梯断点上分段线性插值并夹紧端点。"""
    if not points:
        return 0.5
    s = float(score)
    if s <= points[0][0]:
        return points[0][1]
    if s >= points[-1][0]:
        return points[-1][1]
    for idx in range(1, len(points)):
        x0, y0 = points[idx - 1]
        x1, y1 = points[idx]
        if s <= x1:
            if x1 == x0:
                return y1
            ratio = (s - x0) / (x1 - x0)
            return y0 + ratio * (y1 - y0)
    return points[-1][1]


def _sigmoid(z: float) -> float:
    if z >= 0:
        ez = math.exp(-z)
        return 1.0 / (1.0 + ez)
    ez = math.exp(z)
    return ez / (1.0 + ez)


def fit_platt(
    scores: Sequence[float],
    labels: Sequence[int],
    max_iter: int = 100,
    min_step: float = 1e-10,
    sigma: float = 1e-12,
) -> Tuple[float, float]:
    """拟合 Platt 缩放参数 (A, B)，满足 P(y=1|s) = 1 / (1 + exp(A*s + B))。

    采用 Lin-Lin-Weng (2007) 改进型阻尼牛顿法与目标平滑，防止全正/全负或线性可分时发散。
    """
    if len(scores) != len(labels):
        raise ValueError("scores and labels length mismatch")
    n = len(scores)
    if n == 0:
        return 0.0, 0.0

    ys = [1 if y else 0 for y in labels]
    n_pos = sum(ys)
    n_neg = n - n_pos
    hi_target = (n_pos + 1.0) / (n_pos + 2.0)
    lo_target = 1.0 / (n_neg + 2.0)
    targets = [hi_target if y == 1 else lo_target for y in ys]

    a = 0.0
    b = math.log((n_neg + 1.0) / (n_pos + 1.0))
    fval = 0.0
    for s, t in zip(scores, targets):
        f_ap_b = float(s) * a + b
        if f_ap_b >= 0:
            fval += t * f_ap_b + math.log1p(math.exp(-f_ap_b))
        else:
            fval += (t - 1.0) * f_ap_b + math.log1p(math.exp(f_ap_b))

    for _ in range(max_iter):
        h11 = sigma
        h22 = sigma
        h21 = 0.0
        g1 = 0.0
        g2 = 0.0
        for s, t in zip(scores, targets):
            sf = float(s)
            f_ap_b = sf * a + b
            if f_ap_b >= 0:
                p = math.exp(-f_ap_b) / (1.0 + math.exp(-f_ap_b))
                q = 1.0 / (1.0 + math.exp(-f_ap_b))
            else:
                p = 1.0 / (1.0 + math.exp(f_ap_b))
                q = math.exp(f_ap_b) / (1.0 + math.exp(f_ap_b))
            d2 = p * q
            h11 += sf * sf * d2
            h22 += d2
            h21 += sf * d2
            d1 = t - p
            g1 += sf * d1
            g2 += d1

        if abs(g1) < 1e-5 and abs(g2) < 1e-5:
            break

        det = h11 * h22 - h21 * h21
        if det <= 0:
            break
        d_a = -(h22 * g1 - h21 * g2) / det
        d_b = -(-h21 * g1 + h11 * g2) / det
        gd = g1 * d_a + g2 * d_b

        stepsize = 1.0
        while stepsize >= min_step:
            new_a = a + stepsize * d_a
            new_b = b + stepsize * d_b
            new_f = 0.0
            for s, t in zip(scores, targets):
                f_ap_b = float(s) * new_a + new_b
                if f_ap_b >= 0:
                    new_f += t * f_ap_b + math.log1p(math.exp(-f_ap_b))
                else:
                    new_f += (t - 1.0) * f_ap_b + math.log1p(math.exp(f_ap_b))
            if new_f < fval + 0.0001 * stepsize * gd:
                a, b, fval = new_a, new_b, new_f
                break
            stepsize /= 2.0
        else:
            break

    # 保障在 score 增大方向单调不减（当全部样本标签相同等极端情况出现轻微逆转时压平斜率）
    if a > 0:
        a = 0.0
        b = math.log((n_neg + 1.0) / (n_pos + 1.0))
    return a, b


def predict_platt(params: Tuple[float, float], score: float) -> float:
    a, b = params
    return _sigmoid(-(a * float(score) + b))


def reliability_bins_and_ece(
    probs: Sequence[float], labels: Sequence[int], num_bins: int = 10
) -> Tuple[List[Dict[str, Any]], float]:
    """计算等宽分箱可靠性统计与期望校准误差（ECE）。"""
    if len(probs) != len(labels):
        raise ValueError("probs and labels length mismatch")
    n = len(probs)
    if n == 0:
        return [], 0.0

    bins: List[List[Tuple[float, int]]] = [[] for _ in range(num_bins)]
    for p, y in zip(probs, labels):
        clamped = min(1.0, max(0.0, float(p)))
        idx = min(num_bins - 1, int(clamped * num_bins))
        bins[idx].append((clamped, 1 if y else 0))

    summary: List[Dict[str, Any]] = []
    ece = 0.0
    for i, bucket in enumerate(bins):
        low = i / num_bins
        high = (i + 1) / num_bins
        if not bucket:
            summary.append(
                {"bin_low": low, "bin_high": high, "count": 0, "mean_prob": None, "accuracy": None}
            )
            continue
        mean_p = sum(p for p, _ in bucket) / len(bucket)
        acc = sum(y for _, y in bucket) / len(bucket)
        ece += (len(bucket) / n) * abs(acc - mean_p)
        summary.append(
            {
                "bin_low": low,
                "bin_high": high,
                "count": len(bucket),
                "mean_prob": round(mean_p, 6),
                "accuracy": round(acc, 6),
            }
        )
    return summary, round(ece, 6)


def select_threshold_by_risk(
    records: Sequence[Dict[str, Any]],
    target_error_upper: float = 0.01,
    default_threshold: float = 0.85,
    confidence: float = 0.95,
) -> Dict[str, Any]:
    """基于 risk-coverage 曲线选择使自动执行部分错误率 Wilson 上界 <= target_error_upper 的最低阈值。"""
    total = len(records)
    if total == 0:
        return {
            "calibrated": False,
            "recommended_threshold": default_threshold,
            "reason": "no_samples",
            "curve": [],
        }

    unique_scores = sorted({round(float(r.get("confidence", 0.0)), 6) for r in records})
    curve: List[Dict[str, Any]] = []
    chosen: Optional[Dict[str, Any]] = None

    for th in unique_scores:
        # 遵循线上逻辑：Trusted 或 confidence >= th 的样本进入自动执行子集。
        selected = [
            r
            for r in records
            if bool(r.get("trusted", False)) or float(r.get("confidence", 0.0)) >= th
        ]
        n_sel = len(selected)
        if n_sel == 0:
            continue
        errors = sum(1 for r in selected if not bool(r.get("role_correct", False)))
        _, err_upper = wilson(errors, n_sel, confidence=confidence)
        point = {
            "threshold": th,
            "covered": n_sel,
            "total": total,
            "coverage": round(n_sel / total, 6),
            "errors": errors,
            "error_rate": round(errors / n_sel, 6),
            "error_wilson_upper": round(err_upper, 6),
        }
        curve.append(point)
        if chosen is None and err_upper <= target_error_upper and th > 0.0:
            chosen = point

    if chosen is None:
        return {
            "calibrated": False,
            "recommended_threshold": default_threshold,
            "reason": f"no_threshold_meets_wilson_upper_le_{target_error_upper}",
            "curve": curve,
        }

    return {
        "calibrated": True,
        "recommended_threshold": chosen["threshold"],
        "reason": "risk_coverage_target_met",
        "selected_point": chosen,
        "curve": curve,
    }


def calibrate_records(
    records: Sequence[Dict[str, Any]],
    target_error_upper: float = 0.01,
    default_threshold: float = 0.85,
    confidence: float = 0.95,
    isotonic_min_samples: int = 200,
    version: str = "calibrated-dev-v1",
) -> Tuple[Dict[str, Any], Dict[str, Any]]:
    """按 role_group 计算校准报告并生成 Go 侧 calibration.json 结构。"""
    by_group: Dict[str, List[Dict[str, Any]]] = defaultdict(list)
    for rec in records:
        by_group[str(rec.get("role_group", "other"))].append(rec)

    standard_groups = ["cover", "abstract", "toc", "heading", "body", "caption", "references"]
    all_groups = list(dict.fromkeys(standard_groups + sorted(by_group.keys())))

    report_groups: Dict[str, Any] = {}
    go_groups: Dict[str, Any] = {}

    for group in all_groups:
        items = by_group.get(group, [])
        n = len(items)
        trusted_fps = [
            {
                "doc_id": r.get("doc_id"),
                "node_id": r.get("node_id"),
                "predicted_role": r.get("predicted_role"),
                "annotated_role": r.get("annotated_role"),
                "confidence": r.get("confidence"),
            }
            for r in items
            if bool(r.get("trusted", False)) and not bool(r.get("role_correct", False))
        ]
        if n == 0:
            report_groups[group] = {
                "sample_count": 0,
                "method": "none",
                "ece": None,
                "bins": [],
                "threshold_selection": select_threshold_by_risk([], target_error_upper, default_threshold, confidence),
                "trusted_false_positives": [],
            }
            if group in standard_groups:
                go_groups[group] = {
                    "calibrated": False,
                    "threshold": default_threshold,
                    "sample_count": 0,
                }
            continue

        scores = [float(r.get("confidence", 0.0)) for r in items]
        labels = [1 if bool(r.get("role_correct", False)) else 0 for r in items]

        if n >= isotonic_min_samples:
            method = "pav_isotonic"
            pts = pav_isotonic(scores, labels)
            probs = [predict_isotonic(pts, s) for s in scores]
        else:
            method = "platt_scaling"
            params = fit_platt(scores, labels)
            probs = [predict_platt(params, s) for s in scores]

        bins, ece = reliability_bins_and_ece(probs, labels)
        selection = select_threshold_by_risk(
            items,
            target_error_upper=target_error_upper,
            default_threshold=default_threshold,
            confidence=confidence,
        )
        report_groups[group] = {
            "sample_count": n,
            "method": method,
            "ece": ece,
            "bins": bins,
            "threshold_selection": selection,
            "trusted_false_positives": trusted_fps,
        }
        if group in standard_groups or selection["calibrated"]:
            go_groups[group] = {
                "calibrated": bool(selection["calibrated"]),
                "threshold": float(selection["recommended_threshold"]),
                "sample_count": n,
            }

    report = {
        "target_error_upper": target_error_upper,
        "default_threshold": default_threshold,
        "confidence": confidence,
        "total_records": len(records),
        "groups": report_groups,
    }
    go_config = {
        "version": version,
        "default_threshold": default_threshold,
        "role_groups": go_groups,
    }
    return report, go_config


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--input", required=True, help="dev 集导出的 JSON 记录路径")
    parser.add_argument("--output", help="输出校准统计报告路径（默认输出到 stdout）")
    parser.add_argument("--emit-go-config", help="可选：输出 Go calibration.json 路径")
    parser.add_argument("--target-error-upper", type=float, default=0.01)
    parser.add_argument("--default-threshold", type=float, default=0.85)
    parser.add_argument("--version", default="calibrated-dev-v1")
    args = parser.parse_args()

    with open(args.input, "r", encoding="utf-8-sig") as f:
        records = json.load(f)

    report, go_config = calibrate_records(
        records,
        target_error_upper=args.target_error_upper,
        default_threshold=args.default_threshold,
        version=args.version,
    )

    report_text = json.dumps(report, ensure_ascii=False, indent=2) + "\n"
    if args.output:
        with open(args.output, "w", encoding="utf-8", newline="\n") as f:
            f.write(report_text)
    else:
        print(report_text, end="")

    if args.emit_go_config:
        cfg_text = json.dumps(go_config, ensure_ascii=False, indent=2) + "\n"
        with open(args.emit_go_config, "w", encoding="utf-8", newline="\n") as f:
            f.write(cfg_text)


if __name__ == "__main__":
    main()
