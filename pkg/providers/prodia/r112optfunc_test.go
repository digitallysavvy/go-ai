package prodia

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// R112 optfunc: a func or chan member of providerOptions["prodia"] is omitted
// (as JSON.stringify omits it); the other options still apply (before: the
// whole object was dropped).
func TestR112optfuncFuncMemberKeepsOtherOptions(t *testing.T) {
	for name, member := range map[string]interface{}{"func": func() {}, "chan": make(chan int), "nilfunc": (func())(nil)} {
		got := extractProviderOptions(&provider.ImageGenerateOptions{ProviderOptions: map[string]interface{}{
			"prodia": map[string]interface{}{"steps": 3, "zzzExtra": member},
		}})
		if got == nil || got.Steps == nil || *got.Steps != 3 {
			t.Errorf("%s: options = %+v, want steps 3", name, got)
		}
	}
}
