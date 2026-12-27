package templateapply

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpatch"
	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

var (
	physPgSzTagPattern          = regexp.MustCompile(`<w:pgSz\b[^>]*/>`)
	physPgMarTagPattern         = regexp.MustCompile(`<w:pgMar\b[^>]*/>`)
	physEvenOddHeadersPattern   = regexp.MustCompile(`(?s)<w:evenAndOddHeaders\b[^>]*/>|<w:evenAndOddHeaders\b[^>]*>.*?</w:evenAndOddHeaders>`)
	physDocDefaultsBlockPattern = regexp.MustCompile(`(?s)<w:docDefaults\b[^>]*>.*?</w:docDefaults>`)
	physRPrDefaultBlockPattern  = regexp.MustCompile(`(?s)<w:rPrDefault\b[^>]*>.*?</w:rPrDefault>`)
	physRFontsTagPattern        = regexp.MustCompile(`<w:rFonts\b([^>]*)/>`)
	physXMLAttrPattern          = regexp.MustCompile(`\s+([A-Za-z0-9_:.]+)="([^"]*)"`)
)

var physPlaceholderFonts = map[string]bool{
	"":              true,
	"calibri":       true,
	"calibri light": true,
	"cambria":       true,
	"等线":            true,
	"dengxian":      true,
}

// NormalizeDocumentPhysicalLayer 统一治理 Word/WPS 底层物理排版层：
// 1. 全节 pgSz / pgMar 兜底同步，避免新建分节退回默认 3.18cm 宽边距；
// 2. 模板采用 exact 固定行距时对正文类段落写入 <w:snapToGrid w:val="0"/> 防止文档网格拉松行距；
// 3. 依据模板奇偶页策略同步 word/settings.xml 中的 <w:evenAndOddHeaders/> 与 <w:updateFields w:val="true"/>；
// 4. 安全清洗 word/styles.xml docDefaults/rPrDefault 中的默认占位字体（Calibri/等线/*Theme），不触碰 pPrDefault。
func NormalizeDocumentPhysicalLayer(
	ctx context.Context,
	path string,
	profile *templateprofile.Profile,
	assignments []roleclassify.Assignment,
) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if profile == nil {
		return 0, nil
	}
	pkg, err := ooxmlpkg.Open(path)
	if err != nil {
		return 0, err
	}
	changes := 0

	if docBytes, ok := pkg.Get(documentTarget); ok {
		docXML := string(docBytes)
		updated := docXML
		if synced, c := ensureSectionsHaveTemplatePageSetup(updated, profile.PageSetup); c > 0 {
			updated = synced
			changes += c
		}
		if snapped, c := applyBodySnapToGridOffInDocumentXML(updated, profile, assignments); c > 0 {
			updated = snapped
			changes += c
		}
		if updated != docXML {
			if err := pkg.Set(documentTarget, []byte(updated)); err != nil {
				return 0, err
			}
		}
	}

	if settingsBytes, ok := pkg.Get("word/settings.xml"); ok {
		settingsXML := string(settingsBytes)
		if synced, changed := syncSettingsXMLForTemplate(settingsXML, profile); changed {
			if err := pkg.Set("word/settings.xml", []byte(synced)); err != nil {
				return 0, err
			}
			changes++
		}
	}

	if stylesBytes, ok := pkg.Get("word/styles.xml"); ok {
		stylesXML := string(stylesBytes)
		if cleaned, changed := sanitizeDocDefaultsFontsInStylesXML(stylesXML, profile); changed {
			if err := pkg.Set("word/styles.xml", []byte(cleaned)); err != nil {
				return 0, err
			}
			changes++
		}
	}

	if changes == 0 {
		return 0, nil
	}
	if err := pkg.Write(path); err != nil {
		return 0, err
	}
	return changes, nil
}

// ensureSectionsHaveTemplatePageSetup 确保文档中每一个 <w:sectPr> 都补齐模板定义的纸张尺寸与页边距，
// 避免自动分节或末尾闭合节缺失 <w:pgMar> 后退回 Word 默认 3.18cm 宽边距。
func ensureSectionsHaveTemplatePageSetup(documentXML string, pageSetup templateprofile.PageSetupRule) (string, int) {
	wantSz := buildPageSize(pageSetup)
	wantMar := buildPageMargins(pageSetup)
	if wantSz == "" && wantMar == "" {
		return documentXML, 0
	}
	changes := 0
	updated := docSectPrPattern.ReplaceAllStringFunc(documentXML, func(sectPr string) string {
		if strings.HasSuffix(sectPr, "/>") {
			inner := wantSz + wantMar
			if inner == "" {
				return sectPr
			}
			open := strings.TrimSuffix(sectPr, "/>") + ">"
			changes++
			return open + inner + "</w:sectPr>"
		}
		next := sectPr
		if wantSz != "" {
			if existing := physPgSzTagPattern.FindString(next); existing != "" {
				merged := mergeDeclaredXMLAttrs(existing, wantSz, "w:pgSz")
				if merged != existing {
					next = strings.Replace(next, existing, merged, 1)
				}
			} else {
				insertAt := strings.Index(next, "<w:pgMar")
				if insertAt < 0 {
					insertAt = strings.LastIndex(next, "</w:sectPr>")
				}
				if insertAt >= 0 {
					next = next[:insertAt] + wantSz + next[insertAt:]
				}
			}
		}
		if wantMar != "" {
			if existing := physPgMarTagPattern.FindString(next); existing != "" {
				merged := mergeDeclaredXMLAttrs(existing, wantMar, "w:pgMar")
				if merged != existing {
					next = strings.Replace(next, existing, merged, 1)
				}
			} else {
				insertAt := -1
				if szLoc := physPgSzTagPattern.FindStringIndex(next); szLoc != nil {
					insertAt = szLoc[1]
				} else {
					insertAt = strings.LastIndex(next, "</w:sectPr>")
				}
				if insertAt >= 0 {
					next = next[:insertAt] + wantMar + next[insertAt:]
				}
			}
		}
		if next != sectPr {
			changes++
		}
		return next
	})
	return updated, changes
}

// mergeDeclaredXMLAttrs 用 wantTag 中显式声明的属性更新 existingTag，保留 existingTag 中未被声明的其它属性（如 w:gutter / w:orient）。
func mergeDeclaredXMLAttrs(existingTag, wantTag, tagName string) string {
	wantAttrs := map[string]string{}
	var wantOrder []string
	for _, m := range physXMLAttrPattern.FindAllStringSubmatch(wantTag, -1) {
		if len(m) == 3 {
			wantAttrs[m[1]] = m[2]
			wantOrder = append(wantOrder, m[1])
		}
	}
	if len(wantAttrs) == 0 {
		return existingTag
	}
	seen := map[string]bool{}
	var out strings.Builder
	out.WriteString("<" + tagName)
	for _, m := range physXMLAttrPattern.FindAllStringSubmatch(existingTag, -1) {
		if len(m) != 3 {
			continue
		}
		k, v := m[1], m[2]
		if newV, ok := wantAttrs[k]; ok {
			v = newV
			seen[k] = true
		}
		fmt.Fprintf(&out, ` %s="%s"`, k, v)
	}
	for _, k := range wantOrder {
		if !seen[k] {
			fmt.Fprintf(&out, ` %s="%s"`, k, wantAttrs[k])
		}
	}
	out.WriteString("/>")
	return out.String()
}

// applyBodySnapToGridOffInDocumentXML 仅在模板正文明确使用 exact 固定行距时，
// 对正文类段落写入 <w:snapToGrid w:val="0"/>，避免 Word 文档网格强行拉松行高。
func applyBodySnapToGridOffInDocumentXML(
	documentXML string,
	profile *templateprofile.Profile,
	assignments []roleclassify.Assignment,
) (string, int) {
	if profile == nil || len(assignments) == 0 {
		return documentXML, 0
	}
	bodyRule, ok := resolveTemplateProfileStyle(profile.Styles, "body")
	if !ok || !strings.EqualFold(strings.TrimSpace(bodyRule.LineRule), "exact") {
		return documentXML, 0
	}

	remapped := remapRoleAssignments(documentXML, assignments)
	roleByParaID := make(map[string]string, len(remapped))
	roleByIndex := make(map[int]string, len(remapped))
	for _, a := range remapped {
		if !a.Trusted && a.Confidence < 0.8 {
			continue
		}
		if strings.HasPrefix(strings.ToUpper(a.NodeID), "P:") {
			roleByParaID[strings.ToUpper(a.NodeID)] = a.Role
		}
		if a.Index >= 0 {
			roleByIndex[a.Index] = a.Role
		}
	}

	changes := 0
	elemIdx := -1
	updated := templateProfileDocElementPattern.ReplaceAllStringFunc(documentXML, func(elem string) string {
		elemIdx++
		if !strings.HasPrefix(elem, "<w:p") || strings.Contains(elem, "<w:sectPr") || strings.Contains(elem, "<w:fldChar") {
			return elem
		}
		if isProtectedCodeParagraphXML(elem) {
			return elem
		}
		role := roleByIndex[elemIdx]
		if id := ooxmlpkg.ParagraphParaID(elem); id != "" {
			if r, found := roleByParaID["P:"+strings.ToUpper(id)]; found {
				role = r
			}
		}
		switch role {
		case "body", "abstract_body", "abstract_en_body", "acknowledgements":
		default:
			return elem
		}
		if strings.Contains(elem, `<w:snapToGrid w:val="0"/>`) || strings.Contains(elem, `<w:snapToGrid w:val="false"/>`) {
			return elem
		}
		next, _ := applyLegacyParagraphSpec(elem, ooxmlpatch.ParagraphPropertiesSpec{SnapToGridOff: true})
		if next != elem {
			changes++
		}
		return next
	})
	return updated, changes
}

func templateRequiresOddEvenHeaders(profile *templateprofile.Profile) bool {
	if profile == nil {
		return false
	}
	policy := strings.ToLower(strings.TrimSpace(profile.RulePack.HeaderPolicy))
	return policy == "odd_even" || profile.HeaderEven.Exists || strings.TrimSpace(profile.RulePack.EvenHeaderText) != ""
}

// syncSettingsXMLForTemplate 同步 word/settings.xml 中的奇偶页页眉开关与打开自动刷新域设置。
func syncSettingsXMLForTemplate(settingsXML string, profile *templateprofile.Profile) (string, bool) {
	if strings.TrimSpace(settingsXML) == "" || profile == nil {
		return settingsXML, false
	}
	wantOddEven := templateRequiresOddEvenHeaders(profile)
	next := settingsXML
	if wantOddEven {
		if updated, ok := ooxmlpatch.ApplySettingsProperties(next, ooxmlpatch.SettingsPropertiesSpec{
			EvenAndOddHeaders:  true,
			UpdateFieldsOnOpen: true,
		}); ok {
			next = updated
		}
	} else {
		next = physEvenOddHeadersPattern.ReplaceAllString(next, "")
		if updated, ok := ooxmlpatch.ApplySettingsProperties(next, ooxmlpatch.SettingsPropertiesSpec{
			UpdateFieldsOnOpen: true,
		}); ok {
			next = updated
		}
	}
	return next, next != settingsXML
}

// sanitizeDocDefaultsFontsInStylesXML 仅清洗 word/styles.xml 中 docDefaults/rPrDefault 的占位字体与主题槽，
// 绝对不修改 pPrDefault 或任何命名样式，防止影响段落缩进继承链。
func sanitizeDocDefaultsFontsInStylesXML(stylesXML string, profile *templateprofile.Profile) (string, bool) {
	if strings.TrimSpace(stylesXML) == "" || profile == nil {
		return stylesXML, false
	}
	bodyRule, ok := resolveTemplateProfileStyle(profile.Styles, "body")
	if !ok {
		return stylesXML, false
	}
	wantEA := strings.TrimSpace(bodyRule.FontEastAsia)
	wantASCII := strings.TrimSpace(bodyRule.FontASCII)
	wantHAnsi := strings.TrimSpace(bodyRule.FontHAnsi)
	if wantEA == "" && wantASCII == "" && wantHAnsi == "" {
		return stylesXML, false
	}

	ddLoc := physDocDefaultsBlockPattern.FindStringIndex(stylesXML)
	if ddLoc == nil {
		return stylesXML, false
	}
	ddBlock := stylesXML[ddLoc[0]:ddLoc[1]]
	rdLoc := physRPrDefaultBlockPattern.FindStringIndex(ddBlock)
	if rdLoc == nil {
		return stylesXML, false
	}
	rdBlock := ddBlock[rdLoc[0]:rdLoc[1]]
	rfLoc := physRFontsTagPattern.FindStringIndex(rdBlock)
	if rfLoc == nil {
		return stylesXML, false
	}
	rfTag := rdBlock[rfLoc[0]:rfLoc[1]]

	attrs := map[string]string{}
	var order []string
	for _, m := range physXMLAttrPattern.FindAllStringSubmatch(rfTag, -1) {
		if len(m) == 3 {
			attrs[m[1]] = m[2]
			order = append(order, m[1])
		}
	}
	changed := false
	updateSlot := func(slot, themeSlot, want string) {
		if want == "" {
			return
		}
		cur := attrs[slot]
		_, hasTheme := attrs[themeSlot]
		if physPlaceholderFonts[strings.ToLower(strings.TrimSpace(cur))] || hasTheme {
			if cur != want || hasTheme {
				if _, exists := attrs[slot]; !exists {
					order = append(order, slot)
				}
				attrs[slot] = want
				delete(attrs, themeSlot)
				changed = true
			}
		}
	}
	updateSlot("w:eastAsia", "w:eastAsiaTheme", wantEA)
	updateSlot("w:ascii", "w:asciiTheme", wantASCII)
	updateSlot("w:hAnsi", "w:hAnsiTheme", wantHAnsi)
	if !changed {
		return stylesXML, false
	}

	var out strings.Builder
	out.WriteString("<w:rFonts")
	for _, k := range order {
		if v, ok := attrs[k]; ok {
			fmt.Fprintf(&out, ` %s="%s"`, k, v)
		}
	}
	out.WriteString("/>")
	newRD := rdBlock[:rfLoc[0]] + out.String() + rdBlock[rfLoc[1]:]
	newDD := ddBlock[:rdLoc[0]] + newRD + ddBlock[rdLoc[1]:]
	return stylesXML[:ddLoc[0]] + newDD + stylesXML[ddLoc[1]:], true
}
