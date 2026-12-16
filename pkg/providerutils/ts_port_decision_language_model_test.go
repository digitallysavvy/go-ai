package providerutils_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// TS DecisionLanguageModel (decision-language-model.ts) is ai.DecisionLanguageModel
// over a testutil.MockLanguageModel (the TS vi.fn doGenerate). Go idiom for every
// case: a TS question object is QuestionOrder / CriteriaOrder
// plus provider.DecisionQuestion (Go maps are unordered); a TS
// rejection is a returned error; AbortSignal is the context; the TS call options
// `abortSignal` is the ctx.

var tsPortDLMQuestionOrder = []string{"category", "severity"}

func tsPortDLMQuestions() map[string]provider.DecisionQuestion {
	return map[string]provider.DecisionQuestion{
		"category": {
			Type:         "choice",
			Instructions: map[string]interface{}{"task": []interface{}{"Pick the exact label"}},
			Criteria: map[string]interface{}{
				"Needs Review": map[string]interface{}{"meaning": "manual"},
				"Needs review": []interface{}{"automatic"},
				"other":        nil,
			},
		},
		"severity": {
			Type:         "score",
			Instructions: []interface{}{"Rate the impact"},
			Criteria:     []interface{}{"low", map[string]interface{}{"meaning": "medium"}, nil},
		},
	}
}

func tsPortDLMOptions() provider.DecisionCallOptions {
	return provider.DecisionCallOptions{
		State:         []provider.DecisionStatePart{{Type: "json", Value: providerutils.OrderedMap{Keys: []string{"text", "events"}, Vals: map[string]interface{}{"text": "test", "events": []interface{}{float64(1), nil}}}}},
		Questions:     tsPortDLMQuestions(),
		QuestionOrder: tsPortDLMQuestionOrder,
		CriteriaOrder: map[string][]string{"category": {"Needs Review", "Needs review", "other"}},
	}
}

type tsPortDLM struct {
	model  *ai.DecisionLanguageModel
	mock   *testutil.MockLanguageModel
	result *types.GenerateResult
	calls  []*provider.GenerateOptions
	ctxs   []context.Context
	genErr error
	onCall func()
}

func tsPortDLMSetup(t *testing.T, mutate func(*types.GenerateResult)) *tsPortDLM {
	t.Helper()
	in, out := int64(20), int64(12)
	s := &tsPortDLM{result: &types.GenerateResult{
		Text:             `{"q1":1.25,"q0":"c1"}`,
		FinishReason:     types.FinishReasonStop,
		Usage:            types.Usage{InputTokens: &in, OutputTokens: &out},
		Warnings:         []types.Warning{{Type: "other", Message: "test warning"}},
		ProviderMetadata: map[string]interface{}{"test": map[string]interface{}{"original": true}},
		ResponseMetadata: &types.ResponseMetadata{ID: "response", ModelID: "resolved", Headers: map[string]string{"x-request-id": "id"}, Body: map[string]interface{}{"raw": true}},
	}}
	if mutate != nil {
		mutate(s.result)
	}
	s.mock = &testutil.MockLanguageModel{ProviderName: "test.language", ModelName: "test-model", DoGenerateFunc: func(ctx context.Context, o *provider.GenerateOptions) (*types.GenerateResult, error) {
		s.calls = append(s.calls, o)
		s.ctxs = append(s.ctxs, ctx)
		if s.onCall != nil {
			s.onCall()
		}
		if s.genErr != nil {
			return nil, s.genErr
		}
		return s.result, nil
	}}
	model, err := ai.NewDecisionLanguageModel(ai.DecisionLanguageModelOptions{Model: s.mock, Provider: "test.decision"})
	if err != nil {
		t.Fatal(err)
	}
	s.model = model
	return s
}

func tsPortDLMText(text string) func(*types.GenerateResult) {
	return func(r *types.GenerateResult) { r.Text = text }
}

func tsPortDLMUserContent(t *testing.T, o *provider.GenerateOptions) []types.ContentPart {
	t.Helper()
	if len(o.Prompt.Messages) != 1 || o.Prompt.Messages[0].Role != types.RoleUser {
		t.Fatalf("messages = %+v", o.Prompt.Messages)
	}
	return o.Prompt.Messages[0].Content
}

func tsPortDLMIsText(p types.ContentPart, text string) bool {
	tc, ok := p.(types.TextContent)
	return ok && tc.Text == text
}

func tsPortDLMRubric(t *testing.T, o *provider.GenerateOptions) map[string]interface{} {
	t.Helper()
	first, ok := tsPortDLMUserContent(t, o)[0].(types.TextContent)
	if !ok {
		t.Fatal("first part is not text")
	}
	var rubric map[string]interface{}
	if err := json.Unmarshal([]byte(first.Text), &rubric); err != nil {
		t.Fatal(err)
	}
	return rubric
}

func tsPortDLMWantInvalidResponse(t *testing.T, err error) {
	t.Helper()
	var target *providererrors.InvalidResponseDataError
	if !errors.As(err, &target) {
		t.Fatalf("err = %v (%T), want InvalidResponseDataError", err, err)
	}
}

func tsPortDLMFlagOptions() provider.DecisionCallOptions {
	o := tsPortDLMOptions()
	o.Questions["flag"] = provider.DecisionQuestion{Type: "boolean", Instructions: "Yes?"}
	o.QuestionOrder = []string{"category", "severity", "flag"}
	return o
}

// TS: packages/provider-utils/src/decision-language-model.test.ts :: maps exact caller labels and fractional scores without inventing distributions
func TestTSPortDLMMapsExactLabelsAndFractionalScores(t *testing.T) {
	s := tsPortDLMSetup(t, nil)
	res, err := s.model.DoDecide(context.Background(), tsPortDLMOptions())
	if err != nil {
		t.Fatal(err)
	}
	if a := res.Answers["category"]; a.Type != "choice" || a.Choice != "Needs review" {
		t.Errorf("category = %+v", a)
	}
	if a := res.Answers["severity"]; a.Type != "score" || a.Score == nil || *a.Score != 1.25 {
		t.Errorf("severity = %+v", a)
	}
	if len(s.calls) != 1 {
		t.Errorf("model calls = %d, want 1", len(s.calls))
	}
}

// TS: packages/provider-utils/src/decision-language-model.test.ts :: accepts exact choice labels when an internal option code is not returned
func TestTSPortDLMAcceptsExactChoiceLabelsWithoutOptionCode(t *testing.T) {
	s := tsPortDLMSetup(t, tsPortDLMText(`{"q1":1.25,"q0":"Needs review"}`))
	res, err := s.model.DoDecide(context.Background(), tsPortDLMOptions())
	if err != nil {
		t.Fatal(err)
	}
	if a := res.Answers["category"]; a.Type != "choice" || a.Choice != "Needs review" {
		t.Errorf("category = %+v", a)
	}
	if a := res.Answers["severity"]; a.Type != "score" || a.Score == nil || *a.Score != 1.25 {
		t.Errorf("severity = %+v", a)
	}
}

// TS: packages/provider-utils/src/decision-language-model.test.ts :: prefers internal option codes over identical choice labels
func TestTSPortDLMPrefersOptionCodesOverIdenticalLabels(t *testing.T) {
	s := tsPortDLMSetup(t, tsPortDLMText(`{"q0":"c1"}`))
	res, err := s.model.DoDecide(context.Background(), provider.DecisionCallOptions{
		State: tsPortDLMOptions().State,
		Questions: map[string]provider.DecisionQuestion{"category": {
			Type: "choice", Instructions: map[string]interface{}{"task": []interface{}{"Pick the exact label"}},
			Criteria: map[string]interface{}{"c1": "first label", "other": "second label"},
		}},
		CriteriaOrder: map[string][]string{"category": {"c1", "other"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if a := res.Answers["category"]; a.Type != "choice" || a.Choice != "other" {
		t.Errorf("category = %+v, want the second option (code c1)", a)
	}
}

// TS: packages/provider-utils/src/decision-language-model.test.ts :: uses a portable flat schema with required fields and internal option codes
func TestTSPortDLMUsesPortableFlatSchemaAndInternalOptionCodes(t *testing.T) {
	s := tsPortDLMSetup(t, nil)
	if _, err := s.model.DoDecide(context.Background(), tsPortDLMOptions()); err != nil {
		t.Fatal(err)
	}
	call := s.calls[0]
	rf := call.ResponseFormat
	if rf == nil || rf.Type != "json" || rf.Name != "decision" {
		t.Fatalf("responseFormat = %+v", rf)
	}
	schema := rf.Schema.(map[string]interface{})
	props := schema["properties"].(map[string]interface{})
	if !reflect.DeepEqual(props["q0"], map[string]interface{}{"type": "string", "enum": []string{"c0", "c1", "c2"}}) {
		t.Errorf("q0 = %#v", props["q0"])
	}
	q1 := props["q1"].(map[string]interface{})
	if q1["type"] != "number" || !strings.Contains(q1["description"].(string), "0 to 2") || len(q1) != 2 {
		t.Errorf("q1 = %#v", q1)
	}
	if !reflect.DeepEqual(schema["required"], []string{"q0", "q1"}) || schema["additionalProperties"] != false || schema["type"] != "object" || len(props) != 2 {
		t.Errorf("schema = %#v", schema)
	}
	want := map[string]interface{}{"questions": map[string]interface{}{
		"q0": map[string]interface{}{
			"id": "category", "type": "choice",
			"instructions": map[string]interface{}{"task": []interface{}{"Pick the exact label"}},
			"criteria": map[string]interface{}{
				"c0": map[string]interface{}{"label": "Needs Review", "description": map[string]interface{}{"meaning": "manual"}},
				"c1": map[string]interface{}{"label": "Needs review", "description": []interface{}{"automatic"}},
				"c2": map[string]interface{}{"label": "other", "description": nil},
			},
		},
		"q1": map[string]interface{}{"id": "severity", "type": "score", "instructions": []interface{}{"Rate the impact"}, "criteria": []interface{}{"low", map[string]interface{}{"meaning": "medium"}, nil}},
	}}
	if got := tsPortDLMRubric(t, call); !reflect.DeepEqual(got, want) {
		t.Errorf("rubric = %#v\nwant %#v", got, want)
	}
	content := tsPortDLMUserContent(t, call)
	if !tsPortDLMIsText(content[1], "Shared state:") || !tsPortDLMIsText(content[2], `{"text":"test","events":[1,null]}`) {
		t.Errorf("state parts = %#v", content[1:])
	}
	if call.Temperature != nil || len(call.Tools) != 0 {
		t.Errorf("temperature = %v, tools = %v, want neither", call.Temperature, call.Tools)
	}
	if call.Reasoning == nil || *call.Reasoning != types.ReasoningNone {
		t.Errorf("reasoning = %v, want none", call.Reasoning)
	}
}

// TS: packages/provider-utils/src/decision-language-model.test.ts :: preserves usage, response, warnings, and provider metadata
func TestTSPortDLMPreservesUsageResponseWarningsAndProviderMetadata(t *testing.T) {
	// TS asserts identity (toBe) of warnings, response and providerMetadata; Go
	// compares values (the adapter builds its own DecisionResponseInfo).
	s := tsPortDLMSetup(t, nil)
	out, err := s.model.DoDecide(context.Background(), tsPortDLMOptions())
	if err != nil {
		t.Fatal(err)
	}
	if out.Usage == nil || out.Usage.InputTokens == nil || *out.Usage.InputTokens != 20 || out.Usage.OutputTokens == nil || *out.Usage.OutputTokens != 12 {
		t.Errorf("usage = %+v", out.Usage)
	}
	if !reflect.DeepEqual(out.Warnings, s.result.Warnings) {
		t.Errorf("warnings = %+v", out.Warnings)
	}
	if !reflect.DeepEqual(out.ProviderMetadata, s.result.ProviderMetadata) {
		t.Errorf("providerMetadata = %+v", out.ProviderMetadata)
	}
	r := out.Response
	if r == nil || r.ID != "response" || r.ModelID != "resolved" || r.Headers["x-request-id"] != "id" || !reflect.DeepEqual(r.Body, map[string]interface{}{"raw": true}) {
		t.Errorf("response = %+v", r)
	}
}

// TS: packages/provider-utils/src/decision-language-model.test.ts :: forwards cancellation, headers, and provider options unchanged
func TestTSPortDLMForwardsCancellationHeadersAndProviderOptions(t *testing.T) {
	s := tsPortDLMSetup(t, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	o := tsPortDLMOptions()
	o.Headers = map[string]string{"test": "header"}
	o.ProviderOptions = map[string]interface{}{"test": map[string]interface{}{"reasoning": "low"}}
	if _, err := s.model.DoDecide(ctx, o); err != nil {
		t.Fatal(err)
	}
	call := s.calls[0]
	if s.ctxs[0] != ctx {
		t.Error("the context (abortSignal) was not forwarded")
	}
	if call.Reasoning == nil || *call.Reasoning != types.ReasoningNone || !reflect.DeepEqual(call.Headers, o.Headers) || !reflect.DeepEqual(call.ProviderOptions, o.ProviderOptions) {
		t.Errorf("call = %+v", call)
	}
}

// TS: packages/provider-utils/src/decision-language-model.test.ts :: preserves Boolean P(true) %s without thresholding in a mixed decision
func TestTSPortDLMPreservesBooleanProbabilityInMixedDecision(t *testing.T) {
	for _, probability := range []float64{0, 0.02, 0.5, 0.98, 1} {
		s := tsPortDLMSetup(t, func(r *types.GenerateResult) {
			b, _ := json.Marshal(map[string]interface{}{"q2": probability, "q1": 1.25, "q0": "c1"})
			r.Text = string(b)
		})
		o := tsPortDLMFlagOptions()
		o.Questions["flag"] = provider.DecisionQuestion{
			Type:         "boolean",
			Instructions: `{"task":["Is a refund requested?"]}`,
			Criteria:     map[string]interface{}{"true": `{"meaning":"A refund is requested"}`, "false": `["No refund requested"]`},
		}
		res, err := s.model.DoDecide(context.Background(), o)
		if err != nil {
			t.Fatal(err)
		}
		if got := s.model.SupportedQuestionTypes(); !reflect.DeepEqual(got, []string{"choice", "score", "boolean"}) {
			t.Errorf("supportedQuestionTypes = %v", got)
		}
		if a := res.Answers["category"]; a.Type != "choice" || a.Choice != "Needs review" {
			t.Errorf("category = %+v", a)
		}
		if a := res.Answers["severity"]; a.Type != "score" || a.Score == nil || *a.Score != 1.25 {
			t.Errorf("severity = %+v", a)
		}
		if a := res.Answers["flag"]; a.Type != "boolean" || a.Probability == nil || *a.Probability != probability {
			t.Errorf("flag = %+v, want probability %v", a, probability)
		}
		if len(s.calls) != 1 {
			t.Fatalf("model calls = %d", len(s.calls))
		}
		call := s.calls[0]
		schema := call.ResponseFormat.Schema.(map[string]interface{})
		q2 := schema["properties"].(map[string]interface{})["q2"].(map[string]interface{})
		if q2["type"] != "number" || !strings.Contains(q2["description"].(string), "probability") {
			t.Errorf("q2 = %#v", q2)
		}
		if _, has := q2["minimum"]; has {
			t.Error("q2 has minimum")
		}
		if _, has := q2["maximum"]; has {
			t.Error("q2 has maximum")
		}
		if !reflect.DeepEqual(schema["required"], []string{"q0", "q1", "q2"}) {
			t.Errorf("required = %v", schema["required"])
		}
		wantQ2 := map[string]interface{}{"id": "flag", "type": "boolean", "instructions": `{"task":["Is a refund requested?"]}`,
			"criteria": map[string]interface{}{"true": `{"meaning":"A refund is requested"}`, "false": `["No refund requested"]`}}
		if got := tsPortDLMRubric(t, call)["questions"].(map[string]interface{})["q2"]; !reflect.DeepEqual(got, wantQ2) {
			t.Errorf("q2 rubric = %#v", got)
		}
		if !strings.Contains(call.Prompt.System, "not confidence in whichever outcome") {
			t.Errorf("system prompt lacks the P(true) statement: %q", call.Prompt.System)
		}
	}
}

// TS: packages/provider-utils/src/decision-language-model.test.ts :: supports Boolean questions without criteria
func TestTSPortDLMSupportsBooleanQuestionsWithoutCriteria(t *testing.T) {
	s := tsPortDLMSetup(t, tsPortDLMText(`{"q0":0.25}`))
	res, err := s.model.DoDecide(context.Background(), provider.DecisionCallOptions{
		State:     []provider.DecisionStatePart{{Type: "text", Text: "test"}},
		Questions: map[string]provider.DecisionQuestion{"flag": {Type: "boolean", Instructions: "Yes?"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Answers) != 1 || res.Answers["flag"].Type != "boolean" || res.Answers["flag"].Probability == nil || *res.Answers["flag"].Probability != 0.25 {
		t.Fatalf("answers = %+v", res.Answers)
	}
}

// TS: packages/provider-utils/src/decision-language-model.test.ts :: rejects invalid Boolean probability %s without returning partial answers
func TestTSPortDLMRejectsInvalidBooleanProbability(t *testing.T) {
	for _, value := range []string{"-0.01", "1.01", "1e999", "-1e999", "null", "true", "false", `"0.5"`, "{}", "[]"} {
		t.Run(value, func(t *testing.T) {
			s := tsPortDLMSetup(t, tsPortDLMText(`{"q0":"c1","q1":1.25,"q2":`+value+`}`))
			res, err := s.model.DoDecide(context.Background(), tsPortDLMFlagOptions())
			tsPortDLMWantInvalidResponse(t, err)
			if res != nil {
				t.Fatalf("partial answers returned: %+v", res)
			}
		})
	}
}

// TS: packages/provider-utils/src/decision-language-model.test.ts :: rejects missing or extra answers for mixed Boolean decisions: %s
func TestTSPortDLMRejectsMissingOrExtraAnswersForMixedBooleanDecisions(t *testing.T) {
	for _, text := range []string{`{"q0":"c1","q1":1.25}`, `{"q0":"c1","q1":1.25,"q2":0.5,"extra":0.5}`} {
		t.Run(text, func(t *testing.T) {
			s := tsPortDLMSetup(t, tsPortDLMText(text))
			_, err := s.model.DoDecide(context.Background(), tsPortDLMFlagOptions())
			tsPortDLMWantInvalidResponse(t, err)
		})
	}
}

// TS: packages/provider-utils/src/decision-language-model.test.ts :: rejects %s even with valid JSON
func TestTSPortDLMRejectsNonStopFinishReasonsWithValidJSON(t *testing.T) {
	for _, reason := range []types.FinishReason{types.FinishReasonLength, types.FinishReasonContentFilter, types.FinishReasonToolCalls, types.FinishReasonError, types.FinishReasonOther} {
		t.Run(string(reason), func(t *testing.T) {
			s := tsPortDLMSetup(t, func(r *types.GenerateResult) { r.FinishReason = reason; r.RawFinishReason = "raw" })
			_, err := s.model.DoDecide(context.Background(), tsPortDLMOptions())
			tsPortDLMWantInvalidResponse(t, err)
		})
	}
}

// TS: packages/provider-utils/src/decision-language-model.test.ts :: rejects malformed decision output %s
func TestTSPortDLMRejectsMalformedDecisionOutput(t *testing.T) {
	for _, text := range []string{
		"", "not JSON", "```json\n{}\n```", "null", "[]", "{}", `{"q0":"c1"}`,
		`{"q0":"c1","q1":1,"extra":true}`, `{"q0":"C1","q1":1}`, `{"q0":"c01","q1":1}`, `{"q0":"c3","q1":1}`,
		`{"q0":1,"q1":1}`, `{"q0":"c1","q1":"1"}`, `{"q0":"c1","q1":-0.01}`, `{"q0":"c1","q1":2.01}`,
		`{"q0":"c1","q1":1e999}`, `{"q0":"c1","q1":null}`, `{"q0":"c1","q1":1,"__proto__":{}}`,
	} {
		t.Run(text, func(t *testing.T) {
			s := tsPortDLMSetup(t, tsPortDLMText(text))
			_, err := s.model.DoDecide(context.Background(), tsPortDLMOptions())
			tsPortDLMWantInvalidResponse(t, err)
		})
	}
}

// TS: packages/provider-utils/src/decision-language-model.test.ts :: joins text parts and ignores reasoning
func TestTSPortDLMJoinsTextPartsAndIgnoresReasoning(t *testing.T) {
	s := tsPortDLMSetup(t, func(r *types.GenerateResult) {
		r.Text = ""
		r.Content = []types.ContentPart{
			types.ReasoningContent{Text: "internal"},
			types.TextContent{Text: `{"q0":"c1",`},
			types.TextContent{Text: `"q1":1}`},
		}
	})
	res, err := s.model.DoDecide(context.Background(), tsPortDLMOptions())
	if err != nil {
		t.Fatal(err)
	}
	if a := res.Answers["severity"]; a.Type != "score" || a.Score == nil || *a.Score != 1 {
		t.Fatalf("severity = %+v", a)
	}
}

// TS: packages/provider-utils/src/decision-language-model.test.ts :: preserves unusual IDs without using them as schema property names
func TestTSPortDLMPreservesUnusualIDsWithoutUsingThemAsSchemaPropertyNames(t *testing.T) {
	// Go maps carry no key order, so QuestionOrder gives it and the answers are
	// checked as a set; TS asserts Object.keys order and own-property __proto__.
	s := tsPortDLMSetup(t, nil)
	q := tsPortDLMQuestions()
	o := tsPortDLMOptions()
	o.Questions = map[string]provider.DecisionQuestion{"__proto__": q["category"], "a.b [✓]": q["severity"]}
	o.QuestionOrder = []string{"__proto__", "a.b [✓]"}
	o.CriteriaOrder = map[string][]string{"__proto__": {"Needs Review", "Needs review", "other"}}
	res, err := s.model.DoDecide(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Answers) != 2 {
		t.Fatalf("answers = %+v", res.Answers)
	}
	if _, ok := res.Answers["__proto__"]; !ok {
		t.Error("answer __proto__ missing")
	}
	if _, ok := res.Answers["a.b [✓]"]; !ok {
		t.Error("answer a.b [✓] missing")
	}
	props := s.calls[0].ResponseFormat.Schema.(map[string]interface{})["properties"].(map[string]interface{})
	if _, ok := props["q0"]; !ok || len(props) != 2 {
		t.Errorf("schema properties = %#v", props)
	}
}

// TS: packages/provider-utils/src/decision-language-model.test.ts :: does not retry or wrap language-model errors
func TestTSPortDLMDoesNotRetryOrWrapLanguageModelErrors(t *testing.T) {
	s := tsPortDLMSetup(t, nil)
	failure := providererrors.NewProviderError("test", 429, "", "retry later", nil)
	s.genErr = failure
	_, err := s.model.DoDecide(context.Background(), tsPortDLMOptions())
	if err != error(failure) {
		t.Fatalf("err = %#v, want the model's own error", err)
	}
	if len(s.calls) != 1 {
		t.Fatalf("model calls = %d, want 1", len(s.calls))
	}
}

// TS: packages/provider-utils/src/decision-language-model.test.ts :: rejects pre-aborted requests without invoking the model
func TestTSPortDLMRejectsPreAbortedRequestsWithoutInvokingTheModel(t *testing.T) {
	s := tsPortDLMSetup(t, nil)
	reason := errors.New("abort")
	ctx, cancel := context.WithCancelCause(context.Background())
	cancel(reason)
	_, err := s.model.DoDecide(ctx, tsPortDLMOptions())
	if err != reason {
		t.Fatalf("err = %v, want the abort reason", err)
	}
	if len(s.calls) != 0 {
		t.Fatalf("model calls = %d, want 0", len(s.calls))
	}
}

// TS: packages/provider-utils/src/decision-language-model.test.ts :: checks cancellation after the model returns
func TestTSPortDLMChecksCancellationAfterTheModelReturns(t *testing.T) {
	s := tsPortDLMSetup(t, nil)
	reason := errors.New("abort")
	ctx, cancel := context.WithCancelCause(context.Background())
	s.onCall = func() { cancel(reason) }
	_, err := s.model.DoDecide(ctx, tsPortDLMOptions())
	if err != reason {
		t.Fatalf("err = %v, want the abort reason", err)
	}
}

// TS: packages/provider-utils/src/decision-language-model.test.ts :: rejects invalid rubric shapes before model I/O
func TestTSPortDLMRejectsInvalidRubricShapesBeforeModelIO(t *testing.T) {
	q := tsPortDLMQuestions()
	for name, questions := range map[string]map[string]provider.DecisionQuestion{
		"no questions":          {},
		"choice with no option": {"category": {Type: "choice", Instructions: q["category"].Instructions, Criteria: map[string]interface{}{}}},
		"score with one level":  {"severity": {Type: "score", Instructions: q["severity"].Instructions, Criteria: []interface{}{"only"}}},
	} {
		t.Run(name, func(t *testing.T) {
			s := tsPortDLMSetup(t, nil)
			_, err := s.model.DoDecide(context.Background(), provider.DecisionCallOptions{State: []provider.DecisionStatePart{{Type: "text", Text: "text"}}, Questions: questions})
			var target *providererrors.InvalidArgumentError
			if !errors.As(err, &target) {
				t.Fatalf("err = %v (%T), want InvalidArgumentError", err, err)
			}
			if len(s.calls) != 0 {
				t.Fatalf("model calls = %d, want 0", len(s.calls))
			}
		})
	}
}

// TS: packages/provider-utils/src/decision-language-model.test.ts :: sends images as files and preserves state part order in the prompt
func TestTSPortDLMSendsImagesAsFilesAndPreservesStatePartOrder(t *testing.T) {
	s := tsPortDLMSetup(t, nil)
	image := &types.FileContent{MediaType: "image/png", Data: []byte{1, 2}}
	_, err := s.model.DoDecide(context.Background(), provider.DecisionCallOptions{
		Questions:     tsPortDLMQuestions(),
		QuestionOrder: tsPortDLMQuestionOrder,
		State: []provider.DecisionStatePart{
			{Type: "text", Text: "Inspect."},
			{Type: "file", File: image},
			{Type: "json", Value: []interface{}{float64(1), nil}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	content := tsPortDLMUserContent(t, s.calls[0])
	if len(content) != 5 {
		t.Fatalf("content = %#v", content)
	}
	if first, ok := content[0].(types.TextContent); !ok || !strings.Contains(first.Text, `"questions"`) {
		t.Errorf("content[0] = %#v", content[0])
	}
	if !tsPortDLMIsText(content[1], "Shared state:") || !tsPortDLMIsText(content[2], "Inspect.") || !tsPortDLMIsText(content[4], "[1,null]") {
		t.Errorf("content = %#v", content)
	}
	if f, ok := content[3].(types.FileContent); !ok || f.MediaType != "image/png" || string(f.Data) != string([]byte{1, 2}) {
		t.Errorf("content[3] = %#v, want the image file part", content[3])
	}
}

// TS: packages/provider-utils/src/decision-language-model.test.ts :: rejects unsupported media before generating a decision
func TestTSPortDLMRejectsUnsupportedMediaBeforeGenerating(t *testing.T) {
	s := tsPortDLMSetup(t, nil)
	_, err := s.model.DoDecide(context.Background(), provider.DecisionCallOptions{
		Questions:     tsPortDLMQuestions(),
		QuestionOrder: tsPortDLMQuestionOrder,
		State:         []provider.DecisionStatePart{{Type: "file", File: &types.FileContent{MediaType: "audio/wav", Data: []byte("AAAA")}}},
	})
	var target *providererrors.UnsupportedFunctionalityError
	if !errors.As(err, &target) {
		t.Fatalf("err = %v (%T), want UnsupportedFunctionalityError", err, err)
	}
	if len(s.calls) != 0 {
		t.Fatalf("model calls = %d, want 0", len(s.calls))
	}
}

// TS: packages/provider-utils/src/decision-language-model.test.ts :: includes criteria-only questions in the model prompt with %j
func TestTSPortDLMIncludesCriteriaOnlyQuestionsInTheModelPrompt(t *testing.T) {
	// Input difference: TS distinguishes `instructions: undefined` and `instructions: null`
	// (null stays in the prompt as "instructions": null); Go has one nil, which is
	// omitted. The {} and undefined variants are asserted, the null variant is not.
	for _, variant := range []string{"absent", "undefined"} {
		t.Run(variant, func(t *testing.T) {
			s := tsPortDLMSetup(t, tsPortDLMText(`{"q0":"c0","q1":0.75,"q2":0.8}`))
			questions := map[string]provider.DecisionQuestion{
				"category": {Type: "choice", Criteria: map[string]interface{}{"billing": []interface{}{"Charges"}, "other": nil}},
				"severity": {Type: "score", Criteria: []interface{}{"Low", "High"}},
				"refund":   {Type: "boolean", Criteria: map[string]interface{}{"true": map[string]interface{}{"intent": "Refund"}}},
			}
			o := tsPortDLMOptions()
			o.Questions = questions
			o.QuestionOrder = []string{"category", "severity", "refund"}
			o.CriteriaOrder = map[string][]string{"category": {"billing", "other"}}
			res, err := s.model.DoDecide(context.Background(), o)
			if err != nil {
				t.Fatal(err)
			}
			if a := res.Answers["category"]; a.Choice != "billing" {
				t.Errorf("category = %+v", a)
			}
			if a := res.Answers["severity"]; a.Score == nil || *a.Score != 0.75 {
				t.Errorf("severity = %+v", a)
			}
			if a := res.Answers["refund"]; a.Probability == nil || *a.Probability != 0.8 {
				t.Errorf("refund = %+v", a)
			}
			want := map[string]interface{}{"questions": map[string]interface{}{
				"q0": map[string]interface{}{"id": "category", "type": "choice", "criteria": map[string]interface{}{
					"c0": map[string]interface{}{"label": "billing", "description": []interface{}{"Charges"}},
					"c1": map[string]interface{}{"label": "other", "description": nil},
				}},
				"q1": map[string]interface{}{"id": "severity", "type": "score", "criteria": []interface{}{"Low", "High"}},
				"q2": map[string]interface{}{"id": "refund", "type": "boolean", "criteria": map[string]interface{}{"true": map[string]interface{}{"intent": "Refund"}}},
			}}
			if got := tsPortDLMRubric(t, s.calls[0]); !reflect.DeepEqual(got, want) {
				t.Errorf("rubric = %#v\nwant %#v", got, want)
			}
		})
	}
}

// TS: packages/provider-utils/src/decision-language-model.test.ts :: forwards maxOutputTokens to the language model: %s
func TestTSPortDLMForwardsMaxOutputTokens(t *testing.T) {
	one, many := 1, 512
	for name, v := range map[string]*int{"undefined": nil, "1": &one, "512": &many} {
		t.Run(name, func(t *testing.T) {
			s := tsPortDLMSetup(t, nil)
			o := tsPortDLMOptions()
			o.MaxOutputTokens = v
			if _, err := s.model.DoDecide(context.Background(), o); err != nil {
				t.Fatal(err)
			}
			got := s.calls[0].MaxTokens
			if (got == nil) != (v == nil) || (got != nil && *got != *v) {
				t.Fatalf("maxTokens = %v, want %v", got, v)
			}
		})
	}
}

// TS: packages/provider-utils/src/decision-language-model.test.ts :: forwards reasoning and defaults to none when omitted: %s
func TestTSPortDLMForwardsReasoningAndDefaultsToNone(t *testing.T) {
	for _, name := range []string{"", "provider-default", "none", "minimal", "low", "medium", "high", "xhigh", "max"} {
		t.Run("reasoning="+name, func(t *testing.T) {
			s := tsPortDLMSetup(t, nil)
			o := tsPortDLMOptions()
			n := 512
			o.MaxOutputTokens = &n
			want := types.ReasoningNone
			if name != "" {
				level := types.ReasoningLevel(name)
				o.Reasoning = &level
				want = level
			}
			if _, err := s.model.DoDecide(context.Background(), o); err != nil {
				t.Fatal(err)
			}
			call := s.calls[0]
			if call.Reasoning == nil || *call.Reasoning != want || call.MaxTokens == nil || *call.MaxTokens != 512 {
				t.Fatalf("call = reasoning %v, maxTokens %v; want %v, 512", call.Reasoning, call.MaxTokens, want)
			}
		})
	}
}
