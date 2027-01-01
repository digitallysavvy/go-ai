package ai

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/providers/typesafeai"
)

// Go-side evidence for the input classes that cannot cross the typed Decide
// call or model boundary. The dynamic validation tests exercise its allowed types.
func TestCodexDecideEvidencePublicTypes(t *testing.T) {
	for _, tc := range []struct {
		owner reflect.Type
		field string
		want  reflect.Type
	}{
		{reflect.TypeFor[DecideOptions](), "Questions", reflect.TypeFor[map[string]provider.DecisionQuestion]()},
		{reflect.TypeFor[provider.DecisionResult](), "Answers", reflect.TypeFor[map[string]provider.DecisionAnswer]()},
		{reflect.TypeFor[provider.DecisionRounding](), "ProbabilityDecimals", reflect.TypeFor[*int]()},
		{reflect.TypeFor[DecideOptions](), "MaxOutputTokens", reflect.TypeFor[*int]()},
		{reflect.TypeFor[provider.DecisionAnswer](), "Box", reflect.TypeFor[*provider.DecisionBox]()},
	} {
		t.Run(tc.owner.Name()+"."+tc.field, func(t *testing.T) {
			field, ok := tc.owner.FieldByName(tc.field)
			if !ok || field.Type != tc.want {
				t.Errorf("field type = %v, want %v", field.Type, tc.want)
			}
		})
	}
	box := reflect.TypeFor[provider.DecisionBox]()
	if box.Kind() != reflect.Struct {
		t.Fatalf("DecisionBox kind = %v, want struct", box.Kind())
	}
	edges := make(map[string]reflect.Type)
	for _, field := range reflect.VisibleFields(box) {
		if field.IsExported() {
			edges[field.Name] = field.Type
		}
	}
	number := reflect.TypeFor[float64]()
	codexDecideEqual(t, "exported box fields", edges, map[string]reflect.Type{
		"Top": number, "Bottom": number, "Left": number, "Right": number,
	})
	t.Run("deprecated alias signature", func(t *testing.T) {
		current := reflect.TypeOf(ExperimentalDecide)
		deprecated := reflect.TypeOf(ExperimentalEvaluate) //nolint:staticcheck // the deprecated alias is the subject
		if current != deprecated || current.Comparable() || deprecated.Comparable() {
			t.Errorf("expected identical noncomparable function signatures, got %v and %v", current, deprecated)
		}
	})
}

// Go-side evidence for bc3496521083. An unassigned slice element is a
// zero-valued DecisionStatePart, which the operation rejects before I/O.
func TestCodexDecideEvidenceDenseStateParts(t *testing.T) {
	skipped := make([]provider.DecisionStatePart, 3)
	skipped[2] = provider.DecisionTextPart("third")
	for _, tc := range []struct {
		name  string
		parts []provider.DecisionStatePart
	}{
		{"unassigned", make([]provider.DecisionStatePart, 2)},
		{"skipped indices", skipped},
		{"zeroed first element", []provider.DecisionStatePart{{}, provider.DecisionJSONPart(map[string]any{})}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			model := codexDecideModel(codexDecideResult(decisionAnswersFixture()))
			_, err := ExperimentalDecide(t.Context(), DecideOptions{
				Model: model, State: tc.parts, Questions: decisionQuestionsFixture(),
			})
			var invalid *providererrors.InvalidArgumentError
			if !errors.As(err, &invalid) || invalid.Field != "state" {
				t.Errorf("expected InvalidArgumentError for state, got %v", err)
			}
			codexDecideEqual(t, "provider calls", len(model.calls), 0)
		})
	}
}

// Go-side evidence for the nested sparse array in 9607f14b7329. A Go slice
// with two unassigned interface values carries two explicit JSON nulls.
func TestCodexDecideEvidenceDenseJSONNulls(t *testing.T) {
	model := codexDecideModel(codexDecideResult(decisionAnswersFixture()))
	_, err := ExperimentalDecide(t.Context(), DecideOptions{
		Model: model, State: map[string]any{"value": make([]any, 2)}, Questions: decisionQuestionsFixture(),
	})
	if err != nil || len(model.calls) != 1 {
		t.Fatalf("decide: %v, provider calls = %d, want one successful call", err, len(model.calls))
	}
	codexDecideEqual(t, "provider state", model.calls[0].State, []provider.DecisionStatePart{
		provider.DecisionJSONPart(map[string]any{"value": []any{nil, nil}}),
	})
	wire, err := json.Marshal(model.calls[0].State)
	if err != nil {
		t.Fatal(err)
	}
	codexDecideEqual(t, "serialized state", string(wire), `[{"type":"json","value":{"value":[null,null]}}]`)
}

// Go-side evidence for the raw shapes in 3ace7ab7dfd8 and 8f39ec233a68.
// With an in-memory response, the real TypeSafe adapter rejects malformed JSON
// shapes and projects a numeric object with an extra field into the typed box.
func TestCodexDecideEvidenceTypeSafeWireShapes(t *testing.T) {
	tsPC15StubDNS(t)
	for _, tc := range []struct {
		name, body string
		wantBox    *provider.DecisionBox
	}{
		{"array answers", `{"answers":[]}`, nil},
		{"missing box", `{"answers":{"target":{"type":"box"}}}`, nil},
		{"null box", `{"answers":{"target":{"type":"box","box":null}}}`, nil},
		{"array box", `{"answers":{"target":{"type":"box","box":[]}}}`, nil},
		{"empty box", `{"answers":{"target":{"type":"box","box":{}}}}`, nil},
		{"string coordinate", `{"answers":{"target":{"type":"box","box":{"top":"0.25","bottom":0.82,"left":0.44,"right":0.84}}}}`, nil},
		{"extra coordinate", `{"answers":{"target":{"type":"box","box":{"top":0.25,"bottom":0.82,"left":0.44,"right":0.84,"extra":0}}}}`,
			&provider.DecisionBox{Top: 0.25, Bottom: 0.82, Left: 0.44, Right: 0.84}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var requests []string
			p := typesafeai.New(typesafeai.Config{
				APIKey: codexDecideFakeSecret("typesafe_", "FAKE"), BaseURL: "https://mock.example.test/v1",
				HTTPClient: &http.Client{Transport: r91genRoundTripper(func(req *http.Request) (*http.Response, error) {
					requests = append(requests, req.Method+" "+req.URL.String())
					return &http.Response{
						StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}},
						Body: io.NopCloser(strings.NewReader(tc.body)), Request: req,
					}, nil
				})},
			})
			model, err := p.DecisionModel("jev-latest")
			if err != nil {
				t.Fatal(err)
			}
			questions := boxQuestions
			state := any("")
			if tc.name == "array answers" {
				questions, state = decisionQuestionsFixture(), "text"
			}
			result, err := ExperimentalDecide(t.Context(), DecideOptions{Model: model, State: state, Questions: questions})
			codexDecideEqual(t, "provider request", requests, []string{"POST https://mock.example.test/v1/systemone"})
			if tc.wantBox != nil {
				if err != nil || result == nil {
					t.Fatalf("expected projected box, got result %v, error %v", result, err)
				}
				codexDecideEqual(t, "typed answers", result.Answers, map[string]provider.DecisionAnswer{
					"target": {Type: "box", Box: tc.wantBox},
				})
				return
			}
			var invalid *providererrors.ProviderError
			if result != nil || !errors.As(err, &invalid) || invalid.StatusCode != http.StatusOK || invalid.Message != "Invalid JSON response" {
				t.Errorf("expected TypeSafe Invalid JSON response, got result %v, error %v", result, err)
			}
		})
	}
}

// Generated test fixture, not a credential. Built from parts so that no source
// literal matches a token pattern.
func codexDecideFakeSecret(prefix, body string) string { return prefix + body }
