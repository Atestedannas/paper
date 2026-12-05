"""Seeded DOCX format damage and an independent, gold-relative feedback loop.

The oracle reads OOXML directly; it does not import the formatter or its labels.
It deliberately measures selected character/paragraph properties, not complete
school compliance. Unknown theme/style values are retained as unknown.
"""
import argparse
import collections
import copy
import hashlib
import json
import random
import sys
from pathlib import Path
from zipfile import ZipFile

from lxml import etree as ET

W = "{http://schemas.openxmlformats.org/wordprocessingml/2006/main}"
W14 = "{http://schemas.microsoft.com/office/word/2010/wordml}"
A = "{http://schemas.openxmlformats.org/drawingml/2006/main}"
NS = {"w": W[1:-1]}
RUN_PROPERTIES = ("font_ascii", "font_hansi", "font_east_asia", "size_halfpt", "bold", "italic")
PARA_PROPERTIES = ("alignment", "line_spacing", "first_line_indent")


def digest(data):
    return hashlib.sha256(data).hexdigest()


def save_json(path, value):
    Path(path).write_text(json.dumps(value, ensure_ascii=False, indent=2), encoding="utf-8")


def val(node, default=None):
    return node.get(W + "val", default) if node is not None else default


def enabled(node):
    return val(node, "1").lower() not in ("0", "false", "off", "no")


def owned_runs(paragraph):
    return [r for r in paragraph.iter(W + "r") if next(r.iterancestors(W + "p"), None) is paragraph]


def run_text(run):
    return "".join(n.text or "" if n.tag == W + "t" else "\t" if n.tag == W + "tab" else "\n" for n in run.iter() if n.tag in (W + "t", W + "tab", W + "br", W + "cr"))


def font_name(name):
    if name is None:
        return None
    aliases = {"simsun": "宋体", "simhei": "黑体", "kaiti": "楷体", "fangsong": "仿宋"}
    return aliases.get(name.casefold(), name.casefold() if name.isascii() else name)


def applicable_text(text, prop):
    if prop == "font_ascii":
        return "".join(c for c in text if 33 <= ord(c) <= 126)
    if prop == "font_hansi":
        return "".join(c for c in text if 0xA0 <= ord(c) <= 0x2FF and not c.isspace())
    if prop == "font_east_asia":
        return "".join(c for c in text if 0x2E80 <= ord(c) <= 0x9FFF or 0xAC00 <= ord(c) <= 0xD7AF or 0xF900 <= ord(c) <= 0xFAFF or 0xFF00 <= ord(c) <= 0xFFEF)
    return text


class Document:
    def __init__(self, path):
        self.path = Path(path).resolve()
        self.sha256 = digest(self.path.read_bytes())
        with ZipFile(self.path) as archive:
            self.parts = {n: archive.read(n) for n in archive.namelist()}
        self.root = ET.fromstring(self.parts["word/document.xml"])
        self.styles_root = ET.fromstring(self.parts.get("word/styles.xml", ('<w:styles xmlns:w="' + NS["w"] + '"/>').encode()))
        self.styles = {n.get(W + "styleId"): n for n in self.styles_root.findall(W + "style")}
        self.default_style = next((n.get(W + "styleId") for n in self.styles.values() if n.get(W + "type") == "paragraph" and n.get(W + "default") in ("1", "true")), None)
        self.theme = ET.fromstring(self.parts["word/theme/theme1.xml"]) if "word/theme/theme1.xml" in self.parts else None
        self.paragraphs = self.root.findall(".//w:body//w:p", NS)
        counts = collections.Counter(p.get(W14 + "paraId") for p in self.paragraphs)
        self.nodes = []
        for index, paragraph in enumerate(self.paragraphs):
            identity = paragraph.get(W14 + "paraId")
            text = "".join(run_text(r) for r in owned_runs(paragraph))
            key = "p:" + identity if identity and counts[identity] == 1 else "text:" + digest(text.encode())
            self.nodes.append({"key": key, "para_id": identity, "index": index, "text": text, "text_sha256": digest(text.encode()), "style_id": val(paragraph.find("w:pPr/w:pStyle", NS), self.default_style), "in_table": any(a.tag == W + "tc" for a in paragraph.iterancestors())})
        self._style_cache = {}

    def chain(self, style_id):
        chain, seen = [], set()
        while style_id:
            if style_id in seen or style_id not in self.styles:
                return [], "cycle_or_missing:" + style_id
            seen.add(style_id)
            node = self.styles[style_id]
            chain.append(node)
            style_id = val(node.find(W + "basedOn"))
        return list(reversed(chain)), "resolved"

    def base_format(self, style_id):
        if style_id in self._style_cache:
            return copy.deepcopy(self._style_cache[style_id])
        paragraph, run = {}, {}
        self.apply_ppr(paragraph, self.styles_root.find("w:docDefaults/w:pPrDefault/w:pPr", NS))
        self.apply_rpr(run, self.styles_root.find("w:docDefaults/w:rPrDefault/w:rPr", NS), False)
        chain, state = self.chain(style_id)
        for style in chain:
            self.apply_ppr(paragraph, style.find(W + "pPr"))
            self.apply_rpr(run, style.find(W + "rPr"), True)
        value = (paragraph, run, state)
        self._style_cache[style_id] = copy.deepcopy(value)
        return value

    @staticmethod
    def apply_ppr(target, ppr):
        if ppr is None:
            return
        for name in ("jc",):
            node = ppr.find(W + name)
            if node is not None:
                target[name] = val(node)
        for element in ("spacing", "ind"):
            node = ppr.find(W + element)
            if node is not None:
                for key, value in node.attrib.items():
                    target[element + "." + ET.QName(key).localname] = value

    @staticmethod
    def apply_rpr(target, rpr, toggle):
        if rpr is None:
            return
        fonts = rpr.find(W + "rFonts")
        if fonts is not None:
            for slot, theme_slot in (("ascii", "asciiTheme"), ("hAnsi", "hAnsiTheme"), ("eastAsia", "eastAsiaTheme"), ("cs", "cstheme")):
                if W + slot in fonts.attrib or W + theme_slot in fonts.attrib:
                    target.pop("font." + slot, None)
                    target.pop("font." + theme_slot, None)
            for key, value in fonts.attrib.items():
                target["font." + ET.QName(key).localname] = value
        size = rpr.find(W + "sz")
        if size is not None:
            target["size_halfpt"] = val(size)
        for tag, prop in (("b", "bold"), ("i", "italic")):
            node = rpr.find(W + tag)
            if node is not None:
                if toggle:
                    if enabled(node):
                        target[prop] = not target.get(prop, False)
                else:
                    target[prop] = enabled(node)

    def resolve_font(self, state, slot):
        theme_key = {"ascii": "asciiTheme", "hAnsi": "hAnsiTheme", "eastAsia": "eastAsiaTheme"}[slot]
        token = state.get("font." + theme_key)
        if token:
            family = "majorFont" if token.startswith("major") else "minorFont" if token.startswith("minor") else None
            if self.theme is None or family is None:
                return {"unresolved_theme": token}
            scheme = self.theme.find(".//" + A + family)
            part = "ea" if slot == "eastAsia" else "latin"
            face = scheme.find(A + part) if scheme is not None else None
            name = face.get("typeface") if face is not None else None
            if not name and slot == "eastAsia" and scheme is not None:
                face = next((n for n in scheme.findall(A + "font") if n.get("script") == "Hans"), None)
                name = face.get("typeface") if face is not None else None
            return font_name(name) if name else {"unresolved_theme": token}
        return font_name(state.get("font." + slot))

    def snapshot(self):
        values = []
        for node, paragraph in zip(self.nodes, self.paragraphs):
            if not node["text"].strip():
                continue
            pstate, rbase, chain_state = self.base_format(node["style_id"])
            self.apply_ppr(pstate, paragraph.find(W + "pPr"))
            alignment = pstate.get("jc")
            alignment = {"start": "left", "end": "right"}.get(alignment, alignment)
            line = pstate.get("spacing.line")
            indent = None
            for key, kind in (("ind.hangingChars", "hanging_chars"), ("ind.hanging", "hanging_twips"), ("ind.firstLineChars", "first_line_chars"), ("ind.firstLine", "first_line_twips")):
                if key in pstate:
                    indent = {"kind": kind, "value": pstate[key]}
                    break
            props = {"alignment": alignment, "line_spacing": {"value": line, "rule": pstate.get("spacing.lineRule", "auto")} if line is not None else None, "first_line_indent": indent}
            for prop in RUN_PROPERTIES:
                props[prop] = []
            for run in owned_runs(paragraph):
                text = run_text(run)
                if not text:
                    continue
                state = copy.deepcopy(rbase)
                character_style = val(run.find("w:rPr/w:rStyle", NS))
                char_chain, char_state = self.chain(character_style)
                for style in char_chain:
                    self.apply_rpr(state, style.find(W + "rPr"), True)
                self.apply_rpr(state, run.find(W + "rPr"), False)
                current = {"font_ascii": self.resolve_font(state, "ascii"), "font_hansi": self.resolve_font(state, "hAnsi"), "font_east_asia": self.resolve_font(state, "eastAsia"), "size_halfpt": state.get("size_halfpt"), "bold": state.get("bold", False), "italic": state.get("italic", False)}
                if char_state != "resolved":
                    current = {key: {"unresolved_style": character_style} for key in RUN_PROPERTIES}
                for prop, value in current.items():
                    rendered_text = applicable_text(text, prop)
                    if not rendered_text:
                        continue
                    spans = props[prop]
                    if spans and spans[-1]["value"] == value:
                        spans[-1]["text"] += rendered_text
                    else:
                        spans.append({"text": rendered_text, "value": value})
            values.append({**node, "style_chain_state": chain_state, "format": props})
        return values


def compare_documents(expected_path, actual_path, manifest=None, input_path=None):
    expected, actual = Document(expected_path), Document(actual_path)
    original, output = expected.snapshot(), actual.snapshot()
    by_key = collections.defaultdict(list)
    for node in output:
        by_key[node["key"]].append(node)
    diffs, unassessed, location = [], [], {}
    def known(value):
        if value is None:
            return False
        if isinstance(value, dict):
            return not any(k.startswith("unresolved_") for k in value) and all(known(v) for v in value.values())
        if isinstance(value, list):
            return all(known(v) for v in value)
        return True
    for node in original:
        candidates = by_key[node["key"]]
        if len(candidates) != 1 or candidates[0]["text"] != node["text"]:
            diffs.append({"paragraph": node["key"], "property": "content_or_identity", "expected": node["text"], "actual": [n["text"] for n in candidates]})
            continue
        got = candidates[0]
        location[node["key"]] = got
        for prop, want in node["format"].items():
            if got["format"][prop] != want:
                entry = {"paragraph": node["key"], "index": node["index"], "text_preview": node["text"][:100], "property": prop, "expected": want, "actual": got["format"][prop]}
                (diffs if known(want) else unassessed).append(entry)
    original_keys = collections.Counter(n["key"] for n in original)
    for key, candidates in by_key.items():
        if len(candidates) > original_keys[key]:
            diffs.append({"paragraph": key, "property": "content_or_identity", "expected": original_keys[key], "actual": len(candidates), "reason": "extra_or_duplicated_output_paragraph"})
    if [(n["key"], n["text"]) for n in original] != [(n["key"], n["text"]) for n in output]:
        diffs.append({"paragraph": "document", "property": "content_or_identity", "reason": "ordered_nonempty_paragraph_sequence_changed"})
    atoms = []
    changed = set()
    if manifest:
        if manifest["source"]["sha256"] != expected.sha256:
            raise ValueError("manifest is bound to another gold document")
        if input_path and Document(input_path).sha256 != manifest["mutated"]["sha256"]:
            raise ValueError("manifest does not bind the supplied damaged input")
        original_by_key = {n["key"]: n for n in original}
        for atom in manifest["mutations"]:
            identity = (atom["paragraph"], atom["property"])
            if identity in changed:
                raise ValueError("manifest repeats a format atom: " + str(identity))
            gold_node = original_by_key.get(atom["paragraph"])
            if gold_node is None or atom["expected"] != gold_node["format"].get(atom["property"]):
                raise ValueError("manifest expected atom differs from fresh gold oracle; regenerate measurement case: " + str(identity))
            got = location.get(atom["paragraph"])
            value = got["format"][atom["property"]] if got else None
            atoms.append({**atom, "actual": value, "recovered": value == atom["expected"]})
            changed.add(identity)
    untouched = [d for d in diffs if (d["paragraph"], d["property"]) not in changed]
    return {"scope": "single_gold_seeded_known_format_atoms_not_production_accuracy", "expected": {"path": str(expected.path), "sha256": expected.sha256}, "actual": {"path": str(actual.path), "sha256": actual.sha256}, "expected_nonempty_paragraphs": len(original), "actual_nonempty_paragraphs": len(output), "mutation_atoms": {"recovered": sum(a["recovered"] for a in atoms), "total": len(atoms)}, "format_difference_count": len(diffs), "untouched_property_difference_count": len(untouched), "format_differences": diffs, "mutation_results": atoms, "untouched_property_differences": untouched, "unassessed_property_changes": unassessed, "content_or_identity_failures": [d for d in diffs if d["property"] == "content_or_identity"], "passed": not diffs, "production_accuracy_claim": False}


def ensure_child(parent, tag, first=False):
    child = parent.find(W + tag)
    if child is None:
        child = ET.Element(W + tag)
        parent.insert(0, child) if first else parent.append(child)
    return child


def set_property(paragraph, prop, value):
    if prop in PARA_PROPERTIES:
        ppr = ensure_child(paragraph, "pPr", True)
        if prop == "alignment":
            ensure_child(ppr, "jc").set(W + "val", value)
        elif prop == "line_spacing":
            spacing = ensure_child(ppr, "spacing")
            spacing.set(W + "line", value["value"])
            spacing.set(W + "lineRule", value["rule"])
        else:
            indent = ensure_child(ppr, "ind")
            for key in ("firstLine", "firstLineChars", "hanging", "hangingChars"):
                indent.attrib.pop(W + key, None)
            indent.set(W + "firstLineChars", value["value"])
        return
    for run in owned_runs(paragraph):
        if not run_text(run):
            continue
        rpr = ensure_child(run, "rPr", True)
        if prop.startswith("font_"):
            slot = {"font_ascii": "ascii", "font_hansi": "hAnsi", "font_east_asia": "eastAsia"}[prop]
            fonts = ensure_child(rpr, "rFonts")
            fonts.attrib.pop(W + {"ascii": "asciiTheme", "hAnsi": "hAnsiTheme", "eastAsia": "eastAsiaTheme"}[slot], None)
            fonts.set(W + slot, value)
        elif prop == "size_halfpt":
            ensure_child(rpr, "sz").set(W + "val", value)
        else:
            ensure_child(rpr, "b" if prop == "bold" else "i").set(W + "val", "1" if value else "0")


def prepare(source_path, output_dir, seed, count):
    source = Document(source_path)
    out = Path(output_dir).resolve()
    if out.exists():
        raise ValueError("output directory must not exist")
    original = source.snapshot()
    candidates = [n for n in original if not n["in_table"] and len(n["text"].strip()) >= 4 and n["style_id"] in ("0zw", "0bt1", "0bt2", "0bt3", "0tbw", "TOC1", "TOC2", "TOC3") and n["style_chain_state"] == "resolved"]
    rng = random.Random(seed)
    rng.shuffle(candidates)
    selected = candidates[:count]
    mutations = []
    for node in selected:
        options = []
        for prop in ("alignment", "line_spacing", "first_line_indent", "size_halfpt", "font_east_asia", "font_ascii", "bold"):
            value = node["format"][prop]
            if prop in RUN_PROPERTIES:
                if len(value) != 1 or value[0]["value"] is None or isinstance(value[0]["value"], dict):
                    continue
                value = value[0]["value"]
            if value is not None:
                options.append((prop, value))
        rng.shuffle(options)
        for prop, old in options[:2]:
            if prop == "alignment":
                value = "right" if old != "right" else "center"
            elif prop == "line_spacing":
                value = {"value": "680", "rule": "exact"} if old != {"value": "680", "rule": "exact"} else {"value": "300", "rule": "auto"}
            elif prop == "first_line_indent":
                value = {"kind": "first_line_chars", "value": "400" if old.get("value") != "400" else "100"}
            elif prop == "size_halfpt":
                value = "40" if old != "40" else "18"
            elif prop.startswith("font_"):
                value = "楷体" if prop == "font_east_asia" and old != "楷体" else "Arial" if old != "arial" else "Courier New"
            else:
                value = not old
            set_property(source.paragraphs[node["index"]], prop, value)
            mutations.append({"paragraph": node["key"], "index": node["index"], "para_id": node["para_id"], "style_id": node["style_id"], "text_sha256": node["text_sha256"], "text_preview": node["text"][:100], "property": prop, "expected": node["format"][prop], "damaged_requested": value})
    if not mutations:
        raise ValueError("no supported uniform, known format properties found")
    out.mkdir(parents=True)
    target = out / "damaged.docx"
    with ZipFile(source.path) as archive, ZipFile(target, "w") as dest:
        for info in archive.infolist():
            data = ET.tostring(source.root, encoding="UTF-8", xml_declaration=True, standalone=True) if info.filename == "word/document.xml" else archive.read(info.filename)
            dest.writestr(info, data)
    damaged = Document(target)
    after = {n["key"]: n for n in damaged.snapshot()}
    for atom in mutations:
        atom["damaged"] = after[atom["paragraph"]]["format"][atom["property"]]
        if atom["expected"] == atom["damaged"]:
            raise ValueError("requested mutation did not change effective format: " + str(atom))
    before_text = [(n["key"], n["text"]) for n in original]
    after_text = [(n["key"], n["text"]) for n in damaged.snapshot()]
    if before_text != after_text:
        raise ValueError("mutation altered visible content")
    preserved = {name: digest(data) for name, data in source.parts.items() if name != "word/document.xml"}
    if any(digest(damaged.parts[name]) != sha for name, sha in preserved.items()):
        raise ValueError("mutation altered non-document parts")
    manifest = {"version": "cq-gold-format-feedback-v1", "seed": seed, "source": {"path": str(source.path), "sha256": source.sha256}, "mutated": {"path": str(target), "sha256": damaged.sha256}, "selected_paragraphs": len(selected), "mutations": mutations, "non_document_parts_preserved": preserved, "content_preserved": True, "oracle_properties": list(PARA_PROPERTIES + RUN_PROPERTIES), "production_accuracy_claim": False}
    save_json(out / "manifest.json", manifest)
    save_json(out / "damage-diff.json", compare_documents(source.path, target, manifest, target))
    return manifest


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    sub = parser.add_subparsers(dest="command", required=True)
    inventory = sub.add_parser("inventory")
    inventory.add_argument("--source", required=True)
    inventory.add_argument("--out", required=True)
    damage = sub.add_parser("prepare")
    damage.add_argument("--source", required=True)
    damage.add_argument("--out", required=True)
    damage.add_argument("--seed", type=int, required=True)
    damage.add_argument("--paragraphs", type=int, default=60)
    compare = sub.add_parser("compare")
    compare.add_argument("--expected", required=True)
    compare.add_argument("--actual", required=True)
    compare.add_argument("--input")
    compare.add_argument("--manifest")
    compare.add_argument("--out", required=True)
    compare.add_argument("--assert-recovered", action="store_true")
    args = parser.parse_args()
    if args.command == "inventory":
        source = Document(args.source)
        snapshot = source.snapshot()
        save_json(args.out, {"path": str(source.path), "sha256": source.sha256, "paragraphs": snapshot, "style_chains": {key: {"state": source.chain(key)[1], "chain": [n.get(W + "styleId") for n in source.chain(key)[0]]} for key in source.styles}})
        print(json.dumps({"paragraphs": len(source.paragraphs), "nonempty": len(snapshot), "sha256": source.sha256}))
    elif args.command == "prepare":
        result = prepare(args.source, args.out, args.seed, args.paragraphs)
        print(json.dumps({"seed": result["seed"], "selected_paragraphs": result["selected_paragraphs"], "mutation_atoms": len(result["mutations"]), "docx": result["mutated"]["path"]}, ensure_ascii=False))
    else:
        manifest = json.loads(Path(args.manifest).read_text(encoding="utf-8")) if args.manifest else None
        result = compare_documents(args.expected, args.actual, manifest, args.input)
        save_json(args.out, result)
        print(json.dumps({k: result[k] for k in ("mutation_atoms", "format_difference_count", "untouched_property_difference_count", "passed")}, ensure_ascii=False))
        if args.assert_recovered and (result["mutation_atoms"]["recovered"] != result["mutation_atoms"]["total"] or result["untouched_property_difference_count"]):
            return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
