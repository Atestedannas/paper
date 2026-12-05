"""Summarize saved current-run evidence; never infer accuracy or clear reviews."""
import argparse
from collections import Counter
import csv
import hashlib
import json
from pathlib import Path


def ranked(counts, denominator):
    total = 0
    rows = []
    for reason, count in sorted(counts.items(), key=lambda item: (-item[1], item[0])):
        total += count
        rows.append(dict(reason=reason, count=count, denominator=denominator,
                         percent=100 * count / denominator if denominator else None,
                         cumulative_percent=100 * total / denominator if denominator else None))
    return rows


def summarize(report):
    plan = report["plan"]
    identities = [item["nodeId"] for item in plan]
    if len(set(identities)) != len(identities):
        raise ValueError("duplicate plan node IDs; cannot count nodes independently")
    profiles = report.get("template_profile", {}).get("styles", {})
    issues = report.get("format_issues") or []
    ambiguous = {x["nodeId"] for x in issues if x.get("property") == "targetNode"}
    details, property_rows, candidate_sets = [], [], {}
    for item in plan:
        flow_review = bool((item.get("flow") or {}).get("reviewRequired"))
        properties = sorted(set(item.get("reviewProperties") or []))
        if item.get("apply") and not properties and not flow_review and item["nodeId"] not in ambiguous:
            continue
        reason = item.get("reason", "")
        rule = profiles.get(item.get("ruleKey", ""), {})
        evidence = rule.get("property_evidence") or {}
        categories = set()
        if "missing_or_ambiguous" in reason:
            categories.add("context_not_unique")
        elif reason == "protected_template_or_frontmatter_preserve_original":
            categories.add("protected_preserve")
        elif reason.startswith("mixed_"):
            categories.add("mixed_format_preserve")
        elif "unknown" in reason or "uncertain_role" in reason:
            categories.add("unknown_semantics")
        elif "no_role_rule" in reason or "template_rule_missing" in reason:
            categories.add("missing_template_rule")
        elif "conflict" in reason:
            categories.add("template_property_conflict")
        for name in properties:
            prop = evidence.get(name, {})
            category = "template_property_conflict" if prop.get("state") in {"conflict", "conflicting_samples", "mixed"} else "unresolved_property"
            categories.add(category)
            candidate_ref = item.get("ruleKey", item["role"]) + ":" + name
            if candidate_ref not in candidate_sets:
                candidates = []
                for source in rule.get("sources") or []:
                    candidate = (source.get("property_evidence") or {}).get(name, {})
                    if candidate:
                        candidates.append(dict(value=candidate.get("value"), state=candidate.get("state"),
                                               source=candidate.get("source"), part=source.get("part"),
                                               paragraph_index=source.get("paragraph_index"), text=source.get("text")))
                candidate_sets[candidate_ref] = candidates
            property_rows.append(dict(node_id=item["nodeId"], role=item["role"], property=name,
                                      category=category, state=prop.get("state", "not_recorded"),
                                      source=prop.get("source", "not_recorded"), candidate_ref=candidate_ref))
        if item["nodeId"] in ambiguous:
            categories.add("context_not_unique")
        if flow_review:
            categories.add("unresolved_section_flow")
        if not categories:
            categories.add("unclassified_evidence_required")
        # Exclusive Pareto attribution, with full overlapping causes retained.
        priority = ["context_not_unique", "protected_preserve", "mixed_format_preserve",
                    "unknown_semantics", "template_property_conflict", "missing_template_rule",
                    "unresolved_property", "unresolved_section_flow", "unclassified_evidence_required"]
        primary = next(x for x in priority if x in categories)
        disposition = "protected_by_existing_contract" if primary == "protected_preserve" else "requires_evidence_review"
        details.append(dict(node_id=item["nodeId"], role=item["role"], original_reason=reason,
                            primary=primary, causes=sorted(categories), disposition=disposition,
                            properties=properties))
    count = len(details)
    primary = ranked(Counter(x["primary"] for x in details), count)
    return dict(source=report.get("source"), template=report.get("template"),
                planned_nodes=len(plan), review_nodes=count, reported_review_nodes=report.get("review_nodes"),
                identity_issue_nodes=len(ambiguous),
                unplanned_issue_nodes=sorted(ambiguous - set(identities)),
                primary_pareto=primary, top_three=primary[:3],
                overlapping_node_causes=dict(Counter(c for x in details for c in x["causes"])),
                property_pareto=ranked(Counter(x["category"] for x in property_rows), len(property_rows)),
                property_instances=len(property_rows), nodes=details, properties=property_rows,
                candidate_sets=candidate_sets,
                production_accuracy_claim=False,
                note="Primary causes are exclusive diagnostic attribution, not adjudicated root causes. Overlapping node causes do not sum to 100%. Property denominator is reviewed node-property pairs, not all mandatory atoms. Mixed preservation and conflicts require adjudication; neither is automatically a code defect.")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("reports", nargs="+", type=Path)
    parser.add_argument("--output", required=True, type=Path)
    args = parser.parse_args()
    results = []
    for path in args.reports:
        raw = path.read_bytes()
        item = summarize(json.loads(raw))
        item.update(report_path=str(path.resolve()), report_sha256=hashlib.sha256(raw).hexdigest())
        results.append(item)
    args.output.mkdir(parents=True, exist_ok=True)
    (args.output / "pareto.json").write_text(json.dumps(results, ensure_ascii=False, indent=2), encoding="utf-8")
    with (args.output / "review-nodes.csv").open("w", encoding="utf-8-sig", newline="") as stream:
        writer = csv.writer(stream)
        writer.writerow(["report", "node_id", "role", "primary", "all_causes", "reason", "disposition", "review_properties"])
        for report in results:
            for row in report["nodes"]:
                writer.writerow([report["report_path"], row["node_id"], row["role"], row["primary"], ";".join(row["causes"]), row["original_reason"], row["disposition"], ";".join(row["properties"])])
    with (args.output / "review-properties.csv").open("w", encoding="utf-8-sig", newline="") as stream:
        writer = csv.writer(stream)
        writer.writerow(["report", "node_id", "role", "property", "category", "state", "source", "candidate_ref_in_pareto_json"])
        for report in results:
            for row in report["properties"]:
                writer.writerow([report["report_path"], row["node_id"], row["role"], row["property"], row["category"], row["state"], row["source"], row["candidate_ref"]])


if __name__ == "__main__":
    main()
