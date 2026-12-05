import copy
import hashlib
import importlib.util
import json
import subprocess
import sys
import unittest
import tempfile
from pathlib import Path
from unittest.mock import patch
from acceptance_gate import evaluate, prf, verify_artifacts


def fixture():
    """Synthetic declarations for gate tests, never actual human evidence."""
    doc = dict(id="one", thesis_id="original-one", source_sha256="source", template_sha256="template",
               institution="school", language="zh", native_docx=True,
               label_status="adjudicated", reviewers=["reviewer-a", "reviewer-b"],
               label_sha256="labels", annotation_complete=True,
               boundaries=["footnotes"], atoms=[dict(id="font", mandatory=True, expected="宋体")],
               detections=["p1/font"], chapter_edges=["root/p1/1"])
    doc["qualification"] = dict(schema_version="independent-corpus-qualification-v1",
        source_scope=dict(institution="school", degree="bachelor", programme="software-engineering"),
        template_scope=dict(institution="school", degree="bachelor", programme="software-engineering", version="2024"),
        sampling_role="independent_holdout", used_for_development=False, student_paper=True)
    result = dict(id="one", source_sha256="source", template_sha256="template",
                  atoms=[dict(id="font", status="verified", value="宋体")],
                  content_preserved=True, structure_preserved=True, review_items=[],
                  rendered_page_count=2,
                  pages=[dict(number=i, status="verified", evidence_sha256=str(i)) for i in [1, 2]],
                  detections=["p1/font"], chapter_edges=["root/p1/1"])
    manifest = dict(documents=[doc], quotas=dict(documents=1, institutions=1,
                    chinese_native_per_institution=1, boundaries={"footnotes": 1}))
    return manifest, dict(documents=[result])


def label_fixture(doc):
    """Synthetic completed records for gate tests, never actual human evidence."""
    label = {field: copy.deepcopy(doc[field]) for field in (
        "id", "source_sha256", "template_sha256", "label_status", "annotation_complete",
        "reviewers", "atoms", "detections", "chapter_edges", "qualification")}
    label["schema_version"] = "independent-format-label-v1"
    label["review_records"] = [dict(reviewer=name, status="complete", qualification_checked=True,
        atom_ids=[atom["id"] for atom in doc["atoms"]],
        detections=doc["detections"], chapter_edges=doc["chapter_edges"])
        for name in doc["reviewers"]]
    return label


def controlled_corpus(document_count, failed_documents=0):
    """Synthetic gate decisions only; these are not independently reviewed theses."""
    manifest, results = fixture()
    source, observed = manifest["documents"].pop(), results["documents"].pop()
    for number in range(document_count):
        doc, result = copy.deepcopy(source), copy.deepcopy(observed)
        identity = str(number)
        doc.update(id=identity, thesis_id="thesis-" + identity, source_sha256="source-" + identity,
                   atoms=[dict(id=str(i), mandatory=True, expected=1) for i in range(20)])
        result.update(id=identity, source_sha256=doc["source_sha256"],
                      atoms=[dict(id=str(i), status="verified", value=1) for i in range(20)])
        if number < failed_documents:
            result["atoms"][0]["value"] = 0
        manifest["documents"].append(doc)
        results["documents"].append(result)
    manifest["quotas"].update(documents=document_count, chinese_native_per_institution=document_count)
    return manifest, results


class AcceptanceTests(unittest.TestCase):
    def test_missing_or_non_native_qualification_stays_in_frozen_denominator(self):
        mutations = (
            lambda doc: doc.pop("qualification"),
            lambda doc: doc.update(qualification=[]),
            lambda doc: doc["qualification"].update(schema_version="future-version"),
            lambda doc: doc["qualification"].update(source_scope=[]),
            lambda doc: doc["qualification"]["source_scope"].update(programme=""),
            lambda doc: doc["qualification"]["source_scope"].update(degree=True),
            lambda doc: doc["qualification"]["template_scope"].update(version=" "),
            lambda doc: doc["qualification"].update(used_for_development=0),
            lambda doc: doc["qualification"].update(student_paper=1),
            lambda doc: doc.update(native_docx=False),
            lambda doc: doc.update(language="en"),
            lambda doc: doc.update(source_sha256=doc["template_sha256"]),
        )
        for index, mutate in enumerate(mutations):
            with self.subTest(mutation=index):
                manifest, results = fixture()
                mutate(manifest["documents"][0])
                report = evaluate(manifest, results)
                self.assertFalse(report["accepted"])
                self.assertEqual(report["documents"]["total"], 1)
                self.assertEqual(report["mandatory_atoms"]["total"], 1)
                self.assertEqual(report["corpus_qualification"], dict(qualified=0, total=1))
                self.assertEqual(report["native_chinese_counts"], {})
                self.assertIn("corpus_qualification_incomplete", report["blockers"])
                self.assertIsNone(report["production_accuracy"])
                self.assertIsNone(report["documents"]["wilson95"])

    def test_input_format_year_does_not_change_assessed_target_version(self):
        manifest, results = fixture()
        manifest["documents"][0]["qualification"]["source_scope"]["original_format_year"] = "2018"
        self.assertTrue(evaluate(manifest, results)["accepted"])

    def test_unknown_scope_or_version_is_not_completed_qualification(self):
        for value in ("unknown", " pending", "unspecified", "n/a", "未知", "待确认", "未核实"):
            with self.subTest(value=value):
                manifest, results = fixture()
                manifest["documents"][0]["qualification"]["template_scope"]["version"] = value
                self.assertFalse(evaluate(manifest, results)["accepted"])

    @unittest.skipUnless(importlib.util.find_spec("pypdf"), "pypdf unavailable")
    def test_cli_invalid_physical_human_label_suppresses_confidence_interval(self):
        """Synthetic files exercise the real CLI, not actual human annotation."""
        from pypdf import PdfWriter

        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            manifest, results = fixture()
            doc, result = manifest["documents"][0], results["documents"][0]
            for prefix, record in (("source", doc), ("template", doc), ("output", result)):
                path = root / (prefix + ".bin")
                path.write_bytes(prefix.encode())
                record[prefix + "_path"] = path.name
                record[prefix + "_sha256"] = hashlib.sha256(path.read_bytes()).hexdigest()
            result.update(source_sha256=doc["source_sha256"], template_sha256=doc["template_sha256"],
                          render_source_sha256=result["output_sha256"])
            label = label_fixture(doc)
            label["qualification"]["template_scope"]["version"] = "unreviewed-target-version"
            label_path = root / "labels.json"
            label_path.write_text(json.dumps(label), encoding="utf-8")
            doc.update(label_path=label_path.name, label_sha256=hashlib.sha256(label_path.read_bytes()).hexdigest())
            pdf_path = root / "rendered.pdf"
            writer = PdfWriter()
            for _ in range(2):
                writer.add_blank_page(width=100, height=200)
            writer.write(pdf_path)
            result.update(pdf_path=pdf_path.name, pdf_sha256=hashlib.sha256(pdf_path.read_bytes()).hexdigest())
            for page in result["pages"]:
                path = root / f"page-{page['number']}.png"
                path.write_bytes(b"synthetic hash-binding fixture")
                page.update(image=path.name, evidence_sha256=hashlib.sha256(path.read_bytes()).hexdigest())
            manifest_path, results_path, report_path = (root / name for name in ("manifest.json", "results.json", "report.json"))
            manifest_path.write_text(json.dumps(manifest), encoding="utf-8")
            results_path.write_text(json.dumps(results), encoding="utf-8")
            run = subprocess.run([sys.executable, str(Path(__file__).with_name("acceptance_gate.py")),
                str(manifest_path), str(results_path), "--expected-manifest-sha256",
                hashlib.sha256(manifest_path.read_bytes()).hexdigest(), "--output", str(report_path)],
                capture_output=True, text=True, encoding="utf-8", timeout=20)
            self.assertEqual(run.returncode, 1, run.stderr)
            report = json.loads(report_path.read_text(encoding="utf-8"))
            self.assertIn("one:independent_label_evidence_invalid", report["artifact_errors"])
            self.assertIsNone(report["production_accuracy"])
            self.assertIsNone(report["documents"]["wilson95"])
            self.assertIsNone(report["detection"])
            self.assertIsNone(report["chapter_edges"])

    def test_mismatched_or_development_corpus_cannot_authorize_production_claim(self):
        mutations = {
            "different_school": lambda q: q["template_scope"].update(institution="other-school"),
            "different_degree": lambda q: q["template_scope"].update(degree="master"),
            "different_programme": lambda q: q["template_scope"].update(programme="law"),
            "missing_target_version": lambda q: q["template_scope"].pop("version"),
            "development_reuse": lambda q: q.update(used_for_development=True),
            "development_role": lambda q: q.update(sampling_role="development_reference"),
            "template_selftest": lambda q: q.update(student_paper=False),
        }
        for name, mutate in mutations.items():
            with self.subTest(case=name):
                manifest, results = fixture()
                mutate(manifest["documents"][0]["qualification"])
                report = evaluate(manifest, results)
                self.assertFalse(report["accepted"])
                self.assertIsNone(report["production_accuracy"])
                self.assertIsNone(report["documents"]["wilson95"])

    def test_complete_controlled_example(self):
        self.assertTrue(evaluate(*fixture())["accepted"])

    def test_configured_document_target_is_not_silently_ignored(self):
        manifest, results = controlled_corpus(100, failed_documents=4)
        legacy = evaluate(manifest, results)
        self.assertTrue(legacy["accepted"])
        manifest["min_document_pass_rate"] = .99
        report = evaluate(manifest, results)
        self.assertEqual(report["documents"]["rate"], .96)
        self.assertEqual(report["mandatory_atoms"]["rate"], .998)
        self.assertFalse(report["accepted"])
        self.assertEqual(report["thresholds"]["min_document_pass_rate"], .99)

    def test_document_target_accepts_exactly_99_and_full_controlled_results(self):
        for failed_documents in (0, 1):
            with self.subTest(failed_documents=failed_documents):
                manifest, results = controlled_corpus(100, failed_documents)
                manifest["min_document_pass_rate"] = .99
                self.assertTrue(evaluate(manifest, results)["accepted"])

    def test_invalid_or_lowered_document_target_is_rejected(self):
        for target in (True, False, "0.99", None, float("nan"), float("inf"), .9499, 1.001, []):
            with self.subTest(target=target):
                manifest, results = fixture()
                manifest["min_document_pass_rate"] = target
                with self.assertRaises(ValueError):
                    evaluate(manifest, results)

    def test_optional_wilson_lower_bound_uses_configured_document_target(self):
        manifest, results = controlled_corpus(300, failed_documents=7)
        manifest["require_wilson_lower_95"] = True
        legacy = evaluate(manifest, results)
        self.assertTrue(legacy["accepted"])
        self.assertEqual(legacy["thresholds"]["min_wilson_lower_bound"], .95)
        for count, accepted in ((100, False), (380, False), (381, True)):
            with self.subTest(document_count=count):
                manifest, results = controlled_corpus(count)
                manifest.update(min_document_pass_rate=.99, require_wilson_lower_95=True)
                report = evaluate(manifest, results)
                self.assertEqual(report["documents"]["rate"], 1)
                self.assertEqual(report["accepted"], accepted)
                self.assertEqual(report["thresholds"]["min_wilson_lower_bound"], .99)

    def test_missing_evidence_fails_closed(self):
        for key in ["atoms", "pages", "review_items", "content_preserved", "chapter_edges", "template_sha256"]:
            with self.subTest(key=key):
                manifest, results = fixture()
                del results["documents"][0][key]
                report = evaluate(manifest, results)
                self.assertFalse(report["accepted"])
                self.assertEqual(report["documents"]["passed"], 0)

    def test_unlabeled_is_not_a_perfect_score(self):
        manifest, results = fixture()
        manifest["documents"][0]["label_status"] = "pending"
        report = evaluate(manifest, results)
        self.assertIsNone(report["detection"])
        self.assertIsNone(report["production_accuracy"])
        self.assertFalse(report["accepted"])

    def test_repeated_source_not_independent(self):
        manifest, results = fixture()
        duplicate = copy.deepcopy(manifest["documents"][0])
        duplicate["id"] = "different-template"
        manifest["documents"].append(duplicate)
        with self.assertRaises(ValueError):
            evaluate(manifest, results)

    def test_missing_run_stays_in_denominator(self):
        manifest, _ = fixture()
        report = evaluate(manifest, dict(documents=[]))
        self.assertEqual(report["documents"]["total"], 1)
        self.assertEqual(report["mandatory_atoms"]["total"], 1)
        self.assertFalse(report["accepted"])

    def test_expected_deferral_cannot_replace_verified_format_evidence(self):
        for reason in ("mixed_body_emphasis_preserve_original",
                       "mixed_body_formatting_preserve_original",
                       "unresolved_body_style_preserve_original"):
            with self.subTest(reason=reason):
                manifest, results = fixture()
                atom = results["documents"][0]["atoms"][0]
                atom.update(status="deferred_to_human", reason=reason)
                report = evaluate(manifest, results)
                self.assertEqual(report["mandatory_atoms"], dict(passed=0, total=1, rate=0))
                self.assertEqual(report["documents"]["passed"], 0)
                self.assertFalse(report["accepted"])

    def test_verified_atoms_do_not_hide_pending_review(self):
        manifest, results = fixture()
        results["documents"][0]["review_items"] = [dict(status="deferred_to_human",
            reason="mixed_body_emphasis_preserve_original")]
        report = evaluate(manifest, results)
        self.assertEqual(report["mandatory_atoms"]["passed"], 1)
        self.assertEqual(report["documents"]["passed"], 0)
        self.assertFalse(report["accepted"])

    def test_quota_shortfall_blocks_claim(self):
        manifest, results = fixture()
        manifest["quotas"]["institutions"] = 3
        report = evaluate(manifest, results)
        self.assertIsNone(report["production_accuracy"])
        self.assertFalse(report["accepted"])

    def test_precision_recall_denominators(self):
        self.assertEqual(prf({"a", "b"}, {"a", "c"}), dict(tp=1, fp=1, fn=1, precision=.5, recall=.5, f1=.5))
        self.assertIsNone(prf(set(), set())["f1"])

    def test_missing_physical_evidence_rejects_declared_pass(self):
        with tempfile.TemporaryDirectory() as directory:
            manifest, results = fixture()
            errors = verify_artifacts(manifest, results, Path(directory), Path(directory))
            self.assertTrue(errors)

    def test_other_bytes_of_same_thesis_are_not_independent(self):
        manifest, results = fixture()
        duplicate = copy.deepcopy(manifest["documents"][0])
        duplicate.update(id="variant", source_sha256="different-bytes")
        manifest["documents"].append(duplicate)
        with self.assertRaises(ValueError):
            evaluate(manifest, results)

    def test_exactly_99_percent_atoms_does_not_pass(self):
        manifest, results = fixture()
        manifest["documents"][0]["atoms"] = [dict(id=str(i), mandatory=True, expected=1) for i in range(100)]
        results["documents"][0]["atoms"] = [dict(id=str(i), status="verified", value=1) for i in range(99)]
        report = evaluate(manifest, results)
        self.assertEqual(report["mandatory_atoms"]["rate"], .99)
        self.assertFalse(report["accepted"])

    @unittest.skipUnless(importlib.util.find_spec("pypdf"), "pypdf fallback unavailable")
    def test_pdf_page_count_fallback_checks_real_file_and_rejects_corruption(self):
        from pypdf import PdfWriter

        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            manifest, results = fixture()
            doc, result = manifest["documents"][0], results["documents"][0]
            for prefix, record in (("source", doc), ("template", doc), ("label", doc),
                                   ("output", result)):
                path = root / (prefix + ".bin")
                path.write_bytes(prefix.encode())
                record[prefix + "_path"] = path.name
                record[prefix + "_sha256"] = hashlib.sha256(path.read_bytes()).hexdigest()
            result["render_source_sha256"] = result["output_sha256"]
            label_path = root / doc["label_path"]
            label_path.write_text(json.dumps(label_fixture(doc)), encoding="utf-8")
            doc["label_sha256"] = hashlib.sha256(label_path.read_bytes()).hexdigest()
            result["pages"] = []
            pdf_path = root / "two-pages.pdf"
            writer = PdfWriter()
            for _ in range(2):
                writer.add_blank_page(width=100, height=200)
            writer.write(pdf_path)
            result["pdf_path"] = pdf_path.name
            result["pdf_sha256"] = hashlib.sha256(pdf_path.read_bytes()).hexdigest()
            with patch.dict(sys.modules, {"fitz": None}):
                self.assertEqual(verify_artifacts(manifest, results, root, root), [])
                result["rendered_page_count"] = 1
                errors = verify_artifacts(manifest, results, root, root)
                self.assertIn("one:pdf_page_count:ValueError", errors)
                pdf_path.write_bytes(b"not a PDF")
                result["pdf_sha256"] = hashlib.sha256(pdf_path.read_bytes()).hexdigest()
                errors = verify_artifacts(manifest, results, root, root)
                self.assertIn("one:pdf_page_count:ValueError", errors)


if __name__ == "__main__":
    unittest.main()
