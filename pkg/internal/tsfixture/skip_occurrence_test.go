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
