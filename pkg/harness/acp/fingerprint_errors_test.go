package acp

import (
	"errors"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness"
)

type failingMarshaler struct{}

func (failingMarshaler) MarshalJSON() ([]byte, error) { return nil, errors.New("marshal refused") }

// unencodableSchemas are tool input schemas the canonical fingerprint cannot
// encode. Each must come back as an error from the call that needs the
// fingerprint, never as a panic that ends the process.
func unencodableSchemas() map[string]any {
	cyc := map[string]any{}
	cyc["self"] = cyc
	return map[string]any{
		"channel":              map[string]any{"type": make(chan int)},
		"func":                 map[string]any{"type": func() {}},
		"cyclic map":           cyc,
		"marshaler that fails": map[string]any{"type": failingMarshaler{}},
	}
}

func noPanic(t *testing.T, what string, fn func() error) error {
	t.Helper()
	var err error
	func() {
		defer func() {
			if r := recover(); r != nil {
				t.Errorf("%s: panicked: %v", what, r)
			}
		}()
		err = fn()
	}()
	return err
}

func TestFingerprintUnencodableValuesReturnErrors(t *testing.T) {
	for name, schema := range unencodableSchemas() {
		tools := []harness.ToolSpec{{Name: "t", InputSchema: schema}}
		meta := map[string]any{"k": schema}
		t.Run(name, func(t *testing.T) {
			err := noPanic(t, "validateTurnStartConfig", func() error {
				return validateTurnStartConfig(TurnStartConfig{}, validateTurnStartConfigInput{SessionMeta: meta})
			})
			if err == nil || !strings.Contains(err.Error(), "not JSON-serializable") {
				t.Errorf("validateTurnStartConfig error = %v", err)
			}
			err = noPanic(t, "validateColdSessionConfiguration", func() error {
				_, e := validateColdSessionConfiguration(ColdSessionState{}, validateColdSessionConfigurationInput{SessionMeta: meta})
				return e
			})
			if err == nil || !strings.Contains(err.Error(), "not JSON-serializable") {
				t.Errorf("validateColdSessionConfiguration error = %v", err)
			}
			err = noPanic(t, "assertRecoveryToolCatalog", func() error {
				return assertRecoveryToolCatalog(tools, tools)
			})
			if err == nil || !strings.Contains(err.Error(), "not JSON-serializable") {
				t.Errorf("assertRecoveryToolCatalog error = %v", err)
			}
		})
	}
}

func TestStableStringifyUnencodableValuesReturnErrors(t *testing.T) {
	for name, v := range unencodableSchemas() {
		t.Run(name, func(t *testing.T) {
			for fn, f := range map[string]func(any) (string, error){
				"stableStringify": stableStringify, "stableStringifyCodeUnit": stableStringifyCodeUnit, "fingerprintValue": fingerprintValue,
			} {
				var got string
				err := noPanic(t, fn, func() (e error) { got, e = f(v); return })
				if err == nil || got != "" || !strings.Contains(err.Error(), "not JSON-serializable") {
					t.Errorf("%s = %q, %v", fn, got, err)
				}
			}
		})
	}
}

func TestStableStringifyEncodableValueUnchanged(t *testing.T) {
	got, err := stableStringify(map[string]any{"b": []any{1, "x<>&"}, "a": nil})
	if err != nil || got != `{"a":null,"b":[1,"x<>&"]}` {
		t.Errorf("got %q, %v", got, err)
	}
}

// A caller's sessionMeta / clientCapabilities value that JSON cannot encode
// (a channel, a func) must come back as an error from the bridge environment,
// not a panic that takes the process down.
func TestBridgeEnvironmentUnencodableValuesReturnErrors(t *testing.T) {
	for name, v := range unencodableSchemas() {
		t.Run(name, func(t *testing.T) {
			for field, cfg := range map[string]bridgeConfiguration{
				"sessionMeta":        {SessionMeta: map[string]any{"k": v}},
				"clientCapabilities": {ClientCapabilities: map[string]any{"k": v}},
			} {
				err := noPanic(t, field, func() (e error) { _, e = createBridgeEnvironment(cfg); return })
				if err == nil {
					t.Errorf("%s: no error", field)
				}
			}
		})
	}
}
