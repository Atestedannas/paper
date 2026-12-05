package utils

import "testing"

func TestRandomStringLengthAndVariation(t *testing.T) {
	first := RandomString(32)
	second := RandomString(32)
	if len(first) != 32 || len(second) != 32 || first == second {
		t.Fatalf("RandomString results are not distinct 32-character values")
	}
}
