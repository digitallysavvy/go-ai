package anthropic

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// TS: packages/anthropic/src/anthropic-decision.test.ts :: preserves the deprecated factory and direct model method
func TestTSPortDecisionPreservesDeprecatedFactoryAndDirectMethod(t *testing.T) {
	fixture, err := os.ReadFile(filepath.Join("testdata", "ts", "decision.json"))
	if err != nil {
		t.Fatal(err)
	}
	f := &tsFilesFake{respond: func(*http.Request) (int, http.Header, []byte) {
		return 200, http.Header{"Content-Type": {"application/json"}, "request-id": {"req-test"}}, fixture
	}}
	t.Setenv("ANTHROPIC_API_KEY", "")
	p := New(Config{APIKey: "test-key", BaseURL: "https://example.com/v1", HTTPClient: &http.Client{Transport: f}})
	model, err := p.EvaluationModel("claude-sonnet-4-6")
	if err != nil {
		t.Fatal(err)
	}
	// Go: the TS identity check provider.evaluationModel === provider.decisionModel
	// is not expressible (method values are not comparable); the deprecated
	// factory is asserted by its behaviour instead. The TS state is a JSON
	// part; the Go call passes the same message as text.
	result, err := model.DoEvaluate(t.Context(), provider.DecisionCallOptions{
		State: "A billing issue with a workaround.",
		Questions: map[string]provider.DecisionQuestion{
			"department": {Type: "choice", Instructions: "Pick the team.", Criteria: map[string]interface{}{"technical": "Bugs", "billing": "Charges"}},
			"severity":   {Type: "score", Instructions: `["Rate severity."]`, Criteria: []interface{}{"Low", "Medium", "High"}},
		},
		// TS object insertion order, which the fixture's c0/c1 and q0/q1 ids follow.
		QuestionOrder: []string{"department", "severity"},
		CriteriaOrder: map[string][]string{"department": {"technical", "billing"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if a := result.Answers["department"]; a.Type != "choice" || a.Choice != "billing" {
		t.Errorf("department = %+v", a)
	}
	if !strings.Contains(model.Provider(), ".decision") {
		t.Errorf("Provider() = %q, want it to contain .decision", model.Provider())
	}
	if len(f.calls) != 1 {
		t.Errorf("requests = %d, want 1", len(f.calls))
	}
}
