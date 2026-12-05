package ooxmlpatch

import (
	"encoding/xml"
	"fmt"
	"regexp"
	"strings"
)

var builtInHeadingName = regexp.MustCompile(`(?i)^heading\s*([1-9])$`)
var runningStyleArgument = regexp.MustCompile(`(?i)^\s*STYLEREF\s+(?:"([^"]+)"|([^\s\\]+))`)

// RunningHeaderStyleArguments resolves declared style names and IDs to field arguments.
func RunningHeaderStyleArguments(stylesXML []byte) (map[string]string, error) {
	var styles struct {
		Styles []struct {
			ID     string `xml:"styleId,attr"`
			Custom string `xml:"customStyle,attr"`
			Type   string `xml:"type,attr"`
			Name   struct {
				Value string `xml:"val,attr"`
			} `xml:"name"`
		} `xml:"style"`
	}
	if err := xml.Unmarshal(stylesXML, &styles); err != nil {
		return nil, fmt.Errorf("parse running-header styles: %w", err)
	}
	arguments := map[string]string{}
	for _, style := range styles.Styles {
		if style.Name.Value == "" {
			continue
		}
		argument := `"` + style.Name.Value + `"`
		level := builtInHeadingName.FindStringSubmatch(style.Name.Value)
		if len(level) == 0 {
			level = builtInHeadingName.FindStringSubmatch(style.ID)
		}
		if len(level) > 0 && style.Type == "paragraph" && style.Custom != "1" && !strings.EqualFold(style.Custom, "true") {
			argument = level[1]
		}
		// Exact custom names are resolved before aliases from identifiers below.
		arguments[strings.ToLower(style.Name.Value)] = argument
	}
	for _, style := range styles.Styles {
		argument, ok := arguments[strings.ToLower(style.Name.Value)]
		if _, named := arguments[strings.ToLower(style.ID)]; ok && !named {
			arguments[strings.ToLower(style.ID)] = argument
		}
	}
	return arguments, nil
}

// NormalizeStyleRef resolves the selector without changing field switches.
func NormalizeStyleRef(code string, arguments map[string]string) string {
	match := runningStyleArgument.FindStringSubmatchIndex(code)
	if match == nil {
		return code
	}
	start, end := match[2], match[3]
	if start < 0 {
		start, end = match[4], match[5]
		// Unquoted numbers select built-in heading levels, never style IDs.
		if end-start == 1 && code[start] >= '1' && code[start] <= '9' {
			return code
		}
	}
	argument, exists := arguments[strings.ToLower(code[start:end])]
	if !exists {
		return code
	}
	if match[2] >= 0 {
		start--
		end++
	}
	return code[:start] + argument + code[end:]
}
