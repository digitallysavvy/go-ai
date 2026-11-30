package mcp

import (
	"testing"
	"time"
)

type r110coreSelfPtr *r110coreSelfPtr

func TestR110coreSelfPointerToolResultEnds(t *testing.T) {
	var p r110coreSelfPtr
	p = &p
	done := make(chan struct{})
	go func() {
		genericMCPContentBlocks(p)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("genericMCPContentBlocks did not return for a self-referencing named pointer")
	}
}
