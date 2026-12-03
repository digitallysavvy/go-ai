package wslifecycle

import (
	"context"
	"io"
	"testing"
)

func TestSourceModes(t *testing.T) {
	if _, err := NewSource("eof").Next(context.Background()); err != io.EOF {
		t.Fatalf("eof mode = %v", err)
	}
	if _, err := NewSource("err").Next(context.Background()); err == nil {
		t.Fatal("err mode returned no error")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := NewSource("idle").Next(ctx); err == nil {
		t.Fatal("idle mode ignored a cancelled ctx")
	}
	s := NewSource("idle")
	s.Cancel(nil)
	s.Cancel(nil) // idempotent
	select {
	case <-s.cancel:
	default:
		t.Fatal("Cancel not recorded")
	}
}

func TestMalformedFramesCoverEveryEventType(t *testing.T) {
	fr := malformedFrames(Options{EventTypes: []string{"a", "b"}, Frames: []string{"x"}})
	if len(fr) != 1+2*6 {
		t.Fatalf("frames = %d", len(fr))
	}
}
