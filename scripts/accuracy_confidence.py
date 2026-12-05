"""Two-sided Wilson interval for independent document acceptance trials.

Do not count paragraphs or repeated templates as independent documents.
"""
import argparse
import json
import math
from statistics import NormalDist


def wilson(passed, total, confidence=0.95):
    if not 0 <= passed <= total or total <= 0 or not 0 < confidence < 1:
        raise ValueError("require 0 <= passed <= total, total > 0, 0 < confidence < 1")
    z = NormalDist().inv_cdf((1 + confidence) / 2)
    p = passed / total
    denominator = 1 + z * z / total
    center = (p + z * z / (2 * total)) / denominator
    width = z * math.sqrt(p * (1 - p) / total + z * z / (4 * total * total)) / denominator
    return max(0, center - width), min(1, center + width)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("passed", type=int)
    parser.add_argument("total", type=int)
    args = parser.parse_args()
    # Published Wilson formula: check both boundary cases and a release threshold.
    assert math.isclose(wilson(0, 2)[1], 0.6576197724933468)
    assert math.isclose(wilson(288, 288)[0], 0.9868371723598933)
    assert wilson(292, 300)[0] < 0.95 < wilson(293, 300)[0]
    lower, upper = wilson(args.passed, args.total)
    print(json.dumps({"passed": args.passed, "total": args.total,
                      "point_estimate": args.passed / args.total,
                      "confidence": 0.95, "method": "Wilson two-sided",
                      "lower": lower, "upper": upper,
                      "lower_bound_ge_95": lower >= 0.95}, indent=2))
