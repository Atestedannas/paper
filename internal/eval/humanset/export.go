package humanset

import (
	"context"
	"fmt"
	"path/filepath"

	"github.com/paper-format-checker/backend/internal/core/paperast"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateapply"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

// CalibrationRecord 表示从 dev 集导出的单段角色预测与人工裁决对照记录。
type CalibrationRecord struct {
	DocID          string  `json:"doc_id"`
	SchoolID       string  `json:"school_id"`
	TemplateID     string  `json:"template_id"`
	NodeID         string  `json:"node_id"`
	RoleGroup      string  `json:"role_group"`
	PredictedRole  string  `json:"predicted_role"`
	AnnotatedRole  string  `json:"annotated_role"`
	RoleCorrect    bool    `json:"role_correct"`
	Confidence     float64 `json:"confidence"`
	Trusted        bool    `json:"trusted"`
	ReviewReason   string  `json:"review_reason,omitempty"`
	AutoApply      bool    `json:"auto_apply"`
	AnnotatedApply *bool   `json:"annotated_apply,omitempty"`
}

// ExportDevCalibrationRecords 仅从 split == "dev" 的文档中跑确定性流水线
// （不调用任何 AI）并导出校准记录，严格排除所有 heldout 留出集文档。
func ExportDevCalibrationRecords(dir string) ([]CalibrationRecord, error) {
	return exportCalibrationRecordsForSplit(dir, SplitDev)
}

// ExportHeldOutEvaluationRecords 仅从 split == "heldout" 的文档中跑确定性流水线
// 导出独立评估记录；仅用于里程碑一次性只读泛化评估，严禁输入给阈值拟合或调参。
func ExportHeldOutEvaluationRecords(dir string) ([]CalibrationRecord, error) {
	return exportCalibrationRecordsForSplit(dir, SplitHeldOut)
}

func exportCalibrationRecordsForSplit(dir string, split string) ([]CalibrationRecord, error) {
	if split != SplitDev && split != SplitHeldOut {
		return nil, fmt.Errorf("unsupported split %q: want %q or %q", split, SplitDev, SplitHeldOut)
	}
	if _, err := ValidateDataset(dir); err != nil {
		return nil, fmt.Errorf("validate dataset before export: %w", err)
	}
	manifest, err := LoadManifest(dir)
	if err != nil {
		return nil, err
	}

	records := make([]CalibrationRecord, 0, 64)
	for _, doc := range manifest.Documents {
		if doc.Split != split {
			continue
		}
		tmplRel, err := normalizeRelativePath(doc.TemplateDOCX)
		if err != nil {
			return nil, err
		}
		srcRel, err := normalizeRelativePath(doc.SourceDOCX)
		if err != nil {
			return nil, err
		}
		adjRel, err := normalizeRelativePath(doc.Annotations.Adjudicated)
		if err != nil {
			return nil, err
		}

		tmplPath := filepath.Join(dir, filepath.FromSlash(tmplRel))
		srcPath := filepath.Join(dir, filepath.FromSlash(srcRel))
		adjPath := filepath.Join(dir, filepath.FromSlash(adjRel))

		ast, err := paperast.Extract(srcPath)
		if err != nil {
			return nil, fmt.Errorf("doc %s extract source AST: %w", doc.DocID, err)
		}
		nodeByID := make(map[string]*paperast.Node, len(ast.Nodes))
		var studentHeadingSamples []string
		for i := range ast.Nodes {
			node := &ast.Nodes[i]
			if node.NodeID != "" {
				if _, exists := nodeByID[node.NodeID]; !exists {
					nodeByID[node.NodeID] = node
				}
			}
			if node.SemanticRole == "heading_1" || node.SemanticRole == "heading_2" || node.SemanticRole == "body_start" {
				studentHeadingSamples = append(studentHeadingSamples, node.Text)
			}
		}
		coverMajor := ""
		if skel, skelErr := roleclassify.AnalyzeDocumentSkeleton(srcPath, nil); skelErr == nil {
			coverMajor = skel.Cover.Major
		}
		preferredSample := templateprofile.DetectStudentPreferredSampleWithMajor(coverMajor, studentHeadingSamples)
		// 对齐生产链路：使用 Build(Extract + RulePackSidecar + ApplyExemplarClusterAndPrecedence)，不启用 AI。
		profile, err := templateprofile.Build(context.Background(), tmplPath, templateprofile.Options{
			PreferredSample: preferredSample,
		})
		if err != nil {
			return nil, fmt.Errorf("doc %s build template profile: %w", doc.DocID, err)
		}
		// 纯确定性角色冻结，不调用任何 AI 仲裁。
		assignments := roleclassify.Freeze(roleclassify.EnforceDocumentTree(ast.Nodes))
		assignByID := make(map[string]roleclassify.Assignment, len(assignments))
		for _, a := range assignments {
			assignByID[a.NodeID] = a
		}

		plans := templateapply.BuildRoleFormatPlan(profile, assignments)
		planByID := make(map[string]templateapply.FormatPlanItem, len(plans))
		for _, p := range plans {
			planByID[p.NodeID] = p
		}

		adj, err := LoadAnnotation(adjPath)
		if err != nil {
			return nil, fmt.Errorf("doc %s load adjudicated: %w", doc.DocID, err)
		}

		for _, node := range adj.Nodes {
			rec := CalibrationRecord{
				DocID:          doc.DocID,
				SchoolID:       doc.SchoolID,
				TemplateID:     doc.TemplateID,
				NodeID:         node.NodeID,
				AnnotatedRole:  node.Role,
				AnnotatedApply: node.Apply,
			}
			a, hasAssign := assignByID[node.NodeID]
			if hasAssign {
				rec.PredictedRole = a.Role
				rec.RoleGroup = templateapply.RoleGroupForRole(a.Role)
				rec.RoleCorrect = RolesEquivalent(a.Role, node.Role)
				rec.Confidence = a.Confidence
				rec.Trusted = a.Trusted
				rec.ReviewReason = a.ReviewReason
			} else {
				rec.PredictedRole = "missing"
				rec.RoleGroup = "other"
				rec.RoleCorrect = false
				rec.Confidence = 0
				rec.Trusted = false
				rec.ReviewReason = "missing_assignment"
			}
			if p, hasPlan := planByID[node.NodeID]; hasPlan {
				effectiveReview := templateapply.EffectiveReviewProperties(profile, p, nodeByID[node.NodeID])
				rec.AutoApply = p.Apply && len(effectiveReview) == 0 && (p.Flow == nil || !p.Flow.ReviewRequired)
				if rec.ReviewReason == "" && !rec.AutoApply && p.Reason != "" {
					rec.ReviewReason = p.Reason
				}
			}
			records = append(records, rec)
		}
	}
	return records, nil
}

// RolesEquivalent 判断预测角色与人工标注角色是否语义一致。
// 除完全相等外，兼容英文摘要独立标题（人工标 abstract_en_title，AST/冻结阶段产出 abstract_en 并由 VerifiedFormatPlan 投影为 abstract_en_title）。
func RolesEquivalent(predicted, annotated string) bool {
	if predicted == annotated {
		return true
	}
	return predicted == "abstract_en" && annotated == "abstract_en_title"
}
