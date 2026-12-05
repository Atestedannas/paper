package templateapply

import (
	"strings"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
)

// figureReservationStyleSafety rejects inherited pagination or unsupported
// paragraph properties that the effective line-height resolver does not expose.
func figureReservationStyleSafety(path string) func(*splitMathElement) bool {
	unsafe := func(*splitMathElement) bool { return false }
	pkg, err := ooxmlpkg.Open(path)
	if err != nil {
		return unsafe
	}
	styles := map[string]*splitMathElement{}
	defaultID := ""
	raw, hasStyles := pkg.Get("word/styles.xml")
	if hasStyles {
		root, _, err := readSplitMathElements(string(raw))
		if err != nil || root == nil || !root.is(splitMathWordNS, "styles") || root.opaque {
			return unsafe
		}
		defaults, unique := figureReservationUniqueChild(root, "docDefaults")
		if !unique {
			return unsafe
		}
		if defaults != nil {
			pDefault, unique := figureReservationUniqueChild(defaults, "pPrDefault")
			if !unique {
				return unsafe
			}
			if pDefault != nil {
				properties, unique := figureReservationUniqueChild(pDefault, "pPr")
				if !unique || !figureReservationPropertiesSafe(properties) {
					return unsafe
				}
			}
		}
		for _, style := range root.children {
			if !style.is(splitMathWordNS, "style") {
				continue
			}
			id := style.attr(splitMathWordNS, "styleId")
			if id == "" || styles[id] != nil {
				return unsafe
			}
			styles[id] = style
			if style.attr(splitMathWordNS, "type") != "paragraph" {
				continue
			}
			for _, attribute := range style.Attr {
				if attribute.Name.Space == splitMathWordNS && attribute.Name.Local == "default" && !figureReservationOn(attribute.Value) && !figureReservationOff(attribute.Value) {
					return unsafe
				}
			}
			if figureReservationOn(style.attr(splitMathWordNS, "default")) {
				if defaultID != "" {
					return unsafe
				}
				defaultID = id
			}
		}
	}
	return func(p *splitMathElement) bool {
		if p == nil || !p.is(splitMathWordNS, "p") || p.opaque || p.externallyScoped {
			return false
		}
		properties, unique := figureReservationUniqueChild(p, "pPr")
		if !unique || !figureReservationPropertiesSafe(properties) {
			return false
		}
		id := defaultID
		if properties != nil {
			if reference, unique := figureReservationUniqueChild(properties, "pStyle"); !unique {
				return false
			} else if reference != nil {
				id = reference.attr(splitMathWordNS, "val")
				if id == "" {
					return false
				}
			}
		}
		// Minimal packages without a styles part have no inherited properties.
		if !hasStyles {
			return true
		}
		seen := map[string]bool{}
		for id != "" {
			style := styles[id]
			if style == nil || seen[id] || style.attr(splitMathWordNS, "type") != "paragraph" {
				return false
			}
			seen[id] = true
			properties, unique := figureReservationUniqueChild(style, "pPr")
			if !unique || !figureReservationPropertiesSafe(properties) {
				return false
			}
			base, unique := figureReservationUniqueChild(style, "basedOn")
			if !unique {
				return false
			}
			id = ""
			if base != nil {
				id = base.attr(splitMathWordNS, "val")
				if id == "" {
					return false
				}
			}
		}
		return true
	}
}

func figureReservationUniqueChild(parent *splitMathElement, local string) (*splitMathElement, bool) {
	child := figureChild(parent, splitMathWordNS, local)
	count := 0
	for _, candidate := range parent.children {
		if candidate.is(splitMathWordNS, local) {
			count++
		}
	}
	return child, count <= 1
}

func figureReservationPropertiesSafe(properties *splitMathElement) bool {
	if properties == nil {
		return true
	}
	if !properties.is(splitMathWordNS, "pPr") || properties.opaque || strings.TrimSpace(properties.text) != "" {
		return false
	}
	for _, child := range properties.children {
		if child.is(splitMathWordNS, "suppressAutoHyphens") || child.is(splitMathWordNS, "bidi") || child.is(splitMathWordNS, "contextualSpacing") {
			if child.opaque || len(child.children) != 0 || strings.TrimSpace(child.text) != "" {
				return false
			}
			for _, attribute := range child.Attr {
				if attribute.Name.Space != splitMathWordNS || attribute.Name.Local != "val" {
					return false
				}
			}
			value := child.attr(splitMathWordNS, "val")
			if child.Name.Local == "suppressAutoHyphens" {
				if value != "" && !figureReservationOn(value) && !figureReservationOff(value) {
					return false
				}
			} else if !figureReservationOff(value) {
				return false
			}
			continue
		}
		if !figurePlainProperties(child) {
			return false
		}
		if child.is(splitMathWordNS, "spacing") {
			for _, attribute := range child.Attr {
				if attribute.Name.Space == splitMathWordNS && (attribute.Name.Local == "beforeAutospacing" || attribute.Name.Local == "afterAutospacing") && !figureReservationOff(attribute.Value) {
					return false
				}
			}
		}
	}
	return true
}

func figureReservationOn(value string) bool { return value == "1" || value == "true" || value == "on" }

func figureReservationOff(value string) bool {
	return value == "0" || value == "false" || value == "off"
}
