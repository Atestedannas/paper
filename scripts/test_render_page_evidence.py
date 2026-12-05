import hashlib
import importlib.util
import json
import sys
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch


@unittest.skipUnless(importlib.util.find_spec("pypdf")
                     and importlib.util.find_spec("pypdfium2"),
                     "PDF fallback dependencies unavailable")
class PageEvidenceFallbackTests(unittest.TestCase):
    def test_fallback_renders_every_page_at_scale_and_keeps_review_pending(self):
        from PIL import Image
        from pypdf import PdfWriter

        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            source, output = root / "two-pages.pdf", root / "pages"
            writer = PdfWriter()
            sizes = [(100, 200), (200, 100)]
            for width, height in sizes:
                writer.add_blank_page(width=width, height=height)
            writer.write(source)
            before = hashlib.sha256(source.read_bytes()).hexdigest()
            with patch.dict(sys.modules, {"fitz": None}):
                from render_page_evidence import render
                report = render(source, output)
                with self.assertRaises(FileExistsError):
                    render(source, output)
            self.assertEqual(report["rendered_page_count"], 2)
            self.assertEqual(report["pdf_sha256"], before)
            self.assertEqual(hashlib.sha256(source.read_bytes()).hexdigest(), before)
            self.assertEqual(report["visual_acceptance"], "pending")
            self.assertEqual([p["number"] for p in report["pages"]], [1, 2])
            for page, (width, height) in zip(report["pages"], sizes):
                image = output / page["image"]
                self.assertEqual(page["status"], "pending")
                self.assertEqual(page["findings"], [])
                self.assertEqual(page["evidence_sha256"],
                                 hashlib.sha256(image.read_bytes()).hexdigest())
                with Image.open(image) as png:
                    self.assertEqual(png.size, (int(width * 1.5), int(height * 1.5)))
                    self.assertEqual(png.mode, "RGB")
            self.assertEqual(json.loads((output / "pages.json").read_text()), report)


if __name__ == "__main__":
    unittest.main()
