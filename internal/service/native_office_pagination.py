"""Combine native bookmark positions with actual PDF footer glyphs, read-only.

The native adapter must be explicitly selected. No heading-text search or fixed
page offset authorizes an edit. The separate acceptance oracle uses PDF outlines.
"""
import hashlib
import json
import math
from pathlib import Path
import re
import sys

import pdfplumber


def sha(path):
    return hashlib.sha256(Path(path).read_bytes()).hexdigest()


def number(label):
    if re.fullmatch(r"[1-9][0-9]*", label):
        return int(label)
    if not label or label not in (label.upper(), label.lower()):
        raise ValueError("noncanonical printed page label")
    value, upper = 0, label.upper()
    for amount, token in ((1000, "M"), (900, "CM"), (500, "D"), (400, "CD"), (100, "C"), (90, "XC"), (50, "L"), (40, "XL"), (10, "X"), (9, "IX"), (5, "V"), (4, "IV"), (1, "I")):
        while upper.startswith(token):
            value += amount
            upper = upper[len(token):]
    if upper or not re.fullmatch(r"M{0,3}(CM|CD|D?C{0,3})(XC|XL|L?X{0,3})(IX|IV|V?I{0,3})", label.upper()) or value < 1:
        raise ValueError("noncanonical printed page label")
    return value


def observe(request):
    source, pdf = Path(request["docx"]), Path(request["pdf"])
    native = json.loads(Path(str(pdf) + ".native.json").read_text(encoding="utf-8-sig"))
    if native["status"] != "passed" or not native["source_unchanged"] or native["fields_saved_by_office"] is not False:
        raise ValueError("unverified native read-only export")
    if sha(source) != native["document_sha256"] or sha(pdf) != native["pdf_sha256"]:
        raise ValueError("native export artifact binding is stale")
    targets, bookmarks = request["targets"], native["bookmarks"]
    if len({t["node_id"] for t in targets}) != len(targets) or any(not t["node_id"] or t.get("review_reason") for t in targets):
        raise ValueError("ambiguous source cache targets")
    anchors = [item["anchor"] for item in bookmarks]
    if len(set(anchors)) != len(anchors) or set(anchors) != {t["anchor"] for t in targets}:
        raise ValueError("native bookmarks differ from requested cohort")
    readings = {item["anchor"]: item for item in bookmarks}
    observations = []
    with pdfplumber.open(pdf) as document:
        if len(document.pages) != native["page_count"] or not document.pages:
            raise ValueError("native and PDF page counts differ")
        for target in targets:
            reading = readings[target["anchor"]]
            physical, adjusted = reading["physical_page"], reading["adjusted_number"]
            if type(physical) is not int or not 1 <= physical <= len(document.pages) or type(adjusted) is not int or adjusted < 1:
                raise ValueError("invalid native bookmark page")
            page = document.pages[physical - 1]
            top, height = reading["footer_top"], reading["page_height"]
            if not all(type(x) in (float, int) and math.isfinite(x) for x in (top, height)) or abs(height - page.height) > 2 or not page.height / 2 < top < page.height:
                raise ValueError("unsupported native footer geometry")
            # Cropping clips a body glyph that merely crosses the margin into a
            # fake footer token. Require each footer glyph to be fully inside.
            text = page.within_bbox((0, top, page.width, page.height)).extract_text() or ""
            lines = [line.strip() for line in text.splitlines() if line.strip()]
            if len(lines) != 1 or number(lines[0]) != adjusted:
                raise ValueError("missing, ambiguous or conflicting printed footer")
            observations.append(dict(node_id=target["node_id"], anchor=target["anchor"],
                                     cached_text=target["cached_text"], cached_page=target["cached_page"],
                                     page_label=lines[0], physical_page=physical))
    if sha(source) != native["document_sha256"] or sha(pdf) != native["pdf_sha256"]:
        raise ValueError("pagination artifacts changed while observing")
    return dict(document_sha256=native["document_sha256"], pdf_sha256=native["pdf_sha256"],
                engine=native["engine"] + "; native bookmark start + PDF printed footer",
                page_count=native["page_count"], observations=observations)


if __name__ == "__main__":
    print(json.dumps(observe(json.load(sys.stdin)), ensure_ascii=True))
