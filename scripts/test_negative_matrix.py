import hashlib
import tempfile
import unittest
from pathlib import Path
from zipfile import ZipFile
from docx_negative_matrix import generate, inventory


class MatrixTests(unittest.TestCase):
    def test_all_categories_and_boundary_inventory(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            source = root / "input.docx"
            xml = '''<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>
<w:p><w:pPr><w:pStyle w:val="Heading1"/><w:ind w:left="0"/></w:pPr><w:r><w:rPr><w:rFonts w:eastAsia="宋体"/><w:sz w:val="24"/></w:rPr><w:t>Heading</w:t></w:r></w:p>
<w:p><w:r><w:t>doi:10.example</w:t></w:r></w:p><w:p><w:r><w:t>Figure 1</w:t></w:r></w:p>
<w:p><w:hyperlink w:anchor="Heading"><w:r><w:t>Heading</w:t></w:r></w:hyperlink></w:p>
<w:p><w:r><w:footnoteReference w:id="1"/></w:r><w:ins w:id="2"><w:r><w:t>revision</w:t></w:r></w:ins></w:p>
<w:tbl><w:tr><w:tc><w:tcPr><w:gridSpan w:val="2"/></w:tcPr><w:p><w:r><w:t>Cell</w:t></w:r></w:p></w:tc></w:tr></w:tbl><w:sectPr><w:cols w:num="2"/></w:sectPr>
</w:body></w:document>'''
            header = '<w:hdr xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:p><w:r><w:t>Header</w:t></w:r></w:p></w:hdr>'
            with ZipFile(source, "w") as z:
                z.writestr("word/document.xml", xml)
                z.writestr("word/header1.xml", header)
                z.writestr("word/media/image.png", b"preserve-bytes")
            cases = []
            for category, xpath, attribute, before, wrong in [
                ("note_binding", "//w:footnoteReference", "w:id", "1", "9"),
                ("revision_content", "//w:t[text()='revision']", None, "revision", "lost"),
                ("table_content", "//w:tc//w:t", None, "Cell", "wrong cell"),
                ("font", "//w:rFonts", "w:eastAsia", "宋体", "黑体"),
                ("size", "//w:sz", "w:val", "24", "32"),
                ("indent", "//w:ind", "w:left", "0", "720"),
                ("heading_identity", "//w:pStyle", "w:val", "Heading1", "Normal"),
                ("references", "//w:t[text()='doi:10.example']", None, "doi:10.example", ""),
                ("caption", "//w:t[text()='Figure 1']", None, "Figure 1", "Figure 9"),
                ("english_toc", "//w:hyperlink", "w:anchor", "Heading", "Wrong"),
                ("header_footer", "//w:t", None, "Header", "Wrong"),
            ]:
                cases.append(dict(id=category, category=category, xpath=xpath,
                                  part="word/header1.xml" if category == "header_footer" else "word/document.xml",
                                  operation="attribute" if attribute else "text", attribute=attribute,
                                  before=before, wrong=wrong, expected=before,
                                  rule_source="controlled fixture declaration, not human acceptance"))
            original = source.read_bytes()
            plan = dict(source_sha256=hashlib.sha256(original).hexdigest(), cases=cases)
            report = generate(source, plan, root / "result")
            self.assertEqual(len(report["cases"]), 11)
            self.assertEqual(report["missing_categories"], [])
            self.assertEqual(source.read_bytes(), original)
            for case in report["cases"]:
                with ZipFile(case["mutated"]) as z, ZipFile(source) as baseline:
                    self.assertIsNone(z.testzip())
                    for name in z.namelist():
                        if name != case["part"]:
                            self.assertEqual(z.read(name), baseline.read(name))
            counts = inventory(source)
            for boundary in ["multi_column", "complex_table", "footnotes", "revisions"]:
                self.assertEqual(counts[boundary], 1)
            plan["cases"][0]["xpath"] = "//w:t"
            with self.assertRaises(ValueError):
                generate(source, plan, root / "ambiguous")
            self.assertFalse((root / "ambiguous").exists())
            with self.assertRaises(ValueError):
                generate(source, plan, root / "result")


if __name__ == "__main__":
    unittest.main()
