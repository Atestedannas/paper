package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"

	"github.com/paper-format-checker/backend/internal/core/templateprofile"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "Usage: go run main.go <template.docx>")
		os.Exit(1)
	}
	templatePath := os.Args[1]

	profile, err := templateprofile.Build(context.Background(), templatePath, templateprofile.Options{})
	if err != nil {
		fmt.Fprintf(os.Stderr, "Build failed: %v\n", err)
		os.Exit(1)
	}

	if body, ok := profile.Styles["body"]; ok {
		data, _ := json.MarshalIndent(body, "", "  ")
		fmt.Printf("=== body style ===\n%s\n", data)
	} else {
		fmt.Println("No 'body' style found in profile")
	}
}
