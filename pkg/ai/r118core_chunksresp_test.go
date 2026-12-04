package ai

// Round 118 core: CreateUIMessageChunksResponse takes no ctx. Question: can
// its goroutine block or leak without one? A consumer that closes the body
// (client gone) while the chunk source is idle must end the goroutine.

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/gosnap"
)

func TestR118coreChunksResponseBodyCloseEndsGoroutine(t *testing.T) {
	for _, keepAlive := range []bool{false, true} {
		name := "no-keepalive"
		if keepAlive {
			name = "keepalive-1h"
		}
		t.Run(name, func(t *testing.T) {
			snap := gosnap.Take()
			chunks := make(chan UIMessageChunk) // idle source: never sends, never closes
			var init *UIMessageStreamResponseInit
			if keepAlive {
				d := time.Hour
				init = &UIMessageStreamResponseInit{KeepAliveMs: &d}
			}
			resp, err := CreateUIMessageChunksResponse(chunks, init)
			if err != nil {
				t.Fatal(err)
			}
			if keepAlive {
				buf := make([]byte, 64)
				if _, err := resp.Body.Read(buf); err != nil { // the opening comment
					t.Fatal(err)
				}
			}
			_ = resp.Body.Close()
			if left := snap.Wait(3 * time.Second); len(left) > 0 {
				t.Fatalf("body closed, source idle: %d goroutine(s) left:\n%s", len(left), left[0])
			}
		})
	}
}

// A closed body must not cut the ConsumeSSEStream branch short: the rest of
// the chunks still reach it (a tee branch is independent of the other).
func TestR118coreChunksResponseBodyCloseKeepsConsumerBranch(t *testing.T) {
	snap := gosnap.Take()
	chunks := make(chan UIMessageChunk)
	got := make(chan string, 1)
	init := &UIMessageStreamResponseInit{ConsumeSSEStream: func(r io.Reader) error {
		b, _ := io.ReadAll(r)
		got <- string(b)
		return nil
	}}
	resp, err := CreateUIMessageChunksResponse(chunks, init)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	send := func(c UIMessageChunk) {
		select {
		case chunks <- c:
		case <-time.After(10 * time.Second):
			t.Fatal("nobody reads the source any more")
		}
	}
	send(UIMessageChunk{"type": "start"})
	send(UIMessageChunk{"type": "finish"})
	close(chunks)
	select {
	case s := <-got:
		if !strings.Contains(s, `"finish"`) || !strings.HasSuffix(s, "data: [DONE]\n\n") || strings.Count(s, "[DONE]") != 1 {
			t.Fatalf("consumer branch = %q", s)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("consumer branch never ended")
	}
	snap.Settled(t)
}

// The context variant: a cancelled ctx fails the body with its cause while the
// source is idle and nobody reads or closes the body.
func TestR118coreChunksResponseWithContextCancel(t *testing.T) {
	snap := gosnap.Take()
	ctx, cancel := context.WithCancelCause(context.Background())
	chunks := make(chan UIMessageChunk)
	resp, err := CreateUIMessageChunksResponseWithContext(ctx, chunks, nil)
	if err != nil {
		t.Fatal(err)
	}
	cause := errors.New("client gone")
	cancel(cause)
	if _, err := io.ReadAll(resp.Body); !errors.Is(err, cause) {
		t.Fatalf("body error = %v, want the cause", err)
	}
	snap.Settled(t)
}
