package templatecompile

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"html"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

// PreparedTemplateVersion identifies the deliberately restricted slot pilot.
const PreparedTemplateVersion = "controlled-slot-template-v1"

// PreparedTerminalSectionPolicy keeps original section references until the
// shared template formatting stage applies page layout and header/footer rules.
const PreparedTerminalSectionPolicy = "preserve-source-sections-template-layout-applied-after-assembly"

var preparedSlotIDPattern = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

// SlotSpec declares an ordered container for original, unsplit source blocks.
type SlotSpec struct {
	ID           string   `json:"id"`
	Required     bool     `json:"required"`
	AllowedKinds []string `json:"allowed_kinds"`
}

// PreparedTemplate binds a derived empty-slot skeleton to the selected template.
// This manifest never upgrades user amendments into official school provenance.
type PreparedTemplate struct {
	Version               string     `json:"version"`
	SourcePath            string     `json:"source_path"`
	SourceSHA             string     `json:"source_sha256"`
	SkeletonPath          string     `json:"skeleton_path"`
	SkeletonSHA           string     `json:"skeleton_sha256"`
	ManifestPath          string     `json:"manifest_path"`
	Slots                 []SlotSpec `json:"slots"`
	TerminalSectionPolicy string     `json:"terminal_section_policy"`
}

// PrepareSlotTemplate removes template examples in a separate skeleton and
// creates explicit SDT containers; the selected template remains untouched.
// Only the terminal template section is retained as a layout reference. Fixed
// template cover content and intermediate sample sections are not inherited.
func PrepareSlotTemplate(ctx context.Context, templatePath, outDir string, profile *templateprofile.Profile, slots []SlotSpec) (*PreparedTemplate, error) {
	if ctx == nil {
		return nil, fmt.Errorf("prepare slot template context is nil")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if strings.TrimSpace(outDir) == "" {
		return nil, fmt.Errorf("prepared template output dir is required")
	}
	source, err := os.ReadFile(templatePath)
	if err != nil {
		return nil, fmt.Errorf("read selected template: %w", err)
	}
	sourceSHA := fmt.Sprintf("%x", sha256.Sum256(source))
	if profile == nil || profile.TemplateSHA == "" || profile.TemplateSHA != sourceSHA {
		return nil, fmt.Errorf("prepared template profile is not bound to selected template SHA256")
	}
	preparedSlots, err := validatePreparedSlots(slots)
	if err != nil {
		return nil, err
	}
	pkg, err := ooxmlpkg.Open(templatePath)
	if err != nil {
		return nil, fmt.Errorf("open selected template: %w", err)
	}
	raw, ok := pkg.Get("word/document.xml")
	if !ok {
		return nil, fmt.Errorf("selected template is missing word/document.xml")
	}
	document, err := SplitPreparedDocument(ctx, string(raw))
	if err != nil {
		return nil, err
	}
	var body strings.Builder
	for _, slot := range preparedSlots {
		body.WriteString(PreparedSlotXML(slot.ID, `<w:p/>`))
	}
	for i, element := range document.Elements {
		if element.Kind != "sectPr" {
			continue
		}
		if i != len(document.Elements)-1 {
			return nil, fmt.Errorf("template terminal section is not last")
		}
		body.WriteString(element.XML)
	}
	if err := pkg.Set("word/document.xml", []byte(document.Prefix+body.String()+document.Suffix)); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return nil, fmt.Errorf("create prepared template dir: %w", err)
	}
	dir, err := os.MkdirTemp(outDir, "prepared-"+sourceSHA[:12]+"-")
	if err != nil {
		return nil, fmt.Errorf("create prepared template package: %w", err)
	}
	path := filepath.Join(dir, "skeleton.docx")
	if err := pkg.Write(path); err != nil {
		return nil, fmt.Errorf("write prepared skeleton: %w", err)
	}
	skeleton, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read prepared skeleton hash: %w", err)
	}
	result := &PreparedTemplate{Version: PreparedTemplateVersion, SourcePath: templatePath, SourceSHA: sourceSHA, SkeletonPath: path, SkeletonSHA: fmt.Sprintf("%x", sha256.Sum256(skeleton)), ManifestPath: filepath.Join(dir, "prepared-template.json"), Slots: preparedSlots, TerminalSectionPolicy: PreparedTerminalSectionPolicy}
	manifest, err := json.MarshalIndent(result, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("encode prepared template manifest: %w", err)
	}
	if err := os.WriteFile(result.ManifestPath, append(manifest, '\n'), 0o644); err != nil {
		return nil, fmt.Errorf("write prepared template manifest: %w", err)
	}
	return result, nil
}

// PreparedSlotXML creates a resource-free container. Its child XML is already
// validated source markup and is deliberately not parsed and reserialized.
func PreparedSlotXML(id, content string) string {
	return `<w:sdt xmlns:w="` + preparedWordNamespace + `"><w:sdtPr><w:tag w:val="` + html.EscapeString("paper-slot:"+id) + `"/></w:sdtPr><w:sdtContent>` + content + `</w:sdtContent></w:sdt>`
}

// ValidatePreparedSlots checks manifests again at the assembly trust boundary.
func ValidatePreparedSlots(slots []SlotSpec) error {
	_, err := validatePreparedSlots(slots)
	return err
}

func validatePreparedSlots(slots []SlotSpec) ([]SlotSpec, error) {
	if len(slots) == 0 {
		return nil, fmt.Errorf("prepared template requires at least one slot")
	}
	seen := map[string]bool{}
	result := make([]SlotSpec, 0, len(slots))
	for _, slot := range slots {
		if !preparedSlotIDPattern.MatchString(slot.ID) || seen[slot.ID] {
			return nil, fmt.Errorf("prepared template slot id is invalid or duplicated: %q", slot.ID)
		}
		seen[slot.ID] = true
		if len(slot.AllowedKinds) == 0 {
			slot.AllowedKinds = []string{"p", "tbl", "sdt"}
		}
		for _, kind := range slot.AllowedKinds {
			if kind != "p" && kind != "tbl" && kind != "sdt" {
				return nil, fmt.Errorf("prepared slot %q has unsupported kind %q", slot.ID, kind)
			}
		}
		slot.AllowedKinds = append([]string(nil), slot.AllowedKinds...)
		result = append(result, slot)
	}
	return result, nil
}
