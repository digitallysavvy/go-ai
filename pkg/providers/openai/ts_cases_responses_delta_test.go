package openai

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"reflect"
	"slices"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/tsfixture"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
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
		var model string
		var want []tsfixture.Assertion
		switch c.Test {
		case explicit:
			model = "gpt-5.5"
			want = []tsfixture.Assertion{
				{Expr: "body.top_logprobs", Matcher: "toBe", Arg: float64(5)},
				{Expr: "body.include", Matcher: "toStrictEqual", Arg: []interface{}{"message.output_text.logprobs"}},
				warnings,
			}
		case implicit:
			model = "gpt-5"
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
	pin := loadResponsesCasePin(t)
	corrected, err := responsesCaseDelta(pin)
	if err != nil {
		t.Fatal(err)
	}
	var selected []tsfixture.Case
	for i, c := range pin {
		actual := corrected[i]
		if c.Test == responsesExplicitReasoningTitle || c.Test == responsesImplicitReasoningTitle {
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

// The replay normalizers can equate absent and null keys. Check both raw
// requests and the typed warning without normalization, using the pinned
// inputs and response in an in-memory HTTP transport.
func TestOpenAIResponsesReasoningLogprobDeltaExact(t *testing.T) {
	for _, c := range loadResponsesCasePin(t) {
		if c.Test != responsesExplicitReasoningTitle && c.Test != responsesImplicitReasoningTitle {
			continue
		}
		t.Run(c.Test, func(t *testing.T) {
			want := responsesCorrectedBody(t, c.ModelID)
			calls := 0
			client := &http.Client{Transport: r101integRoundTrip(func(r *http.Request) (*http.Response, error) {
				calls++
				if r.Method != "POST" || r.URL.String() != "https://api.openai.com/v1/responses" {
					t.Fatalf("request = %s %s", r.Method, r.URL)
				}
				var got map[string]interface{}
				if err := json.NewDecoder(r.Body).Decode(&got); err != nil || !reflect.DeepEqual(got, want) {
					t.Fatalf("sent request = %#v, want %#v (err %v)", got, want, err)
				}
				return &http.Response{StatusCode: 200, Request: r,
					Header: http.Header{"Content-Type": {"application/json"}},
					Body:   io.NopCloser(bytes.NewReader(c.Response.Body)),
				}, nil
			})}
			m, err := New(Config{APIKey: "k", HTTPClient: client}).ResponsesModel(c.ModelID)
			if err != nil {
				t.Fatal(err)
			}
			opts, why := tsfixture.BuildOptions(c.Call)
			if why != "" {
				t.Fatal(why)
			}
			result, err := m.DoGenerate(t.Context(), opts)
			if err != nil {
				t.Fatal(err)
			}
			raw, err := json.Marshal(result.RawRequest)
			if err != nil {
				t.Fatal(err)
			}
			var returned map[string]interface{}
			if err := json.Unmarshal(raw, &returned); err != nil {
				t.Fatal(err)
			}
			if calls != 1 || !reflect.DeepEqual(returned, want) {
				t.Fatalf("made %d requests, returned body = %#v, want %#v", calls, result.RawRequest, want)
			}
			wantWarnings := []types.Warning{{Type: "unsupported", Feature: "logprobs", Details: "logprobs is not supported for reasoning models"}}
			if !reflect.DeepEqual(result.Warnings, wantWarnings) {
				t.Fatalf("warnings = %#v, want %#v", result.Warnings, wantWarnings)
			}
		})
	}
}
