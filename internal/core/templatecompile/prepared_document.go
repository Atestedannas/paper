package templatecompile

import (
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"strings"
)

const preparedWordNamespace = "http://schemas.openxmlformats.org/wordprocessingml/2006/main"

// PreparedElement retains a direct body child without reserializing its XML.
type PreparedElement struct {
	Kind string
	XML  string
}

// PreparedDocument retains the source document namespace and body envelopes.
type PreparedDocument struct {
	Prefix   string
	Suffix   string
	Elements []PreparedElement
}

// SplitPreparedDocument reads direct body children with exact original bytes.
// It rejects foreign body content instead of silently dropping unsupported XML.
func SplitPreparedDocument(ctx context.Context, raw string) (*PreparedDocument, error) {
	if ctx == nil {
		return nil, fmt.Errorf("prepared document context is nil")
	}
	d := xml.NewDecoder(strings.NewReader(raw))
	result := &PreparedDocument{}
	depth, bodyDepth, childStart := 0, 0, 0
	childKind := ""
	bodyFound, bodyClosed := false, false
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		offset := int(d.InputOffset())
		token, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("parse prepared document: %w", err)
		}
		switch value := token.(type) {
		case xml.StartElement:
			depth++
			if depth == 1 && (value.Name.Local != "document" || value.Name.Space != preparedWordNamespace) {
				return nil, fmt.Errorf("prepared document has no WordprocessingML document root")
			}
			if depth == 2 {
				if value.Name.Local != "body" || value.Name.Space != preparedWordNamespace || bodyFound {
					return nil, fmt.Errorf("prepared document requires exactly one body")
				}
				bodyFound, bodyDepth = true, depth
				result.Prefix = raw[:int(d.InputOffset())]
			} else if bodyFound && !bodyClosed && depth == bodyDepth+1 {
				if value.Name.Space != preparedWordNamespace {
					return nil, fmt.Errorf("unsupported foreign body element %q", value.Name.Local)
				}
				childStart, childKind = offset, value.Name.Local
			}
		case xml.EndElement:
			if bodyFound && !bodyClosed && depth == bodyDepth+1 {
				result.Elements = append(result.Elements, PreparedElement{Kind: childKind, XML: raw[childStart:int(d.InputOffset())]})
			}
			if bodyFound && !bodyClosed && depth == bodyDepth {
				result.Suffix, bodyClosed = raw[offset:], true
			}
			depth--
		case xml.CharData:
			if depth == bodyDepth && bodyFound && !bodyClosed && strings.TrimSpace(string(value)) != "" {
				return nil, fmt.Errorf("prepared document has text outside body elements")
			}
		case xml.Comment, xml.Directive, xml.ProcInst:
			if bodyFound && !bodyClosed && depth == bodyDepth {
				return nil, fmt.Errorf("unsupported body-level XML annotation")
			}
		}
	}
	if !bodyFound || !bodyClosed {
		return nil, fmt.Errorf("prepared document has no complete body")
	}
	return result, nil
}
