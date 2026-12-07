package mcp

import (
	"strings"
	"testing"
)

// A container found clean is not walked again, but a deeper place that a fresh
// walk would reject is still rejected.
func TestR116crcoreSharedContainerDepthStillChecked(t *testing.T) {
	shared := []interface{}{[]interface{}{"x"}}
	fine := []interface{}{shared, shared}
	if err := rejectUnsafeJSON(fine, 4, 100); err != nil {
		t.Fatalf("shared at the same depth: %v", err)
	}
	deep := []interface{}{shared, []interface{}{[]interface{}{shared}}}
	err := rejectUnsafeJSON(deep, 4, 100)
	if err == nil || !strings.Contains(err.Error(), "maximum depth") {
		t.Fatalf("shared container below the depth limit: err = %v", err)
	}
}
