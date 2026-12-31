package templateprofile

import (
	"strings"
	"unicode"
)

// FontSlotDefinitelyUnused proves absence conservatively. Font-dependent
// selection (including Word's TNR exception) cannot erase a visible script's
// template requirement, and missing/unknown run evidence cannot prove absence.
func FontSlotDefinitelyUnused(name string, runs []ResolvedRun) bool {
	if len(runs) == 0 || name != "FontASCII" && name != "FontHAnsi" && name != "FontEastAsia" {
		return false
	}
	for _, run := range runs {
		applies, certain := fontSlotObservation(name, run)
		if applies || !certain {
			return false
		}
		// A known EastAsia hint routes supported quotes through that slot;
		// the hint-free fallback cannot contradict the actual observation.
		if fontSlotApplies(name, run.Text) &&
			!(name == "FontHAnsi" && hintExcludesHighANSI(run)) &&
			!(name == "FontEastAsia" && hintExcludesEastAsia(run)) {
			return false
		}
	}
	return true
}

// ComplexScriptSlotDefinitelyUnused 保守证明所有可见 Run 均未启用复杂文字（CS/RTL）字槽：
// 只要存在 complex/unknown 作用域或包含任意未知/复杂文字字符，立即返回 false。
func ComplexScriptSlotDefinitelyUnused(runs []ResolvedRun) bool {
	if len(runs) == 0 {
		return false
	}
	for _, run := range runs {
		if run.FontScope != "" {
			return false
		}
		for _, ch := range run.Text {
			if unicode.IsSpace(ch) || unicode.IsControl(ch) {
				continue
			}
			if _, known := fontRuneSlot(ch, run.Style.FontHint, true); !known {
				return false
			}
		}
	}
	return true
}

// Independently prove the Unicode-table route; the font-dependent TNR shortcut
// cannot establish a hint's handling of accents or unsupported scripts.
func hintExcludesHighANSI(run ResolvedRun) bool {
	if run.Style.FontHint != "eastAsia" || run.FontScope != "" {
		return false
	}
	for _, ch := range run.Text {
		if unicode.IsSpace(ch) || unicode.IsControl(ch) {
			continue
		}
		slot, known := fontRuneSlot(ch, run.Style.FontHint, true)
		if !known || slot != "FontASCII" && slot != "FontEastAsia" {
			return false
		}
	}
	return true
}

// hintExcludesEastAsia 保守证明无 eastAsia hint 的纯拉丁/拉丁连字 run（例如 PDF 拷贝带入的 ﬀ/ﬁ/ﬂ/ﬃ/ﬄ）
// 绝不会路由至 FontEastAsia 槽位；对 0x2000..0x27BF 等中英共用标点（如“”—）仍保持保守 false。
func hintExcludesEastAsia(run ResolvedRun) bool {
	if (run.Style.FontHint != "" && run.Style.FontHint != "default") || run.FontScope != "" {
		return false
	}
	for _, ch := range run.Text {
		if unicode.IsSpace(ch) || unicode.IsControl(ch) {
			continue
		}
		if ch < 128 || (ch >= 0xfb00 && ch <= 0xfb06) {
			continue
		}
		return false
	}
	return true
}

// runFontScope reuses the emphasis reader's current-property and inheritance
// rules. A paragraph mark or a historical rPrChange must not select text fonts.
func runFontScope(raw string, defs styleDefinitionSet) string {
	var effective effectiveBold
	defaults, ok := readBoldProperties(defs.DocDefaultsXML)
	if !ok {
		return "unknown"
	}
	effective.apply(defaults, false)
	id := defs.DefaultParagraphStyle
	if match := paragraphStyleIDPattern.FindStringSubmatch(raw); len(match) == 2 {
		id = match[1]
	}
	if !applyBoldStyle(&effective, id, defs, map[string]bool{}) {
		return "unknown"
	}
	for _, run := range runElementPattern.FindAllString(raw, -1) {
		if match := runStyleIDPattern.FindStringSubmatch(run); len(match) == 2 && !applyBoldStyle(&effective, match[1], defs, map[string]bool{}) {
			return "unknown"
		}
		direct, ok := readBoldProperties(run)
		if !ok {
			return "unknown"
		}
		effective.apply(direct, false)
	}
	if effective.cs || effective.rtl {
		return "complex"
	}
	return ""
}

// fontSlotObservation proves applicability only for supported Unicode blocks
// and resolved run settings. Unknown language/shaping cases remain candidates.
func fontSlotObservation(name string, run ResolvedRun) (bool, bool) {
	slot := strings.TrimSuffix(name, "Theme")
	if slot != "FontASCII" && slot != "FontHAnsi" && slot != "FontEastAsia" {
		return true, true
	}
	if run.FontScope == "complex" {
		return false, true
	}
	if run.FontScope == "unknown" {
		return true, false
	}
	// Word's Times New Roman exception precedes its Unicode table.
	if run.Style.FontEastAsia == "Times New Roman" && run.Style.FontASCII != "" && run.Style.FontASCII == run.Style.FontHAnsi {
		return slot == "FontASCII", true
	}
	applicable, certain := false, true
	for _, ch := range run.Text {
		if unicode.IsSpace(ch) || unicode.IsControl(ch) {
			continue
		}
		selected, known := fontRuneSlot(ch, run.Style.FontHint, true)
		if !known {
			certain = false
		}
		applicable = applicable || !known || selected == slot
	}
	return applicable, certain
}

// fontRuneSlot implements the unambiguous subset of MS-OI29500 2.1.88's table.
// It deliberately does not infer Chinese language, font charset, or shaping.
func fontRuneSlot(ch rune, hint string, hintKnown bool) (string, bool) {
	if ch < 128 {
		return "FontASCII", true
	}
	if ch > 0xffff || ch >= 0x0590 && ch <= 0x109f || ch >= 0x1780 && ch <= 0x17ff {
		return "", false
	}
	if ch >= 0x1100 && ch <= 0x11ff || ch >= 0x2f00 && ch <= 0x2fdf || ch >= 0x2ff0 && ch <= 0x318f || ch >= 0x3190 && ch <= 0x319f || ch >= 0x3200 && ch <= 0x4dbf || ch >= 0x4e00 && ch <= 0x9faf || ch >= 0xa000 && ch <= 0xa4cf || ch >= 0xac00 && ch <= 0xd7af || ch >= 0xf900 && ch <= 0xfaff || ch >= 0xfe30 && ch <= 0xfe6f || ch >= 0xff00 && ch <= 0xffef {
		return "FontEastAsia", true
	}
	if hintKnown && hint != "" && hint != "default" && hint != "eastAsia" && hint != "cs" {
		return "", false
	}
	sensitive := ch >= 0x02b0 && ch <= 0x03cf || ch >= 0x0400 && ch <= 0x04ff || ch >= 0x2000 && ch <= 0x27bf || ch >= 0x2e80 && ch <= 0x2eff || ch >= 0xe000 && ch <= 0xf8ff || ch >= 0xfb00 && ch <= 0xfb1c
	if sensitive {
		if !hintKnown {
			return "", false
		}
		if hint == "eastAsia" {
			return "FontEastAsia", true
		}
		return "FontHAnsi", true
	}
	if ch >= 0x00a0 && ch <= 0x00ff || ch >= 0x0100 && ch <= 0x02af || ch >= 0x1e00 && ch <= 0x1eff {
		if !hintKnown {
			return "", false
		}
		if hint == "eastAsia" {
			if strings.ContainsRune("¡¤§¨ª\u00ad¯°±²³´¶·¸¹º¼½¾¿×÷", ch) {
				return "FontEastAsia", true
			}
			// These exceptions additionally require a known language/charset.
			if ch >= 0x0100 && ch <= 0x02af || ch >= 0x1e00 && ch <= 0x1eff || strings.ContainsRune("àáèéêìíòóùúü", ch) {
				return "", false
			}
		}
		return "FontHAnsi", true
	}
	return "", false
}
