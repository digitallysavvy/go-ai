package claudecode_test

import (
	"encoding/base64"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/claudecode"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func ccUserPrompt(parts ...types.ContentPart) harness.Prompt {
	return harness.Prompt{Message: &types.Message{Role: types.RoleUser, Content: parts}}
}

func ccPNGBytes(t *testing.T) []byte {
	t.Helper()
	b, err := base64.StdEncoding.DecodeString(tinyPNG)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// "user message content" cases of claude-code-harness.test.ts.
func TestTSCCUserMessageContent(t *testing.T) {
	cases := []ccCase{
		// TS: packages/harness-claude-code/src/claude-code-harness.test.ts :: createClaudeCode adapter > user message content > sends a text-only user message as a string prompt
		{name: "sends a text-only user message as a string prompt", run: func(t *testing.T, sc *ccScenario) {
			sess := sc.start(harness.StartOptions{})
			c, err := sess.DoPromptTurn(t.Context(), harness.PromptTurnOptions{Prompt: ccUserPrompt(types.TextContent{Text: "First"}, types.TextContent{Text: "Second"}), Emit: func(harness.StreamPart) {}})
			if err != nil {
				t.Fatal(err)
			}
			_ = c
			sc.waitStarts(1)
			if got := sc.lastStart()["prompt"]; got != "First\n\nSecond" {
				t.Fatalf("prompt = %#v", got)
			}
		}},
		// TS: packages/harness-claude-code/src/claude-code-harness.test.ts :: createClaudeCode adapter > user message content > sends inline images as image blocks
		{name: "sends inline images as image blocks", run: func(t *testing.T, sc *ccScenario) {
			sess := sc.start(harness.StartOptions{})
			// The five image parts of the TS case, in order: a data: URL, raw bytes with media type
			// "image", a base64 string with image/png, and a bare image part.
			prompt := ccUserPrompt(
				types.TextContent{Text: "What is in these images?"},
				types.FileContent{MediaType: "image/png", FileData: types.FileData{Type: types.FileDataTypeURL, URL: "data:image/png;base64," + tinyPNG}},
				types.FileContent{MediaType: "image", FileData: types.FileData{Type: types.FileDataTypeData, Data: ccPNGBytes(t)}},
				types.FileContent{MediaType: "image/png", FileData: types.FileData{Type: types.FileDataTypeData, DataString: tinyPNG}},
				types.ImageContent{Image: ccPNGBytes(t)},
			)
			if _, err := sess.DoPromptTurn(t.Context(), harness.PromptTurnOptions{Prompt: prompt, Emit: func(harness.StreamPart) {}}); err != nil {
				t.Fatal(err)
			}
			sc.waitStarts(1)
			img := map[string]any{"type": "image", "mediaType": "image/png", "data": tinyPNG}
			want := []any{map[string]any{"type": "text", "text": "What is in these images?"}, img, img, img, img}
			if got := sc.lastStart()["prompt"]; !reflect.DeepEqual(got, want) {
				t.Fatalf("prompt = %#v\nwant %#v", got, want)
			}
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { c.run(t, newCCScenario(t, c)) })
	}
}

// TS it.each of five unsupported parts.
func TestTSCCUserMessageRejects(t *testing.T) {
	for _, tc := range []struct {
		name string
		part types.ContentPart
	}{
		{"remote image URLs", types.FileContent{MediaType: "image/png", FileData: types.FileData{Type: types.FileDataTypeURL, URL: "https://example.com/a.png"}}},
		{"provider references", types.FileContent{MediaType: "image/png", FileData: types.FileData{Type: types.FileDataTypeReference, Reference: map[string]string{"anthropic": "file_1"}}}},
		{"non-image files", types.FileContent{MediaType: "application/pdf", FileData: types.FileData{Type: types.FileDataTypeData, DataString: tinyPNG}}},
		{"data URLs that are not base64 encoded", types.FileContent{MediaType: "image/svg+xml", FileData: types.FileData{Type: types.FileDataTypeURL, URL: "data:image/svg+xml,%3Csvg%3E%3C/svg%3E"}}},
		{"images whose media type cannot be detected", types.FileContent{MediaType: "image", FileData: types.FileData{Type: types.FileDataTypeData, DataString: "aGVsbG8="}}},
	} {
		// TS: packages/harness-claude-code/src/claude-code-harness.test.ts :: createClaudeCode adapter > user message content > rejects $name
		t.Run("rejects "+tc.name, func(t *testing.T) {
			sc := newCCScenario(t, ccCase{settings: claudecode.Settings{}})
			sess := sc.start(harness.StartOptions{})
			_, err := sess.DoPromptTurn(t.Context(), harness.PromptTurnOptions{Prompt: ccUserPrompt(tc.part), Emit: func(harness.StreamPart) {}})
			if !harness.IsCapabilityUnsupportedError(err) {
				t.Fatalf("err = %v, want a capability-unsupported error", err)
			}
			time.Sleep(100 * time.Millisecond)
			if n := len(sc.startFrames()); n != 0 {
				t.Fatalf("%d start frames were sent", n)
			}
		})
	}
}

// getBootstrap cases of claude-code-harness.test.ts.
func TestTSCCGetBootstrap(t *testing.T) {
	h, err := claudecode.New(claudecode.Settings{})
	if err != nil {
		t.Fatal(err)
	}
	// TS: packages/harness-claude-code/src/claude-code-harness.test.ts :: createClaudeCode adapter > getBootstrap > returns a recipe with the expected harnessId and bootstrapDir
	t.Run("returns a recipe with the expected harnessId and bootstrapDir", func(t *testing.T) {
		recipe, err := h.GetBootstrap(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if recipe.HarnessID != "claude-code" || recipe.BootstrapDir != ".harness-bootstrap/claude-code" {
			t.Fatalf("recipe = %+v", recipe)
		}
	})
	// TS: packages/harness-claude-code/src/claude-code-harness.test.ts :: createClaudeCode adapter > getBootstrap > includes bridge and package-manager assets under the bootstrap dir
	t.Run("includes bridge and package-manager assets under the bootstrap dir", func(t *testing.T) {
		recipe, err := h.GetBootstrap(t.Context())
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
		want := []string{".harness-bootstrap/claude-code/bridge.mjs", ".harness-bootstrap/claude-code/package.json", ".harness-bootstrap/claude-code/pnpm-lock.yaml", ".harness-bootstrap/claude-code/pnpm-workspace.yaml"}
		if !reflect.DeepEqual(paths, want) {
			t.Fatalf("paths = %v", paths)
		}
	})
	// TS: packages/harness-claude-code/src/claude-code-harness.test.ts :: createClaudeCode adapter > getBootstrap > allows the pinned Claude Code build and verifies the installed CLI
	t.Run("allows the pinned Claude Code build and verifies the installed CLI", func(t *testing.T) {
		recipe, err := h.GetBootstrap(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if len(recipe.Commands) != 2 || recipe.Commands[0].Command != "pnpm install --frozen-lockfile --store-dir .pnpm-store" || recipe.Commands[1].Command != "./node_modules/.bin/claude --version" {
			t.Fatalf("commands = %+v", recipe.Commands)
		}
		found := false
		for _, f := range recipe.Files {
			if strings.HasSuffix(f.Path, "/pnpm-workspace.yaml") {
				found = true
				if !strings.Contains(f.Content, "'@anthropic-ai/claude-code': true") {
					t.Errorf("workspace lacks the allowBuilds entry: %s", f.Content)
				}
			}
		}
		if !found {
			t.Fatal("no pnpm-workspace.yaml file")
		}
	})
	// Not a TS port: TS memoizes and asserts object identity (toBe); Go builds a fresh recipe per call,
	// so only value equality holds. The two TS rows are withheld in the report.
	t.Run("repeated calls return equal recipes", func(t *testing.T) {
		a, err := h.GetBootstrap(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		b, err := h.GetBootstrap(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(a, b) {
			t.Fatal("the second call returned a different recipe")
		}
	})
	t.Run("configured harness instances return equal recipes", func(t *testing.T) {
		first, err := claudecode.New(claudecode.Settings{MaxTurns: 1})
		if err != nil {
			t.Fatal(err)
		}
		second, err := claudecode.New(claudecode.Settings{MaxTurns: 2})
		if err != nil {
			t.Fatal(err)
		}
		a, err := first.GetBootstrap(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		b, err := second.GetBootstrap(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(a, b) {
			t.Fatal("two configured harnesses returned different recipes")
		}
	})
}
