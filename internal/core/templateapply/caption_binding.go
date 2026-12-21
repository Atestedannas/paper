package templateapply

import (
	"encoding/xml"
	"fmt"
	"io"
	"strings"

	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

// CaptionBindingObservation separates XML binding evidence from visual layout.
type CaptionBindingObservation struct {
	NodeID                  string `json:"node_id"`
	Role                    string `json:"role"`
	Expected                string `json:"expected_position"`
	Actual                  string `json:"xml_position"`
	Floating                bool   `json:"floating"`
	KeepNext                bool   `json:"keep_next"`
	ObjectKeepNext          bool   `json:"object_keep_next,omitempty"`
	ObjectLineRule          string `json:"object_line_rule,omitempty"`
	ObjectFirstLineTwips    string `json:"object_first_line_twips,omitempty"`
	ObjectHangingTwips      string `json:"object_hanging_twips,omitempty"`
	ReservedBlankParagraphs int    `json:"reserved_blank_paragraphs,omitempty"`
	ReservedLineTwips       int64  `json:"direct_reservation_line_twips,omitempty"`
	ImageBottomEMU          int64  `json:"image_bottom_emu,omitempty"`
	ObjectVerticalOffsetEMU int64  `json:"object_vertical_offset_emu,omitempty"`
	ObjectHeightEMU         int64  `json:"object_height_emu,omitempty"`
	Verification            string `json:"verification"`
	Reason                  string `json:"reason"`
	index                   int
	canBind                 bool
}

type captionBodyElement struct {
	start, end, index            int
	kind                         string
	tables, drawings, anchors    int
	inline                       int
	protected, floating, keep    bool
	lineRule, firstLine, hanging string
}

// captionBodyElements retains all direct body children as boundaries, including
// controls and unknown containers that the paragraph/table regex omits.
func captionBodyElements(raw string) ([]captionBodyElement, error) {
	indices := map[int]int{}
	ends := map[int]int{}
	for index, span := range templateProfileDocElementPattern.FindAllStringIndex(raw, -1) {
		indices[span[0]], ends[span[0]] = index, span[1]
	}
	d := xml.NewDecoder(strings.NewReader(raw))
	var elements []captionBodyElement
	var current *captionBodyElement
	depth, bodyDepth, propertyDepth := 0, 0, 0
	const word = "http://schemas.openxmlformats.org/wordprocessingml/2006/main"
	for {
		start := int(d.InputOffset())
		token, err := d.Token()
		if err == io.EOF {
			return elements, nil
		}
		if err != nil {
			return nil, fmt.Errorf("read caption body boundaries: %w", err)
		}
		switch e := token.(type) {
		case xml.StartElement:
			depth++
			if e.Name.Space == word && e.Name.Local == "body" && depth == 2 {
				bodyDepth = depth
				continue
			}
			if bodyDepth == 0 {
				continue
			}
			if depth == bodyDepth+1 {
				current = &captionBodyElement{start: start, index: -1, kind: e.Name.Local}
				if e.Name.Space != word {
					current.protected = true
				}
			}
			if current == nil {
				continue
			}
			if e.Name.Space == word {
				switch e.Name.Local {
				case "tbl":
					current.tables++
				case "tblpPr":
					current.floating = true
				case "drawing":
					current.drawings++
				case "sectPr", "ins", "del", "moveFrom", "moveTo", "sdt", "customXml":
					current.protected = true
				case "pPr":
					if depth == bodyDepth+2 {
						propertyDepth = depth
					}
				case "keepNext":
					if propertyDepth > 0 && depth == propertyDepth+1 {
						value := ""
						for _, attr := range e.Attr {
							if attr.Name.Space == word && attr.Name.Local == "val" {
								value = attr.Value
							}
						}
						current.keep = value == "" || value == "1" || value == "true" || value == "on"
					}
				case "spacing", "ind":
					if propertyDepth > 0 && depth == propertyDepth+1 {
						for _, attr := range e.Attr {
							if attr.Name.Space != word {
								continue
							}
							switch attr.Name.Local {
							case "lineRule":
								current.lineRule = attr.Value
							case "firstLine":
								current.firstLine = attr.Value
							case "hanging":
								current.hanging = attr.Value
							}
						}
					}
				}
			}
			if e.Name.Space == "http://schemas.openxmlformats.org/drawingml/2006/wordprocessingDrawing" {
				if e.Name.Local == "anchor" {
					current.anchors++
				} else if e.Name.Local == "inline" {
					current.inline++
				}
			}
		case xml.EndElement:
			if current != nil && depth == bodyDepth+1 {
				current.end = int(d.InputOffset())
				if ends[current.start] == current.end {
					current.index = indices[current.start]
				}
				elements = append(elements, *current)
				current = nil
			}
			if depth == propertyDepth {
				propertyDepth = 0
			}
			if depth == bodyDepth {
				bodyDepth = 0
			}
			depth--
		}
	}
}

// InspectCaptionBindings reports XML adjacency separately from rendered layout.
// A floating object's apparent order never constitutes a visual-position pass.
func InspectCaptionBindings(raw string, profile *templateprofile.Profile, assignments []roleclassify.Assignment) ([]CaptionBindingObservation, error) {
	if profile == nil {
		return nil, nil
	}
	elements, err := captionBodyElements(raw)
	if err != nil {
		return nil, err
	}
	byIndex := map[int]int{}
	for i, element := range elements {
		if element.index >= 0 {
			byIndex[element.index] = i
		}
	}
	var observations []CaptionBindingObservation
	reservationRoot, reservationNodes, _ := readSplitMathElements(raw)
	figureProtectRangeScopes(reservationNodes)
	var reservationBody *splitMathElement
	if reservationRoot != nil {
		reservationBody = figureChild(reservationRoot, splitMathWordNS, "body")
	}
	remapped := remapRoleAssignments(raw, assignments)
	trustedTableCaptionElemIdx := map[int]bool{}
	trustedFigureCaptionElemIdx := map[int]bool{}
	for _, assignment := range remapped {
		if !assignment.Trusted || assignment.ReviewReason != "" {
			continue
		}
		elemIdx, ok := byIndex[assignment.Index]
		if !ok || elements[elemIdx].kind != "p" || elements[elemIdx].protected {
			continue
		}
		switch assignment.Role {
		case "table_caption":
			trustedTableCaptionElemIdx[elemIdx] = true
		case "figure_caption":
			trustedFigureCaptionElemIdx[elemIdx] = true
		}
	}
	for _, assignment := range remapped {
		expected := ""
		if assignment.Role == "table_caption" {
			expected = profile.RulePack.TableCaptionPosition
		} else if assignment.Role == "figure_caption" {
			expected = profile.RulePack.FigureCaptionPosition
		}
		if expected != "above" && expected != "below" {
			continue
		}
		observation := CaptionBindingObservation{NodeID: assignment.NodeID, Role: assignment.Role, Expected: expected, Verification: "review", Reason: "caption/object association is not independently established", index: assignment.Index}
		index, found := byIndex[assignment.Index]
		if !found || !assignment.Trusted || assignment.ReviewReason != "" || elements[index].kind != "p" || elements[index].protected {
			observations = append(observations, observation)
			continue
		}
		current := elements[index]
		observation.KeepNext = current.keep
		if assignment.Role == "figure_caption" && reservationBody != nil && len(reservationBody.children) == len(elements) {
			if imageIndex, blanks, lineTwips, bottomEMU, ok := figureObserveReservation(raw, reservationBody, reservationNodes, index); ok {
				object := elements[imageIndex]
				observation.Actual, observation.Floating = "below", true
				observation.ObjectKeepNext, observation.ObjectLineRule = object.keep, object.lineRule
				observation.ObjectFirstLineTwips, observation.ObjectHangingTwips = object.firstLine, object.hanging
				observation.ReservedBlankParagraphs, observation.ReservedLineTwips, observation.ImageBottomEMU = blanks, lineTwips, bottomEMU
				observation.ObjectVerticalOffsetEMU, observation.ObjectHeightEMU, _ = figureObjectVerticalGeometry(reservationBody.children[imageIndex])
			}
		}
		for _, offset := range []int{-1, 1} {
			if observation.ReservedBlankParagraphs > 0 {
				break
			}
			neighbor := index + offset
			if neighbor < 0 || neighbor >= len(elements) {
				continue
			}
			object := elements[neighbor]
			gap := ""
			if offset > 0 {
				gap = raw[current.end:object.start]
			} else {
				gap = raw[object.end:current.start]
			}
			if strings.TrimSpace(gap) != "" || object.protected {
				continue
			}
			matches := assignment.Role == "table_caption" && object.kind == "tbl" && object.tables == 1 || assignment.Role == "figure_caption" && object.kind == "p" && object.drawings == 1 && object.anchors+object.inline == 1
			if !matches {
				continue
			}
			// 连续“表题+表”清单 [cap1][tbl1][cap2][tbl2] 中，若上方 tbl1 已被紧邻其上的可信表题 cap1 占有，
			// 则 tbl1 不再参与当前表题 cap2 的向上歧义竞争（仍保留无上方表题的 <table>+<cap>+<table> 歧义拦截）。
			if assignment.Role == "table_caption" && expected == "above" && offset == -1 && neighbor-1 >= 0 && trustedTableCaptionElemIdx[neighbor-1] && strings.TrimSpace(raw[elements[neighbor-1].end:object.start]) == "" {
				continue
			}
			// 连续“图+图题”序列 [img1][figCap1][img2][figCap2] 中，若下方 img2 已被紧邻其下的可信图题 figCap2 占有，
			// 则 img2 不再参与当前图题 figCap1 的向下歧义竞争（仍保留无下方图题的 <img>+<figCap>+<img> 歧义拦截）。
			if assignment.Role == "figure_caption" && expected == "below" && offset == 1 && neighbor+1 < len(elements) && trustedFigureCaptionElemIdx[neighbor+1] && strings.TrimSpace(raw[object.end:elements[neighbor+1].start]) == "" {
				continue
			}
			if observation.Actual != "" {
				observation.Actual, observation.canBind = "ambiguous", false
				break
			}
			observation.Actual = map[int]string{-1: "below", 1: "above"}[offset]
			observation.Floating = object.floating || object.anchors > 0
			observation.ObjectKeepNext, observation.ObjectLineRule = object.keep, object.lineRule
			observation.ObjectFirstLineTwips, observation.ObjectHangingTwips = object.firstLine, object.hanging
			if observation.Floating && reservationBody != nil && len(reservationBody.children) == len(elements) {
				if y, height, ok := figureObjectVerticalGeometry(reservationBody.children[neighbor]); ok {
					observation.ObjectVerticalOffsetEMU, observation.ObjectHeightEMU, observation.ImageBottomEMU = y, height, y+height
				}
			}
			observation.canBind = assignment.Role == "table_caption" && expected == "above" && offset == 1 && !observation.Floating
		}
		if observation.Floating {
			observation.Reason = "floating object requires rendered position review; XML order is reported without moving the anchor"
			if observation.ReservedBlankParagraphs > 0 {
				observation.Reason = "floating picture precedes its caption across preserved blank paragraphs; direct exact-line reservation and paragraph-relative image bottom are observed; rendered position remains unassessed"
			}
		} else if observation.canBind && observation.KeepNext {
			observation.Verification, observation.Reason = "pass", "adjacent in-flow table and direct keepNext verified; rendered pagination remains unassessed"
		} else if observation.canBind {
			observation.Verification, observation.Reason = "fail", "adjacent table caption is missing direct keepNext"
		} else if assignment.Role == "figure_caption" && observation.Actual != "" && observation.Actual != "ambiguous" {
			observation.Reason = "in-flow image XML order observed; rendered caption position remains unassessed"
			if observation.ObjectKeepNext && observation.ObjectLineRule == "auto" {
				observation.Reason = "in-flow image and caption order observed; expanding line box and overflow-safe indentation are derived flow geometry safeguards; rendered position remains unassessed"
			}
		}
		observations = append(observations, observation)
	}
	return observations, nil
}

func tableCaptionBindingObservations(raw string, profile *templateprofile.Profile, assignments []roleclassify.Assignment) map[int]CaptionBindingObservation {
	targets := map[int]CaptionBindingObservation{}
	observations, err := InspectCaptionBindings(raw, profile, assignments)
	if err != nil {
		return targets
	}
	for _, observation := range observations {
		if observation.canBind {
			targets[observation.index] = observation
		}
	}
	return targets
}
