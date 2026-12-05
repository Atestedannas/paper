package verify

import "testing"

func TestRepeatingHeaderRequirementExcludesSingleRowContainers(t *testing.T) {
	for _, tc := range []struct {
		name, rows string
		want       bool
	}{
		{name: "one code row", rows: `<w:tr><w:tc><w:p><w:r><w:t>const value = 1;</w:t></w:r></w:p></w:tc></w:tr>`},
		{name: "real data table without header", rows: `<w:tr><w:tc><w:p><w:r><w:t>Column</w:t></w:r></w:p></w:tc></w:tr><w:tr><w:tc><w:p><w:r><w:t>Data</w:t></w:r></w:p></w:tc></w:tr>`, want: true},
		{name: "real data table with header", rows: `<w:tr><w:trPr><w:tblHeader/></w:trPr><w:tc><w:p><w:r><w:t>Column</w:t></w:r></w:p></w:tc></w:tr><w:tr><w:tc><w:p><w:r><w:t>Data</w:t></w:r></w:p></w:tc></w:tr>`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var result Result
			addTableFormattingIssues(`<w:tbl><w:tblPr><w:jc w:val="center"/><w:tblW w:type="dxa" w:w="9070"/><w:tblLayout w:type="fixed"/></w:tblPr>`+tc.rows+`</w:tbl>`, &result)
			if got := hasVerifyIssueKind(result.RepairableIssues, "table_repeating_header_missing"); got != tc.want {
				t.Errorf("addTableFormattingIssues(%s) repeating-header issue = %v, want %v", tc.name, got, tc.want)
			}
		})
	}
}
