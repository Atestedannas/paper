package transplant

import (
	"context"
	"crypto/sha256"
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/repaircontract"
	"github.com/paper-format-checker/backend/internal/core/templatecompile"
)

// PreparedSourceBlock is one intact, direct source body child, including empty
// paragraphs. Index is zero based and never comes from a mutable paragraph AST.
type PreparedSourceBlock struct {
	Index  int    `json:"index"`
	Kind   string `json:"kind"`
	XML    string `json:"-"`
	SHA256 string `json:"sha256"`
}

// PreparedBinding assigns source blocks to one declared container.
type PreparedBinding struct {
	SlotID        string `json:"slot_id"`
	SourceIndexes []int  `json:"source_indexes"`
}

// PreparedAssemblyInput requires the source-preservation contract explicitly.
type PreparedAssemblyInput struct {
	SourcePath     string
	OutputPath     string
	Prepared       *templatecompile.PreparedTemplate
	Bindings       []PreparedBinding
	RepairContract *repaircontract.Contract
}

// PreparedAssemblyReport records engineering preservation checks, not visual
// compliance, independent review, or inheritance of a template cover layout.
type PreparedAssemblyReport struct {
	SourceSHA             string                           `json:"source_sha256"`
	SkeletonSHA           string                           `json:"skeleton_sha256"`
	OutputSHA             string                           `json:"output_sha256"`
	CoveredBlocks         int                              `json:"covered_blocks"`
	PreservedParts        int                              `json:"preserved_parts"`
	SourceSections        int                              `json:"source_sections"`
	OutputSections        int                              `json:"output_sections"`
	TerminalSectionPolicy string                           `json:"terminal_section_policy"`
	SlotPolicy            string                           `json:"slot_policy"`
	DependencyPolicy      string                           `json:"dependency_policy"`
	Bindings              []PreparedBinding                `json:"bindings"`
	StructureIssues       []repaircontract.ValidationIssue `json:"structure_issues"`
}

// ReadPreparedSourceBlocks returns original ordered p/tbl/sdt XML. Unsupported
// direct body elements are rejected instead of being discarded or flattened.
func ReadPreparedSourceBlocks(ctx context.Context, sourcePath string) ([]PreparedSourceBlock, error) {
	_, _, blocks, err := readPreparedSource(ctx, sourcePath)
	return blocks, err
}

// AssemblePrepared validates build-time skeleton slots and replays every bound
// source block once, in source order, into its original document envelope.
// The source dependency package is imported in full:
// source style/numbering/media/relationship IDs and all non-document parts keep
// their exact bytes. Prepared SDTs are build-time slots only: publication keeps
// source blocks in their original immediate body context, including source SDTs.
// Source section XML remains untouched; shared template formatting runs later.
func AssemblePrepared(ctx context.Context, input PreparedAssemblyInput) (*PreparedAssemblyReport, error) {
	if ctx == nil {
		return nil, fmt.Errorf("prepared assembly context is nil")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if input.RepairContract == nil || !input.RepairContract.Blocks("visible_content_rewrite") {
		return nil, fmt.Errorf("prepared assembly requires a contract blocking visible content rewrite")
	}
	if input.OutputPath == "" {
		return nil, fmt.Errorf("prepared assembly output path is required")
	}
	if _, err := os.Stat(input.OutputPath); err == nil {
		return nil, fmt.Errorf("prepared assembly output already exists")
	} else if !os.IsNotExist(err) {
		return nil, fmt.Errorf("stat prepared assembly output: %w", err)
	}
	skeleton, err := validatePreparedSkeleton(ctx, input.Prepared)
	if err != nil {
		return nil, err
	}
	sourceSHA, err := preparedFileSHA(input.SourcePath)
	if err != nil {
		return nil, err
	}
	pkg, document, blocks, err := readPreparedSource(ctx, input.SourcePath)
	if err != nil {
		return nil, err
	}
	body, orderedBindings, err := bindPreparedBlocks(input.Prepared.Slots, input.Bindings, blocks)
	if err != nil {
		return nil, err
	}
	// The template terminal section contains template relationship IDs. Keeping
	// the source terminal section avoids dangling header/footer references.
	if len(document.Elements) > 0 && document.Elements[len(document.Elements)-1].Kind == "sectPr" {
		body += document.Elements[len(document.Elements)-1].XML
	}
	assembledDocument, err := templatecompile.SplitPreparedDocument(ctx, document.Prefix+body+document.Suffix)
	if err != nil {
		return nil, fmt.Errorf("validate assembled document: %w", err)
	}
	if len(assembledDocument.Elements) != len(document.Elements) {
		return nil, fmt.Errorf("prepared assembly changed immediate source body context")
	}
	for i, element := range document.Elements {
		if assembledDocument.Elements[i] != element {
			return nil, fmt.Errorf("prepared assembly changed immediate source body element %d", i)
		}
	}
	before, err := repaircontract.CaptureStructure(input.SourcePath)
	if err != nil {
		return nil, err
	}
	if err := pkg.Set("word/document.xml", []byte(document.Prefix+body+document.Suffix)); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(input.OutputPath), 0o755); err != nil {
		return nil, fmt.Errorf("create prepared output dir: %w", err)
	}
	temp, err := os.CreateTemp(filepath.Dir(input.OutputPath), ".prepared-assembly-*.docx")
	if err != nil {
		return nil, fmt.Errorf("create prepared candidate: %w", err)
	}
	tempPath := temp.Name()
	defer func() { // A failed or renamed temporary candidate needs no further action.
		_ = os.Remove(tempPath)
	}()
	if err := temp.Close(); err != nil {
		return nil, err
	}
	if err := pkg.Write(tempPath); err != nil {
		return nil, fmt.Errorf("write prepared candidate: %w", err)
	}
	after, err := repaircontract.CaptureStructure(tempPath)
	if err != nil {
		return nil, err
	}
	issues := repaircontract.ValidateStructurePreserved(before, after)
	if len(issues) > 0 || before.Sections != after.Sections {
		return nil, fmt.Errorf("prepared assembly changed protected structure: %v", issues)
	}
	parts, err := validatePreparedParts(input.SourcePath, tempPath)
	if err != nil {
		return nil, err
	}
	if current, err := preparedFileSHA(input.SourcePath); err != nil || current != sourceSHA {
		return nil, fmt.Errorf("source changed during prepared assembly")
	}
	if current, err := preparedFileSHA(input.Prepared.SkeletonPath); err != nil || current != input.Prepared.SkeletonSHA {
		return nil, fmt.Errorf("skeleton changed during prepared assembly")
	}
	outputSHA, err := preparedFileSHA(tempPath)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := os.Rename(tempPath, input.OutputPath); err != nil {
		return nil, fmt.Errorf("publish prepared candidate: %w", err)
	}
	return &PreparedAssemblyReport{SourceSHA: sourceSHA, SkeletonSHA: skeleton.SkeletonSHA, OutputSHA: outputSHA, CoveredBlocks: len(blocks), PreservedParts: parts, SourceSections: before.Sections, OutputSections: after.Sections, TerminalSectionPolicy: templatecompile.PreparedTerminalSectionPolicy, SlotPolicy: "build-time-slots-source-body-context-restored", DependencyPolicy: "source-parts-unchanged;slots-build-time-only;source-body-context-restored", Bindings: orderedBindings, StructureIssues: issues}, nil
}

func readPreparedSource(ctx context.Context, sourcePath string) (*ooxmlpkg.DocxPackage, *templatecompile.PreparedDocument, []PreparedSourceBlock, error) {
	if ctx == nil {
		return nil, nil, nil, fmt.Errorf("prepared source context is nil")
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, nil, err
	}
	pkg, err := ooxmlpkg.Open(sourcePath)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("open prepared source: %w", err)
	}
	raw, ok := pkg.Get("word/document.xml")
	if !ok {
		return nil, nil, nil, fmt.Errorf("prepared source is missing word/document.xml")
	}
	document, err := templatecompile.SplitPreparedDocument(ctx, string(raw))
	if err != nil {
		return nil, nil, nil, err
	}
	var blocks []PreparedSourceBlock
	for i, element := range document.Elements {
		switch element.Kind {
		case "p", "tbl", "sdt":
			blocks = append(blocks, PreparedSourceBlock{Index: len(blocks), Kind: element.Kind, XML: element.XML, SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(element.XML)))})
		case "sectPr":
			if i != len(document.Elements)-1 {
				return nil, nil, nil, fmt.Errorf("source terminal section is not last")
			}
		default:
			return nil, nil, nil, fmt.Errorf("unsupported direct source body element %q", element.Kind)
		}
	}
	if len(blocks) == 0 {
		return nil, nil, nil, fmt.Errorf("prepared source contains no content blocks")
	}
	return pkg, document, blocks, nil
}

func validatePreparedSkeleton(ctx context.Context, prepared *templatecompile.PreparedTemplate) (*templatecompile.PreparedTemplate, error) {
	if prepared == nil || prepared.Version != templatecompile.PreparedTemplateVersion || prepared.TerminalSectionPolicy != templatecompile.PreparedTerminalSectionPolicy {
		return nil, fmt.Errorf("prepared template version or section policy is unsupported")
	}
	if err := templatecompile.ValidatePreparedSlots(prepared.Slots); err != nil {
		return nil, err
	}
	if sha, err := preparedFileSHA(prepared.SourcePath); err != nil || sha != prepared.SourceSHA {
		return nil, fmt.Errorf("selected template SHA256 differs from prepared provenance")
	}
	if sha, err := preparedFileSHA(prepared.SkeletonPath); err != nil || sha != prepared.SkeletonSHA {
		return nil, fmt.Errorf("prepared skeleton SHA256 differs from prepared provenance")
	}
	pkg, err := ooxmlpkg.Open(prepared.SkeletonPath)
	if err != nil {
		return nil, err
	}
	raw, ok := pkg.Get("word/document.xml")
	if !ok {
		return nil, fmt.Errorf("prepared skeleton is missing word/document.xml")
	}
	document, err := templatecompile.SplitPreparedDocument(ctx, string(raw))
	if err != nil {
		return nil, err
	}
	original, err := ooxmlpkg.Open(prepared.SourcePath)
	if err != nil {
		return nil, err
	}
	originalRaw, ok := original.Get("word/document.xml")
	if !ok {
		return nil, fmt.Errorf("selected template is missing word/document.xml")
	}
	originalDocument, err := templatecompile.SplitPreparedDocument(ctx, string(originalRaw))
	if err != nil {
		return nil, err
	}
	terminal := ""
	if len(originalDocument.Elements) > 0 && originalDocument.Elements[len(originalDocument.Elements)-1].Kind == "sectPr" {
		terminal = originalDocument.Elements[len(originalDocument.Elements)-1].XML
	}
	expectedElements := len(prepared.Slots)
	if terminal != "" {
		expectedElements++
	}
	if len(document.Elements) != expectedElements {
		return nil, fmt.Errorf("prepared skeleton contains undeclared fixed content")
	}
	for i, slot := range prepared.Slots {
		if document.Elements[i].Kind != "sdt" || document.Elements[i].XML != templatecompile.PreparedSlotXML(slot.ID, `<w:p/>`) {
			return nil, fmt.Errorf("prepared skeleton slot %q is missing, changed, or not empty", slot.ID)
		}
	}
	if terminal != "" && document.Elements[len(document.Elements)-1].XML != terminal {
		return nil, fmt.Errorf("prepared skeleton terminal section differs from selected template")
	}
	return prepared, nil
}

func bindPreparedBlocks(slots []templatecompile.SlotSpec, bindings []PreparedBinding, blocks []PreparedSourceBlock) (string, []PreparedBinding, error) {
	known, bySlot := map[string]templatecompile.SlotSpec{}, map[string]PreparedBinding{}
	for _, slot := range slots {
		known[slot.ID] = slot
	}
	for _, binding := range bindings {
		if _, ok := known[binding.SlotID]; !ok {
			return "", nil, fmt.Errorf("binding references unknown prepared slot %q", binding.SlotID)
		}
		if _, ok := bySlot[binding.SlotID]; ok {
			return "", nil, fmt.Errorf("duplicate prepared binding for slot %q", binding.SlotID)
		}
		bySlot[binding.SlotID] = binding
	}
	var body strings.Builder
	var ordered []PreparedBinding
	next := 0
	for _, slot := range slots {
		binding := bySlot[slot.ID]
		meaningful := false
		var content strings.Builder
		for _, index := range binding.SourceIndexes {
			if index != next || index >= len(blocks) {
				return "", nil, fmt.Errorf("prepared slot %q source index %d is duplicated, missing, or out of order; want %d", slot.ID, index, next)
			}
			block := blocks[index]
			allowed := len(slot.AllowedKinds) == 0
			for _, kind := range slot.AllowedKinds {
				if kind == block.Kind {
					allowed = true
				}
			}
			if !allowed {
				return "", nil, fmt.Errorf("prepared slot %q does not accept source kind %q", slot.ID, block.Kind)
			}
			content.WriteString(block.XML)
			meaningful = meaningful || preparedBlockHasContent(block)
			next++
		}
		if slot.Required && !meaningful {
			return "", nil, fmt.Errorf("required prepared slot %q has no meaningful source content", slot.ID)
		}
		if len(binding.SourceIndexes) > 0 {
			// New SDT ancestors change paragraph-relative floating anchor layout
			// in WPS. Elide only our build-time container, keeping source SDTs.
			body.WriteString(content.String())
			binding.SourceIndexes = append([]int(nil), binding.SourceIndexes...)
			ordered = append(ordered, binding)
		}
	}
	if next != len(blocks) {
		return "", nil, fmt.Errorf("prepared bindings cover %d source blocks, want all %d", next, len(blocks))
	}
	return body.String(), ordered, nil
}

func preparedBlockHasContent(block PreparedSourceBlock) bool {
	if block.Kind == "tbl" {
		return true
	}
	d := xml.NewDecoder(strings.NewReader(block.XML))
	inText := false
	for {
		token, err := d.Token()
		if err == io.EOF {
			return false
		}
		if err != nil {
			return false
		}
		switch value := token.(type) {
		case xml.StartElement:
			switch value.Name.Local {
			case "drawing", "pict", "oMath", "oMathPara", "object", "sym", "tbl", "fldChar", "footnoteReference", "endnoteReference":
				return true
			case "t":
				inText = true
			}
		case xml.EndElement:
			if value.Name.Local == "t" {
				inText = false
			}
		case xml.CharData:
			if inText && strings.TrimSpace(string(value)) != "" {
				return true
			}
		}
	}
}

func preparedFileSHA(path string) (string, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read prepared input hash: %w", err)
	}
	return fmt.Sprintf("%x", sha256.Sum256(content)), nil
}

func validatePreparedParts(sourcePath, outputPath string) (int, error) {
	source, err := ooxmlpkg.Open(sourcePath)
	if err != nil {
		return 0, err
	}
	output, err := ooxmlpkg.Open(outputPath)
	if err != nil {
		return 0, err
	}
	if len(source.Names()) != len(output.Names()) {
		return 0, fmt.Errorf("prepared assembly changed dependency part count")
	}
	count := 0
	for _, name := range source.Names() {
		if name == "word/document.xml" {
			continue
		}
		before, beforeOK := source.Get(name)
		after, afterOK := output.Get(name)
		if !beforeOK || !afterOK || string(before) != string(after) {
			return 0, fmt.Errorf("prepared assembly changed source dependency %q", name)
		}
		count++
	}
	return count, nil
}
