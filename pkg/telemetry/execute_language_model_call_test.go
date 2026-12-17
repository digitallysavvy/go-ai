package telemetry

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/sdkversion"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// v060c6ExecLMC implements only ExecuteLanguageModelCall with a func.
type v060c6ExecLMC struct {
	NoopTelemetryIntegration
	fn func(ctx context.Context, e LanguageModelCallStartEvent, execute func(context.Context) (interface{}, error)) (interface{}, error)
}

func (i *v060c6ExecLMC) ExecuteLanguageModelCall(ctx context.Context, e LanguageModelCallStartEvent, execute func(context.Context) (interface{}, error)) (interface{}, error) {
	return i.fn(ctx, e, execute)
}

// v060c6ExecCounter is a stateful integration whose method has a pointer
// receiver (TS class-based integration with this.calls).
type v060c6ExecCounter struct {
	NoopTelemetryIntegration
	mu    sync.Mutex
	calls int
}

func (i *v060c6ExecCounter) ExecuteLanguageModelCall(ctx context.Context, _ LanguageModelCallStartEvent, execute func(context.Context) (interface{}, error)) (interface{}, error) {
	i.mu.Lock()
	i.calls++
	i.mu.Unlock()
	return execute(ctx)
}

func v060c6Strings() ModelCallView[string] { return ModelCallView[string]{} }

// Ports of packages/ai/src/telemetry/create-telemetry-dispatcher.test.ts,
// describe executeLanguageModelCall. Go form: the dispatcher method is
// ExecuteLanguageModelCall[T], the integration hook the optional
// LanguageModelCallExecutor interface.
func TestTSPortV060Core6ExecuteLanguageModelCall(t *testing.T) {
	// TS: packages/ai/src/telemetry/create-telemetry-dispatcher.test.ts :: createTelemetryDispatcher > executeLanguageModelCall > passes through when no integrations implement executeLanguageModelCall
	t.Run("passes through when no integrations implement executeLanguageModelCall", func(t *testing.T) {
		calls := &v060c5Calls{}
		s := &Settings{Integrations: []TelemetryIntegration{&v060c5OnStart{name: "a", calls: calls}}}
		got, err := ExecuteLanguageModelCall(context.Background(), LanguageModelCallStartEvent{Settings: s, CallID: "call-1"},
			func(context.Context) (string, error) { return "result", nil }, v060c6Strings())
		if err != nil || got != "result" {
			t.Fatalf("got %q, %v; want result", got, err)
		}
	})

	// TS: packages/ai/src/telemetry/create-telemetry-dispatcher.test.ts :: createTelemetryDispatcher > executeLanguageModelCall > wraps execute with a single integration
	t.Run("wraps execute with a single integration", func(t *testing.T) {
		executeCalls, wrapperCalls := 0, 0
		var version string
		wrapper := &v060c6ExecLMC{fn: func(ctx context.Context, e LanguageModelCallStartEvent, execute func(context.Context) (interface{}, error)) (interface{}, error) {
			wrapperCalls++
			version = e.AIVersion
			r, err := execute(ctx)
			return "wrapped:" + r.(string), err
		}}
		got, err := ExecuteLanguageModelCall(context.Background(), LanguageModelCallStartEvent{Settings: &Settings{Integrations: []TelemetryIntegration{wrapper}}, CallID: "call-1"},
			func(context.Context) (string, error) { executeCalls++; return "result", nil }, v060c6Strings())
		if err != nil || got != "wrapped:result" {
			t.Fatalf("got %q, %v; want wrapped:result", got, err)
		}
		if wrapperCalls != 1 || version != sdkversion.Version || executeCalls != 1 {
			t.Fatalf("wrapperCalls = %d, version = %q, execute calls = %d; want 1, %q, 1", wrapperCalls, version, executeCalls, sdkversion.Version)
		}
	})

	// TS: packages/ai/src/telemetry/create-telemetry-dispatcher.test.ts :: createTelemetryDispatcher > executeLanguageModelCall > auto-binds class-based executeLanguageModelCall integrations
	t.Run("auto-binds class-based executeLanguageModelCall integrations", func(t *testing.T) {
		integration := &v060c6ExecCounter{}
		if _, err := ExecuteLanguageModelCall(context.Background(), LanguageModelCallStartEvent{Settings: &Settings{Integrations: []TelemetryIntegration{integration}}, CallID: "call-1"},
			func(context.Context) (string, error) { return "done", nil }, v060c6Strings()); err != nil {
			t.Fatal(err)
		}
		if integration.calls != 1 {
			t.Fatalf("calls = %d, want 1", integration.calls)
		}
	})

	// TS: packages/ai/src/telemetry/create-telemetry-dispatcher.test.ts :: createTelemetryDispatcher > executeLanguageModelCall > redacts provider error metadata for nested integrations and preserves the application error
	//
	// Go input: no Go error carries request body values, and Go has no
	// per-value redactor annotation (withTelemetryRedaction). The nearest
	// error Go redacts for telemetry is a DownloadError whose URL carries a
	// credential: the TS assertions are made on it (both nested executors
	// observe the redacted error with the same message, the application gets
	// the original error, the original is unchanged).
	t.Run("redacts provider error metadata for nested integrations and preserves the application error", func(t *testing.T) {
		original := providererrors.NewDownloadError("https://files.example/a?token=test-token", 0, "", "provider failed", nil)
		var mu sync.Mutex
		var observed []error
		integration := &v060c6ExecLMC{fn: func(ctx context.Context, _ LanguageModelCallStartEvent, execute func(context.Context) (interface{}, error)) (interface{}, error) {
			r, err := execute(ctx)
			if err != nil {
				mu.Lock()
				observed = append(observed, err)
				mu.Unlock()
			}
			return r, err
		}}
		s := &Settings{Integrations: []TelemetryIntegration{integration, integration}}
		_, err := ExecuteLanguageModelCall(context.Background(), LanguageModelCallStartEvent{Settings: s, CallID: "call-1"},
			func(context.Context) (string, error) { return "", original }, v060c6Strings())
		if err != original { //nolint:errorlint // identity is the assertion (TS rejects.toBe(error))
			t.Fatalf("err = %v, want the original error itself", err)
		}
		if len(observed) != 2 {
			t.Fatalf("observed %d errors, want 2", len(observed))
		}
		for _, o := range observed {
			var de *providererrors.DownloadError
			if !errors.As(o, &de) || de.URL != "[redacted]" || strings.Contains(o.Error(), "test-token") {
				t.Fatalf("observed %v, want the redacted download error", o)
			}
		}
		if original.URL != "https://files.example/a?token=test-token" {
			t.Fatalf("original URL changed: %q", original.URL)
		}
	})
}

// GenerateResultView: an executor sees the bodies redacted, the application
// gets its original result; a replacement result is passed on; a wrong type
// is an error; a disabled call reaches no executor.
func TestV060Core6ExecuteLanguageModelCallGenerateResultView(t *testing.T) {
	body := map[string]interface{}{
		"model": "m",
		"providerOptions": map[string]interface{}{"gateway": map[string]interface{}{"byok": map[string]interface{}{
			"openai": []interface{}{map[string]interface{}{"apiKey": "test-secret"}}}}},
	}
	original := &types.GenerateResult{Text: "hi", RawRequest: body, RequestURL: "https://api.example/v1/chat?key=test-secret"}
	var seen []*types.GenerateResult
	passthrough := &v060c6ExecLMC{fn: func(ctx context.Context, _ LanguageModelCallStartEvent, execute func(context.Context) (interface{}, error)) (interface{}, error) {
		r, err := execute(ctx)
		seen = append(seen, r.(*types.GenerateResult))
		return r, err
	}}
	run := func(s *Settings) (*types.GenerateResult, error) {
		return ExecuteLanguageModelCall(context.Background(), LanguageModelCallStartEvent{Settings: s, CallID: "c"},
			func(context.Context) (*types.GenerateResult, error) { return original, nil }, GenerateResultView)
	}
	got, err := run(&Settings{Integrations: []TelemetryIntegration{passthrough, passthrough}})
	if err != nil || got != original {
		t.Fatalf("got %p, %v; want the original result", got, err)
	}
	if len(seen) != 2 {
		t.Fatalf("seen %d, want 2", len(seen))
	}
	for _, r := range seen {
		if r == original || strings.Contains(stringify(r.RawRequest), "test-secret") || r.RequestURL != "https://api.example" {
			t.Fatalf("executor saw the unredacted result: %v %q", r.RawRequest, r.RequestURL)
		}
	}
	if !strings.Contains(stringify(original.RawRequest), "test-secret") || !strings.Contains(original.RequestURL, "test-secret") {
		t.Fatal("the original body was modified")
	}

	replacement := &types.GenerateResult{Text: "replaced"}
	replacing := &v060c6ExecLMC{fn: func(ctx context.Context, _ LanguageModelCallStartEvent, execute func(context.Context) (interface{}, error)) (interface{}, error) {
		_, err := execute(ctx)
		return replacement, err
	}}
	if got, err := run(&Settings{Integrations: []TelemetryIntegration{replacing}}); err != nil || got != replacement {
		t.Fatalf("got %v, %v; want the replacement", got, err)
	}

	wrongType := &v060c6ExecLMC{fn: func(ctx context.Context, _ LanguageModelCallStartEvent, execute func(context.Context) (interface{}, error)) (interface{}, error) {
		_, _ = execute(ctx)
		return "not a result", nil
	}}
	if _, err := run(&Settings{Integrations: []TelemetryIntegration{wrongType}}); err == nil || !strings.Contains(err.Error(), "ExecuteLanguageModelCall returned string") {
		t.Fatalf("err = %v, want the wrong-type error", err)
	}

	off := false
	called := false
	never := &v060c6ExecLMC{fn: func(context.Context, LanguageModelCallStartEvent, func(context.Context) (interface{}, error)) (interface{}, error) {
		called = true
		return nil, nil
	}}
	if got, err := run(&Settings{IsEnabled: &off, Integrations: []TelemetryIntegration{never}}); err != nil || got != original || called {
		t.Fatalf("disabled: got %v, %v, executor called %v", got, err, called)
	}
}

// A view that cannot be built is not shown: the executor gets the zero value
// (fail closed) and the application still gets the original.
func TestV060Core6ExecuteLanguageModelCallRedactionFailsClosed(t *testing.T) {
	var shown interface{} = "unset"
	executor := &v060c6ExecLMC{fn: func(ctx context.Context, _ LanguageModelCallStartEvent, execute func(context.Context) (interface{}, error)) (interface{}, error) {
		r, err := execute(ctx)
		shown = r
		return r, err
	}}
	view := ModelCallView[*types.GenerateResult]{
		Redact:  func(*types.GenerateResult) (*types.GenerateResult, bool) { panic("broken redactor") },
		Restore: GenerateResultView.Restore,
	}
	original := &types.GenerateResult{Text: "secret-bearing"}
	got, err := ExecuteLanguageModelCall(context.Background(), LanguageModelCallStartEvent{Settings: &Settings{Integrations: []TelemetryIntegration{executor}}},
		func(context.Context) (*types.GenerateResult, error) { return original, nil }, view)
	if err != nil || got != original {
		t.Fatalf("got %v, %v; want the original", got, err)
	}
	if r, _ := shown.(*types.GenerateResult); r != nil {
		t.Fatalf("executor saw %v, want nothing", shown)
	}
}

func stringify(v interface{}) string {
	b, _ := marshalNoHTMLEscape(v)
	return string(b)
}

type v060c6FuncErr func() string

func (f v060c6FuncErr) Error() string { return f() }

// The result view and metadata helper edges.
func TestV060Core6ExecuteLanguageModelCallViewEdges(t *testing.T) {
	if r, changed := GenerateResultView.Redact(nil); r != nil || changed {
		t.Fatalf("nil: %v %v", r, changed)
	}
	plain := &types.GenerateResult{Text: "x"}
	if r, changed := GenerateResultView.Redact(plain); r != plain || changed {
		t.Fatalf("nothing to redact: %v %v", r, changed)
	}
	withHeaders := &types.GenerateResult{
		RawResponse:     map[string]interface{}{"tools": []interface{}{map[string]interface{}{"type": "mcp", "authorization": "test-secret"}}},
		ResponseHeaders: map[string]string{"authorization": "Bearer test-secret"},
	}
	r, changed := GenerateResultView.Redact(withHeaders)
	if !changed || strings.Contains(stringify(r.RawResponse), "test-secret") || strings.Contains(stringify(r.ResponseHeaders), "test-secret") {
		t.Fatalf("view = %v / %v", r.RawResponse, r.ResponseHeaders)
	}
	if GenerateResultView.Restore(plain, r, plain) != plain {
		t.Fatal("restore of another result")
	}
	_, url, headers := RedactModelCallMetadata(nil, "https://u:p@x.example/a?k=v", map[string]string{"authorization": "Bearer test-secret"})
	if url != "https://x.example" || strings.Contains(stringify(headers), "test-secret") {
		t.Fatalf("metadata = %q %v", url, headers)
	}
	f := v060c6FuncErr(func() string { return "e" })
	if sameError(f, f) {
		t.Fatal("uncomparable errors compared equal")
	}
	if redactModelCallError(nil) != nil || redactModelCallError(errors.New("plain")).Error() != "plain" {
		t.Fatal("error redaction changed a plain error")
	}
}
