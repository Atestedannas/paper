package templateprofile

import (
	"regexp"
	"strconv"
	"strings"
)

var captionLatinFontParenthesis = regexp.MustCompile(`[（(]英文(?:采用|使用)(?:TimesNewRoman|Arial|Calibri)体?[）)]`)

const captionPointFonts = `(?:仿宋_GB2312|楷体_GB2312|宋体|黑体|仿宋|楷体|TimesNewRoman体?|Arial体?|Calibri体?)`
const captionPointFontPrefix = `(?:字号(?:为|：|:)?|` + captionPointFonts + `)`

var captionPointFontMeasurement = regexp.MustCompile(captionPointFontPrefix + `([0-9]+(?:\.[0-9]+)?)(?:pt|磅)`)
var captionPointBeforeFontMeasurement = regexp.MustCompile(`(?:采用|使用)([0-9]+(?:\.[0-9]+)?)(?:pt|磅)` + captionPointFonts)
var captionPointFontRange = regexp.MustCompile(captionPointFontPrefix + `[0-9]+(?:\.[0-9]+)?(?:pt|磅)?[~～\-—–至到][0-9]+(?:\.[0-9]+)?(?:pt|磅)`)
var captionPointSize = regexp.MustCompile(`([0-9]+(?:\.[0-9]+)?)(?:pt|磅)`)
var captionPointSizeRange = regexp.MustCompile(`[0-9]+(?:\.[0-9]+)?(?:pt|磅)?[~～\-—–至到][0-9]+(?:\.[0-9]+)?(?:pt|磅)`)

// captionPointFontSize accepts a point measurement attached to a font or
// explicit size subject, never a paragraph gap or a line-height measurement.
func captionPointFontSize(role, text string) (string, bool) {
	if !strings.HasPrefix(role, "figure_caption") && role != "table_caption" {
		return "", false
	}
	text = captionLatinFontParenthesis.ReplaceAllString(text, "")
	fontMeasurements := captionPointFontMeasurement.FindAllStringSubmatch(text, -1)
	fontMeasurements = append(fontMeasurements, captionPointBeforeFontMeasurement.FindAllStringSubmatch(text, -1)...)
	if len(fontMeasurements) == 0 && !captionPointFontRange.MatchString(text) {
		if captionPointSize.MatchString(text) && uncertainRequirementText(text) {
			for _, object := range []string{"行距", "间距", "段前", "段后", "缩进"} {
				if strings.Contains(text, object) {
					return "", false
				}
			}
			if normativeStandaloneCJKFont.MatchString(text) || strings.Contains(text, "字号") || strings.Contains(text, "字体") || strings.Contains(text, "采用") || strings.Contains(text, "使用") {
				return "", true
			}
		}
		return "", false
	}
	if len(fontMeasurements) != 1 || len(captionPointSize.FindAllString(text, -1)) != 1 || captionPointSizeRange.MatchString(text) {
		return "", true
	}
	parts := strings.SplitN(fontMeasurements[0][1], ".", 2)
	whole, err := strconv.Atoi(parts[0])
	if err != nil || whole > 100 {
		return "", true
	}
	halfPoints := whole * 2
	if len(parts) == 2 {
		fraction := strings.TrimRight(parts[1], "0")
		if fraction != "" && fraction != "5" {
			return "", true
		}
		if fraction == "5" {
			halfPoints++
		}
	}
	if halfPoints <= 0 || halfPoints > 200 {
		return "", true
	}
	return strconv.Itoa(halfPoints), true
}
