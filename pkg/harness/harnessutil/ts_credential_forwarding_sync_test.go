package harnessutil

import (
	"context"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness"
)

// TS: packages/harness/src/utils/credential-forwarding.test.ts :: applyCredentialForwarding > supports synchronous callbacks
func TestTSApplyCredentialForwardingSupportsSynchronousCallbacks(t *testing.T) {
	// Go callbacks are always plain functions (no promise to await): this one
	// returns immediately. The JS sync-vs-async distinction has no other form.
	out, err := ApplyCredentialForwarding(context.Background(), CredentialForwardingOptions{
		Environment:                    map[string]string{"API_KEY": "real-secret"},
		CredentialEnvironmentVariables: []string{"API_KEY"},
		CredentialForwarding: func(_ context.Context, o harness.CredentialForwardingOptions) (string, error) {
			return "wrapped-" + o.Credential, nil
		},
	})
	if err != nil || !reflect.DeepEqual(out, map[string]string{"API_KEY": "wrapped-real-secret"}) {
		t.Fatalf("out = %v, err %v", out, err)
	}
}
