import tempfile
import unittest
from pathlib import Path

import fitz

from audit_rendered_page_numbers import audit


class FooterAuditTest(unittest.TestCase):
    def test_split_page_number_is_not_accepted_as_correct_value(self):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / "footer.pdf"
            with fitz.open() as pdf:
                page = pdf.new_page()
                page.insert_text((290, 780), "24")
                page = pdf.new_page()
                page.insert_text((290, 778), "2")
                page.insert_text((290, 793), "4")
                pdf.new_page()
                pdf.save(path)
            result = audit(path, 760)
            self.assertEqual(result["pages"][0]["status"], "single_row_candidate")
            self.assertEqual(result["pages"][1]["joined_candidate"], "24")
            self.assertEqual(result["pages"][1]["status"], "fail_multiple_footer_rows")
            self.assertEqual(result["pages"][2]["status"], "review")
            self.assertEqual(result["whole_page_acceptance"], "not_assessed")


if __name__ == "__main__":
    unittest.main()
