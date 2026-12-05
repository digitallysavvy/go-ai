package ai

import (
	"context"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

type r110coreSelfPtr *r110coreSelfPtr

type r110coreSelfPtrInput struct {
	F r110coreSelfPtr `json:"f"`
	A string          `json:"a"`
}

func r110coreEnds(t *testing.T, name string, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { fn(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Errorf("%s did not return for a self-referencing named pointer type (type P *P)", name)
	}
}

// A tool input type or a schema type holding a self-referencing named pointer
// type (type P *P) ends in an error or a result, never a hang.
func TestR110coreSelfPointerTypesEnd(t *testing.T) {
	r110coreEnds(t, "SchemaFor", func() { _ = SchemaFor[r110coreSelfPtrInput]().Validator().JSONSchema() })
	r110coreEnds(t, "SchemaFor validate", func() {
		_ = SchemaFor[r110coreSelfPtrInput]().Validator().Validate(map[string]interface{}{"a": "x", "f": map[string]interface{}{}})
	})
	r110coreEnds(t, "NewTool", func() {
		_, err := NewTool("t", "d", func(ctx context.Context, in r110coreSelfPtrInput, o types.ToolExecutionOptions) (string, error) {
			return in.A, nil
		})
		if err == nil {
			t.Error("NewTool accepted an input type holding a self-referencing pointer type")
		}
	})
}
