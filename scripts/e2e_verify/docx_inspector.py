# -*- coding: utf-8 -*-
"""纯标准库 OOXML / DOCX 结构与安全性检查器。

基于 zipfile 与 xml.etree.ElementTree，实现不透明盒产物校验：
1. ZIP 容器完整性与路径穿越检查。
2. 必需部件校验（[Content_Types].xml 与 word/document.xml）。
3. 安全检查（无 word/vbaproject.bin 宏、无 word/activex/、无 <!DOCTYPE / <!ENTITY）。
4. 全量 XML / .rels 成员解析验证与正文段落文本抽取。
5. 可选样式定义（word/styles.xml）、节属性（w:sectPr）与页眉页脚部件识别。
"""

from dataclasses import dataclass, field
import io
from typing import Dict, List, Optional
import xml.etree.ElementTree as ET
import zipfile
import zlib


W_NS = "http://schemas.openxmlformats.org/wordprocessingml/2006/main"
W_PREFIX = f"{{{W_NS}}}"


def _contains_unsafe_xml_dtd(raw_xml: bytes) -> bool:
    """检测 XML 字节流是否包含 <!DOCTYPE 或 <!ENTITY（覆盖 UTF-8 及 UTF-16 LE/BE 含/无 BOM）。"""
    upper_raw = raw_xml.upper()
    if b"<!DOCTYPE" in upper_raw or b"<!ENTITY" in upper_raw:
        return True

    # 覆盖 UTF-16 LE / BE 字节特征（含无 BOM 情况）
    collapsed = raw_xml.replace(b"\x00", b"").upper()
    if b"<!DOCTYPE" in collapsed or b"<!ENTITY" in collapsed:
        return True

    for encoding in ("utf-8", "utf-16", "utf-16-le", "utf-16-be"):
        try:
            decoded = raw_xml.decode(encoding)
        except UnicodeDecodeError:
            continue
        upper_text = decoded.upper()
        if "<!DOCTYPE" in upper_text or "<!ENTITY" in upper_text:
            return True
    return False


@dataclass
class DocxInspectionReport:
    """DOCX 检查结果详情。"""

    valid_zip: bool = False
    is_valid_ooxml: bool = False
    has_content_types: bool = False
    has_document_xml: bool = False
    has_styles_xml: bool = False
    has_header_or_footer: bool = False
    has_sect_pr: bool = False
    paragraph_count: int = 0
    non_empty_paragraph_count: int = 0
    text_char_count: int = 0
    sample_text: str = ""
    style_ids: List[str] = field(default_factory=list)
    member_count: int = 0
    errors: List[str] = field(default_factory=list)


def inspect_docx_bytes(data: bytes, *, require_non_empty_text: bool = True) -> DocxInspectionReport:
    """解析内存中的 DOCX 字节流并返回结构化核验报告。"""
    report = DocxInspectionReport()
    if not data:
        report.errors.append("empty docx bytes")
        return report

    buf = io.BytesIO(data)
    if not zipfile.is_zipfile(buf):
        report.errors.append("payload is not a valid zip archive")
        return report

    buf.seek(0)
    try:
        with zipfile.ZipFile(buf, "r") as zf:
            corrupt = zf.testzip()
            if corrupt is not None:
                report.errors.append(f"corrupt zip member: {corrupt}")
                return report
            report.valid_zip = True

            names = zf.namelist()
            report.member_count = len(names)
            lower_map: Dict[str, str] = {name.lower(): name for name in names}

            # 1. 路径穿越与高危部件检测
            for name in names:
                norm = name.replace("\\", "/")
                if norm.startswith("/") or ".." in norm.split("/"):
                    report.errors.append(f"unsafe zip member path: {name}")
                lower = norm.lower()
                if lower == "word/vbaproject.bin" or lower.startswith("word/activex/"):
                    report.errors.append(f"forbidden macro/activex part: {name}")

            # 2. OOXML 必需部件校验（对齐 internal/core/ooxmlpkg/validate.go）
            report.has_content_types = "[content_types].xml" in lower_map
            report.has_document_xml = "word/document.xml" in lower_map
            report.has_styles_xml = "word/styles.xml" in lower_map
            report.has_header_or_footer = any(
                k.startswith("word/header") or k.startswith("word/footer")
                for k in lower_map
            )

            if not report.has_content_types:
                report.errors.append("missing required part: [Content_Types].xml")
            if not report.has_document_xml:
                report.errors.append("missing required part: word/document.xml")

            # 3. 验证所有 XML 与 .rels 部件均可正常解析且不含 XXE/DOCTYPE
            for name in names:
                lower = name.lower()
                if not (lower.endswith(".xml") or lower.endswith(".rels")):
                    continue
                raw_xml = zf.read(name)
                if _contains_unsafe_xml_dtd(raw_xml):
                    report.errors.append(f"unsafe XML DTD/ENTITY in {name}")
                    continue
                try:
                    ET.fromstring(raw_xml)
                except ET.ParseError as exc:
                    report.errors.append(f"xml parse error in {name}: {exc}")

            # 4. 深入检查 word/document.xml 正文与节属性
            if report.has_document_xml:
                doc_name = lower_map["word/document.xml"]
                try:
                    doc_root = ET.fromstring(zf.read(doc_name))
                    paragraphs = doc_root.findall(f".//{W_PREFIX}p")
                    report.paragraph_count = len(paragraphs)
                    texts: List[str] = []
                    non_empty = 0
                    for p in paragraphs:
                        p_texts = [t.text for t in p.findall(f".//{W_PREFIX}t") if t.text]
                        joined = "".join(p_texts).strip()
                        if joined:
                            non_empty += 1
                            texts.append(joined)
                    report.non_empty_paragraph_count = non_empty
                    full_text = "\n".join(texts)
                    report.text_char_count = len(full_text)
                    report.sample_text = full_text[:200]
                    report.has_sect_pr = doc_root.find(f".//{W_PREFIX}sectPr") is not None
                    if require_non_empty_text and report.non_empty_paragraph_count == 0:
                        report.errors.append("word/document.xml contains no non-empty text paragraphs")
                except ET.ParseError:
                    # 上一步已记录 parse error
                    pass

            # 5. 解析可选样式表
            if report.has_styles_xml:
                styles_name = lower_map["word/styles.xml"]
                try:
                    styles_root = ET.fromstring(zf.read(styles_name))
                    for st in styles_root.findall(f"{W_PREFIX}style"):
                        sid = st.attrib.get(f"{W_PREFIX}styleId") or st.attrib.get("styleId")
                        if sid:
                            report.style_ids.append(sid)
                except ET.ParseError:
                    pass
    except (zipfile.BadZipFile, zlib.error, EOFError, RuntimeError) as exc:
        report.errors.append(f"bad or unreadable zip file: {exc}")
        return report

    report.is_valid_ooxml = (
        report.valid_zip
        and report.has_content_types
        and report.has_document_xml
        and len(report.errors) == 0
    )
    return report


def assert_valid_docx_bytes(
    data: bytes,
    *,
    require_non_empty_text: bool = True,
    context_label: str = "docx",
) -> DocxInspectionReport:
    """校验 DOCX 字节流，不合法时抛出携带具体原因的 AssertionError。"""
    report = inspect_docx_bytes(data, require_non_empty_text=require_non_empty_text)
    if not report.is_valid_ooxml:
        raise AssertionError(
            f"{context_label} OOXML 校验失败: {'; '.join(report.errors) or 'unknown error'}"
        )
    return report
