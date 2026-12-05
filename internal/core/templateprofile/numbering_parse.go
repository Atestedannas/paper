package templateprofile

import (
	"encoding/xml"
	"fmt"
	"strconv"
)

type numberingValueXML struct {
	Value string `xml:"val,attr"`
}

type numberingLevelXML struct {
	Index   *int               `xml:"ilvl,attr"`
	Start   *numberingValueXML `xml:"start"`
	Format  numberingValueXML  `xml:"numFmt"`
	Text    numberingValueXML  `xml:"lvlText"`
	Style   numberingValueXML  `xml:"pStyle"`
	Legal   *numberingValueXML `xml:"isLgl"`
	Restart *numberingValueXML `xml:"lvlRestart"`
	Body    string             `xml:",innerxml"`
}

func parseNumberingLevelXML(abstractID int, raw numberingLevelXML) (NumberingLevel, bool) {
	if raw.Index == nil || *raw.Index < 0 || *raw.Index > 8 {
		return NumberingLevel{}, false
	}
	level := NumberingLevel{Level: *raw.Index, Start: 1, LvlRestart: -1, NumFmt: raw.Format.Value, LvlText: raw.Text.Value, PStyle: raw.Style.Value}
	if raw.Start != nil {
		value, err := strconv.Atoi(raw.Start.Value)
		if err != nil || value < 0 {
			return NumberingLevel{}, false
		}
		level.Start = value
	}
	if raw.Restart != nil {
		value, err := strconv.Atoi(raw.Restart.Value)
		if err != nil || value < 0 {
			return NumberingLevel{}, false
		}
		level.LvlRestart = value
	}
	if raw.Legal != nil {
		level.IsLgl = raw.Legal.Value != "0" && raw.Legal.Value != "false" && raw.Legal.Value != "off"
	}
	level.Style = extractNumberingLevelStyle(abstractID, level.Level, raw.Body)
	return level, true
}

func parseNumberingDocumentXML(raw string) *NumberingProfile {
	var document struct {
		Abstracts []struct {
			ID     *int                `xml:"abstractNumId,attr"`
			Levels []numberingLevelXML `xml:"lvl"`
		} `xml:"abstractNum"`
		Instances []struct {
			ID        *int               `xml:"numId,attr"`
			Abstract  *numberingValueXML `xml:"abstractNumId"`
			Overrides []struct {
				Index *int               `xml:"ilvl,attr"`
				Start *numberingValueXML `xml:"startOverride"`
				Level *numberingLevelXML `xml:"lvl"`
			} `xml:"lvlOverride"`
		} `xml:"num"`
	}
	if err := xml.Unmarshal([]byte(raw), &document); err != nil {
		return nil
	}
	profile := &NumberingProfile{AbstractNums: map[int][]NumberingLevel{}, NumToAbs: map[int]int{}, Overrides: map[int]map[int]NumberingOverride{}}
	for _, abstract := range document.Abstracts {
		if abstract.ID == nil || *abstract.ID < 0 {
			continue
		}
		for _, rawLevel := range abstract.Levels {
			if level, ok := parseNumberingLevelXML(*abstract.ID, rawLevel); ok {
				profile.AbstractNums[*abstract.ID] = append(profile.AbstractNums[*abstract.ID], level)
			}
		}
	}
	for _, instance := range document.Instances {
		if instance.ID == nil || *instance.ID <= 0 || instance.Abstract == nil {
			continue
		}
		abstractID, err := strconv.Atoi(instance.Abstract.Value)
		if err != nil || abstractID < 0 {
			continue
		}
		profile.NumToAbs[*instance.ID] = abstractID
		seen := map[int]bool{}
		for _, rawOverride := range instance.Overrides {
			if rawOverride.Index == nil || *rawOverride.Index < 0 || *rawOverride.Index > 8 {
				continue
			}
			if profile.Overrides[*instance.ID] == nil {
				profile.Overrides[*instance.ID] = map[int]NumberingOverride{}
			}
			profile.Overrides[*instance.ID][*rawOverride.Index] = NumberingOverride{Invalid: true}
			if seen[*rawOverride.Index] {
				continue
			}
			seen[*rawOverride.Index] = true
			override := NumberingOverride{}
			if rawOverride.Level != nil {
				level, ok := parseNumberingLevelXML(abstractID, *rawOverride.Level)
				if !ok || level.Level != *rawOverride.Index {
					continue
				}
				label := fmt.Sprintf("numbering_instance:%d:%d", *instance.ID, *rawOverride.Index)
				level.Style.Label = label
				level.Style.InheritanceChain = []string{label}
				override.Level = &level
			}
			if rawOverride.Start != nil {
				value, err := strconv.Atoi(rawOverride.Start.Value)
				if err != nil || value < 0 {
					continue
				}
				override.Start = &value
			}
			profile.Overrides[*instance.ID][*rawOverride.Index] = override
		}
	}
	if len(profile.AbstractNums) == 0 {
		return nil
	}
	return profile
}
