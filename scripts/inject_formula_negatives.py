"""Create formula-damage probes from a public DOCX, never alter the original.

These are differential content-preservation labels, not whole-document format
ground truth or additional independent theses. Requires the existing lxml.
"""
import argparse
import copy
import hashlib
import json
from pathlib import Path
from zipfile import ZipFile
from lxml import etree

M = "http://schemas.openxmlformats.org/officeDocument/2006/math"
NS = {"m": M}


def generate(source, output):
    source, output = Path(source).resolve(), Path(output).resolve()
    if output.exists():
        raise ValueError("Output directory must be new, to preserve earlier evidence")
    with ZipFile(source) as package:
        raw = package.read("word/document.xml")
        parser = etree.XMLParser(resolve_entities=False, no_network=True)
        root = etree.fromstring(raw, parser)
        targets = root.xpath("//m:oMath//m:t[string-length(text()) > 0]", namespaces=NS)
        if not targets:
            raise ValueError("No native OMML formula text; sample remains unsupported")
        target = targets[0]
        location = root.getroottree().getpath(target)
        original = target.text
        output.mkdir(parents=True)
        cases = []
        for kind in ("formula_text", "formula_structure"):
            tree = etree.fromstring(raw, parser)
            node = tree.xpath(location, namespaces=tree.nsmap)[0]
            if kind == "formula_text":
                node.text = original + "+1"
                wrong = node.text
            else:
                # Keep all visible text and oMath count; alter mathematical structure.
                run = node.getparent()
                wrapper = etree.Element(f"{{{M}}}den")
                run.getparent().replace(run, wrapper)
                wrapper.append(run)
                wrong = "inserted m:den container (deliberate structural damage)"
            dest = output / (kind + ".docx")
            with ZipFile(dest, "w") as result:
                for info in package.infolist():
                    data = etree.tostring(tree, xml_declaration=True, encoding="UTF-8") if info.filename == "word/document.xml" else package.read(info.filename)
                    result.writestr(copy.copy(info), data)
            cases.append(dict(kind=kind, source=str(source), mutated=str(dest), part="word/document.xml",
                              xpath=location, original=original, wrong=wrong,
                              expected="structure_formula_content", should_reject=True,
                              source_sha256=hashlib.sha256(source.read_bytes()).hexdigest(),
                              mutated_sha256=hashlib.sha256(dest.read_bytes()).hexdigest()))
    manifest = dict(scope="differential_formula_preservation_not_format_acceptance",
                    production_acceptance_eligible=False, independent_human_labels=0, cases=cases)
    (output / "manifest.json").write_text(json.dumps(manifest, ensure_ascii=False, indent=2), encoding="utf-8")
    print(output / "manifest.json")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("source")
    parser.add_argument("output")
    args = parser.parse_args()
    generate(args.source, args.output)
