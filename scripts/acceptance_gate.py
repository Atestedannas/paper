"""Score a frozen independently annotated corpus; missing evidence never passes.

Manifest and results are separate JSON files. Freeze the manifest SHA before
running the system. This validates evidence declarations, not reviewer expertise.
"""
import argparse
from collections import Counter
import hashlib
import json
from pathlib import Path
from accuracy_confidence import wilson


def prf(gold, predicted):
    tp, fp, fn = len(gold & predicted), len(predicted - gold), len(gold - predicted)
    return dict(tp=tp, fp=fp, fn=fn,
                precision=tp / (tp + fp) if tp + fp else None,
                recall=tp / (tp + fn) if tp + fn else None,
                f1=2 * tp / (2 * tp + fp + fn) if 2 * tp + fp + fn else None)


def unique(items, key):
    result = {}
    for item in items:
        identity = item[key]
        if not identity or identity in result:
            raise ValueError(f"empty or duplicate {key}: {identity}")
        result[identity] = item
    return result


def same_json_value(expected, actual):
    """JSON booleans are not numeric zero/one; reject non-JSON values as well."""
    try:
        return (json.dumps(expected, sort_keys=True, allow_nan=False)
                == json.dumps(actual, sort_keys=True, allow_nan=False))
    except (TypeError, ValueError):
        return False


def known_scope_value(value):
    return (isinstance(value, str) and bool(value.strip()) and value == value.strip()
            and value.casefold() not in {"unknown", "pending", "unspecified", "n/a", "未知", "待确认", "未核实"})


def corpus_qualification_reasons(doc):
    """Check reviewed target applicability, not the input's original format year."""
    qualification = doc.get("qualification")
    if not isinstance(qualification, dict) or qualification.get("schema_version") != "independent-corpus-qualification-v1":
        return ["corpus_qualification_missing_or_unsupported"]
    source, template = qualification.get("source_scope"), qualification.get("template_scope")
    if not isinstance(source, dict) or not isinstance(template, dict):
        return ["corpus_scope_missing"]
    reasons = []
    for key in ("institution", "degree", "programme"):
        values = (source.get(key), template.get(key))
        if any(not known_scope_value(value) for value in values):
            reasons.append("corpus_scope_missing:" + key)
        elif values[0] != values[1] or (key == "institution" and values[0] != doc.get("institution")):
            reasons.append("corpus_scope_mismatch:" + key)
    version = template.get("version")
    if not known_scope_value(version):
        reasons.append("target_template_version_missing")
    if qualification.get("sampling_role") != "independent_holdout" or qualification.get("used_for_development") is not False:
        reasons.append("independent_holdout_not_established")
    if (qualification.get("student_paper") is not True or doc.get("native_docx") is not True
            or doc.get("language") != "zh" or doc.get("source_sha256") == doc.get("template_sha256")):
        reasons.append("native_chinese_student_source_not_established")
    return reasons


def evaluate(manifest, results):
    document_target = manifest.get("min_document_pass_rate", .95)
    if type(document_target) not in (int, float) or not .95 <= document_target <= 1:
        raise ValueError("min_document_pass_rate must be a finite number between .95 and 1")
    # Keep the legacy flag and default; a stricter frozen target also governs its lower bound.
    wilson_target = document_target if manifest.get("require_wilson_lower_95") else None
    documents = unique(manifest["documents"], "id")
    unique(list(documents.values()), "thesis_id")
    unique(list(documents.values()), "source_sha256")
    observed = unique(results["documents"], "id")
    if set(observed) - set(documents):
        raise ValueError("results contain documents outside frozen corpus")
    blockers, failures, per_school = [], [], {}
    schools, boundaries = Counter(), Counter()
    atoms_ok = atoms_total = docs_ok = protected_total = protected_failed = 0
    detection_gold, detection_pred, tree_gold, tree_pred = set(), set(), set(), set()
    labels_complete = qualification_complete = True
    qualified_documents = 0
    for identity, doc in documents.items():
        school = doc.get("institution", "unknown")
        result = observed.get(identity, {})
        qualification_reasons = corpus_qualification_reasons(doc)
        qualified = not qualification_reasons
        qualification_complete = qualification_complete and qualified
        qualified_documents += qualified
        # Variants of a thesis remain one sampling unit. Only one result per
        # original is accepted here; cross-template runs belong in a separate report.
        native = doc.get("language") == "zh" and doc.get("native_docx") is True
        if native and qualified:
            schools[school] += 1
            boundaries.update(set(doc.get("boundaries", [])))
        labeled = (doc.get("label_status") == "adjudicated"
                   and len(set(doc.get("reviewers", [])) - {""}) >= 2
                   and bool(doc.get("label_sha256"))
                   and doc.get("annotation_complete") is True)
        labels_complete = labels_complete and labeled
        reasons = list(qualification_reasons)
        if not labeled:
            reasons.append("independent_labels_incomplete")
        provenance = (bool(doc.get("template_sha256")) and result.get("source_sha256") == doc["source_sha256"]
                      and result.get("template_sha256") == doc["template_sha256"])
        if not provenance:
            reasons.append("source_or_template_mismatch")
        expected = unique(doc.get("atoms", []), "id")
        actual = unique(result.get("atoms", []), "id")
        mandatory = {key: atom for key, atom in expected.items() if atom.get("mandatory") is True}
        if not mandatory:
            reasons.append("mandatory_atoms_missing")
        for key, atom in mandatory.items():
            passed = (qualified and labeled and provenance and "expected" in atom and key in actual
                      and actual[key].get("status") == "verified"
                      and "value" in actual[key] and same_json_value(atom["expected"], actual[key]["value"]))
            atoms_ok += passed
            atoms_total += 1
            if not passed:
                reasons.append("atom:" + key)
        for key, atom in expected.items():
            if atom.get("protected"):
                protected_total += 1
                if key not in actual or "expected" not in atom or "value" not in actual[key] or not same_json_value(atom["expected"], actual[key]["value"]) or actual[key].get("status") != "verified":
                    protected_failed += 1
                    reasons.append("protected_atom:" + key)
        if result.get("content_preserved") is not True or result.get("structure_preserved") is not True:
            reasons.append("content_or_structure_unverified")
        if result.get("review_items") != []:
            reasons.append("review_pending_or_unreported")
        pages = unique(result.get("pages", []), "number")
        count = result.get("rendered_page_count")
        if (type(count) is not int or count < 1 or set(pages) != set(range(1, count + 1))
                or any(p.get("status") != "verified" or not p.get("evidence_sha256") for p in pages.values())):
            reasons.append("page_evidence_incomplete")
        if manifest.get("require_third_party"):
            third_party = result.get("third_party", {})
            if third_party.get("status") != "passed" or not third_party.get("report_sha256") or third_party.get("template_sha256") != doc.get("template_sha256") or not third_party.get("output_sha256") or third_party.get("output_sha256") != result.get("output_sha256"):
                reasons.append("third_party_missing_or_failed")
        for field, gold, pred in (("detections", detection_gold, detection_pred), ("chapter_edges", tree_gold, tree_pred)):
            if field not in doc or field not in result:
                labels_complete = False
                reasons.append("missing:" + field)
            elif field == "chapter_edges" and set(doc[field]) != set(result[field]):
                reasons.append("chapter_tree_mismatch")
            # Each label is a stable location/category or parent/child/level key.
            gold.update((identity, x) for x in doc.get(field, []))
            pred.update((identity, x) for x in result.get(field, []))
        passed = not reasons
        docs_ok += passed
        school_result = per_school.setdefault(school, dict(passed=0, total=0))
        school_result["passed"] += passed
        school_result["total"] += 1
        if reasons:
            failures.append(dict(id=identity, reasons=reasons))
    quotas = manifest["quotas"]
    if len(documents) < quotas["documents"]:
        blockers.append("document_quota")
    qualified_schools = sum(n >= quotas["chinese_native_per_institution"] for n in schools.values())
    if qualified_schools < quotas["institutions"]:
        blockers.append("institution_chinese_native_quota")
    for key, minimum in quotas["boundaries"].items():
        if boundaries[key] < minimum:
            blockers.append("boundary_quota:" + key)
    if not labels_complete:
        blockers.append("independent_labels_or_observations_incomplete")
    if not qualification_complete:
        blockers.append("corpus_qualification_incomplete")
    total = len(documents)
    rate = docs_ok / total if total else None
    atom_rate = atoms_ok / atoms_total if atoms_total else None
    interval = wilson(docs_ok, total) if total else None
    passed = (not blockers and rate is not None and rate >= document_target
              and atom_rate is not None and atom_rate > .99)
    if wilson_target is not None:
        passed = passed and interval is not None and interval[0] >= wilson_target
    return dict(accepted=passed, blockers=blockers, failures=failures,
                thresholds=dict(min_document_pass_rate=document_target,
                                mandatory_atom_pass_rate_exclusive=.99,
                                wilson_confidence=.95, min_wilson_lower_bound=wilson_target),
                documents=dict(passed=docs_ok, total=total, rate=rate,
                               wilson95=interval if labels_complete and qualification_complete else None),
                mandatory_atoms=dict(passed=atoms_ok, total=atoms_total, rate=atom_rate),
                detection=prf(detection_gold, detection_pred) if labels_complete and qualification_complete else None,
                chapter_edges=prf(tree_gold, tree_pred) if labels_complete and qualification_complete else None,
                protected_atoms=dict(total=protected_total, failed_or_unverified=protected_failed,
                                     failure_rate=protected_failed / protected_total if labels_complete and qualification_complete and protected_total else None),
                corpus_qualification=dict(qualified=qualified_documents, total=total),
                per_institution=per_school, native_chinese_counts=dict(schools),
                boundary_counts=dict(boundaries), production_accuracy=rate if not blockers else None)


def verify_artifacts(manifest, results, manifest_dir, results_dir):
    """Check actual bytes; a declared pass without bound artifacts is insufficient."""
    errors = []

    def check(base, record, path_key, sha_key, identity):
        try:
            expected = record[sha_key]
            path = base / record[path_key]
            if hashlib.sha256(path.read_bytes()).hexdigest() != expected:
                raise ValueError("SHA mismatch")
        except (KeyError, OSError, TypeError, ValueError) as error:
            errors.append(f"{identity}:{path_key}:{type(error).__name__}")

    for doc in manifest["documents"]:
        for prefix in ("source", "template", "label"):
            check(manifest_dir, doc, prefix + "_path", prefix + "_sha256", doc["id"])
        try:
            label = json.loads((manifest_dir / doc["label_path"]).read_text(encoding="utf-8-sig"))
            if not complete_label_evidence(doc, label):
                raise ValueError("incomplete or inconsistent human annotations")
        except (KeyError, OSError, TypeError, ValueError):
            errors.append(doc["id"] + ":independent_label_evidence_invalid")
    for result in results["documents"]:
        for prefix in ("output", "pdf"):
            check(results_dir, result, prefix + "_path", prefix + "_sha256", result["id"])
        if result.get("render_source_sha256") != result.get("output_sha256"):
            errors.append(result["id"] + ":render_source_mismatch")
        try:
            pdf_path = results_dir / result["pdf_path"]
            if not pdf_path.is_file():
                raise ValueError("missing PDF")
            try:
                import fitz
            except ImportError:
                from pypdf import PdfReader
                from pypdf.errors import DependencyError, PyPdfError
                try:
                    with pdf_path.open("rb") as stream:
                        page_count = len(PdfReader(stream).pages)
                except (DependencyError, PyPdfError) as error:
                    raise ValueError("cannot read actual PDF page count") from error
            else:
                with fitz.open(pdf_path) as pdf:
                    page_count = len(pdf)
            if page_count != result.get("rendered_page_count"):
                raise ValueError("actual PDF page count differs from reported count")
        except (KeyError, ImportError, OSError, ValueError, RuntimeError) as error:
            errors.append(f"{result['id']}:pdf_page_count:{type(error).__name__}")
        for page in result.get("pages", []):
            check(results_dir, page, "image", "evidence_sha256", f"{result['id']}:page:{page['number']}")
        if manifest.get("require_third_party"):
            check(results_dir, result.get("third_party", {}), "report_path", "report_sha256", result["id"])
    return errors


def complete_label_evidence(doc, label):
    """Validate recorded coverage and bindings, not the authenticity of a reviewer."""
    if not isinstance(label, dict) or label.get("schema_version") != "independent-format-label-v1":
        return False
    if corpus_qualification_reasons(doc) or not same_json_value(doc.get("qualification"), label.get("qualification")):
        return False
    for field in ("id", "source_sha256", "template_sha256", "label_status", "annotation_complete"):
        if field not in label or label[field] != doc.get(field):
            return False
    if label["label_status"] != "adjudicated" or label["annotation_complete"] is not True:
        return False
    reviewers = label.get("reviewers")
    if (not isinstance(reviewers, list) or len(reviewers) < 2
            or any(not isinstance(name, str) or not name.strip() or name != name.strip() for name in reviewers)
            or len(set(reviewers)) != len(reviewers) or set(reviewers) != set(doc.get("reviewers", []))):
        return False
    try:
        atoms = unique(label["atoms"], "id")
        if not atoms or not same_json_value(atoms, unique(doc["atoms"], "id")):
            return False
        coverage = {"atom_ids": set(atoms)}
        for field in ("detections", "chapter_edges"):
            entries = label[field]
            if (not isinstance(entries, list) or any(not isinstance(value, str) or not value for value in entries)
                    or len(set(entries)) != len(entries) or set(entries) != set(doc[field])):
                return False
            coverage[field] = set(entries)
        records = unique(label["review_records"], "reviewer")
        if set(records) != set(reviewers):
            return False
        for record in records.values():
            if record.get("status") != "complete" or record.get("qualification_checked") is not True:
                return False
            for field, expected in coverage.items():
                values = record.get(field)
                if (not isinstance(values, list) or any(not isinstance(value, str) for value in values)
                        or len(set(values)) != len(values) or set(values) != expected):
                    return False
    except (KeyError, TypeError, ValueError):
        return False
    return True


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("manifest", type=Path)
    parser.add_argument("results", type=Path)
    parser.add_argument("--expected-manifest-sha256", required=True)
    parser.add_argument("--output", type=Path, required=True)
    args = parser.parse_args()
    raw = args.manifest.read_bytes()
    if hashlib.sha256(raw).hexdigest() != args.expected_manifest_sha256:
        raise SystemExit("Frozen manifest SHA mismatch; refusing changed denominator/labels")
    manifest = json.loads(raw)
    results = json.loads(args.results.read_text(encoding="utf-8"))
    report = evaluate(manifest, results)
    artifact_errors = verify_artifacts(manifest, results, args.manifest.parent, args.results.parent)
    report["artifact_errors"] = artifact_errors
    if artifact_errors:
        report["accepted"] = False
        report["production_accuracy"] = None
        report["documents"]["wilson95"] = None
        report["detection"] = report["chapter_edges"] = None
        report["protected_atoms"]["failure_rate"] = None
        report["blockers"].append("artifact_provenance_invalid")
    report["manifest_sha256"] = args.expected_manifest_sha256
    args.output.write_text(json.dumps(report, ensure_ascii=False, indent=2), encoding="utf-8")
    raise SystemExit(0 if report["accepted"] else 1)
