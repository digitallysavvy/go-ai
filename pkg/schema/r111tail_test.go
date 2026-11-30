package schema

import (
	"errors"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
)

func r111tailChain(levels int) interface{} {
	var v interface{} = "leaf"
	for i := 0; i < levels; i++ {
		v = map[string]interface{}{"a": v}
	}
	return v
}

// TestR111tailApplyDefaultsDepthLimit: a value nested 9,999 levels gets its
// defaults; one nested 10,001 levels is an error saying so (ApplyDefaultsErr),
// and is not called a cycle. ApplyDefaults returns it unchanged.
func TestR111tailApplyDefaultsDepthLimit(t *testing.T) {
	s := NewSimpleJSONSchema(map[string]interface{}{"type": "object", "properties": map[string]interface{}{"x": map[string]interface{}{"default": 1}}})
	ok := map[string]interface{}{"deep": r111tailChain(9998)}
	out, err := ApplyDefaultsErr(ok, s)
	if err != nil || out.(map[string]interface{})["x"] != 1 {
		t.Fatalf("9,999 levels: %v, %v", out, err)
	}
	deep := map[string]interface{}{"deep": r111tailChain(10000)}
	out, err = ApplyDefaultsErr(deep, s)
	if err == nil || !errors.Is(err, cycleguard.ErrTooDeep) || !strings.Contains(err.Error(), "nested more than 10000 levels deep") || strings.Contains(err.Error(), "cycle") {
		t.Fatalf("10,001 levels: err = %v", err)
	}
	if _, has := out.(map[string]interface{})["x"]; has {
		t.Fatal("defaults were applied to a value that was refused")
	}
	if got := ApplyDefaults(deep, s); got.(map[string]interface{})["deep"] == nil || len(got.(map[string]interface{})) != 1 {
		t.Fatalf("ApplyDefaults changed the deep value: %v", got)
	}
	cyc := map[string]interface{}{}
	cyc["self"] = cyc
	if _, err := ApplyDefaultsErr(cyc, s); err == nil || !errors.Is(err, cycleguard.ErrCycle) {
		t.Fatalf("cycle: err = %v", err)
	}
}
