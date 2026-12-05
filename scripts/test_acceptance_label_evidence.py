"""Physical human-label evidence must agree with the frozen declarations."""
import copy
import hashlib
import json
from pathlib import Path
import tempfile
import unittest

from acceptance_gate import complete_label_evidence, evaluate, verify_artifacts
from test_acceptance_gate import fixture, label_fixture


class LabelEvidenceTests(unittest.TestCase):
    def test_qualification_requires_exact_human_label_binding_and_scope_review(self):
        manifest, _ = fixture()
        doc = manifest["documents"][0]
        mutations = (
            lambda label: label.pop("qualification"),
            lambda label: label["qualification"]["template_scope"].update(version="another-version"),
            lambda label: label["qualification"]["source_scope"].update(degree="master"),
            lambda label: label["qualification"].update(used_for_development=True),
            lambda label: label["review_records"][0].pop("qualification_checked"),
            lambda label: label["review_records"][1].update(qualification_checked=False),
        )
        for index, mutate in enumerate(mutations):
            with self.subTest(mutation=index):
                label = label_fixture(doc)
                mutate(label)
                self.assertFalse(complete_label_evidence(doc, label))

    def test_complete_bound_record_and_reordered_labels_are_valid(self):
        manifest, _ = fixture()
        doc = manifest["documents"][0]
        label = label_fixture(doc)
        self.assertTrue(complete_label_evidence(doc, label))
        label["reviewers"].reverse()
        label["review_records"].reverse()
        self.assertTrue(complete_label_evidence(doc, label))

    def test_partial_or_misbound_human_records_cannot_pass(self):
        manifest, _ = fixture()
        doc = manifest["documents"][0]
        mutations = [
            lambda label: label.update(source_sha256="another-thesis"),
            lambda label: label.update(template_sha256="another-school"),
            lambda label: label.update(annotation_complete=False),
            lambda label: label.update(label_status="pending_independent_review"),
            lambda label: label.update(reviewers=["reviewer-a", "reviewer-a"]),
            lambda label: label.update(reviewers=["reviewer-a", " "]),
            lambda label: label.update(review_records=[]),
            lambda label: label["review_records"][1].update(status="pending"),
            lambda label: label["review_records"][1].update(atom_ids=[]),
            lambda label: label["review_records"][0].update(detections=[]),
            lambda label: label["review_records"][0].update(chapter_edges=[]),
            lambda label: label["atoms"][0].update(expected="黑体"),
            lambda label: label["atoms"].append(copy.deepcopy(label["atoms"][0])),
            lambda label: label.update(detections=["p2/font"]),
            lambda label: label.update(chapter_edges=["root/p2/1"]),
            lambda label: label.update(review_records="not records"),
        ]
        for index, mutate in enumerate(mutations):
            with self.subTest(mutation=index):
                label = label_fixture(doc)
                mutate(label)
                self.assertFalse(complete_label_evidence(doc, label))

    def test_hash_bound_empty_label_cannot_authorize_a_declared_human_pass(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            manifest, _ = fixture()
            doc = manifest["documents"][0]
            for prefix in ("source", "template", "label"):
                path = root / (prefix + ".json")
                path.write_bytes(b"{}")
                doc[prefix + "_path"] = path.name
                doc[prefix + "_sha256"] = hashlib.sha256(path.read_bytes()).hexdigest()
            errors = verify_artifacts(manifest, {"documents": []}, root, root)
            self.assertIn("one:independent_label_evidence_invalid", errors)

    def test_boolean_and_numeric_annotations_are_not_interchangeable(self):
        manifest, _ = fixture()
        doc = manifest["documents"][0]
        for field, expected, wrong in (("expected", False, 0), ("expected", True, 1),
                                        ("mandatory", True, 1), ("protected", False, 0)):
            with self.subTest(field=field, expected=expected, wrong=wrong):
                doc["atoms"][0][field] = expected
                label = label_fixture(doc)
                label["atoms"][0][field] = wrong
                self.assertFalse(complete_label_evidence(doc, label))

    def test_actual_boolean_numeric_and_missing_null_values_cannot_pass(self):
        for expected, wrong in ((False, 0), (True, 1), (0, False), (1, True),
                                ({"bold": False}, {"bold": 0})):
            for protected in (False, True):
                with self.subTest(expected=expected, wrong=wrong, protected=protected):
                    manifest, results = fixture()
                    manifest["documents"][0]["atoms"][0].update(expected=expected, protected=protected)
                    results["documents"][0]["atoms"][0]["value"] = wrong
                    report = evaluate(manifest, results)
                    self.assertFalse(report["accepted"])
                    self.assertEqual(report["mandatory_atoms"]["passed"], 0)
                    if protected:
                        self.assertEqual(report["protected_atoms"]["failed_or_unverified"], 1)
        manifest, results = fixture()
        manifest["documents"][0]["atoms"][0]["expected"] = None
        results["documents"][0]["atoms"][0].pop("value")
        self.assertFalse(evaluate(manifest, results)["accepted"])


if __name__ == "__main__":
    unittest.main()
