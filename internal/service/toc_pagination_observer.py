"""Read LO named bookmark starts and explicitly tagged printed PDF footers.

This is an opt-in pagination observer, not an accuracy or visual acceptance gate.
No document/PDF is saved. See output/pagination-observer-20261024/feasibility.md.
"""
import copy
import hashlib
import io
import json
import math
import re
import sys
import xml.etree.ElementTree as ET
import zipfile
from collections import Counter
from pathlib import Path

from pypdf import PdfReader
from pypdf.generic import ArrayObject, ContentStream, DictionaryObject, FloatObject, IndirectObject, NameObject, NumberObject, TextStringObject


W = "{http://schemas.openxmlformats.org/wordprocessingml/2006/main}"
ASCII_BOOKMARK = re.compile(r"[A-Za-z0-9_-]+\Z")
ROMAN = re.compile(r"M{0,3}(CM|CD|D?C{0,3})(XC|XL|L?X{0,3})(IX|IV|V?I{0,3})\Z")
MAX_BYTES = 128 * 1024 * 1024


class Unavailable(ValueError):
    """Evidence is incomplete or unsupported; keep every affected cache unchanged."""


def lo_name(name):
    # INetURLObject leaves these ASCII URI-fragment characters unchanged.
    # appendDestinationName then keeps alphanumerics/'-' and hex-encodes '_'.
    if not ASCII_BOOKMARK.fullmatch(name):
        raise Unavailable("unsupported_source_bookmark_characters")
    return name.replace("_", "5F")


def source_bookmarks(data):
    names = []
    with zipfile.ZipFile(io.BytesIO(data)) as package:
        parts = package.infolist()
        if len(parts) > 4096 or len({part.filename for part in parts}) != len(parts):
            raise Unavailable("ambiguous_docx_package")
        for part in parts:
            if not part.filename.startswith("word/") or not part.filename.endswith(".xml"):
                continue
            if part.file_size > MAX_BYTES:
                raise Unavailable("docx_xml_too_large")
            xml = package.read(part)
            if b"<!DOCTYPE" in xml.upper() or b"<!ENTITY" in xml.upper():
                raise Unavailable("unsupported_xml_declaration")
            root = ET.fromstring(xml)
            starts = list(root.iter(W + "bookmarkStart"))
            ends = Counter(node.get(W + "id") for node in root.iter(W + "bookmarkEnd"))
            ids = Counter(node.get(W + "id") for node in starts)
            for node in starts:
                name, mark_id = node.get(W + "name"), node.get(W + "id")
                if not name or mark_id is None or ids[mark_id] != 1 or ends[mark_id] != 1:
                    raise Unavailable("malformed_source_bookmark")
                names.append(name)
    if len(set(names)) != len(names):
        raise Unavailable("duplicate_source_bookmark_name")
    encoded = [lo_name(name) for name in names]
    if len(set(encoded)) != len(encoded):
        raise Unavailable("source_bookmark_encoding_collision")
    return dict(zip(names, encoded))


def destination_pages(reader):
    """Enumerate raw names before pypdf's convenience map can erase duplicates."""
    raw, visited = {}, set()

    def add(key, value):
        name = str(key)
        if isinstance(key, NameObject):
            name = name[1:]
        if not name or name in raw:
            raise Unavailable("duplicate_pdf_destination_name")
        value = value.get_object()
        if isinstance(value, DictionaryObject):
            if set(value) != {"/D"}:
                raise Unavailable("unsupported_pdf_destination_dictionary")
            value = value["/D"]
        if not isinstance(value, ArrayObject) or len(value) != 5 or str(value[1]) != "/XYZ":
            raise Unavailable("unsupported_pdf_destination")
        if not isinstance(value[0], IndirectObject):
            raise Unavailable("invalid_pdf_destination_page")
        if any(not isinstance(item, (NumberObject, FloatObject)) or not math.isfinite(float(item)) for item in value[2:]):
            raise Unavailable("invalid_pdf_destination_coordinates")
        reference = (value[0].idnum, value[0].generation)
        matches = [index + 1 for index, page in enumerate(reader.pages)
                   if page.indirect_reference and (page.indirect_reference.idnum, page.indirect_reference.generation) == reference]
        if len(matches) != 1:
            raise Unavailable("invalid_pdf_destination_page")
        raw[name] = matches[0]

    def tree(node, depth=0):
        if depth > 32:
            raise Unavailable("pdf_destination_tree_too_deep")
        if isinstance(node, IndirectObject):
            key = node.idnum, node.generation
            if key in visited:
                raise Unavailable("cyclic_pdf_destination_tree")
            visited.add(key)
        node = node.get_object()
        if not isinstance(node, DictionaryObject) or ("/Kids" in node) == ("/Names" in node):
            raise Unavailable("malformed_pdf_destination_tree")
        if "/Kids" in node:
            for child in node["/Kids"]:
                tree(child, depth + 1)
        else:
            pairs = node["/Names"]
            if not isinstance(pairs, ArrayObject) or len(pairs) % 2:
                raise Unavailable("malformed_pdf_destination_tree")
            for index in range(0, len(pairs), 2):
                if not isinstance(pairs[index], TextStringObject):
                    raise Unavailable("unsupported_pdf_destination_name")
                add(pairs[index], pairs[index + 1])

    catalog = reader.root_object
    if "/Dests" in catalog:
        for key, value in catalog["/Dests"].items():
            add(key, value)
    if "/Names" in catalog and "/Dests" in catalog["/Names"]:
        tree(catalog["/Names"]["/Dests"])
    # Cross-check the public parser against the raw, uniqueness-checked names.
    parsed = {}
    for key, dest in reader.named_destinations.items():
        name = str(key)[1:] if isinstance(key, NameObject) else str(key)
        page = reader.get_destination_page_number(dest)
        if page is None or page < 0 or name in parsed:
            raise Unavailable("invalid_pdf_destination")
        parsed[name] = page + 1
    if parsed != raw:
        raise Unavailable("pdf_destination_parser_disagreement")
    return raw


def page_label(text):
    value = text.strip()
    if re.fullmatch(r"[1-9][0-9]*", value):
        return value
    if value and (value.isupper() or value.islower()) and ROMAN.fullmatch(value.upper()):
        return value
    match = re.fullmatch(r"第([1-9][0-9]*)页共([1-9][0-9]*)页", value)
    if match and int(match[1]) <= int(match[2]):
        return match[1]
    raise Unavailable("printed_footer_page_label_missing_or_ambiguous")


def footer_label(reader, page_index):
    page = reader.pages[page_index]
    content = page.get_contents()
    if content is None or len(content.get_data()) > MAX_BYTES:
        raise Unavailable("missing_or_large_pdf_page_content")
    stream = ContentStream(content, reader)
    stack, count, filtered = [], 0, []
    text_state, graphics_stack = {"mode": 0, "size": 0}, []
    resources = page.get("/Resources", DictionaryObject())
    for operands, operator in stream.operations:
        inside = any(stack)
        if operator == b"q":
            graphics_stack.append(text_state.copy())
        elif operator == b"Q":
            if not graphics_stack:
                raise Unavailable("malformed_pdf_graphics_state")
            text_state = graphics_stack.pop()
        elif operator == b"Tr":
            if len(operands) != 1 or operands[0] not in range(8):
                raise Unavailable("malformed_pdf_text_rendering_mode")
            text_state["mode"] = int(operands[0])
        elif operator == b"Tf":
            if len(operands) != 2:
                raise Unavailable("malformed_pdf_font_state")
            text_state["size"] = float(operands[1])
        if inside and operator in (b"Tj", b"TJ", b"'", b'"'):
            if text_state["mode"] in (3, 7) or not math.isfinite(text_state["size"]) or text_state["size"] <= 0:
                raise Unavailable("footer_text_not_drawn")
        if operator in (b"BDC", b"BMC"):
            if len(operands) != (2 if operator == b"BDC" else 1):
                raise Unavailable("malformed_pdf_marked_content")
            footer = False
            if operator == b"BDC":
                properties = operands[1]
                if isinstance(properties, NameObject):
                    properties = resources.get("/Properties", {}).get(properties)
                if isinstance(properties, IndirectObject):
                    properties = properties.get_object()
                if not isinstance(properties, DictionaryObject):
                    raise Unavailable("malformed_pdf_marked_content")
                footer = str(operands[0]) == "/Artifact" and str(properties.get("/Type")) == "/Pagination" and str(properties.get("/Subtype")) == "/Footer"
            if footer:
                count += 1
                if inside:
                    raise Unavailable("nested_pdf_footer_artifact")
            stack.append(footer)
        elif operator == b"EMC":
            if operands or not stack:
                raise Unavailable("malformed_pdf_marked_content")
            stack.pop()
        elif operator == b"Do":
            # Body XObjects are outside the native page-footer artifact. Do
            # saves/restores their graphics state, so omitting their paint from
            # this isolated extraction cannot change the page's footer state.
            # It also prevents body-form text leaking into extract_text().
            xobjects = resources.get("/XObject", {})
            form = xobjects.get(operands[0]) if len(operands) == 1 else None
            if form is None:
                raise Unavailable("invalid_pdf_xobject")
            if not inside:
                continue
            # A Form *inside* the actual footer needs recursive resources and
            # scopes; leave that footer unverified until it is implemented.
            if str(form.get_object().get("/Subtype")) == "/Form":
                raise Unavailable("form_xobject_pagination_unsupported")
        if not inside and operator in (b"Tj", b"TJ", b"'", b'"'):
            # Retain font/graphics/text-state operators, including quote line
            # moves; empty only the text. This avoids visitor_text flushing
            # content after EMC and accidentally assigning it the wrong scope.
            operands = list(operands)
            if operator == b"TJ":
                operands[0] = ArrayObject([TextStringObject("") if isinstance(item, (str, bytes)) else item for item in operands[0]])
            else:
                operands[-1] = TextStringObject("")
        filtered.append((operands, operator))
    if stack:
        raise Unavailable("malformed_pdf_marked_content")
    if count != 1:
        raise Unavailable("printed_footer_artifact_missing_or_ambiguous")
    isolated = copy.copy(page)
    stream.operations = filtered
    isolated[NameObject("/Contents")] = stream
    return page_label(isolated.extract_text())


def observe(request):
    targets = request.get("targets")
    if not isinstance(targets, list) or not targets or len(targets) > 10000:
        raise ValueError("targets must be a nonempty bounded list")
    required = ("node_id", "anchor", "cached_text", "cached_page")
    if any(not isinstance(row, dict) or any(not isinstance(row.get(key), str) or not row[key] for key in required) for row in targets):
        raise ValueError("each target requires nonempty string fields")
    if len({row["node_id"] for row in targets}) != len(targets):
        raise ValueError("target node IDs must be unique")
    docx, pdf = Path(request["docx"]), Path(request["pdf"])
    if docx.stat().st_size > MAX_BYTES or pdf.stat().st_size > MAX_BYTES:
        raise ValueError("input artifact exceeds observer size limit")
    source, rendered = docx.read_bytes(), pdf.read_bytes()
    evidence = dict(document_sha256=hashlib.sha256(source).hexdigest(), pdf_sha256=hashlib.sha256(rendered).hexdigest(), engine="unverified PDF producer", page_count=0, observations=[])
    unverified = []
    try:
        bookmarks = source_bookmarks(source)
        reader = PdfReader(io.BytesIO(rendered), strict=True)
        evidence["page_count"] = len(reader.pages)
        producer = str((reader.metadata or {}).get("/Producer", ""))
        evidence["engine"] = "PDF producer metadata: " + producer
        if not re.match(r"^LibreOffice [0-9]+\.", producer):
            raise Unavailable("unsupported_pdf_producer")
        destinations = destination_pages(reader)
    except Exception as error:
        reason = str(error) if isinstance(error, Unavailable) else "malformed_pagination_artifact: " + type(error).__name__
        return dict(evidence=evidence, unverified=[dict(node_id=row["node_id"], anchor=row["anchor"], reason=reason) for row in targets])
    footers = {}
    for row in targets:
        try:
            name = bookmarks.get(row["anchor"])
            if name is None or name not in destinations:
                raise Unavailable("exact_named_bookmark_destination_missing")
            physical = destinations[name]
            if physical not in footers:
                try:
                    footers[physical] = footer_label(reader, physical - 1)
                except Exception as error:
                    footers[physical] = error
            label = footers[physical]
            if isinstance(label, Exception):
                raise label
            evidence["observations"].append(dict(**{key: row[key] for key in required}, page_label=label, physical_page=physical))
        except Exception as error:
            reason = str(error) if isinstance(error, Unavailable) else "malformed_pagination_artifact: " + type(error).__name__
            unverified.append(dict(node_id=row["node_id"], anchor=row["anchor"], reason=reason))
    return dict(evidence=evidence, unverified=unverified)


def main():
    try:
        request = json.loads(sys.stdin.buffer.read().decode("utf-8"))
        result = observe(request)
        sys.stdout.buffer.write(json.dumps(result, ensure_ascii=False).encode("utf-8"))
    except Exception as error:
        sys.stderr.buffer.write(("TOC pagination observer: " + str(error) + "\n").encode("utf-8", errors="replace"))
        return 1
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
