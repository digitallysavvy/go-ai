package workflow_test

// Round 118 integration: the "run caller code safely" helpers of four slices
// meet in one call. Core (goGuarded and the tool / approval recovers of
// pkg/ai), infra (policy.runApproval, telemetry.callCaller) and the workflow
// chat transport (infra) were verified on separate branches. One generated
// cross product drives a real ai.StreamText with a tool call whose Execute,
// approval function (direct and through pkg/policy) or telemetry integration
// faults with a panic or runtime.Goexit, consumed directly (no harness) and
// through the workflow chat transport (server: PipeUIMessageStreamToResponse;
// client: WorkflowChatTransport.SendMessages). Per cell: the stream ends (no
// hang), the outcome is the routed one for the site, a faulting approval never
// lets the tool run, and no goroutine is left (gosnap).

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/internal/gosnap"
	"github.com/digitallysavvy/go-ai/pkg/mcp"
	"github.com/digitallysavvy/go-ai/pkg/policy"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providers/openai"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
	"github.com/digitallysavvy/go-ai/pkg/workflow"
)

type r118integModel struct{}

func (r118integModel) SpecificationVersion() string   { return "v3" }
func (r118integModel) Provider() string               { return "r118integ" }
func (r118integModel) ModelID() string                { return "r118integ" }
func (r118integModel) SupportsTools() bool            { return true }
func (r118integModel) SupportsStructuredOutput() bool { return false }
func (r118integModel) SupportsImageInput() bool       { return false }
func (r118integModel) DoGenerate(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
	return nil, fmt.Errorf("r118integ: generate not used")
}
func (r118integModel) DoStream(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
	return &r118integStream{chunks: []provider.StreamChunk{
		{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: "call-1", ToolName: "probe", Arguments: map[string]interface{}{}}},
		{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonToolCalls},
	}}, nil
}

type r118integStream struct {
	chunks []provider.StreamChunk
	i      int
}

func (s *r118integStream) Next() (*provider.StreamChunk, error) {
	if s.i >= len(s.chunks) {
		return nil, io.EOF
	}
	c := s.chunks[s.i]
	s.i++
	return &c, nil
}
func (s *r118integStream) Err() error   { return nil }
func (s *r118integStream) Close() error { return nil }

// r118integTel faults in the method named by at.
type r118integTel struct {
	telemetry.NoopTelemetryIntegration
	at, kind string
}

func (t r118integTel) fault(where string) {
	if where != t.at {
		return
	}
	if t.kind == "panic" {
		panic("r118integ telemetry " + where)
	}
	runtime.Goexit()
}

func (t r118integTel) OnStart(ctx context.Context, e telemetry.TelemetryStartEvent) context.Context {
	t.fault("OnStart")
	return ctx
}
func (t r118integTel) OnToolExecutionStart(ctx context.Context, e telemetry.TelemetryToolCallStartEvent) context.Context {
	t.fault("OnToolExecutionStart")
	return ctx
}
func (t r118integTel) OnChunk(ctx context.Context, e telemetry.TelemetryChunkEvent) {
	t.fault("OnChunk")
}
func (t r118integTel) OnFinish(ctx context.Context, e telemetry.TelemetryFinishEvent) {
	t.fault("OnFinish")
}
func (t r118integTel) ExecuteTool(ctx context.Context, name string, args map[string]interface{}, execute func(context.Context, map[string]interface{}) (interface{}, error)) (interface{}, error) {
	t.fault("ExecuteTool")
	return execute(ctx, args)
}

func r118integFault(kind, what string) {
	if kind == "panic" {
		panic("r118integ " + what)
	}
	runtime.Goexit()
}

// r118integCell builds the StreamText options of one cell; ran counts real
// executions of the tool body.
func r118integCell(site, kind string, ran *atomic.Int32) ai.StreamTextOptions {
	tool := types.Tool{
		Name:       "probe",
		Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{}},
		Execute: func(ctx context.Context, args map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
			ran.Add(1)
			if site == "execute" {
				r118integFault(kind, "execute")
			}
			return "ok", nil
		},
	}
	opts := ai.StreamTextOptions{Model: r118integModel{}, Prompt: "p", Tools: []types.Tool{tool}}
	approvalFn := types.GenericToolApprovalFunc(func(types.ToolApprovalOptions) types.ToolApprovalResult {
		r118integFault(kind, "approval")
		return types.ToolApprovalResult{Status: types.ToolApprovalStatusApproved}
	})
	switch site {
	case "approval-direct":
		opts.ToolApproval = approvalFn
	case "approval-shadow-enforce":
		opts.ToolApproval = policy.Shadow(approvalFn, policy.ShadowOptions{Enforce: true})
	case "approval-wrapmcp":
		w := policy.WrapMCPTools(map[string]types.Tool{"probe": tool}, approvalFn)
		opts.ToolApproval = w.ToolApproval
	default:
		if strings.HasPrefix(site, "telemetry-") {
			on := true
			opts.Telemetry = &ai.TelemetrySettings{IsEnabled: &on, Integrations: []telemetry.TelemetryIntegration{r118integTel{at: strings.TrimPrefix(site, "telemetry-"), kind: kind}}}
		}
	}
	return opts
}

type r118integOutcome struct {
	types []string
	err   error
}

func (o r118integOutcome) count(typ string) int {
	n := 0
	for _, t := range o.types {
		if t == typ {
			n++
		}
	}
	return n
}

func r118integDirect(opts ai.StreamTextOptions) r118integOutcome {
	ctx := context.Background()
	res, err := ai.StreamText(ctx, opts)
	if err != nil {
		return r118integOutcome{err: err}
	}
	chunks, errs := ai.ToUIMessageStream(ctx, res.Stream())
	return r118integDrain(chunks, errs)
}

func r118integDrain(chunks <-chan ai.UIMessageChunk, errs <-chan error) r118integOutcome {
	var o r118integOutcome
	for chunks != nil || errs != nil {
		select {
		case c, ok := <-chunks:
			if !ok {
				chunks = nil
				continue
			}
			typ, _ := c["type"].(string)
			o.types = append(o.types, typ)
		case e, ok := <-errs:
			if !ok {
				errs = nil
				continue
			}
			if e != nil && o.err == nil {
				o.err = e
			}
		}
	}
	return o
}

func r118integTransport(opts ai.StreamTextOptions) r118integOutcome {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "no reconnect", http.StatusNotFound)
			return
		}
		res, err := ai.StreamText(r.Context(), opts)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("x-workflow-run-id", "run-r118integ")
		_ = ai.PipeUIMessageStreamToResponse(r.Context(), res, w)
	}))
	defer srv.Close()
	tr := workflow.NewWorkflowChatTransport(workflow.WorkflowChatTransportOptions{API: srv.URL, MaxConsecutiveErrors: 0, MaxConsecutiveErrorsSet: true})
	chunks, errs := tr.SendMessages(context.Background(), ai.ChatTransportSendMessagesRequest{ChatID: "c"})
	o := r118integDrain(chunks, errs)
	srv.CloseClientConnections()
	return o
}

// r118integJudge is the oracle of one cell. Routed outcomes (the documented
// ones, migration guide part 2 "caller code panics and Goexit become errors"):
//   - Execute and a telemetry integration's ExecuteTool run inside the tool
//     call: a fault is the stream's error (one "error" chunk, no tool output).
//   - an approval function that faults never lets the tool run: a panic, and
//     a Goexit under pkg/policy (runApproval), is a denial; a Goexit in an
//     approval function given to StreamText directly fails the stream.
//   - a telemetry lifecycle callback is ignored (TS mergeCallbacks,
//     allSettled): the call completes with the tool's output.
func r118integJudge(t *testing.T, path, site, kind string, ran int32, o r118integOutcome) {
	t.Helper()
	desc := fmt.Sprintf("ran=%d chunks=%v err=%v", ran, o.types, o.err)
	if n := o.count("error"); n > 1 {
		t.Fatalf("%d error chunks, want at most one: %s", n, desc)
	}
	wantStreamError := func() {
		if o.err == nil || o.count("error") != 1 {
			t.Fatalf("want the stream's error (one error chunk and an error): %s", desc)
		}
		if o.count("tool-output-available") != 0 || o.count("finish") != 0 {
			t.Fatalf("a failed stream also reported a tool output or a finish: %s", desc)
		}
		if path == "direct" && kind == "panic" && !strings.Contains(o.err.Error(), "r118integ") {
			t.Fatalf("the stream's error does not carry the panic value: %s", desc)
		}
	}
	switch {
	case site == "execute":
		if ran != 1 {
			t.Fatalf("Execute ran %d times, want 1: %s", ran, desc)
		}
		wantStreamError()
	case site == "telemetry-ExecuteTool":
		if ran != 0 {
			t.Fatalf("the tool ran although the integration's ExecuteTool faulted before calling it: %s", desc)
		}
		wantStreamError()
	case strings.HasPrefix(site, "approval-"):
		if ran != 0 {
			t.Fatalf("a faulting approval function let the tool run: %s", desc)
		}
		if site == "approval-direct" && kind == "goexit" {
			wantStreamError()
			return
		}
		if o.err != nil || o.count("error") != 0 || o.count("tool-output-denied") != 1 || o.count("finish") != 1 {
			t.Fatalf("want one tool-output-denied and a finished stream: %s", desc)
		}
	case strings.HasPrefix(site, "telemetry-"):
		if ran != 1 || o.err != nil || o.count("error") != 0 || o.count("tool-output-available") != 1 || o.count("finish") != 1 {
			t.Fatalf("a faulting telemetry callback changed the call (want the tool output and a finish, no error): %s", desc)
		}
	default:
		t.Fatalf("no oracle for site %q", site)
	}
}

func TestR118integCallerFaultsEndToEnd(t *testing.T) {
	sites := []string{"execute", "approval-direct", "approval-shadow-enforce", "approval-wrapmcp",
		"telemetry-OnStart", "telemetry-OnToolExecutionStart", "telemetry-OnChunk", "telemetry-OnFinish", "telemetry-ExecuteTool"}
	for _, path := range []string{"direct", "transport"} {
		for _, site := range sites {
			for _, kind := range []string{"panic", "goexit"} {
				path, site, kind := path, site, kind
				t.Run(path+"/"+site+"/"+kind, func(t *testing.T) {
					snap := gosnap.Take()
					var ran atomic.Int32
					opts := r118integCell(site, kind, &ran)
					done := make(chan r118integOutcome, 1)
					go func() {
						if path == "direct" {
							done <- r118integDirect(opts)
						} else {
							done <- r118integTransport(opts)
						}
					}()
					var o r118integOutcome
					select {
					case o = <-done:
					case <-time.After(60 * time.Second):
						t.Fatal("the call never ended (hang)")
					}
					snap.Settled(t)
					r118integJudge(t, path, site, kind, ran.Load(), o)
				})
			}
		}
	}
}

// Provider side (callersweep meets core): a caller http.Client / SSEClient
// whose RoundTrip or response body Read faults, reached through a real
// streaming provider (OpenAI) during ai.StreamText, and an MCP tool call over
// the HTTP transport (a tool whose Execute calls MCPClient.CallTool) whose SSE
// response body faults.

// r118integFaultBody faults on its first Read.
type r118integFaultBody struct{ kind string }

func (b r118integFaultBody) Read([]byte) (int, error) {
	r118integFault(b.kind, "body read")
	return 0, io.EOF
}
func (r118integFaultBody) Close() error { return nil }

type r118integRT struct{ site, kind string }

func (rt r118integRT) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Body != nil {
		_, _ = io.Copy(io.Discard, req.Body)
		_ = req.Body.Close()
	}
	if rt.site == "roundtrip" {
		r118integFault(rt.kind, "roundtrip")
	}
	h := http.Header{}
	h.Set("Content-Type", "text/event-stream")
	return &http.Response{StatusCode: 200, Header: h, Body: r118integFaultBody{rt.kind}, Request: req}, nil
}

func r118integOpenAI(site, kind string) ai.StreamTextOptions {
	p := openai.New(openai.Config{APIKey: "r118integ-" + "key", BaseURL: "http://r118integ.invalid/v1", HTTPClient: &http.Client{Transport: r118integRT{site, kind}}})
	m, err := p.LanguageModel("gpt-4o")
	if err != nil {
		panic(err)
	}
	return ai.StreamTextOptions{Model: m, Prompt: "p"}
}

// r118integMCPClient answers server/discover with method-not-found and
// initialize with JSON, notifications with 202, the GET stream with 405 and
// tools/call with an SSE body that faults.
type r118integMCPClient struct{ kind string }

func (c r118integMCPClient) Do(req *http.Request) (*http.Response, error) {
	if req.Method != http.MethodPost {
		return &http.Response{StatusCode: http.StatusMethodNotAllowed, Header: http.Header{}, Body: io.NopCloser(bytes.NewReader(nil)), Request: req}, nil
	}
	var msg struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params struct {
			ProtocolVersion string `json:"protocolVersion"`
		} `json:"params"`
	}
	b, _ := io.ReadAll(req.Body)
	_ = req.Body.Close()
	_ = json.Unmarshal(b, &msg)
	h := http.Header{}
	switch {
	case msg.Method == "initialize":
		h.Set("Content-Type", "application/json")
		body := fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":%q,"capabilities":{"tools":{}},"serverInfo":{"name":"r118integ","version":"1"}}}`, msg.ID, msg.Params.ProtocolVersion)
		return &http.Response{StatusCode: 200, Header: h, Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
	case msg.Method == "server/discover":
		// a server without protocol discovery: the client falls back to initialize
		h.Set("Content-Type", "application/json")
		body := fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"error":{"code":-32601,"message":"Method not found"}}`, msg.ID)
		return &http.Response{StatusCode: 200, Header: h, Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
	case len(msg.ID) == 0:
		return &http.Response{StatusCode: http.StatusAccepted, Header: h, Body: io.NopCloser(bytes.NewReader(nil)), Request: req}, nil
	default:
		h.Set("Content-Type", "text/event-stream")
		return &http.Response{StatusCode: 200, Header: h, Body: r118integFaultBody{c.kind}, Request: req}, nil
	}
}

func r118integMCP(t *testing.T, kind string, ran, trErr, clErr *atomic.Int32) (ai.StreamTextOptions, func()) {
	tr := mcp.NewHTTPTransport(mcp.HTTPTransportConfig{URL: "http://r118integ.invalid/mcp", SSEClient: r118integMCPClient{kind}, OnError: func(error) { trErr.Add(1) }})
	c := mcp.NewMCPClient(tr, mcp.MCPClientConfig{OnError: func(error) { clErr.Add(1) }})
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := c.Connect(ctx); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	tool := types.Tool{
		Name:       "probe",
		Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{}},
		Execute: func(ctx context.Context, args map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
			ran.Add(1)
			res, err := c.CallTool(ctx, "probe", args)
			if err != nil {
				return nil, err
			}
			return res, nil
		},
	}
	return ai.StreamTextOptions{Model: r118integModel{}, Prompt: "p", Tools: []types.Tool{tool}}, func() { _ = c.Close() }
}

func TestR118integProviderAndMCPFaultsEndToEnd(t *testing.T) {
	for _, path := range []string{"direct", "transport"} {
		for _, site := range []string{"openai-roundtrip", "openai-body-read", "mcp-sse-body-read"} {
			for _, kind := range []string{"panic", "goexit"} {
				path, site, kind := path, site, kind
				t.Run(path+"/"+site+"/"+kind, func(t *testing.T) {
					snap := gosnap.Take()
					var ran, trErr, clErr atomic.Int32
					var opts ai.StreamTextOptions
					closeFn := func() {}
					switch site {
					case "openai-roundtrip":
						opts = r118integOpenAI("roundtrip", kind)
					case "openai-body-read":
						opts = r118integOpenAI("body", kind)
					default:
						opts, closeFn = r118integMCP(t, kind, &ran, &trErr, &clErr)
					}
					done := make(chan r118integOutcome, 1)
					go func() {
						if path == "direct" {
							done <- r118integDirect(opts)
						} else {
							done <- r118integTransport(opts)
						}
					}()
					var o r118integOutcome
					select {
					case o = <-done:
					case <-time.After(60 * time.Second):
						t.Fatal("the call never ended (hang)")
					}
					closeFn()
					snap.Settled(t)
					desc := fmt.Sprintf("ran=%d transport OnError=%d client OnError=%d chunks=%v err=%v", ran.Load(), trErr.Load(), clErr.Load(), o.types, o.err)
					if n := o.count("error"); n > 1 {
						t.Fatalf("%d error chunks, want at most one: %s", n, desc)
					}
					if strings.HasPrefix(site, "openai-") {
						// the provider stream is read on core's guarded goroutine: the stream's error
						if o.err == nil || o.count("error") != 1 || o.count("finish") != 0 {
							t.Fatalf("want the stream's error: %s", desc)
						}
						if path == "direct" && kind == "panic" && !strings.Contains(o.err.Error(), "r118integ") {
							t.Fatalf("the stream's error does not carry the panic value: %s", desc)
						}
						return
					}
					// MCP: CallTool fails, so the tool's Execute returns an error: one
					// tool-output-error, the stream finishes; the transport reports the
					// body fault to its OnError once.
					if ran.Load() != 1 || o.err != nil || o.count("error") != 0 || o.count("tool-output-error") != 1 || o.count("finish") != 1 {
						t.Fatalf("want one tool-output-error and a finished stream: %s", desc)
					}
					if trErr.Load() != 1 {
						t.Fatalf("the transport's OnError saw the SSE body fault %d times, want once: %s", trErr.Load(), desc)
					}
				})
			}
		}
	}
}
