package providers_test

// Round 118 (coordinator item 1): a named tool choice for a tool that exists only
// INLINE (added by value through a mid-conversation tool change). TS sends the
// name as given and the API accepts it; the check must read the same tool sources
// as the wire code: opts.Tools plus the inline tools. Cross product: tool source
// {inline only, inline + declared, same name in both, declared only} x choice
// {the inline function name, the declared name, the inline provider tool by its
// name / id / wire name, an unknown name} x generate / stream x the three model
// families (anthropic, bedrock/anthropic, googlevertex/anthropic).

import (
	"context"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	anthropicpkg "github.com/digitallysavvy/go-ai/pkg/providers/anthropic"
	bedrockanthropic "github.com/digitallysavvy/go-ai/pkg/providers/bedrock/anthropic"
	vertexanthropic "github.com/digitallysavvy/go-ai/pkg/providers/googlevertex/anthropic"
)

func TestR118providersAnthropicInlineToolChoice(t *testing.T) {
	srv := newConfServer(confOK)
	defer srv.Stop()
	families := map[string]func() (provider.LanguageModel, error){
		"anthropic": func() (provider.LanguageModel, error) {
			return anthropicpkg.New(anthropicpkg.Config{APIKey: "r118-" + "key", BaseURL: srv.URL}).LanguageModel("claude-sonnet-4-5")
		},
		"bedrock/anthropic": func() (provider.LanguageModel, error) {
			return bedrockanthropic.New(bedrockanthropic.Config{Region: "us-east-1", BaseURL: srv.URL, BearerToken: "r118-" + "tok"}).LanguageModel("anthropic.claude-3-5-sonnet-20240620-v1:0")
		},
		"googlevertex/anthropic": func() (provider.LanguageModel, error) {
			return vertexanthropic.New(vertexanthropic.Options{Project: "p", Location: "us-east5", BaseURL: srv.URL, AuthToken: func(context.Context) (string, error) { return "r118-" + "tok", nil }}).LanguageModel("claude-3-5-sonnet")
		},
	}
	inlineFn := map[string]interface{}{"type": "function", "name": "inl", "inputSchema": map[string]interface{}{"type": "object"}}
	inlineProv := map[string]interface{}{"type": "provider", "id": "anthropic.bash_20250124", "name": "bash", "args": map[string]interface{}{}}
	change := func(tools ...map[string]interface{}) types.Message {
		var l []interface{}
		for _, tl := range tools {
			l = append(l, map[string]interface{}{"type": "tool_addition", "tool": tl})
		}
		return types.Message{Role: types.RoleSystem, Content: []types.ContentPart{types.TextContent{Text: ""}},
			ProviderOptions: map[string]interface{}{"anthropic": map[string]interface{}{"toolChanges": l}}}
	}
	user := types.Message{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "hi"}}}
	declared := func(name string) types.Tool {
		return types.Tool{Name: name, Description: "d", Parameters: map[string]interface{}{"type": "object"}}
	}
	type src struct {
		name  string
		inl   []map[string]interface{}
		tools []types.Tool
	}
	sources := []src{
		{"inline-only", []map[string]interface{}{inlineFn, inlineProv}, nil},
		{"inline+declared", []map[string]interface{}{inlineFn, inlineProv}, []types.Tool{declared("decl")}},
		{"same-name-both", []map[string]interface{}{inlineFn}, []types.Tool{declared("inl")}},
		{"declared-only", nil, []types.Tool{declared("decl")}},
	}
	type choice struct {
		name     string
		wire     string // tool_choice name on the wire; "" = must be rejected
		needsInl []string
	}
	choices := []choice{
		{"inl", "inl", []string{"inline-only", "inline+declared", "same-name-both"}},
		{"decl", "decl", []string{"inline+declared", "declared-only"}},
		{"bash", "bash", []string{"inline-only", "inline+declared"}},
		{"anthropic.bash_20250124", "bash", []string{"inline-only", "inline+declared"}},
		{"bash_20250124", "bash", []string{"inline-only", "inline+declared"}},
		{"zzz", "", nil},
	}
	for fam, build := range families {
		lm, err := build()
		if err != nil {
			t.Fatalf("%s: %v", fam, err)
		}
		for _, sc := range sources {
			for _, ch := range choices {
				valid := false
				for _, n := range ch.needsInl {
					if n == sc.name {
						valid = true
					}
				}
				// With no declared tools nothing is checked (the documented empty list rule):
				// an unknown name in an inline-only request is sent as given, as TS does.
				sentAsGiven := !valid && len(sc.tools) == 0
				for _, stream := range []bool{false, true} {
					srv.mu.Lock()
					srv.reqs = nil
					srv.mu.Unlock()
					msgs := []types.Message{user}
					if len(sc.inl) > 0 {
						msgs = append(msgs, change(sc.inl...), user)
					}
					opts := &provider.GenerateOptions{Prompt: types.Prompt{Messages: msgs}, Tools: sc.tools, ToolChoice: types.ToolChoice{Type: types.ToolChoiceTool, ToolName: ch.name}}
					var e error
					if stream {
						var st provider.TextStream
						if st, e = lm.DoStream(context.Background(), opts); e == nil {
							_ = st.Close()
						}
					} else {
						_, e = lm.DoGenerate(context.Background(), opts)
					}
					reqs := srv.Requests()
					id := fam + " " + sc.name + " choice " + ch.name
					if stream {
						id += " (stream)"
					}
					if sentAsGiven {
						if len(reqs) == 0 {
							t.Errorf("%s: an inline-only request is not checked, but nothing was sent: %v", id, e)
						}
						continue
					}
					if !valid {
						if len(reqs) != 0 || e == nil {
							t.Errorf("%s: a tool no source carries must be an error with zero requests (err=%v requests=%d)", id, e, len(reqs))
						}
						continue
					}
					if len(reqs) == 0 {
						t.Errorf("%s: REJECTED a choice TS sends: %v", id, e)
						continue
					}
					if want := `"tool_choice":{"name":"` + ch.wire + `","type":"tool"}`; !strings.Contains(string(reqs[0].Body), want) {
						t.Errorf("%s: wire lacks %s: %s", id, want, confShort(string(reqs[0].Body)))
					}
				}
			}
		}
	}
}
