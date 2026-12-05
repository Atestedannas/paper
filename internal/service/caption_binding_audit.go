package service

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/paper-format-checker/backend/internal/core/paperast"
	"github.com/paper-format-checker/backend/internal/core/roleclassify"
	"github.com/paper-format-checker/backend/internal/core/templateapply"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func appendCaptionBindingAudit(audit *workflowRuleAudit, filename string, profile *templateprofile.Profile, assignments []roleclassify.Assignment, final paperast.Snapshot) {
	if profile == nil || profile.RulePack.TableCaptionPosition == "" && profile.RulePack.FigureCaptionPosition == "" {
		return
	}
	unavailable := func(reason string) {
		audit.NeedsReview = true
		audit.Entries = append(audit.Entries, workflowRuleTrace{RuleID: "layout.caption_position", Source: profile.RulePack, Execution: "not_assessed", Verification: "review", Reason: reason})
	}
	data, err := os.ReadFile(filename)
	if err != nil {
		unavailable("final artifact unavailable for caption-position observations")
		return
	}
	if audit.OutputSHA == "" || !strings.EqualFold(fmt.Sprintf("%x", sha256.Sum256(data)), audit.OutputSHA) {
		unavailable("caption observations rejected because final artifact hash does not match the audit")
		return
	}
	reader, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		unavailable("final artifact is not a readable DOCX package")
		return
	}
	var document []byte
	parts := 0
	for _, entry := range reader.File {
		if entry.Name != "word/document.xml" {
			continue
		}
		parts++
		stream, readErr := entry.Open()
		if readErr != nil {
			unavailable("final document part is unreadable")
			return
		}
		document, readErr = io.ReadAll(stream)
		closeErr := stream.Close()
		if readErr != nil || closeErr != nil {
			unavailable("final document part could not be read completely")
			return
		}
	}
	if parts != 1 {
		unavailable("final document part is missing or ambiguous")
		return
	}
	observations, err := templateapply.InspectCaptionBindings(string(document), profile, assignments)
	if err != nil {
		unavailable("final caption/body XML could not be inspected")
		return
	}
	var entries []workflowRuleTrace
	for _, observation := range observations {
		entries = append(entries, workflowRuleTrace{RuleID: "layout.caption_position", NodeID: observation.NodeID,
			Source: profile.Styles[observation.Role].PropertyEvidence["CaptionPosition"], Expected: observation.Expected,
			Actual: observation, Execution: "final_xml_observed", Verification: observation.Verification, Reason: observation.Reason})
		if observation.Verification != "pass" {
			audit.NeedsReview = true
		}
	}
	attachWorkflowTraceLocations(entries, final)
	audit.Entries = append(audit.Entries, entries...)
}
