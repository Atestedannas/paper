package fileprocessor

import (
	"strings"
	"testing"
)

func TestPageNumberFramePreservesFieldsAndFallback(t *testing.T) {
	field := `<w:txbxContent><w:p><w:r><w:instrText> PAGE </w:instrText><w:t>VIII</w:t></w:r></w:p></w:txbxContent>`
	for _, tc := range []struct{ name, shape, want string }{
		{"drawing", `<wp:anchor><wp:positionH><wp:align>center</wp:align></wp:positionH><wp:extent cx="117475" cy="306070"/><a:ext cx="117475" cy="306070"/>` + field + `</wp:anchor>`, `cx="914400"`},
		{"fallback", `<v:rect style="width:9.25pt;height:24.1pt;mso-position-horizontal:center">` + field + `</v:rect>`, `width:72pt`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			original := `<w:ftr xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:wp="http://schemas.openxmlformats.org/drawingml/2006/wordprocessingDrawing" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" xmlns:v="urn:schemas-microsoft-com:vml">` + tc.shape + `</w:ftr>`
			entries := map[string][]byte{"word/footer1.xml": []byte(original), "word/document.xml": []byte(original)}
			changed, err := repairPageNumberFrames(entries)
			got := string(entries["word/footer1.xml"])
			if err != nil || !changed || !strings.Contains(got, tc.want) || !strings.Contains(got, `<w:instrText> PAGE </w:instrText><w:t>VIII</w:t>`) || !strings.Contains(got, `<w:jc w:val="center"/>`) {
				t.Fatalf("repairPageNumberFrames(%s)=%s changed=%v err=%v, want wider frame with unchanged PAGE field", tc.name, got, changed, err)
			}
			if string(entries["word/document.xml"]) != original {
				t.Error("body frame changed; want untouched")
			}
			if changed, err := repairPageNumberFrames(entries); changed || err != nil {
				t.Errorf("second repair=(%v,%v), want (false,nil)", changed, err)
			}
		})
	}
	for _, bad := range []string{strings.Replace(field, " PAGE ", " NUMPAGES ", 1), strings.Replace(field, "VIII", "Confidential", 1)} {
		frame := `<v:rect style="width:9.25pt;mso-position-horizontal:center">` + bad + `</v:rect>`
		if got := widenPageNumberFrame(frame); got != frame {
			t.Errorf("widenPageNumberFrame(%s)=%s, want unchanged non-PAGE frame", frame, got)
		}
	}
}
