"""Synthetic PDF engineering checks; these are not real LO export acceptance."""
import importlib.util
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest
import zipfile

from pypdf import PdfWriter
from pypdf.generic import ArrayObject, DecodedStreamObject, DictionaryObject, FloatObject, NameObject, NumberObject, TextStringObject


SCRIPT = Path(__file__).resolve().parents[1] / "internal/service/toc_pagination_observer.py"
SPEC = importlib.util.spec_from_file_location("toc_observer", SCRIPT)
observer = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(observer)


class PaginationObserverTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)
        self.docx, self.pdf = self.root / "input.docx", self.root / "rendered.pdf"
        self.write_docx()

    def write_docx(self, names=("_Toc123",), tail=""):
        namespace = "http://schemas.openxmlformats.org/wordprocessingml/2006/main"
        marks = "".join(f'<w:bookmarkStart w:id="{index}" w:name="{name}"/><w:r><w:t>Heading</w:t></w:r><w:bookmarkEnd w:id="{index}"/>' for index, name in enumerate(names))
        with zipfile.ZipFile(self.docx, "w") as package:
            package.writestr("word/document.xml", f'<w:document xmlns:w="{namespace}"><w:body><w:p>{marks}{tail}</w:p></w:body></w:document>')

    def write_pdf(self, label="VIII", producer="LibreOffice 99.0 synthetic engineering fixture", contents=None, duplicate=False, foreign=False, actions=False, name="5FToc123"):
        writer = PdfWriter()
        page = writer.add_blank_page(width=300, height=400)
        font = DictionaryObject({NameObject("/Type"): NameObject("/Font"), NameObject("/Subtype"): NameObject("/Type1"), NameObject("/BaseFont"): NameObject("/Helvetica")})
        page[NameObject("/Resources")] = DictionaryObject({NameObject("/Font"): DictionaryObject({NameObject("/F1"): writer._add_object(font)})})
        if contents is None:
            contents = f'BT /F1 10 Tf 1 0 0 1 50 300 Tm (unrelated body 77) Tj ET /Artifact << /Type /Pagination /Subtype /Footer >> BDC BT /F1 10 Tf 1 0 0 1 140 20 Tm ({label}) Tj ET EMC BT /F1 10 Tf 1 0 0 1 50 100 Tm (body after footer 99) Tj ET'
        stream = DecodedStreamObject()
        stream.set_data(contents.encode("ascii"))
        page[NameObject("/Contents")] = writer._add_object(stream)
        reference = page.indirect_reference
        if foreign:
            reference = writer._add_object(DictionaryObject({NameObject("/Type"): NameObject("/Page")}))
        destination = ArrayObject([reference, NameObject("/XYZ"), FloatObject(10.5), NumberObject(300), NumberObject(0)])
        if duplicate:
            pairs = ArrayObject([TextStringObject(name), destination, TextStringObject(name), destination])
            writer._root_object[NameObject("/Names")] = DictionaryObject({NameObject("/Dests"): DictionaryObject({NameObject("/Names"): pairs})})
        else:
            writer._root_object[NameObject("/Dests")] = DictionaryObject({NameObject("/" + name): destination})
        if actions:
            writer._root_object[NameObject("/OpenAction")] = DictionaryObject({NameObject("/S"): NameObject("/JavaScript"), NameObject("/JS"): TextStringObject("app.alert(1)")})
        writer.add_metadata({"/Producer": producer})
        writer.write(self.pdf)

    def request(self):
        return dict(docx=str(self.docx), pdf=str(self.pdf), targets=[dict(node_id="p:123", anchor="_Toc123", cached_text="Heading II", cached_page="II")])

    def assert_unverified(self, reason):
        result = observer.observe(self.request())
        self.assertEqual(result["evidence"]["observations"], [])
        self.assertEqual(len(result["unverified"]), 1)
        self.assertEqual(result["unverified"][0]["reason"], reason)

    def test_bound_start_and_isolated_footer(self):
        self.write_pdf()
        result = observer.observe(self.request())
        self.assertFalse(result["unverified"])
        self.assertEqual(result["evidence"]["observations"][0]["page_label"], "VIII")
        self.assertEqual(result["evidence"]["observations"][0]["physical_page"], 1)
        self.assertEqual(len(result["evidence"]["document_sha256"]), 64)
        self.assertEqual(len(result["evidence"]["pdf_sha256"]), 64)

    def test_body_text_delayed_until_after_footer_cannot_leak(self):
        self.write_pdf(contents='BT /F1 10 Tf (77) Tj ET /Artifact << /Type /Pagination /Subtype /Footer >> BDC BT /F1 10 Tf (3) Tj EMC ET BT /F1 10 Tf (99) Tj ET')
        result = observer.observe(self.request())
        self.assertEqual(result["evidence"]["observations"][0]["page_label"], "3")

    def test_decimal_lower_roman_and_complete_chinese(self):
        for text, label in (("12", "12"), ("viii", "viii"), ("第3页共45页", "3")):
            with self.subTest(text=text):
                self.assertEqual(observer.page_label(text), label)

    def test_invalid_or_multiple_page_labels(self):
        for label in ("0", "01", "IIII", "iV", "1 2", "1\n2", "第5页共3页", "", "page 3"):
            with self.subTest(label=label), self.assertRaises(observer.Unavailable):
                observer.page_label(label)

    def test_unknown_wps_engine_is_not_libreoffice(self):
        self.write_pdf(producer="WPS Office")
        self.assert_unverified("unsupported_pdf_producer")

    def test_encoding_collision_in_full_source_bookmark_set(self):
        self.write_docx(names=("_Toc123", "5FToc123"))
        self.write_pdf()
        self.assert_unverified("source_bookmark_encoding_collision")

    def test_non_ascii_name_is_explicitly_unsupported(self):
        self.write_docx(names=("_Toc123", "中文书签"))
        self.write_pdf()
        self.assert_unverified("unsupported_source_bookmark_characters")

    def test_duplicate_source_names(self):
        self.write_docx(names=("_Toc123", "_Toc123"))
        self.write_pdf()
        self.assert_unverified("duplicate_source_bookmark_name")

    def test_duplicate_pdf_destination_is_not_silently_deduplicated(self):
        self.write_pdf(duplicate=True)
        self.assert_unverified("duplicate_pdf_destination_name")

    def test_destination_must_name_real_internal_page(self):
        self.write_pdf(foreign=True)
        self.assert_unverified("invalid_pdf_destination_page")

    def test_no_prefix_or_title_guessing(self):
        self.write_pdf(name="wl0")
        self.assert_unverified("exact_named_bookmark_destination_missing")

    def test_unrelated_action_neither_executed_nor_used_as_pagination(self):
        self.write_pdf(actions=True)
        result = observer.observe(self.request())
        self.assertFalse(result["unverified"])
        self.assertEqual(result["evidence"]["observations"][0]["page_label"], "VIII")

    def test_unrelated_external_uri_does_not_block_internal_bookmark(self):
        self.write_pdf()
        from pypdf import PdfReader
        writer = PdfWriter(clone_from=PdfReader(self.pdf))
        writer.pages[0][NameObject("/Annots")] = ArrayObject([writer._add_object(DictionaryObject({NameObject("/Type"): NameObject("/Annot"), NameObject("/Subtype"): NameObject("/Link"), NameObject("/A"): DictionaryObject({NameObject("/S"): NameObject("/URI"), NameObject("/URI"): TextStringObject("https://example.invalid/")})}))])
        writer.write(self.pdf)
        result = observer.observe(self.request())
        self.assertFalse(result["unverified"])
        self.assertEqual(result["evidence"]["observations"][0]["page_label"], "VIII")

    def test_requested_destination_cannot_be_uri_or_remote_action(self):
        from pypdf import PdfReader
        for action in ("/URI", "/GoToR", "/JavaScript"):
            with self.subTest(action=action):
                self.write_pdf()
                writer = PdfWriter(clone_from=PdfReader(self.pdf))
                writer._root_object["/Dests"][NameObject("/5FToc123")] = DictionaryObject({NameObject("/S"): NameObject(action), NameObject("/URI"): TextStringObject("https://example.invalid/")})
                writer.write(self.pdf)
                self.assert_unverified("unsupported_pdf_destination_dictionary")

    def test_footer_metadata_required_not_last_line(self):
        self.write_pdf(contents='BT /F1 10 Tf (3) Tj ET')
        self.assert_unverified("printed_footer_artifact_missing_or_ambiguous")

    def test_header_cannot_authorize_footer(self):
        self.write_pdf(contents='/Artifact << /Type /Pagination /Subtype /Header >> BDC BT /F1 10 Tf (3) Tj ET EMC')
        self.assert_unverified("printed_footer_artifact_missing_or_ambiguous")

    def test_multiple_footer_blocks_rejected(self):
        block = '/Artifact << /Type /Pagination /Subtype /Footer >> BDC BT /F1 10 Tf (3) Tj ET EMC '
        self.write_pdf(contents=block * 2)
        self.assert_unverified("printed_footer_artifact_missing_or_ambiguous")

    def test_malformed_marked_content_rejected(self):
        self.write_pdf(contents='/Artifact << /Type /Pagination /Subtype /Footer >> BDC BT /F1 10 Tf (3) Tj ET')
        self.assert_unverified("malformed_pdf_marked_content")

    def test_invisible_or_zero_size_footer_cannot_be_printed_evidence(self):
        for state in ('3 Tr /F1 10 Tf', '7 Tr /F1 10 Tf', '/F1 0 Tf'):
            with self.subTest(state=state):
                self.write_pdf(contents=f'/Artifact << /Type /Pagination /Subtype /Footer >> BDC BT {state} (3) Tj ET EMC')
                self.assert_unverified("footer_text_not_drawn")

    def test_graphics_state_restores_text_visibility(self):
        self.write_pdf(contents='q 3 Tr Q /Artifact << /Type /Pagination /Subtype /Footer >> BDC BT /F1 10 Tf (3) Tj ET EMC')
        result = observer.observe(self.request())
        self.assertFalse(result["unverified"])
        self.assertEqual(result["evidence"]["observations"][0]["page_label"], "3")

    def test_named_properties_resource_and_inherited_font_state(self):
        self.write_pdf(contents='BT /F1 10 Tf (body77) Tj ET /Artifact /FooterProperties BDC BT (9) Tj ET EMC')
        from pypdf import PdfReader
        writer = PdfWriter(clone_from=PdfReader(self.pdf))
        writer.pages[0]["/Resources"][NameObject("/Properties")] = DictionaryObject({NameObject("/FooterProperties"): DictionaryObject({NameObject("/Type"): NameObject("/Pagination"), NameObject("/Subtype"): NameObject("/Footer")})})
        writer.write(self.pdf)
        result = observer.observe(self.request())
        self.assertFalse(result["unverified"])
        self.assertEqual(result["evidence"]["observations"][0]["page_label"], "9")

    def test_form_xobject_is_explicitly_unsupported(self):
        self.write_pdf(contents='/Artifact << /Type /Pagination /Subtype /Footer >> BDC /FooterForm Do EMC')
        from pypdf import PdfReader
        writer = PdfWriter(clone_from=PdfReader(self.pdf))
        form = DecodedStreamObject()
        form.set_data(b'BT /F1 10 Tf (3) Tj ET')
        form[NameObject("/Type")] = NameObject("/XObject")
        form[NameObject("/Subtype")] = NameObject("/Form")
        writer.pages[0]["/Resources"][NameObject("/XObject")] = DictionaryObject({NameObject("/FooterForm"): writer._add_object(form)})
        writer.write(self.pdf)
        self.assert_unverified("form_xobject_pagination_unsupported")

    def test_unrelated_body_form_text_cannot_leak_into_native_footer(self):
        from pypdf import PdfReader
        for form_text in ('BT /F1 10 Tf (99) Tj ET', '/Artifact << /Type /Pagination /Subtype /Footer >> BDC BT /F1 10 Tf (99) Tj ET EMC'):
            with self.subTest(form_text=form_text):
                self.write_pdf(contents='/BodyForm Do /Artifact << /Type /Pagination /Subtype /Footer >> BDC BT /F1 10 Tf (9) Tj ET EMC')
                writer = PdfWriter(clone_from=PdfReader(self.pdf))
                form = DecodedStreamObject()
                form.set_data(form_text.encode('ascii'))
                form[NameObject('/Type')] = NameObject('/XObject')
                form[NameObject('/Subtype')] = NameObject('/Form')
                form[NameObject('/BBox')] = ArrayObject([NumberObject(0), NumberObject(0), NumberObject(100), NumberObject(100)])
                form[NameObject('/Resources')] = writer.pages[0]['/Resources']
                writer.pages[0]['/Resources'][NameObject('/XObject')] = DictionaryObject({NameObject('/BodyForm'): writer._add_object(form)})
                writer.write(self.pdf)
                result = observer.observe(self.request())
                self.assertFalse(result['unverified'])
                self.assertEqual(result['evidence']['observations'][0]['page_label'], '9')

    def test_stdin_cli_and_no_source_mutation(self):
        self.write_pdf()
        before = self.docx.read_bytes(), self.pdf.read_bytes()
        run = subprocess.run([sys.executable, str(SCRIPT)], input=json.dumps(self.request()), text=True, capture_output=True, check=True)
        result = json.loads(run.stdout)
        self.assertFalse(result["unverified"])
        self.assertEqual((self.docx.read_bytes(), self.pdf.read_bytes()), before)

    def test_stdin_cli_preserves_chinese_under_non_utf8_stdio(self):
        self.write_pdf()
        request = self.request()
        request['targets'][0]['cached_text'] = '摘要 II'
        environment = dict(os.environ, PYTHONIOENCODING='ascii')
        run = subprocess.run([sys.executable, str(SCRIPT)], input=json.dumps(request, ensure_ascii=False).encode('utf-8'), capture_output=True, env=environment, check=True)
        result = json.loads(run.stdout.decode('utf-8'))
        self.assertFalse(result['unverified'])
        self.assertEqual(result['evidence']['observations'][0]['cached_text'], '摘要 II')


if __name__ == "__main__":
    unittest.main()
