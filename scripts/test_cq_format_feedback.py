import importlib.util
import tempfile
import unittest
from pathlib import Path
from zipfile import ZipFile

MODULE_PATH = Path(__file__).with_name("cq_format_feedback.py")
SPEC = importlib.util.spec_from_file_location("cq_format_feedback", MODULE_PATH)
feedback = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(feedback)
W, W14 = feedback.W[1:-1], feedback.W14[1:-1]


class FeedbackLoopTests(unittest.TestCase):
    def setUp(self):
        self.directory = tempfile.TemporaryDirectory()
        self.addCleanup(self.directory.cleanup)
        self.root = Path(self.directory.name)

    def document(self, name, paragraphs=None, styles=None):
        paragraphs = paragraphs or '<w:p w14:paraId="A"><w:pPr><w:pStyle w:val="0zw"/></w:pPr><w:r><w:t>正文 content 123。</w:t></w:r></w:p>'
        styles = styles or '<w:style w:type="paragraph" w:default="1" w:styleId="Normal"><w:rPr><w:sz w:val="24"/><w:rFonts w:eastAsia="宋体" w:ascii="Times New Roman"/></w:rPr><w:pPr><w:jc w:val="both"/><w:spacing w:line="400" w:lineRule="exact"/><w:ind w:firstLineChars="200"/></w:pPr></w:style><w:style w:type="paragraph" w:styleId="0zw"><w:basedOn w:val="Normal"/></w:style>'
        path = self.root / name
        with ZipFile(path, "w") as archive:
            archive.writestr("word/document.xml", f'<w:document xmlns:w="{W}" xmlns:w14="{W14}"><w:body>{paragraphs}<w:sectPr/></w:body></w:document>')
            archive.writestr("word/styles.xml", f'<w:styles xmlns:w="{W}">{styles}</w:styles>')
            archive.writestr("word/media/protected.bin", b"protected-image-test")
        return path

    def test_gold_self_compare_is_exactly_green(self):
        source = self.document("gold.docx")
        result = feedback.compare_documents(source, source)
        self.assertTrue(result["passed"])
        self.assertEqual(0, result["format_difference_count"])

    def test_seeded_damage_is_detected_and_gold_restoration_is_green(self):
        source = self.document("gold.docx")
        first = feedback.prepare(source, self.root / "seed-a", 123, 1)
        second = feedback.prepare(source, self.root / "seed-b", 123, 1)
        self.assertEqual(first["mutated"]["sha256"], second["mutated"]["sha256"])
        red = feedback.compare_documents(source, first["mutated"]["path"], first, first["mutated"]["path"])
        self.assertEqual({"recovered": 0, "total": 2}, red["mutation_atoms"])
        self.assertEqual(0, red["untouched_property_difference_count"])
        green = feedback.compare_documents(source, source, first, first["mutated"]["path"])
        self.assertTrue(green["passed"])
        self.assertEqual({"recovered": 2, "total": 2}, green["mutation_atoms"])
        self.assertEqual(b"protected-image-test", feedback.Document(first["mutated"]["path"]).parts["word/media/protected.bin"])

    def test_full_style_chain_and_toggle_semantics(self):
        styles = '<w:style w:type="paragraph" w:default="1" w:styleId="Normal"><w:rPr><w:b/><w:sz w:val="24"/></w:rPr></w:style><w:style w:type="paragraph" w:styleId="middle"><w:basedOn w:val="Normal"/><w:rPr><w:b/></w:rPr></w:style><w:style w:type="paragraph" w:styleId="0zw"><w:basedOn w:val="middle"/></w:style>'
        source = self.document("chain.docx", styles=styles)
        snapshot = feedback.Document(source).snapshot()[0]
        self.assertEqual("24", snapshot["format"]["size_halfpt"][0]["value"])
        self.assertFalse(snapshot["format"]["bold"][0]["value"])
        direct = self.document("direct.docx", paragraphs='<w:p w14:paraId="A"><w:pPr><w:pStyle w:val="0zw"/></w:pPr><w:r><w:rPr><w:b w:val="0"/></w:rPr><w:t>正文</w:t></w:r></w:p>', styles=styles)
        self.assertFalse(feedback.Document(direct).snapshot()[0]["format"]["bold"][0]["value"])

    def test_direct_concrete_font_replaces_inherited_theme_slot(self):
        styles = '<w:style w:type="paragraph" w:default="1" w:styleId="0zw"><w:rPr><w:rFonts w:asciiTheme="minorHAnsi"/></w:rPr></w:style>'
        source = self.document("font.docx", paragraphs='<w:p w14:paraId="A"><w:r><w:rPr><w:rFonts w:ascii="Arial"/></w:rPr><w:t>abc</w:t></w:r></w:p>', styles=styles)
        self.assertEqual("arial", feedback.Document(source).snapshot()[0]["format"]["font_ascii"][0]["value"])

    def test_unused_font_slots_are_not_visible_format_failures(self):
        gold = self.document("chinese.docx", paragraphs='<w:p w14:paraId="A"><w:r><w:rPr><w:rFonts w:ascii="Arial"/></w:rPr><w:t>只有汉字</w:t></w:r></w:p>')
        output = self.document("other-latin-font.docx", paragraphs='<w:p w14:paraId="A"><w:r><w:rPr><w:rFonts w:ascii="Courier New"/></w:rPr><w:t>只有汉字</w:t></w:r></w:p>')
        self.assertTrue(feedback.compare_documents(gold, output)["passed"])

    def test_extra_or_reordered_content_fails(self):
        one = '<w:p w14:paraId="A"><w:r><w:t>第一段</w:t></w:r></w:p>'
        two = '<w:p w14:paraId="B"><w:r><w:t>第二段</w:t></w:r></w:p>'
        gold = self.document("ordered.docx", paragraphs=one + two)
        for name, content in (("extra.docx", one + two + '<w:p w14:paraId="C"><w:r><w:t>泄漏内容</w:t></w:r></w:p>'), ("reverse.docx", two + one)):
            with self.subTest(name=name):
                output = self.document(name, paragraphs=content)
                result = feedback.compare_documents(gold, output)
                self.assertFalse(result["passed"])
                self.assertTrue(result["content_or_identity_failures"])

    def test_unknown_property_becoming_explicit_is_unassessed(self):
        gold = self.document("unknown.docx", paragraphs='<w:p w14:paraId="A"><w:r><w:t>正文</w:t></w:r></w:p>', styles='<w:style w:type="paragraph" w:default="1" w:styleId="Normal"/>')
        output = self.document("known.docx", paragraphs='<w:p w14:paraId="A"><w:pPr><w:jc w:val="left"/></w:pPr><w:r><w:t>正文</w:t></w:r></w:p>', styles='<w:style w:type="paragraph" w:default="1" w:styleId="Normal"/>')
        result = feedback.compare_documents(gold, output)
        self.assertEqual(0, result["format_difference_count"])
        self.assertEqual(1, len(result["unassessed_property_changes"]))

    def test_manifest_rejects_stale_expected_or_duplicate_atoms(self):
        source = self.document("gold.docx")
        manifest = feedback.prepare(source, self.root / "seed", 123, 1)
        manifest["mutations"].append(manifest["mutations"][0].copy())
        with self.assertRaisesRegex(ValueError, "repeats a format atom"):
            feedback.compare_documents(source, source, manifest)
        manifest["mutations"].pop()
        manifest["mutations"][0]["expected"] = "invented format"
        with self.assertRaisesRegex(ValueError, "differs from fresh gold"):
            feedback.compare_documents(source, source, manifest)


if __name__ == "__main__":
    unittest.main()
