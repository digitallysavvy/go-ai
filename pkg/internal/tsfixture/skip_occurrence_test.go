package tsfixture

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

func TestOccurrenceName(t *testing.T) {
	seen := map[string]int{}
	var got []string
	for _, n := range []string{"a", "b", "a", "a", "b"} {
		got = append(got, occurrenceName(seen, n))
	}
	want := []string{"a", "b", "a#01", "a#02", "b#01"}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("occurrence names = %v, want %v", got, want)
		}
	}
}

func dupCases() []Case {
	mk := func() Case {
		return Case{
			Test:     "same name",
			CallKind: "generate",
			ModelID:  "m",
			Call:     map[string]interface{}{},
			Response: &Response{Kind: "json", Body: []byte(`{}`)},
		}
	}
	return []Case{mk(), mk(), mk()}
}

// A skip entry covers exactly the occurrence it names: the plain name the
// first case of that name, "name#01" the second. It never covers later cases
// of the same name.
func TestRunSkipCoversOnlyTheNamedOccurrence(t *testing.T) {
	for _, tc := range []struct {
		name string
		skip map[string]string
		ran  int32
	}{
		{"none", nil, 3},
		{"plain name covers the first only", map[string]string{"same name": "r"}, 2},
		{"#01 covers the second only", map[string]string{"same name#01": "r"}, 2},
		{"#02 covers the third only", map[string]string{"same name#02": "r"}, 2},
		{"plain and #01", map[string]string{"same name": "r", "same name#01": "r"}, 1},
	} {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			var ran int32
			Run(t, dupCases(), func(string, string) provider.LanguageModel {
				return &testutil.MockLanguageModel{DoGenerateFunc: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
					atomic.AddInt32(&ran, 1)
					return &types.GenerateResult{FinishReason: types.FinishReasonStop}, nil
				}}
			}, tc.skip)
			if ran != tc.ran {
				t.Fatalf("%d cases ran, want %d", ran, tc.ran)
			}
		})
	}
}

func TestRunFnSkipCoversOnlyTheNamedOccurrence(t *testing.T) {
	cases := []Case{}
	for i := 0; i < 3; i++ {
		cases = append(cases, Case{Test: "same name", Asserts: []Assertion{{Expr: "result", Matcher: "toBe", Arg: 1.0}}})
	}
	for _, tc := range []struct {
		name string
		skip map[string]string
		ran  int
	}{
		{"none", nil, 3},
		{"plain name covers the first only", map[string]string{"same name": "r"}, 2},
		{"#02 covers the third only", map[string]string{"same name#02": "r"}, 2},
	} {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			ran := 0
			RunFn(t, cases, func([]interface{}) (interface{}, map[string]interface{}, error) {
				ran++
				return 1.0, nil, nil
			}, tc.skip)
			if ran != tc.ran {
				t.Fatalf("%d cases ran, want %d", ran, tc.ran)
			}
		})
	}
}

func TestAlignRequestBodyText(t *testing.T) {
	body := map[string]interface{}{"model": "m", "stream": true, "messages": []interface{}{map[string]interface{}{"role": "user", "content": "Hi"}}}
	text := `{"model":"m","messages":[{"role":"user","content":"Hi"}],"stream":true}`

	// the same JSON in another container is accepted
	snap := map[string]interface{}{"body": text}
	got := map[string]interface{}{"body": jsonValue(body)}
	alignRequestBodyText(snap, got)
	if d := Diff("", Normalize(snap), Normalize(got)); d != "" {
		t.Fatalf("same JSON in text and object form differs:\n%s", d)
	}

	// a real difference in the body still fails
	for name, text := range map[string]string{
		"other value": `{"model":"m","messages":[{"role":"user","content":"Bye"}],"stream":true}`,
		"extra key":   `{"model":"m","messages":[{"role":"user","content":"Hi"}],"stream":true,"x":1}`,
		"missing key": `{"model":"m","stream":true}`,
	} {
		snap := map[string]interface{}{"body": text}
		got := map[string]interface{}{"body": jsonValue(body)}
		alignRequestBodyText(snap, got)
		if d := Diff("", Normalize(snap), Normalize(got)); d == "" {
			t.Errorf("%s: a real body difference was accepted", name)
		}
	}

	// TS text that is not valid JSON is not parsed away
	snap = map[string]interface{}{"body": "not json"}
	got = map[string]interface{}{"body": jsonValue(body)}
	alignRequestBodyText(snap, got)
	if d := Diff("", Normalize(snap), Normalize(got)); d == "" {
		t.Error("non-JSON TS text matched an object")
	}

	// a Go string body is compared as text, not re-parsed
	snap = map[string]interface{}{"body": text}
	got = map[string]interface{}{"body": `{"stream":true,"model":"m"}`}
	alignRequestBodyText(snap, got)
	if d := Diff("", Normalize(snap), Normalize(got)); d == "" {
		t.Error("a different Go string body matched")
	}

	// no other field is aligned
	snap = map[string]interface{}{"body": text, "url": `{"a":1}`}
	got = map[string]interface{}{"body": jsonValue(body), "url": map[string]interface{}{"a": 1.0}}
	alignRequestBodyText(snap, got)
	if d := Diff("", Normalize(snap), Normalize(got)); d == "" {
		t.Error("a field other than body was aligned")
	}
}

// Run applies the body alignment to the `request` snapshot only.
func TestRunAcceptsRequestBodyTextForRequestSnapshot(t *testing.T) {
	cases := []Case{{
		Test:     "body text",
		CallKind: "generate",
		ModelID:  "m",
		Call:     map[string]interface{}{},
		Response: &Response{Kind: "json", Body: []byte(`{}`)},
		Exps:     []Expectation{{Expr: "request", Snap: map[string]interface{}{"body": `{"model":"m","n":1}`}}},
	}}
	Run(t, cases, func(string, string) provider.LanguageModel {
		return &testutil.MockLanguageModel{DoGenerateFunc: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
			return &types.GenerateResult{FinishReason: types.FinishReasonStop, RawRequest: map[string]interface{}{"n": 1, "model": "m"}}, nil
		}}
	}, nil)
}
