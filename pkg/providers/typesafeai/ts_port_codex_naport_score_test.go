package typesafeai

import (
	"errors"
	"net/http"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

type naportScoreTransport struct {
	calls int
}

func (tr *naportScoreTransport) RoundTrip(*http.Request) (*http.Response, error) {
	tr.calls++
	return nil, errors.New("unexpected decision request")
}

// Fake test fixture built from parts so no source literal matches a token pattern.
func naportScoreFakeSecret(prefix, body string) string { return prefix + body }

// TS key a3dd85d60ab3
// TS: packages/typesafe-ai/src/typesafe-ai-decision-model.test.ts :: rejects undefined score levels before HTTP: $criteria
func TestTSPortCodexNaportTypeSafeInvalidScoreLevels(t *testing.T) {
	for _, tc := range []struct {
		name     string
		criteria []interface{}
	}{
		{name: "undefined_only", criteria: []interface{}{nil}},
		{name: "mixed", criteria: []interface{}{"Low", nil}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			transport := &naportScoreTransport{}
			p := New(Config{
				APIKey:     naportScoreFakeSecret("test-", "api-key"),
				HTTPClient: &http.Client{Transport: transport},
			})
			model, err := p.DecisionModel("jev-latest")
			if err != nil {
				t.Fatal(err)
			}
			_, err = model.DoDecide(t.Context(), provider.DecisionCallOptions{
				State: []provider.DecisionStatePart{{Type: "text", Text: "test"}},
				Questions: map[string]provider.DecisionQuestion{
					"rating": {Type: "score", Criteria: tc.criteria},
				},
			})
			var invalid *providererrors.InvalidArgumentError
			if !errors.As(err, &invalid) || transport.calls != 0 {
				t.Fatalf("expected invalid argument before HTTP, got %v with %d requests", err, transport.calls)
			}
		})
	}
}
