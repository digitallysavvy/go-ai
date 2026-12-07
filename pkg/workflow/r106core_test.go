package workflow

import (
	"context"
	"io"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func TestR106coreDeepInputIsNotReportedAsCycle(t *testing.T) {
	def := SerializableToolDef{Name: "t", InputSchema: map[string]interface{}{"type": "array"}}
	var v interface{} = "x"
	for i := 0; i < cycleguard.MaxDepth+5; i++ {
		v = []interface{}{v}
	}
	_, issues, err := validateSerializableInput(def, v)
	if err != nil || strings.Contains(issues, "cycle") || !strings.Contains(issues, "nested") {
		t.Fatalf("issues %q err %v", issues, err)
	}
	m := map[string]interface{}{}
	m["self"] = m
	if _, issues, _ := validateSerializableInput(def, m); !strings.Contains(issues, "reference cycle") {
		t.Fatalf("cycle issues %q", issues)
	}
}

func TestR106coreIteratorCloseVariants(t *testing.T) {
	// Close before the first Next ends the iteration, on both kinds.
	ch := make(chan types.StepResult)
	for _, it := range []*StreamTextIterator{NewStreamTextIterator([]types.StepResult{{}}), NewStreamTextIteratorFromChannel(ch)} {
		if err := it.Close(); err != nil {
			t.Fatal(err)
		}
		if err := it.Close(); err != nil { // twice
			t.Fatal(err)
		}
		if _, err := it.Next(context.Background()); err != io.EOF {
			t.Fatalf("Next after Close = %v, want io.EOF", err)
		}
	}
	// A zero value closes and ends without panicking.
	var z StreamTextIterator
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := z.Next(nil); err != io.EOF { //nolint:staticcheck // nil ctx is the documented case
		t.Fatalf("zero Next = %v", err)
	}
	// Close wakes a blocked Next (nil context) without leaking its goroutine.
	before := runtime.NumGoroutine()
	live := NewStreamTextIteratorFromChannel(make(chan types.StepResult))
	res := make(chan error, 1)
	go func() { _, err := live.Next(nil); res <- err }() //nolint:staticcheck // intentionally testing nil context handling
	time.Sleep(20 * time.Millisecond)
	_ = live.Close()
	select {
	case err := <-res:
		if err != io.EOF {
			t.Fatalf("woken Next = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Close did not wake Next")
	}
	// The woken goroutine exits right after it sends: poll until the count
	// settles (hang net 30 s) instead of sleeping a fixed time.
	after := runtime.NumGoroutine()
	for deadline := time.Now().Add(30 * time.Second); after > before && time.Now().Before(deadline); after = runtime.NumGoroutine() {
		runtime.Gosched()
	}
	if after > before {
		t.Fatalf("goroutines %d -> %d", before, after)
	}
}
