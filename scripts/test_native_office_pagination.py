"""Synthetic adapter-contract tests; actual Office and PDF acceptance is separate."""
import copy
import hashlib
import importlib.util
import json
from pathlib import Path
import tempfile
import unittest

from reportlab.pdfgen import canvas

SPEC = importlib.util.spec_from_file_location("native_pagination", Path(__file__).resolve().parents[1] / "internal/service/native_office_pagination.py")
observer = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(observer)


class NativePaginationTests(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.root = Path(temp.name)
        self.source, self.pdf = self.root / "input.docx", self.root / "output.pdf"
        self.source.write_bytes(b"synthetic source binding; not a real thesis")

    def fixture(self, label="31", extra=None):
        pdf = canvas.Canvas(str(self.pdf), pagesize=(300, 400), invariant=1)
        pdf.drawString(40, 300, "Body 999 is outside the footer")
        pdf.drawString(140, 20, label)
        if extra:
            pdf.drawString(140, 38, extra)
        pdf.save()
        native = dict(status="passed", source_unchanged=True, fields_saved_by_office=False,
                      document_sha256=observer.sha(self.source), pdf_sha256=observer.sha(self.pdf),
                      engine="synthetic contract fixture", page_count=1,
                      bookmarks=[dict(anchor="target", physical_page=1,
                                      adjusted_number=31 if label == "31" else 8,
                                      page_height=400, footer_top=350)])
        request = dict(docx=str(self.source), pdf=str(self.pdf), targets=[dict(node_id="toc:target", anchor="target", cached_text="Heading30", cached_page="30")])
        return native, request

    def observe(self, native, request):
        Path(str(self.pdf) + ".native.json").write_text(json.dumps(native), encoding="utf-8")
        return observer.observe(request)

    def test_native_page_and_actual_printed_footer_agree(self):
        for label in ("31", "VIII"):
            with self.subTest(label=label):
                native, request = self.fixture(label)
                result = self.observe(native, request)
                self.assertEqual(result["observations"][0]["page_label"], label)
                self.assertEqual(result["observations"][0]["physical_page"], 1)

    def test_ambiguous_printed_footer_rejected(self):
        native, request = self.fixture(extra="32")
        with self.assertRaises(ValueError):
            self.observe(native, request)

    def test_body_glyph_crossing_footer_boundary_is_not_a_footer_line(self):
        native, request = self.fixture()
        pdf = canvas.Canvas(str(self.pdf), pagesize=(300,400), invariant=1)
        pdf.drawString(20,45,"999")  # top345.5/bottom357.5 crosses footer_top350
        pdf.drawString(140,20,"31")
        pdf.save()
        native["pdf_sha256"] = observer.sha(self.pdf)
        self.assertEqual(self.observe(native,request)["observations"][0]["page_label"],"31")

    def test_stale_docx_or_pdf_rejected(self):
        for kind in ("docx", "pdf"):
            with self.subTest(kind=kind):
                native, request = self.fixture()
                Path(request[kind]).write_bytes(b"changed")
                with self.assertRaises(ValueError):
                    self.observe(native, request)

    def test_invalid_native_observation_rejected(self):
        for kind in ("wrong number", "wrong physical", "missing anchor", "duplicate anchor", "wrong height", "wrong geometry", "office saved", "source changed", "wrong count", "unsupported target", "duplicate target"):
            with self.subTest(kind=kind):
                native, request = self.fixture()
                reading = native["bookmarks"][0]
                if kind == "wrong number": reading["adjusted_number"] = 30
                elif kind == "wrong physical": reading["physical_page"] = 2
                elif kind == "missing anchor": native["bookmarks"] = []
                elif kind == "duplicate anchor": native["bookmarks"].append(copy.deepcopy(reading))
                elif kind == "wrong height": reading["page_height"] = 800
                elif kind == "wrong geometry": reading["footer_top"] = 20
                elif kind == "office saved": native["fields_saved_by_office"] = True
                elif kind == "source changed": native["source_unchanged"] = False
                elif kind == "wrong count": native["page_count"] = 2
                elif kind == "unsupported target": request["targets"][0]["review_reason"] = "unsupported"
                elif kind == "duplicate target": request["targets"].append(copy.deepcopy(request["targets"][0]))
                with self.assertRaises(ValueError):
                    self.observe(native, request)

    def test_noncanonical_printed_labels_rejected(self):
        for label in ("0", "01", "IIII", "ivV", "body", ""):
            with self.subTest(label=label), self.assertRaises(ValueError):
                observer.number(label)


if __name__ == "__main__":
    unittest.main()
