package anthropic

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
)

func r113dagSchemaLadder(k int, leaf map[string]any) map[string]any {
	m := leaf
	for i := 0; i < k; i++ {
		m = map[string]any{"type": "object", "properties": map[string]any{"a": m, "b": m}}
	}
	return m
}

// The schema walks visit a subschema shared by many paths once (a Go caller
// can build such a schema; the walks were once per path: 2^k for k levels).
func TestR113dagSchemaWalksVisitASharedSchemaOncePerNode(t *testing.T) {
	root := r113dagSchemaLadder(40, map[string]any{"$ref": "#/definitions/x"})
	seen := map[cycleguard.Ref]bool{}
	refs := collectLocalRefs(root, nil, seen)
	if len(seen) < 40 || len(seen) > 90 {
		t.Fatalf("collected %d containers for 40 levels, want 40 to 90", len(seen))
	}
	if len(refs) == 0 || refs[0] != "#/definitions/x" {
		t.Fatalf("refs = %v", refs)
	}
	nodes := map[cycleguard.Ref]nativeSOSchemaStats{}
	st := nativeSOStats(r113dagSchemaLadder(40, map[string]any{"type": "object", "additionalProperties": true}), nil, map[string]nativeSOSchemaStats{}, nodes)
	if !st.hasOpenObject {
		t.Fatal("open object at the bottom not seen")
	}
	if len(nodes) < 40 || len(nodes) > 90 {
		t.Fatalf("counted %d containers for 40 levels", len(nodes))
	}
	// Optional properties are still counted once per path (the sum is the
	// per-path count, as before): 2 per level -> saturates the limit.
	st = nativeSOStats(r113dagSchemaLadder(5, map[string]any{"type": "string"}), nil, map[string]nativeSOSchemaStats{}, map[cycleguard.Ref]nativeSOSchemaStats{})
	if want := 2 * (1<<5 - 1) * 1; st.optionalProperties != want {
		t.Fatalf("optionalProperties = %d, want %d", st.optionalProperties, want)
	}
}
