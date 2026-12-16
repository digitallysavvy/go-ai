package telemetry

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// r118toolsHolder marshals without its tools (and so without any provider tool
// id), but holds them in an exported member.
type r118toolsHolder struct{ Tools []types.Tool }

func (r118toolsHolder) MarshalJSON() ([]byte, error) { return []byte(`[]`), nil }

// A tools-scope value is always walked for typed tools, whether or not its JSON
// form names a hosted tool id: a holder may marshal without them. Kills
// redact_tree.go redactValueJSON `sc == scopeTools` -> `!=`.
func TestRedactToolsScopeWalksATypedToolWhoseHolderMarshalsWithoutItsID(t *testing.T) {
	in := r118toolsHolder{Tools: []types.Tool{r116mutMCPTool()}}
	if !r116mutHolds(in) {
		t.Fatal("setup: the input must hold the secret")
	}
	out, changed := redactValue(in, scopeTools)
	if !changed {
		t.Fatal("the tools-scope value was reported unchanged")
	}
	if r116mutHolds(out) {
		t.Fatalf("the redacted tools still hold the secret: %+v", out)
	}
	if !r116mutHolds(in) {
		t.Fatal("the input was modified")
	}
}
