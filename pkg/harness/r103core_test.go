package harness

import (
	"context"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// The hook gets its own copy of the user tools: a hook that adds to
// opts.Tools (or a concurrent turn's hook) must not change the agent's tools.
func TestR103corePrepareCallToolsAreACopy(t *testing.T) {
	mock := r102f2Mock()
	var sizes []int
	a, err := NewAgent(AgentSettings{
		Harness:   mock.harness,
		UserTools: map[string]types.Tool{"mine": {Description: "x"}},
		PrepareCall: func(_ context.Context, opts PrepareCallOptions) (PrepareCallResult, error) {
			sizes = append(sizes, len(opts.Tools))
			opts.Tools["added"] = types.Tool{}
			return PrepareCallResult{Tools: opts.Tools}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := r102f2Generate(t, a); err != nil {
			t.Fatal(err)
		}
	}
	if len(sizes) != 2 || sizes[0] != 1 || sizes[1] != 1 {
		t.Fatalf("PrepareCallOptions.Tools sizes per turn = %v, want [1 1]", sizes)
	}
}
