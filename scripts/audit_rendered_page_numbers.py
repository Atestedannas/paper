"""Record PDF footer evidence without OCR or claiming whole-page acceptance.

The supplied footer band is a reviewer-selected geometric scope, not a learned
school rule. Split glyphs remain failures even when their joined value is right.
"""
import argparse
import hashlib
import json
import re
from pathlib import Path

import fitz


def audit(source, footer_top):
    source = Path(source)
    pages = []
    with fitz.open(source) as pdf:
        for number, page in enumerate(pdf, 1):
            candidates = []
            for block in page.get_text("dict")["blocks"]:
                for line in block.get("lines", []):
                    for span in line["spans"]:
                        if span["bbox"][1] >= footer_top and span["text"].strip():
                            candidates.append({k: span[k] for k in ("text", "bbox", "font", "size")})
            digits = [s for s in candidates if re.fullmatch(r"[0-9IVXLCDM]+", s["text"].strip())]
            rows = []
            for span in sorted(digits, key=lambda s: (s["bbox"][1], s["bbox"][0])):
                if not rows or abs(rows[-1][0]["bbox"][1] - span["bbox"][1]) > 2:
                    rows.append([])
                rows[-1].append(span)
            status = "review"
            if len(rows) > 1:
                status = "fail_multiple_footer_rows"
            elif len(rows) == 1 and len(digits) == len(candidates):
                status = "single_row_candidate"
            pages.append(dict(page=number, status=status, spans=candidates,
                              joined_candidate="".join(s["text"].strip() for row in rows for s in row),
                              center_offset_pt=(min(s["bbox"][0] for s in digits) + max(s["bbox"][2] for s in digits) - page.rect.width) / 2 if digits else None))
    return dict(pdf=str(source.resolve()), pdf_sha256=hashlib.sha256(source.read_bytes()).hexdigest(),
                footer_top_pt=footer_top, pages=pages, whole_page_acceptance="not_assessed")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("pdf", type=Path)
    parser.add_argument("output", type=Path)
    parser.add_argument("--footer-top", type=float, required=True)
    args = parser.parse_args()
    report = audit(args.pdf, args.footer_top)
    args.output.write_text(json.dumps(report, ensure_ascii=False, indent=2), encoding="utf-8")
    print(f"Recorded {len(report['pages'])} pages; whole-page acceptance remains unassessed")
