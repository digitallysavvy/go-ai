package vercel

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness"
)

func r110provfix2Matchers() (pm *PolicyRuleMatch, rt harness.RequestTransformation) {
	pm = &PolicyRuleMatch{
		Path:        &PolicyRuleMatcher{Exact: "/a"},
		Method:      []string{"GET"},
		QueryString: []PolicyKeyValueMatcher{{Key: &PolicyRuleMatcher{Exact: "k"}, Value: &PolicyRuleMatcher{StartsWith: "v"}}},
		Headers:     []PolicyKeyValueMatcher{{Key: &PolicyRuleMatcher{Regex: "x.*"}}},
	}
	rt = harness.RequestTransformation{Match: harness.RequestTransformationMatch{
		Host:        "h",
		Path:        &harness.StringMatcher{Exact: "/a"},
		QueryString: []harness.KeyValueMatcher{{Key: &harness.StringMatcher{Exact: "k"}, Value: &harness.StringMatcher{StartsWith: "v"}}},
		Headers:     []harness.KeyValueMatcher{{Value: &harness.StringMatcher{Regex: "x.*"}}},
	}, Transform: harness.RequestTransformationTransform{Headers: map[string]string{"a": "b"}}}
	return pm, rt
}

// Mutating a clone's matcher never changes its source, and the reverse; a
// clone equals its source.
func TestR110provfix2ClonesShareNoMatcher(t *testing.T) {
	pm, rt := r110provfix2Matchers()
	pmWant, rtWant := r110provfix2Matchers()

	cp := clonePolicyRuleMatch(pm)
	if !reflect.DeepEqual(cp, pm) {
		t.Fatalf("clonePolicyRuleMatch differs from its source: %+v vs %+v", cp, pm)
	}
	cp.Path.Exact = "changed"
	cp.QueryString[0].Key.Exact = "changed"
	cp.QueryString[0].Value.StartsWith = "changed"
	cp.Headers[0].Key.Regex = "changed"
	if !reflect.DeepEqual(pm, pmWant) {
		t.Fatalf("mutating the clone changed the source: %+v", pm)
	}
	cp2 := clonePolicyRuleMatch(pm)
	pm.Path.Exact = "src"
	pm.QueryString[0].Key.Exact = "src"
	pm.Headers[0].Key.Regex = "src"
	if cp2.Path.Exact != "/a" || cp2.QueryString[0].Key.Exact != "k" || cp2.Headers[0].Key.Regex != "x.*" {
		t.Fatalf("mutating the source changed the clone: %+v", cp2)
	}

	rules := []forwardRule{{host: "h", match: pmWant, forwardURL: "u"}}
	fr := cloneForwardRules(rules)
	fr[0].match.Path.Exact = "changed"
	fr[0].match.Headers[0].Key.Regex = "changed"
	if rules[0].match.Path.Exact != "/a" || rules[0].match.Headers[0].Key.Regex != "x.*" {
		t.Fatalf("cloneForwardRules shares matchers with its source: %+v", rules[0].match)
	}

	c := cloneRequestTransformation(rt)
	if !reflect.DeepEqual(c, rt) {
		t.Fatalf("cloneRequestTransformation differs from its source")
	}
	c.Match.Path.Exact = "changed"
	c.Match.QueryString[0].Key.Exact = "changed"
	c.Match.QueryString[0].Value.StartsWith = "changed"
	c.Match.Headers[0].Value.Regex = "changed"
	if !reflect.DeepEqual(rt, rtWant) {
		t.Fatalf("mutating the clone changed the source: %+v", rt.Match)
	}
	list := cloneRequestTransformations([]harness.RequestTransformation{rtWant})
	list[0].Match.Path.Exact = "changed"
	list[0].Match.Headers[0].Value.Regex = "changed"
	if rtWant.Match.Path.Exact != "/a" || rtWant.Match.Headers[0].Value.Regex != "x.*" {
		t.Fatalf("cloneRequestTransformations shares matchers with its source")
	}
	rt.Match.Path.Exact = "src"
	if c2 := cloneRequestTransformation(rt); c2.Match.Path == rt.Match.Path {
		t.Fatalf("clone shares the Path matcher")
	}
}

// Nil and empty inputs clone as before: nil stays nil, an empty slice clones
// to nil.
func TestR110provfix2ClonesNilAndEmpty(t *testing.T) {
	if clonePolicyRuleMatch(nil) != nil || cloneForwardRules(nil) != nil || cloneRequestTransformations(nil) != nil {
		t.Fatal("nil input must clone to nil")
	}
	c := clonePolicyRuleMatch(&PolicyRuleMatch{QueryString: []PolicyKeyValueMatcher{}, Headers: []PolicyKeyValueMatcher{{}}})
	if c.QueryString != nil || len(c.Headers) != 1 || c.Headers[0].Key != nil {
		t.Fatalf("clone = %+v", c)
	}
	rt := cloneRequestTransformation(harness.RequestTransformation{Match: harness.RequestTransformationMatch{QueryString: []harness.KeyValueMatcher{}}})
	if rt.Match.QueryString != nil || rt.Match.Path != nil {
		t.Fatalf("clone = %+v", rt.Match)
	}
}
