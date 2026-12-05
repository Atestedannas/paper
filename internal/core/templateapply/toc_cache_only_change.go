package templateapply

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io"
	"sort"
)

// ValidateTOCCacheOnlyChange proves every package byte except valid native TOC
// page-result text is unchanged. Existing format/content gates remain applicable
// even when a paragraph's text-derived AST identity changes after pagination.
func ValidateTOCCacheOnlyChange(before, after string) error {
	left, err := tocCacheComparableParts(before)
	if err != nil {
		return err
	}
	right, err := tocCacheComparableParts(after)
	if err != nil {
		return err
	}
	if len(left) != len(right) {
		return fmt.Errorf("TOC refresh changed package part membership")
	}
	for name, original := range left {
		current, ok := right[name]
		if !ok || !bytes.Equal(original, current) {
			return fmt.Errorf("TOC refresh changed protected bytes in %s", name)
		}
	}
	return nil
}

func tocCacheComparableParts(path string) (map[string][]byte, error) {
	reader, err := zip.OpenReader(path)
	if err != nil {
		return nil, fmt.Errorf("open TOC comparison package: %w", err)
	}
	defer reader.Close() // Read-only package; no writes are buffered.
	parts := map[string][]byte{}
	for _, part := range reader.File {
		if _, duplicate := parts[part.Name]; duplicate {
			return nil, fmt.Errorf("TOC comparison package has duplicate parts")
		}
		stream, err := part.Open()
		if err != nil {
			return nil, err
		}
		data, readErr := io.ReadAll(stream)
		closeErr := stream.Close()
		if readErr != nil {
			return nil, readErr
		}
		if closeErr != nil {
			return nil, closeErr
		}
		parts[part.Name] = data
	}
	document, ok := parts["word/document.xml"]
	if !ok {
		return nil, fmt.Errorf("TOC comparison has no document.xml")
	}
	links, paragraphs, bookmarks, err := readTOCPageBindings(string(document))
	if err != nil {
		return nil, err
	}
	var results []*tocPageLink
	for id, matches := range links {
		for _, link := range matches {
			if !link.inTOC {
				continue
			}
			if err := validateTOCPageTarget(id, link, paragraphs[id], len(matches), bookmarks[link.anchor]); err != nil {
				return nil, err
			}
			results = append(results, link)
		}
	}
	sort.Slice(results, func(i, j int) bool { return results[i].pageStart > results[j].pageStart })
	raw := string(document)
	for _, result := range results {
		raw = raw[:result.pageStart] + "{verified-native-TOC-page}" + raw[result.pageEnd:]
	}
	parts["word/document.xml"] = []byte(raw)
	return parts, nil
}
