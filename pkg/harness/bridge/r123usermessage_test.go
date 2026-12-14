package bridge

import (
	"context"
	"errors"
	"runtime"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/testwait"
)

// A reconnect that lands between "the message is pending" and "the message is
// sent" sends the same message twice, with the same messageId (the reconnect
// replays the pending message, then Submit sends it). It is a duplicate on the
// wire, never a loss, and the bridge deduplicates by messageId (TS bridge test
// "deduplicates retried user messages by messageId"; the same replay happens in
// TS when a queued message is flushed and then replayed), so the runtime sees it
// once. This pins what the window sends: two frames, one id, one text.
func TestR123UserMessageDuplicateWindowSendsTheSameMessageId(t *testing.T) {
	f := newFakeSubmitterTransport()
	s := NewExperimentalUserMessageSubmitter(f.opts())
	testHookSubmitPending = f.reconnect // the reconnect handler runs in the window
	t.Cleanup(func() { testHookSubmitPending = nil })
	done := make(chan error, 1)
	go func() { done <- s.Submit(context.Background(), "Change course.") }()
	for deadline := time.Now().Add(10 * time.Second); len(f.Sent()) < 2; runtime.Gosched() {
		if time.Now().After(deadline) {
			t.Fatal("the message was not sent twice")
		}
	}
	sent := f.Sent()
	if len(sent) != 2 || sent[0].MessageID == "" || sent[0].MessageID != sent[1].MessageID || sent[0].Text != sent[1].Text {
		t.Fatalf("sent = %+v: want the same message twice with one messageId", sent)
	}
	f.respond(&UserMessageResponse{MessageID: sent[0].MessageID, Accepted: true})
	if err, _ := testwait.Recv(t, done); err != nil {
		t.Fatalf("Submit: %v", err)
	}
}

// A message submitted with an already cancelled context is not sent.
func TestR123UserMessageCancelledBeforeSubmitIsNotSent(t *testing.T) {
	f := newFakeSubmitterTransport()
	s := NewExperimentalUserMessageSubmitter(f.opts())
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := s.Submit(ctx, "late"); err == nil {
		t.Fatal("Submit of a cancelled context returned nil")
	}
	if n := len(f.Sent()); n != 0 {
		t.Fatalf("%d message(s) sent for a cancelled context", n)
	}
}

// A closed submitter reports ErrUserMessagesClosed whether or not the context is
// done (closed is the more specific fact); an open one with a done context
// reports the context's cause. Nothing is sent in either case.
func TestR124UserMessageClosedWinsOverDoneContext(t *testing.T) {
	for _, done := range []bool{false, true} {
		f := newFakeSubmitterTransport()
		s := NewExperimentalUserMessageSubmitter(f.opts())
		s.Close(nil)
		ctx, cancel := context.WithCancel(context.Background())
		if done {
			cancel()
		}
		if err := s.Submit(ctx, "x"); !errors.Is(err, ErrUserMessagesClosed) {
			t.Fatalf("closed submitter, ctx done=%v: err = %v, want ErrUserMessagesClosed", done, err)
		}
		cancel()
		if n := len(f.Sent()); n != 0 {
			t.Fatalf("%d message(s) sent by a closed submitter", n)
		}
	}
	f := newFakeSubmitterTransport()
	s := NewExperimentalUserMessageSubmitter(f.opts())
	cause := errors.New("caller gave up")
	ctx, cancel := context.WithCancelCause(context.Background())
	cancel(cause)
	if err := s.Submit(ctx, "x"); !errors.Is(err, cause) {
		t.Fatalf("open submitter, done ctx: err = %v, want the ctx cause", err)
	}
}
