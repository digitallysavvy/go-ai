package claudecode_test

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/claudecode"
)

// dirSnapshot lists every entry under dir with its size.
func dirSnapshot(t *testing.T, dir string) map[string]int64 {
	t.Helper()
	out := map[string]int64{}
	err := filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		out[p] = info.Size()
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// TS caches the recipe object and asserts identity (`toBe`). Go idiom: the
// recipe is a value built per call, so identity cannot be asserted and is not
// needed; what the cache guarantees is that every call yields the same recipe
// and that building it has no side effect, which this test asserts (equal
// recipes, equal hash, the caller's mutation does not leak into the next
// call, no file is created in the working directory or HOME, and a cancelled
// context does not matter because nothing is fetched).
// TS: packages/harness-claude-code/src/claude-code-harness.test.ts :: createClaudeCode adapter > getBootstrap > caches the recipe across calls
func TestTSCCBootstrapRecipeIsDeterministicAndSideEffectFree(t *testing.T) {
	work, home := t.TempDir(), t.TempDir()
	t.Chdir(work)
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	beforeWork, beforeHome := dirSnapshot(t, work), dirSnapshot(t, home)

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	h := replayHarness(t, claudecode.Settings{})
	a, err := h.GetBootstrap(ctx)
	if err != nil {
		t.Fatal(err)
	}
	b, err := h.GetBootstrap(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(a, b) {
		t.Fatalf("two calls returned different recipes:\n%+v\n%+v", a, b)
	}
	if ha, hb := harness.HashHarnessBootstrap(*a), harness.HashHarnessBootstrap(*b); ha != hb || ha == "" {
		t.Fatalf("recipe hashes %q and %q, want equal and non-empty", ha, hb)
	}
	// The caller owns the returned recipe: changing it changes no later call.
	want := harness.HashHarnessBootstrap(*b)
	a.Files[0].Content = "changed"
	a.Commands[0].Command = "changed"
	c, err := h.GetBootstrap(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got := harness.HashHarnessBootstrap(*c); got != want || !reflect.DeepEqual(b, c) {
		t.Fatalf("a caller's mutation leaked into the next call (hash %q, want %q)", got, want)
	}
	if !reflect.DeepEqual(dirSnapshot(t, work), beforeWork) || !reflect.DeepEqual(dirSnapshot(t, home), beforeHome) {
		t.Fatal("building the recipe wrote to the working directory or HOME")
	}
}

// TS asserts the getter function is shared between configured harnesses
// (`toBe`). Go idiom: the method has no per-instance state, so harnesses with
// different settings (and the package-level GetBootstrap) return deeply equal
// recipes with the same hash; function identity is not expressible.
// TS: packages/harness-claude-code/src/claude-code-harness.test.ts :: createClaudeCode adapter > getBootstrap > shares the getter across configured harness instances
func TestTSCCBootstrapIsSharedAcrossConfiguredHarnesses(t *testing.T) {
	first := replayHarness(t, claudecode.Settings{MaxTurns: 1})
	second := replayHarness(t, claudecode.Settings{MaxTurns: 2})
	a, err := first.GetBootstrap(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	b, err := second.GetBootstrap(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := claudecode.GetBootstrap(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(a, b) || !reflect.DeepEqual(a, pkg) {
		t.Fatal("configured harnesses returned different bootstrap recipes")
	}
	if harness.HashHarnessBootstrap(*a) != harness.HashHarnessBootstrap(*b) {
		t.Fatal("configured harnesses returned recipes with different hashes")
	}
}
