package parallel

import (
	"context"
	"reflect"
	"testing"
)

func r102clscSend(t *testing.T, po map[string]interface{}) (map[string]interface{}, int) {
	t.Helper()
	s, m, _ := r85toolsSetup(t, r85toolsFixture(t), 200)
	opts := r85toolsOptions()
	opts.ProviderOptions = po
	res, err := m.DoDecide(context.Background(), opts)
	if err != nil {
		t.Fatalf("DoDecide: %v", err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls[0].body, len(res.Warnings)
}

// Class A: nil pointer / map values are absent.
func TestR102clscNilOptionsAreAbsent(t *testing.T) {
	want, _ := r102clscSend(t, nil)
	var nilMap map[string]interface{}
	for name, v := range map[string]interface{}{
		"typed nil ptr": (*DecisionModelOptions)(nil),
		"nil map":       nilMap,
		"untyped nil":   nil,
		"zero struct":   DecisionModelOptions{},
		"ptr to zero":   &DecisionModelOptions{},
	} {
		got, warnings := r102clscSend(t, map[string]interface{}{"parallel": v})
		if !reflect.DeepEqual(got, want) || warnings != 0 {
			t.Errorf("%s: body %v warnings %d", name, got, warnings)
		}
	}
}

// Class B: zod matches keys exactly; "IncludeExcerpts" is an unknown key that
// is stripped, with an unsupported warning.
func TestR102clscOptionKeysAreCaseExact(t *testing.T) {
	want, _ := r102clscSend(t, nil)
	got, warnings := r102clscSend(t, map[string]interface{}{"parallel": map[string]interface{}{"INCLUDEEXCERPTS": false, "IncludeExcerpts": false}})
	if !reflect.DeepEqual(got, want) || warnings != 2 {
		t.Errorf("body %v warnings %d", got, warnings)
	}
}

// Class C: typed struct and map give the same body.
func TestR102clscTypedMatchesMap(t *testing.T) {
	f := false
	typed, _ := r102clscSend(t, map[string]interface{}{"parallel": &DecisionModelOptions{IncludeExcerpts: &f}})
	asMap, _ := r102clscSend(t, map[string]interface{}{"parallel": map[string]interface{}{"includeExcerpts": false}})
	if !reflect.DeepEqual(typed, asMap) || typed["include_excerpts"] != false {
		t.Errorf("typed %v map %v", typed, asMap)
	}
}
