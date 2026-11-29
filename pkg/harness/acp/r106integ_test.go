package acp

import (
	"strings"
	"testing"
)

func r106integDeep() map[string]any {
	m := map[string]any{"k": "v"}
	for i := 0; i <= 10000; i++ {
		m = map[string]any{"a": m}
	}
	return m
}

// A profile or setting nested past the depth cap is reported as too deep,
// not as a reference cycle; one holding itself still names the cycle.
func TestR106integDepthCapIsNotACycle(t *testing.T) {
	_, err := resolveLaunchEnvironment(r106integDeep(), gatewayValues{})
	if err == nil || strings.Contains(err.Error(), "cycle") || !strings.Contains(err.Error(), "10000 levels") {
		t.Fatalf("deep profile: err = %v, want the depth cap named", err)
	}
	self := map[string]any{}
	self["me"] = self
	if _, err := resolveLaunchEnvironment(self, gatewayValues{}); err == nil || !strings.Contains(err.Error(), "reference cycle") {
		t.Fatalf("cyclic profile: err = %v, want reference cycle", err)
	}

	err = rejectCyclicSettings(Settings{SessionMeta: r106integDeep()})
	if err == nil || strings.Contains(err.Error(), "cycle") || !strings.Contains(err.Error(), "10000 levels") {
		t.Fatalf("deep setting: err = %v, want the depth cap named", err)
	}
	if err := rejectCyclicSettings(Settings{SessionMeta: self}); err == nil || !strings.Contains(err.Error(), "reference cycle") {
		t.Fatalf("cyclic setting: err = %v, want reference cycle", err)
	}
}
