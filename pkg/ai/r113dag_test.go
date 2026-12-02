package ai

import (
	"math"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
)

func TestR113dagUIValueHasNonFiniteVisitsASharedDAGOncePerNode(t *testing.T) {
	for _, l := range adversarial.Ladders {
		l := l
		t.Run(l.Name, func(t *testing.T) {
			adversarial.AssertLinearSteps(t, "uiValueHasNonFinite", l.Name, 12, 160, func(levels int) int {
				path := cycleguard.New()
				done := path.Done()
				if uiValueHasNonFinite(reflect.ValueOf(l.Build(levels)), 0, path) {
					t.Fatal("finite ladder reported non-finite")
				}
				return done.Calls()
			})
		})
	}
	m := map[string]any{"v": math.Inf(1)}
	var v any = m
	for i := 0; i < 40; i++ {
		v = map[string]any{"a": v, "b": v}
	}
	if !uiValueHasNonFinite(reflect.ValueOf(v), 0, cycleguard.New()) {
		t.Fatal("+Inf at the bottom of a shared ladder not found")
	}
}
