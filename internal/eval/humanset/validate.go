package humanset

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/paper-format-checker/backend/internal/core/documentrole"
	"github.com/paper-format-checker/backend/internal/core/paperast"
)

// ValidationSummary 汇总数据集校验、分集统计与一致性检验结果。
type ValidationSummary struct {
	ManifestVersion      string                 `json:"manifest_version"`
	SpecVersion          string                 `json:"spec_version"`
	AnnotationStatus     string                 `json:"annotation_status"`
	ExampleOnly          bool                   `json:"example_only"`
	DevDocs              int                    `json:"dev_docs"`
	HeldOutDocs          int                    `json:"heldout_docs"`
	KappaThreshold       float64                `json:"kappa_threshold"`
	AgreementByCategory  map[string]KappaResult `json:"agreement_by_category"`
	IneligibleCategories []string               `json:"ineligible_categories,omitempty"`
}

// LoadManifest 读取并严格校验 manifest.json 的 JSON 字段。
func LoadManifest(dir string) (Manifest, error) {
	data, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		return Manifest{}, fmt.Errorf("read manifest.json: %w", err)
	}
	var m Manifest
	if err := decodeStrictJSON(data, &m); err != nil {
		return Manifest{}, fmt.Errorf("parse manifest.json: %w", err)
	}
	return m, nil
}

// LoadAnnotation 读取并严格解析单份标注 JSON 文件。
func LoadAnnotation(path string) (AnnotationFile, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return AnnotationFile{}, err
	}
	var af AnnotationFile
	if err := decodeStrictJSON(data, &af); err != nil {
		return AnnotationFile{}, fmt.Errorf("parse %s: %w", filepath.Base(path), err)
	}
	return af, nil
}

// ValidateDataset 校验目录中的 manifest、防泄漏切分、三方独立性、留出集冻结哈希、
// 源 DOCX 节点对齐以及七个类别的 Cohen's κ 一致性。
func ValidateDataset(dir string) (*ValidationSummary, error) {
	manifest, err := LoadManifest(dir)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(manifest.Version) == "" {
		return nil, fmt.Errorf("manifest.version must be non-empty")
	}
	if manifest.SpecVersion != SpecVersion {
		return nil, fmt.Errorf("manifest.spec_version = %q, want %q", manifest.SpecVersion, SpecVersion)
	}
	if manifest.AnnotationStatus != StatusExampleNotCounted && manifest.AnnotationStatus != StatusHumanReviewed {
		return nil, fmt.Errorf("unsupported annotation_status %q", manifest.AnnotationStatus)
	}
	if len(manifest.Documents) == 0 {
		return nil, fmt.Errorf("manifest.documents must not be empty")
	}

	threshold := manifest.KappaThreshold
	if threshold <= 0 {
		threshold = DefaultKappaThreshold
	}
	if threshold > 1 {
		return nil, fmt.Errorf("invalid kappa_threshold %.4f", threshold)
	}

	seenDocIDs := make(map[string]bool, len(manifest.Documents))
	devSchools := make(map[string]string)
	heldOutSchools := make(map[string]string)
	devTemplates := make(map[string]string)
	heldOutTemplates := make(map[string]string)
	expectedHeldOutFiles := make(map[string]bool)
	devCount, heldOutCount := 0, 0

	for _, doc := range manifest.Documents {
		docID := strings.TrimSpace(doc.DocID)
		if docID == "" || seenDocIDs[docID] {
			return nil, fmt.Errorf("empty or duplicate doc_id %q", doc.DocID)
		}
		seenDocIDs[docID] = true

		schoolID := strings.TrimSpace(doc.SchoolID)
		templateID := strings.TrimSpace(doc.TemplateID)
		if schoolID == "" || templateID == "" {
			return nil, fmt.Errorf("doc %s missing school_id or template_id", docID)
		}

		switch doc.Split {
		case SplitDev:
			devCount++
			if prev, exists := heldOutSchools[schoolID]; exists {
				return nil, fmt.Errorf("school_id %q leaks across dev (%s) and heldout (%s)", schoolID, docID, prev)
			}
			if prev, exists := heldOutTemplates[templateID]; exists {
				return nil, fmt.Errorf("template_id %q leaks across dev (%s) and heldout (%s)", templateID, docID, prev)
			}
			devSchools[schoolID] = docID
			devTemplates[templateID] = docID
		case SplitHeldOut:
			heldOutCount++
			if prev, exists := devSchools[schoolID]; exists {
				return nil, fmt.Errorf("school_id %q leaks across dev (%s) and heldout (%s)", schoolID, prev, docID)
			}
			if prev, exists := devTemplates[templateID]; exists {
				return nil, fmt.Errorf("template_id %q leaks across dev (%s) and heldout (%s)", templateID, prev, docID)
			}
			heldOutSchools[schoolID] = docID
			heldOutTemplates[templateID] = docID
		default:
			return nil, fmt.Errorf("doc %s has invalid split %q", docID, doc.Split)
		}

		if err := validateThreeDistinctParticipants(doc); err != nil {
			return nil, fmt.Errorf("doc %s: %w", docID, err)
		}

		srcRel, err := normalizeRelativePath(doc.SourceDOCX)
		if err != nil {
			return nil, fmt.Errorf("doc %s source_docx: %w", docID, err)
		}
		tmplRel, err := normalizeRelativePath(doc.TemplateDOCX)
		if err != nil {
			return nil, fmt.Errorf("doc %s template_docx: %w", docID, err)
		}
		srcPath := filepath.Join(dir, filepath.FromSlash(srcRel))
		tmplPath := filepath.Join(dir, filepath.FromSlash(tmplRel))

		if err := verifyFileHash(srcPath, doc.SourceSHA256, false); err != nil {
			return nil, fmt.Errorf("doc %s source_docx hash: %w", docID, err)
		}
		if err := verifyFileHash(tmplPath, doc.TemplateSHA256, false); err != nil {
			return nil, fmt.Errorf("doc %s template_docx hash: %w", docID, err)
		}

		sourceNodeIDs, err := extractSourceNodeIDs(srcPath)
		if err != nil {
			return nil, fmt.Errorf("doc %s extract source AST: %w", docID, err)
		}

		roleSpecs := []struct {
			relPath   string
			wantRole  string
			wantAnnot string
		}{
			{doc.Annotations.AnnotatorA, "annotator_a", doc.AnnotatorA},
			{doc.Annotations.AnnotatorB, "annotator_b", doc.AnnotatorB},
			{doc.Annotations.Adjudicated, "adjudicator", doc.Adjudicator},
		}
		annPaths := make([]string, 0, 3)
		for _, spec := range roleSpecs {
			rel, err := normalizeRelativePath(spec.relPath)
			if err != nil {
				return nil, fmt.Errorf("doc %s %s path: %w", docID, spec.wantRole, err)
			}
			abs := filepath.Join(dir, filepath.FromSlash(rel))
			ann, err := LoadAnnotation(abs)
			if err != nil {
				return nil, fmt.Errorf("doc %s load %s: %w", docID, spec.wantRole, err)
			}
			if err := validateAnnotationContent(docID, spec.wantRole, spec.wantAnnot, ann, sourceNodeIDs); err != nil {
				return nil, fmt.Errorf("doc %s %s: %w", docID, spec.wantRole, err)
			}
			annPaths = append(annPaths, rel)
		}

		if doc.Split == SplitHeldOut {
			for _, rel := range append([]string{srcRel, tmplRel}, annPaths...) {
				expectedHeldOutFiles[rel] = true
			}
		}
	}

	if err := verifyHeldOutFrozenHashes(dir, manifest.HeldOutFilesSHA256, expectedHeldOutFiles); err != nil {
		return nil, err
	}

	agreement, err := ComputeDatasetAgreement(dir, manifest, threshold)
	if err != nil {
		return nil, err
	}
	var ineligible []string
	for _, cat := range AllCategories {
		res := agreement[cat]
		if !res.MeetsThreshold {
			ineligible = append(ineligible, cat)
		}
	}
	sort.Strings(ineligible)

	return &ValidationSummary{
		ManifestVersion:      manifest.Version,
		SpecVersion:          manifest.SpecVersion,
		AnnotationStatus:     manifest.AnnotationStatus,
		ExampleOnly:          manifest.AnnotationStatus == StatusExampleNotCounted,
		DevDocs:              devCount,
		HeldOutDocs:          heldOutCount,
		KappaThreshold:       threshold,
		AgreementByCategory:  agreement,
		IneligibleCategories: ineligible,
	}, nil
}

func validateThreeDistinctParticipants(doc DocumentEntry) error {
	a := strings.ToLower(strings.TrimSpace(doc.AnnotatorA))
	b := strings.ToLower(strings.TrimSpace(doc.AnnotatorB))
	adj := strings.ToLower(strings.TrimSpace(doc.Adjudicator))
	if a == "" || b == "" || adj == "" {
		return fmt.Errorf("annotator_a, annotator_b and adjudicator must all be non-empty")
	}
	if a == b || a == adj || b == adj {
		return fmt.Errorf("annotator_a (%q), annotator_b (%q) and adjudicator (%q) must be three distinct people",
			doc.AnnotatorA, doc.AnnotatorB, doc.Adjudicator)
	}
	if strings.TrimSpace(doc.AdjudicatedAt) == "" {
		return fmt.Errorf("adjudicated_at must be non-empty")
	}
	return nil
}

func verifyFileHash(path, expected string, normalizeText bool) error {
	expected = strings.ToLower(strings.TrimSpace(expected))
	if expected == "" {
		return fmt.Errorf("expected sha256 is empty")
	}
	actual, err := sha256File(path, normalizeText)
	if err != nil {
		return err
	}
	if actual != expected {
		return fmt.Errorf("sha256 mismatch: got %s want %s", actual, expected)
	}
	return nil
}

func verifyHeldOutFrozenHashes(dir string, recorded map[string]string, required map[string]bool) error {
	if len(required) > 0 && len(recorded) == 0 {
		return fmt.Errorf("heldout_files_sha256 must freeze all heldout documents and annotations")
	}
	normalizedRecorded := make(map[string]string, len(recorded))
	for rawPath, wantHash := range recorded {
		rel, err := normalizeRelativePath(rawPath)
		if err != nil {
			return fmt.Errorf("heldout_files_sha256 path: %w", err)
		}
		abs := filepath.Join(dir, filepath.FromSlash(rel))
		normalizeText := strings.HasSuffix(strings.ToLower(rel), ".json")
		if err := verifyFileHash(abs, wantHash, normalizeText); err != nil {
			return fmt.Errorf("frozen heldout file %s: %w", rel, err)
		}
		normalizedRecorded[rel] = wantHash
	}
	for rel := range required {
		if _, ok := normalizedRecorded[rel]; !ok {
			return fmt.Errorf("heldout file %q missing from heldout_files_sha256", rel)
		}
	}
	return nil
}

func extractSourceNodeIDs(docxPath string) (map[string]bool, error) {
	snapshot, err := paperast.Extract(docxPath)
	if err != nil {
		return nil, err
	}
	ids := make(map[string]bool, len(snapshot.Nodes))
	for _, n := range snapshot.Nodes {
		if n.NodeID != "" {
			ids[n.NodeID] = true
		}
	}
	return ids, nil
}

func validateAnnotationContent(docID, wantRole, wantAnnotator string, ann AnnotationFile, sourceNodeIDs map[string]bool) error {
	if ann.SpecVersion != SpecVersion {
		return fmt.Errorf("spec_version = %q, want %q", ann.SpecVersion, SpecVersion)
	}
	if ann.DocID != docID {
		return fmt.Errorf("doc_id = %q, want %q", ann.DocID, docID)
	}
	if ann.Role != wantRole {
		return fmt.Errorf("role = %q, want %q", ann.Role, wantRole)
	}
	if !strings.EqualFold(strings.TrimSpace(ann.Annotator), strings.TrimSpace(wantAnnotator)) {
		return fmt.Errorf("annotator = %q, want %q", ann.Annotator, wantAnnotator)
	}
	if strings.TrimSpace(ann.AnnotatedAt) == "" {
		return fmt.Errorf("annotated_at must be non-empty")
	}

	seenNodes := make(map[string]bool, len(ann.Nodes))
	for _, n := range ann.Nodes {
		id := strings.TrimSpace(n.NodeID)
		if id == "" || seenNodes[id] {
			return fmt.Errorf("empty or duplicate node_id %q", n.NodeID)
		}
		seenNodes[id] = true
		if !sourceNodeIDs[id] {
			return fmt.Errorf("node_id %q not found in source.docx", id)
		}
		if !documentrole.Valid(n.Role) {
			return fmt.Errorf("node %s has invalid role %q", id, n.Role)
		}
		if strings.TrimSpace(n.EvidenceNote) == "" {
			return fmt.Errorf("node %s missing evidence_note", id)
		}
	}

	seenRules := make(map[string]bool, len(ann.Rules))
	for _, r := range ann.Rules {
		if !documentrole.Valid(r.Role) {
			return fmt.Errorf("rule has invalid role %q", r.Role)
		}
		if strings.TrimSpace(r.Property) == "" || strings.TrimSpace(r.Want) == "" || strings.TrimSpace(r.EvidenceNote) == "" {
			return fmt.Errorf("rule (%s.%s) missing property, want or evidence_note", r.Role, r.Property)
		}
		key := r.Role + "|" + r.Property
		if seenRules[key] {
			return fmt.Errorf("duplicate rule annotation %s", key)
		}
		seenRules[key] = true
	}

	if err := validatePropertySlice("output", ann.Output, sourceNodeIDs); err != nil {
		return err
	}
	if err := validatePropertySlice("protected_output", ann.Protected, sourceNodeIDs); err != nil {
		return err
	}

	seenPage := make(map[string]bool, len(ann.Page))
	for _, p := range ann.Page {
		if strings.TrimSpace(p.SectionID) == "" || strings.TrimSpace(p.Property) == "" || strings.TrimSpace(p.Want) == "" || strings.TrimSpace(p.EvidenceNote) == "" {
			return fmt.Errorf("page annotation missing required field")
		}
		key := p.SectionID + "|" + p.Property
		if seenPage[key] {
			return fmt.Errorf("duplicate page annotation %s", key)
		}
		seenPage[key] = true
	}

	seenTable := make(map[string]bool, len(ann.Table))
	for _, tb := range ann.Table {
		if strings.TrimSpace(tb.TableID) == "" || strings.TrimSpace(tb.Property) == "" || strings.TrimSpace(tb.Want) == "" || strings.TrimSpace(tb.EvidenceNote) == "" {
			return fmt.Errorf("table annotation missing required field")
		}
		switch tb.Kind {
		case "data_table", "layout_table", "figure":
		default:
			return fmt.Errorf("table %s has invalid kind %q", tb.TableID, tb.Kind)
		}
		key := tb.TableID + "|" + tb.Property
		if seenTable[key] {
			return fmt.Errorf("duplicate table annotation %s", key)
		}
		seenTable[key] = true
	}

	seenHF := make(map[string]bool, len(ann.HeaderFooter))
	for _, hf := range ann.HeaderFooter {
		if strings.TrimSpace(hf.Part) == "" || strings.TrimSpace(hf.Property) == "" || strings.TrimSpace(hf.Want) == "" || strings.TrimSpace(hf.EvidenceNote) == "" {
			return fmt.Errorf("header_footer annotation missing required field")
		}
		key := hf.Part + "|" + hf.Property
		if seenHF[key] {
			return fmt.Errorf("duplicate header_footer annotation %s", key)
		}
		seenHF[key] = true
	}

	seenTOC := make(map[string]bool, len(ann.TOC))
	for _, tc := range ann.TOC {
		if strings.TrimSpace(tc.TargetID) == "" || strings.TrimSpace(tc.Property) == "" || strings.TrimSpace(tc.Want) == "" || strings.TrimSpace(tc.EvidenceNote) == "" {
			return fmt.Errorf("toc annotation missing required field")
		}
		key := tc.TargetID + "|" + tc.Property
		if seenTOC[key] {
			return fmt.Errorf("duplicate toc annotation %s", key)
		}
		seenTOC[key] = true
	}

	return nil
}

func validatePropertySlice(name string, items []PropertyAnnotation, sourceNodeIDs map[string]bool) error {
	seen := make(map[string]bool, len(items))
	for _, item := range items {
		id := strings.TrimSpace(item.NodeID)
		if !sourceNodeIDs[id] {
			return fmt.Errorf("%s node_id %q not found in source.docx", name, item.NodeID)
		}
		if !documentrole.Valid(item.Role) {
			return fmt.Errorf("%s node %s has invalid role %q", name, id, item.Role)
		}
		if strings.TrimSpace(item.Path) == "" || strings.TrimSpace(item.Want) == "" || strings.TrimSpace(item.EvidenceNote) == "" {
			return fmt.Errorf("%s node %s missing path, want or evidence_note", name, id)
		}
		key := id + "|" + item.Path
		if seen[key] {
			return fmt.Errorf("duplicate %s annotation %s", name, key)
		}
		seen[key] = true
	}
	return nil
}
