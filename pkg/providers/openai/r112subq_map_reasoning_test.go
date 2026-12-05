package openai

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// r112subqCapture runs one DoGenerate against a loopback server and returns
// the raw request body and the call warnings.
func r112subqCapture(t *testing.T, cfg Config, opts *provider.GenerateOptions) (string, []types.Warning) {
	t.Helper()
	var raw []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ = io.ReadAll(r.Body)
		_, _ = w.Write([]byte(`{"choices":[{"index":0,"message":{"role":"assistant","content":"x"},"finish_reason":"stop"}]}`))
	}))
	defer srv.Close()
	cfg.BaseURL = srv.URL
	cfg.APIKey = "test-key"
	cfg.OpenAICompatible = true
	cfg.Name = "my-host"
	cfg.ChatProviderName = "my-host.chat"
	m, err := New(cfg).ChatModel("m")
	if err != nil {
		t.Fatal(err)
	}
	opts.Prompt = chatTestPrompt()
	res, err := m.DoGenerate(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw), res.Warnings
}

func r112subqLevel(l types.ReasoningLevel) *types.ReasoningLevel { return &l }

// Hook nil: the body is byte for byte what it was before the hook existed,
// for every reasoning value.
func TestR112subqMapReasoningNilHookUnchanged(t *testing.T) {
	const prefix = `{"messages":[{"content":"hi","role":"user"}],"model":"m"`
	cases := []struct {
		name  string
		level *types.ReasoningLevel
		want  string
	}{
		{"unset", nil, prefix + `}`},
		{"provider-default", r112subqLevel(types.ReasoningDefault), prefix + `}`},
		{"none", r112subqLevel(types.ReasoningNone), prefix + `,"reasoning_effort":"none"}`},
		{"minimal", r112subqLevel(types.ReasoningMinimal), prefix + `,"reasoning_effort":"minimal"}`},
		{"low", r112subqLevel(types.ReasoningLow), prefix + `,"reasoning_effort":"low"}`},
		{"medium", r112subqLevel(types.ReasoningMedium), prefix + `,"reasoning_effort":"medium"}`},
		{"high", r112subqLevel(types.ReasoningHigh), prefix + `,"reasoning_effort":"high"}`},
		{"xhigh", r112subqLevel(types.ReasoningXHigh), prefix + `,"reasoning_effort":"xhigh"}`},
		{"max", r112subqLevel(types.ReasoningMax), prefix + `,"reasoning_effort":"max"}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, warnings := r112subqCapture(t, Config{}, &provider.GenerateOptions{Reasoning: c.level})
			if got != c.want {
				t.Fatalf("body\n got %s\nwant %s", got, c.want)
			}
			if len(warnings) != 0 {
				t.Fatalf("warnings %v", warnings)
			}
		})
	}
}

// Hook set: its result is the reasoning_effort, it runs only for a custom
// reasoning value, a provider option wins without calling it, and the warnings
// it appends sit before the topK warning (TS getArgs order).
func TestR112subqMapReasoningHook(t *testing.T) {
	calls := 0
	hook := func(r types.ReasoningLevel, w *[]types.Warning) (string, bool) {
		calls++
		*w = append(*w, types.Warning{Type: "compatibility", Feature: "reasoning", Details: "mapped " + string(r)})
		if r == types.ReasoningMax {
			return "", false
		}
		return "H-" + string(r), true
	}
	topK := 3

	got, warnings := r112subqCapture(t, Config{MapReasoning: hook}, &provider.GenerateOptions{Reasoning: r112subqLevel(types.ReasoningMedium), TopK: &topK})
	if want := `{"messages":[{"content":"hi","role":"user"}],"model":"m","reasoning_effort":"H-medium"}`; got != want {
		t.Fatalf("body %s", got)
	}
	wantWarnings := []types.Warning{
		{Type: "compatibility", Feature: "reasoning", Details: "mapped medium"},
		{Type: "unsupported", Feature: "topK"},
	}
	if !reflect.DeepEqual(warnings, wantWarnings) {
		t.Fatalf("warnings %v", warnings)
	}

	// ok=false: no reasoning_effort, warnings kept.
	got, warnings = r112subqCapture(t, Config{MapReasoning: hook}, &provider.GenerateOptions{Reasoning: r112subqLevel(types.ReasoningMax)})
	if want := `{"messages":[{"content":"hi","role":"user"}],"model":"m"}`; got != want || len(warnings) != 1 {
		t.Fatalf("ok=false: body %s warnings %v", got, warnings)
	}

	// Not custom: hook is not called.
	before := calls
	for _, l := range []*types.ReasoningLevel{nil, r112subqLevel(types.ReasoningDefault)} {
		got, warnings = r112subqCapture(t, Config{MapReasoning: hook}, &provider.GenerateOptions{Reasoning: l})
		if got != `{"messages":[{"content":"hi","role":"user"}],"model":"m"}` || len(warnings) != 0 {
			t.Fatalf("uncalled: %s %v", got, warnings)
		}
	}
	// A provider option wins unchanged (null included) and skips the hook.
	got, _ = r112subqCapture(t, Config{MapReasoning: hook}, &provider.GenerateOptions{
		Reasoning:       r112subqLevel(types.ReasoningMax),
		ProviderOptions: map[string]interface{}{"myHost": map[string]interface{}{"reasoningEffort": "medium"}},
	})
	if want := `{"messages":[{"content":"hi","role":"user"}],"model":"m","reasoning_effort":"medium"}`; got != want {
		t.Fatalf("option: %s", got)
	}
	got, _ = r112subqCapture(t, Config{MapReasoning: hook}, &provider.GenerateOptions{
		Reasoning:       r112subqLevel(types.ReasoningMax),
		ProviderOptions: map[string]interface{}{"myHost": map[string]interface{}{"reasoningEffort": nil}},
	})
	if want := `{"messages":[{"content":"hi","role":"user"}],"model":"m","reasoning_effort":null}`; got != want {
		t.Fatalf("null option: %s", got)
	}
	if calls != before {
		t.Fatalf("hook called %d extra times", calls-before)
	}
}
