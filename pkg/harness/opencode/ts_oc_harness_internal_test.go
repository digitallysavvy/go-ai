package opencode

import (
	"context"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

type ocBootstrapper interface {
	GetBootstrap(ctx context.Context) (*harness.Bootstrap, error)
}

func ocRecipe(t *testing.T, settings ...Settings) *harness.Bootstrap {
	t.Helper()
	h, err := CreateOpenCode(settings...)
	if err != nil {
		t.Fatal(err)
	}
	b, ok := h.(ocBootstrapper)
	if !ok {
		t.Fatal("the harness has no GetBootstrap")
	}
	recipe, err := b.GetBootstrap(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return recipe
}

// builtinTools: the TS assertion on `Object.keys` order is not made (Go maps
// are unordered); the key set, the support flags, the view/read names and the
// missing native name of agent are asserted.
// TS: packages/harness-opencode/src/opencode-harness.test.ts :: createOpenCode adapter > declares the harness id and builtin tools
func TestTSOCDeclaresHarnessIDAndBuiltinTools(t *testing.T) {
	h, err := CreateOpenCode()
	if err != nil {
		t.Fatal(err)
	}
	if h.HarnessID() != "opencode" || h.SpecificationVersion() != "harness-v1" {
		t.Fatalf("id %q, version %q", h.HarnessID(), h.SpecificationVersion())
	}
	if !harness.SupportsBuiltinToolApprovals(h) || !harness.SupportsBuiltinToolFiltering(h) {
		t.Fatal("approvals and filtering support must both be true")
	}
	tools := h.BuiltinTools()
	var keys []string
	for k := range tools {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	want := []string{"askUserQuestions", "read", "write", "edit", "bash", "glob", "grep", "ls", "webfetch", "skill", "todowrite", "agent"}
	sort.Strings(want)
	if !reflect.DeepEqual(keys, want) {
		t.Fatalf("builtin tool keys = %v, want %v", keys, want)
	}
	if tools["read"].NativeName != "view" || tools["read"].CommonName != "read" {
		t.Fatalf("read = native %q common %q, want view / read", tools["read"].NativeName, tools["read"].CommonName)
	}
	if tools["agent"].NativeName != "" {
		t.Fatalf("agent native name = %q, want unset", tools["agent"].NativeName)
	}
}

func TestTSOCGetBootstrap(t *testing.T) {
	// TS: packages/harness-opencode/src/opencode-harness.test.ts :: createOpenCode adapter > getBootstrap > returns a recipe with the expected harnessId and bootstrapDir
	t.Run("returns a recipe with the expected harnessId and bootstrapDir", func(t *testing.T) {
		recipe := ocRecipe(t)
		if recipe.HarnessID != "opencode" || recipe.BootstrapDir != ".harness-bootstrap/opencode" {
			t.Fatalf("recipe = %+v", recipe)
		}
	})
	// TS: packages/harness-opencode/src/opencode-harness.test.ts :: createOpenCode adapter > getBootstrap > includes bridge assets under the bootstrap dir
	t.Run("includes bridge assets under the bootstrap dir", func(t *testing.T) {
		recipe := ocRecipe(t)
		var paths []string
		for _, f := range recipe.Files {
			paths = append(paths, f.Path)
			if len(f.Content) == 0 {
				t.Errorf("%s is empty", f.Path)
			}
		}
		sort.Strings(paths)
		want := []string{
			".harness-bootstrap/opencode/bridge.mjs", ".harness-bootstrap/opencode/host-tool-mcp.mjs", ".harness-bootstrap/opencode/opencode-read-plugin.mjs",
			".harness-bootstrap/opencode/package.json", ".harness-bootstrap/opencode/pnpm-lock.yaml", ".harness-bootstrap/opencode/pnpm-workspace.yaml",
		}
		if !reflect.DeepEqual(paths, want) {
			t.Fatalf("paths = %v, want %v", paths, want)
		}
	})
	// TS: packages/harness-opencode/src/opencode-harness.test.ts :: createOpenCode adapter > getBootstrap > allows the pinned OpenCode build and verifies the installed CLI
	t.Run("allows the pinned OpenCode build and verifies the installed CLI", func(t *testing.T) {
		recipe := ocRecipe(t)
		var workspace, manifest string
		for _, f := range recipe.Files {
			switch {
			case strings.HasSuffix(f.Path, "/pnpm-workspace.yaml"):
				workspace = f.Content
			case strings.HasSuffix(f.Path, "/package.json"):
				manifest = f.Content
			}
		}
		if !strings.Contains(manifest, `"@vscode/ripgrep": "1.18.0"`) {
			t.Fatalf("package.json lacks the pinned ripgrep:\n%s", manifest)
		}
		var commands []string
		for _, c := range recipe.Commands {
			commands = append(commands, c.Command)
		}
		if !reflect.DeepEqual(commands, []string{"pnpm install --frozen-lockfile --store-dir .pnpm-store", "./node_modules/.bin/opencode --version"}) {
			t.Fatalf("commands = %q", commands)
		}
		if !strings.Contains(workspace, "opencode-ai: true") {
			t.Fatalf("pnpm-workspace.yaml lacks opencode-ai: true:\n%s", workspace)
		}
	})
}

// Proposed N/A (coordinator ruling for the claude-code and codex pairs): TS
// compares function identity (`first.getBootstrap === second.getBootstrap`),
// which Go cannot express. This product test is the Go equivalent: differently
// configured harnesses return deeply equal recipes.
func TestTSOCBootstrapRecipeIsSharedAcrossConfiguredHarnesses(t *testing.T) {
	first := ocRecipe(t, Settings{ReasoningVariant: "low"})
	second := ocRecipe(t, Settings{ReasoningVariant: "high"})
	if !reflect.DeepEqual(first, second) {
		t.Fatal("differently configured harnesses returned different recipes")
	}
}

func TestTSOCBridgeProtocolSharedCommands(t *testing.T) {
	// TS: packages/harness-opencode/src/opencode-bridge-protocol.test.ts :: OpenCode bridge protocol > accepts shared bridge commands
	t.Run("accepts shared bridge commands", func(t *testing.T) {
		for _, c := range []struct{ in, typ string }{{`{"type":"abort"}`, "abort"}, {`{"type":"stop"}`, "stop"}, {`{"type":"destroy"}`, "destroy"}} {
			cmd, err := bridge.DecodeInbound([]byte(c.in))
			if err != nil || cmd.FrameType() != c.typ {
				t.Fatalf("DecodeInbound(%s) = %#v, %v", c.in, cmd, err)
			}
		}
		cmd, err := bridge.DecodeInbound([]byte(`{"type":"tool-result","toolCallId":"tool-1","output":{"ok":true}}`))
		if err != nil {
			t.Fatal(err)
		}
		r, ok := cmd.(*bridge.ToolResultCommand)
		if !ok || r.ToolCallID != "tool-1" || !reflect.DeepEqual(r.Output, map[string]any{"ok": true}) {
			t.Fatalf("cmd = %#v", cmd)
		}
	})
}

// TS: packages/harness-opencode/src/opencode-harness.test.ts :: createOpenCode adapter > forwards inline image prompt content to the bridge
// The TS test's trailing channel.emit('finish') and `await turn.done` are
// covered by promptStartFrame waiting for the turn to finish.
func TestTSOCForwardsInlineImagePromptContent(t *testing.T) {
	start, err := promptStartFrame(t, harness.Prompt{Message: &types.Message{Role: types.RoleUser, Content: []types.ContentPart{
		types.TextContent{Text: "What is in this image?"},
		types.FileContent{MediaType: "image/png", Data: []byte{0, 1, 2}},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	want := []any{
		map[string]any{"type": "text", "text": "What is in this image?"},
		map[string]any{"type": "image", "mediaType": "image/png", "data": "AAEC"},
	}
	if start["type"] != "start" || start["operation"] != "prompt" || !reflect.DeepEqual(start["prompt"], want) {
		t.Fatalf("start = %#v", start)
	}
}
