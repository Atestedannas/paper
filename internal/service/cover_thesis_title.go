package service

import (
	"bytes"
	"fmt"
	"os"
	"reflect"
	"sort"
	"strings"

	"github.com/paper-format-checker/backend/internal/core/coveridentity"
	"github.com/paper-format-checker/backend/internal/core/ooxmlpkg"
	"github.com/paper-format-checker/backend/internal/core/templateapply"
	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func repairWorkflowCoverThesisTitles(path, sourcePath string, profile *templateprofile.Profile) ([]templateapply.CoverThesisTitlePlan, error) {
	input, err := os.Stat(sourcePath)
	if err != nil {
		return nil, err
	}
	output, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if os.SameFile(input, output) {
		return nil, fmt.Errorf("cover title output must be isolated from original source")
	}
	source, err := ooxmlpkg.Open(sourcePath)
	if err != nil {
		return nil, err
	}
	sourceXML, ok := source.Get("word/document.xml")
	if !ok {
		return nil, fmt.Errorf("source document.xml missing")
	}
	plan, err := templateapply.BuildCoverThesisTitlePlan(string(sourceXML), profile)
	if err != nil {
		return nil, err
	}
	write := false
	for _, item := range plan {
		write = write || item.Apply
	}
	if !write {
		return plan, nil
	}
	backup, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	before, err := ooxmlpkg.Open(path)
	if err != nil {
		return nil, err
	}
	oldXML, _ := before.Get("word/document.xml")
	plan, err = templateapply.ApplyCoverThesisTitlePlan(path, string(sourceXML), profile)
	if err == nil {
		var after *ooxmlpkg.DocxPackage
		after, err = ooxmlpkg.Open(path)
		if err == nil {
			oldNames, newNames := before.Names(), after.Names()
			sort.Strings(oldNames)
			sort.Strings(newNames)
			if !reflect.DeepEqual(oldNames, newNames) {
				err = fmt.Errorf("cover repair changed package parts")
			}
			for _, name := range oldNames {
				if err != nil {
					break
				}
				old, _ := before.Get(name)
				now, found := after.Get(name)
				if !found {
					err = fmt.Errorf("cover repair removed part %s", name)
					break
				}
				if name == "word/document.xml" {
					err = templateapply.ValidateCoverTitleMutation(string(oldXML), string(now), plan)
				} else if !bytes.Equal(old, now) {
					err = fmt.Errorf("cover repair modified protected part %s", name)
				}
			}
		}
	}
	if err != nil {
		if restoreErr := os.WriteFile(path, backup, 0600); restoreErr != nil {
			return nil, fmt.Errorf("cover repair: %v; restore: %w", err, restoreErr)
		}
		return nil, err
	}
	return plan, nil
}

func appendCoverThesisTitleAudit(audit *workflowRuleAudit, path string, plan []templateapply.CoverThesisTitlePlan) {
	validationErr := templateapply.ValidateCoverThesisTitles(path, plan)
	pkg, err := ooxmlpkg.Open(path)
	var doc coveridentity.Document
	if err == nil {
		raw, _ := pkg.Get("word/document.xml")
		doc, err = coveridentity.Parse(string(raw))
	}
	for _, item := range plan {
		base := workflowRuleTrace{NodeID: item.Target.NodeID, OfficePath: item.Target.Path, ParaID: item.Target.ParaID, Section: "cover", TextPreview: item.Target.Text, Source: item.Rule}
		if !item.Apply {
			base.RuleID = "style.cover_thesis_title_" + item.Target.Language + ".identity_or_rule"
			base.Execution = "skipped"
			base.Verification = "review"
			base.Reason = item.Reason
			audit.Entries = append(audit.Entries, base)
			audit.NeedsReview = true
			continue
		}
		var current []templateprofile.ResolvedRun
		if err == nil {
			if p, e := coveridentity.Rebind(doc, item.Target); e == nil {
				current, _ = templateprofile.ResolveCoverTitleRuns(path, p.Raw)
			}
		}
		for property, want := range auditStyleProperties(&item.Expected) {
			entry := base
			entry.RuleID = "style.cover_thesis_title_" + item.Target.Language + "." + property
			entry.Expected = want
			entry.Before = coverObservedProperty(item.BeforeRuns, property)
			entry.Written = coverObservedProperty(item.WrittenRuns, property)
			entry.Actual = coverObservedProperty(current, property)
			entry.Execution = "writer_observed"
			entry.Verification = "pass"
			if validationErr != nil || err != nil || !reflect.DeepEqual(want, entry.Actual) {
				entry.Verification = "fail"
				entry.Reason = "final cover title identity or per-run property verification failed"
				audit.NeedsReview = true
			}
			audit.Entries = append(audit.Entries, entry)
		}
		for _, property := range item.ReviewProperties {
			entry := base
			entry.RuleID = "style.cover_thesis_title_" + item.Target.Language + "." + property
			entry.Execution = "skipped"
			entry.Verification = "review"
			entry.Reason = "cover property requires independent template/layout review"
			audit.Entries = append(audit.Entries, entry)
			audit.NeedsReview = true
		}
	}
}

func coverObservedProperty(runs []templateprofile.ResolvedRun, key string) any {
	var result any
	for i, run := range runs {
		value := auditStyleProperties(&run.Style)[key]
		typ := reflect.TypeOf(run.Style)
		for n := 0; n < typ.NumField(); n++ {
			field := typ.Field(n)
			if strings.Split(field.Tag.Get("json"), ",")[0] == key && field.Type.Kind() == reflect.String && run.Style.PropertyEvidence[field.Name].State != "resolved" {
				return nil
			}
		}
		if i > 0 && !reflect.DeepEqual(result, value) {
			return nil
		}
		result = value
	}
	return result
}
