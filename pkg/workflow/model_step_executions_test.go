package workflow

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Ports of packages/workflow/src/to-ui-message-chunk.test.ts
// `model step executions in createModelCallToUIChunkTransform`.

// execution is TS `execution(attemptId, text)`: a reset-step that announces
// the execution, then one text block whose deltas are at most 6 characters.
func execution(attemptID, text string) []ModelCallStreamPart {
	parts := []ModelCallStreamPart{
		{Type: ChunkTypeResetStep, AttemptID: attemptID},
		{Type: provider.ChunkTypeTextStart, ID: "0", AttemptID: attemptID},
	}
	for i := 0; i < len(text); i += 6 {
		end := min(i+6, len(text))
		parts = append(parts, ModelCallStreamPart{Type: provider.ChunkTypeText, ID: "0", Text: text[i:end], AttemptID: attemptID})
	}
	return append(parts, ModelCallStreamPart{Type: provider.ChunkTypeTextEnd, ID: "0", AttemptID: attemptID})
}

var (
	firstExecution  = execution("a", "The answer from execution one.")
	secondExecution = execution("b", "Execution two says something else.")
)

// cat concatenates part lists into a new slice (never aliasing an input).
func cat(lists ...[]ModelCallStreamPart) []ModelCallStreamPart {
	var out []ModelCallStreamPart
	for _, l := range lists {
		out = append(out, l...)
	}
	return out
}

func one(p ModelCallStreamPart) []ModelCallStreamPart { return []ModelCallStreamPart{p} }

func commitStep(id string) ModelCallStreamPart {
	return ModelCallStreamPart{Type: ChunkTypeCommitStep, CommitAttemptID: id}
}

// interleave is TS `interleave(x, y, lead)`.
func interleave(x, y []ModelCallStreamPart, lead int) []ModelCallStreamPart {
	parts := cat(x[:lead])
	for i := 0; i < max(len(x)-lead, len(y)); i++ {
		if i < len(y) {
			parts = append(parts, y[i])
		}
		if i+lead < len(x) {
			parts = append(parts, x[i+lead])
		}
	}
	return parts
}

// renderedTexts is TS `renderedTexts`: the text parts a chat UI ends up with
// after reading the transformed stream (ai.ReadUIMessages, TS
// readUIMessageStream).
func renderedTexts(t *testing.T, parts []ModelCallStreamPart) []string {
	t.Helper()
	chunks := runTransform(t, parts)
	assertNoExecutionIDs(t, chunks)
	in := make(chan ai.UIMessageChunk, len(chunks))
	for _, c := range chunks {
		in <- c
	}
	close(in)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	msgs, errs := ai.ReadUIMessages(ctx, ai.ReadUIMessagesOptions{Stream: in})
	var last *ai.UIMessage
	for m := range msgs {
		m := m
		last = &m
	}
	if err := <-errs; err != nil {
		t.Fatalf("reading the UI stream: %v", err)
	}
	if ctx.Err() != nil {
		t.Fatal("watchdog: reading the UI stream did not finish")
	}
	texts := []string{}
	if last == nil {
		return texts
	}
	for _, p := range last.Parts {
		switch tp := p.(type) {
		case ai.TextUIPart:
			texts = append(texts, tp.Text)
		case *ai.TextUIPart:
			texts = append(texts, tp.Text)
		}
	}
	return texts
}

// assertNoExecutionIDs: the ids exist on the raw stream only (TS strips them
// from passthrough parts and builds every other UI chunk without them).
func assertNoExecutionIDs(t *testing.T, chunks []ai.UIMessageChunk) {
	t.Helper()
	for _, c := range chunks {
		for _, k := range []string{"attemptId", "commitAttemptId", "writeId", "AttemptID", "CommitAttemptID", "WriteID"} {
			if _, ok := c[k]; ok {
				t.Fatalf("UI chunk %v carries %s", c, k)
			}
		}
		// Nor anywhere nested in the chunk.
		b, err := json.Marshal(c)
		if err != nil {
			t.Fatal(err)
		}
		for _, k := range []string{`"attemptId"`, `"commitAttemptId"`, `"writeId"`, `"AttemptID"`} {
			if strings.Contains(string(b), k) {
				t.Fatalf("UI chunk %s carries %s", b, k)
			}
		}
	}
}

func execChunkTypes(chunks []ai.UIMessageChunk) []string {
	out := make([]string, len(chunks))
	for i, c := range chunks {
		out[i], _ = c["type"].(string)
	}
	return out
}

func countType(chunks []ai.UIMessageChunk, typ string) int {
	n := 0
	for _, c := range execChunkTypes(chunks) {
		if c == typ {
			n++
		}
	}
	return n
}

func wantTexts(t *testing.T, got []string, want ...string) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("rendered texts = %q, want %q", got, want)
	}
}

// TS: packages/workflow/src/to-ui-message-chunk.test.ts :: model step executions in createModelCallToUIChunkTransform > forwards a single execution without its ids
func TestTSPortModelStepForwardsSingleExecutionWithoutIDs(t *testing.T) {
	chunks := runTransform(t, cat(firstExecution, one(commitStep("a"))))
	assertNoExecutionIDs(t, chunks)
	for _, typ := range execChunkTypes(chunks) {
		if typ == "commit-step" {
			t.Fatalf("chunk types %v contain commit-step", execChunkTypes(chunks))
		}
	}
	wantTexts(t, renderedTexts(t, firstExecution), "The answer from execution one.")
}

// TS: packages/workflow/src/to-ui-message-chunk.test.ts :: model step executions in createModelCallToUIChunkTransform > shows the second execution after the first one stopped part-way
func TestTSPortModelStepShowsSecondExecutionAfterFirstStopped(t *testing.T) {
	wantTexts(t, renderedTexts(t, cat(firstExecution[:4], secondExecution, one(commitStep("b")))),
		"Execution two says something else.")
}

// TS: packages/workflow/src/to-ui-message-chunk.test.ts :: model step executions in createModelCallToUIChunkTransform > shows the latest announced execution while two write at once
func TestTSPortModelStepShowsLatestAnnouncedExecution(t *testing.T) {
	// The first execution keeps writing after the second one started.
	wantTexts(t, renderedTexts(t, interleave(firstExecution, secondExecution, 3)),
		"Execution two says something else.")
}

// TS: packages/workflow/src/to-ui-message-chunk.test.ts :: model step executions in createModelCallToUIChunkTransform > shows the committed execution when it is not the latest one
func TestTSPortModelStepShowsCommittedExecutionWhenNotLatest(t *testing.T) {
	wantTexts(t, renderedTexts(t, cat(interleave(firstExecution, secondExecution, 3), one(commitStep("a")))),
		"The answer from execution one.")
}

// TS: packages/workflow/src/to-ui-message-chunk.test.ts :: model step executions in createModelCallToUIChunkTransform > reads the committed execution from any part the workflow writes
func TestTSPortModelStepReadsCommitFromAnyPart(t *testing.T) {
	denied := ModelCallStreamPart{Type: provider.ChunkTypeToolOutputDenied, ToolResult: &types.ToolResult{ToolCallID: "call-1"}, CommitAttemptID: "a"}
	wantTexts(t, renderedTexts(t, cat(interleave(firstExecution, secondExecution, 3), one(denied))),
		"The answer from execution one.")
}

// TS: packages/workflow/src/to-ui-message-chunk.test.ts :: model step executions in createModelCallToUIChunkTransform > ignores a repeated commit of an earlier model call
func TestTSPortModelStepIgnoresRepeatedCommit(t *testing.T) {
	commitFirst := commitStep("a")
	third := execution("c", "A third execution.")
	wantTexts(t, renderedTexts(t, cat(
		firstExecution,
		one(commitFirst),
		one(ModelCallStreamPart{Type: provider.ChunkTypeFinishStep}),
		one(ModelCallStreamPart{Type: provider.ChunkTypeStartStep}),
		// The next model call runs twice at once, and the step that wrote the
		// commit of the earlier model call runs again in between.
		secondExecution[:3],
		one(commitFirst),
		third[:2],
		secondExecution[3:],
		third[2:],
		one(commitStep("b")),
	)), "The answer from execution one.", "Execution two says something else.")
}

// TS: packages/workflow/src/to-ui-message-chunk.test.ts :: model step executions in createModelCallToUIChunkTransform > keeps the shown execution when the workflow commits it
func TestTSPortModelStepKeepsShownExecutionOnCommit(t *testing.T) {
	withoutCommit := runTransform(t, interleave(firstExecution, secondExecution, 3))
	withCommit := runTransform(t, cat(interleave(firstExecution, secondExecution, 3), one(commitStep("b"))))
	if !reflect.DeepEqual(withCommit, withoutCommit) {
		t.Fatalf("with commit = %v\nwithout = %v", withCommit, withoutCommit)
	}
}

// TS: packages/workflow/src/to-ui-message-chunk.test.ts :: model step executions in createModelCallToUIChunkTransform > drops parts that a superseded execution writes after the commit
func TestTSPortModelStepDropsSupersededPartsAfterCommit(t *testing.T) {
	wantTexts(t, renderedTexts(t, cat(firstExecution[:3], secondExecution, one(commitStep("b")), firstExecution[3:])),
		"Execution two says something else.")
}

// TS: packages/workflow/src/to-ui-message-chunk.test.ts :: model step executions in createModelCallToUIChunkTransform > forwards parts without an execution id in place
func TestTSPortModelStepForwardsUntaggedPartsInPlace(t *testing.T) {
	chunks := runTransform(t, cat(
		firstExecution[:3],
		one(ModelCallStreamPart{Type: ChunkTypeResetStep, AttemptID: "b"}),
		one(ModelCallStreamPart{Type: provider.ChunkTypeToolOutputDenied, ToolResult: &types.ToolResult{ToolCallID: "call-1"}}),
		firstExecution[3:],
		secondExecution[1:],
	))
	want := ai.UIMessageChunk{"type": "tool-output-denied", "toolCallId": "call-1"}
	for _, c := range chunks {
		if reflect.DeepEqual(c, want) {
			return
		}
	}
	t.Fatalf("chunks %v do not contain %v", chunks, want)
}

// TS: packages/workflow/src/to-ui-message-chunk.test.ts :: model step executions in createModelCallToUIChunkTransform > forwards every execution of a stream that does not identify them
func TestTSPortModelStepForwardsEveryUntaggedExecution(t *testing.T) {
	untagged := func(parts []ModelCallStreamPart) []ModelCallStreamPart {
		out := cat(parts)
		for i := range out {
			out[i].AttemptID = ""
		}
		return out
	}
	wantTexts(t, renderedTexts(t, cat(untagged(firstExecution[:4]), untagged(secondExecution))),
		"Execution two says something else.")
}

// TS: packages/workflow/src/to-ui-message-chunk.test.ts :: model step executions in createModelCallToUIChunkTransform > adopts the execution in progress when reading starts part-way
func TestTSPortModelStepAdoptsExecutionInProgress(t *testing.T) {
	// No reset-step: the reader joined after the execution was announced.
	wantTexts(t, renderedTexts(t, cat(firstExecution[1:])), "The answer from execution one.")
}

// TS: packages/workflow/src/to-ui-message-chunk.test.ts :: model step executions in createModelCallToUIChunkTransform > keeps separate model calls apart
func TestTSPortModelStepKeepsSeparateModelCallsApart(t *testing.T) {
	wantTexts(t, renderedTexts(t, cat(
		firstExecution,
		one(commitStep("a")),
		one(ModelCallStreamPart{Type: provider.ChunkTypeFinishStep}),
		one(ModelCallStreamPart{Type: provider.ChunkTypeStartStep}),
		secondExecution,
		one(commitStep("b")),
	)), "The answer from execution one.", "Execution two says something else.")
}

// TS: packages/workflow/src/to-ui-message-chunk.test.ts :: model step executions in createModelCallToUIChunkTransform > forwards a part once when the step that wrote it ran again
func TestTSPortModelStepForwardsRewrittenPartOnce(t *testing.T) {
	// The parts the workflow held for the second model call: the step
	// boundary after the first one. Both executions of the second model call
	// write them before they announce themselves.
	held := []ModelCallStreamPart{
		{Type: provider.ChunkTypeFinishStep, WriteID: "w-0", CommitAttemptID: "a"},
		{Type: provider.ChunkTypeStartStep, WriteID: "w-1"},
	}
	third := execution("c", "A third execution.")
	parts := cat(firstExecution, held, secondExecution[:3], held, third, secondExecution[3:], one(commitStep("c")))

	// One step boundary between the two model calls, and none at the place
	// where the second execution wrote it again.
	if n := countType(runTransform(t, parts), "start-step"); n != 2 {
		t.Fatalf("start-step chunks = %d, want 2", n)
	}
	wantTexts(t, renderedTexts(t, parts), "The answer from execution one.", "A third execution.")
}

// TS: packages/workflow/src/to-ui-message-chunk.test.ts :: model step executions in createModelCallToUIChunkTransform > does not show the error of an execution the workflow did not continue with
func TestTSPortModelStepHidesErrorOfAbandonedExecution(t *testing.T) {
	chunks := runTransform(t, cat(
		firstExecution[:2],
		secondExecution[:1],
		firstExecution[2:],
		one(ModelCallStreamPart{Type: provider.ChunkTypeError, Err: errors.New("second failed"), AttemptID: "b"}),
		one(commitStep("a")),
	))
	if n := countType(chunks, "error"); n != 0 {
		t.Fatalf("chunk types %v contain error", execChunkTypes(chunks))
	}
}

// TS: packages/workflow/src/to-ui-message-chunk.test.ts :: model step executions in createModelCallToUIChunkTransform > shows the error of the execution the workflow continued with
func TestTSPortModelStepShowsErrorOfCommittedExecution(t *testing.T) {
	// Go difference: the workflow UI conversion masks error text by default
	// ("An error occurred."); OnError returning the message gives TS's
	// default errorText.
	failed := cat(firstExecution, one(ModelCallStreamPart{Type: provider.ChunkTypeError, Err: errors.New("model failed"), AttemptID: "a"}))
	want := ai.UIMessageChunk{"type": "error", "errorText": "model failed"}
	unmasked := ModelCallToUIChunkTransformOptions{OnError: func(err error) string { return err.Error() }}
	contains := func(chunks []ai.UIMessageChunk) bool {
		for _, c := range chunks {
			if reflect.DeepEqual(c, want) {
				return true
			}
		}
		return false
	}
	// Named by the workflow, on the part that closes the stream.
	if chunks := runTransform(t, cat(failed, one(ModelCallStreamPart{Type: provider.ChunkTypeFinish, CommitAttemptID: "a"})), unmasked); !contains(chunks) {
		t.Fatalf("committed: chunks %v do not contain %v", chunks, want)
	}
	// Named by nothing before the stream ends.
	if chunks := runTransform(t, failed, unmasked); !contains(chunks) {
		t.Fatalf("end of stream: chunks %v do not contain %v", chunks, want)
	}
}

// TS: packages/workflow/src/to-ui-message-chunk.test.ts :: model step executions in createModelCallToUIChunkTransform > removes the write and execution ids from step boundaries
func TestTSPortModelStepRemovesIDsFromStepBoundaries(t *testing.T) {
	chunks := runTransform(t, cat(
		firstExecution,
		one(ModelCallStreamPart{Type: provider.ChunkTypeFinishStep, WriteID: "w-0", CommitAttemptID: "a"}),
		one(ModelCallStreamPart{Type: provider.ChunkTypeStartStep, WriteID: "w-1"}),
	))
	for _, c := range chunks {
		for _, k := range []string{"writeId", "commitAttemptId", "attemptId"} {
			if _, ok := c[k]; ok {
				t.Fatalf("chunk %v carries %s", c, k)
			}
		}
	}
}

// TS: packages/workflow/src/to-ui-message-chunk.test.ts :: model step executions in createModelCallToUIChunkTransform > forwards parts with different write ids
func TestTSPortModelStepForwardsDifferentWriteIDs(t *testing.T) {
	chunks := runTransform(t, []ModelCallStreamPart{
		{Type: provider.ChunkTypeFinishStep, WriteID: "w-0"},
		{Type: provider.ChunkTypeStartStep, WriteID: "w-1"},
		{Type: provider.ChunkTypeFinishStep, WriteID: "w-2"},
		{Type: provider.ChunkTypeStartStep, WriteID: "w-3"},
	})
	// One from the transform itself.
	if n := countType(chunks, "start-step"); n != 3 {
		t.Fatalf("start-step chunks = %d, want 3", n)
	}
}

// TS: packages/workflow/src/to-ui-message-chunk.test.ts :: model step executions in createModelCallToUIChunkTransform > resumes at a UI chunk index when executions overlapped
func TestTSPortModelStepResumesAtUIChunkIndexWithOverlap(t *testing.T) {
	parts := cat(interleave(firstExecution, secondExecution, 3), one(commitStep("a")))
	canonical := runTransform(t, parts)
	for cursor := 0; cursor <= len(canonical); cursor++ {
		resumed := runTransform(t, parts, ModelCallToUIChunkTransformOptions{UIStartIndex: cursor})
		got := append(append([]ai.UIMessageChunk{}, canonical[:cursor]...), resumed...)
		if !reflect.DeepEqual(got, canonical) {
			t.Fatalf("cursor %s: got %v\nwant %v", strconv.Itoa(cursor), got, canonical)
		}
	}
}

// v053Part is a part as v0.5.3 persisted it: encoding/json of
// provider.StreamChunk with no execution ids.
func v053Part(t *testing.T, typ, id, text string) []byte {
	t.Helper()
	b, err := json.Marshal(ModelCallStreamPart{Type: provider.ChunkType(typ), ID: id, Text: text})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "ttemptId") || strings.Contains(string(b), "writeId") {
		t.Fatalf("a part without ids encodes ids: %s", b)
	}
	return b
}

// A stream written by v0.5.3 (no ids) decodes and is forwarded exactly as
// before: every part in place, reset-step included, the error not withheld.
func TestModelStepV053StreamForwardedAsBefore(t *testing.T) {
	lines := [][]byte{
		[]byte(`{"Type":"reset-step","ID":"","Text":"","Reasoning":"","Raw":null,"ToolCall":null,"ToolResult":null,"ToolApprovalRequest":null,"ToolApprovalResponse":null,"Usage":null,"FinishReason":"","RawFinishReason":"","StoppedBy":"","ContextManagement":null,"AbortReason":"","Warnings":null,"CustomContent":null,"ReasoningFileContent":null,"SourceContent":null,"GeneratedFileContent":null,"ProviderMetadata":null,"Citations":null,"ResponseMetadata":null,"Err":null,"Request":null,"Response":null,"Performance":null,"SteeringMessage":null,"StepNumber":null}`),
		v053Part(t, "text-start", "0", ""),
		v053Part(t, "text", "0", "Hello"),
		v053Part(t, "text-end", "0", ""),
		v053Part(t, "error", "", "boom"),
		v053Part(t, "finish-step", "", ""),
		v053Part(t, "start-step", "", ""),
		[]byte(`{"Type":"tool-output-denied","ToolResult":{"ToolCallID":"call-1"}}`),
	}
	var parts []ModelCallStreamPart
	for _, l := range lines {
		var p ModelCallStreamPart
		if err := json.Unmarshal(l, &p); err != nil {
			t.Fatalf("decode %s: %v", l, err)
		}
		parts = append(parts, p)
	}
	got := runTransform(t, parts)
	want := []ai.UIMessageChunk{
		{"type": "start"}, {"type": "start-step"},
		{"type": "reset-step"},
		{"type": "text-start", "id": "0"},
		{"type": "text-delta", "id": "0", "delta": "Hello"},
		{"type": "text-end", "id": "0"},
		{"type": "error", "errorText": "An error occurred."},
		{"type": "finish-step"}, {"type": "start-step"},
		{"type": "tool-output-denied", "toolCallId": "call-1"},
		{"type": "finish-step"}, {"type": "finish"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %v\nwant %v", got, want)
	}
}

// commit-step has no UI representation (TS default branch: undefined).
func TestToUIMessageChunkCommitStepHasNoUIChunk(t *testing.T) {
	if c, ok := ToUIMessageChunk(commitStep("a")); ok {
		t.Fatalf("commit-step converted to %v", c)
	}
}

// The reader remembers at most 1024 write ids (TS MAX_RETAINED_WRITE_IDS),
// oldest first out. Beyond the bound, a repeat of a part whose id was
// forgotten is forwarded again; a repeat of a remembered id is dropped.
func TestModelStepWriteIDSetIsBounded(t *testing.T) {
	var parts []ModelCallStreamPart
	for i := 0; i <= 1024; i++ { // 1025 distinct ids: w-0 is forgotten
		parts = append(parts, ModelCallStreamPart{Type: provider.ChunkTypeStartStep, WriteID: "w-" + strconv.Itoa(i)})
	}
	parts = append(parts,
		ModelCallStreamPart{Type: provider.ChunkTypeStartStep, WriteID: "w-0"},    // forgotten: forwarded again (and w-1 is forgotten)
		ModelCallStreamPart{Type: provider.ChunkTypeStartStep, WriteID: "w-1024"}, // remembered: dropped
		ModelCallStreamPart{Type: provider.ChunkTypeStartStep, WriteID: "w-2"},    // remembered: dropped
	)
	tr, err := CreateModelCallToUIChunkTransform()
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, p := range parts {
		n += len(tr.Transform(p))
	}
	if n != 1026 {
		t.Fatalf("forwarded %d start-step parts, want 1026", n)
	}
	if len(tr.seenWriteIDs) != 1024 {
		t.Fatalf("remembered %d write ids, want 1024", len(tr.seenWriteIDs))
	}
}

// The reader retains the parts of at most 3 executions (TS
// MAX_RETAINED_ATTEMPTS), the earliest announced out first. Beyond the
// bound, a commit naming a forgotten execution is ignored (the shown
// execution stays) and that execution's later parts are dropped; a commit
// naming a retained execution still replaces the shown one.
func TestModelStepRetainedExecutionsAreBounded(t *testing.T) {
	var parts []ModelCallStreamPart
	for _, id := range []string{"a", "b", "c", "d"} {
		parts = append(parts,
			ModelCallStreamPart{Type: ChunkTypeResetStep, AttemptID: id},
			ModelCallStreamPart{Type: provider.ChunkTypeTextStart, ID: id, AttemptID: id},
		)
	}
	tr, err := CreateModelCallToUIChunkTransform()
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range parts {
		tr.Transform(p)
	}
	if len(tr.attempts) != 3 {
		t.Fatalf("retained %d executions, want 3", len(tr.attempts))
	}
	if out := tr.Transform(commitStep("a")); len(out) != 0 {
		t.Fatalf("commit of a forgotten execution emitted %v", out)
	}
	if out := tr.Transform(ModelCallStreamPart{Type: provider.ChunkTypeText, ID: "a", Text: "late", AttemptID: "a"}); len(out) != 0 {
		t.Fatalf("part of a forgotten execution forwarded: %v", out)
	}
	got := tr.Transform(commitStep("b"))
	// The announcing reset-step is not retained (TS returns before pushing
	// it), so the replay is the transform's reset-step and b's parts.
	want := []ai.UIMessageChunk{{"type": "reset-step"}, {"type": "text-start", "id": "b"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("commit of a retained execution: got %v, want %v", got, want)
	}
}

// Cancelling the reader while it withholds an execution's error closes the
// output without flushing (no withheld error leaks after cancel), and the
// goroutine ends.
func TestModelStepPipeClosesOnCancelWhileWithholding(t *testing.T) {
	tr, err := CreateModelCallToUIChunkTransform()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	in := make(chan ModelCallStreamPart)
	out := tr.Pipe(ctx, in)
	watchdog := time.NewTimer(20 * time.Second)
	defer watchdog.Stop()
	recv := func() (ai.UIMessageChunk, bool) {
		select {
		case c, ok := <-out:
			return c, ok
		case <-watchdog.C:
			t.Fatal("watchdog: no chunk")
		}
		return nil, false
	}
	send := func(p ModelCallStreamPart) {
		select {
		case in <- p:
		case <-watchdog.C:
			t.Fatal("watchdog: send blocked")
		}
	}
	recv() // start
	recv() // start-step
	send(ModelCallStreamPart{Type: ChunkTypeResetStep, AttemptID: "a"})
	if c, _ := recv(); c["type"] != "reset-step" {
		t.Fatalf("got %v, want reset-step", c)
	}
	send(ModelCallStreamPart{Type: provider.ChunkTypeError, Text: "boom", AttemptID: "a"})
	cancel()
	for {
		c, ok := recv()
		if !ok {
			return
		}
		if c["type"] == "error" {
			t.Fatalf("withheld error forwarded after cancel: %v", c)
		}
	}
}
