package templateapply

import "regexp"

var bidiElement = regexp.MustCompile(`<w:bidi\b[^>]*>`)
var bidiExplicitOff = regexp.MustCompile(`\bw:val="(?:0|false|off)"`)

// Unknown or enabled bidi declarations keep logical start/end distinct from
// physical left/right; explicit off does not create a false alignment error.
func possibleRTLParagraph(xml string) bool {
	for _, element := range bidiElement.FindAllString(xml, -1) {
		if !bidiExplicitOff.MatchString(element) {
			return true
		}
	}
	return false
}
