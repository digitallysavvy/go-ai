package telemetry

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

type r113revcorePanicker struct{ N int }

func (r113revcorePanicker) MarshalJSON() ([]byte, error) { panic("r113 boom") }

// A runtime context or tool record whose marshaler panics is read as "not an
// object", not a crash.
func TestR113revcoreMarshalerPanicIsNotAnObject(t *testing.T) {
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("panic escaped: %v", r)
		}
	}()
	if _, _, ok := runtimeContextObject(r113revcorePanicker{}); ok {
		t.Error("runtimeContextObject: ok")
	}
	if _, ok := asToolRecord(r113revcorePanicker{}); ok {
		t.Error("asToolRecord: ok")
	}
}

type r113revcoreMCPConfig struct {
	ServerURL     string `json:"server_url"`
	Authorization string `json:"authorization"`
	Hook          func()
}

// A typed provider tool config with a func member is read like any other
// provider option (the member is omitted) so its credentials are redacted
// instead of being passed through unredacted.
func TestR113revcoreRedactToolConfigWithFuncMember(t *testing.T) {
	tool := types.Tool{ProviderID: "openai.mcp", ProviderOptions: &r113revcoreMCPConfig{ServerURL: "https://x", Authorization: "sk-secret-token-value-1234567890", Hook: func() {}}}
	out, changed := redactTool(tool)
	if !changed {
		t.Fatalf("not redacted: %#v", out.ProviderOptions)
	}
	if m, _ := out.ProviderOptions.(map[string]interface{}); m["authorization"] != "[redacted]" {
		t.Fatalf("authorization kept: %#v", out.ProviderOptions)
	}
}
