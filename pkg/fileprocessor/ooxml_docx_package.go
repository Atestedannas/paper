package fileprocessor

import (
	"archive/zip"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
)

const (
	ooxmlMaxPackageEntries         = 10000
	ooxmlMaxEntryBytes             = 128 << 20
	ooxmlMaxTotalUncompressedBytes = 512 << 20
)

type docxPackage struct {
	entries map[string][]byte
}

func openDocxPackage(path string) (*docxPackage, error) {
	entries, err := ooxmlReadDocxEntries(path)
	if err != nil {
		return nil, err
	}
	return &docxPackage{entries: entries}, nil
}

func (p *docxPackage) Clone() *docxPackage {
	if p == nil {
		return nil
	}
	return &docxPackage{
		entries: cloneDocxEntries(p.entries),
	}
}

func (p *docxPackage) WriteTo(path string) error {
	if p == nil {
		return fmt.Errorf("docx package is nil")
	}
	return ooxmlWriteDocxEntries(path, p.entries)
}

func cloneDocxEntries(entries map[string][]byte) map[string][]byte {
	if entries == nil {
		return nil
	}
	cloned := make(map[string][]byte, len(entries))
	for name, content := range entries {
		cloned[name] = append([]byte(nil), content...)
	}
	return cloned
}

func ooxmlReadDocxEntries(path string) (map[string][]byte, error) {
	return ooxmlReadDocxEntriesWithLimits(
		path,
		ooxmlMaxPackageEntries,
		ooxmlMaxEntryBytes,
		ooxmlMaxTotalUncompressedBytes,
	)
}

func validateOoxmlEntryName(name string) error {
	if name == "" || strings.HasPrefix(name, "/") || strings.Contains(name, "\\") {
		return fmt.Errorf("unsafe zip entry name %q", name)
	}
	for _, segment := range strings.Split(name, "/") {
		if segment == "." || segment == ".." {
			return fmt.Errorf("unsafe zip entry path segment in %q", name)
		}
	}
	return nil
}

func ooxmlReadDocxEntriesWithLimits(path string, maxEntries int, maxEntryBytes, maxTotalBytes uint64) (map[string][]byte, error) {
	reader, err := zip.OpenReader(path)
	if err != nil {
		return nil, fmt.Errorf("open zip %q: %w", path, err)
	}
	defer reader.Close()

	if len(reader.File) == 0 || (maxEntries > 0 && len(reader.File) > maxEntries) {
		return nil, fmt.Errorf("zip %q entry count %d exceeds limit %d", path, len(reader.File), maxEntries)
	}

	entries := make(map[string][]byte, len(reader.File))
	var declaredTotal uint64
	var actualTotal uint64
	for _, file := range reader.File {
		if err := validateOoxmlEntryName(file.Name); err != nil {
			return nil, err
		}
		if maxEntryBytes > 0 && file.UncompressedSize64 > maxEntryBytes {
			return nil, fmt.Errorf("zip entry %q exceeds max entry size %d bytes", file.Name, maxEntryBytes)
		}
		if maxTotalBytes > 0 {
			if file.UncompressedSize64 > maxTotalBytes || declaredTotal > maxTotalBytes-file.UncompressedSize64 {
				return nil, fmt.Errorf("zip %q uncompressed size exceeds max total %d bytes", path, maxTotalBytes)
			}
			declaredTotal += file.UncompressedSize64
		}

		limit := maxEntryBytes
		if maxTotalBytes > 0 {
			remaining := maxTotalBytes - actualTotal
			if limit == 0 || remaining < limit {
				limit = remaining
			}
		}

		rc, err := file.Open()
		if err != nil {
			return nil, fmt.Errorf("open zip entry %q: %w", file.Name, err)
		}
		var readReader io.Reader = rc
		if limit > 0 {
			readReader = io.LimitReader(rc, int64(limit)+1)
		}
		content, err := io.ReadAll(readReader)
		rc.Close()
		if err != nil {
			return nil, fmt.Errorf("read zip entry %q: %w", file.Name, err)
		}
		if limit > 0 && uint64(len(content)) > limit {
			if maxEntryBytes > 0 && uint64(len(content)) > maxEntryBytes {
				return nil, fmt.Errorf("zip entry %q exceeds max entry size %d bytes", file.Name, maxEntryBytes)
			}
			return nil, fmt.Errorf("zip %q uncompressed size exceeds max total %d bytes", path, maxTotalBytes)
		}
		actualTotal += uint64(len(content))
		entries[file.Name] = content
	}
	return entries, nil
}

func ooxmlWriteDocxEntries(path string, entries map[string][]byte) error {
	file, err := os.Create(path)
	if err != nil {
		return fmt.Errorf("create zip %q: %w", path, err)
	}
	defer file.Close()

	writer := zip.NewWriter(file)
	for _, name := range sortedDocxEntryNames(entries) {
		w, err := writer.Create(name)
		if err != nil {
			writer.Close()
			return fmt.Errorf("create zip entry %q: %w", name, err)
		}
		if _, err := w.Write(entries[name]); err != nil {
			writer.Close()
			return fmt.Errorf("write zip entry %q: %w", name, err)
		}
	}
	if err := writer.Close(); err != nil {
		return fmt.Errorf("close zip writer: %w", err)
	}
	return nil
}

func sortedDocxEntryNames(entries map[string][]byte) []string {
	names := make([]string, 0, len(entries))
	for name := range entries {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}
