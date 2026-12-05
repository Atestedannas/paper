import unittest
from review_pareto import summarize


class ReviewParetoTests(unittest.TestCase):
    def test_distinct_denominators_and_protection(self):
        report = {"plan": [
            {"nodeId": "a", "role": "body", "apply": True, "ruleKey": "body", "reviewProperties": ["FontASCII", "Line", "Line"]},
            {"nodeId": "b", "role": "template_note", "apply": False, "reason": "protected_template_or_frontmatter_preserve_original"},
            {"nodeId": "c", "role": "heading_1", "apply": True},
        ], "template_profile": {"styles": {"body": {"property_evidence": {"FontASCII": {"state": "conflict", "source": "sample1 | sample2"}}}}},
                  "format_issues": [{"nodeId": "c", "property": "targetNode"}]}
        got = summarize(report)
        self.assertEqual(got["review_nodes"], 3)
        self.assertEqual(got["property_instances"], 2)
        self.assertEqual(got["nodes"][0]["causes"], ["template_property_conflict", "unresolved_property"])
        self.assertEqual(got["nodes"][1]["disposition"], "protected_by_existing_contract")
        self.assertEqual(got["nodes"][2]["primary"], "context_not_unique")
        self.assertAlmostEqual(sum(x["percent"] for x in got["primary_pareto"]), 100)

    def test_empty_is_not_100_percent(self):
        self.assertEqual(summarize({"plan": []})["top_three"], [])

    def test_missing_template_rule_is_evidence_gap(self):
        got = summarize({"plan": [{"nodeId": "a", "role": "formula", "apply": False,
                                   "reason": "template_rule_missing_preserve_original"}]})
        self.assertEqual(got["nodes"][0]["primary"], "missing_template_rule")

    def test_duplicate_identity_rejected(self):
        with self.assertRaises(ValueError):
            summarize({"plan": [{"nodeId": "a"}, {"nodeId": "a"}]})


if __name__ == "__main__":
    unittest.main()
