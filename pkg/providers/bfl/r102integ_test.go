package bfl

import "testing"

// Round 102 integrator (zoda CR): typed nil option pointers are absent, and
// Go-typed keyframe values are validated as their JSON form.
func TestR102integTypedNilVideoOptionsAreAbsent(t *testing.T) {
	if err := validateBFLVideoOptions(map[string]interface{}{"blackForestLabs": (*VideoModelOptions)(nil)}); err != nil {
		t.Fatalf("typed nil options: %v, want absent", err)
	}
	if got := parseVideoModelOptions(map[string]interface{}{"blackForestLabs": (*VideoModelOptions)(nil)}); got != nil {
		t.Fatalf("parsed typed nil options = %+v, want nil", got)
	}
}

func TestR102integKeyframesValidatedThroughJSONForm(t *testing.T) {
	valid := []interface{}{
		[][2]interface{}{{0, "a"}, {5, "b"}},
		[]interface{}{[2]interface{}{5, "x"}},
		[]interface{}{[]interface{}{1, "a"}, [2]interface{}{2.5, "b"}},
	}
	for i, kf := range valid {
		opts := map[string]interface{}{"blackForestLabs": map[string]interface{}{"keyframes": kf}}
		if err := validateBFLVideoOptions(opts); err != nil {
			t.Errorf("valid keyframes %d (%T): %v", i, kf, err)
		}
	}
	// Negative cases: invalid JSON forms still fail.
	invalid := []interface{}{
		[][2]interface{}{{"x", "a"}},
		[]interface{}{[3]interface{}{1, "a", "b"}},
		[]int{1, 2},
		[]interface{}{[]string{"https://example.com/a.png"}}, // a tuple needs [number, string]
		[][2]interface{}{{5, "a"}, {1, "b"}},                 // not chronological
	}
	for i, kf := range invalid {
		opts := map[string]interface{}{"blackForestLabs": map[string]interface{}{"keyframes": kf}}
		if err := validateBFLVideoOptions(opts); err == nil {
			t.Errorf("invalid keyframes %d (%T) accepted", i, kf)
		}
	}
}
