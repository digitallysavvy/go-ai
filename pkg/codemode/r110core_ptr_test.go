package codemode

import (
	"testing"
	"time"
)

type r110coreSelfPtr *r110coreSelfPtr

func TestR110coreSelfPointerInterruptResultEnds(t *testing.T) {
	var p r110coreSelfPtr
	p = &p
	done := make(chan struct{})
	go func() {
		interruptResultParts(p, "content")
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("interruptResultParts did not return for a self-referencing named pointer")
	}
}
