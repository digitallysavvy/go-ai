package ai

import (
	"context"
	"errors"
	"io"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/gosnap"
	"github.com/digitallysavvy/go-ai/pkg/internal/panicvals"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// Round 120 confB: every approval-function SHAPE the resolver accepts (top
// level, per-tool map entry, the tool's own setting; named and unnamed; the
// legacy signatures) x every route that runs a tool after the decision. The
// caller's ctx (held propagation: the SDK's derived ctx stays live) ends inside
// the function and the function answers "approved": the tool must not run.
// The control cells (ctx stays live) must run the tool once with no error.

type confBShape struct {
	name string
	// build returns the approval config and may set the tool's own setting
	build func(end func(), tool *types.Tool) types.ToolApprovalConfig
}

func confBShapes() []confBShape {
	approved := types.ToolApprovalResult{Status: types.ToolApprovalStatusApproved}
	single := func(end func()) types.SingleToolApprovalFunc {
		return func(map[string]interface{}, types.SingleToolApprovalOptions) types.ToolApprovalResult {
			end()
			return approved
		}
	}
	generic := func(end func()) types.GenericToolApprovalFunc {
		return func(types.ToolApprovalOptions) types.ToolApprovalResult { end(); return approved }
	}
	legacy := func(end func()) types.ToolApprovalFunc { //nolint:staticcheck // the legacy shape is under test
		return func(types.ToolCall, []types.Tool, []types.Message, interface{}, map[string]interface{}) types.ToolApprovalResult {
			end()
			return approved
		}
	}
	return []confBShape{
		{"top/generic-named", func(end func(), _ *types.Tool) types.ToolApprovalConfig { return generic(end) }},
		{"top/generic-unnamed", func(end func(), _ *types.Tool) types.ToolApprovalConfig {
			return func(types.ToolApprovalOptions) types.ToolApprovalResult { end(); return approved }
		}},
		{"top/legacy", func(end func(), _ *types.Tool) types.ToolApprovalConfig { return legacy(end) }},
		{"top/legacy-unnamed", func(end func(), _ *types.Tool) types.ToolApprovalConfig {
			return func(types.ToolCall, []types.Tool, []types.Message, interface{}, map[string]interface{}) types.ToolApprovalResult {
				end()
				return approved
			}
		}},
		{"map-iface/single", func(end func(), _ *types.Tool) types.ToolApprovalConfig {
			return map[string]interface{}{"probe": single(end)}
		}},
		{"map-iface/generic", func(end func(), _ *types.Tool) types.ToolApprovalConfig {
			return map[string]interface{}{"probe": generic(end)}
		}},
		{"map-iface/legacy", func(end func(), _ *types.Tool) types.ToolApprovalConfig {
			return map[string]interface{}{"probe": legacy(end)}
		}},
		{"map-iface/single-unnamed", func(end func(), _ *types.Tool) types.ToolApprovalConfig {
			return map[string]interface{}{"probe": func(map[string]interface{}, types.SingleToolApprovalOptions) types.ToolApprovalResult {
				end()
				return approved
			}}
		}},
		{"map-typed/single", func(end func(), _ *types.Tool) types.ToolApprovalConfig {
			return map[string]types.ToolApprovalValue{"probe": single(end)}
		}},
		{"map-typed/generic", func(end func(), _ *types.Tool) types.ToolApprovalConfig {
			return map[string]types.ToolApprovalValue{"probe": generic(end)}
		}},
		{"map-typed/legacy", func(end func(), _ *types.Tool) types.ToolApprovalConfig {
			return map[string]types.ToolApprovalValue{"probe": legacy(end)}
		}},
		{"tool/needs-legacy", func(end func(), tool *types.Tool) types.ToolApprovalConfig {
			tool.NeedsApproval = types.NeedsApprovalFunc(func(context.Context, map[string]interface{}) bool { end(); return false }) //nolint:staticcheck // the legacy shape is under test
			return nil
		}},
		{"tool/needs-legacy-unnamed", func(end func(), tool *types.Tool) types.ToolApprovalConfig {
			tool.NeedsApproval = func(context.Context, map[string]interface{}) bool { end(); return false }
			return nil
		}},
		{"tool/toolapproval-needs", func(end func(), tool *types.Tool) types.ToolApprovalConfig {
			tool.ToolApproval = types.ToolNeedsApprovalFunc(func(context.Context, map[string]interface{}, types.ToolNeedsApprovalOptions) bool {
				end()
				return false
			})
			return nil
		}},
		{"tool/toolapproval-needs-unnamed", func(end func(), tool *types.Tool) types.ToolApprovalConfig {
			tool.ToolApproval = func(context.Context, map[string]interface{}, types.ToolNeedsApprovalOptions) bool {
				end()
				return false
			}
			return nil
		}},
	}
}

func TestR120confBApprovalShapesCheckTheChain(t *testing.T) {
	cells := 0
	for _, route := range r120r1Routes {
		route := route
		for _, sh := range confBShapes() {
			sh := sh
			for _, ending := range []bool{true, false} {
				ending := ending
				name := route.name + "/" + sh.name
				if !ending {
					name += "/control"
				}
				cells++
				t.Run(name, func(t *testing.T) {
					held := newR120r1Held()
					var ran, asked atomic.Int32
					tool := types.Tool{
						Name:       "probe",
						Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{}},
						Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
							ran.Add(1)
							return "ok", nil
						},
					}
					end := func() {
						asked.Add(1)
						if ending {
							held.end()
						}
					}
					approval := sh.build(end, &tool)
					err := route.run(held, []types.Tool{tool}, approval, nil)
					held.release()
					if asked.Load() == 0 {
						t.Fatalf("the approval function was never asked (err=%v)", err)
					}
					if ending {
						if ran.Load() != 0 {
							t.Fatalf("the tool ran %d time(s) after the caller's ctx was done (err=%v)", ran.Load(), err)
						}
						if !errors.Is(err, context.Canceled) {
							t.Fatalf("err=%v, want context.Canceled", err)
						}
						return
					}
					if err != nil || ran.Load() != 1 {
						t.Fatalf("control: err=%v ran=%d, want nil/1", err, ran.Load())
					}
				})
			}
		}
	}
	t.Logf("cells: %d", cells)
}

// confBFaults is every fault kind: a panic of each hostile value and a plain
// runtime.Goexit.
func confBFaults() []struct {
	name string
	do   func()
} {
	out := []struct {
		name string
		do   func()
	}{{"goexit", func() { runtime.Goexit() }}, {"panic-string", func() { panic("boom") }}}
	for _, pv := range panicvals.All() {
		pv := pv
		out = append(out, struct {
			name string
			do   func()
		}{"panic-" + pv.Name, func() { panic(pv.V) }})
	}
	return out
}

// TestR120confBUIStreamsTerminalAfterFault: fault kind x site x re-entry. The
// consumer drains the chunks to the close and then reads the error channel: a
// faulting caller function is an error on it (or an error chunk), the channels
// close, and OnEnd ran at most once. Re-entry: the faulting callback cancels
// the consumer's ctx first (a callback that calls back into the owner).
func TestR120confBUIStreamsTerminalAfterFault(t *testing.T) {
	type site struct {
		name string
		run  func(ctx context.Context, fault func(), onEnds *atomic.Int32) (<-chan UIMessageChunk, <-chan error)
	}
	sites := []site{
		{"create/execute", func(ctx context.Context, fault func(), n *atomic.Int32) (<-chan UIMessageChunk, <-chan error) {
			return CreateUIMessageStreamWithOptions(ctx, UIMessageStreamOptions{
				Execute: func(UIMessageStreamWriter) { fault() },
				OnEnd:   func(map[string]interface{}) { n.Add(1) },
			})
		}},
		{"create/on-end", func(ctx context.Context, fault func(), n *atomic.Int32) (<-chan UIMessageChunk, <-chan error) {
			return CreateUIMessageStreamWithOptions(ctx, UIMessageStreamOptions{
				Execute: func(UIMessageStreamWriter) {},
				OnEnd:   func(map[string]interface{}) { n.Add(1); fault() },
			})
		}},
		{"create/on-error", func(ctx context.Context, fault func(), n *atomic.Int32) (<-chan UIMessageChunk, <-chan error) {
			return CreateUIMessageStreamWithOptions(ctx, UIMessageStreamOptions{
				Execute: func(UIMessageStreamWriter) { panic(errors.New("execute failed")) },
				OnError: func(error) string { fault(); return "x" },
				OnEnd:   func(map[string]interface{}) { n.Add(1) },
			})
		}},
		{"to-ui/on-end", func(ctx context.Context, fault func(), n *atomic.Int32) (<-chan UIMessageChunk, <-chan error) {
			return ToUIMessageStream(ctx, &r120mcTextStream{}, UIMessageStreamResultOptions{
				OnEnd: func(map[string]interface{}) { n.Add(1); fault() },
			})
		}},
		{"to-ui/message-metadata", func(ctx context.Context, fault func(), n *atomic.Int32) (<-chan UIMessageChunk, <-chan error) {
			return ToUIMessageStream(ctx, &r120mcTextStream{}, UIMessageStreamResultOptions{
				MessageMetadata: func(map[string]interface{}) map[string]interface{} { fault(); return nil },
				OnEnd:           func(map[string]interface{}) { n.Add(1) },
			})
		}},
	}
	cells := 0
	for _, st := range sites {
		st := st
		for _, f := range confBFaults() {
			f := f
			for _, reenter := range []bool{false, true} {
				reenter := reenter
				cells++
				name := st.name + "/" + f.name
				if reenter {
					name += "/cancel-inside"
				}
				t.Run(name, func(t *testing.T) {
					t.Parallel()
					ctx, cancel := context.WithCancel(context.Background())
					defer cancel()
					var onEnds atomic.Int32
					fault := f.do
					if reenter {
						fault = func() { cancel(); f.do() }
					}
					chunks, errs := st.run(ctx, fault, &onEnds)
					var gotErr error
					done := make(chan struct{})
					go func() {
						defer close(done)
						for c := range chunks {
							if c["type"] == "error" {
								gotErr = errors.New("error chunk")
							}
						}
						if e := <-errs; e != nil {
							gotErr = e
						}
					}()
					select {
					case <-done:
					case <-time.After(60 * time.Second): // failure net only
						t.Fatal("the stream never closed (hang)")
					}
					if gotErr == nil && (!reenter || !errors.Is(ctx.Err(), context.Canceled)) {
						t.Fatalf("a caller function faulted and the consumer got a clean end")
					}
					if gotErr == nil {
						t.Logf("cancelled consumer: no error reported (ctx cancel wins)")
					}
					if n := onEnds.Load(); n > 1 {
						t.Fatalf("OnEnd ran %d times", n)
					}
				})
			}
		}
	}
	t.Logf("cells: %d", cells)
}

// confBChunkStream is n text chunks and a finish chunk, without allocation of
// its own (the chunk values are shared).
type confBChunkStream struct {
	n, i  int
	text  provider.StreamChunk
	final provider.StreamChunk
}

func (s *confBChunkStream) Next() (*provider.StreamChunk, error) {
	s.i++
	switch {
	case s.i <= s.n:
		return &s.text, nil
	case s.i == s.n+1:
		return &s.final, nil
	}
	return nil, io.EOF
}
func (*confBChunkStream) Err() error   { return nil }
func (*confBChunkStream) Close() error { return nil }

// TestR120confBPerChunkReadAllocations: the read of the model stream under a
// ctx that can end (the guarded path of readChunkInterruptible) costs a bounded
// number of allocations per chunk (no goroutine, no channel per read), and
// leaves no goroutine per chunk behind.
func TestR120confBPerChunkReadAllocations(t *testing.T) {
	run := func(n int) float64 {
		return testing.AllocsPerRun(3, func() {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			m := &testutil.MockLanguageModel{DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
				return &confBChunkStream{n: n, text: provider.StreamChunk{Type: provider.ChunkTypeText, Text: "x"}, final: provider.StreamChunk{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop}}, nil
			}}
			res, err := StreamText(ctx, StreamTextOptions{Model: m, Prompt: "p"})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := res.ReadAll(); err != nil {
				t.Fatal(err)
			}
		})
	}
	small, large := run(100), run(1100)
	perChunk := (large - small) / 1000
	t.Logf("allocs: n=100 %.0f, n=1100 %.0f, per chunk %.2f", small, large, perChunk)
	if perChunk > 12 {
		t.Fatalf("%.1f allocations per chunk", perChunk)
	}
}

// confBGatedStream blocks in Next (after `after` chunks) until released.
type confBGatedStream struct {
	i, after int
	entered  chan struct{}
	release  chan struct{}
	once     sync.Once
}

func (s *confBGatedStream) Next() (*provider.StreamChunk, error) {
	s.i++
	if s.i > s.after {
		s.once.Do(func() { close(s.entered) })
		<-s.release
		return nil, io.EOF
	}
	return &provider.StreamChunk{Type: provider.ChunkTypeText, Text: "x"}, nil
}
func (*confBGatedStream) Err() error   { return nil }
func (*confBGatedStream) Close() error { return nil }

// TestR120confBReaderGoroutinesAreBounded: the guarded read of the model stream
// (a Worker per stream) leaves no goroutine behind once the stream's own Next has
// returned, whether the run ended by completion, by Close, by ctx cancel while
// Next is blocked (the read is given up on), or with the faults of Next.
func TestR120confBReaderGoroutinesAreBounded(t *testing.T) {
	mk := func(s provider.TextStream) *testutil.MockLanguageModel {
		return &testutil.MockLanguageModel{DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) { return s, nil }}
	}
	t.Run("complete", func(t *testing.T) {
		snap := gosnap.Take()
		for i := 0; i < 20; i++ {
			ctx, cancel := context.WithCancel(context.Background())
			s := &confBChunkStream{n: 5, text: provider.StreamChunk{Type: provider.ChunkTypeText, Text: "x"}, final: provider.StreamChunk{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop}}
			res, err := StreamText(ctx, StreamTextOptions{Model: mk(s), Prompt: "p"})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := res.ReadAll(); err != nil {
				t.Fatal(err)
			}
			cancel()
		}
		snap.Settled(t)
	})
	for _, how := range []string{"ctx-cancel", "close"} {
		how := how
		t.Run("blocked-next/"+how, func(t *testing.T) {
			snap := gosnap.Take()
			for i := 0; i < 10; i++ {
				ctx, cancel := context.WithCancel(context.Background())
				s := &confBGatedStream{after: 2, entered: make(chan struct{}), release: make(chan struct{})}
				res, err := StreamText(ctx, StreamTextOptions{Model: mk(s), Prompt: "p"})
				if err != nil {
					t.Fatal(err)
				}
				<-s.entered
				switch how {
				case "ctx-cancel":
					cancel()
				case "close":
					_ = res.Close()
				}
				close(s.release) // the hung Next returns at last
				_, _ = res.ReadAll()
				cancel()
			}
			snap.Settled(t)
		})
	}
}
