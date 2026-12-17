package workflow

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// wsWatchdog bounds every wait of these tests.
const wsWatchdog = 20 * time.Second

// wsWritable records what a WorkflowAgent call writes to its Writable. It
// flags a Write or Close that overlaps another one.
type wsWritable struct {
	mu      sync.Mutex
	parts   []ModelCallStreamPart
	closes  int
	onWrite func(ctx context.Context, p ModelCallStreamPart) error
	active  atomic.Int32
	overlap atomic.Bool
}

func (w *wsWritable) enter() func() {
	if w.active.Add(1) > 1 {
		w.overlap.Store(true)
	}
	return func() { w.active.Add(-1) }
}

func (w *wsWritable) Write(ctx context.Context, p ModelCallStreamPart) error {
	defer w.enter()()
	if w.onWrite != nil {
		if err := w.onWrite(ctx, p); err != nil {
			return err
		}
	}
	w.mu.Lock()
	w.parts = append(w.parts, p)
	w.mu.Unlock()
	return nil
}

func (w *wsWritable) Close() error {
	defer w.enter()()
	w.mu.Lock()
	w.closes++
	w.mu.Unlock()
	return nil
}

func (w *wsWritable) snapshot() ([]ModelCallStreamPart, int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]ModelCallStreamPart(nil), w.parts...), w.closes
}

// wsModel answers every DoStream with stream(call, opts); call counts from 1.
type wsModel struct {
	wfMockModel
	mu     sync.Mutex
	n      int
	stream func(ctx context.Context, call int, o *provider.GenerateOptions) (provider.TextStream, error)
}

func (m *wsModel) DoStream(ctx context.Context, o *provider.GenerateOptions) (provider.TextStream, error) {
	m.mu.Lock()
	m.n++
	n := m.n
	m.mu.Unlock()
	return m.stream(ctx, n, o)
}

func (m *wsModel) calls() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.n
}

// wsChunks is a stream function that answers with fixed chunks.
func wsChunks(chunks ...provider.StreamChunk) func(context.Context, int, *provider.GenerateOptions) (provider.TextStream, error) {
	return func(context.Context, int, *provider.GenerateOptions) (provider.TextStream, error) {
		return testutil.NewMockTextStream(chunks), nil
	}
}

// wsToolThenText answers call 1 with a tool call of tool "t1" (id c1) and
// later calls with text.
func wsToolThenText(text string) func(context.Context, int, *provider.GenerateOptions) (provider.TextStream, error) {
	return func(_ context.Context, call int, _ *provider.GenerateOptions) (provider.TextStream, error) {
		if call == 1 {
			tc := types.ToolCall{ID: "c1", ToolName: "t1", Arguments: map[string]interface{}{}}
			return testutil.NewMockTextStream([]provider.StreamChunk{
				{Type: provider.ChunkTypeToolCall, ToolCall: &tc},
				{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonToolCalls},
			}), nil
		}
		return testutil.NewMockTextStream([]provider.StreamChunk{
			{Type: provider.ChunkTypeTextStart, ID: "t"},
			{Type: provider.ChunkTypeText, ID: "t", Text: text},
			{Type: provider.ChunkTypeTextEnd, ID: "t"},
			{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop},
		}), nil
	}
}

func wsTool() types.Tool {
	return types.Tool{Name: "t1", Parameters: map[string]interface{}{"type": "object"}, Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
		return "tool-ok", nil
	}}
}

// wsRun runs one stream call to its end and waits for its Writable.
func wsRun(t *testing.T, ctx context.Context, m provider.LanguageModel, tools []types.Tool, opts WorkflowStreamOptions) (*WorkflowStreamResult, error) {
	t.Helper()
	a, err := NewWorkflowAgent(WorkflowAgent{Model: m, Tools: tools})
	if err != nil {
		t.Fatal(err)
	}
	if opts.Prompt == "" && opts.Messages == nil {
		opts.Messages = []types.Message{userMsg("go")}
	}
	st, err := a.StreamWithOptions(ctx, opts)
	if err != nil {
		return nil, err
	}
	done := make(chan struct{})
	go func() { _ = st.ConsumeStream(); close(done) }()
	select {
	case <-done:
	case <-time.After(wsWatchdog):
		t.Fatal("watchdog: the run did not end")
	}
	wctx, cancel := context.WithTimeout(context.Background(), wsWatchdog)
	defer cancel()
	werr := st.WaitWritable(wctx)
	if wctx.Err() != nil {
		t.Fatal("watchdog: the Writable was not finished")
	}
	return st, werr
}

// wsUI runs the reader over parts and returns the UI chunk types (with the
// text of text deltas).
func wsUI(t *testing.T, parts []ModelCallStreamPart) []string {
	t.Helper()
	tr, err := CreateModelCallToUIChunkTransform()
	if err != nil {
		t.Fatal(err)
	}
	var out []ai.UIMessageChunk
	out = append(out, tr.Start()...)
	for _, p := range parts {
		out = append(out, tr.Transform(p)...)
	}
	out = append(out, tr.Flush()...)
	var types_ []string
	for _, c := range out {
		s, _ := c["type"].(string)
		if d, ok := c["delta"].(string); ok {
			s += ":" + d
		}
		if e, ok := c["errorText"].(string); ok {
			s += ":" + e
		}
		types_ = append(types_, s)
	}
	return types_
}

func wsTypes(parts []ModelCallStreamPart) []string {
	var out []string
	for _, p := range parts {
		out = append(out, string(p.Type))
	}
	return out
}

// wsStreamTypes reads a result's full stream.
func wsStreamTypes(t *testing.T, st *WorkflowStreamResult) []string {
	t.Helper()
	s := st.NewStream()
	var out []string
	for {
		c, err := s.Next()
		if err != nil {
			break
		}
		out = append(out, string(c.Type)+":"+c.Text)
	}
	return out
}

// The Writable of a tool step and a text step gets the TS doStreamStep /
// WorkflowAgent writes in order: reset-step announcing step 0, its tagged
// model parts, then (held) the tool result naming step 0 in
// commitAttemptId, the step boundaries, reset-step announcing step 1, its
// tagged parts, and finally the held finish part naming step 1, then Close.
func TestWorkflowWritableWritesTheTSOrder(t *testing.T) {
	w := &wsWritable{}
	m := &wsModel{stream: wsToolThenText("done")}
	st, err := wsRun(t, context.Background(), m, []types.Tool{wsTool()}, WorkflowStreamOptions{Writable: w, WriteIDPrefix: "p"})
	if err != nil {
		t.Fatal(err)
	}
	parts, closes := w.snapshot()
	steps := st.Steps()
	if len(steps) != 2 || steps[0].AttemptID == "" || steps[1].AttemptID == "" || steps[0].AttemptID == steps[1].AttemptID {
		t.Fatalf("step attempt ids = %+v", steps)
	}
	a0, a1 := steps[0].AttemptID, steps[1].AttemptID
	type want struct {
		typ                  provider.ChunkType
		attempt, commit, wid string
	}
	wants := []want{
		{ChunkTypeResetStep, a0, "", ""},
		{provider.ChunkTypeToolCall, a0, "", ""},
		{provider.ChunkTypeToolResult, "", a0, "p-0"},
		{provider.ChunkTypeFinishStep, "", "", "p-1"},
		{provider.ChunkTypeStartStep, "", "", "p-2"},
		{ChunkTypeResetStep, a1, "", ""},
		{provider.ChunkTypeTextStart, a1, "", ""},
		{provider.ChunkTypeText, a1, "", ""},
		{provider.ChunkTypeTextEnd, a1, "", ""},
		{provider.ChunkTypeFinish, "", a1, "p-3"},
	}
	if len(parts) != len(wants) {
		t.Fatalf("parts = %v", wsTypes(parts))
	}
	for i, wnt := range wants {
		p := parts[i]
		if p.Type != wnt.typ || p.AttemptID != wnt.attempt || p.CommitAttemptID != wnt.commit || p.WriteID != wnt.wid {
			t.Fatalf("part %d = %s attempt=%q commit=%q write=%q, want %+v", i, p.Type, p.AttemptID, p.CommitAttemptID, p.WriteID, wnt)
		}
	}
	if closes != 1 {
		t.Fatalf("Close calls = %d, want 1", closes)
	}
	if len(a0) != 8 || len(a1) != 8 {
		t.Fatalf("attempt ids %q %q, want 8 characters (TS createIdGenerator({size: 8}))", a0, a1)
	}
	got := strings.Join(wsUI(t, parts), " ")
	if want := "start start-step reset-step tool-input-available tool-output-available finish-step start-step reset-step text-start text-delta:done text-end finish-step finish"; got != want {
		t.Fatalf("ui = %s\nwant %s", got, want)
	}
}

// Without a Writable nothing changes: the full stream, the steps (no
// AttemptID, no "attemptId" key) and the error are what they are with a
// Writable apart from StepResult.AttemptID.
func TestWorkflowWritableAbsentLeavesTheRunUnchanged(t *testing.T) {
	run := func(w ModelCallStreamWriter) ([]string, []byte, []types.StepResult) {
		m := &wsModel{stream: wsToolThenText("done")}
		st, err := wsRun(t, context.Background(), m, []types.Tool{wsTool()}, WorkflowStreamOptions{Writable: w})
		if err != nil {
			t.Fatal(err)
		}
		if st.Err() != nil {
			t.Fatal(st.Err())
		}
		steps := st.Steps()
		for i := range steps {
			// Random per run, and the clock.
			steps[i].CallID, steps[i].Response.ID = "", ""
			steps[i].Performance = types.StepPerformance{}
			steps[i].Response.Timestamp = time.Time{}
		}
		raw, err := json.Marshal(steps)
		if err != nil {
			t.Fatal(err)
		}
		return wsStreamTypes(t, st), raw, steps
	}
	without, withoutJSON, withoutSteps := run(nil)
	with, _, withSteps := run(&wsWritable{})
	if strings.Join(without, "|") != strings.Join(with, "|") {
		t.Fatalf("stream without Writable %v, with %v", without, with)
	}
	for i := range withoutSteps {
		if withoutSteps[i].AttemptID != "" {
			t.Fatalf("step %d AttemptID %q without a Writable", i, withoutSteps[i].AttemptID)
		}
		if withSteps[i].AttemptID == "" {
			t.Fatalf("step %d has no AttemptID with a Writable", i)
		}
		withSteps[i].AttemptID = ""
	}
	withJSON, _ := json.Marshal(withSteps)
	if string(withJSON) != string(withoutJSON) {
		t.Fatalf("steps differ\nwithout %s\nwith    %s", withoutJSON, withJSON)
	}
	if strings.Contains(string(withoutJSON), "attemptId") {
		t.Fatalf("steps JSON without a Writable carries attemptId: %s", withoutJSON)
	}
}

// SendFinish false writes no finish part (the commit then goes on a
// commit-step part of its own); PreventClose leaves the Writable open.
func TestWorkflowWritableSendFinishAndPreventClose(t *testing.T) {
	f := false
	w := &wsWritable{}
	m := &wsModel{stream: wsChunks(provider.StreamChunk{Type: provider.ChunkTypeText, Text: "x"}, provider.StreamChunk{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop})}
	st, err := wsRun(t, context.Background(), m, nil, WorkflowStreamOptions{Writable: w, SendFinish: &f, PreventClose: true})
	if err != nil {
		t.Fatal(err)
	}
	parts, closes := w.snapshot()
	if closes != 0 {
		t.Fatalf("Close calls = %d with PreventClose", closes)
	}
	last := parts[len(parts)-1]
	if last.Type != ChunkTypeCommitStep || last.CommitAttemptID != st.Steps()[0].AttemptID {
		t.Fatalf("last part = %+v, want commit-step naming the step", last)
	}
	for _, p := range parts {
		if p.Type == provider.ChunkTypeFinish {
			t.Fatal("finish part written with SendFinish false")
		}
	}
	// The write id prefix is generated per call: 16 characters, then -n.
	if id := last.WriteID; len(id) != len("xxxxxxxxxxxxxxxx-0") || !strings.HasSuffix(id, "-0") {
		t.Fatalf("generated write id %q", id)
	}
}

// A Writable that blocks does not stall the call: the run ends while the
// Write is blocked, and the remaining parts are written once it returns.
func TestWorkflowWritableBlockingWriteDoesNotStallTheCall(t *testing.T) {
	release := make(chan struct{})
	blocked := make(chan struct{})
	var once sync.Once
	w := &wsWritable{onWrite: func(ctx context.Context, p ModelCallStreamPart) error {
		once.Do(func() { close(blocked) })
		<-release
		return nil
	}}
	m := &wsModel{stream: wsToolThenText("done")}
	a, _ := NewWorkflowAgent(WorkflowAgent{Model: m, Tools: []types.Tool{wsTool()}})
	st, err := a.StreamWithOptions(context.Background(), WorkflowStreamOptions{Messages: []types.Message{userMsg("go")}, Writable: w})
	if err != nil {
		t.Fatal(err)
	}
	ended := make(chan error, 1)
	go func() { ended <- st.ConsumeStream() }()
	select {
	case err := <-ended:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(wsWatchdog):
		t.Fatal("watchdog: the call waited for a blocked Write")
	}
	select {
	case <-blocked:
	case <-time.After(wsWatchdog):
		t.Fatal("watchdog: no Write")
	}
	if text := st.Text(); text != "done" {
		t.Fatalf("text = %q", text)
	}
	close(release)
	ctx, cancel := context.WithTimeout(context.Background(), wsWatchdog)
	defer cancel()
	if err := st.WaitWritable(ctx); err != nil {
		t.Fatal(err)
	}
	parts, closes := w.snapshot()
	if len(parts) != 10 || closes != 1 {
		t.Fatalf("parts %v closes %d", wsTypes(parts), closes)
	}
	if w.overlap.Load() {
		t.Fatal("overlapping Writable calls")
	}
}

// A Write that fails, panics, calls runtime.Goexit, or reports the Writable
// closed early stops the writing: nothing more is written, Close is called
// once, WaitWritable returns the failure, and the call's result is the
// same. The model's own error stays the call's error.
func TestWorkflowWritableFailingWriteStopsWritingOnly(t *testing.T) {
	boom := errors.New("model boom")
	writeErr := errors.New("write failed")
	cases := []struct {
		name  string
		fail  func() error
		check func(t *testing.T, err error)
	}{
		{"error", func() error { return writeErr }, func(t *testing.T, err error) {
			if !errors.Is(err, writeErr) {
				t.Fatalf("WaitWritable = %v", err)
			}
		}},
		{"closed early", func() error { return io.ErrClosedPipe }, func(t *testing.T, err error) {
			if !errors.Is(err, io.ErrClosedPipe) {
				t.Fatalf("WaitWritable = %v", err)
			}
		}},
		{"panic", func() error { panic("writer panic") }, func(t *testing.T, err error) {
			if err == nil || !strings.Contains(err.Error(), "writer panic") {
				t.Fatalf("WaitWritable = %v", err)
			}
		}},
		{"goexit", func() error { runtime.Goexit(); return nil }, func(t *testing.T, err error) {
			if err == nil {
				t.Fatal("WaitWritable = nil after a Goexit")
			}
		}},
	}
	for _, tc := range cases {
		for _, modelErr := range []bool{false, true} {
			name := tc.name
			if modelErr {
				name += "/model error"
			}
			t.Run(name, func(t *testing.T) {
				chunks := []provider.StreamChunk{{Type: provider.ChunkTypeText, Text: "a"}, {Type: provider.ChunkTypeText, Text: "b"}}
				if modelErr {
					chunks = append(chunks, provider.StreamChunk{Type: provider.ChunkTypeError, Err: boom})
				}
				chunks = append(chunks, provider.StreamChunk{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop})
				writes := 0
				w := &wsWritable{onWrite: func(context.Context, ModelCallStreamPart) error {
					writes++
					if writes == 2 {
						return tc.fail()
					}
					return nil
				}}
				st, werr := wsRun(t, context.Background(), &wsModel{stream: wsChunks(chunks...)}, nil, WorkflowStreamOptions{Writable: w})
				tc.check(t, werr)
				parts, closes := w.snapshot()
				if len(parts) != 1 || writes != 2 || closes != 1 {
					t.Fatalf("parts %v writes %d closes %d", wsTypes(parts), writes, closes)
				}
				if modelErr {
					if !errors.Is(st.Err(), boom) {
						t.Fatalf("call error = %v, want the model's", st.Err())
					}
				} else if st.Err() != nil || st.Text() != "ab" {
					t.Fatalf("call err %v text %q", st.Err(), st.Text())
				}
			})
		}
	}
}

// wsBlockingStream yields chunks, then blocks until ctx ends.
type wsBlockingStream struct {
	ctx    context.Context
	chunks []provider.StreamChunk
	i      int
}

func (s *wsBlockingStream) Next() (*provider.StreamChunk, error) {
	if s.i < len(s.chunks) {
		c := s.chunks[s.i]
		s.i++
		return &c, nil
	}
	<-s.ctx.Done()
	return nil, s.ctx.Err()
}
func (s *wsBlockingStream) Err() error   { return nil }
func (s *wsBlockingStream) Close() error { return nil }

// Cancelling the call closes everything: a Write blocked on its ctx
// returns, the parts not written are dropped, Close is called once and the
// writer goroutine ends; the call ends as aborted.
func TestWorkflowWritableCancelClosesEverything(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	inWrite := make(chan struct{})
	var once sync.Once
	var writeCtxErr atomic.Value
	w := &wsWritable{onWrite: func(wctx context.Context, p ModelCallStreamPart) error {
		if p.Type == provider.ChunkTypeText {
			once.Do(func() { close(inWrite) })
			<-wctx.Done()
			writeCtxErr.Store(wctx.Err())
			return wctx.Err()
		}
		return nil
	}}
	m := &wsModel{stream: func(sctx context.Context, _ int, _ *provider.GenerateOptions) (provider.TextStream, error) {
		return &wsBlockingStream{ctx: sctx, chunks: []provider.StreamChunk{{Type: provider.ChunkTypeText, Text: "x"}, {Type: provider.ChunkTypeText, Text: "y"}}}, nil
	}}
	a, _ := NewWorkflowAgent(WorkflowAgent{Model: m})
	st, err := a.StreamWithOptions(ctx, WorkflowStreamOptions{Messages: []types.Message{userMsg("go")}, Writable: w})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-inWrite:
	case <-time.After(wsWatchdog):
		t.Fatal("watchdog: no Write of the text part")
	}
	cancel()
	wctx, wcancel := context.WithTimeout(context.Background(), wsWatchdog)
	defer wcancel()
	werr := st.WaitWritable(wctx)
	if wctx.Err() != nil {
		t.Fatal("watchdog: the writer did not end after cancel")
	}
	if !errors.Is(werr, context.Canceled) || writeCtxErr.Load() == nil {
		t.Fatalf("WaitWritable = %v, write ctx err %v", werr, writeCtxErr.Load())
	}
	done := make(chan struct{})
	go func() { _ = st.ConsumeStream(); close(done) }()
	select {
	case <-done:
	case <-time.After(wsWatchdog):
		t.Fatal("watchdog: the call did not end after cancel")
	}
	parts, closes := w.snapshot()
	if closes != 1 {
		t.Fatalf("Close calls = %d", closes)
	}
	if got := wsTypes(parts); len(got) != 1 || got[0] != string(ChunkTypeResetStep) {
		t.Fatalf("parts = %v, want only the announcement", got)
	}
}

// wsPipe is a Writable that forwards to a channel the reader drains (the
// shared stream of a durable run); it ends the channel on Close. drop makes
// it stop forwarding (the process that wrote died) from the first part for
// which it returns true.
type wsPipe struct {
	mu     sync.Mutex
	ch     chan ModelCallStreamPart
	dead   bool
	drop   func(p ModelCallStreamPart) bool
	closed bool
}

func (w *wsPipe) Write(ctx context.Context, p ModelCallStreamPart) error {
	w.mu.Lock()
	if !w.dead && w.drop != nil && w.drop(p) {
		w.dead = true
	}
	dead := w.dead
	w.mu.Unlock()
	if dead {
		return nil
	}
	select {
	case w.ch <- p:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (w *wsPipe) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.closed {
		w.closed = true
		close(w.ch)
	}
	return nil
}

// wsReadUI drains the reader over ch into UI chunk strings.
func wsReadUI(t *testing.T, ch chan ModelCallStreamPart) func() []string {
	t.Helper()
	tr, err := CreateModelCallToUIChunkTransform()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), wsWatchdog)
	out := tr.Pipe(ctx, ch)
	res := make(chan []string, 1)
	go func() {
		var got []string
		for c := range out {
			s, _ := c["type"].(string)
			if d, ok := c["delta"].(string); ok {
				s += ":" + d
			}
			if e, ok := c["errorText"].(string); ok {
				s += ":" + e
			}
			if id, ok := c["toolCallId"].(string); ok && strings.HasPrefix(s, "tool-output") {
				s += ":" + id
			}
			got = append(got, s)
		}
		res <- got
	}()
	return func() []string {
		defer cancel()
		select {
		case got := <-res:
			if ctx.Err() != nil {
				t.Fatal("watchdog: the reader did not end")
			}
			return got
		case <-time.After(wsWatchdog):
			t.Fatal("watchdog: the reader did not end")
			return nil
		}
	}
}

func wsCount(got []string, s string) int {
	n := 0
	for _, g := range got {
		if g == s {
			n++
		}
	}
	return n
}

// A durable runtime runs the call again after a lost execution, with the
// same WriteIDPrefix and the same stream: the first run wrote the tool step,
// the held tool result and boundaries, announced step 1 and died. The
// re-run writes the held parts again with the same write ids; the reader
// shows each held part once and ends with the re-run's text.
func TestWorkflowWritableReaderRerunShowsHeldPartsOnce(t *testing.T) {
	ch := make(chan ModelCallStreamPart, 64)
	read := wsReadUI(t, ch)
	resets := 0
	first := &wsPipe{ch: ch, drop: func(p ModelCallStreamPart) bool {
		if p.Type == ChunkTypeResetStep {
			resets++
		}
		return resets == 2 && p.Type == provider.ChunkTypeText // died while streaming step 1
	}}
	if _, err := wsRun(t, context.Background(), &wsModel{stream: wsToolThenText("first")}, []types.Tool{wsTool()}, WorkflowStreamOptions{Writable: first, WriteIDPrefix: "call-1", PreventClose: true}); err != nil {
		t.Fatal(err)
	}
	second := &wsPipe{ch: ch}
	if _, err := wsRun(t, context.Background(), &wsModel{stream: wsToolThenText("second")}, []types.Tool{wsTool()}, WorkflowStreamOptions{Writable: second, WriteIDPrefix: "call-1"}); err != nil {
		t.Fatal(err)
	}
	got := read()
	if n := wsCount(got, "tool-output-available:c1"); n != 1 {
		t.Fatalf("tool result shown %d times: %v", n, got)
	}
	if wsCount(got, "text-delta:second") != 1 || wsCount(got, "text-delta:first") != 0 {
		t.Fatalf("ui = %v", got)
	}
	if got[len(got)-1] != "finish" {
		t.Fatalf("ui = %v", got)
	}
}

// An execution that wrote a model error and was abandoned (its process died
// before the workflow named it) never ends the reader's chat: the re-run's
// execution is committed and its output shown, the abandoned error never.
func TestWorkflowWritableReaderAbandonedErrorNeverShown(t *testing.T) {
	ch := make(chan ModelCallStreamPart, 64)
	read := wsReadUI(t, ch)
	boom := errors.New("abandoned execution failed")
	// The process dies right after it wrote the error part.
	first := &wsPipe{ch: ch}
	first.drop = func() func(ModelCallStreamPart) bool {
		seenErr := false
		return func(p ModelCallStreamPart) bool {
			if seenErr {
				return true
			}
			seenErr = p.Type == provider.ChunkTypeError
			return false
		}
	}()
	m1 := &wsModel{stream: wsChunks(
		provider.StreamChunk{Type: provider.ChunkTypeText, Text: "partial"},
		provider.StreamChunk{Type: provider.ChunkTypeError, Err: boom},
		provider.StreamChunk{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonError},
	)}
	if _, err := wsRun(t, context.Background(), m1, nil, WorkflowStreamOptions{Writable: first, WriteIDPrefix: "call-1", PreventClose: true}); err != nil {
		t.Fatal(err)
	}
	m2 := &wsModel{stream: wsChunks(
		provider.StreamChunk{Type: provider.ChunkTypeText, Text: "recovered"},
		provider.StreamChunk{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop},
	)}
	if _, err := wsRun(t, context.Background(), m2, nil, WorkflowStreamOptions{Writable: &wsPipe{ch: ch}, WriteIDPrefix: "call-1"}); err != nil {
		t.Fatal(err)
	}
	got := read()
	for _, g := range got {
		if strings.HasPrefix(g, "error") {
			t.Fatalf("abandoned error reached the UI: %v", got)
		}
	}
	if wsCount(got, "text-delta:recovered") != 1 || got[len(got)-1] != "finish" {
		t.Fatalf("ui = %v", got)
	}
}

// The model error of the execution the call continued with always reaches
// the reader, after the commit releases it.
func TestWorkflowWritableReaderCommittedErrorShown(t *testing.T) {
	for _, sendFinish := range []bool{true, false} {
		t.Run(map[bool]string{true: "finish part", false: "commit-step part"}[sendFinish], func(t *testing.T) {
			ch := make(chan ModelCallStreamPart, 64)
			read := wsReadUI(t, ch)
			boom := errors.New("committed execution failed")
			m := &wsModel{stream: wsChunks(
				provider.StreamChunk{Type: provider.ChunkTypeText, Text: "partial"},
				provider.StreamChunk{Type: provider.ChunkTypeError, Err: boom},
				provider.StreamChunk{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonError},
			)}
			sf := sendFinish
			st, err := wsRun(t, context.Background(), m, nil, WorkflowStreamOptions{Writable: &wsPipe{ch: ch}, SendFinish: &sf})
			if err != nil {
				t.Fatal(err)
			}
			if !errors.Is(st.Err(), boom) {
				t.Fatalf("call error = %v", st.Err())
			}
			got := read()
			// The reader's default OnError masks the text.
			if wsCount(got, "error:An error occurred.") != 1 {
				t.Fatalf("ui = %v, want the committed error once", got)
			}
		})
	}
}

// Writes are never concurrent, also with many parts and concurrent tools.
func TestWorkflowWritableWritesAreSerial(t *testing.T) {
	var chunks []provider.StreamChunk
	for i := 0; i < 200; i++ {
		chunks = append(chunks, provider.StreamChunk{Type: provider.ChunkTypeText, Text: "x"})
	}
	chunks = append(chunks, provider.StreamChunk{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop})
	w := &wsWritable{onWrite: func(context.Context, ModelCallStreamPart) error { runtime.Gosched(); return nil }}
	if _, err := wsRun(t, context.Background(), &wsModel{stream: wsChunks(chunks...)}, nil, WorkflowStreamOptions{Writable: w}); err != nil {
		t.Fatal(err)
	}
	parts, closes := w.snapshot()
	if w.overlap.Load() || len(parts) != 202 || closes != 1 {
		t.Fatalf("overlap %v parts %d closes %d", w.overlap.Load(), len(parts), closes)
	}
}
