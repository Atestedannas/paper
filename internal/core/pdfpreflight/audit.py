"""Read-only PDF observations; never a visual or target-template acceptance."""

from __future__ import annotations

import hashlib
from importlib.metadata import version
import json
import math
from pathlib import Path
import sys

from pypdf import PdfReader
from pypdf.generic import ContentStream
import pdfplumber


SCHEMA_VERSION = "pdf-preflight-v1"
IDENTITY = (1.0, 0.0, 0.0, 1.0, 0.0, 0.0)
MAX_FILE_BYTES = 128 * 1024 * 1024
MAX_PAGES = 5000
MAX_OBJECTS = 100000


def resolved(value):
    return value.get_object() if hasattr(value, "get_object") else value


def object_key(value):
    reference = getattr(value, "indirect_reference", None)
    if reference is not None:
        return (reference.idnum, reference.generation)
    if hasattr(value, "idnum"):
        return (value.idnum, value.generation)
    return id(value)


def finite(values):
    values = tuple(float(v) for v in values)
    if not all(math.isfinite(v) for v in values):
        raise ValueError("non-finite PDF geometry")
    return values


def compose(parent, local):
    a, b, c, d, e, f = finite(parent)
    g, h, i, j, k, l = finite(local)
    return (a*g+c*h, b*g+d*h, a*i+c*j, b*i+d*j, a*k+c*l+e, b*k+d*l+f)


def point(matrix, x, y):
    a, b, c, d, e, f = matrix
    return a*x+c*y+e, b*x+d*y+f


def enclosing(points):
    xs, ys = zip(*points)
    return [min(xs), min(ys), max(xs), max(ys)]


def rounded(values):
    return [round(v, 5) for v in finite(values)]


class PageGeometry:
    """Visible CropBox after page rotation, in physical points from top left."""

    def __init__(self, page):
        media, crop = finite(page.mediabox), finite(page.cropbox)
        self.media = media
        self.crop = (max(media[0], crop[0]), max(media[1], crop[1]),
                     min(media[2], crop[2]), min(media[3], crop[3]))
        if self.crop[0] >= self.crop[2] or self.crop[1] >= self.crop[3]:
            raise ValueError("PDF page has an empty visible CropBox")
        self.rotation = int(page.get("/Rotate", 0)) % 360
        if self.rotation not in (0, 90, 180, 270):
            raise ValueError("unsupported PDF page rotation")
        self.unit = float(page.get("/UserUnit", 1))
        if not math.isfinite(self.unit) or self.unit <= 0:
            raise ValueError("invalid PDF UserUnit")
        corners = self._corners(self.crop)
        self.crop_in_media = enclosing(self._in_box(x, y, self.media) for x, y in corners)
        width, height = self.crop[2]-self.crop[0], self.crop[3]-self.crop[1]
        if self.rotation in (90, 270):
            width, height = height, width
        self.bbox = [0.0, 0.0, width*self.unit, height*self.unit]

    @staticmethod
    def _corners(box):
        return [(box[0], box[1]), (box[0], box[3]), (box[2], box[1]), (box[2], box[3])]

    def _in_box(self, x, y, box):
        left, bottom, right, top = box
        if self.rotation == 90:
            return y-bottom, x-left
        if self.rotation == 180:
            return right-x, y-bottom
        if self.rotation == 270:
            return top-y, right-x
        return x-left, top-y

    def raw_point(self, x, y):
        x, y = self._in_box(x, y, self.crop)
        return x*self.unit, y*self.unit

    def plumber_bbox(self, obj, page):
        # pdfminer normalizes to the rotated MediaBox, pdfplumber then restores
        # its offset; remove that offset before moving the origin to CropBox.
        mx, my = page.mediabox[:2]
        cx, cy = self.crop_in_media[:2]
        return [(obj["x0"]-mx-cx)*self.unit, (obj["top"]-my-cy)*self.unit,
                (obj["x1"]-mx-cx)*self.unit, (obj["bottom"]-my-cy)*self.unit]


def font_embedding(font):
    font = resolved(font)
    subtype = str(font.get("/Subtype", "unknown")).lstrip("/")
    if subtype == "Type0":
        descendants = resolved(font.get("/DescendantFonts", []))
        if not descendants:
            return False, "Type0 descendant font is missing"
        checks = [font_embedding(child) for child in descendants]
        return all(item[0] for item in checks), "; ".join(dict.fromkeys(item[1] for item in checks))
    if subtype == "Type3":
        programs = resolved(font.get("/CharProcs", {}))
        embedded = bool(programs) and all(hasattr(resolved(value), "get_data") for value in programs.values())
        return embedded, "Type3 glyph programs present" if embedded else "Type3 glyph programs missing"
    descriptor = resolved(font.get("/FontDescriptor", {}))
    for name in ("/FontFile", "/FontFile2", "/FontFile3"):
        stream = resolved(descriptor.get(name))
        if stream is not None and hasattr(stream, "get_data") and stream.get_data():
            return True, name.lstrip("/") + " stream present; font-program validity not assessed"
    return False, "no embedded font-program stream (including standard Base14 fonts)"


def resource_fonts(resources, page_number, result, path="page", seen=None):
    resources = resolved(resources) or {}
    seen = set() if seen is None else seen
    key = object_key(resources)
    if key in seen:
        return
    seen.add(key)
    if len(seen) > MAX_OBJECTS:
        raise ValueError("PDF resource inventory exceeds safety limit")
    fonts = resolved(resources.get("/Font", {}))
    for name, reference in fonts.items():
        font = resolved(reference)
        embedded, reason = font_embedding(font)
        base_name = font.get("/BaseFont", name)
        result.append(dict(page=page_number, font_name=str(base_name).lstrip("/"),
                           embedded=embedded, kind=str(font.get("/Subtype", "unknown")).lstrip("/"),
                           resource_name=path+":"+str(name), reason=reason))
        if len(result) > MAX_OBJECTS:
            raise ValueError("PDF font inventory exceeds safety limit")
    for name, reference in resolved(resources.get("/XObject", {})).items():
        obj = resolved(reference)
        if obj.get("/Subtype") == "/Form":
            resource_fonts(obj.get("/Resources", resources), page_number, result, path+"/"+str(name), seen)


def color_space(image, resources):
    color = resolved(image.get("/ColorSpace", image.get("/CS")))
    if color is None:
        return "ImageMask" if image.get("/ImageMask", image.get("/IM", False)) else "unknown"
    colors = resolved(resources.get("/ColorSpace", {}))
    if isinstance(color, str) and color in colors:
        color = resolved(colors[color])
    if isinstance(color, (list, tuple)):
        family = str(color[0]).lstrip("/") if color else "unknown"
        if len(color) > 1 and isinstance(color[1], str):
            return family+" "+str(color[1]).lstrip("/")
        if family == "ICCBased" and len(color) > 1:
            profile = resolved(color[1])
            return family+" ("+str(profile.get("/N", "unknown"))+" components)"
        return family
    return str(color).lstrip("/")


def image_observation(image, matrix, geometry, resources, page_number, resource_name):
    width = int(image.get("/Width", image.get("/W", 0)))
    height = int(image.get("/Height", image.get("/H", 0)))
    if width <= 0 or height <= 0:
        raise ValueError("image has invalid pixel dimensions")
    corners = [geometry.raw_point(*point(matrix, x, y)) for x, y in ((0, 0), (0, 1), (1, 0), (1, 1))]
    x_length = math.hypot(matrix[0], matrix[1])*geometry.unit
    y_length = math.hypot(matrix[2], matrix[3])*geometry.unit
    result = dict(page=page_number, width_px=width, height_px=height,
                  color_space=color_space(image, resources), bbox=rounded(enclosing(corners)),
                  resource_name=resource_name)
    if x_length > 0:
        result["x_ppi"] = round(width*72/x_length, 5)
    if y_length > 0:
        result["y_ppi"] = round(height*72/y_length, 5)
    return result


def drawn_images(stream, resources, reader, geometry, page_number, result, matrix=IDENTITY, ancestry=(), depth=0):
    if depth > 64:
        raise ValueError("PDF Form nesting exceeds safety limit")
    resources = resolved(resources) or {}
    stream = resolved(stream)
    if stream is None:
        return
    content = ContentStream(stream, reader)
    stack = []
    for operands, operator in content.operations:
        if operator == b"q":
            stack.append(matrix)
        elif operator == b"Q":
            if not stack:
                raise ValueError("unbalanced PDF graphics-state restore")
            matrix = stack.pop()
        elif operator == b"cm":
            matrix = compose(matrix, operands)
        elif operator == b"Do":
            name = operands[0]
            reference = resolved(resources.get("/XObject", {})).get(name)
            if reference is None:
                raise ValueError("drawing refers to a missing PDF XObject")
            obj = resolved(reference)
            if obj.get("/Subtype") == "/Image":
                result.append(image_observation(obj, matrix, geometry, resources, page_number, str(name)))
            elif obj.get("/Subtype") == "/Form":
                key = object_key(reference)
                if key in ancestry:
                    raise ValueError("recursive PDF Form drawing")
                drawn_images(obj, obj.get("/Resources", resources), reader, geometry, page_number,
                             result, compose(matrix, obj.get("/Matrix", IDENTITY)), ancestry+(key,), depth+1)
        elif operator == b"INLINE IMAGE":
            result.append(image_observation(operands["settings"], matrix, geometry, resources, page_number, "inline"))
        if len(result) > MAX_OBJECTS:
            raise ValueError("PDF image inventory exceeds safety limit")
    if stack:
        raise ValueError("unbalanced PDF graphics-state save")


def outside(box, page_box, tolerance=0.5):
    return box[0] < page_box[0]-tolerance or box[1] < page_box[1]-tolerance or box[2] > page_box[2]+tolerance or box[3] > page_box[3]+tolerance


def audit(source):
    source = Path(source)
    if source.stat().st_size > MAX_FILE_BYTES:
        raise ValueError("PDF exceeds 128 MiB inspection limit")
    original_hash = hashlib.sha256(source.read_bytes()).hexdigest()
    report = dict(schema_version=SCHEMA_VERSION, pdf_sha256=original_hash, page_count=0,
                  tool_versions={"python": sys.version.split()[0], "pypdf": version("pypdf"), "pdfplumber": version("pdfplumber")},
                  fonts=[], images=[], overflow_candidates=[], visual_acceptance="not_verified",
                  limitations=[
                      "Read-only machine observations, not full visual, accessibility or target-template acceptance.",
                      "Fonts inventory includes declared resources, not proof of glyph use or valid embedded font programs.",
                      "PPI uses actual drawn image axes, not a default 300dpi requirement; compression history is unknown.",
                      "Bounds candidates use visible CropBox after rotation in physical points from top left; clipping, occlusion, invisible text and intentional bleed require review.",
                      "Vector paths, overlap, reading order and visual caption alignment are not assessed.",
                  ])
    with source.open("rb") as handle:
        reader = PdfReader(handle, strict=True)
        if reader.is_encrypted:
            raise ValueError("encrypted PDF requires a separate authorized decryption workflow")
        if not 0 < len(reader.pages) <= MAX_PAGES:
            raise ValueError("PDF page count is empty or exceeds safety limit")
        report["page_count"] = len(reader.pages)
        geometries = []
        for number, page in enumerate(reader.pages, 1):
            geometry = PageGeometry(page)
            geometries.append(geometry)
            resources = page.get("/Resources", {})
            resource_fonts(resources, number, report["fonts"])
            drawn_images(page.get_contents(), resources, reader, geometry, number, report["images"])
        with pdfplumber.open(source) as pdf:
            if len(pdf.pages) != report["page_count"]:
                raise ValueError("independent PDF parsers disagree on page count")
            for number, (page, geometry) in enumerate(zip(pdf.pages, geometries), 1):
                groups = {}
                for char in page.chars:
                    box = geometry.plumber_bbox(char, page)
                    if outside(box, geometry.bbox):
                        group = groups.setdefault(round(box[1], 1), [])
                        group.append((box, char.get("text", "")))
                for items in groups.values():
                    box = enclosing((x, y) for item, _ in items for x, y in ((item[0], item[1]), (item[2], item[3])))
                    report["overflow_candidates"].append(dict(page=number, kind="text", bbox=rounded(box), page_bbox=rounded(geometry.bbox),
                        text="".join(text for _, text in items)[:120], reason="glyph bounds extend beyond visible page; clipping and intent require visual review"))
                page.close()
        for image in report["images"]:
            geometry = geometries[image["page"]-1]
            if outside(image["bbox"], geometry.bbox):
                report["overflow_candidates"].append(dict(page=image["page"], kind="image", bbox=image["bbox"], page_bbox=rounded(geometry.bbox),
                    reason="drawn image bounds extend beyond visible page; clipping and intent require visual review"))
    if hashlib.sha256(source.read_bytes()).hexdigest() != original_hash:
        raise ValueError("PDF changed during read-only inspection")
    return report


def main():
    if len(sys.argv) != 2:
        raise ValueError("usage: audit.py input.pdf")
    print(json.dumps(audit(sys.argv[1]), ensure_ascii=True, allow_nan=False, separators=(",", ":")))


if __name__ == "__main__":
    try:
        main()
    except Exception as exc:
        print("PDF preflight failed: "+str(exc), file=sys.stderr)
        sys.exit(1)
