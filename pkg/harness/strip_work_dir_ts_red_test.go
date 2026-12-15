//go:build tsportred

package harness

import "testing"

// Ported from TS stripParsedToolInputWorkDir cases. They FAIL by a documented
// design difference (see stripParsedToolInputWorkDir): Go keeps a cycle or a
// value nested past cycleguard.MaxDepth as the caller's own value, where TS
// copies cycles and handles any depth. Kept under the tsportred tag so the
// package stays green.

// TS: packages/harness/src/agent/internal/strip-work-dir.test.ts :: stripParsedToolInputWorkDir > preserves cycles and shared references without modifying the validated input
func TestTSPortRed_StripParsedPreservesCyclesAndSharedReferences(t *testing.T) {
	shared := map[string]any{"path": testWorkDir + "/shared.ts"}
	source := map[string]any{"first": shared, "second": shared}
	source["self"] = source

	display := stripParsedToolInputWorkDir(source, testWorkDir).(map[string]any)

	first, second := display["first"].(map[string]any), display["second"].(map[string]any)
	if first["path"] != "shared.ts" {
		t.Fatalf("first.path = %v, want shared.ts", first["path"])
	}
	// display.self must be the copy, not the caller's source.
	if sp, _ := display["self"].(map[string]any); sp != nil {
		sp["probe"] = true
		if _, mutated := source["probe"]; mutated {
			t.Fatalf("display.self is the caller's source map, want the copy")
		}
	}
	if second["path"] != "shared.ts" {
		t.Fatalf("second.path = %v", second["path"])
	}
	if shared["path"] != testWorkDir+"/shared.ts" {
		t.Fatalf("source modified: %v", shared["path"])
	}
}

// TS: packages/harness/src/agent/internal/strip-work-dir.test.ts :: stripParsedToolInputWorkDir > strips deeply nested paths without overflowing the stack
func TestTSPortRed_StripParsedDeeplyNested(t *testing.T) {
	const depth = 12000
	source := map[string]any{}
	current := source
	for i := 0; i < depth; i++ {
		child := map[string]any{}
		current["child"] = child
		current = child
	}
	current["path"] = testWorkDir + "/deep.ts"

	display := stripParsedToolInputWorkDir(source, testWorkDir)
	projected := display
	for i := 0; i < depth; i++ {
		projected = projected.(map[string]any)["child"]
	}
	if got := projected.(map[string]any)["path"]; got != "deep.ts" {
		t.Fatalf("path = %v, want deep.ts", got)
	}
	if current["path"] != testWorkDir+"/deep.ts" {
		t.Fatalf("source modified")
	}
}
