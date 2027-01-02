//nolint:staticcheck // exercises the deprecated ExperimentalEvaluate alias
package ai

import (
	"errors"
	"math"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// Go coverage for 9607f14b7329, rejects non-serializable JSON state %s before
// I/O. A Go slice cannot represent the unassigned indices of new Array(2).
func TestCodexDecideReviewInvalidJSONState(t *testing.T) {
	cyclic := map[string]any{}
	cyclic["self"] = cyclic
	for _, tc := range []struct {
		name  string
		state any
	}{
		{"NaN", map[string]any{"value": math.NaN()}},
		{"infinity", map[string]any{"value": math.Inf(1)}},
		{"cycle", cyclic},
		{"part with NaN", []provider.DecisionStatePart{provider.DecisionJSONPart(map[string]any{"bad": math.NaN()})}},
		{"part with cycle", []provider.DecisionStatePart{provider.DecisionJSONPart(cyclic)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			model := codexDecideModel(codexDecideResult(decisionAnswersFixture()))
			_, err := ExperimentalDecide(t.Context(), DecideOptions{Model: model, State: tc.state, Questions: decisionQuestionsFixture()})
			var invalid *providererrors.InvalidArgumentError
			if !errors.As(err, &invalid) {
				t.Errorf("expected InvalidArgumentError, got %v", err)
			}
			codexDecideEqual(t, "provider calls", len(model.calls), 0)
		})
	}
}

// Go coverage for efbb77c1190b, rejects invalid questions %s before I/O.
// DecideOptions.Questions has map type. The TS [] input cannot enter it.
func TestCodexDecideReviewInvalidQuestions(t *testing.T) {
	for _, tc := range []struct {
		name      string
		questions map[string]provider.DecisionQuestion
	}{
		{"empty", map[string]provider.DecisionQuestion{}},
		{"null boolean instructions", map[string]provider.DecisionQuestion{"test": {Type: "boolean", Instructions: nil}}},
		{"wrong boolean criteria key", map[string]provider.DecisionQuestion{"test": {Type: "boolean", Criteria: map[string]any{"yes": "Yes"}}}},
		{"wrong boolean criteria key with instructions", map[string]provider.DecisionQuestion{"test": {Type: "boolean", Instructions: "test", Criteria: map[string]any{"yes": "yes"}}}},
		{"NaN instructions", map[string]provider.DecisionQuestion{"test": {
			Type: "choice", Instructions: map[string]any{"n": math.NaN()}, Criteria: map[string]any{"a": nil},
		}}},
		{"infinity criterion", map[string]provider.DecisionQuestion{"test": {
			Type: "choice", Instructions: "test", Criteria: map[string]any{"a": []any{math.Inf(1)}},
		}}},
		{"empty choice criteria", map[string]provider.DecisionQuestion{"test": {Type: "choice", Instructions: "test", Criteria: map[string]any{}}}},
		{"empty score criteria", map[string]provider.DecisionQuestion{"test": {Type: "score", Instructions: "test", Criteria: []any{}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			model := codexDecideModel(codexDecideResult(decisionAnswersFixture()))
			_, err := ExperimentalDecide(t.Context(), DecideOptions{Model: model, State: "text", Questions: tc.questions})
			var invalid *providererrors.InvalidArgumentError
			if !errors.As(err, &invalid) {
				t.Errorf("expected InvalidArgumentError, got %v", err)
			}
			codexDecideEqual(t, "provider calls", len(model.calls), 0)
		})
	}
}

// Go coverage for 36bfd71d2e71, rejects invalid rounding precision %s.
// The *int precision can carry -1 and 16, and has no NaN or fractional value.
func TestCodexDecideReviewInvalidRoundingPrecision(t *testing.T) {
	for _, decimals := range []int{-1, 16} {
		response := codexDecideResult(decisionAnswersFixture())
		response.Rounding = &provider.DecisionRounding{ProbabilityDecimals: &decimals}
		_, err := ExperimentalDecide(t.Context(), DecideOptions{Model: codexDecideModel(response), State: "text", Questions: decisionQuestionsFixture()})
		var invalid *providererrors.InvalidResponseDataError
		if !errors.As(err, &invalid) {
			t.Errorf("decimals %d: expected InvalidResponseDataError, got %v", decimals, err)
		}
	}
}

// Go coverage for 8f39ec233a68, rejects malformed answers %s without retrying.
// A nil map represents null answers, and nil probability covers both omitted
// and null. The typed answer map cannot carry the TS [] input.
func TestCodexDecideReviewMalformedAnswers(t *testing.T) {
	check := func(t *testing.T, answers map[string]provider.DecisionAnswer) {
		t.Helper()
		model := codexDecideModel(codexDecideResult(answers))
		_, err := ExperimentalDecide(t.Context(), DecideOptions{Model: model, State: "text", Questions: decisionQuestionsFixture()})
		var invalid *providererrors.InvalidResponseDataError
		if !errors.As(err, &invalid) {
			t.Errorf("expected InvalidResponseDataError, got %v", err)
		}
		codexDecideEqual(t, "provider calls", len(model.calls), 1)
	}
	t.Run("null answers", func(t *testing.T) { check(t, nil) })
	t.Run("empty answers", func(t *testing.T) { check(t, map[string]provider.DecisionAnswer{}) })
	t.Run("extra answer", func(t *testing.T) {
		answers := decisionAnswersFixture()
		answers["extra"] = answers["refund"]
		check(t, answers)
	})
	for _, tc := range []struct {
		name, id string
		answer   provider.DecisionAnswer
	}{
		{"wrong type", "topic", provider.DecisionAnswer{Type: "score", Score: ptrFloat(1)}},
		{"unknown option", "topic", provider.DecisionAnswer{Type: "choice", Choice: "other"}},
		{"prototype option", "topic", provider.DecisionAnswer{Type: "choice", Choice: "toString"}},
		{"missing option probability", "topic", provider.DecisionAnswer{Type: "choice", Choice: "billing", Probabilities: map[string]float64{"billing": 1}}},
		{"choice is not most probable", "topic", provider.DecisionAnswer{Type: "choice", Choice: "billing", Probabilities: map[string]float64{"billing": 0.1, "support": 0.9}}},
		{"score outside range", "severity", provider.DecisionAnswer{Type: "score", Score: ptrFloat(3)}},
		{"NaN score", "severity", provider.DecisionAnswer{Type: "score", Score: ptrFloat(math.NaN())}},
		{"score differs from mean", "severity", provider.DecisionAnswer{Type: "score", Score: ptrFloat(1), Probabilities: map[string]float64{"0": 0, "1": 0, "2": 1}}},
		{"score probabilities do not sum to one", "severity", provider.DecisionAnswer{Type: "score", Score: ptrFloat(1), Probabilities: map[string]float64{"0": 0.2, "1": 0.2, "2": 0.2}}},
		{"score probabilities outside range", "severity", provider.DecisionAnswer{Type: "score", Score: ptrFloat(1), Probabilities: map[string]float64{"0": -0.1, "1": 1.1, "2": 0}}},
		{"NaN score probability", "severity", provider.DecisionAnswer{Type: "score", Score: ptrFloat(1), Probabilities: map[string]float64{"0": math.NaN(), "1": 1, "2": 0}}},
		{"absent or null boolean probability", "refund", provider.DecisionAnswer{Type: "boolean"}},
		{"infinite boolean probability", "refund", provider.DecisionAnswer{Type: "boolean", Probability: ptrFloat(math.Inf(1))}},
		{"boolean probability outside range", "refund", provider.DecisionAnswer{Type: "boolean", Probability: ptrFloat(1.1)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			answers := decisionAnswersFixture()
			answers[tc.id] = tc.answer
			check(t, answers)
		})
	}
}

// Go coverage for 3ace7ab7dfd8, rejects malformed box coordinates: %j.
// The typed model can return nil or invalid numeric coordinates. It cannot
// return an array, a string coordinate, or an extra object property.
func TestCodexDecideReviewMalformedBox(t *testing.T) {
	bad := func(edge func(*provider.DecisionBox)) *provider.DecisionBox {
		box := provider.DecisionBox{Top: 0.25, Bottom: 0.82, Left: 0.44, Right: 0.84}
		edge(&box)
		return &box
	}
	for _, tc := range []struct {
		name string
		box  *provider.DecisionBox
	}{
		{"undefined or null", nil},
		{"zero-value equivalent of empty object", &provider.DecisionBox{}},
		{"negative top", bad(func(box *provider.DecisionBox) { box.Top = -0.1 })},
		{"bottom above one", bad(func(box *provider.DecisionBox) { box.Bottom = 1.1 })},
		{"NaN left", bad(func(box *provider.DecisionBox) { box.Left = math.NaN() })},
		{"infinite right", bad(func(box *provider.DecisionBox) { box.Right = math.Inf(1) })},
		{"left beyond right", bad(func(box *provider.DecisionBox) { box.Left = 0.9 })},
		{"bottom above top", bad(func(box *provider.DecisionBox) { box.Bottom = 0.2 })},
		{"right equals left", bad(func(box *provider.DecisionBox) { box.Right = box.Left })},
		{"bottom equals top", bad(func(box *provider.DecisionBox) { box.Bottom = box.Top })},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ExperimentalDecide(t.Context(), DecideOptions{Model: boxMock(tc.box), State: "", Questions: boxQuestions})
			var invalid *providererrors.InvalidResponseDataError
			if !errors.As(err, &invalid) {
				t.Errorf("expected InvalidResponseDataError, got %v", err)
			}
		})
	}
}

// Go coverage for dfebbdba0625, rejects invalid maxOutputTokens before
// calling the model: %s. The *int option accepts the 0 and -1 examples.
// Fractional and nonfinite values cannot reach ExperimentalDecide.
func TestCodexDecideReviewInvalidMaxOutputTokens(t *testing.T) {
	for _, maxTokens := range []int{0, -1} {
		model := codexDecideModel(codexDecideResult(decisionAnswersFixture()))
		_, err := ExperimentalDecide(t.Context(), DecideOptions{
			Model: model, State: "test", Questions: decisionQuestionsFixture(), MaxOutputTokens: &maxTokens,
		})
		var invalid *providererrors.InvalidArgumentError
		if !errors.As(err, &invalid) {
			t.Errorf("maxOutputTokens %d: expected InvalidArgumentError, got %v", maxTokens, err)
		}
		codexDecideEqual(t, "provider calls", len(model.calls), 0)
	}
}

// Go behavior for 6c1987aca5a3, keeps the function alias and accepts existing
// model implementations. This checks legacy behavior through ExperimentalEvaluate.
// JS function identity is a separate assertion outside this test.
func TestCodexDecideReviewDeprecatedFunction(t *testing.T) {
	model := &legacyEvaluationModel{}
	output, err := ExperimentalEvaluate(t.Context(), EvaluateOptions{Model: model, State: "message", Questions: legacyQuestions()})
	if err != nil {
		t.Fatal(err)
	}
	codexDecideEqual(t, "answers", output.Answers, map[string]provider.DecisionAnswer{"route": {Type: "choice", Choice: "billing"}})
	model.mu.Lock()
	defer model.mu.Unlock()
	codexDecideEqual(t, "legacy model calls", model.calls, 1)
}
