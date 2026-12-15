package openai

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/tsfixture"
	"github.com/digitallysavvy/go-ai/pkg/provider"
)

const (
	openAIResponsesWireFile   = "openai__openai-responses-language-model.jsonl.gz"
	openAIResponsesWireSHA    = "6b4d4db3c307fc1b9732e9f9ca9f8cbff907ffb90e7e849c79e92350f6360df0"
	openAIResponsesWirePath   = "../testdata/tswire/" + openAIResponsesWireFile
	openAIResponsesWireClass  = "OpenAIResponsesLanguageModel"
	openAIResponsesWirePrefix = openAIResponsesWireClass + " > doGenerate > basic text response > "
)

type responsesWireExpectation struct {
	original tsfixture.WireTest
	body     map[string]interface{}
	bodyB64  string
	result   map[string]interface{}
}

func loadOpenAIResponsesWirePin(t *testing.T, file string) []tsfixture.WireTest {
	t.Helper()
	checkResponsesRecordingSHA(t, file, openAIResponsesWireSHA)
	return tsfixture.LoadWire(t, file)
}

// openAIResponsesWirePrep applies the two approved request deltas to the
// responses recording while it is replayed (PrepareTest and Language are
// fields of the suite literal in TestTSWire).
type openAIResponsesWirePrep struct {
	t        *testing.T
	deltas   map[string]responsesWireExpectation
	title    string
	wantBody map[string]interface{}
}

func newOpenAIResponsesWirePrep(t *testing.T) *openAIResponsesWirePrep {
	t.Helper()
	// Validate both approved cases even when -run selects a single replay.
	deltas, err := openAIResponsesWireDelta(loadOpenAIResponsesWirePin(t, openAIResponsesWirePath))
	if err != nil {
		t.Fatal(err)
	}
	return &openAIResponsesWirePrep{t: t, deltas: deltas}
}

func (p *openAIResponsesWirePrep) prepareTest(w *tsfixture.WireTest) {
	// RunWire invokes PrepareTest before each synchronous replay.
	p.title, p.wantBody = "", nil
	if delta, ok := p.deltas[w.Test]; ok {
		if !reflect.DeepEqual(*w, delta.original) {
			p.t.Errorf("%s: replayed wire record differs from the validated pin", w.Test)
			return
		}
		p.title, p.wantBody = w.Test, delta.body
		w.HTTP[0].BodyB64 = delta.bodyB64
		w.Calls[0].Result = delta.result
	}
}

func (p *openAIResponsesWirePrep) language(makeLanguage func(provider.Provider, string, string) (provider.LanguageModel, error)) func(provider.Provider, string, string) (provider.LanguageModel, error) {
	return func(pr provider.Provider, cls, id string) (provider.LanguageModel, error) {
		m, err := makeLanguage(pr, cls, id)
		if err != nil || p.wantBody == nil {
			return m, err
		}
		op := pr.(*Provider)
		// The wire provider allocates a client per replay with its loopback
		// guard installed. Keep that transport as the delegate.
		return checkResponsesReplay(p.t, p.title, op.config.BaseURL, m, op.client.HTTPClient(), p.wantBody), nil
	}
}

// Commit 968673e6c4 removed these request keys when reasoning is active.
func openAIResponsesWireDelta(tests []tsfixture.WireTest) (map[string]responsesWireExpectation, error) {
	const (
		url      = "https://api.openai.com/v1/responses"
		input    = `,"input":[{"role":"user","content":[{"type":"input_text","text":"Hello"}]}]`
		logprobs = `,"include":["message.output_text.logprobs"],"top_logprobs":5`
	)
	deltas := make(map[string]responsesWireExpectation)
	for _, w := range tests {
		var model, reasoning string
		switch w.Test {
		case openAIResponsesWirePrefix + responsesExplicitReasoningTitle:
			model, reasoning = "gpt-5.5", `,"reasoning":{"effort":"low","summary":"detailed"}`
		case openAIResponsesWirePrefix + responsesImplicitReasoningTitle:
			model = "gpt-5"
		default:
			continue
		}
		if _, duplicate := deltas[w.Test]; duplicate || len(w.Calls) != 1 || len(w.HTTP) != 1 ||
			w.File != "src/responses/openai-responses-language-model.test.ts" {
			return nil, fmt.Errorf("%s: expected one recorded generate and HTTP exchange", w.Test)
		}
		call, exchange := w.Calls[0], w.HTTP[0]
		if call.Method != "doGenerate" || call.Model.Cls != openAIResponsesWireClass ||
			call.Model.Provider != "openai" || call.Model.ModelID != model ||
			exchange.Method != "POST" || exchange.URL != url || exchange.RouteURL != url ||
			exchange.Headers["content-type"] != "application/json" || exchange.Response == nil {
			return nil, fmt.Errorf("%s: recorded model or HTTP exchange drifted", w.Test)
		}
		start := `{"model":"` + model + `"` + input
		pinned := start + logprobs + reasoning + "}"
		var pinnedBody map[string]interface{}
		if err := json.Unmarshal([]byte(pinned), &pinnedBody); err != nil {
			return nil, err
		}
		result, _ := call.Result.(map[string]interface{})
		request, _ := result["request"].(map[string]interface{})
		if exchange.BodyB64 != base64.StdEncoding.EncodeToString([]byte(pinned)) ||
			!reflect.DeepEqual(request["body"], pinnedBody) ||
			!reflect.DeepEqual(result["warnings"], []interface{}{}) {
			return nil, fmt.Errorf("%s: pinned request body or warnings drifted", w.Test)
		}

		delete(pinnedBody, "include")
		delete(pinnedBody, "top_logprobs")
		request = maps.Clone(request)
		request["body"] = pinnedBody
		result = maps.Clone(result)
		result["request"] = request
		result["warnings"] = []interface{}{map[string]interface{}{
			"type": "unsupported", "feature": "logprobs",
			"details": responsesLogprobWarningDetails,
		}}
		deltas[w.Test] = responsesWireExpectation{
			original: w,
			body:     pinnedBody,
			bodyB64:  base64.StdEncoding.EncodeToString([]byte(start + reasoning + "}")),
			result:   result,
		}
	}
	if len(deltas) != 2 {
		return nil, fmt.Errorf("OpenAI Responses wire delta matched %d cases, want 2", len(deltas))
	}
	return deltas, nil
}

func TestOpenAIResponsesWireDelta(t *testing.T) {
	approved := map[string]string{
		"OpenAIResponsesLanguageModel > doGenerate > basic text response > should keep logprob settings for GPT-5 reasoning models": "gpt-5.5",
		"OpenAIResponsesLanguageModel > doGenerate > basic text response > should send logprobs provider option":                    "gpt-5",
	}
	tests := loadOpenAIResponsesWirePin(t, openAIResponsesWirePath)
	deltas, err := openAIResponsesWireDelta(tests)
	if err != nil {
		t.Fatal(err)
	}
	var selected []tsfixture.WireTest
	for _, w := range tests {
		delta, ok := deltas[w.Test]
		if ok != (approved[w.Test] != "") {
			t.Fatalf("%s: unexpected exact replay selection", w.Test)
		}
		if !ok {
			continue
		}
		if model := w.Calls[0].Model.ModelID; model != approved[w.Test] {
			t.Fatalf("%s: exact replay model = %q, want %q", w.Test, model, approved[w.Test])
		}
		selected = append(selected, w)
		got, err := base64.StdEncoding.DecodeString(delta.bodyB64)
		if err != nil {
			t.Fatal(err)
		}
		var body map[string]interface{}
		if err := json.Unmarshal(got, &body); err != nil {
			t.Fatal(err)
		}

		want := maps.Clone(w.Calls[0].Result.(map[string]interface{}))
		request := maps.Clone(want["request"].(map[string]interface{}))
		original := responsesCorrectedBody(t, w.Calls[0].Model.ModelID)
		request["body"], want["request"] = original, request
		want["warnings"] = []interface{}{map[string]interface{}{
			"type": "unsupported", "feature": "logprobs", "details": responsesLogprobWarningDetails,
		}}
		if !reflect.DeepEqual(body, original) || !reflect.DeepEqual(delta.body, original) || !reflect.DeepEqual(delta.result, want) {
			t.Fatalf("%s: corrected wire expectations differ", w.Test)
		}
	}
	for _, w := range selected {
		for _, title := range []string{w.Test + " extra", "other: " + w.Test} {
			other := w
			other.Test = title
			if _, err := openAIResponsesWireDelta(append(slices.Clone(selected), other)); err != nil {
				t.Fatalf("different title affected the exact replay set: %v", err)
			}
		}
	}
	for _, bad := range [][]tsfixture.WireTest{selected[1:], append(slices.Clone(selected), selected[0])} {
		if _, err := openAIResponsesWireDelta(bad); err == nil {
			t.Fatal("accepted a missing or repeated title")
		}
	}
	selected[0].HTTP[0].BodyB64 = "e30="
	if _, err := openAIResponsesWireDelta(selected); err == nil {
		t.Fatal("accepted a drifted pinned HTTP request")
	}
}
