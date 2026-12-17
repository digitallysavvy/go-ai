package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/sdkversion"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

type v060c6CtxKey struct{}

// v060c6Executor implements telemetry.LanguageModelCallExecutor: it puts a
// marker on the ctx the call runs in, records what it sees and optionally
// replaces a stream.
type v060c6Executor struct {
	telemetry.NoopTelemetryIntegration
	mu       sync.Mutex
	events   []telemetry.LanguageModelCallStartEvent
	observed []string
	bang     bool
}

func (x *v060c6Executor) ExecuteLanguageModelCall(ctx context.Context, e telemetry.LanguageModelCallStartEvent, execute func(context.Context) (interface{}, error)) (interface{}, error) {
	res, err := execute(context.WithValue(ctx, v060c6CtxKey{}, "executor"))
	x.mu.Lock()
	x.events = append(x.events, e)
	switch r := res.(type) {
	case *types.GenerateResult:
		x.observed = append(x.observed, v060c6JSON(r.RawRequest)+" "+r.RequestURL)
	case provider.TextStream:
		var body interface{}
		if rb, ok := r.(provider.StreamRequestBody); ok {
			body = rb.RequestBody()
		}
		url := ""
		if ru, ok := r.(provider.StreamRequestURL); ok {
			url = ru.RequestURL()
		}
		x.observed = append(x.observed, v060c6JSON(body)+" "+url)
		if x.bang {
			res = &v060c6BangStream{TextStream: r}
		}
	}
	x.mu.Unlock()
	return res, err
}

// v060c6BangStream appends "!" to every text delta (TS TransformStream
// `${chunk}!`).
type v060c6BangStream struct{ provider.TextStream }

func (s *v060c6BangStream) Next() (*provider.StreamChunk, error) {
	c, err := s.TextStream.Next()
	if c != nil && c.Type == provider.ChunkTypeText {
		cp := *c
		cp.Text += "!"
		return &cp, err
	}
	return c, err
}

func v060c6JSON(v interface{}) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func v060c6SecretModel(t *testing.T) *testutil.MockLanguageModel {
	return &testutil.MockLanguageModel{
		ProviderName: "prov", ModelName: "mod",
		DoGenerateFunc: func(ctx context.Context, _ *provider.GenerateOptions) (*types.GenerateResult, error) {
			if ctx.Value(v060c6CtxKey{}) != "executor" {
				t.Error("DoGenerate did not run in the executor's context")
			}
			return &types.GenerateResult{Text: "done", FinishReason: types.FinishReasonStop, RawRequest: r102telSecretBody(),
				RequestURL: "https://user:" + r102telBodySecret + "@api.example.com/v1/chat?key=" + r102telBodySecret}, nil
		},
		DoStreamFunc: func(ctx context.Context, _ *provider.GenerateOptions) (provider.TextStream, error) {
			if ctx.Value(v060c6CtxKey{}) != "executor" {
				t.Error("DoStream did not run in the executor's context")
			}
			return r102telSecretStream{testutil.NewMockTextStream([]provider.StreamChunk{
				{Type: provider.ChunkTypeText, Text: "hello"},
				{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop},
			})}, nil
		},
	}
}

func v060c6CheckObserved(t *testing.T, x *v060c6Executor, want int) {
	t.Helper()
	if len(x.observed) != want {
		t.Fatalf("observed %d results, want %d", len(x.observed), want)
	}
	for _, o := range x.observed {
		if strings.Contains(o, r102telBodySecret) || !strings.Contains(o, "[redacted]") || !strings.HasSuffix(o, " https://api.example.com") {
			t.Fatalf("executor saw %s, want the redacted body and the request origin", o)
		}
	}
	for _, e := range x.events {
		if e.CallID == "" || e.AIVersion != sdkversion.Version || e.ModelProvider != "prov" || e.ModelID != "mod" {
			t.Fatalf("event = %+v, want the call's start event", e)
		}
	}
}

// TS: packages/ai/src/telemetry/create-telemetry-dispatcher.test.ts :: createTelemetryDispatcher > executeLanguageModelCall > preserves stream replacements through %s redacted integrations
//
// Through StreamText, the TS dispatcher's caller (stream-language-model-call
// runs doStream inside executeLanguageModelCall). Go input: Go has no
// per-value redactor annotation; the credential is one the fixed body rules
// redact (gateway BYOK, MCP authorization), plus one in the request URL. The
// TS `result toBe original` is asserted as the application's request body
// still holding the credential (StreamText does not hand out the doStream
// result itself).
func TestTSPortV060Core6StreamReplacementsThroughRedactedIntegrations(t *testing.T) {
	for _, n := range []int{1, 2} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			x := &v060c6Executor{bang: true}
			integrations := make([]telemetry.TelemetryIntegration, n)
			for i := range integrations {
				integrations[i] = x
			}
			ctx, cancel := context.WithTimeout(context.Background(), v060c6Watchdog)
			defer cancel()
			r, err := StreamText(ctx, StreamTextOptions{Model: v060c6SecretModel(t), Prompt: "hi",
				Telemetry: &telemetry.Options{Integrations: integrations}, Include: &IncludeOptions{RequestBody: true}})
			if err != nil {
				t.Fatal(err)
			}
			if err := r.ConsumeStream(); err != nil {
				t.Fatal(err)
			}
			if got, want := r.Text(), "hello"+strings.Repeat("!", n); got != want {
				t.Fatalf("text = %q, want %q", got, want)
			}
			v060c6CheckObserved(t, x, n)
			if body := v060c6JSON(r.Request().Body); !strings.Contains(body, r102telBodySecret) {
				t.Fatalf("application request body = %s, want the original credential", body)
			}
		})
	}
}

// GenerateText runs DoGenerate inside the executors (TS generate-text runs
// doGenerate inside executeLanguageModelCallInTelemetryContext): the model
// call gets the executor's ctx, the executor sees a redacted result, the
// application keeps the original.
func TestV060Core6GenerateTextExecuteLanguageModelCall(t *testing.T) {
	x := &v060c6Executor{}
	ctx, cancel := context.WithTimeout(context.Background(), v060c6Watchdog)
	defer cancel()
	res, err := GenerateText(ctx, GenerateTextOptions{Model: v060c6SecretModel(t), Prompt: "hi",
		Telemetry: &telemetry.Options{Integrations: []telemetry.TelemetryIntegration{x, x}}, Include: &IncludeOptions{RequestBody: true}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Text != "done" {
		t.Fatalf("text = %q", res.Text)
	}
	v060c6CheckObserved(t, x, 2)
	if body := v060c6JSON(res.Request.Body); !strings.Contains(body, r102telBodySecret) {
		t.Fatalf("application request body = %s, want the original credential", body)
	}
}

// v060c6Watchdog bounds every call of these tests.
const v060c6Watchdog = 20 * time.Second

type v060c6PlainStream struct{ provider.TextStream }

type v060c6HeaderStream struct{ provider.TextStream }

func (v060c6HeaderStream) ResponseHeaders() map[string]string {
	return map[string]string{"authorization": "Bearer " + r102telBodySecret, "x-request-id": "r1"}
}

type v060c6FuncStream func() (*provider.StreamChunk, error)

func (f v060c6FuncStream) Next() (*provider.StreamChunk, error) { return f() }
func (v060c6FuncStream) Err() error                             { return nil }
func (v060c6FuncStream) Close() error                           { return nil }

// The stream view's edges: nil, a stream with no metadata, headers, a
// replacement over a stream without metadata, uncomparable streams.
func TestV060Core6TextStreamTelemetryView(t *testing.T) {
	if v, changed := textStreamTelemetryView.Redact(nil); v != nil || changed {
		t.Fatalf("nil: %v %v", v, changed)
	}
	plain := v060c6PlainStream{testutil.NewMockTextStream(nil)}
	view, _ := textStreamTelemetryView.Redact(plain)
	vv := view.(*telemetryStreamView)
	if vv.RequestBody() != nil || vv.RequestURL() != "" || vv.ResponseHeaders() != nil {
		t.Fatalf("plain view carries metadata: %+v", vv)
	}
	headers, _ := textStreamTelemetryView.Redact(v060c6HeaderStream{testutil.NewMockTextStream(nil)})
	if h := headers.(*telemetryStreamView).ResponseHeaders(); strings.Contains(v060c6JSON(h), r102telBodySecret) || h["x-request-id"] != "r1" {
		t.Fatalf("headers view = %v", h)
	}
	if got := textStreamTelemetryView.Restore(plain, view, nil); got != nil {
		t.Fatalf("restore nil = %v", got)
	}
	if got := textStreamTelemetryView.Restore(plain, view, view); got != plain {
		t.Fatalf("restore view = %v, want the original", got)
	}
	other := v060c6PlainStream{testutil.NewMockTextStream(nil)}
	replaced := textStreamTelemetryView.Restore(plain, view, &v060c6BangStream{TextStream: other}).(*telemetryStreamView)
	if replaced.RequestBody() != nil || replaced.RequestURL() != "" || replaced.ResponseHeaders() != nil {
		t.Fatalf("replacement over a stream without metadata: %+v", replaced)
	}
	withMeta := textStreamTelemetryView.Restore(r102telSecretStream{plain}, view, other).(*telemetryStreamView)
	if !strings.Contains(v060c6JSON(withMeta.RequestBody()), r102telBodySecret) || withMeta.ResponseHeaders() != nil {
		t.Fatalf("replacement does not carry the original metadata: %+v", withMeta)
	}
	f := v060c6FuncStream(func() (*provider.StreamChunk, error) { return nil, nil })
	if sameStream(f, f) {
		t.Fatal("uncomparable streams compared equal")
	}
}

type v060c6CloseCountStream struct {
	provider.TextStream
	closes int
}

func (s *v060c6CloseCountStream) Close() error {
	s.closes++
	return s.TextStream.Close()
}

// telemetryStreamView forwards Next and Close to the stream it shows, in both
// forms (redacted view, replacement with the original's metadata).
func TestV060Core6TelemetryStreamViewCloseContract(t *testing.T) {
	for _, name := range []string{"view", "replacement"} {
		t.Run(name, func(t *testing.T) {
			inner := &v060c6CloseCountStream{TextStream: testutil.NewMockTextStream([]provider.StreamChunk{{Type: provider.ChunkTypeText, Text: "a"}})}
			var s provider.TextStream
			if name == "view" {
				s, _ = textStreamTelemetryView.Redact(inner)
			} else {
				orig := r102telSecretStream{testutil.NewMockTextStream(nil)}
				view, _ := textStreamTelemetryView.Redact(orig)
				s = textStreamTelemetryView.Restore(orig, view, inner)
			}
			if _, ok := s.(*telemetryStreamView); !ok {
				t.Fatalf("stream = %T, want *telemetryStreamView", s)
			}
			c, err := s.Next()
			if err != nil || c == nil || c.Text != "a" {
				t.Fatalf("Next = %v, %v", c, err)
			}
			if _, err := s.Next(); !errors.Is(err, io.EOF) {
				t.Fatalf("Next at end = %v, want io.EOF", err)
			}
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			if inner.closes != 1 {
				t.Fatalf("inner closes = %d, want 1", inner.closes)
			}
		})
	}
}
