package ooxmlpatch

import "testing"

func TestStyleRefNumericArgumentIsNotStyleID(t *testing.T) {
	arguments, err := RunningHeaderStyleArguments([]byte(`<w:styles xmlns:w="urn:w"><w:style w:type="paragraph" w:customStyle="1" w:styleId="1"><w:name w:val="School Chapter"/></w:style></w:styles>`))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ input, want string }{
		{`STYLEREF 1 \n`, `STYLEREF 1 \n`},
		{`STYLEREF "1" \n`, `STYLEREF "School Chapter" \n`},
		{`REF 1`, `REF 1`},
	} {
		if got := NormalizeStyleRef(tc.input, arguments); got != tc.want {
			t.Errorf("%q = %q, want %q", tc.input, got, tc.want)
		}
	}
}
