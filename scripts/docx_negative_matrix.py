"""Apply explicit, frozen single-fault plans to DOCX copies, plus boundary inventory.

No location guessing: each case must match exactly one element and its old value.
Expected repairs come from the plan's cited rule, never from the system output.
"""
import argparse
import copy
import hashlib
import json
from pathlib import Path
from zipfile import ZipFile
from lxml import etree

NS = {"w": "http://schemas.openxmlformats.org/wordprocessingml/2006/main",
      "m": "http://schemas.openxmlformats.org/officeDocument/2006/math",
      "w14": "http://schemas.microsoft.com/office/word/2010/wordml"}
CATEGORIES = {"font", "size", "indent", "heading_identity", "references", "caption", "header_footer", "english_toc", "note_binding", "revision_content", "table_content"}


def parse(raw):
    return etree.fromstring(raw, etree.XMLParser(resolve_entities=False, no_network=True))


def digest(raw):
    return hashlib.sha256(raw).hexdigest()


def inventory(path):
    with ZipFile(path) as package:
        root = parse(package.read("word/document.xml"))
        counts = {"multi_column": "//w:cols[number(@w:num)>1 or count(w:col)>1]",
                  "omml": "//m:oMath", "complex_table": "//w:tbl[.//w:gridSpan or .//w:vMerge or .//w:hMerge]",
                  "footnotes": "//w:footnoteReference", "endnotes": "//w:endnoteReference",
                  "revisions": "//w:ins|//w:del|//w:moveFrom|//w:moveTo", "comments": "//w:commentReference",
                  "cross_references": "//w:instrText[contains(.,'REF ')]|//w:fldSimple[contains(@w:instr,'REF ')]"}
        return {key: len(root.xpath(xpath, namespaces=NS)) for key, xpath in counts.items()}


def generate(source, plan, output):
    source, output = Path(source).resolve(), Path(output).resolve()
    raw_source = source.read_bytes()
    if digest(raw_source) != plan["source_sha256"]:
        raise ValueError("source SHA mismatch")
    if output.exists():
        raise ValueError("output directory already exists; preserve previous run")
    cases = plan["cases"]
    ids = [x["id"] for x in cases]
    if not cases or len(set(ids)) != len(ids):
        raise ValueError("empty matrix or duplicate case IDs")
    prepared = []
    with ZipFile(source) as package:
        for case in cases:
            if case["category"] not in CATEGORIES or not case.get("rule_source") or "expected" not in case:
                raise ValueError("each case needs category, rule_source and explicit expected value")
            # Case IDs become filenames, so permit no path components.
            if not case["id"] or any(c not in "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-" for c in case["id"]):
                raise ValueError("invalid case ID")
            root = parse(package.read(case["part"]))
            nodes = root.xpath(case["xpath"], namespaces=NS)
            if len(nodes) != 1 or not isinstance(nodes[0], etree._Element):
                raise ValueError(f"{case['id']}: location is missing or ambiguous")
            node = nodes[0]
            op = case["operation"]
            if op == "attribute":
                prefix, local = case["attribute"].split(":")
                name = "{" + NS[prefix] + "}" + local
                before = node.get(name)
                if before != case["before"] or before == case["wrong"]:
                    raise ValueError("attribute precondition mismatch or no-op")
                node.set(name, case["wrong"])
            elif op == "text":
                before = node.text
                if before != case["before"] or before == case["wrong"]:
                    raise ValueError("text precondition mismatch or no-op")
                node.text = case["wrong"]
            else:
                raise ValueError("supported operations: attribute, text")
            prepared.append((case, etree.tostring(root, xml_declaration=True, encoding="UTF-8")))
        # Validate all preconditions before writing any files.
        output.mkdir(parents=True)
        records = []
        for case, modified in prepared:
            dest = output / (case["id"] + ".docx")
            with ZipFile(dest, "w") as result:
                for info in package.infolist():
                    result.writestr(copy.copy(info), modified if info.filename == case["part"] else package.read(info.filename))
            records.append(dict(case, mutated=str(dest), mutated_sha256=digest(dest.read_bytes())))
    report = dict(source=str(source), source_sha256=digest(raw_source),
                  scope="controlled_fault_matrix_not_independent_theses",
                  production_acceptance_eligible=False, boundary_inventory=inventory(source), cases=records,
                  missing_categories=sorted(CATEGORIES - {x["category"] for x in cases}))
    (output / "manifest.json").write_text(json.dumps(report, ensure_ascii=False, indent=2), encoding="utf-8")
    return report


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("source", type=Path)
    parser.add_argument("--plan", type=Path)
    parser.add_argument("--output", type=Path)
    args = parser.parse_args()
    if args.plan:
        if not args.output:
            parser.error("--plan requires --output")
        result = generate(args.source, json.loads(args.plan.read_text(encoding="utf-8")), args.output)
    else:
        result = inventory(args.source)
    print(json.dumps(result, ensure_ascii=False, indent=2))
