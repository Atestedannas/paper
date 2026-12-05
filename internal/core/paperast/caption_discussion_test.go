package paperast

import (
	"testing"

	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func TestChineseCaptionReferencesAndWhitespace(t *testing.T) {
	tests := []struct {
		text string
		role string
	}{
		{"图2-9给出了正序和负序的内环电流控制器结构框图。", "body_paragraph"},
		{"图 2-9 给出了正序和负序的内环电流控制器结构框图。", "body_paragraph"},
		{"图\u30002-9\u3000给出了正序和负序的内环电流控制器结构框图。", "body_paragraph"},
		{"图2-9给出了正序和负序的内环电流控制器结构框图", "body_paragraph"},
		{"表 2-1 列出了各控制器的实验参数。", "body_paragraph"},
		{"图3.1具体描绘了换流站的工作特性范围。", "body_paragraph"},
		{"图3-2 并联式四端MMC-MTDC拓扑结构", "figure_caption"},
		{"图 3-2 并联式四端MMC-MTDC拓扑结构", "figure_caption"},
		{"图\u30003-2\u3000并联式四端MMC-MTDC拓扑结构", "figure_caption"},
		{"图\u00a03-2 并联式四端MMC-MTDC拓扑结构", "figure_caption"},
		{"图\t3-2\t并联式四端MMC-MTDC拓扑结构", "figure_caption"},
		{"图1 显示器结构", "figure_caption"},
		{"图1 表明控制方式的流程图", "figure_caption"},
		{"图2-9 内环电流控制器结构框图（a）正序；（b）负序", "figure_caption"},
		{"表2-1 控制器参数", "table_caption"},
		{"表\u30002-1 控制器参数", "table_caption"},
		{"表\u00a02-1 控制器参数", "table_caption"},
		{"续\u3000表\u30002-1 控制器参数", "table_caption"},
		{"续\u00a0表\u00a02-1 控制器参数", "table_caption"},
		{"Figure 3-2 Topology diagram of the parallel four-terminal MMC-MTDC", "figure_caption"},
		{"Figure 3-2 shows the topology diagram.", "body_paragraph"},
	}
	for _, tt := range tests {
		t.Run(tt.text, func(t *testing.T) {
			xml := `<w:document><w:body><w:p><w:r><w:t>` + tt.text + `</w:t></w:r></w:p></w:body></w:document>`
			got := ExtractDocumentXML(xml)
			if len(got.Nodes) != 1 {
				t.Fatalf("ExtractDocumentXML(%q) nodes = %d, want 1", tt.text, len(got.Nodes))
			}
			if n := got.Nodes[0]; n.SemanticRole != tt.role || n.Text != tt.text {
				t.Errorf("ExtractDocumentXML(%q) = role:%s text:%q, want role:%s and unchanged text", tt.text, n.SemanticRole, n.Text, tt.role)
			}
		})
	}
}

func TestCaptionReferenceProseSurvivesIncorrectHeadingOutline(t *testing.T) {
	for _, tc := range []struct {
		name, properties string
		styles           map[int]templateprofile.StyleRule
	}{
		{name: "direct outline", properties: `<w:pPr><w:outlineLvl w:val="0"/></w:pPr>`},
		{name: "inherited outline", properties: `<w:pPr><w:pStyle w:val="CopiedHeading"/></w:pPr>`, styles: map[int]templateprofile.StyleRule{1: {OutlineLevel: "0", PropertyEvidence: map[string]templateprofile.PropertyEvidence{"OutlineLevel": {State: "resolved", Value: "0", Source: "paragraph_style"}}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			xml := `<w:document><w:body><w:p><w:r><w:t>1 绪论</w:t></w:r></w:p><w:p>` + tc.properties + `<w:r><w:t>图2-9给出了正序和负序的内环电流控制器结构框图。</w:t></w:r></w:p></w:body></w:document>`
			got := extractDocumentXML(xml, tc.styles)
			if n := got.Nodes[1]; n.SemanticRole != "body_paragraph" || n.LogicalLevel != 0 || len(n.Evidence) == 0 || n.Evidence[0] != "regex:caption_reference_prose" {
				t.Errorf("extractDocumentXML(reference with %s) = role:%s level:%d evidence:%v, want body with retained reference evidence", tc.name, n.SemanticRole, n.LogicalLevel, n.Evidence)
			}
		})
	}
}
