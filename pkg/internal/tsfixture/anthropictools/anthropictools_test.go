package anthropictools

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// The ids below are the `id:` of each TS Anthropic provider tool
// (packages/anthropic/src/tool/<file>.ts, line in the comment). Go identifies
// provider tools by that id in both Name and ProviderID.

type toolCase struct {
	id string
	ts string // TS file:line of the `id:` declaration
}

var noArgTools = []toolCase{
	{"anthropic.bash_20241022", "bash_20241022.ts:37"},
	{"anthropic.bash_20250124", "bash_20250124.ts:37"},
	{"anthropic.text_editor_20241022", "text-editor_20241022.ts:67"},
	{"anthropic.text_editor_20250124", "text-editor_20250124.ts:67"},
	{"anthropic.text_editor_20250429", "text-editor_20250429.ts:68"},
	{"anthropic.memory_20250818", "memory_20250818.ts:60"},
	{"anthropic.code_execution_20250522", "code-execution_20250522.ts:52"},
	{"anthropic.code_execution_20250825", "code-execution_20250825.ts:269"},
	{"anthropic.code_execution_20260120", "code-execution_20260120.ts:306"},
	{"anthropic.tool_search_regex_20251119", "tool-search-regex_20251119.ts:76"},
	{"anthropic.tool_search_bm25_20251119", "tool-search-bm25_20251119.ts:64"},
}

var argTools = []struct {
	toolCase
	good map[string]interface{}
	bad  map[string]interface{}
	// wantArgs are provider args the good input must produce.
	wantArgs map[string]interface{}
}{
	{toolCase{"anthropic.web_search_20250305", "web-search_20250305.ts:126"},
		map[string]interface{}{"maxUses": 3, "allowedDomains": []interface{}{"a.example"}},
		map[string]interface{}{"maxUses": "three"}, map[string]interface{}{"maxUses": 3}},
	{toolCase{"anthropic.web_search_20260209", "web-search_20260209.ts:126"},
		map[string]interface{}{"maxUses": 2, "blockedDomains": []interface{}{"b.example"}},
		map[string]interface{}{"allowedDomains": "a.example"}, map[string]interface{}{"maxUses": 2}},
	{toolCase{"anthropic.web_search_20260318", "web-search_20260318.ts:133"},
		map[string]interface{}{"maxUses": 5, "responseInclusion": "all"},
		map[string]interface{}{"maxUses": []interface{}{1}}, map[string]interface{}{"maxUses": 5, "responseInclusion": "all"}},
	{toolCase{"anthropic.web_fetch_20250910", "web-fetch-20250910.ts:135"},
		map[string]interface{}{"maxUses": 4}, map[string]interface{}{"maxUses": true}, map[string]interface{}{"maxUses": 4}},
	{toolCase{"anthropic.web_fetch_20260209", "web-fetch-20260209.ts:135"},
		map[string]interface{}{"maxUses": 1}, map[string]interface{}{"maxUses": "x"}, map[string]interface{}{"maxUses": 1}},
	{toolCase{"anthropic.web_fetch_20260318", "web-fetch-20260318.ts:149"},
		map[string]interface{}{"maxUses": 6}, map[string]interface{}{"maxUses": "x"}, map[string]interface{}{"maxUses": 6}},
	{toolCase{"anthropic.advisor_20260301", "advisor_20260301.ts:146"},
		map[string]interface{}{"model": "claude-fake-model", "maxUses": 2},
		map[string]interface{}{"model": 7}, map[string]interface{}{"model": "claude-fake-model", "maxUses": 2}},
	{toolCase{"anthropic.computer_20241022", "computer_20241022.ts:85"},
		map[string]interface{}{"displayWidthPx": 1024, "displayHeightPx": 768, "displayNumber": 1},
		map[string]interface{}{"displayWidthPx": "wide"},
		map[string]interface{}{"displayWidthPx": 1024, "displayHeightPx": 768, "displayNumber": 1}},
	{toolCase{"anthropic.computer_20250124", "computer_20250124.ts:128"},
		map[string]interface{}{"displayWidthPx": 800, "displayHeightPx": 600},
		map[string]interface{}{"displayHeightPx": "tall"},
		map[string]interface{}{"displayWidthPx": 800, "displayHeightPx": 600}},
	{toolCase{"anthropic.computer_20251124", "computer_20251124.ts:149"},
		map[string]interface{}{"displayWidthPx": 800, "displayHeightPx": 600, "enableZoom": true},
		map[string]interface{}{"enableZoom": "yes"},
		map[string]interface{}{"displayWidthPx": 800, "displayHeightPx": 600, "enableZoom": true}},
	{toolCase{"anthropic.text_editor_20250728", "text-editor_20250728.ts:81"},
		map[string]interface{}{"maxCharacters": 100}, map[string]interface{}{"maxCharacters": "many"}, nil},
}

func assertIdentity(t *testing.T, tool types.Tool, id string) {
	t.Helper()
	if tool.Name != id || tool.ProviderID != id {
		t.Fatalf("Name=%q ProviderID=%q, want both %q", tool.Name, tool.ProviderID, id)
	}
	if tool.Type != types.ToolTypeProviderDefined {
		t.Fatalf("Type = %q, want provider-defined", tool.Type)
	}
}

func TestProviderToolNoArgTools(t *testing.T) {
	for _, tc := range noArgTools {
		t.Run(tc.id+" ("+tc.ts+")", func(t *testing.T) {
			for _, args := range []map[string]interface{}{nil, {}} {
				tool, ok := ProviderTool(tc.id, args)
				if !ok {
					t.Fatalf("args %v: ok = false", args)
				}
				assertIdentity(t, tool, tc.id)
			}
			// An args shape the Go constructor cannot express is reported.
			if tool, ok := ProviderTool(tc.id, map[string]interface{}{"unexpected": 1}); ok {
				t.Fatal("ok = true for args this tool does not take")
			} else {
				assertIdentity(t, tool, tc.id)
			}
		})
	}
}

func TestProviderToolArgTools(t *testing.T) {
	for _, tc := range argTools {
		t.Run(tc.id+" ("+tc.ts+")", func(t *testing.T) {
			for _, args := range []map[string]interface{}{nil, {}} {
				tool, ok := ProviderTool(tc.id, args)
				if !ok {
					t.Fatalf("empty args %v: ok = false", args)
				}
				assertIdentity(t, tool, tc.id)
			}
			tool, ok := ProviderTool(tc.id, tc.good)
			if !ok {
				t.Fatalf("good args %v: ok = false", tc.good)
			}
			assertIdentity(t, tool, tc.id)
			for k, want := range tc.wantArgs {
				if got := tool.ProviderArgs[k]; !reflect.DeepEqual(got, want) {
					t.Errorf("ProviderArgs[%q] = %#v, want %#v", k, got, want)
				}
			}
			if bad, ok := ProviderTool(tc.id, tc.bad); ok {
				t.Fatalf("bad args %v accepted", tc.bad)
			} else {
				assertIdentity(t, bad, tc.id)
			}
		})
	}
}

// computer_20241022 and computer_20250124 share an args type: the id, not the
// args, picks the tool.
func TestProviderToolComputerVersionsStayDistinct(t *testing.T) {
	args := map[string]interface{}{"displayWidthPx": 1, "displayHeightPx": 2}
	a, _ := ProviderTool("anthropic.computer_20241022", args)
	b, _ := ProviderTool("anthropic.computer_20250124", args)
	if a.Name == b.Name || a.Name != "anthropic.computer_20241022" || b.Name != "anthropic.computer_20250124" {
		t.Fatalf("names %q / %q", a.Name, b.Name)
	}
}

// computer_toolset_20260801 (computer-toolset_20260801.ts:172): the TS args
// go to the provider as given.
func TestProviderToolComputerToolset(t *testing.T) {
	id := "anthropic.computer_toolset_20260801"
	t.Run("no args", func(t *testing.T) {
		tool, ok := ProviderTool(id, nil)
		if !ok {
			t.Fatal("ok = false")
		}
		assertIdentity(t, tool, id)
		if tool.ProviderOptions == nil {
			t.Fatal("default toolset lost its provider options")
		}
	})
	t.Run("args pass through untouched", func(t *testing.T) {
		args := map[string]interface{}{"configs": map[string]interface{}{
			"zoom":       map[string]interface{}{"enabled": false},
			"left_click": map[string]interface{}{"deferLoading": true},
		}}
		tool, ok := ProviderTool(id, args)
		if !ok {
			t.Fatal("ok = false")
		}
		assertIdentity(t, tool, id)
		if !reflect.DeepEqual(tool.ProviderArgs, args) {
			t.Fatalf("ProviderArgs = %#v, want %#v", tool.ProviderArgs, args)
		}
		if tool.ProviderOptions != nil {
			t.Fatalf("ProviderOptions = %#v, want nil so prepareTools reads ProviderArgs", tool.ProviderOptions)
		}
	})
	t.Run("invalid configs are not rejected here", func(t *testing.T) {
		// Validation belongs to prepareTools, not to the fixture builder.
		if _, ok := ProviderTool(id, map[string]interface{}{"configs": "nope"}); !ok {
			t.Fatal("ok = false")
		}
	})
}

func TestProviderToolUnknownID(t *testing.T) {
	for _, id := range []string{
		"", "anthropic.", "anthropic.nope", "bash_20241022", "ANTHROPIC.BASH_20241022",
		"anthropic.bash_20241022 ", "openai.bash_20241022", "anthropic.bash_99999999",
		"anthropic.web_search_20260210",
	} {
		t.Run(id, func(t *testing.T) {
			tool, ok := ProviderTool(id, nil)
			if ok {
				t.Fatal("ok = true for unknown id")
			}
			if !reflect.DeepEqual(tool, types.Tool{}) {
				t.Fatalf("tool = %+v, want zero value", tool)
			}
			if _, ok := ProviderTool(id, map[string]interface{}{"maxUses": 1}); ok {
				t.Fatal("ok = true for unknown id with args")
			}
		})
	}
}

func TestProviderToolTableCoversEveryTSID(t *testing.T) {
	if got, want := len(noArgTools)+len(argTools), 22; got != want {
		// 22 table rows + computer_toolset (tested separately) = the 23 TS ids.
		t.Fatalf("%d tool rows, want %d", got, want)
	}
}

func TestProviderToolUnserializableArgsAreSkipped(t *testing.T) {
	// A channel cannot be marshalled: the args cannot be decoded into the
	// config, which is reported as not expressible.
	args := map[string]interface{}{"bad": make(chan int)}
	if _, ok := ProviderTool("anthropic.bash_20241022", args); ok {
		t.Fatal("ok = true for non-empty args on a no-arg tool")
	}
	if _, ok := ProviderTool("anthropic.web_search_20250305", args); ok {
		t.Fatal("ok = true for args that cannot be encoded")
	}
}
