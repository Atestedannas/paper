"""Render every page of an existing PDF into a new, review-pending evidence set.

No OCR, no online calls, no automatic claim of visual acceptance. Export the
actual DOCX to PDF first; this tool binds the review to that PDF's SHA.
"""
import argparse
from contextlib import closing
import hashlib
import json
from pathlib import Path


def render(source, output):
    source, output = Path(source).resolve(), Path(output).resolve()
    output.mkdir(parents=True, exist_ok=False)
    pages = []
    try:
        import fitz
    except ImportError:
        import pypdfium2
        fitz = None
        pdf = pypdfium2.PdfDocument(str(source))
    else:
        pdf = fitz.open(source)
    with pdf:
        if not len(pdf):
            raise ValueError("empty PDF")
        for index in range(len(pdf)):
            path = output / f"page-{index + 1:04d}.png"
            if fitz is not None:
                pdf[index].get_pixmap(matrix=fitz.Matrix(1.5, 1.5), alpha=False).save(path)
            else:
                with closing(pdf[index]) as page:
                    with closing(page.render(scale=1.5)) as bitmap:
                        bitmap.to_pil().save(path)
            pages.append(dict(number=index + 1, image=path.name,
                              evidence_sha256=hashlib.sha256(path.read_bytes()).hexdigest(),
                              status="pending", findings=[]))
    report = dict(pdf=str(source), pdf_sha256=hashlib.sha256(source.read_bytes()).hexdigest(),
                  rendered_page_count=len(pages), pages=pages, visual_acceptance="pending")
    (output / "pages.json").write_text(json.dumps(report, indent=2), encoding="utf-8")
    return report


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("pdf", type=Path)
    parser.add_argument("output", type=Path)
    args = parser.parse_args()
    report = render(args.pdf, args.output)
    print(f"Rendered {report['rendered_page_count']} pages; all remain pending review")
