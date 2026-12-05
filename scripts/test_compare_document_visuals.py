import hashlib
import json
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

from PIL import Image
from pypdf import PdfWriter
from pypdf.generic import DecodedStreamObject, NameObject

import compare_document_visuals
from compare_document_visuals import compare


class DocumentComparisonTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)

    def pdf(self, name, sizes, color=None):
        path = self.root / name
        writer = PdfWriter()
        for width, height in sizes:
            page = writer.add_blank_page(width=width, height=height)
            if color:
                stream = DecodedStreamObject()
                stream.set_data(f"q {color} rg 0 0 {width} {height} re f Q".encode("ascii"))
                page[NameObject("/Contents")] = writer._add_object(stream)
        writer.write(path)
        return path

    def test_same_physical_density_is_combined_without_resizing_or_acceptance(self):
        source = self.pdf("template.pdf", [(100, 200)], color="1 0 0")
        target = self.pdf("manuscript.pdf", [(100, 200)], color="0 0 1")
        before = [hashlib.sha256(path.read_bytes()).hexdigest() for path in (source, target)]
        output = self.root / "evidence"
        report = compare(source, target, output, [{"source_page": 1, "target_page": 1,
                         "source_role": "body", "target_role": "body", "content_match": "layout_only"}], dpi=144)
        pair = report["pairs"][0]
        self.assertEqual(pair["comparability"]["status"], "declared_comparable")
        self.assertEqual(pair["status"], "not_verified")
        self.assertEqual(pair["findings"], [])
        self.assertEqual(set(pair["fidelity_surfaces"].values()), {"not_verified"})
        self.assertEqual(pair["source"]["width_px"], 200)
        self.assertEqual(pair["source"]["height_px"], 400)
        with Image.open(output / pair["comparison_image"]) as combined, Image.open(output / pair["source"]["image"]) as source_image, Image.open(output / pair["target"]["image"]) as target_image:
            self.assertEqual(combined.size, (424, 436))
            self.assertEqual(combined.crop(pair["source_bbox_px"]).tobytes(), source_image.tobytes())
            self.assertEqual(combined.crop(pair["target_bbox_px"]).tobytes(), target_image.tobytes())
            self.assertNotEqual(source_image.tobytes(), target_image.tobytes())
        for entry in (pair["source"], pair["target"]):
            self.assertEqual(entry["sha256"], hashlib.sha256((output / entry["image"]).read_bytes()).hexdigest())
        self.assertEqual(pair["comparison_sha256"], hashlib.sha256((output / pair["comparison_image"]).read_bytes()).hexdigest())
        self.assertEqual([hashlib.sha256(path.read_bytes()).hexdigest() for path in (source, target)], before)
        self.assertEqual(report["source_pdf_sha256"], before[0])
        self.assertEqual(report["target_pdf_sha256"], before[1])
        self.assertEqual(report["visual_acceptance"], "not_verified")
        self.assertFalse(report["production_accuracy_claim"])
        self.assertEqual(json.loads((output / "comparison.json").read_text(encoding="utf-8")), report)
        qa = (output / "design-qa.md").read_text(encoding="utf-8")
        self.assertIn("final result: blocked", qa)
        self.assertIn(pair["comparison_image"], qa)
        self.assertIn("Focused regions: not generated", qa)
        self.assertNotIn("final result: passed", qa)
        with self.assertRaises(FileExistsError):
            compare(source, target, output, [{"source_page": 1, "target_page": 1}])

    def test_different_sizes_remain_physical_size_and_not_comparable(self):
        source = self.pdf("source.pdf", [(100, 200)])
        target = self.pdf("target.pdf", [(120, 200)])
        output = self.root / "mismatch"
        pair = compare(source, target, output, [{"source_page": 1, "target_page": 1}], 72)["pairs"][0]
        self.assertEqual(pair["source"]["width_px"], 100)
        self.assertEqual(pair["target"]["width_px"], 120)
        self.assertEqual(pair["comparison_width_px"], 244)
        self.assertEqual(pair["comparability"]["status"], "not_comparable")
        self.assertEqual(pair["status"], "not_verified")

    def test_role_or_content_mismatch_is_not_comparable(self):
        source = self.pdf("source.pdf", [(100, 200)])
        target = self.pdf("target.pdf", [(100, 200)])
        for name, fields in (("role", {"source_role": "title", "target_role": "body"}),
                             ("content", {"content_match": "different"})):
            with self.subTest(name=name):
                pair = compare(source, target, self.root / name, [{"source_page": 1, "target_page": 1, **fields}], 72)["pairs"][0]
                self.assertEqual(pair["comparability"]["status"], "not_comparable")
                self.assertEqual(pair["status"], "not_verified")

    def test_unknown_roles_and_state_do_not_become_comparable_from_matching_pixels(self):
        source = self.pdf("source.pdf", [(100, 200)])
        pair = compare(source, source, self.root / "same", [{"source_page": 1, "target_page": 1}], 72)["pairs"][0]
        self.assertEqual(pair["comparability"]["status"], "not_verified")
        self.assertEqual(pair["status"], "not_verified")

    def test_invalid_page_pair_is_rejected_before_creating_evidence(self):
        source = self.pdf("source.pdf", [(100, 200)])
        for index, pairs in enumerate(([], [{"source_page": 0, "target_page": 1}],
                                       [{"source_page": True, "target_page": 1}],
                                       [{"source_page": 1, "target_page": 2}],
                                       [{"source_page": 1, "target_page": 1, "status": "pass"}])):
            with self.subTest(pairs=pairs):
                output = self.root / f"invalid-{index}"
                with self.assertRaises(ValueError):
                    compare(source, source, output, pairs, 72)
                self.assertFalse(output.exists())

    def test_rotated_page_dimensions_are_actual_rendered_dimensions(self):
        source = self.root / "rotated.pdf"
        writer = PdfWriter()
        writer.add_blank_page(width=100, height=200).rotate(90)
        writer.write(source)
        target = self.pdf("landscape.pdf", [(200, 100)])
        pair = compare(source, target, self.root / "rotation", [{"source_page": 1, "target_page": 1}], 72)["pairs"][0]
        self.assertEqual((pair["source"]["width_px"], pair["source"]["height_px"]), (200, 100))
        self.assertEqual(pair["comparability"]["status"], "not_verified")

    def test_changed_pdf_cannot_produce_an_accepted_manifest(self):
        source = self.pdf("source.pdf", [(100, 200)])
        target = self.pdf("target.pdf", [(100, 200)])
        output = self.root / "changed"
        real_hash = compare_document_visuals.sha256_file
        source_reads = 0

        def changed_hash(path):
            nonlocal source_reads
            if Path(path).resolve() == source:
                source_reads += 1
                if source_reads > 1:
                    return "0" * 64
            return real_hash(path)

        with patch.object(compare_document_visuals, "sha256_file", side_effect=changed_hash):
            with self.assertRaisesRegex(ValueError, "changed during capture"):
                compare(source, target, output, [{"source_page": 1, "target_page": 1}], 72)
        self.assertFalse((output / "comparison.json").exists())
        self.assertFalse((output / "design-qa.md").exists())


if __name__ == "__main__":
    unittest.main()
