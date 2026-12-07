package workflow_test

// Round 119 integration: fixes of the round-119 core and providers slices,
// verified on separate branches, meet in one call.
//
// (a) core C3 (an approval function that returns after the call's ctx is done
// does not let the tool run) across StreamText and the workflow chat
// transport, with the approval function given directly and through pkg/policy.
//
// (b) providers P1 (a WebSocket stream's run goroutine that faults after the
// last event is never a clean end) consumed through the public pkg/ai entry
// ai.StreamTranscription, which calls the same caller source's Cancel again on
// its own pipe goroutine when the provider stream fails.

import (
	"bufio"
	"context"
	"crypto/sha1" //nolint:gosec // RFC 6455 handshake
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/internal/gosnap"
	"github.com/digitallysavvy/go-ai/pkg/policy"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providers/openai"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/websocket/wstest"
	"github.com/digitallysavvy/go-ai/pkg/workflow"
)

// ---- (a) approval past ctx ----

// r119integApprovalCell: the approval function signals that it was entered,
// waits until the call's ctx (gate) is done, then approves.
func r119integApprovalCell(site string, gate func() <-chan struct{}, entered chan<- struct{}, ran *atomic.Int32, returned *atomic.Int32) ai.StreamTextOptions {
	tool := types.Tool{
		Name:       "probe",
		Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{}},
		Execute: func(ctx context.Context, args map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
			ran.Add(1)
			return "ok", nil
		},
	}
	opts := ai.StreamTextOptions{Model: r118integModel{}, Prompt: "p", Tools: []types.Tool{tool}}
	approvalFn := types.GenericToolApprovalFunc(func(types.ToolApprovalOptions) types.ToolApprovalResult {
		select {
		case entered <- struct{}{}:
		default:
		}
		<-gate()
		returned.Add(1)
		return types.ToolApprovalResult{Status: types.ToolApprovalStatusApproved}
	})
	switch site {
	case "direct":
		opts.ToolApproval = approvalFn
	case "shadow-enforce":
		opts.ToolApproval = policy.Shadow(approvalFn, policy.ShadowOptions{Enforce: true})
	case "wrapmcp":
		w := policy.WrapMCPTools(map[string]types.Tool{"probe": tool}, approvalFn)
		opts.ToolApproval = w.ToolApproval
	}
	return opts
}

func TestR119integApprovalPastCtxNeverRunsTheTool(t *testing.T) {
	for _, path := range []string{"direct", "transport"} {
		for _, site := range []string{"direct", "shadow-enforce", "wrapmcp"} {
			path, site := path, site
			t.Run(path+"/"+site, func(t *testing.T) {
				snap := gosnap.Take()
				var ran, returned atomic.Int32
				entered := make(chan struct{}, 1)
				var o r118integOutcome
				done := make(chan struct{})
				closeSrv := func() {}
				switch path {
				case "direct":
					ctx, cancel := context.WithCancel(context.Background())
					defer cancel()
					opts := r119integApprovalCell(site, ctx.Done, entered, &ran, &returned)
					go func() {
						defer close(done)
						res, err := ai.StreamText(ctx, opts)
						if err != nil {
							o = r118integOutcome{err: err}
							return
						}
						chunks, errs := ai.ToUIMessageStream(ctx, res.Stream())
						o = r118integDrain(chunks, errs)
					}()
					r119integWaitEntered(t, entered)
					cancel()
				case "transport":
					// the server's request ctx is the call's ctx; the client
					// cancels its request while the approval function waits
					var srvCtx atomic.Pointer[context.Context]
					ready := make(chan struct{})
					gate := func() <-chan struct{} { <-ready; return (*srvCtx.Load()).Done() }
					var opts ai.StreamTextOptions
					srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						if r.Method != http.MethodPost {
							http.Error(w, "no reconnect", http.StatusNotFound)
							return
						}
						// read the request to its end, as a real handler does (it decodes
						// the messages): net/http starts the background read that cancels
						// r.Context() when the client goes away only after the body hit
						// EOF; without it the request ctx can outlive the client's
						// cancel and the approval below waits for ever (round 120
						// integration: the 892 s / 1907 s pkg/workflow runs)
						_, _ = io.Copy(io.Discard, r.Body)
						ctx := r.Context()
						srvCtx.Store(&ctx)
						close(ready)
						res, err := ai.StreamText(ctx, opts)
						if err != nil {
							http.Error(w, err.Error(), http.StatusInternalServerError)
							return
						}
						w.Header().Set("Content-Type", "text/event-stream")
						w.Header().Set("x-workflow-run-id", "run-r119integ")
						_ = ai.PipeUIMessageStreamToResponse(ctx, res, w)
					}))
					opts = r119integApprovalCell(site, gate, entered, &ran, &returned)
					cctx, ccancel := context.WithCancel(context.Background())
					tr := workflow.NewWorkflowChatTransport(workflow.WorkflowChatTransportOptions{API: srv.URL, MaxConsecutiveErrors: 0, MaxConsecutiveErrorsSet: true})
					go func() {
						defer close(done)
						chunks, errs := tr.SendMessages(cctx, ai.ChatTransportSendMessagesRequest{ChatID: "c"})
						o = r118integDrain(chunks, errs)
					}()
					r119integWaitEntered(t, entered)
					ccancel()
					closeSrv = srv.Close
				}
				select {
				case <-done:
				case <-time.After(60 * time.Second): // failure net only
					t.Fatal("the call never ended (hang)")
				}
				// the server handler (transport: Close waits for it) and every
				// SDK goroutine end before the oracle reads ran, so a late tool
				// run would be counted
				closeSrv()
				snap.Settled(t)
				desc := fmt.Sprintf("ran=%d approvalReturned=%d chunks=%v err=%v", ran.Load(), returned.Load(), o.types, o.err)
				if returned.Load() != 1 {
					t.Fatalf("the approval function did not return exactly once: %s", desc)
				}
				if ran.Load() != 0 {
					t.Fatalf("an approval that returned after the call's ctx was done let the tool run: %s", desc)
				}
				if o.count("tool-output-available") != 0 || o.count("error") > 1 {
					t.Fatalf("a tool output, or more than one error chunk, after a cancelled approval: %s", desc)
				}
			})
		}
	}
}

func r119integWaitEntered(t *testing.T, entered <-chan struct{}) {
	t.Helper()
	select {
	case <-entered:
	case <-time.After(60 * time.Second): // failure net only
		t.Fatal("the approval function was never called")
	}
}

// ---- (b) WebSocket source fault after the last event, through pkg/ai ----

// r119integSource is an idle audio source whose Cancel faults.
type r119integSource struct {
	mode    string // goexit-every | goexit-first | panic-every | panic-first
	cancels atomic.Int32
}

func (s *r119integSource) Next(ctx context.Context) ([]byte, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

func (s *r119integSource) Cancel(error) {
	n := s.cancels.Add(1)
	if strings.HasSuffix(s.mode, "-first") && n > 1 {
		return
	}
	if strings.HasPrefix(s.mode, "panic") {
		panic("r119integ source Cancel")
	}
	runtime.Goexit()
}

// r119integWSPeer answers the WebSocket handshake, sends the frames, then
// reads until the client goes.
type r119integWSPeer struct {
	ts    *httptest.Server
	mu    sync.Mutex
	conns []net.Conn
}

func r119integNewWSPeer(frames ...string) *r119integWSPeer {
	p := &r119integWSPeer{}
	p.ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
			http.Error(w, "websocket only", http.StatusBadRequest)
			return
		}
		h := sha1.Sum([]byte(r.Header.Get("Sec-WebSocket-Key") + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11")) //nolint:gosec // RFC 6455 requires SHA-1 for Sec-WebSocket-Accept
		conn, rw, err := w.(http.Hijacker).Hijack()
		if err != nil {
			return
		}
		p.mu.Lock()
		p.conns = append(p.conns, conn)
		p.mu.Unlock()
		resp := "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: " + base64.StdEncoding.EncodeToString(h[:]) + "\r\n"
		if pr := strings.TrimSpace(strings.Split(r.Header.Get("Sec-WebSocket-Protocol"), ",")[0]); pr != "" {
			resp += "Sec-WebSocket-Protocol: " + pr + "\r\n"
		}
		_, _ = rw.WriteString(resp + "\r\n")
		_ = rw.Flush()
		for _, f := range frames {
			if _, err := conn.Write(wstest.TextFrame(f)); err != nil {
				return
			}
		}
		r119integDrainConn(rw)
	}))
	return p
}

func r119integDrainConn(rw *bufio.ReadWriter) {
	buf := make([]byte, 64<<10)
	for {
		if _, err := rw.Read(buf); err != nil {
			return
		}
	}
}

func (p *r119integWSPeer) close() {
	p.mu.Lock()
	for _, c := range p.conns {
		_ = c.Close()
	}
	p.mu.Unlock()
	p.ts.Close()
}

// TestR119integWSSourceFaultAfterLastEventThroughAI: the OpenAI realtime
// transcription stream gets its completed event, then the caller's source
// Cancel (the run goroutine's last deferred call) faults while a consumer of
// ai.StreamTranscription's FullStream is waiting. The run goroutine's Goexit
// is a fault of the stream (providers P1): the consumer's terminal result
// must be an error, never a clean io.EOF. A panic in a source Cancel after the
// terminal state is dropped by ruling (wsguard), so those cells check only
// that the call ends, the result is consistent and nothing is left.
func TestR119integWSSourceFaultAfterLastEventThroughAI(t *testing.T) {
	const reps = 100
	for _, mode := range []string{"goexit-every", "goexit-first", "panic-every", "panic-first"} {
		mode := mode
		t.Run(mode, func(t *testing.T) {
			cleanEnds := 0
			for i := 0; i < reps; i++ {
				snap := gosnap.Take()
				peer := r119integNewWSPeer(`{"type":"conversation.item.input_audio_transcription.completed","item_id":"i","transcript":"hi"}`)
				src := &r119integSource{mode: mode}
				m := openai.NewTranscriptionModel(openai.New(openai.Config{APIKey: "test-key", BaseURL: peer.ts.URL}), "gpt-realtime-whisper")
				type end struct {
					parts int
					err   error
				}
				got := make(chan end, 1)
				go func() {
					res, err := ai.StreamTranscription(context.Background(), ai.StreamTranscriptionOptions{Model: m, Audio: src, InputAudioFormat: provider.AudioFormat{Type: "audio/pcm"}})
					if err != nil {
						got <- end{err: err}
						return
					}
					fs, err := res.FullStream()
					if err != nil {
						got <- end{err: err}
						return
					}
					var e end
					for {
						_, err := fs.Next()
						if err != nil {
							e.err = err
							break
						}
						e.parts++
					}
					_ = fs.Close()
					got <- e
				}()
				var e end
				select {
				case e = <-got:
				case <-time.After(60 * time.Second): // failure net only
					t.Fatalf("rep %d: the consumer never got a terminal result (hang)", i)
				}
				peer.close()
				snap.Settled(t)
				if src.cancels.Load() == 0 {
					t.Fatalf("rep %d: the source was never cancelled (the cell did not reach its fault)", i)
				}
				if i == 0 {
					t.Logf("%s rep 0: %d parts, terminal %v, source cancels %d", mode, e.parts, e.err, src.cancels.Load())
				}
				if errors.Is(e.err, io.EOF) {
					cleanEnds++
					if strings.HasPrefix(mode, "goexit") {
						t.Fatalf("rep %d: the consumer got a clean io.EOF after %d parts although the source's Cancel ended the stream's goroutine (cancels=%d)", i, e.parts, src.cancels.Load())
					}
				}
			}
			t.Logf("%s: %d of %d reps ended with a clean io.EOF", mode, cleanEnds, reps)
		})
	}
}
