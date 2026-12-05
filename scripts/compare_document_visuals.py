"""Capture explicit template/manuscript PDF page pairs for visual review.

This is an evidence collector, not a visual compliance judge. Pages are rendered
at the same physical DPI and placed together without stretching. A successful
run never implies that a reviewer has inspected them or that formatting passes.
"""

import argparse
from contextlib import closing
import hashlib
import json
import math
from pathlib import Path


SURFACES = (
    ("fonts_typography", "Fonts and typography"),
    ("spacing_layout", "Spacing and layout rhythm"),
    ("colors_tokens", "Colors and visual tokens"),
    ("image_quality", "Image quality and asset fidelity"),
    ("copy_content", "Copy and content"),
)
CONTENT_STATES = ("unknown", "same", "layout_only", "different")


def sha256_file(path):
    digest = hashlib.sha256()
    with Path(path).open("rb") as stream:
        for block in iter(lambda: stream.read(1024 * 1024), b""):
            digest.update(block)
    return digest.hexdigest()


def _validate_pairs(pairs):
    if not isinstance(pairs, (list, tuple)) or not pairs or len(pairs) > 500:
        raise ValueError("provide between 1 and 500 explicit page pairs")
    result = []
    allowed = {"source_page", "target_page", "source_role", "target_role", "content_match"}
    for pair in pairs:
        if not isinstance(pair, dict) or set(pair) - allowed:
            raise ValueError("invalid page pair fields")
        current = dict(pair)
        for key in ("source_page", "target_page"):
            value = current.get(key)
            if type(value) is not int or value < 1:
                raise ValueError(f"{key} must be a positive 1-based page number")
        for key in ("source_role", "target_role"):
            value = current.get(key, "")
            if not isinstance(value, str) or len(value) > 128:
                raise ValueError(f"invalid {key}")
            current[key] = value.strip()
        current.setdefault("content_match", "unknown")
        if current["content_match"] not in CONTENT_STATES:
            raise ValueError("invalid content_match")
        result.append(current)
    return result


def _render_page(pdf, number, dpi, path):
    with closing(pdf[number - 1]) as page:
        width_pt, height_pt = page.get_size()
        if not all(math.isfinite(n) and n > 0 for n in (width_pt, height_pt)):
            raise ValueError("PDF page has invalid dimensions")
        scale = dpi / 72
        if math.ceil(width_pt * scale) * math.ceil(height_pt * scale) > 30_000_000:
            raise ValueError("rendered page exceeds 30 million pixels")
        with closing(page.render(scale=scale)) as bitmap:
            image = bitmap.to_pil().convert("RGB")
    image.save(path)
    return image, {
        "page": number,
        "image": path.name,
        "sha256": sha256_file(path),
        "width_pt": width_pt,
        "height_pt": height_pt,
        "width_px": image.width,
        "height_px": image.height,
        "dpi": dpi,
    }


def _comparability(source, target, pair):
    reasons = []
    if (abs(source["width_pt"] - target["width_pt"]) > 0.5
            or abs(source["height_pt"] - target["height_pt"]) > 0.5):
        reasons.append("page physical sizes differ; no resizing or stretching was applied")
    if pair["source_role"] and pair["target_role"] and pair["source_role"] != pair["target_role"]:
        reasons.append("declared page roles differ")
    if pair["content_match"] == "different":
        reasons.append("caller declared the content/states non-comparable")
    if reasons:
        return {"status": "not_comparable", "reasons": reasons}
    missing = []
    if not pair["source_role"] or not pair["target_role"]:
        missing.append("page roles have not been established")
    if pair["content_match"] == "unknown":
        missing.append("content/state comparability has not been established")
    if missing:
        return {"status": "not_verified", "reasons": missing}
    return {"status": "declared_comparable", "reasons": [
        "same physical page size and caller-declared role/state; actual visual equivalence remains unverified"
    ]}


def compare(source_pdf, target_pdf, output, page_pairs, dpi=108):
    """Write fresh comparison evidence; all pairs remain not_verified.

    page_pairs is an explicit list of dicts with source_page/target_page and
    optional source_role/target_role/content_match. Metadata never becomes a
    reviewer verdict. content_match=layout_only permits different manuscript
    wording while limiting the declared comparison to layout and typography.
    """
    from PIL import Image, ImageDraw
    import pypdfium2

    if type(dpi) is not int or not 36 <= dpi <= 300:
        raise ValueError("dpi must be an integer between 36 and 300")
    pairs = _validate_pairs(page_pairs)
    source_pdf, target_pdf, output = map(lambda p: Path(p).resolve(), (source_pdf, target_pdf, output))
    if output.exists():
        raise FileExistsError(f"comparison output already exists: {output}")
    source_sha, target_sha = sha256_file(source_pdf), sha256_file(target_pdf)
    report = {
        "schema_version": "document-visual-comparison-v1",
        "source_pdf": str(source_pdf), "source_pdf_sha256": source_sha,
        "target_pdf": str(target_pdf), "target_pdf_sha256": target_sha,
        "dpi": dpi, "normalization": "same_physical_dpi_no_stretch",
        "visual_acceptance": "not_verified", "production_accuracy_claim": False,
        "pairs": [],
        "limitations": [
            "Only explicitly selected page pairs were captured; this is not an all-page review.",
            "No visual inspection, reviewer verdict, font recognition or accessibility compliance is inferred.",
            "Different manuscript text changes wrapping and density; pixel similarity is not a compliance score.",
            "Caller-declared roles and content relations are metadata, not independent evidence.",
            "No focused regions were supplied; a reviewer must inspect detail crops when full pages are unreadable.",
            "Source PDF provenance, official template applicability and source DOCX/PDF consistency require separate evidence.",
        ],
    }
    with pypdfium2.PdfDocument(str(source_pdf)) as source, pypdfium2.PdfDocument(str(target_pdf)) as target:
        for pair in pairs:
            if pair["source_page"] > len(source) or pair["target_page"] > len(target):
                raise ValueError("page pair refers to a page outside the PDF")
        output.mkdir(parents=True, exist_ok=False)
        for index, pair in enumerate(pairs, 1):
            prefix = f"pair-{index:03d}"
            source_image, source_info = _render_page(source, pair["source_page"], dpi, output / f"{prefix}-source.png")
            target_image, target_info = _render_page(target, pair["target_page"], dpi, output / f"{prefix}-target.png")
            header, gap = 36, 24
            comparison = Image.new("RGB", (source_image.width + gap + target_image.width,
                                             header + max(source_image.height, target_image.height)), "white")
            draw = ImageDraw.Draw(comparison)
            draw.text((8, 10), f"SOURCE page {pair['source_page']}", fill="black")
            draw.text((source_image.width + gap + 8, 10), f"TARGET page {pair['target_page']}", fill="black")
            comparison.paste(source_image, (0, header))
            comparison.paste(target_image, (source_image.width + gap, header))
            combined_path = output / f"{prefix}-comparison.png"
            comparison.save(combined_path)
            report["pairs"].append({
                "number": index, **pair, "source": source_info, "target": target_info,
                "comparison_image": combined_path.name,
                "comparison_sha256": sha256_file(combined_path),
                "comparison_width_px": comparison.width, "comparison_height_px": comparison.height,
                "source_bbox_px": [0, header, source_image.width, header + source_image.height],
                "target_bbox_px": [source_image.width + gap, header, comparison.width, header + target_image.height],
                "comparability": _comparability(source_info, target_info, pair),
                "status": "not_verified", "findings": [],
                "fidelity_surfaces": {key: "not_verified" for key, _ in SURFACES},
            })
            source_image.close()
            target_image.close()
            comparison.close()
    if sha256_file(source_pdf) != source_sha or sha256_file(target_pdf) != target_sha:
        raise ValueError("a source PDF changed during capture; evidence is stale")
    (output / "comparison.json").write_text(json.dumps(report, ensure_ascii=False, indent=2), encoding="utf-8")
    (output / "design-qa.md").write_text(_qa_report(report), encoding="utf-8")
    return report


def _qa_report(report):
    lines = [
        "# Document visual comparison evidence", "",
        "final result: blocked", "",
        "Capture completed; visual review and a human/AI inspection record have not been completed.",
        "This is a document-page comparison, not a browser or product-flow audit.", "",
        f"Source visual truth: {report['source_pdf']}",
        f"Source PDF SHA256: {report['source_pdf_sha256']}",
        f"Implementation PDF: {report['target_pdf']}",
        f"Implementation PDF SHA256: {report['target_pdf_sha256']}",
        f"Capture density: {report['dpi']} DPI for both PDFs; physical page sizes preserved; no stretching.",
        "Viewport: PDF physical page, not a CSS viewport; deviceScaleFactor not applicable.",
        "State: caller-selected pages and declared roles/content relations; not independently verified.", "",
        "## Numbered capture steps", "",
    ]
    for pair in report["pairs"]:
        s, t = pair["source"], pair["target"]
        lines += [
            f"{pair['number']}. Source page {pair['source_page']} and target page {pair['target_page']} — not verified.",
            f"   Source PNG: {s['image']} ({s['width_px']} × {s['height_px']} px; {s['width_pt']} × {s['height_pt']} pt).",
            f"   Target PNG: {t['image']} ({t['width_px']} × {t['height_px']} px; {t['width_pt']} × {t['height_pt']} pt).",
            f"   Combined full-view evidence: {pair['comparison_image']} (SHA256 {pair['comparison_sha256']}).",
            f"   Comparability: {pair['comparability']['status']}; {'; '.join(pair['comparability']['reasons'])}.",
            "   Focused regions: not generated; select and inspect detail crops if fonts, formulas or captions are not readable at full view.",
            "",
        ]
    lines += ["## Required fidelity surfaces", ""]
    for _, title in SURFACES:
        lines.append(f"- {title}: not verified; capture metadata does not establish visible conformity.")
    lines += [
        "", "## Findings and comparison history", "",
        "No visual findings were authored by the capture tool. Empty findings are not a pass.",
        "Initial capture only. No P0/P1/P2 review, accepted deviation, fix or post-fix visual inspection has been recorded.",
        "", "## Implementation checklist", "",
        "1. Open the combined source/target evidence and inspect full pages and necessary detail crops.",
        "2. Confirm scope, page role, physical sizing and content/state comparability against the official template.",
        "3. Record evidence-based findings across all five fidelity surfaces and any accessibility limits.",
        "4. Fix applicable format defects, re-export the changed source, and recapture corresponding pages before reassessment.",
        "5. Keep whole-document acceptance pending until all required pages and independent checks are complete.",
        "", "## Evidence limits", "",
    ]
    lines += [f"- {limit}" for limit in report["limitations"]]
    return "\n".join(lines) + "\n"


def _pair_argument(raw):
    try:
        source, target = raw.split(":")
        return {"source_page": int(source), "target_page": int(target)}
    except (ValueError, TypeError) as exc:
        raise argparse.ArgumentTypeError("page pair must be SOURCE:TARGET, using 1-based integers") from exc


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("source_pdf", type=Path)
    parser.add_argument("target_pdf", type=Path)
    parser.add_argument("output", type=Path)
    parser.add_argument("--pair", action="append", type=_pair_argument, required=True)
    parser.add_argument("--dpi", type=int, default=108)
    parser.add_argument("--source-role", default="")
    parser.add_argument("--target-role", default="")
    parser.add_argument("--content-state", choices=CONTENT_STATES, default="unknown")
    args = parser.parse_args()
    pairs = [{**pair, "source_role": args.source_role, "target_role": args.target_role,
              "content_match": args.content_state} for pair in args.pair]
    result = compare(args.source_pdf, args.target_pdf, args.output, pairs, args.dpi)
    print(f"Captured {len(result['pairs'])} page pairs; visual review remains not_verified; design QA remains blocked")


if __name__ == "__main__":
    main()
