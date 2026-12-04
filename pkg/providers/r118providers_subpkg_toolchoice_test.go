package providers_test

// Round 118: the sub-package language models that no registry directory covers
// (bedrock/anthropic, bedrock/mantle, googlevertex/anthropic) x generate /
// stream x {named present, named missing, empty name, unknown type}: errors
// carry zero requests; a present name sends a request.

import (
	"context"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	bedrockanthropic "github.com/digitallysavvy/go-ai/pkg/providers/bedrock/anthropic"
	bedrockmantle "github.com/digitallysavvy/go-ai/pkg/providers/bedrock/mantle"
	vertexanthropic "github.com/digitallysavvy/go-ai/pkg/providers/googlevertex/anthropic"
)

func TestR118providersSubpackageToolChoice(t *testing.T) {
	srv := newConfServer(confOK)
	defer srv.Stop()
	type target struct {
		name string
		lm   func() (provider.LanguageModel, error)
	}
	targets := []target{
		{"bedrock/anthropic", func() (provider.LanguageModel, error) {
			return bedrockanthropic.New(bedrockanthropic.Config{Region: "us-east-1", BaseURL: srv.URL, BearerToken: "r118-" + "tok"}).LanguageModel("anthropic.claude-3-5-sonnet-20240620-v1:0")
		}},
		{"bedrock/mantle", func() (provider.LanguageModel, error) {
			return bedrockmantle.New(bedrockmantle.ProviderSettings{Region: "us-east-1", BaseURL: srv.URL, APIKey: "r118-" + "key"}).LanguageModel("m")
		}},
		{"googlevertex/anthropic", func() (provider.LanguageModel, error) {
			return vertexanthropic.New(vertexanthropic.Options{Project: "p", Location: "us-east5", BaseURL: srv.URL, AuthToken: func(context.Context) (string, error) { return "r118-" + "tok", nil }}).LanguageModel("claude-3-5-sonnet")
		}},
	}
	tools := []types.Tool{{Name: "t1", Description: "d", Parameters: map[string]interface{}{"type": "object"}}}
	for _, tg := range targets {
		lm, err := tg.lm()
		if err != nil {
			t.Errorf("%s: %v", tg.name, err)
			continue
		}
		for _, stream := range []bool{false, true} {
			for _, c := range []struct {
				name string
				tc   types.ToolChoice
				fail bool
			}{
				{"present", types.ToolChoice{Type: types.ToolChoiceTool, ToolName: "t1"}, false},
				{"missing", types.ToolChoice{Type: types.ToolChoiceTool, ToolName: "zzz"}, true},
				{"empty", types.ToolChoice{Type: types.ToolChoiceTool}, true},
				{"unknown", types.ToolChoice{Type: "bogus"}, true},
			} {
				srv.mu.Lock()
				srv.reqs = nil
				srv.mu.Unlock()
				opts := &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}, Tools: tools, ToolChoice: c.tc}
				var e error
				if stream {
					var st provider.TextStream
					if st, e = lm.DoStream(context.Background(), opts); e == nil {
						_ = st.Close()
					}
				} else {
					_, e = lm.DoGenerate(context.Background(), opts)
				}
				n := len(srv.Requests())
				if c.fail && (e == nil || n != 0) {
					t.Errorf("%s stream=%v %s: want error with zero requests; err=%v requests=%d", tg.name, stream, c.name, e, n)
				}
				if !c.fail && n == 0 {
					t.Errorf("%s stream=%v %s: no request sent (err=%v)", tg.name, stream, c.name, e)
				}
			}
		}
	}
}
