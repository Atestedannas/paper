package templateprofile

import "testing"

func TestEnglishContentsTitleExactMatch(t *testing.T) {
	for _, text := range []string{"Contents", "CONTENTS", "Table of Contents"} {
		if got := classifyParagraph(text); got != "toc_title" {
			t.Errorf("classifyParagraph(%q)=%q, want toc_title", text, got)
		}
	}
	if got := classifyParagraph("Contents of this chapter explain the method."); got == "toc_title" {
		t.Fatal("prose classified as TOC title")
	}
}
