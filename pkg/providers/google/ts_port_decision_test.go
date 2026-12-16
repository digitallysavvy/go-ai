package google

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"sort"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Ports of google-decision.test.ts. setup() is decSetup: a provider with the
// TS test's base URL and headers over an in-memory RoundTripper that answers
// with src/__fixtures__/decision.json.

const decFixture = `{"answers":{"requestsRefund":{"confidence":0.6375181188885488,"noul":0.36248188111145113,"type":"noul"},"department":{"confidence":0.8624268048164867,"choice":"billing","probabilities":{"billing":0.8624268048164867,"technical":0.13757319518351327},"type":"choice"},"severity":{"confidence":0.5849037405969755,"score":0.8093588003103453,"probabilities":{"0":0.3028687295463396,"1":0.5849037405969755,"2":0.11222752985668494},"legend":{"0":"Low","1":"Medium","2":"High"},"type":"score"}},"usage":{"total_tokens":193,"total_input_tokens":193,"input_tokens_by_modality":[{"modality":"text","tokens":193}],"total_output_tokens":0}}`

var decState = []provider.DecisionStatePart{{Type: "json", Value: map[string]interface{}{"message": "A billing issue with a workaround."}}}

func decQuestions() map[string]provider.DecisionQuestion {
	return map[string]provider.DecisionQuestion{
		"department":     {Type: "choice", Instructions: "Pick the team.", Criteria: map[string]interface{}{"technical": "Bugs", "billing": "Charges"}},
		"severity":       {Type: "score", Instructions: []interface{}{"Rate severity."}, Criteria: []interface{}{"Low", "Medium", "High"}},
		"requestsRefund": {Type: "boolean", Instructions: "Is a refund requested?"},
	}
}

func decSetup(t *testing.T) (provider.DecisionModel, *providerCapture) {
	t.Helper()
	cap := &providerCapture{body: decFixture}
	p := New(Config{APIKey: "test-key", BaseURL: "https://example.com/v1beta/", Headers: map[string]string{"x-provider": "configured"}, HTTPClient: &http.Client{Transport: cap}})
	m, err := p.DecisionModel("gemini-decision-1")
	if err != nil {
		t.Fatal(err)
	}
	return m, cap
}

// TS: packages/google/src/google-decision.test.ts :: warns about generation settings instead of sending them to Decisions
func TestTSPortDecisionWarnings(t *testing.T) {
	model, cap := decSetup(t)
	level := types.ReasoningHigh
	maxTokens := 100
	result, err := model.DoDecide(context.Background(), provider.DecisionCallOptions{
		State: decState, Questions: decQuestions(), QuestionOrder: []string{"department", "severity", "requestsRefund"},
		MaxOutputTokens: &maxTokens, Reasoning: &level,
		ProviderOptions: map[string]interface{}{"google": map[string]interface{}{
			"thinkingConfig": map[string]interface{}{"thinkingLevel": "high"}, "cachedContent": "cache-id"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	// The Go warning list is sorted by option name (a Go map has no key
	// order); TS lists thinkingConfig before cachedContent. The set is
	// compared in the TS order after sorting both sides' two provider entries.
	var feats []string
	for _, w := range result.Warnings {
		if w.Type != "unsupported" {
			t.Fatalf("warning %+v", w)
		}
		feats = append(feats, w.Feature)
	}
	sort.Strings(feats)
	want := []string{"maxOutputTokens", "providerOptions.google.cachedContent", "providerOptions.google.thinkingConfig", "reasoning"}
	if !reflect.DeepEqual(feats, want) {
		t.Fatalf("warnings = %v, want %v", feats, want)
	}
	var body map[string]interface{}
	_ = json.Unmarshal(cap.bodies[0], &body)
	keys := make([]string, 0, 3)
	for k := range body {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if !reflect.DeepEqual(keys, []string{"input", "model", "questions"}) {
		t.Fatalf("body keys = %v", keys)
	}
}

// TS: packages/google/src/google-decision.test.ts :: rejects unsupported rubric constraints before sending a request (%j)
func TestTSPortDecisionRubricConstraints(t *testing.T) {
	many := map[string]interface{}{}
	for i := 0; i < 256; i++ {
		many[fmt.Sprintf("c%d", i)] = nil
	}
	levels := make([]interface{}, 256)
	for i := range levels {
		levels[i] = "Level"
	}
	for i, q := range []provider.DecisionQuestion{
		{Type: "choice", Instructions: "Choose", Criteria: map[string]interface{}{"only": nil}},
		{Type: "choice", Instructions: "Choose", Criteria: many},
		{Type: "score", Instructions: "Rate", Criteria: []interface{}{"One"}},
		{Type: "score", Instructions: "Rate", Criteria: levels},
		{Type: "score", Instructions: "Rate", Criteria: []interface{}{"Low", nil}},
		{Type: "score", Instructions: "Rate", Criteria: []interface{}{"Low", ""}},
		{Type: "boolean", Criteria: map[string]interface{}{"true": "Yes"}},
	} {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			model, cap := decSetup(t)
			_, err := model.DoDecide(context.Background(), provider.DecisionCallOptions{State: decState, Questions: map[string]provider.DecisionQuestion{"question": q}})
			var ia *providererrors.InvalidArgumentError
			if !errors.As(err, &ia) {
				t.Fatalf("err = %T %v, want InvalidArgumentError", err, err)
			}
			if len(cap.reqs) != 0 {
				t.Fatal("a request was sent")
			}
		})
	}
}

// TS: packages/google/src/google-decision.test.ts :: rejects empty questions before sending a request
func TestTSPortDecisionEmptyQuestions(t *testing.T) {
	model, cap := decSetup(t)
	_, err := model.DoDecide(context.Background(), provider.DecisionCallOptions{State: decState, Questions: map[string]provider.DecisionQuestion{}})
	var ia *providererrors.InvalidArgumentError
	if !errors.As(err, &ia) {
		t.Fatalf("err = %T %v, want InvalidArgumentError", err, err)
	}
	if len(cap.reqs) != 0 {
		t.Fatal("a request was sent")
	}
}

// TS: packages/google/src/google-decision.test.ts :: rejects Box before sending a request
func TestTSPortDecisionRejectBox(t *testing.T) {
	model, cap := decSetup(t)
	_, err := model.DoDecide(context.Background(), provider.DecisionCallOptions{State: decState, Questions: map[string]provider.DecisionQuestion{"box": {Type: "box", Instructions: "Find a box"}}})
	var ue *providererrors.DecisionUnsupportedQuestionTypeError
	if !errors.As(err, &ue) {
		t.Fatalf("err = %T %v, want DecisionUnsupportedQuestionTypeError", err, err)
	}
	if len(cap.reqs) != 0 {
		t.Fatal("a request was sent")
	}
}

// TS: packages/google/src/google-decision.test.ts :: rejects unsupported media (%s)
func TestTSPortDecisionRejectMedia(t *testing.T) {
	for _, mediaType := range []string{"text/plain", "application/octet-stream"} {
		t.Run(mediaType, func(t *testing.T) {
			model, cap := decSetup(t)
			_, err := model.DoDecide(context.Background(), provider.DecisionCallOptions{
				State:     []provider.DecisionStatePart{{Type: "file", File: &types.FileContent{MediaType: mediaType, FileData: types.FileData{Type: types.FileDataTypeData, DataString: "AQID"}}}},
				Questions: decQuestions(),
			})
			var uf *providererrors.UnsupportedFunctionalityError
			if !errors.As(err, &uf) {
				t.Fatalf("err = %T %v, want UnsupportedFunctionalityError", err, err)
			}
			if len(cap.reqs) != 0 {
				t.Fatal("a request was sent")
			}
		})
	}
}

// TS: packages/google/src/google-decision.test.ts :: rejects file references before sending a request
func TestTSPortDecisionRejectReference(t *testing.T) {
	model, cap := decSetup(t)
	_, err := model.DoDecide(context.Background(), provider.DecisionCallOptions{
		State:     []provider.DecisionStatePart{{Type: "file", File: &types.FileContent{MediaType: "image/png", FileData: types.FileData{Type: types.FileDataTypeReference, Reference: map[string]string{"google": "files/image"}}}}},
		Questions: decQuestions(),
	})
	var uf *providererrors.UnsupportedFunctionalityError
	if !errors.As(err, &uf) {
		t.Fatalf("err = %T %v, want UnsupportedFunctionalityError", err, err)
	}
	if len(cap.reqs) != 0 {
		t.Fatal("a request was sent")
	}
}

// TS: packages/google/src/google-decision.test.ts :: rejects an aborted decision without a request
func TestTSPortDecisionRejectAborted(t *testing.T) {
	model, cap := decSetup(t)
	reason := errors.New("cancelled")
	ctx, cancel := context.WithCancelCause(context.Background())
	cancel(reason)
	_, err := model.DoDecide(ctx, provider.DecisionCallOptions{State: decState, Questions: decQuestions()})
	if err != reason {
		t.Fatalf("err = %v, want the abort reason itself", err)
	}
	if len(cap.reqs) != 0 {
		t.Fatal("a request was sent")
	}
}

// TS: packages/google/src/google-decision.test.ts :: preserves the deprecated factory and direct model method
func TestTSPortDecisionDeprecatedFactory(t *testing.T) {
	// TS asserts provider.evaluationModel === provider.decisionModel (function
	// identity); Go compares what the factory returns: the same model type, and
	// DoEvaluate answers like DoDecide against /decisions.
	cap := &providerCapture{body: decFixture}
	p := New(Config{APIKey: "test-key", BaseURL: "https://example.com/v1beta/", Headers: map[string]string{"x-provider": "configured"}, HTTPClient: &http.Client{Transport: cap}})
	em, err := p.EvaluationModel("gemini-decision-1")
	if err != nil {
		t.Fatal(err)
	}
	dm, _ := p.DecisionModel("gemini-decision-1")
	if reflect.TypeOf(em) != reflect.TypeOf(dm) {
		t.Fatalf("evaluation model %T, decision model %T", em, dm)
	}
	result, err := em.DoEvaluate(context.Background(), provider.DecisionCallOptions{State: decState, Questions: decQuestions()})
	if err != nil {
		t.Fatal(err)
	}
	if a := result.Answers["department"]; a.Type != "choice" || a.Choice != "billing" {
		t.Fatalf("department = %+v", a)
	}
	if got := cap.reqs[0].URL.String(); got != "https://example.com/v1beta/decisions" {
		t.Fatalf("url = %s", got)
	}
}
