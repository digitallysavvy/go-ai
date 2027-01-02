package ai

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func codexDecideModel(result *provider.DecisionResult) *mockDecisionModel {
	return &mockDecisionModel{
		providerName: "mock-provider",
		modelID:      "mock-model-id",
		doDecide: func(context.Context, provider.DecisionCallOptions) (*provider.DecisionResult, error) {
			return result, nil
		},
	}
}

func codexDecideResult(answers map[string]provider.DecisionAnswer) *provider.DecisionResult {
	return &provider.DecisionResult{Answers: answers, Warnings: []types.Warning{}}
}

func codexDecideEqual(t *testing.T, field string, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s = %#v, want %#v", field, got, want)
	}
}

// TS: packages/ai/src/decide/decide.test.ts :: decides answers to mixed questions in one call and preserves distributions and metadata
func TestCodexDecideMixedAnswers(t *testing.T) {
	warnings := []types.Warning{{Type: "other", Message: "Provider note"}}
	response := DecideResponse{
		ID: "response", Timestamp: time.Date(2026, 9, 16, 12, 0, 0, 0, time.UTC),
		ModelID: "actual-model", Headers: map[string]string{"x-request-id": "request"},
		Body: map[string]any{"raw": true},
	}
	metadata := map[string]any{"test": map[string]any{"confidence": 0.8}}
	input, output, total := 30, 4, 34
	mock := codexDecideModel(&provider.DecisionResult{
		Answers: decisionAnswersFixture(), Warnings: warnings, ProviderMetadata: metadata,
		Usage: &provider.DecisionUsage{InputTokens: &input, OutputTokens: &output},
		Response: &provider.DecisionResponseInfo{
			ID: response.ID, Timestamp: response.Timestamp, ModelID: response.ModelID,
			Headers: response.Headers, Body: response.Body,
		},
	})
	var mu sync.Mutex
	var logged []LogWarningsOptions
	SetLogWarnings(func(entry LogWarningsOptions) {
		mu.Lock()
		defer mu.Unlock()
		logged = append(logged, entry)
	})
	t.Cleanup(func() { SetLogWarnings(nil) })

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var modelContext context.Context
	original := mock.doDecide
	mock.doDecide = func(c context.Context, opts provider.DecisionCallOptions) (*provider.DecisionResult, error) {
		modelContext = c
		return original(c, opts)
	}
	state := map[string]any{"message": "refund", "history": []any{"hello"}}
	questions := decisionQuestionsFixture()
	options := map[string]any{"test": map[string]any{"option": true}}
	result, err := ExperimentalDecide(ctx, DecideOptions{
		Model: mock, State: state, Questions: questions,
		Headers: map[string]string{"custom": "value"}, ProviderOptions: options,
	})
	if err != nil || len(mock.calls) != 1 {
		t.Fatalf("decide: %v, calls = %d, want one successful call", err, len(mock.calls))
	}
	call := mock.calls[0]
	userAgent := call.Headers["user-agent"]
	if !strings.Contains(userAgent, "ai/") {
		t.Errorf("user-agent = %q, want ai/ version suffix", userAgent)
	}
	codexDecideEqual(t, "headers", call.Headers, map[string]string{"custom": "value", "user-agent": userAgent})
	codexDecideEqual(t, "state", call.State, []provider.DecisionStatePart{provider.DecisionJSONPart(state)})
	codexDecideEqual(t, "questions", call.Questions, questions)
	codexDecideEqual(t, "provider options", call.ProviderOptions, options)
	if modelContext == nil || modelContext.Done() != ctx.Done() {
		t.Error("provider did not receive the caller's cancellation signal")
	}
	codexDecideEqual(t, "answers", result.Answers, decisionAnswersFixture())
	codexDecideEqual(t, "usage", result.Usage, DecideUsage{InputTokens: &input, OutputTokens: &output, TotalTokens: &total})
	codexDecideEqual(t, "provider metadata", result.ProviderMetadata, metadata)
	codexDecideEqual(t, "response", result.Response, response)
	codexDecideEqual(t, "warnings", result.Warnings, warnings)
	mu.Lock()
	defer mu.Unlock()
	codexDecideEqual(t, "warning logger", logged, []LogWarningsOptions{{Warnings: warnings, Provider: mock.Provider(), Model: mock.ModelID()}})
}

// TS: packages/ai/src/decide/decide.test.ts :: allows choice and score without distributions, with unknown usage left unknown
func TestCodexDecideOptionalDistributions(t *testing.T) {
	answers := decisionAnswersFixture()
	answers["topic"] = provider.DecisionAnswer{Type: "choice", Choice: "support"}
	answers["severity"] = provider.DecisionAnswer{Type: "score", Score: ptrFloat(1.4)}
	model := codexDecideModel(codexDecideResult(answers))
	result, err := ExperimentalDecide(t.Context(), DecideOptions{Model: model, State: "", Questions: decisionQuestionsFixture()})
	if err != nil {
		t.Fatal(err)
	}
	if result.Answers["topic"].Probabilities != nil || result.Answers["severity"].Probabilities != nil {
		t.Errorf("expected both distributions to be absent, got %#v", result.Answers)
	}
	codexDecideEqual(t, "usage", result.Usage, DecideUsage{})
	if result.Response.Timestamp.IsZero() {
		t.Error("default timestamp is absent")
	}
	codexDecideEqual(t, "response", result.Response, DecideResponse{Timestamp: result.Response.Timestamp, ModelID: "mock-model-id"})
}

// TS: packages/ai/src/decide/decide.test.ts :: rejects unsupported types before deciding any answer
func TestCodexDecideUnsupportedQuestionType(t *testing.T) {
	model := codexDecideModel(codexDecideResult(decisionAnswersFixture()))
	model.supportedTypes = []string{"choice", "score"}
	for range 2 {
		_, err := ExperimentalDecide(t.Context(), DecideOptions{Model: model, State: "refund", Questions: decisionQuestionsFixture()})
		var unsupported *providererrors.DecisionUnsupportedQuestionTypeError
		if !errors.As(err, &unsupported) {
			t.Fatalf("expected AI_DecisionUnsupportedQuestionTypeError, got %v", err)
		}
		codexDecideEqual(t, "unsupported type details", unsupported, &providererrors.DecisionUnsupportedQuestionTypeError{
			QuestionID: "refund", QuestionType: "boolean", Provider: "mock-provider", ModelID: "mock-model-id",
		})
	}
	if len(model.calls) != 0 {
		t.Errorf("provider called %d times", len(model.calls))
	}
}

// TS: packages/ai/src/decide/decide.test.ts :: rejects refused questions with a refusal error without retrying (%s)
func TestCodexDecideRefusedQuestions(t *testing.T) {
	for _, refused := range [][]string{{"topic"}, {"severity"}, {"refund"}, {"topic", "refund"}} {
		t.Run(strings.Join(refused, "+"), func(t *testing.T) {
			answers := decisionAnswersFixture()
			for _, id := range refused {
				answers[id] = provider.DecisionAnswer{Type: "refusal"}
			}
			model := codexDecideModel(codexDecideResult(answers))
			_, err := ExperimentalDecide(t.Context(), DecideOptions{
				Model: model, State: "", Questions: decisionQuestionsFixture(), QuestionOrder: []string{"topic", "severity", "refund"},
			})
			var refusal *providererrors.DecisionRefusalError
			if !errors.As(err, &refusal) {
				t.Fatalf("expected a DecisionRefusalError, got %v", err)
			}
			codexDecideEqual(t, "refusal details", refusal, &providererrors.DecisionRefusalError{
				QuestionIDs: refused, Provider: "mock-provider", ModelID: "mock-model-id",
			})
			if len(model.calls) != 1 {
				t.Errorf("provider called %d times, want one", len(model.calls))
			}
		})
	}
}

type codexDecideUnsupportedVersion struct{ *mockDecisionModel }

func (codexDecideUnsupportedVersion) SpecificationVersion() string { return "v99" }

// TS: packages/ai/src/decide/decide.test.ts :: rejects an unsupported model version
func TestCodexDecideUnsupportedModelVersion(t *testing.T) {
	model := codexDecideUnsupportedVersion{codexDecideModel(codexDecideResult(decisionAnswersFixture()))}
	_, err := ExperimentalDecide(t.Context(), DecideOptions{Model: model, State: "text", Questions: decisionQuestionsFixture()})
	var version *UnsupportedModelVersionError
	if !errors.As(err, &version) {
		t.Fatalf("expected UnsupportedModelVersionError, got %v", err)
	}
	if len(model.calls) != 0 {
		t.Errorf("provider called %d times", len(model.calls))
	}
}

// TS: packages/ai/src/decide/decide.test.ts :: input validation > accepts criteria-only questions with %j and forwards them unchanged
func TestCodexDecideCriteriaOnly(t *testing.T) {
	questions := decisionQuestionsFixture()
	for key, question := range questions {
		question.Instructions = nil // Omitted, undefined, and null all map to nil.
		questions[key] = question
	}
	model := codexDecideModel(codexDecideResult(decisionAnswersFixture()))
	result, err := ExperimentalDecide(t.Context(), DecideOptions{Model: model, State: "text", Questions: questions})
	if err != nil || len(model.calls) < 1 {
		t.Fatalf("decide: %v, calls = %d", err, len(model.calls))
	}
	codexDecideEqual(t, "answers", result.Answers, decisionAnswersFixture())
	if reflect.ValueOf(model.calls[0].Questions).Pointer() != reflect.ValueOf(questions).Pointer() {
		t.Error("provider did not receive the original questions map")
	}
}

// TS: packages/ai/src/decide/decide.test.ts :: input validation > accepts a single Boolean criterion: %j
func TestCodexDecideSingleBooleanCriterion(t *testing.T) {
	for key, criteria := range map[string]map[string]any{
		"true":  {"true": []any{"Refund requested"}},
		"false": {"false": map[string]any{"intent": "Status inquiry"}},
	} {
		t.Run(key, func(t *testing.T) {
			model := codexDecideModel(codexDecideResult(map[string]provider.DecisionAnswer{"refund": decisionAnswersFixture()["refund"]}))
			questions := map[string]provider.DecisionQuestion{"refund": {Type: "boolean", Criteria: criteria}}
			result, err := ExperimentalDecide(t.Context(), DecideOptions{Model: model, State: "text", Questions: questions})
			if err != nil || result == nil {
				t.Fatalf("expected a result, got %v, %v", result, err)
			}
		})
	}
}

// TS: packages/ai/src/decide/decide.test.ts :: input validation > rejects Boolean questions without instructions or a described criterion: %j
func TestCodexDecideMissingBooleanCriterion(t *testing.T) {
	// Go nil represents all three TS instruction states, and both absent and null criteria.
	model := codexDecideModel(codexDecideResult(decisionAnswersFixture()))
	for _, criteria := range []any{nil, map[string]any{}, map[string]any{"true": nil}, map[string]any{"false": nil}, map[string]any{"true": nil, "false": nil}} {
		questions := map[string]provider.DecisionQuestion{"refund": {Type: "boolean", Criteria: criteria}}
		_, err := ExperimentalDecide(t.Context(), DecideOptions{Model: model, State: "text", Questions: questions})
		var invalid *providererrors.InvalidArgumentError
		if !errors.As(err, &invalid) {
			t.Errorf("criteria %#v: expected InvalidArgumentError, got %v", criteria, err)
		}
	}
	if len(model.calls) != 0 {
		t.Errorf("provider called %d times", len(model.calls))
	}
}

// TS: packages/ai/src/decide/decide.test.ts :: input validation > forwards null Boolean criteria with instructions
func TestCodexDecideNullBooleanCriteria(t *testing.T) {
	questions := map[string]provider.DecisionQuestion{"refund": {Type: "boolean", Instructions: "Refund?", Criteria: nil}}
	answers := map[string]provider.DecisionAnswer{"refund": decisionAnswersFixture()["refund"]}
	model := codexDecideModel(codexDecideResult(answers))
	result, err := ExperimentalDecide(t.Context(), DecideOptions{Model: model, State: "text", Questions: questions})
	if err != nil || len(model.calls) < 1 {
		t.Fatalf("decide: %v, calls = %d", err, len(model.calls))
	}
	if reflect.ValueOf(model.calls[0].Questions).Pointer() != reflect.ValueOf(questions).Pointer() {
		t.Error("provider did not receive the original questions map")
	}
	codexDecideEqual(t, "answers", result.Answers, answers)
}

// TS: packages/ai/src/decide/decide.test.ts :: input validation > allows repeated JSON references without treating them as cycles
func TestCodexDecideRepeatedJSONReferences(t *testing.T) {
	shared := map[string]any{"text": "hello"}
	model := codexDecideModel(codexDecideResult(decisionAnswersFixture()))
	result, err := ExperimentalDecide(t.Context(), DecideOptions{
		Model: model, State: []provider.DecisionStatePart{provider.DecisionJSONPart([]any{shared, shared})}, Questions: decisionQuestionsFixture(),
	})
	if err != nil || result == nil {
		t.Fatalf("expected a result, got %v, %v", result, err)
	}
}

// TS: packages/ai/src/decide/decide.test.ts :: response validation > accepts native rounded scores without rewriting probabilities or scores
func TestCodexDecideRoundedScore(t *testing.T) {
	answers := decisionAnswersFixture()
	answers["severity"] = provider.DecisionAnswer{
		Type: "score", Score: ptrFloat(0.97), Probabilities: map[string]float64{"0": 0.13, "1": 0.76, "2": 0.11},
	}
	precision := 2
	rounding := &provider.DecisionRounding{ProbabilityDecimals: &precision, ScoreDecimals: &precision}
	response := codexDecideResult(answers)
	response.Rounding = rounding
	options := DecideOptions{Model: codexDecideModel(response), State: "text", Questions: decisionQuestionsFixture()}
	result, err := ExperimentalDecide(t.Context(), options)
	if err != nil {
		t.Fatal(err)
	}
	want := decisionAnswersFixture()
	want["severity"] = provider.DecisionAnswer{Type: "score", Score: ptrFloat(0.97), Probabilities: map[string]float64{"0": 0.13, "1": 0.76, "2": 0.11}}
	codexDecideEqual(t, "answers", result.Answers, want)
	codexDecideEqual(t, "rounding", result.Rounding, rounding)
	options.Model = codexDecideModel(codexDecideResult(want))
	_, err = ExperimentalDecide(t.Context(), options)
	var invalid *providererrors.InvalidResponseDataError
	if !errors.As(err, &invalid) {
		t.Errorf("expected InvalidResponseDataError without rounding metadata, got %v", err)
	}
}

// TS: packages/ai/src/decide/decide.test.ts :: response validation > accepts a rounded distribution sum but rejects errors beyond declared precision
func TestCodexDecideRoundedDistributionSum(t *testing.T) {
	precision := 2
	run := func(score float64) (*DecideResult, error) {
		answers := decisionAnswersFixture()
		answers["severity"] = provider.DecisionAnswer{
			Type: "score", Score: &score, Probabilities: map[string]float64{"0": 0.33, "1": 0.33, "2": 0.33},
		}
		response := codexDecideResult(answers)
		response.Rounding = &provider.DecisionRounding{ProbabilityDecimals: &precision, ScoreDecimals: &precision}
		return ExperimentalDecide(t.Context(), DecideOptions{
			Model: codexDecideModel(response), State: "text", Questions: decisionQuestionsFixture(),
		})
	}
	if result, err := run(1); err != nil || result == nil {
		t.Errorf("rounded distribution sum: expected a result, got %v, %v", result, err)
	}
	_, err := run(1.5)
	var invalid *providererrors.InvalidResponseDataError
	if !errors.As(err, &invalid) {
		t.Errorf("invalid score beyond precision: expected InvalidResponseDataError, got %v", err)
	}
}

// TS: packages/ai/src/decide/decide.test.ts :: response validation > accepts a selected choice within the declared probability rounding
func TestCodexDecideRoundedChoice(t *testing.T) {
	questions := decisionQuestionsFixture()
	topic := questions["topic"]
	topic.Criteria = map[string]any{"billing": nil, "support": nil, "other": nil}
	questions["topic"] = topic
	answers := func() map[string]provider.DecisionAnswer {
		result := decisionAnswersFixture()
		result["topic"] = provider.DecisionAnswer{
			Type: "choice", Choice: "support", Probabilities: map[string]float64{"billing": 0.44, "support": 0.43, "other": 0.13},
		}
		return result
	}
	precision := 2
	response := codexDecideResult(answers())
	response.Rounding = &provider.DecisionRounding{ProbabilityDecimals: &precision}
	result, err := ExperimentalDecide(t.Context(), DecideOptions{Model: codexDecideModel(response), State: "text", Questions: questions})
	if err != nil {
		t.Fatal(err)
	}
	codexDecideEqual(t, "answers", result.Answers, answers())
}

// TS: packages/ai/src/decide/decide.test.ts :: response validation > accepts rounding within tolerance without modifying the distribution
func TestCodexDecideDistributionTolerance(t *testing.T) {
	answers := decisionAnswersFixture()
	answers["severity"] = provider.DecisionAnswer{
		Type: "score", Score: ptrFloat(1), Probabilities: map[string]float64{"0": 0.3333333, "1": 0.3333333, "2": 0.3333333},
	}
	model := codexDecideModel(codexDecideResult(answers))
	result, err := ExperimentalDecide(t.Context(), DecideOptions{Model: model, State: "text", Questions: decisionQuestionsFixture()})
	if err != nil {
		t.Fatal(err)
	}
	codexDecideEqual(t, "probabilities", result.Answers["severity"].Probabilities, map[string]float64{"0": 0.3333333, "1": 0.3333333, "2": 0.3333333})
}

// TS: packages/ai/src/decide/decide.test.ts :: response validation > handles question and option keys that match object prototype properties
func TestCodexDecidePrototypeKeys(t *testing.T) {
	questions := map[string]provider.DecisionQuestion{
		"__proto__": {Type: "choice", Instructions: "Which?", Criteria: map[string]any{"__proto__": nil, "constructor": nil}},
	}
	model := codexDecideModel(codexDecideResult(map[string]provider.DecisionAnswer{"__proto__": {Type: "choice", Choice: "__proto__"}}))
	result, err := ExperimentalDecide(t.Context(), DecideOptions{Model: model, State: "text", Questions: questions})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Answers) != 1 {
		t.Fatalf("expected one answer, got %#v", result.Answers)
	}
	if _, ok := result.Answers["__proto__"]; !ok {
		t.Errorf("expected __proto__ answer, got %#v", result.Answers)
	}
}

// TS: packages/ai/src/decide/decide.test.ts :: does not call the provider when already aborted
func TestCodexDecideAlreadyCancelled(t *testing.T) {
	ctx, cancel := context.WithCancelCause(t.Context())
	reason := errors.New("Cancelled")
	cancel(reason)
	model := codexDecideModel(codexDecideResult(decisionAnswersFixture()))
	_, err := ExperimentalDecide(ctx, DecideOptions{Model: model, State: "text", Questions: decisionQuestionsFixture()})
	if err != reason || len(model.calls) != 0 {
		t.Errorf("err = %v, calls = %d, want the original reason and zero calls", err, len(model.calls))
	}
}

// TS: packages/ai/src/decide/decide.test.ts :: does not return a result after cancellation during a call
func TestCodexDecideCancelledDuringCall(t *testing.T) {
	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)
	reason := errors.New("Cancelled")
	model := codexDecideModel(codexDecideResult(decisionAnswersFixture()))
	original := model.doDecide
	model.doDecide = func(ctx context.Context, options provider.DecisionCallOptions) (*provider.DecisionResult, error) {
		cancel(reason)
		return original(ctx, options)
	}
	result, err := ExperimentalDecide(ctx, DecideOptions{Model: model, State: "text", Questions: decisionQuestionsFixture()})
	if err != reason || result != nil {
		t.Errorf("result = %v, err = %v, want no result and the original reason", result, err)
	}
}

// TS: packages/ai/src/decide/decide.test.ts :: preserves normalized box coordinates
func TestCodexDecideBox(t *testing.T) {
	box := provider.DecisionBox{Top: 0.25, Bottom: 0.82, Left: 0.44, Right: 0.84}
	result, err := ExperimentalDecide(t.Context(), DecideOptions{Model: boxMock(&box), State: "", Questions: boxQuestions})
	if err != nil {
		t.Fatal(err)
	}
	codexDecideEqual(t, "box answer", result.Answers["target"], provider.DecisionAnswer{Type: "box", Box: &provider.DecisionBox{
		Top: 0.25, Bottom: 0.82, Left: 0.44, Right: 0.84,
	}})
}

// TS: packages/ai/src/decide/decide.test.ts :: forwards optional Box instructions: %j
func TestCodexDecideBoxOptionalInstructions(t *testing.T) {
	box := provider.DecisionBox{Top: 0.25, Bottom: 0.82, Left: 0.44, Right: 0.84}
	model := boxMock(&box)
	questions := map[string]provider.DecisionQuestion{"target": {Type: "box"}} // All three TS forms use nil.
	result, err := ExperimentalDecide(t.Context(), DecideOptions{Model: model, State: "", Questions: questions})
	if err != nil || len(model.calls) < 1 {
		t.Fatalf("decide: %v, calls = %d", err, len(model.calls))
	}
	if reflect.ValueOf(model.calls[0].Questions).Pointer() != reflect.ValueOf(questions).Pointer() {
		t.Error("provider did not receive the original questions map")
	}
	codexDecideEqual(t, "box answer", result.Answers["target"], provider.DecisionAnswer{Type: "box", Box: &provider.DecisionBox{
		Top: 0.25, Bottom: 0.82, Left: 0.44, Right: 0.84,
	}})
}

// TS: packages/ai/src/decide/decide.test.ts :: passes a single Score level to the provider and accepts its zero score
func TestCodexDecideSingleScoreLevel(t *testing.T) {
	answers := map[string]provider.DecisionAnswer{"severity": {Type: "score", Score: ptrFloat(0), Probabilities: map[string]float64{"0": 1}}}
	model := codexDecideModel(codexDecideResult(answers))
	questions := map[string]provider.DecisionQuestion{"severity": {Type: "score", Criteria: []any{"Product unusable"}}}
	result, err := ExperimentalDecide(t.Context(), DecideOptions{Model: model, State: "The product is broken.", Questions: questions})
	if err != nil || len(model.calls) < 1 {
		t.Fatalf("decide: %v, calls = %d", err, len(model.calls))
	}
	if reflect.ValueOf(model.calls[0].Questions).Pointer() != reflect.ValueOf(questions).Pointer() {
		t.Error("provider did not receive the original questions map")
	}
	codexDecideEqual(t, "answers", result.Answers, map[string]provider.DecisionAnswer{"severity": {Type: "score", Score: ptrFloat(0), Probabilities: map[string]float64{"0": 1}}})
}

// TS: packages/ai/src/decide/decide.test.ts :: rejects invalid single-level Score answers: %j
func TestCodexDecideInvalidSingleScoreLevel(t *testing.T) {
	for _, answer := range []provider.DecisionAnswer{
		{Type: "score", Score: ptrFloat(1), Probabilities: map[string]float64{"0": 1}},
		{Type: "score", Score: ptrFloat(0), Probabilities: map[string]float64{"0": 0.5}},
		{Type: "score", Score: ptrFloat(0), Probabilities: map[string]float64{"0": 0.5, "1": 0.5}},
	} {
		model := codexDecideModel(codexDecideResult(map[string]provider.DecisionAnswer{"severity": answer}))
		questions := map[string]provider.DecisionQuestion{"severity": {Type: "score", Criteria: []any{"Product unusable"}}}
		_, err := ExperimentalDecide(t.Context(), DecideOptions{Model: model, State: "The product is broken.", Questions: questions})
		var invalid *providererrors.InvalidResponseDataError
		if !errors.As(err, &invalid) {
			t.Errorf("answer %#v: expected InvalidResponseDataError, got %v", answer, err)
		}
	}
}

// TS: packages/ai/src/decide/decide.test.ts :: forwards maxOutputTokens: %s
func TestCodexDecideMaxOutputTokens(t *testing.T) {
	one, maxTokens := 1, 512
	for _, limit := range []*int{nil, &one, &maxTokens} {
		model := codexDecideModel(codexDecideResult(decisionAnswersFixture()))
		_, err := ExperimentalDecide(t.Context(), DecideOptions{Model: model, State: "test", Questions: decisionQuestionsFixture(), MaxOutputTokens: limit})
		if err != nil || len(model.calls) < 1 {
			t.Fatalf("decide: %v, calls = %d", err, len(model.calls))
		}
		codexDecideEqual(t, "maxOutputTokens", model.calls[0].MaxOutputTokens, limit)
	}
}

// TS: packages/ai/src/decide/decide.test.ts :: forwards reasoning and reports it in lifecycle callbacks: %s
func TestCodexDecideReasoning(t *testing.T) {
	levels := []types.ReasoningLevel{"provider-default", "none", "minimal", "low", "medium", "high", "xhigh", "max"}
	cases := []*types.ReasoningLevel{nil}
	for i := range levels {
		cases = append(cases, &levels[i])
	}
	for _, level := range cases {
		model := codexDecideModel(codexDecideResult(decisionAnswersFixture()))
		var starts []DecideOnStartEvent
		var ends []DecideOnEndEvent
		_, err := ExperimentalDecide(t.Context(), DecideOptions{
			Model: model, State: "test", Questions: decisionQuestionsFixture(), Reasoning: level,
			OnStart: func(event DecideOnStartEvent) { starts = append(starts, event) },
			OnEnd:   func(event DecideOnEndEvent) { ends = append(ends, event) },
		})
		if err != nil || len(model.calls) < 1 || len(starts) < 1 || len(ends) < 1 {
			t.Fatalf("decide: %v, calls = %d, start events = %d, end events = %d", err, len(model.calls), len(starts), len(ends))
		}
		codexDecideEqual(t, "provider reasoning", model.calls[0].Reasoning, level)
		codexDecideEqual(t, "start reasoning", starts[0].Reasoning, level)
		codexDecideEqual(t, "end reasoning", ends[0].Reasoning, level)
	}
}
