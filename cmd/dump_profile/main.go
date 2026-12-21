package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"reflect"
	"sort"

	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

type blockedRoleReport struct {
	Role           string                                    `json:"role"`
	ReviewRequired bool                                      `json:"review_required"`
	Blocked        []string                                  `json:"blocked"`
	BlockedDetails map[string]templateprofile.PropertyEvidence `json:"blocked_details"`
	FieldValues    map[string]string                         `json:"field_values"`
}

func main() {
	blockedOnly := flag.Bool("blocked", false, "检查所有角色并输出被 ExecutableStyle 阻塞的属性与证据明细")
	flag.Parse()
	if flag.NArg() < 1 {
		fmt.Fprintln(os.Stderr, "Usage: go run main.go [-blocked] <template.docx>")
		os.Exit(1)
	}
	templatePath := flag.Arg(0)

	profile, err := templateprofile.Build(context.Background(), templatePath, templateprofile.Options{})
	if err != nil {
		fmt.Fprintf(os.Stderr, "Build failed: %v\n", err)
		os.Exit(1)
	}

	if !*blockedOnly {
		if body, ok := profile.Styles["body"]; ok {
			data, _ := json.MarshalIndent(body, "", "  ")
			fmt.Printf("=== body style ===\n%s\n", data)
		} else {
			fmt.Println("No 'body' style found in profile")
		}
		return
	}

	roles := make([]string, 0, len(profile.Styles))
	for role := range profile.Styles {
		roles = append(roles, role)
	}
	sort.Strings(roles)

	reports := make([]blockedRoleReport, 0)
	for _, role := range roles {
		rule := profile.Styles[role]
		_, blocked := templateprofile.ExecutableStyle(rule)
		if len(blocked) == 0 && !rule.ReviewRequired {
			continue
		}
		details := make(map[string]templateprofile.PropertyEvidence, len(blocked))
		values := make(map[string]string, len(blocked))
		rv := reflect.ValueOf(rule)
		for _, prop := range blocked {
			if ev, ok := rule.PropertyEvidence[prop]; ok {
				details[prop] = ev
			}
			if f := rv.FieldByName(prop); f.IsValid() {
				values[prop] = fmt.Sprint(f.Interface())
			}
		}
		reports = append(reports, blockedRoleReport{
			Role:           role,
			ReviewRequired: rule.ReviewRequired,
			Blocked:        blocked,
			BlockedDetails: details,
			FieldValues:    values,
		})
	}
	data, _ := json.MarshalIndent(reports, "", "  ")
	fmt.Println(string(data))
}
