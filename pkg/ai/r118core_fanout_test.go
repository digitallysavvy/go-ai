package ai

// Round 118 core: every consumer shape of one StreamTextResult, alone and all
// at once (concurrent), when the model stream fails (error return, panic,
// Goexit) at chunk 0, 1 or 2. Oracle: no consumer hangs; a consumer that reads
// to the end never sees a clean end after a failure (it sees an error, or the
// result's Err() is set for the channel shapes that have no error path); the
// consumers that read to the end agree on the failure; an early-exit consumer
// does not break the others; no goroutine is left.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/gosnap"
	"github.com/digitallysavvy/go-ai/pkg/provider"
)

type r118fanOut struct {
	name   string
	err    error // error the consumer saw (nil: clean end)
	chunks int
	hasErr bool // the shape can carry an error at all
}

func r118fanConsumers(res *StreamTextResult, ctx context.Context) map[string]func() r118fanOut {
	drainTS := func(name string, ts provider.TextStream) func() r118fanOut {
		return func() r118fanOut {
			o := r118fanOut{name: name, hasErr: true}
			for {
				_, err := ts.Next()
				if err != nil {
					if !errors.Is(err, io.EOF) {
						o.err = err
					}
					return o
				}
				o.chunks++
			}
		}
	}
	return map[string]func() r118fanOut{
		"Chunks": func() r118fanOut {
			o := r118fanOut{name: "Chunks"}
			for range res.Chunks() {
				o.chunks++
			}
			return o
		},
		"ChunksContext": func() r118fanOut {
			o := r118fanOut{name: "ChunksContext"}
			for range res.ChunksContext(ctx) {
				o.chunks++
			}
			return o
		},
		"Stream":     drainTS("Stream", res.Stream()),
		"NewStream":  drainTS("NewStream", res.NewStream()),
		"FullStream": drainTS("FullStream", res.FullStream()),
		"AllChunks": func() r118fanOut {
			o := r118fanOut{name: "AllChunks", hasErr: true}
			for _, err := range res.AllChunks(ctx) {
				if err != nil {
					o.err = err
					break
				}
				o.chunks++
			}
			return o
		},
		"TextDeltas": func() r118fanOut {
			o := r118fanOut{name: "TextDeltas", hasErr: true}
			for _, err := range res.TextDeltas(ctx) {
				if err != nil {
					o.err = err
					break
				}
				o.chunks++
			}
			return o
		},
		"ReadAll": func() r118fanOut {
			_, err := res.ReadAll()
			return r118fanOut{name: "ReadAll", err: err, hasErr: true}
		},
		"ConsumeStream": func() r118fanOut {
			return r118fanOut{name: "ConsumeStream", err: res.ConsumeStream(), hasErr: true}
		},
		"TextStreamResponse": func() r118fanOut {
			o := r118fanOut{name: "TextStreamResponse", hasErr: true}
			resp, err := res.ToTextStreamResponse(ctx, nil)
			if err != nil {
				o.err = err
				return o
			}
			_, o.err = io.ReadAll(resp.Body)
			return o
		},
		"UIMessageStreamResponse": func() r118fanOut {
			o := r118fanOut{name: "UIMessageStreamResponse", hasErr: true}
			var resp *http.Response
			resp, err := res.ToUIMessageStreamResponse(ctx, nil)
			if err != nil {
				o.err = err
				return o
			}
			b, rerr := io.ReadAll(resp.Body)
			o.err = rerr
			if rerr == nil && containsAny(string(b), `"type":"error"`) {
				o.err = errors.New("error chunk in body")
			}
			return o
		},
	}
}

func containsAny(s string, subs ...string) bool {
	for _, x := range subs {
		for i := 0; i+len(x) <= len(s); i++ {
			if s[i:i+len(x)] == x {
				return true
			}
		}
	}
	return false
}

func TestR118coreFanOutUnderFailure(t *testing.T) {
	names := []string{"Chunks", "ChunksContext", "Stream", "NewStream", "FullStream", "AllChunks", "TextDeltas", "ReadAll", "ConsumeStream", "TextStreamResponse", "UIMessageStreamResponse"}
	for _, kind := range []string{"return-error", "panic-string", "goexit"} {
		for _, at := range []int{0, 1, 2} {
			for _, mode := range []string{"all", "alone"} {
				kind, at, mode := kind, at, mode
				t.Run(fmt.Sprintf("%s/%d/%s", kind, at, mode), func(t *testing.T) {
					run := func(t *testing.T, only string) {
						snap := gosnap.Take()
						ctx, cancel := context.WithCancel(context.Background())
						defer cancel()
						s := &r118coreStream{kind: kind, at: at, release: make(chan struct{}), nextCtx: ctx}
						res, err := StreamText(ctx, StreamTextOptions{Model: &r118coreModel{s}, Prompt: "p"})
						if err != nil {
							t.Fatal(err)
						}
						cons := r118fanConsumers(res, ctx)
						var mu sync.Mutex
						var outs []r118fanOut
						var wg sync.WaitGroup
						for _, n := range names {
							if only != "" && n != only {
								continue
							}
							wg.Add(1)
							go func(f func() r118fanOut) {
								defer wg.Done()
								o := f()
								mu.Lock()
								outs = append(outs, o)
								mu.Unlock()
							}(cons[n])
						}
						done := make(chan struct{})
						go func() { wg.Wait(); close(done) }()
						select {
						case <-done:
						case <-time.After(30 * time.Second):
							t.Fatal("hang")
						}
						rerr := res.Err()
						if rerr == nil {
							t.Errorf("result Err() is nil after the failure")
						}
						for _, o := range outs {
							if o.hasErr && o.err == nil {
								t.Errorf("%s: clean end after a failure (chunks=%d, Err()=%v)", o.name, o.chunks, rerr)
							}
						}
						cancel()
						snap.Settled(t)
					}
					if mode == "all" {
						run(t, "")
						return
					}
					for _, n := range names {
						n := n
						t.Run(n, func(t *testing.T) { run(t, n) })
					}
				})
			}
		}
	}
}

// An early-exiting consumer (break, own ctx cancelled, own Close) must not cut
// the other consumers of the same result short, and must not leave a goroutine.
func TestR118coreFanOutEarlyExitDoesNotAffectOthers(t *testing.T) {
	exits := []string{"break-AllChunks", "cancel-AllChunks", "cancel-ChunksContext", "close-Stream", "close-NewStream", "break-TextDeltas", "cancel-TextStreamResponse", "close-UIMessageStreamResponseBody"}
	for _, exit := range exits {
		exit := exit
		t.Run(exit, func(t *testing.T) {
			snap := gosnap.Take()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			cctx, ccancel := context.WithCancel(ctx)
			defer ccancel()
			s := &r118coreStream{kind: "none", at: -1, release: make(chan struct{}), nextCtx: ctx}
			res, err := StreamText(ctx, StreamTextOptions{Model: &r118coreModel{s}, Prompt: "p"})
			if err != nil {
				t.Fatal(err)
			}
			var wg sync.WaitGroup
			wg.Add(1)
			go func() {
				defer wg.Done()
				switch exit {
				case "break-AllChunks":
					for range res.AllChunks(ctx) {
						break
					}
				case "cancel-AllChunks":
					for range res.AllChunks(cctx) {
						ccancel()
					}
				case "cancel-ChunksContext":
					for range res.ChunksContext(cctx) {
						ccancel()
					}
				case "close-Stream":
					ts := res.Stream()
					_, _ = ts.Next()
					_ = ts.Close()
				case "close-NewStream":
					ts := res.NewStream()
					_, _ = ts.Next()
					_ = ts.Close()
				case "break-TextDeltas":
					for range res.TextDeltas(ctx) {
						break
					}
				case "cancel-TextStreamResponse":
					resp, err := res.ToTextStreamResponse(cctx, nil)
					if err == nil {
						buf := make([]byte, 1)
						_, _ = resp.Body.Read(buf)
						ccancel()
						_, _ = io.Copy(io.Discard, resp.Body)
					}
				case "close-UIMessageStreamResponseBody":
					resp, err := res.ToUIMessageStreamResponse(ctx, nil)
					if err == nil {
						buf := make([]byte, 1)
						_, _ = resp.Body.Read(buf)
						_ = resp.Body.Close()
					}
				}
			}()
			type rr struct {
				text string
				err  error
			}
			got := make(chan rr, 1)
			go func() {
				text, err := res.ReadAll()
				got <- rr{text, err}
			}()
			select {
			case r := <-got:
				if r.err != nil || r.text != "ab" {
					t.Errorf("the other consumer got %q, %v; want \"ab\", nil", r.text, r.err)
				}
			case <-time.After(30 * time.Second):
				t.Fatal("hang")
			}
			wg.Wait()
			cancel()
			snap.Settled(t)
		})
	}
}
