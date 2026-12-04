package policy

import (
	"runtime"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Round 119 sweep: a body with its own publishing defers that faults after its
// last real event: runApproval never returns the body's (approving) result.
func TestR119coreRunApprovalFaultAfterOwnDefersIsDenial(t *testing.T) {
	for _, kind := range []string{"panic", "goexit"} {
		published := false
		got := runApproval(func() any {
			defer func() { published = true }()
			res := types.ToolApprovalResult{Status: types.ToolApprovalStatusApproved} // the last real event
			_ = res
			if kind == "panic" {
				panic("r119")
			}
			runtime.Goexit()
			return res
		})
		r, ok := got.(types.ToolApprovalResult)
		if !published || !ok || r.Status != types.ToolApprovalStatusDenied {
			t.Errorf("%s: published=%v result=%#v", kind, published, got)
		}
	}
}
