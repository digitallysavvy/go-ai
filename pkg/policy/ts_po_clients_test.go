package policy

import (
	"context"
	"reflect"
	"strings"
	"testing"
)

func evalWASM(t *testing.T, results []WASMPolicyResult) (any, error) {
	t.Helper()
	client, err := WASMPolicyClient([]byte{0}, WASMClientOptions{
		LoadPolicy: func([]byte, any) (LoadedWASMPolicy, error) { return fakeWASMPolicy{results: results}, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	return client.Evaluate(context.Background(), "p", map[string]any{})
}

// TS: packages/policy-opa/src/opa/wasm-policy-client.evaluate.test.ts :: wasmPolicyClient.evaluate > returns the first entry result on a normal response
func TestTSPOWASMEvaluateReturnsFirstEntryResult(t *testing.T) {
	got, err := evalWASM(t, []WASMPolicyResult{{Result: map[string]any{"decision": "deny", "reason": "no"}}})
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]any{"decision": "deny", "reason": "no"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("result = %#v, want %#v", got, want)
	}
}

// TS: packages/policy-opa/src/opa/wasm-policy-client.evaluate.test.ts :: wasmPolicyClient.evaluate > throws when the policy produced no result (empty array) so callers fail closed
func TestTSPOWASMEvaluateEmptyResultsFails(t *testing.T) {
	if _, err := evalWASM(t, []WASMPolicyResult{}); err == nil || !strings.Contains(err.Error(), "produced no result") {
		t.Fatalf("err = %v, want one containing %q", err, "produced no result")
	}
}

// TS: packages/policy-opa/src/opa/wasm-policy-client.evaluate.test.ts :: wasmPolicyClient.evaluate > preserves a legitimately falsy result rather than swallowing it
func TestTSPOWASMEvaluatePreservesFalsyResult(t *testing.T) {
	got, err := evalWASM(t, []WASMPolicyResult{{Result: false}})
	if err != nil || got != false {
		t.Fatalf("result = %#v, err = %v, want false", got, err)
	}
}

// Go has no "non-array": the nearest input is a nil results slice. The TS
// null-as-array input itself cannot be expressed.
// TS: packages/policy-opa/src/opa/wasm-policy-client.evaluate.test.ts :: wasmPolicyClient.evaluate > throws (not a TypeError) when a misbehaving bundle returns a non-array
func TestTSPOWASMEvaluateNilResultsFails(t *testing.T) {
	if _, err := evalWASM(t, nil); err == nil || !strings.Contains(err.Error(), "produced no result") {
		t.Fatalf("err = %v, want one containing %q", err, "produced no result")
	}
}

// The Go default loader has no npm peer dependency to name, so only the
// package name part of the TS message is asserted (not "Install it as a peer
// dependency").
// TS: packages/policy-opa/src/opa/wasm-policy-client.test.ts :: wasmPolicyClient > throws a clear install-as-peer-dep error when @open-policy-agent/opa-wasm is absent
func TestTSPOWASMClientWithoutRuntimeFails(t *testing.T) {
	if _, err := WASMPolicyClient([]byte{}); err == nil || !strings.Contains(err.Error(), `Cannot import "@open-policy-agent/opa-wasm"`) {
		t.Fatalf("err = %v", err)
	}
}

// TS: packages/policy-opa/src/opa/opa-policy.test.ts :: optionalOpaPolicy > returns undefined when no client is supplied
func TestTSPOOptionalOPAPolicyWithoutClientIsNil(t *testing.T) {
	if got := OptionalOPAPolicy(nil, OptionalOPAPolicyOptions{OPAPolicyOptions: OPAPolicyOptions{Path: "agent/call/decision"}}); got != nil {
		t.Fatalf("OptionalOPAPolicy(nil) = %#v, want nil", got)
	}
}
