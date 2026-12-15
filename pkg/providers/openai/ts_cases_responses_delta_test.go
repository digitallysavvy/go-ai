package openai

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"slices"
	"testing"

	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/internal/tsfixture"
	"github.com/digitallysavvy/go-ai/pkg/provider"
)

const (
	responsesCasePath               = "testdata/tscases/responses.json.gz"
	responsesCaseSHA                = "49e0e59818d944116aae440f66b8c9ff11d2f9d4598a6ca66e3f68b42e451626"
	responsesExplicitReasoningTitle = "should keep logprob settings for GPT-5 reasoning models"
	responsesLogprobWarningDetails  = "logprobs is not supported for reasoning models"
	responsesImplicitReasoningTitle = "should send logprobs provider option"
)

func checkResponsesRecordingSHA(t *testing.T, path, want string) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprintf("%x", sha256.Sum256(raw)); got != want {
		t.Fatalf("%s SHA-256 = %s, want %s", path, got, want)
	}
}

func loadResponsesCasePin(t *testing.T) []tsfixture.Case {
	t.Helper()
	checkResponsesRecordingSHA(t, responsesCasePath, responsesCaseSHA)
	return tsfixture.LoadCases(t, responsesCasePath)
}

func loadResponsesCaseDelta(t *testing.T) []tsfixture.Case {
	t.Helper()
	cases, err := responsesCaseDelta(loadResponsesCasePin(t))
	if err != nil {
		t.Fatal(err)
	}
	return cases
}

func responsesCaseDeltaModel(title string) string {
	switch title {
	case responsesExplicitReasoningTitle:
		return "gpt-5.5"
	case responsesImplicitReasoningTitle:
		return "gpt-5"
	default:
		return ""
	}
}

func runResponsesCaseDelta(t *testing.T, cases []tsfixture.Case, makeModel func(string, string) provider.LanguageModel, skip map[string]string) {
	t.Helper()
	var ordinary []tsfixture.Case
	for _, c := range cases {
		if responsesCaseDeltaModel(c.Test) == "" {
			ordinary = append(ordinary, c)
			continue
		}
		// Run's model factory receives no test identity. Each selected case
		// has a unique title and uses its own factory to check the live call.
		want := responsesCorrectedBody(t, c.ModelID)
		tsfixture.Run(t, []tsfixture.Case{c}, func(base, id string) provider.LanguageModel {
			client := *internalhttp.DefaultHTTPClient
			m, err := New(Config{
				APIKey: openAITestFakeSecret("sk-", "FAKE-responses-replay"), BaseURL: base, HTTPClient: &client,
			}).ResponsesModel(id)
			if err != nil {
				t.Fatal(err)
			}
			return checkResponsesReplay(t, c.Test, base, m, &client, want)
		}, skip)
	}
	tsfixture.Run(t, ordinary, makeModel, skip)
}

// Generated test fixture, not a credential. Built from parts so that no
// source literal matches a token pattern.
func openAITestFakeSecret(prefix, body string) string { return prefix + body }

// The checked pin also authenticates the JS programs, whose later
// assertions contain earlier pinned expectations. Use independent fallback
// expressions for the corrected assertions so neither path checks stale values.
func responsesCaseDelta(cases []tsfixture.Case) ([]tsfixture.Case, error) {
	const explicit = responsesExplicitReasoningTitle
	const implicit = responsesImplicitReasoningTitle
	const bodyExpr = "server.calls[0].requestBodyJson"
	const pinned = `{"model":"gpt-5","input":[{"role":"user","content":[{"type":"input_text","text":"Hello"}]}],"top_logprobs":5,"include":["message.output_text.logprobs"]}`
	var pinnedBody map[string]interface{}
	if err := json.Unmarshal([]byte(pinned), &pinnedBody); err != nil {
		return nil, err
	}
	warnings := tsfixture.Assertion{Expr: "warnings", Matcher: "toStrictEqual", Arg: []interface{}{}}
	out := slices.Clone(cases)
	seen := map[string]bool{}
	for i, c := range cases {
		model := responsesCaseDeltaModel(c.Test)
		var want []tsfixture.Assertion
		switch c.Test {
		case explicit:
			want = []tsfixture.Assertion{
				{Expr: "body.top_logprobs", Matcher: "toBe", Arg: float64(5)},
				{Expr: "body.include", Matcher: "toStrictEqual", Arg: []interface{}{"message.output_text.logprobs"}},
				warnings,
			}
		case implicit:
			want = []tsfixture.Assertion{
				{Expr: bodyExpr, Matcher: "toStrictEqual", Arg: pinnedBody},
				warnings,
			}
		default:
			continue
		}
		if seen[c.Test] || c.TopDescribe != "OpenAIResponsesLanguageModel" ||
			c.CallKind != "generate" || c.ModelID != model || len(c.Asserts) != len(want) {
			return nil, fmt.Errorf("%s: recorded Responses case drifted", c.Test)
		}
		for j, a := range c.Asserts {
			if a.JS == "" {
				return nil, fmt.Errorf("%s: %s has no pinned fallback", c.Test, a.Expr)
			}
			a.JS = ""
			if !reflect.DeepEqual(a, want[j]) {
				return nil, fmt.Errorf("%s: pinned assertion %d drifted", c.Test, j)
			}
		}
		seen[c.Test] = true
		out[i].Asserts = slices.Clone(want)
		last := len(want) - 1
		out[i].Asserts[last].JS = "async (__result) => __result.warnings"
		out[i].Asserts[last].Arg = []interface{}{map[string]interface{}{
			"type": "unsupported", "feature": "logprobs", "details": responsesLogprobWarningDetails,
		}}
		if c.Test == explicit {
			for j, field := range []string{"top_logprobs", "include"} {
				out[i].Asserts[j].Matcher = "toBeUndefined"
				out[i].Asserts[j].Arg = nil
				out[i].Asserts[j].JS = "async () => (await " + bodyExpr + ")." + field
			}
		} else {
			out[i].Asserts[0].JS = "async () => await " + bodyExpr
		}
	}
	if len(seen) != 2 {
		return nil, fmt.Errorf("OpenAI Responses case delta matched %d cases, want 2", len(seen))
	}
	delete(pinnedBody, "top_logprobs")
	delete(pinnedBody, "include")
	return out, nil
}

func TestOpenAIResponsesCaseDelta(t *testing.T) {
	approved := map[string]string{
		"should keep logprob settings for GPT-5 reasoning models": "gpt-5.5",
		"should send logprobs provider option":                    "gpt-5",
	}
	pin := loadResponsesCasePin(t)
	corrected, err := responsesCaseDelta(pin)
	if err != nil {
		t.Fatal(err)
	}
	var selected []tsfixture.Case
	for i, c := range pin {
		actual := corrected[i]
		if got, want := responsesCaseDeltaModel(c.Test), approved[c.Test]; got != want {
			t.Errorf("%s: exact replay model = %q, want %q", c.Test, got, want)
		}
		if approved[c.Test] != "" {
			selected = append(selected, c)
			last := len(actual.Asserts) - 1
			want := []interface{}{map[string]interface{}{"type": "unsupported", "feature": "logprobs", "details": "logprobs is not supported for reasoning models"}}
			if !reflect.DeepEqual(actual.Asserts[last].Arg, want) {
				t.Fatalf("%s: wrong corrected warning", c.Test)
			}
			if c.Test == responsesExplicitReasoningTitle {
				if actual.Asserts[0].Matcher != "toBeUndefined" || actual.Asserts[1].Matcher != "toBeUndefined" {
					t.Fatalf("%s: missing corrected absence checks", c.Test)
				}
			} else if !reflect.DeepEqual(actual.Asserts[0].Arg, responsesCorrectedBody(t, c.ModelID)) {
				t.Fatalf("%s: wrong corrected body", c.Test)
			}
			actual.Asserts = c.Asserts
		}
		if !reflect.DeepEqual(actual, c) {
			t.Fatalf("%s: unrelated case data changed", c.Test)
		}
	}
	for title := range approved {
		if responsesCaseDeltaModel(title+" extra") != "" || responsesCaseDeltaModel("other: "+title) != "" {
			t.Errorf("%s: exact replay accepted a different title", title)
		}
	}
	for _, tests := range [][]tsfixture.Case{selected[1:], append(slices.Clone(selected), selected[0])} {
		if _, err := responsesCaseDelta(tests); err == nil {
			t.Fatal("accepted a missing or repeated title")
		}
	}
	selected[0].Asserts = slices.Clone(selected[0].Asserts)
	selected[0].Asserts[0].Arg = nil
	if _, err := responsesCaseDelta(selected); err == nil {
		t.Fatal("accepted a drifted pinned assertion")
	}
}

func responsesCorrectedBody(t *testing.T, model string) map[string]interface{} {
	t.Helper()
	var body map[string]interface{}
	want := `{"model":"` + model + `","input":[{"role":"user","content":[{"type":"input_text","text":"Hello"}]}]}`
	if err := json.Unmarshal([]byte(want), &body); err != nil {
		t.Fatal(err)
	}
	if model == "gpt-5.5" {
		body["reasoning"] = map[string]interface{}{"effort": "low", "summary": "detailed"}
	}
	return body
}
