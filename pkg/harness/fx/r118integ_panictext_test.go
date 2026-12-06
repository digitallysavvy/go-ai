package fx

import (
	"context"
	"encoding/json"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/gosnap"
)

type r118integGoexitText struct{}

func (r118integGoexitText) Error() string { runtime.Goexit(); return "" }

// Round 118 integration: a panic value whose own Error() calls runtime.Goexit
// gives exactly one error and no hang (the text is made by
// cycleguard.PanicText on a helper goroutine).
func TestR118integPanicValueTextGoexit(t *testing.T) {
	snap := gosnap.Take()
	got := make(chan error, 1)
	go func() {
		got <- func() error {
			_, failure := callHostTool(func(context.Context, json.RawMessage) (any, error) { panic(r118integGoexitText{}) }, context.Background(), nil)
			if failure == nil {
				return nil
			}
			return failure.err
		}()
	}()
	select {
	case err := <-got:
		if err == nil || !strings.Contains(err.Error(), "host tool panicked: ") {
			t.Fatalf("err = %v, want an error containing %q", err, "host tool panicked: ")
		}
	case <-time.After(30 * time.Second):
		t.Fatal("no result for a panic value whose Error() calls runtime.Goexit")
	}
	snap.Settled(t)
}
