package streaming

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

func TestStreamingToolCallTrackerRecoverableRejectionLeavesCallsUntouched(t *testing.T) {
	generated := 0
	tracker := NewStreamingToolCallTrackerWithIDGenerator(func() string {
		generated++
		return "fallback"
	})
	index := intPtr(1)
	if _, err := tracker.ProcessDelta(ToolCallDelta{ID: "active", Name: "first", ArgumentsDelta: "{}"}); err != nil {
		t.Fatal(err)
	}

	chunks, err := tracker.ProcessDelta(ToolCallDelta{
		Index: index, ID: "rejected", NameAbsent: true, ArgumentsDelta: "discard",
	})
	if len(chunks) != 0 || !providererrors.IsInvalidResponseDataError(err) || tracker.Failed() {
		t.Fatalf("chunks=%+v err=%v failed=%t, want recoverable rejection", chunks, err, tracker.Failed())
	}
	chunks, err = tracker.ProcessDelta(ToolCallDelta{
		Index: index, ID: "rejected", Name: "second", ArgumentsDelta: "{}",
	})
	if err != nil || len(chunks) != 2 || chunks[0].Type != provider.ChunkTypeToolInputStart || chunks[0].ToolCall.ID != "rejected" || generated != 0 {
		t.Fatalf("chunks=%+v err=%v generator calls=%d, want the original wire ID", chunks, err, generated)
	}
	parts := tracker.Flush()
	if ids := toolCallIDs(parts); !equalStrings(ids, []string{"active", "rejected"}) {
		t.Fatalf("tool call IDs = %v", ids)
	}
	if args := toolCallInputs(parts); !equalStrings(args, []string{"{}", "{}"}) {
		t.Fatalf("arguments = %q, want the rejected input excluded", args)
	}
}

func TestStreamingToolCallTrackerFinishedAliasesKeepResolutionWithoutPayload(t *testing.T) {
	for _, tc := range []struct {
		name, arguments string
		openNewCall     bool
	}{
		{name: "complete", arguments: `{"old":true}`, openNewCall: true},
		{name: "incomplete", arguments: `{"old":`, openNewCall: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tracker := NewStreamingToolCallTrackerWithIDGenerator(func() string { return "new-id" })
			index := intPtr(0)
			original := ToolCallDelta{
				Index: index, ID: "original", Name: "fn", ArgumentsDelta: tc.arguments,
				ProviderMetadata: map[string]any{"test": map[string]any{"extra": "meta"}},
			}
			if _, err := tracker.ProcessDelta(original); err != nil {
				t.Fatal(err)
			}
			if _, err := tracker.ProcessDelta(ToolCallDelta{Index: index, ID: "alias"}); err != nil {
				t.Fatal(err)
			}
			finished := chunksOfType(tracker.Flush(), provider.ChunkTypeToolCall)
			if len(finished) != 1 || finished[0].ToolCall.RawArguments != tc.arguments || finished[0].ToolCall.ProviderMetadata["test"] == nil {
				t.Fatalf("flush lost the original input or metadata: %+v", finished)
			}
			record := tracker.toolCallsByID["alias"][0]
			if record.args != "" || record.argumentState != nil || record.metadata != nil {
				t.Fatal("finished correlation record retained payload")
			}
			for _, delta := range []ToolCallDelta{
				{ID: "alias", NameAbsent: true, ArgumentsDelta: "late"},
				{Index: index, NameAbsent: true, ArgumentsDelta: "late"},
			} {
				if chunks, err := tracker.ProcessDelta(delta); err != nil || len(chunks) != 0 {
					t.Fatalf("late delta: chunks=%+v, err=%v", chunks, err)
				}
			}
			if chunks := tracker.Flush(); len(chunks) != 0 {
				t.Fatalf("repeated flush: %+v", chunks)
			}

			repeat := ToolCallDelta{Index: index, ID: original.ID, Name: original.Name, ArgumentsDelta: `{"new":true}`}
			chunks, err := tracker.ProcessDelta(repeat)
			if err != nil {
				t.Fatal(err)
			}
			if tc.openNewCall {
				if len(chunks) != 2 || chunks[0].Type != provider.ChunkTypeToolInputStart || chunks[0].ToolCall.ID != "new-id" {
					t.Fatalf("complete matching call must allow a new structured start: %+v", chunks)
				}
			} else {
				if len(chunks) != 0 {
					t.Fatalf("incomplete matching call still owns the delta: %+v", chunks)
				}
				// A distinct name still starts a call at the reused index.
				repeat.Name = "other"
				if _, err := tracker.ProcessDelta(repeat); err != nil {
					t.Fatal(err)
				}
			}
			// No labels means only the new active call can receive this.
			if _, err := tracker.ProcessDelta(ToolCallDelta{NameAbsent: true, ArgumentsDelta: " "}); err != nil {
				t.Fatal(err)
			}
			finished = chunksOfType(tracker.Flush(), provider.ChunkTypeToolCall)
			if len(finished) != 1 || finished[0].ToolCall.ID != "new-id" || finished[0].ToolCall.RawArguments != `{"new":true} ` {
				t.Fatalf("new call finalized with wrong input: %+v", finished)
			}
		})
	}
}

func TestStreamingToolCallTrackerTerminalRejectionCannotBeBypassed(t *testing.T) {
	tracker := NewStreamingToolCallTracker()
	tracker.BufferNamelessIndexedCalls()
	index := intPtr(0)
	tracker.TrackDelta(ToolCallDelta{Index: index, ID: "pending", NameAbsent: true})
	chunks := tracker.Flush()
	if len(chunks) != 1 || chunks[0].Type != provider.ChunkTypeError || !tracker.Failed() {
		t.Fatalf("buffered flush chunks=%+v failed=%t, want terminal rejection", chunks, tracker.Failed())
	}
	if chunks, err := tracker.ProcessDelta(ToolCallDelta{Index: index, ID: "pending", Name: "fn"}); err == nil || len(chunks) != 0 {
		t.Fatalf("after terminal rejection: chunks=%+v err=%v", chunks, err)
	}
	if chunks := tracker.Flush(); len(chunks) != 0 {
		t.Fatalf("flush after failure: %+v", chunks)
	}
}
