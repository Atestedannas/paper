package service

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/paper-format-checker/backend/internal/core/paperast"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateapply"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

// ComparisonRemediation binds an explicit format-quality request to one student
// source and school template. These additions are not school-issued rules.
type ComparisonRemediation struct {
	SchemaVersion             string                           `json:"schema_version"`
	Authority                 string                           `json:"authority"`
	SourceSHA256              string                           `json:"source_sha256"`
	TemplateSHA256            string                           `json:"template_sha256"`
	CompressFrontmatterBlanks bool                             `json:"compress_frontmatter_blanks"`
	SyncTOCTitlePunctuation   bool                             `json:"sync_toc_title_punctuation"`
	LayoutQuality             *templateapply.LayoutQualityPlan `json:"layout_quality,omitempty"`
}

// Flow supplements can change pagination, never a paragraph's semantic role.
// Bind them to frozen source classifications and retain school-explicit choices.
func validateComparisonFlowSource(plan *templateapply.LayoutQualityPlan, profile *templateprofile.Profile, assignments []roleclassify.Assignment) error {
	if plan == nil {
		return nil
	}
	for _, target := range plan.FlowParagraphs {
		contextHeading := ""
		contextTrusted := false
		matches := 0
		for _, assignment := range assignments {
			isHeading := assignment.Role == "heading_1" || assignment.Role == "heading_2" || assignment.Role == "heading_3" || assignment.Role == "heading_4"
			if isHeading || assignment.Role == "references_title" || assignment.Role == "acknowledgements_title" || assignment.Role == "appendix_title" {
				contextHeading = assignment.Text
				contextTrusted = assignment.Trusted && assignment.ReviewReason == ""
			}
			digest := sha256.Sum256([]byte(assignment.Text))
			if contextHeading != target.ContextHeading || hex.EncodeToString(digest[:]) != target.TextSHA256 {
				continue
			}
			matches++
			roleOK := (target.Role == "body_heading" && isHeading) || (target.Role == "body_label" && assignment.Role == "body") || (target.Role == "references_entry" && assignment.Role == "references")
			if !contextTrusted || !roleOK || !assignment.Trusted || assignment.ReviewReason != "" {
				return fmt.Errorf("layout flow target %s lacks a trusted matching source role", target.TextSHA256)
			}
			if rule, found := templateapply.RoleStyleRequirementForText(profile, assignment.Role, assignment.Text); found {
				for _, property := range []struct {
					name                  string
					requested, set, value bool
				}{{"KeepNext", target.KeepNext, rule.KeepNextSet, rule.KeepNext}, {"KeepLines", target.KeepLines, rule.KeepLinesSet, rule.KeepLines}} {
					if property.requested && property.set && !property.value && strings.HasPrefix(rule.PropertyEvidence[property.name].Source, "explicit_requirement:") {
						return fmt.Errorf("layout flow target %s conflicts with school-explicit %s", target.TextSHA256, property.name)
					}
				}
			}
		}
		if matches != 1 {
			return fmt.Errorf("layout flow target %s has %d source matches, want one", target.TextSHA256, matches)
		}
	}
	return nil
}

// ComparisonRemediationResult records actual changes before preservation gates.
type ComparisonRemediationResult struct {
	Authority                 string                              `json:"authority"`
	CompressedBlankParagraphs int                                 `json:"compressed_blank_paragraphs"`
	FlowReviewRequired        bool                                `json:"flow_review_required,omitempty"`
	TOCTitleRepairs           []paperast.TOCTitleRepair           `json:"toc_title_repairs,omitempty"`
	LayoutChanges             []templateapply.LayoutQualityChange `json:"layout_changes,omitempty"`
}

func loadComparisonRemediation(path string, source, template ComparisonArtifact) (*ComparisonRemediation, ComparisonArtifact, error) {
	artifact, err := comparisonInputArtifact(path)
	if err != nil {
		return nil, artifact, err
	}
	data, err := os.ReadFile(artifact.Path)
	if err != nil {
		return nil, artifact, err
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var spec ComparisonRemediation
	if err := decoder.Decode(&spec); err != nil {
		return nil, artifact, fmt.Errorf("decode comparison remediation: %w", err)
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return nil, artifact, fmt.Errorf("comparison remediation must contain one JSON object")
	}
	if spec.SchemaVersion != "comparison-remediation-v1" || spec.Authority != "user_requested_layout_quality" {
		return nil, artifact, fmt.Errorf("unsupported comparison remediation schema or authority")
	}
	if !strings.EqualFold(spec.SourceSHA256, source.SHA256) || !strings.EqualFold(spec.TemplateSHA256, template.SHA256) {
		return nil, artifact, fmt.Errorf("comparison remediation does not bind this student source and school template")
	}
	if !spec.CompressFrontmatterBlanks && !spec.SyncTOCTitlePunctuation && spec.LayoutQuality == nil {
		return nil, artifact, fmt.Errorf("comparison remediation has no requested action")
	}
	if plan := spec.LayoutQuality; plan != nil {
		if plan.Authority != spec.Authority || !strings.EqualFold(plan.SourceSHA256, source.SHA256) || !strings.EqualFold(plan.DocumentSHA256, source.SHA256) {
			return nil, artifact, fmt.Errorf("layout quality plan does not bind the original student source")
		}
	}
	return &spec, artifact, nil
}

func applyComparisonRemediation(path string, source ComparisonArtifact, sourceNodes []paperast.Node, spec *ComparisonRemediation) (*ComparisonRemediationResult, error) {
	if spec == nil {
		return nil, nil
	}
	result := &ComparisonRemediationResult{Authority: spec.Authority, FlowReviewRequired: spec.LayoutQuality != nil && len(spec.LayoutQuality.FlowParagraphs) > 0}
	if spec.CompressFrontmatterBlanks {
		candidate, err := comparisonInputArtifact(path)
		if err != nil {
			return result, err
		}
		changed, err := templateapply.ApplyFrontmatterBlankGeometry(path, templateapply.FrontmatterBlankGeometrySpec{SourcePath: source.Path, SourceSHA256: source.SHA256, DocumentSHA256: candidate.SHA256, Authority: spec.Authority})
		if err != nil {
			return result, fmt.Errorf("frontmatter blank geometry: %w", err)
		}
		result.CompressedBlankParagraphs = changed
	}
	if spec.LayoutQuality != nil {
		candidate, err := comparisonInputArtifact(path)
		if err != nil {
			return result, err
		}
		plan := *spec.LayoutQuality
		plan.DocumentSHA256 = candidate.SHA256
		changes, err := templateapply.ApplyLayoutQualityPlan(path, plan)
		if err != nil {
			return result, fmt.Errorf("requested layout quality: %w", err)
		}
		result.LayoutChanges = changes
	}
	if spec.SyncTOCTitlePunctuation {
		repairs, err := templateapply.ApplyTOCTitleRepairs(path, sourceNodes)
		if err != nil {
			return result, fmt.Errorf("generated TOC title consistency: %w", err)
		}
		result.TOCTitleRepairs = repairs
	}
	return result, nil
}

// Only source-authorized title rows receive a new navigation identity; the
// original node ID still selects the same frozen formatting requirements.
func comparisonAssignmentsAfterTitleRepairs(assignments []roleclassify.Assignment, nodes []paperast.Node, repairs []paperast.TOCTitleRepair) ([]roleclassify.Assignment, error) {
	result := append([]roleclassify.Assignment(nil), assignments...)
	for _, repair := range repairs {
		var matched *paperast.Node
		for i := range nodes {
			node := &nodes[i]
			if node.TOCFieldID == 0 || len(node.HyperlinkAnchors) != 1 || node.HyperlinkAnchors[0] != repair.Anchor {
				continue
			}
			if matched != nil {
				return nil, fmt.Errorf("repaired TOC target is ambiguous: %s", repair.Anchor)
			}
			matched = node
		}
		if matched == nil || matched.TOCTarget == nil || matched.TOCTarget.State != "resolved" || matched.TOCTarget.NodeID != repair.TargetNodeID {
			return nil, fmt.Errorf("repaired TOC target is not bound to the original heading: %s", repair.Anchor)
		}
		found := 0
		for i := range result {
			if result[i].NodeID != repair.NodeID {
				continue
			}
			found++
			result[i].TOCIdentity = paperast.TOCEntryIdentity(*matched)
			result[i].Text, result[i].Index = matched.Text, matched.Index
		}
		if found != 1 {
			return nil, fmt.Errorf("repaired TOC assignment is missing or duplicated: %s", repair.NodeID)
		}
	}
	return result, nil
}
