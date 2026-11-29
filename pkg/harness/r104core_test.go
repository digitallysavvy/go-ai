package harness

import (
	"context"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// A tool the hook adds to its copy of the user tools and returns is used for
// the turn (it reaches the turn settings next to the harness builtins) and is
// not kept by the agent for the next turn.
func TestR104corePrepareCallAddedToolIsUsedForTheTurnOnly(t *testing.T) {
	mock := r102f2Mock()
	calls := 0
	a, err := NewAgent(AgentSettings{
		Harness:   mock.harness,
		UserTools: map[string]types.Tool{"mine": {Description: "x"}},
		PrepareCall: func(_ context.Context, opts PrepareCallOptions) (PrepareCallResult, error) {
			calls++
			if calls == 1 {
				opts.Tools["added"] = types.Tool{Description: "y"}
			}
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
	names := func(i int) string {
		var out []string
		for _, spec := range mock.turnSettings[i].Tools {
			out = append(out, spec.Name)
		}
		return strings.Join(out, ",")
	}
	if len(mock.turnSettings) != 2 || names(0) != "added,mine" || names(1) != "mine" {
		t.Fatalf("turn tools = %q then %q, want \"added,mine\" then \"mine\"", names(0), names(1))
	}
}

// The reserved question tool added to the copy is still rejected.
func TestR104corePrepareCallReservedToolInTheCopyIsRejected(t *testing.T) {
	mock := r102f2Mock()
	a, err := NewAgent(AgentSettings{
		Harness:   mock.harness,
		UserTools: map[string]types.Tool{"mine": {Description: "x"}},
		PrepareCall: func(_ context.Context, opts PrepareCallOptions) (PrepareCallResult, error) {
			opts.Tools["askUserQuestions"] = types.Tool{}
			return PrepareCallResult{Tools: opts.Tools}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	err = r102f2Generate(t, a)
	if err == nil || !strings.Contains(err.Error(), "askUserQuestions") {
		t.Fatalf("err = %v, want the reserved tool name error", err)
	}
	// The agent's own tools did not take the name.
	if _, ok := a.userTools["askUserQuestions"]; ok {
		t.Fatal("the hook's addition reached the agent's tools")
	}
}
