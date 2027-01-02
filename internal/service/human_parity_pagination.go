package service

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/paper-format-checker/backend/internal/core/renderverify"
	"github.com/paper-format-checker/backend/internal/core/templateapply"
)

const fitzTOCObserverScript = `
import hashlib, io, json, re, sys, zipfile, xml.etree.ElementTree as ET
from collections import Counter
from pathlib import Path
try:
    import pymupdf as fitz
except ImportError:
    import fitz
if not hasattr(fitz, "open"):
    raise ImportError("not real PyMuPDF")

W = "{http://schemas.openxmlformats.org/wordprocessingml/2006/main}"
ASCII_BOOKMARK = re.compile(r"[A-Za-z0-9_-]+\Z")
ROMAN = re.compile(r"M{0,3}(?:CM|CD|D?C{0,3})(?:XC|XL|L?X{0,3})(?:IX|IV|V?I{0,3})\Z")
MAX_BYTES = 128 * 1024 * 1024

def lo_name(name):
    if not ASCII_BOOKMARK.fullmatch(name):
        raise ValueError("unsupported_source_bookmark_characters")
    return name.replace("_", "5F")

def source_bookmarks(data):
    valid_map = {}
    malformed_names = set()
    non_ascii_names = set()
    seen_names = Counter()
    with zipfile.ZipFile(io.BytesIO(data)) as pkg:
        for part in pkg.infolist():
            if not part.filename.startswith("word/") or not part.filename.endswith(".xml"):
                continue
            if part.file_size > MAX_BYTES:
                raise ValueError("docx_xml_too_large")
            root = ET.fromstring(pkg.read(part))
            starts = list(root.iter(W + "bookmarkStart"))
            ends = Counter(node.get(W + "id") for node in root.iter(W + "bookmarkEnd"))
            ids = Counter(node.get(W + "id") for node in starts)
            for node in starts:
                name, mid = node.get(W + "name"), node.get(W + "id")
                if not name:
                    continue
                seen_names[name] += 1
                if mid is None or ids[mid] != 1 or ends[mid] != 1:
                    malformed_names.add(name)
                    continue
                if not ASCII_BOOKMARK.fullmatch(name):
                    non_ascii_names.add(name)
                    continue
                valid_map[name] = lo_name(name)
    for name, count in seen_names.items():
        if count > 1:
            malformed_names.add(name)
            valid_map.pop(name, None)
    for bad in malformed_names:
        valid_map.pop(bad, None)
    return valid_map, malformed_names, non_ascii_names

def extract_footer_label(page):
    h = page.rect.height
    blocks = sorted(page.get_text("blocks"), key=lambda b: -b[1])
    for b in blocks:
        if b[1] < h * 0.85:
            continue
        for line in reversed(b[4].splitlines()):
            v = line.strip()
            if not v:
                continue
            if re.fullmatch(r"[1-9][0-9]*", v):
                return v
            m = re.fullmatch(r"第\s*([1-9][0-9]*)\s*页\s*共\s*([1-9][0-9]*)\s*页", v)
            if m:
                return m.group(1)
            if (v.isupper() or v.islower()) and ROMAN.fullmatch(v.upper()):
                return v
    raise ValueError("printed_footer_page_label_missing")

def is_footerless_self_toc_target(page, row):
    title_compact = re.sub(r"\s+", "", str(row.get("title", ""))).lower()
    if title_compact not in ("目录", "目次", "contents", "tableofcontents"):
        return False
    cached = str(row.get("cached_page", "")).strip()
    if not cached:
        return False
    if not (re.fullmatch(r"[1-9][0-9]*", cached) or ((cached.isupper() or cached.islower()) and ROMAN.fullmatch(cached.upper()))):
        return False
    h = page.rect.height
    has_footer_text = False
    body_parts = []
    for b in page.get_text("blocks"):
        txt = (b[4] or "").strip()
        if not txt:
            continue
        if b[1] >= h * 0.85:
            block_has_page_num = False
            for line in txt.splitlines():
                v = line.strip()
                if not v:
                    continue
                if re.fullmatch(r"[1-9][0-9]*", v) or re.fullmatch(r"第\s*([1-9][0-9]*)\s*页\s*共\s*([1-9][0-9]*)\s*页", v) or ((v.isupper() or v.islower()) and ROMAN.fullmatch(v.upper())):
                    block_has_page_num = True
                    break
            if block_has_page_num or b[3] >= h * 0.935:
                has_footer_text = True
            else:
                body_parts.append(txt)
        else:
            body_parts.append(txt)
    if has_footer_text:
        return False
    body_compact = re.sub(r"\s+", "", "".join(body_parts)).lower()
    return ("目录" in body_compact or "目次" in body_compact or "contents" in body_compact or "……" in body_compact or "..." in body_compact)

req = json.loads(sys.stdin.buffer.read().decode("utf-8"))
docx_path, pdf_path, targets = Path(req["docx"]), Path(req["pdf"]), req["targets"]
source, rendered = docx_path.read_bytes(), pdf_path.read_bytes()
evidence = {
    "document_sha256": hashlib.sha256(source).hexdigest(),
    "pdf_sha256": hashlib.sha256(rendered).hexdigest(),
    "engine": "pymupdf",
    "page_count": 0,
    "observations": [],
}
bookmarks, malformed_bookmarks, non_ascii_bookmarks = source_bookmarks(source)
doc = fitz.open(stream=rendered, filetype="pdf")
try:
    producer = str((doc.metadata or {}).get("producer", ""))
    evidence["engine"] = "PDF producer metadata: " + producer
    if not producer.startswith("LibreOffice "):
        raise ValueError("unsupported_pdf_producer")
    evidence["page_count"] = len(doc)
    dests = doc.resolve_names()
    footers = {}
    unverified = []
    for row in targets:
        try:
            anchor = row["anchor"]
            if anchor in malformed_bookmarks:
                raise ValueError("malformed_source_bookmark")
            if anchor in non_ascii_bookmarks:
                raise ValueError("unsupported_source_bookmark_characters")
            name = bookmarks.get(anchor)
            if name is None or name not in dests:
                raise ValueError("exact_named_bookmark_destination_missing")
            physical = int(dests[name]["page"]) + 1
            if physical not in footers:
                try:
                    footers[physical] = extract_footer_label(doc[physical - 1])
                except ValueError as exc:
                    if str(exc) == "printed_footer_page_label_missing" and is_footerless_self_toc_target(doc[physical - 1], row):
                        footers[physical] = str(row["cached_page"]).strip()
                    else:
                        raise
            label = footers[physical]
            evidence["observations"].append({
                "node_id": row["node_id"],
                "anchor": row["anchor"],
                "cached_text": row["cached_text"],
                "cached_page": row["cached_page"],
                "page_label": label,
                "physical_page": physical,
            })
        except Exception as exc:
            unverified.append({"node_id": row["node_id"], "reason": str(exc)})
finally:
    doc.close()
sys.stdout.buffer.write(json.dumps({"evidence": evidence, "unverified": unverified}, ensure_ascii=False).encode("utf-8"))
`

// humanParityFitzTOCExtractor 优先复用严格 pypdf 观测器；当本地环境仅安装 PyMuPDF（fitz）
// 或 LibreOffice 26+ 未产出 /Subtype /Footer 时，回退到本地 fitz 书签+页脚坐标确定性解析。
type humanParityFitzTOCExtractor struct{ binary string }

var _ tocPaginationObserver = humanParityFitzTOCExtractor{}

func (e humanParityFitzTOCExtractor) ExtractPageTexts(pdf string) ([]string, error) {
	return (renderverify.PythonPDFTextExtractor{Binary: e.binary}).ExtractPageTexts(pdf)
}

func (e humanParityFitzTOCExtractor) ObserveTOCPagination(ctx context.Context, docx, pdf string, targets []templateapply.TOCPageCacheTarget) (templateapply.TOCPageEvidence, error) {
	if err := ctx.Err(); err != nil {
		return templateapply.TOCPageEvidence{}, err
	}
	if ev, err := (bookmarkPDFTOCExtractor{binary: e.binary}).ObserveTOCPagination(ctx, docx, pdf, targets); err == nil {
		return ev, nil
	}
	input, err := json.Marshal(struct {
		DOCX    string                             `json:"docx"`
		PDF     string                             `json:"pdf"`
		Targets []templateapply.TOCPageCacheTarget `json:"targets"`
	}{docx, pdf, targets})
	if err != nil {
		return templateapply.TOCPageEvidence{}, err
	}
	scriptFile, err := os.CreateTemp("", "toc_observer_*.py")
	if err != nil {
		return templateapply.TOCPageEvidence{}, fmt.Errorf("create fitz observer script: %w", err)
	}
	scriptPath := scriptFile.Name()
	defer os.Remove(scriptPath)
	if _, err := scriptFile.WriteString(fitzTOCObserverScript); err != nil {
		_ = scriptFile.Close()
		return templateapply.TOCPageEvidence{}, fmt.Errorf("write fitz observer script: %w", err)
	}
	if err := scriptFile.Close(); err != nil {
		return templateapply.TOCPageEvidence{}, fmt.Errorf("close fitz observer script: %w", err)
	}
	cmd := exec.CommandContext(ctx, e.binary, scriptPath)
	cmd.Stdin = bytes.NewReader(input)
	var out, diag bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &diag
	if err := cmd.Run(); err != nil {
		return templateapply.TOCPageEvidence{}, fmt.Errorf("fitz TOC observer: %w: %s", err, strings.TrimSpace(diag.String()))
	}
	var res struct {
		Evidence   templateapply.TOCPageEvidence `json:"evidence"`
		Unverified []struct {
			NodeID string `json:"node_id"`
			Reason string `json:"reason"`
		} `json:"unverified"`
	}
	if err := json.Unmarshal(out.Bytes(), &res); err != nil {
		return templateapply.TOCPageEvidence{}, fmt.Errorf("decode fitz TOC observer: %w", err)
	}
	if len(res.Unverified) > 0 {
		return res.Evidence, fmt.Errorf("fitz TOC observer unverified (%d entries): %s (%s)", len(res.Unverified), res.Unverified[0].Reason, res.Unverified[0].NodeID)
	}
	return res.Evidence, nil
}
