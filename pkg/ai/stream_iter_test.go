package ai

import (
	"context"
	"errors"
	"fmt"
	"io"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/schema"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// iterStream is a scripted provider.TextStream that counts Close calls.
type iterStream struct {
	chunks []provider.StreamChunk
	err    error // returned after the chunks instead of io.EOF
	next   int
	closes atomic.Int32
}

func (s *iterStream) Next() (*provider.StreamChunk, error) {
	if s.next < len(s.chunks) {
		c := &s.chunks[s.next]
		s.next++
		return c, nil
	}
	if s.err != nil {
		return nil, s.err
	}
	return nil, io.EOF
}
func (s *iterStream) Err() error   { return s.err }
func (s *iterStream) Close() error { s.closes.Add(1); return nil }

func iterTextChunks(parts ...string) []provider.StreamChunk {
	out := []provider.StreamChunk{{Type: provider.ChunkTypeTextStart, ID: "t"}}
	for _, p := range parts {
		out = append(out, provider.StreamChunk{Type: provider.ChunkTypeText, ID: "t", Text: p})
	}
	return append(out, provider.StreamChunk{Type: provider.ChunkTypeTextEnd, ID: "t"})
}

func iterFinish() provider.StreamChunk {
	return provider.StreamChunk{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop, Usage: &types.Usage{}}
}

func iterModel(parts ...string) *testutil.MockLanguageModel {
	return &testutil.MockLanguageModel{
		DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
			return testutil.NewMockTextStream(append(iterTextChunks(parts...), iterFinish())), nil
		},
	}
}

// iterGateModel streams one text delta, then blocks until release is closed
// or the stream is closed.
func iterGateModel(release <-chan struct{}) *testutil.MockLanguageModel {
	return &testutil.MockLanguageModel{
		DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
			return &iterGateStream{
				chunks:  append(iterTextChunks("a"), iterFinish()),
				release: release,
				closed:  make(chan struct{}),
			}, nil
		},
	}
}

type iterGateStream struct {
	chunks  []provider.StreamChunk
	next    int
	release <-chan struct{}
	closed  chan struct{}
	once    sync.Once
	// atGate, when set, is called once when Next first waits at the gate.
	atGate func()
}

func (s *iterGateStream) Next() (*provider.StreamChunk, error) {
	if s.next == 2 { // after text-start and the delta
		if s.atGate != nil {
			s.atGate()
			s.atGate = nil
		}
		select {
		case <-s.release:
		case <-s.closed:
			return nil, io.EOF
		}
	}
	if s.next >= len(s.chunks) {
		return nil, io.EOF
	}
	c := &s.chunks[s.next]
	s.next++
	return c, nil
}
func (s *iterGateStream) Err() error   { return nil }
func (s *iterGateStream) Close() error { s.once.Do(func() { close(s.closed) }); return nil }

// waitIterGoroutines waits until the goroutine count is at most base.
func waitIterGoroutines(t *testing.T, base int) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		n := runtime.NumGoroutine()
		if n <= base {
			return
		}
		if time.Now().After(deadline) {
			buf := make([]byte, 1<<16)
			buf = buf[:runtime.Stack(buf, true)]
			t.Fatalf("goroutines = %d, baseline %d\n%s", n, base, buf)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestStreamChunks(t *testing.T) {
	boom := errors.New("boom")
	chunks := iterTextChunks("a", "b")
	tests := []struct {
		name       string
		stream     *iterStream
		breakAfter int // 0 = run to the end
		wantTypes  int
		wantErr    error
	}{
		{name: "normal end", stream: &iterStream{chunks: chunks}, wantTypes: 4},
		{name: "empty stream", stream: &iterStream{}, wantTypes: 0},
		{name: "error mid-stream", stream: &iterStream{chunks: chunks, err: boom}, wantTypes: 4, wantErr: boom},
		{name: "immediate error", stream: &iterStream{err: boom}, wantTypes: 0, wantErr: boom},
		{name: "wrapped EOF ends cleanly", stream: &iterStream{chunks: chunks, err: fmt.Errorf("done: %w", io.EOF)}, wantTypes: 4},
		{name: "early break", stream: &iterStream{chunks: chunks}, breakAfter: 2, wantTypes: 2},
		{name: "break on first", stream: &iterStream{chunks: chunks}, breakAfter: 1, wantTypes: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got int
			var gotErr error
			var errs int
			for c, err := range StreamChunks(tt.stream) {
				if err != nil {
					errs++
					gotErr = err
					if c != nil {
						t.Errorf("chunk with error = %v", c)
					}
					continue
				}
				got++
				if tt.breakAfter > 0 && got == tt.breakAfter {
					break
				}
			}
			if got != tt.wantTypes {
				t.Errorf("chunks = %d, want %d", got, tt.wantTypes)
			}
			if !errors.Is(gotErr, tt.wantErr) || (tt.wantErr != nil && errs != 1) {
				t.Errorf("err = %v (x%d), want %v once", gotErr, errs, tt.wantErr)
			}
			if n := tt.stream.closes.Load(); n != 1 {
				t.Errorf("Close calls = %d, want 1", n)
			}
		})
	}
}

func TestStreamChunks_NilStream(t *testing.T) {
	n := 0
	for c, err := range StreamChunks(nil) {
		n++
		if c != nil || err == nil {
			t.Errorf("got (%v, %v)", c, err)
		}
	}
	if n != 1 {
		t.Errorf("yields = %d, want 1", n)
	}
}

func TestStreamChunks_NoGoroutines(t *testing.T) {
	base := runtime.NumGoroutine()
	for i := 0; i < 20; i++ {
		s := &iterStream{chunks: iterTextChunks("a", "b")}
		for range StreamChunks(s) {
			break
		}
		for range StreamChunks(&iterStream{chunks: iterTextChunks("a")}) {
		}
	}
	waitIterGoroutines(t, base)
}

func TestStreamChunks_RangeTwice(t *testing.T) {
	s := &iterStream{chunks: iterTextChunks("a")}
	seq := StreamChunks(s)
	first, second := 0, 0
	for range seq {
		first++
	}
	for range seq {
		second++
	}
	if first != 3 || second != 0 {
		t.Errorf("first = %d, second = %d, want 3, 0 (the stream is consumed)", first, second)
	}
}

func TestStreamTextDeltas(t *testing.T) {
	boom := errors.New("boom")
	tests := []struct {
		name    string
		stream  *iterStream
		want    []string
		wantErr error
	}{
		{name: "text only, empty deltas skipped", stream: &iterStream{chunks: append(iterTextChunks("a", "", "b"),
			provider.StreamChunk{Type: provider.ChunkTypeReasoning, Reasoning: "r", Text: "ignored"}, iterFinish())}, want: []string{"a", "b"}},
		{name: "error", stream: &iterStream{chunks: iterTextChunks("a"), err: boom}, want: []string{"a"}, wantErr: boom},
		{name: "none", stream: &iterStream{}, want: nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got []string
			var gotErr error
			for s, err := range StreamTextDeltas(tt.stream) {
				if err != nil {
					gotErr = err
					continue
				}
				got = append(got, s)
			}
			if !reflect.DeepEqual(got, tt.want) || !errors.Is(gotErr, tt.wantErr) {
				t.Errorf("got %v, %v; want %v, %v", got, gotErr, tt.want, tt.wantErr)
			}
			if n := tt.stream.closes.Load(); n != 1 {
				t.Errorf("Close calls = %d, want 1", n)
			}
		})
	}
	// Early break after the first delta.
	s := &iterStream{chunks: iterTextChunks("a", "b", "c")}
	for range StreamTextDeltas(s) {
		break
	}
	if n := s.closes.Load(); n != 1 {
		t.Errorf("Close calls after break = %d, want 1", n)
	}
}

func startIter(t *testing.T, model provider.LanguageModel) *StreamTextResult {
	t.Helper()
	res, err := StreamText(context.Background(), StreamTextOptions{Model: model, Prompt: "go"})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

// iterTotalChunks counts the chunks of the full stream of a fresh result.
func iterTotalChunks(t *testing.T, model provider.LanguageModel) int {
	t.Helper()
	n := 0
	for _, err := range StreamChunks(startIter(t, model).NewStream()) {
		if err != nil {
			t.Fatal(err)
		}
		n++
	}
	return n
}

func TestStreamTextResult_AllChunks_EndToEnd(t *testing.T) {
	res := startIter(t, iterModel("Hello", ", ", "world"))
	var types []provider.ChunkType
	var text strings.Builder
	for c, err := range res.AllChunks(context.Background()) {
		if err != nil {
			t.Fatal(err)
		}
		types = append(types, c.Type)
		if c.Type == provider.ChunkTypeText {
			text.WriteString(c.Text)
		}
	}
	if text.String() != "Hello, world" {
		t.Errorf("text = %q", text.String())
	}
	if len(types) == 0 || types[len(types)-1] != provider.ChunkTypeFinish {
		t.Errorf("chunk types = %v, want to end with finish", types)
	}
	if got, err := res.ReadAll(); err != nil || got != "Hello, world" {
		t.Errorf("ReadAll = %q, %v", got, err)
	}
}

func TestStreamTextResult_AllChunks_NilContext(t *testing.T) {
	res := startIter(t, iterModel("x"))
	n := 0
	//nolint:staticcheck // nil ctx is documented as Background
	for _, err := range res.AllChunks(nil) {
		if err != nil {
			t.Fatal(err)
		}
		n++
	}
	if n == 0 {
		t.Error("no chunks")
	}
}

func TestStreamTextResult_TextDeltas_EndToEnd(t *testing.T) {
	res := startIter(t, iterModel("Hello", ", ", "world"))
	var got []string
	for s, err := range res.TextDeltas(context.Background()) {
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, s)
	}
	if want := []string{"Hello", ", ", "world"}; !reflect.DeepEqual(got, want) {
		t.Errorf("deltas = %v, want %v", got, want)
	}
}

func TestStreamTextResult_AllChunks_RangeTwiceResumes(t *testing.T) {
	res := startIter(t, iterModel("a", "b", "c"))
	// First range stops after two chunks; the second continues with the rest,
	// like two calls of Stream: no chunk is lost or repeated.
	var all []provider.StreamChunk
	n := 0
	for c, err := range res.AllChunks(context.Background()) {
		if err != nil {
			t.Fatal(err)
		}
		all = append(all, *c)
		if n++; n == 2 {
			break
		}
	}
	for c, err := range res.AllChunks(context.Background()) {
		if err != nil {
			t.Fatal(err)
		}
		all = append(all, *c)
	}
	var replay []provider.StreamChunk
	s := res.NewStream()
	for {
		c, err := s.Next()
		if err != nil {
			break
		}
		replay = append(replay, *c)
	}
	if len(all) != len(replay) {
		t.Fatalf("resumed %d chunks, full replay %d", len(all), len(replay))
	}
	for i := range all {
		if all[i].Type != replay[i].Type || all[i].Text != replay[i].Text {
			t.Errorf("chunk %d = %+v, want %+v", i, all[i], replay[i])
		}
	}
	// A third range finds the shared cursor at the end.
	for range res.AllChunks(context.Background()) {
		t.Error("unexpected chunk after the cursor reached the end")
	}
}

func TestStreamTextResult_AllChunks_MixedWithChunks(t *testing.T) {
	res := startIter(t, iterModel("a", "b", "c"))
	n := 0
	for _, err := range res.AllChunks(context.Background()) {
		if err != nil {
			t.Fatal(err)
		}
		if n++; n == 2 {
			break
		}
	}
	rest := 0
	for range res.Chunks() {
		rest++
	}
	if total := iterTotalChunks(t, iterModel("a", "b", "c")); n+rest != total {
		t.Errorf("2 via AllChunks + %d via Chunks, want %d in all", rest, total)
	}
}

func TestStreamTextResult_AllChunks_ConcurrentWithOtherAccessors(t *testing.T) {
	res := startIter(t, iterModel("a", "b", "c", "d"))
	var wg sync.WaitGroup
	results := make([]string, 4)
	wg.Add(4)
	go func() {
		defer wg.Done()
		for s, err := range res.TextDeltas(context.Background()) {
			if err != nil {
				t.Error(err)
			}
			results[0] += s
		}
	}()
	go func() { // independent replaying cursor
		defer wg.Done()
		for s, err := range StreamTextDeltas(res.NewStream()) {
			if err != nil {
				t.Error(err)
			}
			results[1] += s
		}
	}()
	go func() { // waits for the whole generation
		defer wg.Done()
		results[2], _ = res.ReadAll()
	}()
	go func() {
		defer wg.Done()
		for _, err := range StreamChunks(res.NewStream()) {
			if err != nil {
				t.Error(err)
			}
			results[3] += "x"
		}
	}()
	wg.Wait()
	for i, want := range []string{"abcd", "abcd", "abcd"} {
		if results[i] != want {
			t.Errorf("reader %d = %q, want %q", i, results[i], want)
		}
	}
	if results[3] == "" {
		t.Error("fourth reader saw no chunks")
	}
}

func TestStreamTextResult_AllChunks_BreakReleasesEverything(t *testing.T) {
	base := runtime.NumGoroutine()
	for i := 0; i < 10; i++ {
		res := startIter(t, iterModel("a", "b", "c"))
		for range res.AllChunks(context.Background()) {
			break
		}
		for range res.TextDeltas(context.Background()) {
			break
		}
		_ = res.Close()
		_, _ = res.ReadAll()
	}
	waitIterGoroutines(t, base)
}

func TestStreamTextResult_AllChunks_ContextCancel(t *testing.T) {
	release := make(chan struct{})
	res := startIter(t, iterGateModel(release))
	base := runtime.NumGoroutine()
	ctx, cancel := context.WithCancel(context.Background())
	var deltas []string
	var gotErr error
	done := make(chan struct{})
	go func() {
		defer close(done)
		for s, err := range res.TextDeltas(ctx) {
			if err != nil {
				gotErr = err
				continue
			}
			deltas = append(deltas, s)
			cancel() // the loop is now blocked waiting for the model
		}
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("iterator did not stop after the context was cancelled")
	}
	if !errors.Is(gotErr, context.Canceled) || !reflect.DeepEqual(deltas, []string{"a"}) {
		t.Errorf("deltas = %v, err = %v", deltas, gotErr)
	}
	// The shared cursor stays attached: after releasing the model a later
	// accessor still gets the remaining chunks.
	close(release)
	rest := 0
	for range res.AllChunks(context.Background()) {
		rest++
	}
	if rest == 0 {
		t.Error("cursor lost its remaining chunks after cancellation")
	}
	_ = res.Close()
	_, _ = res.ReadAll()
	waitIterGoroutines(t, base)
}

func TestStreamTextResult_AllChunks_PreCancelledContext(t *testing.T) {
	res := startIter(t, iterModel("a"))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	n := 0
	for c, err := range res.AllChunks(ctx) {
		n++
		if c != nil || !errors.Is(err, context.Canceled) {
			t.Errorf("got (%v, %v)", c, err)
		}
	}
	if n != 1 {
		t.Errorf("yields = %d, want 1", n)
	}
	// The chunk read before the cancellation was returned to the cursor.
	got := 0
	for range res.AllChunks(context.Background()) {
		got++
	}
	if want := iterTotalChunks(t, iterModel("a")); got != want {
		t.Errorf("chunks after pre-cancelled range = %d, want %d", got, want)
	}
}

func TestStreamTextResult_AllChunks_ResultClose(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	res := startIter(t, iterGateModel(release))
	base := runtime.NumGoroutine()
	done := make(chan struct{})
	n := 0
	go func() {
		defer close(done)
		for _, err := range res.AllChunks(context.Background()) {
			if err != nil {
				t.Error(err)
			}
			if n++; n == 2 {
				_ = res.Close() // from inside the loop, while the model blocks
			}
		}
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("iterator did not stop after the result was closed")
	}
	_, _ = res.ReadAll()
	waitIterGoroutines(t, base)
}

func TestStreamTextResult_AllChunks_StreamError(t *testing.T) {
	boom := errors.New("provider exploded")
	model := &testutil.MockLanguageModel{
		DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
			return testutil.NewMockTextStream([]provider.StreamChunk{
				{Type: provider.ChunkTypeTextStart, ID: "t"},
				{Type: provider.ChunkTypeText, ID: "t", Text: "partial"},
				{Type: provider.ChunkTypeError, Err: boom},
			}), nil
		},
	}
	res := startIter(t, model)
	// A model error part is an in-band chunk, as on Stream and Chunks.
	var text string
	var errPart error
	for c, err := range res.AllChunks(context.Background()) {
		if err != nil {
			continue
		}
		text += c.Text
		if c.Type == provider.ChunkTypeError {
			errPart = c.Err
		}
	}
	if text != "partial" || errPart == nil {
		t.Errorf("text = %q, error part = %v", text, errPart)
	}
}

func startSingle(t *testing.T, model provider.LanguageModel) *StreamTextSingleConsumerResult {
	t.Helper()
	res, err := StreamTextLowMemory(context.Background(), StreamTextOptions{Model: model, Prompt: "go"})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestStreamTextSingleConsumerResult_AllChunks(t *testing.T) {
	res := startSingle(t, iterModel("Hello", " there"))
	var text strings.Builder
	var last provider.ChunkType
	for c, err := range res.AllChunks(context.Background()) {
		if err != nil {
			t.Fatal(err)
		}
		last = c.Type
		text.WriteString(c.Text)
	}
	if text.String() != "Hello there" || last != provider.ChunkTypeFinish {
		t.Errorf("text = %q, last = %v", text.String(), last)
	}
	// Ranging again, or any other accessor, is refused.
	n := 0
	for c, err := range res.AllChunks(context.Background()) {
		n++
		if c != nil || !errors.Is(err, ErrStreamAlreadyConsumed) {
			t.Errorf("got (%v, %v)", c, err)
		}
	}
	if n != 1 {
		t.Errorf("second range yields = %d, want 1", n)
	}
	for _, err := range res.TextDeltas(context.Background()) {
		if !errors.Is(err, ErrStreamAlreadyConsumed) {
			t.Errorf("TextDeltas err = %v", err)
		}
	}
	if _, err := res.Stream(); !errors.Is(err, ErrStreamAlreadyConsumed) {
		t.Errorf("Stream err = %v", err)
	}
	if res.FinishReason() != types.FinishReasonStop {
		t.Errorf("finish = %v", res.FinishReason())
	}
}

func TestStreamTextSingleConsumerResult_TextDeltas(t *testing.T) {
	res := startSingle(t, iterModel("a", "b", "c"))
	var got []string
	for s, err := range res.TextDeltas(context.Background()) {
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, s)
	}
	if want := []string{"a", "b", "c"}; !reflect.DeepEqual(got, want) {
		t.Errorf("deltas = %v, want %v", got, want)
	}
}

func TestStreamTextSingleConsumerResult_ClaimIsLazyAndExclusive(t *testing.T) {
	res := startSingle(t, iterModel("a"))
	seq := res.AllChunks(context.Background()) // not ranged yet: nothing claimed
	if err := res.ConsumeStream(); err != nil {
		t.Fatal(err)
	}
	for _, err := range seq {
		if !errors.Is(err, ErrStreamAlreadyConsumed) {
			t.Errorf("err = %v, want ErrStreamAlreadyConsumed", err)
		}
	}
}

func TestStreamTextSingleConsumerResult_BreakCancelsGeneration(t *testing.T) {
	base := runtime.NumGoroutine()
	for i := 0; i < 10; i++ {
		res := startSingle(t, iterModel("a", "b", "c"))
		for range res.AllChunks(context.Background()) {
			break
		}
		_ = res.Close()
		_, _ = res.r.ReadAll()
	}
	waitIterGoroutines(t, base)
}

func TestStreamTextSingleConsumerResult_ContextCancel(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	res := startSingle(t, iterGateModel(release))
	base := runtime.NumGoroutine()
	ctx, cancel := context.WithCancel(context.Background())
	var gotErr error
	done := make(chan struct{})
	go func() {
		defer close(done)
		for s, err := range res.TextDeltas(ctx) {
			if err != nil {
				gotErr = err
				continue
			}
			if s == "a" {
				cancel()
			}
		}
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("iterator did not stop after the context was cancelled")
	}
	if !errors.Is(gotErr, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", gotErr)
	}
	_ = res.Close()
	_, _ = res.r.ReadAll()
	waitIterGoroutines(t, base)
}

var iterElemSchema = schema.NewSimpleJSONSchema(map[string]interface{}{"type": "string"})

func iterElemModel() *testutil.MockLanguageModel {
	return &testutil.MockLanguageModel{
		DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
			return testutil.NewMockTextStream(append(iterTextChunks(`{"elements":[`, `"one",`, `"two",`, `"three"]}`), iterFinish())), nil
		},
	}
}

func collectSeqElements(t *testing.T, seq func(func(ElementStreamResult[string], error) bool)) ([]string, error) {
	t.Helper()
	var got []string
	var gotErr error
	for e, err := range seq {
		if err != nil {
			gotErr = err
			continue
		}
		if e.Index != len(got) {
			t.Errorf("index = %d, want %d", e.Index, len(got))
		}
		got = append(got, e.Element)
	}
	return got, gotErr
}

func TestAllElements(t *testing.T) {
	maxItems := 2
	tests := []struct {
		name    string
		opts    ElementStreamOptions[string]
		want    []string
		wantErr string
	}{
		{name: "all elements", opts: ElementStreamOptions[string]{ElementSchema: iterElemSchema}, want: []string{"one", "two", "three"}},
		{name: "maxItems exceeded", opts: ElementStreamOptions[string]{ElementSchema: iterElemSchema, MaxItems: &maxItems},
			want: []string{"one", "two"}, wantErr: "elements array must contain at most 2 items"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := startIter(t, iterElemModel())
			got, err := collectSeqElements(t, AllElements(context.Background(), res, tt.opts))
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("elements = %v, want %v", got, tt.want)
			}
			if tt.wantErr == "" && err != nil {
				t.Errorf("err = %v", err)
			}
			if tt.wantErr != "" {
				var tve *providererrors.TypeValidationError
				if !errors.As(err, &tve) || !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("err = %v, want %q", err, tt.wantErr)
				}
			}
		})
	}
}

func TestAllElements_RangeTwiceReplays(t *testing.T) {
	res := startIter(t, iterElemModel())
	opts := ElementStreamOptions[string]{ElementSchema: iterElemSchema}
	for i := 0; i < 2; i++ {
		got, err := collectSeqElements(t, AllElements(context.Background(), res, opts))
		if err != nil || !reflect.DeepEqual(got, []string{"one", "two", "three"}) {
			t.Errorf("range %d = %v, %v", i, got, err)
		}
	}
}

func TestAllElements_MatchesElementStream(t *testing.T) {
	res := startIter(t, iterElemModel())
	opts := ElementStreamOptions[string]{ElementSchema: iterElemSchema}
	var viaChan []string
	for e := range ElementStream[string](res, opts) {
		viaChan = append(viaChan, e.Element)
	}
	viaSeq, err := collectSeqElements(t, AllElements(context.Background(), res, opts))
	if err != nil || !reflect.DeepEqual(viaChan, viaSeq) {
		t.Errorf("chan %v, seq %v, err %v", viaChan, viaSeq, err)
	}
}

func TestAllElements_EarlyBreak(t *testing.T) {
	base := runtime.NumGoroutine()
	for i := 0; i < 10; i++ {
		res := startIter(t, iterElemModel())
		n := 0
		for _, err := range AllElements(context.Background(), res, ElementStreamOptions[string]{ElementSchema: iterElemSchema}) {
			if err != nil {
				t.Fatal(err)
			}
			if n++; n == 1 {
				break
			}
		}
		// The result is untouched by the break and still readable.
		if text, err := res.ReadAll(); err != nil || !strings.Contains(text, "three") {
			t.Fatalf("ReadAll = %q, %v", text, err)
		}
	}
	waitIterGoroutines(t, base)
}

func TestAllElements_ContextCancel(t *testing.T) {
	t.Run("pre-cancelled", func(t *testing.T) {
		res := startIter(t, iterElemModel())
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		n := 0
		for e, err := range AllElements(ctx, res, ElementStreamOptions[string]{ElementSchema: iterElemSchema}) {
			n++
			if e.Element != "" || !errors.Is(err, context.Canceled) {
				t.Errorf("got (%v, %v)", e, err)
			}
		}
		if n != 1 {
			t.Errorf("yields = %d, want 1", n)
		}
	})
	t.Run("blocked on the model", func(t *testing.T) {
		release := make(chan struct{})
		defer close(release)
		model := &testutil.MockLanguageModel{
			DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
				return &iterGateStream{
					chunks:  append(iterTextChunks(`{"elements":["a","b"`, `]}`), iterFinish()),
					release: release,
					closed:  make(chan struct{}),
				}, nil
			},
		}
		res := startIter(t, model)
		base := runtime.NumGoroutine()
		ctx, cancel := context.WithCancel(context.Background())
		var got []string
		var gotErr error
		done := make(chan struct{})
		go func() {
			defer close(done)
			for e, err := range AllElements(ctx, res, ElementStreamOptions[string]{ElementSchema: iterElemSchema}) {
				if err != nil {
					gotErr = err
					continue
				}
				got = append(got, e.Element)
				cancel()
			}
		}()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Fatal("iterator did not stop after the context was cancelled")
		}
		if !reflect.DeepEqual(got, []string{"a"}) || !errors.Is(gotErr, context.Canceled) {
			t.Errorf("got %v, err %v", got, gotErr)
		}
		_, _ = res.ReadAll()
		waitIterGoroutines(t, base)
	})
}

func TestAllElementsWithOutput(t *testing.T) {
	maxItems := 2
	tests := []struct {
		name     string
		maxItems *int
		want     []string
		wantErr  bool
	}{
		{name: "all", want: []string{"one", "two", "three"}},
		{name: "maxItems", maxItems: &maxItems, want: []string{"one", "two"}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			output := ArrayOutput[string](ArrayOutputOptions[string]{ElementSchema: iterElemSchema, MaxItems: tt.maxItems})
			res, err := StreamText(context.Background(), StreamTextOptions{Model: iterElemModel(), Prompt: "p", Output: output})
			if err != nil {
				t.Fatal(err)
			}
			got, gotErr := collectSeqElements(t, AllElementsWithOutput(context.Background(), res, output))
			if !reflect.DeepEqual(got, tt.want) || (gotErr != nil) != tt.wantErr {
				t.Errorf("got %v, %v; want %v (err %v)", got, gotErr, tt.want, tt.wantErr)
			}
		})
	}
}

func TestAllElementsSingleConsumer(t *testing.T) {
	res := startSingle(t, iterElemModel())
	opts := ElementStreamOptions[string]{ElementSchema: iterElemSchema}
	got, err := collectSeqElements(t, AllElementsSingleConsumer(context.Background(), res, opts))
	if err != nil || !reflect.DeepEqual(got, []string{"one", "two", "three"}) {
		t.Errorf("got %v, %v", got, err)
	}
	// The claim is spent.
	_, err = collectSeqElements(t, AllElementsSingleConsumer(context.Background(), res, opts))
	if !errors.Is(err, ErrStreamAlreadyConsumed) {
		t.Errorf("second range err = %v", err)
	}
	// Another accessor claimed first.
	res2 := startSingle(t, iterElemModel())
	if err := res2.ConsumeStream(); err != nil {
		t.Fatal(err)
	}
	_, err = collectSeqElements(t, AllElementsSingleConsumer(context.Background(), res2, opts))
	if !errors.Is(err, ErrStreamAlreadyConsumed) {
		t.Errorf("after ConsumeStream err = %v", err)
	}
}

// resetSharedCursor makes the next Stream call hand out a fresh cursor, so a
// benchmark can range the same finished result repeatedly.
func resetSharedCursor(r *StreamTextResult) {
	r.mu.Lock()
	r.chunkBufReader = nil
	r.mu.Unlock()
}

func TestAllChunks_NoPerChunkAllocations(t *testing.T) {
	const bound = 12 // generous: the iterator's fixed cost is a few closures and a channel pair
	small := startIter(t, iterModel(make([]string, 10)...))
	large := startIter(t, iterModel(strings.Split(strings.Repeat("x", 1000), "")...))
	for _, r := range []*StreamTextResult{small, large} {
		_, _ = r.ReadAll()
	}
	rangeAll := func(r *StreamTextResult) func() {
		return func() {
			resetSharedCursor(r)
			for _, err := range r.AllChunks(context.Background()) {
				if err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	manual := func(r *StreamTextResult) func() {
		return func() {
			resetSharedCursor(r)
			s := r.Stream()
			for {
				if _, err := s.Next(); err != nil {
					return
				}
			}
		}
	}
	// What the wrapped accessor itself allocates per chunk.
	manualSmall := testing.AllocsPerRun(20, manual(small))
	manualLarge := testing.AllocsPerRun(20, manual(large))
	iterSmall := testing.AllocsPerRun(20, rangeAll(small))
	iterLarge := testing.AllocsPerRun(20, rangeAll(large))
	t.Logf("manual: %.0f / %.0f allocs, iterator: %.0f / %.0f (10 / ~1000 chunks)", manualSmall, manualLarge, iterSmall, iterLarge)
	if d := iterSmall - manualSmall; d > bound {
		t.Errorf("iterator adds %.0f allocations on 10 chunks, bound %d", d, bound)
	}
	if d := iterLarge - manualLarge; d > bound {
		t.Errorf("iterator adds %.0f allocations on ~1000 chunks, bound %d (per-chunk allocation)", d, bound)
	}
}

func TestStreamChunks_NoPerChunkAllocations(t *testing.T) {
	chunks := make([]provider.StreamChunk, 1000)
	for i := range chunks {
		chunks[i] = provider.StreamChunk{Type: provider.ChunkTypeText, Text: "x"}
	}
	allocs := testing.AllocsPerRun(20, func() {
		s := &iterStream{chunks: chunks}
		for _, err := range StreamChunks(s) {
			if err != nil {
				t.Fatal(err)
			}
		}
	})
	deltas := testing.AllocsPerRun(20, func() {
		s := &iterStream{chunks: chunks}
		for _, err := range StreamTextDeltas(s) {
			if err != nil {
				t.Fatal(err)
			}
		}
	})
	// The stream itself costs one allocation; closures a few more; 1000
	// chunks must not add 1000.
	if allocs > 8 || deltas > 10 {
		t.Errorf("allocs = %.0f (chunks), %.0f (deltas) for 1000 chunks", allocs, deltas)
	}
}
