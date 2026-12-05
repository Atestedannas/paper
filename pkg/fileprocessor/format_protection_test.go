package fileprocessor

import "testing"

func TestProtectedFormatCategories(t *testing.T) {
	if !isProtectedFormatCategory("table_of_contents") {
		t.Fatal("table_of_contents must be protected from formatting changes")
	}
	if isProtectedFormatCategory("table_of_contents_title") {
		t.Fatal("table_of_contents_title must follow the template rule")
	}
	if isProtectedFormatCategory("body") {
		t.Fatal("body must remain formatable")
	}
	if isProtectedFormatCategory("references_title") {
		t.Fatal("references_title must follow the template rule")
	}
}
