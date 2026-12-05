package coveridentity

import (
	"encoding/xml"
	"io"
	"strings"
)

// safeCoverDecorations permits only an isolated, text-free VML line run. It is
// never writable; the writer's byte contract preserves the entire run. Images,
// text boxes, mixed text/shape runs and any other pict payload remain protected.
func safeCoverDecorations(raw string) bool {
	type node struct {
		name     xml.Name
		text     strings.Builder
		children []*node
	}
	root := &node{}
	stack := []*node{root}
	d := xml.NewDecoder(strings.NewReader(raw))
	for {
		token, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return false
		}
		switch e := token.(type) {
		case xml.StartElement:
			n := &node{name: e.Name}
			parent := stack[len(stack)-1]
			parent.children = append(parent.children, n)
			stack = append(stack, n)
		case xml.CharData:
			stack[len(stack)-1].text.Write(e)
		case xml.EndElement:
			if len(stack) <= 1 {
				return false
			}
			stack = stack[:len(stack)-1]
		}
	}
	var visit func(*node, *node) bool
	visit = func(n, parent *node) bool {
		if n.name.Local == "pict" {
			if !wordName(n.name) || parent == nil || !wordName(parent.name) || parent.name.Local != "r" || strings.TrimSpace(n.text.String()) != "" || len(n.children) != 1 {
				return false
			}
			line := n.children[0]
			if line.name.Local != "line" || (line.name.Space != "urn:schemas-microsoft-com:vml" && line.name.Space != "v") || len(line.children) != 0 || strings.TrimSpace(line.text.String()) != "" || strings.TrimSpace(parent.text.String()) != "" {
				return false
			}
			for _, child := range parent.children {
				if child != n && (!wordName(child.name) || child.name.Local != "rPr") {
					return false
				}
			}
		}
		for _, child := range n.children {
			if !visit(child, n) {
				return false
			}
		}
		return true
	}
	return visit(root, nil)
}
