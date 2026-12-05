"""Small in-memory PDF fixtures exercise observations, not visual acceptance."""

import importlib.util
from io import BytesIO
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

from PIL import Image
from pypdf import PdfReader, PdfWriter
from pypdf.generic import ArrayObject, DecodedStreamObject, DictionaryObject, NameObject, NumberObject, RectangleObject
from reportlab.lib.utils import ImageReader
from reportlab.pdfgen import canvas
from reportlab.pdfbase import pdfmetrics
from reportlab.pdfbase.ttfonts import TTFont
import reportlab


MODULE = Path(__file__).with_name("audit.py")
spec = importlib.util.spec_from_file_location("pdf_audit", MODULE)
audit_module = importlib.util.module_from_spec(spec)
spec.loader.exec_module(audit_module)


def pdf_bytes(draw=None):
    data = BytesIO()
    c = canvas.Canvas(data, pagesize=(200, 300))
    if draw:
        draw(c)
    else:
        c.drawString(20, 270, "read-only fixture")
    c.showPage()
    c.save()
    return data.getvalue()


def image_reader():
    return ImageReader(Image.new("RGB", (20, 10), "red"))


class AuditTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.source = Path(self.temp.name)/"sample.pdf"

    def inspect(self, data):
        self.source.write_bytes(data)
        before = self.source.read_bytes()
        report = audit_module.audit(self.source)
        self.assertEqual(self.source.read_bytes(), before, "read-only inspection modified source bytes")
        self.assertEqual(report["visual_acceptance"], "not_verified")
        self.assertEqual(report["schema_version"], "pdf-preflight-v1")
        return report

    def test_base14_is_recorded_as_unembedded(self):
        report = self.inspect(pdf_bytes())
        self.assertEqual(report["page_count"], 1)
        helvetica = [f for f in report["fonts"] if f["font_name"] == "Helvetica"]
        self.assertTrue(helvetica, report["fonts"])
        self.assertFalse(helvetica[0]["embedded"])
        self.assertEqual(report["overflow_candidates"], [])

    def test_real_truetype_stream_is_embedded(self):
        font = Path(reportlab.__file__).parent/"fonts"/"Vera.ttf"
        pdfmetrics.registerFont(TTFont("PreflightVera", str(font)))
        def draw(c):
            c.setFont("PreflightVera", 12)
            c.drawString(20, 270, "embedded font")
        report = self.inspect(pdf_bytes(draw))
        matches = [f for f in report["fonts"] if "Vera" in f["font_name"]]
        self.assertTrue(matches, report["fonts"])
        self.assertTrue(all(f["embedded"] for f in matches), matches)

    def test_type0_descendant_font_and_type3_program_inventory(self):
        # Presence of a font stream is the check; validity is explicitly separate.
        writer = PdfWriter()
        page = writer.add_blank_page(200, 300)
        program = DecodedStreamObject()
        program.set_data(b"font-program-presence-fixture")
        descriptor = DictionaryObject({NameObject("/FontFile2"): writer._add_object(program)})
        descendant = DictionaryObject({NameObject("/Type"): NameObject("/Font"), NameObject("/Subtype"): NameObject("/CIDFontType2"), NameObject("/FontDescriptor"): writer._add_object(descriptor)})
        type0 = DictionaryObject({NameObject("/Type"): NameObject("/Font"), NameObject("/Subtype"): NameObject("/Type0"), NameObject("/BaseFont"): NameObject("/CompositeFixture"), NameObject("/DescendantFonts"): ArrayObject([writer._add_object(descendant)])})
        glyph = DecodedStreamObject()
        glyph.set_data(b"0 0 d0")
        type3 = DictionaryObject({NameObject("/Subtype"): NameObject("/Type3"), NameObject("/CharProcs"): DictionaryObject({NameObject("/A"): writer._add_object(glyph)})})
        resources = DictionaryObject({NameObject("/Font"): DictionaryObject({NameObject("/F0"): writer._add_object(type0), NameObject("/F3"): writer._add_object(type3)})})
        result = []
        audit_module.resource_fonts(resources, 1, result)
        self.assertEqual({f["kind"]: f["embedded"] for f in result}, {"Type0": True, "Type3": True})
        descendant[NameObject("/FontDescriptor")] = DictionaryObject()
        result = []
        audit_module.resource_fonts(resources, 1, result)
        self.assertFalse(next(f for f in result if f["kind"] == "Type0")["embedded"])

    def test_images_use_each_actual_drawn_size_without_dpi_threshold(self):
        def draw(c):
            image = image_reader()
            c.drawImage(image, 20, 20, width=72, height=36)
            c.drawImage(image, 20, 100, width=144, height=72)
        report = self.inspect(pdf_bytes(draw))
        self.assertEqual(len(report["images"]), 2)
        first, second = report["images"]
        self.assertEqual((first["width_px"], first["height_px"]), (20, 10))
        self.assertEqual((first["x_ppi"], first["y_ppi"]), (20, 20))
        self.assertEqual((second["x_ppi"], second["y_ppi"]), (10, 10))
        self.assertEqual(first["bbox"], [20, 244, 92, 280])
        self.assertEqual(first["color_space"], "DeviceRGB")
        self.assertNotIn("passed", report)

    def test_nested_form_resources_and_rotated_image_axis_ppi(self):
        def draw(c):
            c.beginForm("nested")
            c.drawImage(image_reader(), 0, 0, width=72, height=36)
            c.setFont("Helvetica", 10)
            c.drawString(0, 40, "nested font")
            c.endForm()
            c.saveState()
            c.translate(50, 80)
            c.rotate(45)
            c.doForm("nested")
            c.restoreState()
        report = self.inspect(pdf_bytes(draw))
        self.assertEqual(len(report["images"]), 1)
        image = report["images"][0]
        self.assertAlmostEqual(image["x_ppi"], 20, places=3)
        self.assertAlmostEqual(image["y_ppi"], 20, places=3)
        self.assertTrue(any("nested" in f["resource_name"] for f in report["fonts"]), report["fonts"])

    def test_cropbox_rotation_userunit_and_nonzero_media_origin(self):
        def draw(c):
            c.drawImage(image_reader(), 20, 20, width=72, height=36)
            c.drawString(20, 70, "inside crop")
        reader = PdfReader(BytesIO(pdf_bytes(draw)))
        writer = PdfWriter()
        page = writer.add_page(reader.pages[0])
        page.mediabox = RectangleObject([-10, -20, 200, 300])
        page.cropbox = RectangleObject([10, 10, 190, 290])
        page[NameObject("/UserUnit")] = NumberObject(2)
        page.rotate(90)
        data = BytesIO()
        writer.write(data)
        report = self.inspect(data.getvalue())
        self.assertEqual(report["images"][0]["bbox"], [20, 20, 92, 164])
        self.assertEqual(report["images"][0]["x_ppi"], 10)
        self.assertEqual(report["overflow_candidates"], [], report["overflow_candidates"])

    def test_every_page_rotation_keeps_in_bounds_text_inside_crop(self):
        for degrees in (0, 90, 180, 270):
            with self.subTest(rotation=degrees):
                reader = PdfReader(BytesIO(pdf_bytes()))
                writer = PdfWriter()
                page = writer.add_page(reader.pages[0])
                page.mediabox = RectangleObject([-10, -20, 200, 300])
                page.cropbox = RectangleObject([10, 10, 190, 290])
                page.rotate(degrees)
                data = BytesIO()
                writer.write(data)
                report = self.inspect(data.getvalue())
                self.assertEqual(report["overflow_candidates"], [], report["overflow_candidates"])

    def test_text_and_image_outside_crop_are_candidates_not_acceptance(self):
        def draw(c):
            c.drawString(190, 200, "overflow")
            c.drawImage(image_reader(), -10, 20, width=72, height=36)
        report = self.inspect(pdf_bytes(draw))
        kinds = {item["kind"] for item in report["overflow_candidates"]}
        self.assertEqual(kinds, {"text", "image"})
        self.assertTrue(all(item["page_bbox"] == [0, 0, 200, 300] for item in report["overflow_candidates"]))

    def test_corrupt_and_encrypted_inputs_fail_without_json(self):
        self.source.write_bytes(b"not a PDF")
        result = subprocess.run([sys.executable, str(MODULE), str(self.source)], capture_output=True, text=True)
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(result.stdout, "")
        self.assertIn("PDF preflight failed", result.stderr)
        writer = PdfWriter()
        writer.add_blank_page(200, 300)
        writer.encrypt("private")
        with self.source.open("wb") as handle:
            writer.write(handle)
        result = subprocess.run([sys.executable, "-c", MODULE.read_text(encoding="utf-8"), str(self.source)], capture_output=True, text=True)
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(result.stdout, "")
        self.assertIn("encrypted PDF", result.stderr)


if __name__ == "__main__":
    unittest.main()
