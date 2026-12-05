package database

import (
	"encoding/json"
	"testing"
)

func TestJSONStringListProducesValidJSONArray(t *testing.T) {
	value := jsonStringList("本科院校", "工程类")
	if !json.Valid([]byte(value)) || value != `["本科院校","工程类"]` {
		t.Fatalf("invalid JSON array: %q", value)
	}
}
