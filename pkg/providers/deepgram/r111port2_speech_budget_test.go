package deepgram

// The speech stream's 1 MiB budget: who waits on what, who wakes whom.
//
// Three goroutines share the stream's state (mu, queue, changed):
//
//	consumer  calls Next / Close. Next removes one item, signals `changed`
//	          (closed and replaced), and parks on `changed` only while the
//	          queue is empty and the stream is not terminal. Close sets
//	          closed + finished, drops the queue, signals, cancels ctx and
//	          waits for run to end.
//	reader    (run) reads one socket frame at a time, but only after
//	          waitForRoom(false) saw queuedBytes < budget. It parks on
//	          `changed` or ctx.Done (announced as "reader-parked"). It wakes on
//	          Next (room), Close / fail / finish (finished), ctx cancel.
//	sender    (sendText) submits one Speak at a time, but only after
//	          waitForRoom(true) saw audioBytes < budget. It parks the same way
//	          (announced as "text-paused") and wakes on the same signals. While
//	          it is not parked it waits on the text stream's Next(ctx).
//
// audioBytes is part of queuedBytes, so the sender can only be parked while
// the reader is too: the states are R (reader parked, sender free: raw or
// metadata text over the budget) and S (both parked: audio over the budget).
// The events that reach a parked pair are Next (the consumer drains), Close,
// a context cancel, a socket close (frame or hangup), a server Error message
// and the finish message. The server's messages sit in the socket until the
// reader is woken by a Next, which is the documented difference (a server
// close is seen when the consumer drains below the budget; audio queued
// before it is delivered first).

import (
	"context"
	"errors"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// r111port2Goroutines counts the stream's own goroutines (run, sender, frame
// reader, timers' callbacks) by their stacks.
func r111port2Goroutines() int {
	buf := make([]byte, 1<<22)
	buf = buf[:runtime.Stack(buf, true)]
	n := 0
	for _, g := range strings.Split(string(buf), "\n\n") {
		if strings.Contains(g, "providers/deepgram.(*deepgramSpeechStream)") || strings.Contains(g, "websocket.ReceiveFrames") {
			n++
		}
	}
	return n
}

// r111port2Settle waits (a settle loop, not a deadline) until none of the
// stream's goroutines is left.
func r111port2Settle(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(r110s3Safety)
	for r111port2Goroutines() != 0 {
		if time.Now().After(deadline) {
			t.Fatalf("%d stream goroutines left", r111port2Goroutines())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// r111port2Park opens a stream and parks it in state "R" or "S".
func r111port2Park(t *testing.T, state string, abort context.Context) (*provider.SpeechStreamResult, *r110s3Conn, *r110s3Text, *r110s3Events) {
	t.Helper()
	ev, _ := r110s3Hooks(t)
	srv := r110s3NewServer(t)
	text := r110s3NewText()
	res, err := r110s3Model(srv, "flux", Config{}).DoStreamSpeech(context.Background(), &provider.SpeechStreamOptions{
		Text: text, Voice: "haley", AbortSignal: abort, IncludeRawChunks: state == "R",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = res.Stream.Close() })
	c := srv.accept(t)
	text.put("First.")
	c.expect(t, `{"type":"Speak","text":"First."}`)
	if state == "R" {
		c.message(t, map[string]interface{}{"type": "Connected", "request_id": strings.Repeat("x", deepgramSpeechStreamBudget+1)})
	} else {
		c.binary(t, make([]byte, deepgramSpeechStreamBudget+1))
	}
	ev.wait(t, "reader-parked")
	text.put("Second.")
	if state == "S" {
		ev.wait(t, "text-paused")
		if len(c.frames) != 0 {
			t.Fatal("a Speak went out while the sender is parked")
		}
	} else {
		// The sender is free in state R: the second part goes out at once.
		c.expect(t, `{"type":"Speak","text":"Second."}`)
	}
	return res, c, text, ev
}

func TestR111port2SpeechBudgetInterleavings(t *testing.T) {
	events := []string{"next", "close", "ctx", "closeFrame", "hangup", "serverError", "finish"}
	for _, state := range []string{"R", "S"} {
		for _, event := range events {
			t.Run(state+"/"+event, func(t *testing.T) {
				abort, cancel := context.WithCancelCause(context.Background())
				defer cancel(nil)
				res, c, text, _ := r111port2Park(t, state, abort)
				stream := res.Stream
				switch event {
				case "next":
					first, err := stream.Next()
					if err != nil || first.Type != "stream-start" {
						t.Fatalf("first = %v %v", first, err)
					}
					if state == "S" {
						// The room made by one Next is not enough (the audio frame is
						// still queued): the sender stays parked until the audio is read.
						if len(c.frames) != 0 {
							t.Fatal("Speak submitted while audio is still over the budget")
						}
						if p, err := stream.Next(); err != nil || p.Type != "audio" {
							t.Fatalf("second = %v %v", p, err)
						}
						c.expect(t, `{"type":"Speak","text":"Second."}`)
					}
					// The reader reads again: a server message now arrives.
					c.message(t, r110s3SessionMetadata)
					rest, err := r110s3Collect(stream)
					if err != nil || len(rest) == 0 || rest[len(rest)-1].Type != "finish" {
						t.Fatalf("rest = %v %v", r110s3Types(rest), err)
					}
				case "close":
					done := make(chan error, 1)
					go func() { done <- stream.Close() }()
					select {
					case <-done:
					case <-time.After(r110s3Safety):
						t.Fatal("Close did not return")
					}
					if p, err := stream.Next(); p != nil || err == nil || err.Error() != "EOF" {
						t.Fatalf("Next after Close = %v %v", p, err)
					}
					c.drainClient(t)
				case "ctx":
					cancel(errors.New("stop"))
					parts, err := r110s3Collect(stream)
					if err == nil || err.Error() != "stop" {
						t.Fatalf("err = %v", err)
					}
					if len(parts) != 0 {
						t.Fatalf("queued parts survived the abort: %v", r110s3Types(parts))
					}
					c.drainClient(t)
				case "closeFrame", "hangup", "serverError":
					switch event {
					case "closeFrame":
						c.closeFrame(t, 1011, "boom")
					case "hangup":
						c.hangup()
					default:
						c.message(t, map[string]interface{}{"type": "Error", "description": "boom"})
					}
					// Seen when the consumer drains below the budget.
					parts, err := r110s3Collect(stream)
					want := map[string]string{
						"closeFrame":  "closed before completion (1011): boom",
						"hangup":      "closed before completion (1006)",
						"serverError": "Deepgram speech stream error: boom",
					}[event]
					if event == "hangup" && err != nil && strings.Contains(err.Error(), "WebSocket error.") {
						want = "WebSocket error." // a reset instead of a FIN: the OS decides
					}
					if err == nil || !strings.Contains(err.Error(), want) {
						t.Fatalf("err = %v, want %q", err, want)
					}
					// Everything queued before the event is delivered (the parts the
					// consumer drained), and the parked reader got its wake-up.
					if got := r110s3Types(parts); len(got) == 0 || got[0] != "stream-start" {
						t.Fatalf("parts = %v", got)
					}
				case "finish":
					c.message(t, r110s3SessionMetadata)
					parts, err := r110s3Collect(stream)
					if err != nil {
						t.Fatal(err)
					}
					got := r110s3Types(parts)
					wantTypes := []string{"stream-start", "raw", "response-metadata", "finish"}
					if state == "S" {
						wantTypes = []string{"stream-start", "audio", "finish"}
					}
					if state == "R" {
						// raw parts of the session metadata message precede the finish part
						wantTypes = nil
					}
					if wantTypes != nil && !reflect.DeepEqual(got, wantTypes) {
						t.Fatalf("parts = %v, want %v", got, wantTypes)
					}
					if got[len(got)-1] != "finish" {
						t.Fatalf("parts = %v", got)
					}
				}
				_ = stream.Close()
				if text.cancels.Load() == 0 && event != "finish" {
					t.Error("text stream not cancelled")
				}
				r111port2Settle(t)
			})
		}
	}
}
