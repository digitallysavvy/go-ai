package codex_test

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/codex"
)

func cxDirSnapshot(t *testing.T, dir string) map[string]int64 {
	t.Helper()
	out := map[string]int64{}
	if err := filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
		if err == nil {
			out[p] = info.Size()
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestTSCXGetBootstrap(t *testing.T) {
	// TS: packages/harness-codex/src/codex-harness.test.ts :: createCodex adapter > getBootstrap > returns a recipe with the expected harnessId and bootstrapDir
	t.Run("returns a recipe with the expected harnessId and bootstrapDir", func(t *testing.T) {
		recipe, err := codex.New(codex.Settings{}).GetBootstrap(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if recipe.HarnessID != "codex" || recipe.BootstrapDir != ".harness-bootstrap/codex" {
			t.Fatalf("recipe = %+v", recipe)
		}
	})
	// TS: packages/harness-codex/src/codex-harness.test.ts :: createCodex adapter > getBootstrap > includes bridge.mjs, package.json, and pnpm-lock.yaml under the bootstrap dir
	t.Run("includes bridge.mjs, package.json, and pnpm-lock.yaml under the bootstrap dir", func(t *testing.T) {
		recipe, err := codex.New(codex.Settings{}).GetBootstrap(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		var paths []string
		for _, f := range recipe.Files {
			paths = append(paths, f.Path)
			if len(f.Content) == 0 {
				t.Errorf("%s is empty", f.Path)
			}
		}
		sort.Strings(paths)
		want := []string{".harness-bootstrap/codex/bridge.mjs", ".harness-bootstrap/codex/package.json", ".harness-bootstrap/codex/pnpm-lock.yaml"}
		if !reflect.DeepEqual(paths, want) {
			t.Fatalf("paths = %v, want %v", paths, want)
		}
	})
	// TS: packages/harness-codex/src/codex-harness.test.ts :: createCodex adapter > getBootstrap > declares a pnpm install command for the bootstrap cwd
	t.Run("declares a pnpm install command for the bootstrap cwd", func(t *testing.T) {
		recipe, err := codex.New(codex.Settings{}).GetBootstrap(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		var commands []string
		for _, c := range recipe.Commands {
			commands = append(commands, c.Command)
		}
		if !reflect.DeepEqual(commands, []string{"pnpm install --frozen-lockfile --store-dir .pnpm-store"}) {
			t.Fatalf("commands = %q", commands)
		}
	})
}

// TS asserts object identity of a cached recipe (`toBe`). Go idiom: the recipe
// is a value built per call; identity is not asserted. Asserted instead (the
// coordinator's ruling for the claude-code twin, applied by analogy): two calls
// return deeply equal recipes with equal non-empty hashes, a caller's mutation
// does not leak into the next call, and building the recipe creates no file in
// the working directory or HOME.
// TS: packages/harness-codex/src/codex-harness.test.ts :: createCodex adapter > getBootstrap > caches the recipe across calls
func TestTSCXBootstrapRecipeIsDeterministicAndSideEffectFree(t *testing.T) {
	work, home := t.TempDir(), t.TempDir()
	t.Chdir(work)
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	beforeWork, beforeHome := cxDirSnapshot(t, work), cxDirSnapshot(t, home)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	h := codex.New(codex.Settings{})
	a, err := h.GetBootstrap(ctx)
	if err != nil {
		t.Fatal(err)
	}
	b, err := h.GetBootstrap(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(a, b) {
		t.Fatal("two calls returned different recipes")
	}
	want := harness.HashHarnessBootstrap(*b)
	if ha := harness.HashHarnessBootstrap(*a); ha != want || ha == "" {
		t.Fatalf("recipe hashes %q and %q, want equal and non-empty", ha, want)
	}
	a.Files[0].Content = "changed"
	a.Commands[0].Command = "changed"
	c, err := h.GetBootstrap(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got := harness.HashHarnessBootstrap(*c); got != want || !reflect.DeepEqual(b, c) {
		t.Fatalf("a caller's mutation leaked into the next call (hash %q, want %q)", got, want)
	}
	if !reflect.DeepEqual(cxDirSnapshot(t, work), beforeWork) || !reflect.DeepEqual(cxDirSnapshot(t, home), beforeHome) {
		t.Fatal("building the recipe wrote to the working directory or HOME")
	}
}

// TS asserts the getter function is shared (`toBe`); Go idiom as above:
// harnesses configured differently (and the package-level GetBootstrap)
// return deeply equal recipes with the same hash.
// TS: packages/harness-codex/src/codex-harness.test.ts :: createCodex adapter > getBootstrap > shares the getter across configured harness instances
func TestTSCXBootstrapIsSharedAcrossConfiguredHarnesses(t *testing.T) {
	webSearch := true
	first := codex.New(codex.Settings{ReasoningEffort: "low"})
	second := codex.New(codex.Settings{ReasoningEffort: "high", WebSearch: &webSearch})
	a, err := first.GetBootstrap(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	b, err := second.GetBootstrap(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := codex.GetBootstrap(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(a, b) || !reflect.DeepEqual(a, pkg) || harness.HashHarnessBootstrap(*a) != harness.HashHarnessBootstrap(*b) {
		t.Fatal("configured harnesses returned different bootstrap recipes")
	}
}
