package ai

import (
	"context"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

type r111coreNode struct {
	Name string                   `json:"name"`
	Next *r111coreNode            `json:"next,omitempty"`
	Kids []r111coreNode           `json:"kids,omitempty"`
	M    map[string]*r111coreNode `json:"m,omitempty"`
}

type r111coreGen[T any] struct {
	V    T               `json:"v"`
	Next *r111coreGen[T] `json:"next,omitempty"`
}

type r111coreEmbedded struct {
	*r111coreNode
	Extra string `json:"extra"`
}

type r111coreSelfP *r111coreSelfP
type r111coreHolder struct {
	Name string        `json:"name"`
	P    r111coreSelfP `json:"p"`
}

func r111coreNoop[In any](t *testing.T) error {
	t.Helper()
	_, err := NewTool("t", "d", func(context.Context, In, types.ToolExecutionOptions) (string, error) { return "", nil })
	return err
}

// Ordinary recursive input types are accepted; only a pointer type that
// points to itself is refused.
func TestR111coreNewToolRecursiveTypes(t *testing.T) {
	for name, err := range map[string]error{
		"node":     r111coreNoop[r111coreNode](t),
		"*node":    r111coreNoop[*r111coreNode](t),
		"generic":  r111coreNoop[r111coreGen[string]](t),
		"embedded": r111coreNoop[r111coreEmbedded](t),
		"map":      r111coreNoop[map[string]*r111coreNode](t),
	} {
		if err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := r111coreNoop[r111coreHolder](t); err == nil {
		t.Error("a type holding type P *P was accepted")
	}
}
