package codex

import (
	"reflect"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness"
)

// Codex has no approval requests (DoStart rejects every permission mode but
// allow-all), so it can have no protected writes: a protected-path setting
// would be silently ignored. Today neither the adapter settings nor the start
// options carry one; this test fails the day one is added, until DoStart
// rejects it the way it rejects other permission modes.
func TestR112infraCodexHasNoProtectedPathSetting(t *testing.T) {
	for _, typ := range []reflect.Type{reflect.TypeOf(Settings{}), reflect.TypeOf(harness.StartOptions{})} {
		for i := 0; i < typ.NumField(); i++ {
			name := typ.Field(i).Name
			if strings.Contains(strings.ToLower(name), "protect") {
				t.Errorf("%s.%s: Codex only supports permissionMode allow-all, which has no approval step, so a protected-path setting would be silently ignored; make DoStart reject it (harness.NewCapabilityUnsupportedError) and update this test", typ.Name(), name)
			}
		}
	}
}
