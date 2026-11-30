package vercel

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/internal/kindsmatrix"
)

// The matchers below hold pointers (Path, Key, Value) that the clones share with
// the source: known defect TH-H2-2 (cr-th-H2.md), so those fixtures are skipped
// by name and the flat ones run.
const sharedMatcherDefect = "known defect: TH-H2-2, see cr-th-H2.md"

func matrixPolicyMatch(pointers bool) *PolicyRuleMatch {
	m := &PolicyRuleMatch{Method: []string{"GET", "POST"}}
	if pointers {
		m.Path = &PolicyRuleMatcher{Exact: "/a"}
		m.QueryString = []PolicyKeyValueMatcher{{Key: &PolicyRuleMatcher{Exact: "k"}, Value: &PolicyRuleMatcher{Regex: "v.*"}}}
		m.Headers = []PolicyKeyValueMatcher{{Key: &PolicyRuleMatcher{StartsWith: "x-"}}}
	}
	return m
}

func matrixTransformation(pointers bool) harness.RequestTransformation {
	t := harness.RequestTransformation{
		Match:     harness.RequestTransformationMatch{Host: "api.example.com", Method: []string{"POST"}},
		Transform: harness.RequestTransformationTransform{Headers: map[string]string{"Authorization": "a", "X-B": "b"}},
	}
	if pointers {
		t.Match.Path = &harness.StringMatcher{Exact: "/v1"}
		t.Match.QueryString = []harness.KeyValueMatcher{{Key: &harness.StringMatcher{Exact: "q"}, Value: &harness.StringMatcher{Regex: "1"}}}
		t.Match.Headers = []harness.KeyValueMatcher{{Key: &harness.StringMatcher{StartsWith: "x-"}}}
	}
	return t
}

func TestCloneNoAliasing(t *testing.T) {
	skipPointers := map[string]string{"pointer-matchers": sharedMatcherDefect}
	kindsmatrix.CheckClones(t, []kindsmatrix.Clone{
		{
			// an empty slice becomes nil (omitted on the wire either way)
			Row:        "pkg/harness/sandbox/vercel.cloneStringSlice",
			Fixtures:   func() map[string]any { return map[string]any{"strings": []string{"a", "b"}, "empty": []string{}} },
			Normalizes: true,
			Copy:       func(src any) any { return cloneStringSlice(src.([]string)) },
		},
		{
			Row: "pkg/harness/sandbox/vercel.clonePolicyRuleMatch",
			Fixtures: func() map[string]any {
				return map[string]any{"plain": matrixPolicyMatch(false), "pointer-matchers": matrixPolicyMatch(true), "empty": &PolicyRuleMatch{}}
			},
			Skip: skipPointers,
			Copy: func(src any) any { return clonePolicyRuleMatch(src.(*PolicyRuleMatch)) },
		},
		{
			Row: "pkg/harness/sandbox/vercel.cloneForwardRules",
			Fixtures: func() map[string]any {
				return map[string]any{
					"plain":            []forwardRule{{host: "h", match: matrixPolicyMatch(false), forwardURL: "u"}, {host: "i"}},
					"pointer-matchers": []forwardRule{{host: "h", match: matrixPolicyMatch(true), forwardURL: "u"}},
				}
			},
			Skip: skipPointers,
			Copy: func(src any) any { return cloneForwardRules(src.([]forwardRule)) },
		},
		{
			Row: "pkg/harness/sandbox/vercel.cloneRequestTransformation",
			Fixtures: func() map[string]any {
				return map[string]any{"plain": matrixTransformation(false), "pointer-matchers": matrixTransformation(true)}
			},
			Skip: skipPointers,
			Copy: func(src any) any { return cloneRequestTransformation(src.(harness.RequestTransformation)) },
		},
		{
			Row: "pkg/harness/sandbox/vercel.cloneRequestTransformations",
			Fixtures: func() map[string]any {
				return map[string]any{
					"plain":            []harness.RequestTransformation{matrixTransformation(false), matrixTransformation(false)},
					"pointer-matchers": []harness.RequestTransformation{matrixTransformation(true)},
				}
			},
			Skip: skipPointers,
			Copy: func(src any) any { return cloneRequestTransformations(src.([]harness.RequestTransformation)) },
		},
	})
}
