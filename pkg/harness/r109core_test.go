package harness

import (
	"context"
	"errors"
	"io"
	"runtime"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/schema"
)

// A typed nil or empty schema wrapper as the call options schema is no
// schema: the options pass through unchanged.
func TestR109coreCallOptionsNoSchemaWrapperPassesThrough(t *testing.T) {
	for name, s := range map[string]schema.Schema{
		"nil interface":     nil,
		"nil SimpleJSON":    (*schema.SimpleJSONSchema)(nil),
		"zero SimpleJSON":   &schema.SimpleJSONSchema{},
		"nil SimpleStruct":  (*schema.SimpleStructSchema)(nil),
		"zero SimpleStruct": &schema.SimpleStructSchema{},
		"nil Ordered":       (*schema.OrderedSchema)(nil),
	} {
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Errorf("%s: panic %v", name, r)
				}
			}()
			got, err := validateHarnessCallOptions(s, map[string]any{"a": 1})
			if err != nil || got == nil {
				t.Errorf("%s: validateHarnessCallOptions = %v, %v", name, got, err)
			}
		}()
	}
}

// chunkChannelStream: Close releases a blocked Next and a producer blocked on a
// full channel, Next then reports io.EOF, and no goroutine is left.
func TestR109coreChunkChannelStreamCloseLeavesNoGoroutine(t *testing.T) {
	before := runtime.NumGoroutine()
	for i := 0; i < 200; i++ {
		s := newChunkChannelStream()
		ended := make(chan error, 1)
		go func() { _, err := s.Next(); ended <- err }() // blocked on the empty channel
		_ = s.Close()
		select {
		case err := <-ended:
			if !errors.Is(err, io.EOF) {
				t.Fatalf("Next released by Close = %v, want io.EOF", err)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("Close did not release a blocked Next")
		}
		// A producer blocked on a full channel is released by Close and
		// drops its chunk; the channel is the driver's to close afterwards.
		full := newChunkChannelStream()
		for j := 0; j < cap(full.ch); j++ {
			full.push(provider.StreamChunk{})
		}
		pushed := make(chan struct{})
		go func() {
			full.push(provider.StreamChunk{})
			full.pushAsync(context.Background(), provider.StreamChunk{})
			close(pushed)
		}()
		_ = full.Close()
		select {
		case <-pushed:
		case <-time.After(10 * time.Second):
			t.Fatal("Close did not release a producer blocked on a full channel")
		}
		full.closeOK()
		if _, err := full.Next(); !errors.Is(err, io.EOF) {
			t.Fatalf("Next after Close = %v, want io.EOF", err)
		}
		if err := full.Err(); err != nil {
			t.Fatalf("Err after Close = %v", err)
		}
	}
	deadline := time.Now().Add(10 * time.Second)
	for runtime.NumGoroutine() > before+2 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if n := runtime.NumGoroutine(); n > before+2 {
		t.Fatalf("goroutines: %d before, %d after 200 Close calls", before, n)
	}
}
