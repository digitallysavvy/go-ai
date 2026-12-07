package langchain

import (
	"context"
	"io"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type r100langchainBody struct {
	r      *strings.Reader
	closed atomic.Bool
}

func (b *r100langchainBody) Read(p []byte) (int, error) { return b.r.Read(p) }
func (b *r100langchainBody) Close() error               { b.closed.Store(true); return nil }

// r100langchainEndless sends short data lines for one event until closed.
type r100langchainEndless struct{ closed atomic.Bool }

func (b *r100langchainEndless) Read(p []byte) (int, error) {
	if b.closed.Load() {
		return 0, context.Canceled
	}
	return copy(p, "event: values\ndata: 1\ndata: 1\ndata: 1\ndata: 1\n"), nil
}
func (b *r100langchainEndless) Close() error { b.closed.Store(true); return nil }

func r100langchainSetLimit(t *testing.T, n int) {
	old := r100LangGraphMaxEventSize
	r100LangGraphMaxEventSize = n
	t.Cleanup(func() { r100LangGraphMaxEventSize = old })
}

func r100langchainCollect(t *testing.T, body io.ReadCloser) []StreamEvent {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ch := readRemoteGraphEvents(ctx, body)
	var got []StreamEvent
	for {
		select {
		case ev, ok := <-ch:
			if !ok {
				return got
			}
			got = append(got, ev)
		case <-ctx.Done():
			t.Fatal("reader did not stop within the deadline")
		}
	}
}

// r100langchainEvent is one event whose single data line is payloadLen bytes.
func r100langchainEvent(payloadLen int) string {
	return "event: values\ndata: \"" + strings.Repeat("a", payloadLen-2) + "\"\n\n"
}

func TestR100langchainEventUnderLimitPasses(t *testing.T) {
	r100langchainSetLimit(t, 1024)
	body := &r100langchainBody{r: strings.NewReader(r100langchainEvent(1024))}
	got := r100langchainCollect(t, body)
	if len(got) != 1 || got[0].Err != nil || got[0].Mode != "values" {
		t.Fatalf("got %+v", got)
	}
}

func TestR100langchainEventOverLimitFailsAndClosesBody(t *testing.T) {
	r100langchainSetLimit(t, 1024)
	body := &r100langchainBody{r: strings.NewReader(r100langchainEvent(1025))}
	got := r100langchainCollect(t, body)
	if len(got) != 1 || got[0].Err == nil || !strings.Contains(got[0].Err.Error(), "limit of 1024") {
		t.Fatalf("got %+v", got)
	}
	if !body.closed.Load() {
		t.Fatal("body not closed")
	}
}

func TestR100langchainEndlessShortDataLinesStop(t *testing.T) {
	r100langchainSetLimit(t, 4096)
	body := &r100langchainEndless{}
	got := r100langchainCollect(t, body)
	if len(got) != 1 || got[0].Err == nil || !strings.Contains(got[0].Err.Error(), "limit of 4096") {
		t.Fatalf("got %+v", got)
	}
	if !body.closed.Load() {
		t.Fatal("body not closed")
	}
}

func TestR100langchainSmallEventsNotCountedTogether(t *testing.T) {
	r100langchainSetLimit(t, 1024)
	var sb strings.Builder
	for i := 0; i < 20; i++ {
		sb.WriteString(r100langchainEvent(600))
	}
	got := r100langchainCollect(t, &r100langchainBody{r: strings.NewReader(sb.String())})
	if len(got) != 20 {
		t.Fatalf("got %d events", len(got))
	}
	for _, ev := range got {
		if ev.Err != nil {
			t.Fatal(ev.Err)
		}
	}
}
