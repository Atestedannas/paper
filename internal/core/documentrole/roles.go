// Package documentrole defines the role vocabulary at classifier, rule and
// formatter boundaries. Section names describe regions, not paragraph roles.
package documentrole

import "strings"

// Version changes when the meaning of an existing role changes.
const Version = "document-role-v1"

// Role names are strings for compatibility with existing JSON and templates.
const (
	Unknown        = "unknown"
	Body           = "body"
	BodyParagraph  = "body_paragraph"
	AbstractTitle  = "abstract_title"
	AbstractBody   = "abstract_body"
	AbstractCN     = "abstract_cn" // Legacy inline Chinese abstract label and content.
	AbstractEN     = "abstract_en" // English title or inline label; text disambiguates.
	AbstractENBody = "abstract_en_body"
)

// Names is the shared boundary vocabulary, including legacy aliases. It does
// not include structural AST nodes such as tables, blank paragraphs or headers.
const Names = "cover, cover_title, cover_date, title, originality_declaration, originality_declaration_title, authorization_declaration, authorization_declaration_title, declaration_signature, declaration_signature_dual, declaration_date, ai_tool_declaration, ai_tool_declaration_title, taskbook_title, taskbook, review_form_title, review_form, defense_results_title, defense_results, template_note, template_example, formula_number, abstract_title, abstract_body, abstract_cn, abstract_en, abstract_en_title, abstract_en_body, keywords_cn, keywords_en, toc_title, toc_entry, heading_1, heading_2, heading_3, heading_4, body, body_paragraph, table_caption, figure_caption, formula, references_title, references, acknowledgements_title, acknowledgements, appendix_title, appendix, unknown"

// Valid reports whether a role belongs to the versioned boundary vocabulary.
func Valid(role string) bool {
	for _, name := range strings.Split(Names, ", ") {
		if role == name {
			return true
		}
	}
	return false
}

// AST maps boundary roles to AST roles without collapsing content into titles.
func AST(role string) (string, int) {
	switch role {
	case "abstract_en_title":
		return AbstractEN, 0
	case "heading_1":
		return "heading", 1
	case "heading_2":
		return "heading", 2
	case "heading_3":
		return "heading", 3
	case "heading_4":
		return "heading", 4
	case Body:
		return BodyParagraph, 0
	default:
		return role, 0
	}
}
