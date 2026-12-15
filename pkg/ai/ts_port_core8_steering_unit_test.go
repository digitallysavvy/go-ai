package ai

import (
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// steering.test.ts ports. The TS run object is the package-internal
// steeringRun. Go idiom: content is always a list of parts (the TS string
// form of a user message is one text part), outcomes are values with a
// Delivered flag instead of a `type` tag, and the two-runs error names
// NewSteering() / ExperimentalSteering.

func tsp8UserText(s string) types.Message {
	return types.Message{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: s}}}
}

func tsp8MustRun(t *testing.T, s *Steering) *steeringRun {
	t.Helper()
	r, err := startSteeringRun(s)
	if err != nil || r == nil {
		t.Fatalf("startSteeringRun = %v, %v", r, err)
	}
	return r
}

// TS: packages/ai/src/generate-text/steering.test.ts :: createSteering > should deliver messages sent before the run starts in order
func TestTSPortCore8_SteeringBeforeRunInOrder(t *testing.T) {
	s := NewSteering()
	first := s.Steer("first", WithSteerID("steer-1"))
	second, err := s.SteerMessage(tsp8UserText("second"), WithSteerID("steer-2"))
	if err != nil {
		t.Fatal(err)
	}
	run := tsp8MustRun(t, s)
	if !run.hasPendingMessages() {
		t.Fatal("hasPendingMessages = false")
	}
	taken := run.takeMessages()
	if !reflect.DeepEqual(taken, []types.Message{tsp8UserText("first"), tsp8UserText("second")}) {
		t.Fatalf("taken = %#v", taken)
	}
	if run.hasPendingMessages() {
		t.Fatal("hasPendingMessages after take = true")
	}
	got := run.resolveTakenMessages(0, taken)
	if !reflect.DeepEqual(got, []steeringDelivered{{ID: "steer-1", Message: taken[0]}, {ID: "steer-2", Message: taken[1]}}) {
		t.Fatalf("resolved = %#v", got)
	}
	want := []SteeringOutcome{
		{Delivered: true, ID: "steer-1", Message: tsp8UserText("first"), StepNumber: 0},
		{Delivered: true, ID: "steer-2", Message: tsp8UserText("second"), StepNumber: 0},
	}
	if o := []SteeringOutcome{waitOutcome(t, first), waitOutcome(t, second)}; !reflect.DeepEqual(o, want) {
		t.Fatalf("outcomes = %#v", o)
	}
}

// TS: packages/ai/src/generate-text/steering.test.ts :: createSteering > should not deliver messages that are not sent to the model
func TestTSPortCore8_SteeringNotSentIsRemoved(t *testing.T) {
	s := NewSteering()
	kept := s.Steer("kept", WithSteerID("steer-1"))
	removed := s.Steer("removed", WithSteerID("steer-2"))
	run := tsp8MustRun(t, s)
	taken := run.takeMessages()
	got := run.resolveTakenMessages(1, taken[:1])
	if !reflect.DeepEqual(got, []steeringDelivered{{ID: "steer-1", Message: taken[0]}}) {
		t.Fatalf("resolved = %#v", got)
	}
	if o := waitOutcome(t, kept); !o.Delivered || o.StepNumber != 1 {
		t.Fatalf("kept = %+v", o)
	}
	want := SteeringOutcome{ID: "steer-2", Message: tsp8UserText("removed"), Reason: SteeringRemovedByPrepareStep}
	if o := waitOutcome(t, removed); !reflect.DeepEqual(o, want) {
		t.Fatalf("removed = %+v", o)
	}
}

// TS: packages/ai/src/generate-text/steering.test.ts :: createSteering > should deliver messages that are sent as new objects with the same content
func TestTSPortCore8_SteeringSentAsNewObject(t *testing.T) {
	s := NewSteering()
	h := s.Steer("hello")
	run := tsp8MustRun(t, s)
	m := run.takeMessages()[0]
	// A new message value with the same content and extra provider options.
	m2 := types.Message{Role: m.Role, Content: append([]types.ContentPart(nil), m.Content...), ProviderOptions: map[string]interface{}{"anthropic": map[string]interface{}{"cacheControl": map[string]interface{}{"type": "ephemeral"}}}}
	run.resolveTakenMessages(0, []types.Message{m2})
	if o := waitOutcome(t, h); !o.Delivered || o.StepNumber != 0 {
		t.Fatalf("outcome = %+v", o)
	}
}

// TS: packages/ai/src/generate-text/steering.test.ts :: createSteering > should deliver messages whose text content is sent as a text part
func TestTSPortCore8_SteeringTextSentAsTextPart(t *testing.T) {
	// Go content is always a list of parts: the string form of the TS case
	// and its text-part form are the same Go value.
	s := NewSteering()
	h := s.Steer("hello")
	run := tsp8MustRun(t, s)
	run.takeMessages()
	run.resolveTakenMessages(0, []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "hello"}}}})
	if o := waitOutcome(t, h); !o.Delivered || o.StepNumber != 0 {
		t.Fatalf("outcome = %+v", o)
	}
}

// TS: packages/ai/src/generate-text/steering.test.ts :: createSteering > should deliver messages whose parts are sent as text content
func TestTSPortCore8_SteeringPartsSentAsTextContent(t *testing.T) {
	// Same Go representation as the case above (parts both ways); the sent
	// message here is a separately built user text message.
	s := NewSteering()
	h, err := s.SteerMessage(types.Message{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "hello"}}})
	if err != nil {
		t.Fatal(err)
	}
	run := tsp8MustRun(t, s)
	run.takeMessages()
	run.resolveTakenMessages(0, []types.Message{tsp8UserText("hello")})
	if o := waitOutcome(t, h); !o.Delivered || o.StepNumber != 0 {
		t.Fatalf("outcome = %+v", o)
	}
}

// TS: packages/ai/src/generate-text/steering.test.ts :: createSteering > should not deliver pending messages when the run ends
func TestTSPortCore8_SteeringPendingNotDeliveredAtEnd(t *testing.T) {
	s := NewSteering()
	run := tsp8MustRun(t, s)
	h := s.Steer("too late", WithSteerID("steer-1"))
	run.end(SteeringStopCondition)
	want := SteeringOutcome{ID: "steer-1", Message: tsp8UserText("too late"), Reason: SteeringStopCondition}
	if o := waitOutcome(t, h); !reflect.DeepEqual(o, want) {
		t.Fatalf("outcome = %+v", o)
	}
}

// TS: packages/ai/src/generate-text/steering.test.ts :: createSteering > should not deliver taken messages when the run ends before they are sent
func TestTSPortCore8_SteeringTakenNotDeliveredAtEnd(t *testing.T) {
	s := NewSteering()
	h := s.Steer("taken")
	run := tsp8MustRun(t, s)
	run.takeMessages()
	run.end(SteeringError)
	if o := waitOutcome(t, h); o.Delivered || o.Reason != SteeringError {
		t.Fatalf("outcome = %+v", o)
	}
}

// TS: packages/ai/src/generate-text/steering.test.ts :: createSteering > should not deliver messages sent after the run ended
func TestTSPortCore8_SteeringSentAfterRunEnded(t *testing.T) {
	s := NewSteering()
	tsp8MustRun(t, s).end(SteeringFinished)
	want := SteeringOutcome{ID: "steer-1", Message: tsp8UserText("after the run"), Reason: SteeringFinished}
	if o := waitOutcome(t, s.Steer("after the run", WithSteerID("steer-1"))); !reflect.DeepEqual(o, want) {
		t.Fatalf("outcome = %+v", o)
	}
}

// TS: packages/ai/src/generate-text/steering.test.ts :: createSteering > should return the first outcome for a repeated id
func TestTSPortCore8_SteeringRepeatedIDReturnsFirst(t *testing.T) {
	s := NewSteering()
	first := s.Steer("first", WithSteerID("steer-1"))
	repeated := s.Steer("retry", WithSteerID("steer-1"))
	if repeated != first {
		t.Fatal("repeated id returned a different handle")
	}
	run := tsp8MustRun(t, s)
	taken := run.takeMessages()
	if len(taken) != 1 {
		t.Fatalf("taken = %d", len(taken))
	}
	run.resolveTakenMessages(1, taken)
	if o := waitOutcome(t, repeated); !o.Delivered || o.StepNumber != 1 || userText(o.Message) != "first" {
		t.Fatalf("outcome = %+v", o)
	}
}

// TS: packages/ai/src/generate-text/steering.test.ts :: createSteering > should generate ids when no id is provided
func TestTSPortCore8_SteeringGeneratesIDs(t *testing.T) {
	s := NewSteering()
	h := s.Steer("hello")
	run := tsp8MustRun(t, s)
	run.resolveTakenMessages(0, run.takeMessages())
	if o := waitOutcome(t, h); !strings.HasPrefix(o.ID, "steer-") || len(o.ID) <= len("steer-") {
		t.Fatalf("id = %q", o.ID)
	}
}

// TS: packages/ai/src/generate-text/steering.test.ts :: createSteering > should hold queued messages until they are promoted
func TestTSPortCore8_SteeringQueuedHeldUntilPromoted(t *testing.T) {
	s := NewSteering()
	run := tsp8MustRun(t, s)
	s.Queue("first", WithSteerID("queued-1"))
	s.Queue("second", WithSteerID("queued-2"))
	if run.hasPendingMessages() {
		t.Fatal("hasPendingMessages = true for queued messages")
	}
	if got := run.takeMessages(); len(got) != 0 {
		t.Fatalf("taken = %#v, want none", got)
	}
	if !run.promoteQueuedMessage() {
		t.Fatal("promoteQueuedMessage = false")
	}
	if got := run.takeMessages(); !reflect.DeepEqual(got, []types.Message{tsp8UserText("first")}) {
		t.Fatalf("taken = %#v", got)
	}
}

// TS: packages/ai/src/generate-text/steering.test.ts :: createSteering > should return false when no message is queued
func TestTSPortCore8_SteeringPromoteNothingQueued(t *testing.T) {
	if tsp8MustRun(t, NewSteering()).promoteQueuedMessage() {
		t.Fatal("promoteQueuedMessage = true")
	}
}

// TS: packages/ai/src/generate-text/steering.test.ts :: createSteering > should not deliver queued messages when the run ends
func TestTSPortCore8_SteeringQueuedNotDeliveredAtEnd(t *testing.T) {
	s := NewSteering()
	run := tsp8MustRun(t, s)
	h := s.Queue("too late", WithSteerID("queued-1"))
	run.end(SteeringStopCondition)
	if o := waitOutcome(t, h); o.Delivered || o.ID != "queued-1" || o.Reason != SteeringStopCondition {
		t.Fatalf("outcome = %+v", o)
	}
}

// TS: packages/ai/src/generate-text/steering.test.ts :: createSteering > should share ids between steered and queued messages
func TestTSPortCore8_SteeringSharedIDs(t *testing.T) {
	s := NewSteering()
	steered := s.Steer("first", WithSteerID("message-1"))
	if s.Queue("retry", WithSteerID("message-1")) != steered {
		t.Fatal("queue with a steered id returned a different handle")
	}
}

// TS: packages/ai/src/generate-text/steering.test.ts :: createSteering > should throw when the steering object is used by two runs at once
func TestTSPortCore8_SteeringTwoRunsAtOnce(t *testing.T) {
	s := NewSteering()
	tsp8MustRun(t, s)
	_, err := startSteeringRun(s)
	// Go names its own entry points in the text.
	want := "Invalid argument for parameter ExperimentalSteering: The steering object was already used by a generation. Create a new one with NewSteering() for each call."
	if err == nil || err.Error() != want {
		t.Fatalf("err = %v, want %q", err, want)
	}
}

// TS: packages/ai/src/generate-text/steering.test.ts :: createSteering > should throw when the steering object is reused after its run ended
func TestTSPortCore8_SteeringReusedAfterRunEnded(t *testing.T) {
	s := NewSteering()
	tsp8MustRun(t, s).end(SteeringFinished)
	_, err := startSteeringRun(s)
	if err == nil || !strings.Contains(err.Error(), "Create a new one with NewSteering() for each call.") {
		t.Fatalf("err = %v", err)
	}
}

// TS: packages/ai/src/generate-text/steering.test.ts :: createSteering > should return undefined without a steering object
func TestTSPortCore8_SteeringNilWithoutObject(t *testing.T) {
	r, err := startSteeringRun(nil)
	if r != nil || err != nil {
		t.Fatalf("startSteeringRun(nil) = %v, %v", r, err)
	}
}

// TS: packages/ai/src/generate-text/steering.test.ts :: createSteering > watchInterrupt > should not call the watcher for a steer without interrupt or a queued message
func TestTSPortCore8_SteeringWatcherNotCalledWithoutInterrupt(t *testing.T) {
	s := NewSteering()
	run := tsp8MustRun(t, s)
	var calls atomic.Int32
	run.watchInterrupt(func() { calls.Add(1) })
	s.Steer("later")
	s.Queue("after the task", WithSteerID("queued"))
	if calls.Load() != 0 {
		t.Fatalf("watcher calls = %d", calls.Load())
	}
}

// TS: packages/ai/src/generate-text/steering.test.ts :: createSteering > watchInterrupt > should call a new watcher right away for an interrupt that arrived while nothing watched
func TestTSPortCore8_SteeringNewWatcherCalledForEarlierInterrupt(t *testing.T) {
	s := NewSteering()
	run := tsp8MustRun(t, s)
	var calls atomic.Int32
	s.Steer("stop", WithSteerInterrupt())
	run.watchInterrupt(func() { calls.Add(1) })
	if calls.Load() != 1 {
		t.Fatalf("watcher calls = %d, want 1", calls.Load())
	}
}

// TS: packages/ai/src/generate-text/steering.test.ts :: createSteering > watchInterrupt > should forget a waiting interrupt once its message is taken at a step boundary
func TestTSPortCore8_SteeringInterruptForgottenWhenTaken(t *testing.T) {
	s := NewSteering()
	run := tsp8MustRun(t, s)
	var calls atomic.Int32
	s.Steer("stop", WithSteerInterrupt())
	run.takeMessages()
	run.watchInterrupt(func() { calls.Add(1) })
	if calls.Load() != 0 {
		t.Fatalf("watcher calls = %d, want 0", calls.Load())
	}
}

// TS: packages/ai/src/generate-text/steering.test.ts :: createSteering > watchInterrupt > should not interrupt for a message sent again with the same id
func TestTSPortCore8_SteeringNoInterruptForRepeatedID(t *testing.T) {
	s := NewSteering()
	run := tsp8MustRun(t, s)
	s.Steer("stop", WithSteerID("steer-1"))
	var calls atomic.Int32
	run.watchInterrupt(func() { calls.Add(1) })
	s.Steer("stop", WithSteerID("steer-1"), WithSteerInterrupt())
	if calls.Load() != 0 {
		t.Fatalf("watcher calls = %d, want 0", calls.Load())
	}
}
