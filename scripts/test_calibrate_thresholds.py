import unittest

from scripts.calibrate_thresholds import (
    calibrate_records,
    fit_platt,
    pav_isotonic,
    predict_isotonic,
    predict_platt,
    reliability_bins_and_ece,
    select_threshold_by_risk,
    wilson,
)


class TestCalibrateThresholds(unittest.TestCase):
    def test_pav_isotonic_merges_violators_and_ties(self):
        # 排序后分数:
        # 0.2 -> [1] (1/1=1.0)
        # 0.4 -> [0] (0/1=0.0) 与 0.2 合并为 1/2=0.5
        # 0.6 -> [0, 1] (1/2=0.5) 维持 >= 0.5
        # 0.8 -> [1] (1/1=1.0)
        pts = pav_isotonic([0.6, 0.2, 0.8, 0.4, 0.6], [0, 1, 1, 0, 1])
        self.assertAlmostEqual(predict_isotonic(pts, 0.2), 0.5)
        self.assertAlmostEqual(predict_isotonic(pts, 0.4), 0.5)
        self.assertAlmostEqual(predict_isotonic(pts, 0.6), 0.5)
        self.assertAlmostEqual(predict_isotonic(pts, 0.8), 1.0)

        # 全单调输入不合并
        mono = pav_isotonic([0.1, 0.5, 0.9], [0, 0, 1])
        self.assertEqual(mono, [(0.1, 0.0), (0.5, 0.0), (0.9, 1.0)])

    def test_wilson_sample_size_boundary(self):
        # 0 错误下：381 样本上界 < 0.01，380 与 100 样本上界 > 0.01
        _, upper_381 = wilson(0, 381)
        _, upper_380 = wilson(0, 380)
        _, upper_100 = wilson(0, 100)
        self.assertLess(upper_381, 0.01)
        self.assertGreater(upper_380, 0.01)
        self.assertGreater(upper_100, 0.01)

    def test_platt_scaling_monotone_and_safe_on_all_positive(self):
        scores = [0.1, 0.2, 0.3, 0.7, 0.8, 0.9]
        labels = [0, 0, 0, 1, 1, 1]
        params = fit_platt(scores, labels)
        p_low = predict_platt(params, 0.1)
        p_high = predict_platt(params, 0.9)
        self.assertLess(p_low, p_high)

        # 全正样本不崩溃且概率合理
        params_pos = fit_platt([0.5, 0.8, 0.9], [1, 1, 1])
        for s in (0.5, 0.8, 0.9):
            p = predict_platt(params_pos, s)
            self.assertGreaterEqual(p, 0.0)
            self.assertLessEqual(p, 1.0)

    def test_reliability_bins_and_ece(self):
        bins, ece = reliability_bins_and_ece([0.95, 0.95, 0.05, 0.05], [1, 1, 0, 0], num_bins=10)
        self.assertEqual(len(bins), 10)
        self.assertAlmostEqual(ece, 0.05, places=6)

    def test_calibrate_records_pipeline_large_vs_small_and_trusted_fp(self):
        records = []
        # body 组：400 条全对 + 20 条低置信度错误 -> 应在高分阈值处满足 Wilson 上界 <= 0.01
        for i in range(400):
            records.append(
                {
                    "doc_id": f"d{i}",
                    "node_id": f"p:{i:04d}",
                    "role_group": "body",
                    "predicted_role": "body",
                    "annotated_role": "body",
                    "role_correct": True,
                    "confidence": 0.88 if i % 2 == 0 else 0.95,
                    "trusted": False,
                }
            )
        for i in range(20):
            records.append(
                {
                    "doc_id": f"err{i}",
                    "node_id": f"p:E{i:03d}",
                    "role_group": "body",
                    "predicted_role": "body",
                    "annotated_role": "heading_1",
                    "role_correct": False,
                    "confidence": 0.60,
                    "trusted": False,
                }
            )
        # cover 组：样本量不足 380 且包含 1 条 Trusted 误判
        for i in range(40):
            records.append(
                {
                    "doc_id": f"cov{i}",
                    "node_id": f"p:C{i:03d}",
                    "role_group": "cover",
                    "predicted_role": "cover_title",
                    "annotated_role": "title" if i == 0 else "cover_title",
                    "role_correct": i != 0,
                    "confidence": 0.99,
                    "trusted": i == 0,
                }
            )

        report, go_cfg = calibrate_records(records, target_error_upper=0.01, default_threshold=0.85)

        body_rep = report["groups"]["body"]
        self.assertEqual(body_rep["method"], "pav_isotonic")
        self.assertTrue(body_rep["threshold_selection"]["calibrated"])
        self.assertAlmostEqual(body_rep["threshold_selection"]["recommended_threshold"], 0.88)

        cover_rep = report["groups"]["cover"]
        self.assertEqual(cover_rep["method"], "platt_scaling")
        self.assertFalse(cover_rep["threshold_selection"]["calibrated"])
        self.assertAlmostEqual(cover_rep["threshold_selection"]["recommended_threshold"], 0.85)
        self.assertEqual(len(cover_rep["trusted_false_positives"]), 1)
        self.assertEqual(cover_rep["trusted_false_positives"][0]["node_id"], "p:C000")

        # 验证 Go 配置文件结构
        self.assertEqual(go_cfg["default_threshold"], 0.85)
        self.assertTrue(go_cfg["role_groups"]["body"]["calibrated"])
        self.assertFalse(go_cfg["role_groups"]["cover"]["calibrated"])
        self.assertAlmostEqual(go_cfg["role_groups"]["cover"]["threshold"], 0.85)


if __name__ == "__main__":
    unittest.main()
