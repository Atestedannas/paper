package transplant

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
)

const (
	footnotesPart        = "word/footnotes.xml"
	footnotesRelsPart    = "word/_rels/footnotes.xml.rels"
	endnotesPart         = "word/endnotes.xml"
	endnotesRelsPart     = "word/_rels/endnotes.xml.rels"
	numberingPart        = "word/numbering.xml"
	docRelsPart          = "word/_rels/document.xml.rels"
	contentTypesPart     = "[Content_Types].xml"
	footnotesRelType     = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/footnotes"
	endnotesRelType      = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/endnotes"
	numberingRelType     = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/numbering"
	footnotesContentType = "application/vnd.openxmlformats-officedocument.wordprocessingml.footnotes+xml"
	endnotesContentType  = "application/vnd.openxmlformats-officedocument.wordprocessingml.endnotes+xml"
	numberingContentType = "application/vnd.openxmlformats-officedocument.wordprocessingml.numbering+xml"
	relsNamespace        = "http://schemas.openxmlformats.org/package/2006/relationships"
)

var (
	mergeRelElementPattern     = regexp.MustCompile(`<Relationship\b[^>]*/>`)
	mergeAttrIDPattern         = regexp.MustCompile(`\bId="(rId\d+)"`)
	mergeAttrTypePattern       = regexp.MustCompile(`\bType="([^"]+)"`)
	mergeAttrTargetPattern     = regexp.MustCompile(`\bTarget="([^"]+)"`)
	mergeAttrModePattern       = regexp.MustCompile(`\bTargetMode="([^"]+)"`)
	mergeRIDAttrPattern        = regexp.MustCompile(`\b(r:(?:id|embed|link))="(rId\d+)"`)
	mergeBookmarkStartPattern  = regexp.MustCompile(`<w:bookmarkStart\b([^>]*)/>`)
	mergeBookmarkEndPattern    = regexp.MustCompile(`<w:bookmarkEnd\b([^>]*)/>`)
	mergeBookmarkStartFullPat  = regexp.MustCompile(`<w:bookmarkStart\b([^>]*)/>|<w:bookmarkStart\b([^>]*)></w:bookmarkStart>`)
	mergeBookmarkEndFullPat    = regexp.MustCompile(`<w:bookmarkEnd\b([^>]*)/>|<w:bookmarkEnd\b([^>]*)></w:bookmarkEnd>`)
	mergeAttrWIDPattern        = regexp.MustCompile(`\bw:id="(-?\d+)"`)
	mergeFootnoteRefPattern    = regexp.MustCompile(`<w:footnoteReference\b([^>]*)/>`)
	mergeEndnoteRefPattern     = regexp.MustCompile(`<w:endnoteReference\b([^>]*)/>`)
	mergeNumIDRefPattern       = regexp.MustCompile(`<w:numId\b([^>]*\bw:val="(\d+)"[^>]*)/>`)
	mergeAbstractNumIDPattern  = regexp.MustCompile(`\bw:abstractNumId="(\d+)"`)
	mergeNumIDAttrPattern      = regexp.MustCompile(`\bw:numId="(\d+)"`)
	mergeNumRefValPattern      = regexp.MustCompile(`<w:abstractNumId\b[^>]*\bw:val="(\d+)"`)
	mergeSectPrCleanupPattern  = regexp.MustCompile(`(?s)<w:sectPr\b[^>]*>.*?</w:sectPr>|<w:sectPr\b[^>]*/>`)
	mergePreservableXMLPattern = regexp.MustCompile(`<(?:w:drawing|w:pict|mc:AlternateContent|m:oMath|m:oMathPara|w:fldChar|w:instrText|w:footnoteReference|w:endnoteReference|w:bookmarkStart|w:hyperlink|w:numPr|w:tbl)\b`)
)

type relEntry struct {
	ID         string
	Type       string
	Target     string
	TargetMode string
	Raw        string
}

// BlockContainsLosslessStructures 判断源 XML 块是否包含应整块无损迁移的精细 OOXML 结构
// （如图片、公式、动态域、脚注、尾注、书签、超链接、项目编号或原生表格）。
func BlockContainsLosslessStructures(xmlBlock string) bool {
	trimmed := strings.TrimSpace(xmlBlock)
	if trimmed == "" {
		return false
	}
	return mergePreservableXMLPattern.MatchString(trimmed)
}

// MergeSourceResourcesIntoPackage 从学生源 .docx 打开包并将其引用到的跨包资源
// 无损合并至目标模板骨架包中，同时重写 blocks 中的相关引用 ID。
func MergeSourceResourcesIntoPackage(sourceDocxPath string, dstPkg *ooxmlpkg.DocxPackage, blocks []string) ([]string, error) {
	if strings.TrimSpace(sourceDocxPath) == "" || dstPkg == nil || len(blocks) == 0 {
		return blocks, nil
	}
	srcPkg, err := ooxmlpkg.Open(sourceDocxPath)
	if err != nil {
		return nil, fmt.Errorf("open source docx for resource merge: %w", err)
	}
	return MergeSourcePackageResources(srcPkg, dstPkg, blocks)
}

// MergeSourcePackageResources 将 srcPkg 中被 xmlBlocks 引用的媒体资源、关系 rId、
// 脚注、尾注、书签 ID 与多级列表编号无损并入 dstPkg，并重写 xmlBlocks 中对应 ID（保证零冲突）。
// 公式（m:oMath/m:oMathPara）和动态域（SEQ/REF/PAGEREF/TOC）随 XML 块原样保留。
func MergeSourcePackageResources(srcPkg, dstPkg *ooxmlpkg.DocxPackage, xmlBlocks []string) ([]string, error) {
	if srcPkg == nil || dstPkg == nil || len(xmlBlocks) == 0 {
		return xmlBlocks, nil
	}
	out := append([]string(nil), xmlBlocks...)

	// 1. 剥离段落内部可能残留的旧源分节符，防止把学生原稿乱分节污染模板分节骨架
	for i, blk := range out {
		if strings.HasPrefix(strings.TrimSpace(blk), "<w:p") && strings.Contains(blk, "<w:sectPr") {
			out[i] = mergeSectPrCleanupPattern.ReplaceAllString(blk, "")
		}
	}

	// 2. 先迁移脚注与尾注内容（其内部自身也可能包含 rId 或书签），并重写引用 w:id
	var err error
	out, err = mergeNotesPart(srcPkg, dstPkg, out, footnotesPart, footnotesRelsPart, footnotesRelType, footnotesContentType, true)
	if err != nil {
		return nil, err
	}
	out, err = mergeNotesPart(srcPkg, dstPkg, out, endnotesPart, endnotesRelsPart, endnotesRelType, endnotesContentType, false)
	if err != nil {
		return nil, err
	}

	// 3. 迁移主文档关系 rId 与媒体/外部链接目标
	ridMap, err := mergeRelationshipsAndMedia(srcPkg, dstPkg, docRelsPart, out)
	if err != nil {
		return nil, err
	}
	if len(ridMap) > 0 {
		for i, blk := range out {
			out[i] = remapRIDsInXML(blk, ridMap)
		}
	}

	// 4. 先剥离跨切片截断的不成对孤立书签，再重映射成对书签 ID 防止与目标包已有书签冲突
	out = stripUnpairedBookmarksInBlocks(out)
	bookmarkMap := allocateBookmarkIDMap(dstPkg, out)
	if len(bookmarkMap) > 0 {
		for i, blk := range out {
			out[i] = remapBookmarkIDsInXML(blk, bookmarkMap)
		}
	}

	// 5. 迁移列表多级编号定义 (numId -> abstractNumId) 并重写引用 numId
	numMap, err := mergeNumberingDefinitions(srcPkg, dstPkg, out)
	if err != nil {
		return nil, err
	}
	if len(numMap) > 0 {
		for i, blk := range out {
			out[i] = remapNumIDsInXML(blk, numMap)
		}
	}

	return out, nil
}

// MergeFrontMatterPackageResources 将模板包 srcPkg 中被 xmlBlocks（封面校徽、校名图、声明页等）
// 引用的媒体资源、关系 rId、书签 ID 与编号定义无损并入学生包 dstPkg，并重写 xmlBlocks 中的引用 ID。
// 与 MergeSourcePackageResources 不同之处在于：保留封面/声明块内显式分节符，不强制剥离 <w:sectPr>。
func MergeFrontMatterPackageResources(srcPkg, dstPkg *ooxmlpkg.DocxPackage, xmlBlocks []string) ([]string, error) {
	if srcPkg == nil || dstPkg == nil || len(xmlBlocks) == 0 {
		return xmlBlocks, nil
	}
	out := append([]string(nil), xmlBlocks...)

	// 1. 迁移主文档关系 rId 与媒体/外部链接目标（自动避让同名 media 并补充 Content_Types）
	ridMap, err := mergeRelationshipsAndMedia(srcPkg, dstPkg, docRelsPart, out)
	if err != nil {
		return nil, err
	}
	if len(ridMap) > 0 {
		for i, blk := range out {
			out[i] = remapRIDsInXML(blk, ridMap)
		}
	}

	// 2. 先剥离跨切片截断的不成对孤立书签，再重映射成对书签 ID 防止与目标包已有书签冲突
	out = stripUnpairedBookmarksInBlocks(out)
	bookmarkMap := allocateBookmarkIDMap(dstPkg, out)
	if len(bookmarkMap) > 0 {
		for i, blk := range out {
			out[i] = remapBookmarkIDsInXML(blk, bookmarkMap)
		}
	}

	// 3. 迁移列表多级编号定义 (numId -> abstractNumId) 并重写引用 numId
	numMap, err := mergeNumberingDefinitions(srcPkg, dstPkg, out)
	if err != nil {
		return nil, err
	}
	if len(numMap) > 0 {
		for i, blk := range out {
			out[i] = remapNumIDsInXML(blk, numMap)
		}
	}

	return out, nil
}

func mergeRelationshipsAndMedia(srcPkg, dstPkg *ooxmlpkg.DocxPackage, relsPath string, xmlBlocks []string) (map[string]string, error) {
	neededRIDs := collectReferencedRIDs(xmlBlocks)
	if len(neededRIDs) == 0 {
		return nil, nil
	}
	srcRelsBytes, ok := srcPkg.Get(relsPath)
	if !ok {
		return nil, nil
	}
	srcRels := parseRelEntries(string(srcRelsBytes))
	dstRelsText := ensurePackageRelsXML(dstPkg, relsPath)
	nextRID := maxRelNumber(dstRelsText) + 1
	ridMap := make(map[string]string, len(neededRIDs))

	var addedRels []string
	for oldID := range neededRIDs {
		entry, exists := srcRels[oldID]
		if !exists {
			continue
		}
		target := entry.Target
		if !strings.EqualFold(entry.TargetMode, "External") {
			srcPart := resolveWordRelativePath(relsPath, target)
			if data, hasPart := srcPkg.Get(srcPart); hasPart {
				dstPart, err := copyPackagePartAvoidingCollision(dstPkg, srcPart, data)
				if err != nil {
					return nil, err
				}
				// 若搬运的是图表的 xml/rels（如 chart1.xml），顺带迁移它自己的 .rels 与嵌入部件
				copyAssociatedPartRels(srcPkg, dstPkg, srcPart, dstPart)
				target = relativeTargetFromRels(relsPath, dstPart)
				ensureExtensionContentType(dstPkg, dstPart)
			}
		}
		newID := fmt.Sprintf("rId%d", nextRID)
		nextRID++
		ridMap[oldID] = newID
		if strings.EqualFold(entry.TargetMode, "External") {
			addedRels = append(addedRels, fmt.Sprintf(`<Relationship Id="%s" Type="%s" Target="%s" TargetMode="External"/>`,
				newID, xmlEscapeAttr(entry.Type), xmlEscapeAttr(target)))
		} else {
			addedRels = append(addedRels, fmt.Sprintf(`<Relationship Id="%s" Type="%s" Target="%s"/>`,
				newID, xmlEscapeAttr(entry.Type), xmlEscapeAttr(target)))
		}
	}
	if len(addedRels) > 0 {
		sort.Strings(addedRels)
		updatedRels := insertIntoRelationshipsXML(dstRelsText, strings.Join(addedRels, ""))
		if err := dstPkg.Set(relsPath, []byte(updatedRels)); err != nil {
			return nil, err
		}
	}
	return ridMap, nil
}

func copyAssociatedPartRels(srcPkg, dstPkg *ooxmlpkg.DocxPackage, srcPart, dstPart string) {
	dir := path.Dir(srcPart)
	base := path.Base(srcPart)
	srcPartRels := path.Join(dir, "_rels", base+".rels")
	relsBytes, ok := srcPkg.Get(srcPartRels)
	if !ok {
		return
	}
	dstDir := path.Dir(dstPart)
	dstBase := path.Base(dstPart)
	dstPartRels := path.Join(dstDir, "_rels", dstBase+".rels")
	_ = dstPkg.Set(dstPartRels, relsBytes)
	for _, entry := range parseRelEntries(string(relsBytes)) {
		if strings.EqualFold(entry.TargetMode, "External") {
			continue
		}
		depSrc := resolveWordRelativePath(srcPartRels, entry.Target)
		if data, exists := srcPkg.Get(depSrc); exists {
			depDst := resolveWordRelativePath(dstPartRels, entry.Target)
			if _, hasDst := dstPkg.Get(depDst); !hasDst {
				_ = dstPkg.Set(depDst, data)
				ensureExtensionContentType(dstPkg, depDst)
			}
		}
	}
}

func copyPackagePartAvoidingCollision(dstPkg *ooxmlpkg.DocxPackage, srcPart string, data []byte) (string, error) {
	if existing, exists := dstPkg.Get(srcPart); exists {
		if sha256.Sum256(existing) == sha256.Sum256(data) {
			return srcPart, nil
		}
		sum := sha256.Sum256(data)
		suffix := hex.EncodeToString(sum[:4])
		dir := path.Dir(srcPart)
		ext := path.Ext(srcPart)
		stem := strings.TrimSuffix(path.Base(srcPart), ext)
		candidate := path.Join(dir, fmt.Sprintf("%s_src_%s%s", stem, suffix, ext))
		for n := 1; ; n++ {
			if cur, taken := dstPkg.Get(candidate); !taken || sha256.Sum256(cur) == sha256.Sum256(data) {
				break
			}
			candidate = path.Join(dir, fmt.Sprintf("%s_src_%s_%d%s", stem, suffix, n, ext))
		}
		if err := dstPkg.Set(candidate, data); err != nil {
			return "", err
		}
		return candidate, nil
	}
	if err := dstPkg.Set(srcPart, data); err != nil {
		return "", err
	}
	return srcPart, nil
}

func mergeNotesPart(srcPkg, dstPkg *ooxmlpkg.DocxPackage, xmlBlocks []string, partPath, relsPath, relType, contentType string, isFootnote bool) ([]string, error) {
	refPattern := mergeFootnoteRefPattern
	elementName := "footnote"
	closeTag := "</w:footnotes>"
	rootOpen := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><w:footnotes xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><w:footnote w:type="separator" w:id="-1"><w:p><w:r><w:separator/></w:r></w:p></w:footnote><w:footnote w:type="continuationSeparator" w:id="0"><w:p><w:r><w:continuationSeparator/></w:r></w:p></w:footnote>`
	if !isFootnote {
		refPattern = mergeEndnoteRefPattern
		elementName = "endnote"
		closeTag = "</w:endnotes>"
		rootOpen = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><w:endnotes xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><w:endnote w:type="separator" w:id="-1"><w:p><w:r><w:separator/></w:r></w:p></w:endnote><w:endnote w:type="continuationSeparator" w:id="0"><w:p><w:r><w:continuationSeparator/></w:r></w:p></w:endnote>`
	}

	neededIDs := map[string]bool{}
	for _, blk := range xmlBlocks {
		for _, attrs := range refPattern.FindAllStringSubmatch(blk, -1) {
			if m := mergeAttrWIDPattern.FindStringSubmatch(attrs[1]); len(m) == 2 {
				if idVal, err := strconv.Atoi(m[1]); err == nil && idVal > 0 {
					neededIDs[m[1]] = true
				}
			}
		}
	}
	if len(neededIDs) == 0 {
		return xmlBlocks, nil
	}
	srcNotesBytes, ok := srcPkg.Get(partPath)
	if !ok {
		return xmlBlocks, nil
	}
	dstNotesXML := rootOpen + closeTag
	if existing, exists := dstPkg.Get(partPath); exists && strings.TrimSpace(string(existing)) != "" {
		dstNotesXML = string(existing)
	}
	maxID := 0
	for _, elemXML := range extractWordChildElements(dstNotesXML, elementName) {
		if m := mergeAttrWIDPattern.FindStringSubmatch(elemXML); len(m) == 2 {
			if n, err := strconv.Atoi(m[1]); err == nil && n > maxID {
				maxID = n
			}
		}
	}

	noteMap := map[string]string{}
	var insertedNotes []string
	var rawNotesForRels []string
	for _, elemXML := range extractWordChildElements(string(srcNotesBytes), elementName) {
		openTag := elemXML
		if idx := strings.Index(elemXML, ">"); idx >= 0 {
			openTag = elemXML[:idx+1]
		}
		m := mergeAttrWIDPattern.FindStringSubmatch(openTag)
		if len(m) != 2 || !neededIDs[m[1]] {
			continue
		}
		oldID := m[1]
		maxID++
		newID := strconv.Itoa(maxID)
		noteMap[oldID] = newID
		rewrittenOpen := mergeAttrWIDPattern.ReplaceAllString(openTag, fmt.Sprintf(`w:id="%s"`, newID))
		rewritten := rewrittenOpen + elemXML[len(openTag):]
		rawNotesForRels = append(rawNotesForRels, rewritten)
	}
	if len(rawNotesForRels) == 0 {
		return xmlBlocks, nil
	}
	if noteRelsMap, err := mergeRelationshipsAndMedia(srcPkg, dstPkg, relsPath, rawNotesForRels); err == nil && len(noteRelsMap) > 0 {
		for _, note := range rawNotesForRels {
			insertedNotes = append(insertedNotes, remapRIDsInXML(note, noteRelsMap))
		}
	} else if err != nil {
		return nil, err
	} else {
		insertedNotes = rawNotesForRels
	}

	updatedNotes := strings.Replace(dstNotesXML, closeTag, strings.Join(insertedNotes, "")+closeTag, 1)
	if err := dstPkg.Set(partPath, []byte(updatedNotes)); err != nil {
		return nil, err
	}
	ensurePartRegisteredInDoc(dstPkg, partPath, relType, contentType)

	out := append([]string(nil), xmlBlocks...)
	for i, blk := range out {
		out[i] = refPattern.ReplaceAllStringFunc(blk, func(tag string) string {
			m := mergeAttrWIDPattern.FindStringSubmatch(tag)
			if len(m) != 2 {
				return tag
			}
			if newID, ok := noteMap[m[1]]; ok {
				return mergeAttrWIDPattern.ReplaceAllString(tag, fmt.Sprintf(`w:id="%s"`, newID))
			}
			return tag
		})
	}
	return out, nil
}

func mergeNumberingDefinitions(srcPkg, dstPkg *ooxmlpkg.DocxPackage, xmlBlocks []string) (map[string]string, error) {
	neededNumIDs := map[string]bool{}
	for _, blk := range xmlBlocks {
		for _, m := range mergeNumIDRefPattern.FindAllStringSubmatch(blk, -1) {
			if m[2] != "0" {
				neededNumIDs[m[2]] = true
			}
		}
	}
	if len(neededNumIDs) == 0 {
		return nil, nil
	}
	srcNumBytes, ok := srcPkg.Get(numberingPart)
	if !ok {
		return nil, nil
	}
	srcNumXML := string(srcNumBytes)
	dstNumXML := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><w:numbering xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"></w:numbering>`
	if existing, exists := dstPkg.Get(numberingPart); exists && strings.TrimSpace(string(existing)) != "" {
		dstNumXML = string(existing)
	}

	maxAbs := maxAttrInt(dstNumXML, mergeAbstractNumIDPattern)
	maxNum := maxAttrInt(dstNumXML, mergeNumIDAttrPattern)

	srcAbsBlocks := map[string]string{}
	for _, absXML := range extractWordChildElements(srcNumXML, "abstractNum") {
		openTag := absXML
		if idx := strings.Index(absXML, ">"); idx >= 0 {
			openTag = absXML[:idx+1]
		}
		if idMatch := mergeAbstractNumIDPattern.FindStringSubmatch(openTag); len(idMatch) == 2 {
			srcAbsBlocks[idMatch[1]] = absXML
		}
	}

	absMap := map[string]string{}
	numMap := map[string]string{}
	var addedAbs, addedNums strings.Builder

	for _, numXML := range extractWordChildElements(srcNumXML, "num") {
		openTag := numXML
		if idx := strings.Index(numXML, ">"); idx >= 0 {
			openTag = numXML[:idx+1]
		}
		idMatch := mergeNumIDAttrPattern.FindStringSubmatch(openTag)
		if len(idMatch) != 2 || !neededNumIDs[idMatch[1]] {
			continue
		}
		oldNumID := idMatch[1]
		absRef := ""
		if am := mergeNumRefValPattern.FindStringSubmatch(numXML); len(am) == 2 {
			absRef = am[1]
		}
		newAbsID := ""
		if absRef != "" {
			var mapped bool
			newAbsID, mapped = absMap[absRef]
			if !mapped {
				if srcAbs, exists := srcAbsBlocks[absRef]; exists {
					maxAbs++
					newAbsID = strconv.Itoa(maxAbs)
					absMap[absRef] = newAbsID
					absOpen := srcAbs
					if idx := strings.Index(srcAbs, ">"); idx >= 0 {
						absOpen = srcAbs[:idx+1]
					}
					rewrittenAbs := mergeAbstractNumIDPattern.ReplaceAllString(absOpen, fmt.Sprintf(`w:abstractNumId="%s"`, newAbsID)) + srcAbs[len(absOpen):]
					addedAbs.WriteString(rewrittenAbs)
				}
			}
		}
		maxNum++
		newNumID := strconv.Itoa(maxNum)
		numMap[oldNumID] = newNumID
		rewrittenNum := mergeNumIDAttrPattern.ReplaceAllString(openTag, fmt.Sprintf(`w:numId="%s"`, newNumID)) + numXML[len(openTag):]
		if newAbsID != "" {
			rewrittenNum = mergeNumRefValPattern.ReplaceAllString(rewrittenNum, fmt.Sprintf(`<w:abstractNumId w:val="%s"`, newAbsID))
		}
		addedNums.WriteString(rewrittenNum)
	}

	if len(numMap) == 0 {
		return nil, nil
	}
	// OOXML Schema 要求 abstractNum 必须先于 num 出现
	if idx := strings.Index(dstNumXML, "<w:num"); idx >= 0 && addedAbs.Len() > 0 {
		dstNumXML = dstNumXML[:idx] + addedAbs.String() + dstNumXML[idx:]
		addedAbs.Reset()
	}
	insert := addedAbs.String() + addedNums.String()
	dstNumXML = strings.Replace(dstNumXML, "</w:numbering>", insert+"</w:numbering>", 1)
	if err := dstPkg.Set(numberingPart, []byte(dstNumXML)); err != nil {
		return nil, err
	}
	ensurePartRegisteredInDoc(dstPkg, numberingPart, numberingRelType, numberingContentType)
	return numMap, nil
}

func stripUnpairedBookmarksInBlocks(blocks []string) []string {
	if len(blocks) == 0 {
		return blocks
	}
	startCount := map[string]int{}
	endCount := map[string]int{}
	extractID := func(sub []string) string {
		attrs := ""
		if len(sub) > 1 && sub[1] != "" {
			attrs = sub[1]
		} else if len(sub) > 2 {
			attrs = sub[2]
		}
		if m := mergeAttrWIDPattern.FindStringSubmatch(attrs); len(m) == 2 {
			return m[1]
		}
		return ""
	}
	for _, blk := range blocks {
		for _, m := range mergeBookmarkStartFullPat.FindAllStringSubmatch(blk, -1) {
			if id := extractID(m); id != "" {
				startCount[id]++
			}
		}
		for _, m := range mergeBookmarkEndFullPat.FindAllStringSubmatch(blk, -1) {
			if id := extractID(m); id != "" {
				endCount[id]++
			}
		}
	}
	out := make([]string, len(blocks))
	for i, blk := range blocks {
		next := mergeBookmarkStartFullPat.ReplaceAllStringFunc(blk, func(tag string) string {
			m := mergeBookmarkStartFullPat.FindStringSubmatch(tag)
			id := extractID(m)
			if id == "" || startCount[id] != 1 || endCount[id] != 1 {
				return ""
			}
			return tag
		})
		next = mergeBookmarkEndFullPat.ReplaceAllStringFunc(next, func(tag string) string {
			m := mergeBookmarkEndFullPat.FindStringSubmatch(tag)
			id := extractID(m)
			if id == "" || startCount[id] != 1 || endCount[id] != 1 {
				return ""
			}
			return tag
		})
		out[i] = next
	}
	return out
}

func allocateBookmarkIDMap(dstPkg *ooxmlpkg.DocxPackage, xmlBlocks []string) map[string]string {
	maxBM := -1
	if dstPkg != nil {
		for _, name := range dstPkg.Names() {
			if !strings.HasPrefix(name, "word/") || !strings.HasSuffix(name, ".xml") {
				continue
			}
			if raw, ok := dstPkg.Get(name); ok {
				for _, m := range mergeBookmarkStartPattern.FindAllStringSubmatch(string(raw), -1) {
					if idm := mergeAttrWIDPattern.FindStringSubmatch(m[1]); len(idm) == 2 {
						if n, err := strconv.Atoi(idm[1]); err == nil && n > maxBM {
							maxBM = n
						}
					}
				}
			}
		}
	}
	seen := map[string]string{}
	for _, blk := range xmlBlocks {
		for _, m := range mergeBookmarkStartPattern.FindAllStringSubmatch(blk, -1) {
			if idm := mergeAttrWIDPattern.FindStringSubmatch(m[1]); len(idm) == 2 {
				oldID := idm[1]
				if _, ok := seen[oldID]; !ok {
					maxBM++
					seen[oldID] = strconv.Itoa(maxBM)
				}
			}
		}
	}
	return seen
}

func remapBookmarkIDsInXML(xmlText string, bmMap map[string]string) string {
	replaceTag := func(tag string) string {
		m := mergeAttrWIDPattern.FindStringSubmatch(tag)
		if len(m) != 2 {
			return tag
		}
		if nextID, ok := bmMap[m[1]]; ok {
			return mergeAttrWIDPattern.ReplaceAllString(tag, fmt.Sprintf(`w:id="%s"`, nextID))
		}
		return tag
	}
	out := mergeBookmarkStartPattern.ReplaceAllStringFunc(xmlText, replaceTag)
	out = mergeBookmarkEndPattern.ReplaceAllStringFunc(out, replaceTag)
	return out
}

func remapNumIDsInXML(xmlText string, numMap map[string]string) string {
	return mergeNumIDRefPattern.ReplaceAllStringFunc(xmlText, func(tag string) string {
		m := mergeNumIDRefPattern.FindStringSubmatch(tag)
		if len(m) != 3 {
			return tag
		}
		if nextID, ok := numMap[m[2]]; ok {
			return strings.Replace(tag, `w:val="`+m[2]+`"`, `w:val="`+nextID+`"`, 1)
		}
		return tag
	})
}

func remapRIDsInXML(xmlText string, ridMap map[string]string) string {
	return mergeRIDAttrPattern.ReplaceAllStringFunc(xmlText, func(attr string) string {
		m := mergeRIDAttrPattern.FindStringSubmatch(attr)
		if len(m) != 3 {
			return attr
		}
		if nextID, ok := ridMap[m[2]]; ok {
			return m[1] + `="` + nextID + `"`
		}
		return attr
	})
}

func collectReferencedRIDs(xmlBlocks []string) map[string]bool {
	rids := map[string]bool{}
	for _, blk := range xmlBlocks {
		for _, m := range mergeRIDAttrPattern.FindAllStringSubmatch(blk, -1) {
			rids[m[2]] = true
		}
	}
	return rids
}

func parseRelEntries(relsXML string) map[string]relEntry {
	out := map[string]relEntry{}
	for _, raw := range mergeRelElementPattern.FindAllString(relsXML, -1) {
		id := firstSubmatch(mergeAttrIDPattern, raw)
		if id == "" {
			continue
		}
		out[id] = relEntry{
			ID:         id,
			Type:       firstSubmatch(mergeAttrTypePattern, raw),
			Target:     firstSubmatch(mergeAttrTargetPattern, raw),
			TargetMode: firstSubmatch(mergeAttrModePattern, raw),
			Raw:        raw,
		}
	}
	return out
}

func ensurePackageRelsXML(pkg *ooxmlpkg.DocxPackage, relsPath string) string {
	if raw, ok := pkg.Get(relsPath); ok && strings.TrimSpace(string(raw)) != "" {
		return string(raw)
	}
	return `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><Relationships xmlns="` + relsNamespace + `"></Relationships>`
}

func insertIntoRelationshipsXML(relsXML, added string) string {
	if strings.Contains(relsXML, "</Relationships>") {
		return strings.Replace(relsXML, "</Relationships>", added+"</Relationships>", 1)
	}
	return relsXML + added
}

func ensurePartRegisteredInDoc(pkg *ooxmlpkg.DocxPackage, partPath, relType, contentType string) {
	partOverride := "/" + strings.TrimPrefix(partPath, "/")
	if ctRaw, ok := pkg.Get(contentTypesPart); ok {
		ct := string(ctRaw)
		if !strings.Contains(ct, `PartName="`+partOverride+`"`) && strings.Contains(ct, "</Types>") {
			ov := fmt.Sprintf(`<Override PartName="%s" ContentType="%s"/>`, partOverride, contentType)
			_ = dstSet(pkg, contentTypesPart, strings.Replace(ct, "</Types>", ov+"</Types>", 1))
		}
	}
	rels := ensurePackageRelsXML(pkg, docRelsPart)
	target := strings.TrimPrefix(partPath, "word/")
	if !strings.Contains(rels, `Type="`+relType+`"`) {
		nextID := fmt.Sprintf("rId%d", maxRelNumber(rels)+1)
		rel := fmt.Sprintf(`<Relationship Id="%s" Type="%s" Target="%s"/>`, nextID, relType, target)
		_ = dstSet(pkg, docRelsPart, insertIntoRelationshipsXML(rels, rel))
	}
}

func ensureExtensionContentType(pkg *ooxmlpkg.DocxPackage, partPath string) {
	ext := strings.TrimPrefix(strings.ToLower(path.Ext(partPath)), ".")
	if ext == "" {
		return
	}
	mime := map[string]string{
		"png":  "image/png",
		"jpg":  "image/jpeg",
		"jpeg": "image/jpeg",
		"gif":  "image/gif",
		"emf":  "image/x-emf",
		"wmf":  "image/x-wmf",
		"svg":  "image/svg+xml",
		"tif":  "image/tiff",
		"tiff": "image/tiff",
	}[ext]
	if mime == "" {
		return
	}
	ctRaw, ok := pkg.Get(contentTypesPart)
	if !ok {
		return
	}
	ct := string(ctRaw)
	if strings.Contains(strings.ToLower(ct), `extension="`+ext+`"`) {
		return
	}
	if strings.Contains(ct, "</Types>") {
		def := fmt.Sprintf(`<Default Extension="%s" ContentType="%s"/>`, ext, mime)
		_ = dstSet(pkg, contentTypesPart, strings.Replace(ct, "</Types>", def+"</Types>", 1))
	}
}

func dstSet(pkg *ooxmlpkg.DocxPackage, target, content string) error {
	return pkg.Set(target, []byte(content))
}

func maxRelNumber(relsXML string) int {
	maxID := 0
	for _, m := range mergeAttrIDPattern.FindAllStringSubmatch(relsXML, -1) {
		if n, err := strconv.Atoi(strings.TrimPrefix(m[1], "rId")); err == nil && n > maxID {
			maxID = n
		}
	}
	return maxID
}

func maxAttrInt(xmlText string, pat *regexp.Regexp) int {
	maxID := 0
	for _, m := range pat.FindAllStringSubmatch(xmlText, -1) {
		if n, err := strconv.Atoi(m[1]); err == nil && n > maxID {
			maxID = n
		}
	}
	return maxID
}

func firstSubmatch(pat *regexp.Regexp, text string) string {
	m := pat.FindStringSubmatch(text)
	if len(m) >= 2 {
		return m[1]
	}
	return ""
}

func resolveWordRelativePath(relsPath, target string) string {
	if strings.HasPrefix(target, "/") {
		return strings.TrimPrefix(target, "/")
	}
	relsDir := path.Dir(relsPath) // e.g. word/_rels
	baseDir := path.Dir(relsDir)  // e.g. word
	if baseDir == "." {
		baseDir = ""
	}
	return path.Clean(path.Join(baseDir, target))
}

func relativeTargetFromRels(relsPath, dstPart string) string {
	baseDir := path.Dir(path.Dir(relsPath))
	if baseDir == "word" && strings.HasPrefix(dstPart, "word/") {
		return strings.TrimPrefix(dstPart, "word/")
	}
	return dstPart
}

func xmlEscapeAttr(s string) string {
	r := strings.NewReplacer("&", "&amp;", `"`, "&quot;", "<", "&lt;", ">", "&gt;")
	return r.Replace(s)
}

var paraIDAttrExtractPattern = regexp.MustCompile(`\bw14:paraId="([^"]+)"`)

func extractParaIDAttr(paragraphXML string) string {
	m := paraIDAttrExtractPattern.FindStringSubmatch(paragraphXML)
	if len(m) == 2 {
		return m[1]
	}
	return ""
}

func injectParaIDAttr(paragraphXML, paraID string) string {
	if paraID == "" || strings.Contains(paragraphXML, "w14:paraId=") {
		return paragraphXML
	}
	if strings.HasPrefix(paragraphXML, "<w:p>") {
		return `<w:p w14:paraId="` + xmlEscapeAttr(paraID) + `">` + paragraphXML[len("<w:p>"):]
	}
	if strings.HasPrefix(paragraphXML, "<w:p ") {
		return `<w:p w14:paraId="` + xmlEscapeAttr(paraID) + `" ` + paragraphXML[len("<w:p "):]
	}
	return paragraphXML
}

// extractWordChildElements 精准切出顶层 <w:tagName .../> 或 <w:tagName ...>...</w:tagName>，
// 避免正则跨越自闭合 separator 产生贪婪误匹配。
func extractWordChildElements(xmlText, localTag string) []string {
	var out []string
	prefix := "<w:" + localTag
	closeTag := "</w:" + localTag + ">"
	pos := 0
	for pos < len(xmlText) {
		idx := strings.Index(xmlText[pos:], prefix)
		if idx < 0 {
			break
		}
		start := pos + idx
		nextChIdx := start + len(prefix)
		if nextChIdx >= len(xmlText) {
			break
		}
		nextCh := xmlText[nextChIdx]
		if nextCh != ' ' && nextCh != '\t' && nextCh != '\n' && nextCh != '\r' && nextCh != '>' && nextCh != '/' {
			pos = nextChIdx
			continue
		}
		tagEnd := strings.IndexByte(xmlText[nextChIdx:], '>')
		if tagEnd < 0 {
			break
		}
		openTagEnd := nextChIdx + tagEnd + 1
		if openTagEnd >= 2 && xmlText[openTagEnd-2] == '/' {
			out = append(out, xmlText[start:openTagEnd])
			pos = openTagEnd
			continue
		}
		closeIdx := strings.Index(xmlText[openTagEnd:], closeTag)
		if closeIdx < 0 {
			break
		}
		end := openTagEnd + closeIdx + len(closeTag)
		out = append(out, xmlText[start:end])
		pos = end
	}
	return out
}
