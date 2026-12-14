package workflow

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/internal/cbcell"
	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// Round 116 sweep-lifecycle2b: callback cells of the workflow transports (the
// agent's own options are covered by TestR116Sweep2bWorkflowCallbackPanic).

func r116wcbServer() *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("x-workflow-run-id", "run-1")
		_, _ = fmt.Fprint(w, "data: {\"type\":\"start\"}\n\ndata: {\"type\":\"finish\"}\n\n")
	}))
}

func r116wcbCatch(fn func() string) (out string) {
	defer func() {
		if r := recover(); r != nil {
			out = fmt.Sprint("recovered in the caller: ", r)
		}
	}()
	return fn()
}

var r116wcbTable = cbcell.Table{
	"WorkflowChatTransportOptions": {Zero: WorkflowChatTransportOptions{}, Run: func(_ *testing.T, plug func(interface{})) string {
		srv := r116wcbServer()
		defer srv.Close()
		o := WorkflowChatTransportOptions{API: srv.URL, HTTPClient: srv.Client(), MaxConsecutiveErrors: 1}
		plug(&o)
		tr := NewWorkflowChatTransport(o)
		out, errs := tr.SendMessages(context.Background(), ai.ChatTransportSendMessagesRequest{ChatID: "c", Trigger: "submit-message"})
		for range out {
		}
		e1 := <-errs
		out, errs = tr.ReconnectToStream(context.Background(), ai.ChatTransportReconnectToStreamRequest{ChatID: "run-1"})
		for range out {
		}
		return fmt.Sprint("returned, errs: ", e1, " / ", <-errs)
	}},
	"WorkflowRunMultiplexerOptions": {Zero: WorkflowRunMultiplexerOptions{}, Run: func(_ *testing.T, plug func(interface{})) string {
		return r116wcbCatch(func() string {
			srv := r116wcbServer()
			defer srv.Close()
			o := WorkflowRunMultiplexerOptions{API: srv.URL, HTTPClient: srv.Client(), MaxConsecutiveErrors: 1}
			plug(&o)
			m := NewWorkflowRunMultiplexer(o)
			_, e1 := m.SendMessages(context.Background(), SendMessagesOptions{ChatID: "c"})
			_, e2 := m.ReconnectToStream(context.Background(), ReconnectToStreamOptions{RunID: "run-1"})
			return fmt.Sprint("returned, errs: ", e1, " / ", e2)
		})
	}},
	"WorkflowRunMultiplexer": {Zero: WorkflowRunMultiplexer{}, Run: func(_ *testing.T, plug func(interface{})) string {
		return r116wcbCatch(func() string {
			srv := r116wcbServer()
			defer srv.Close()
			m := NewWorkflowRunMultiplexer(WorkflowRunMultiplexerOptions{API: srv.URL, HTTPClient: srv.Client()})
			plug(m)
			_, e1 := m.SendMessages(context.Background(), SendMessagesOptions{ChatID: "c"})
			_, e2 := m.ReconnectToStream(context.Background(), ReconnectToStreamOptions{RunID: "run-1"})
			return fmt.Sprint("returned, errs: ", e1, " / ", e2)
		})
	}},
}

func TestR116Sweep2bWorkflowTransportCellChild(t *testing.T) { cbcell.Child(t, r116wcbTable) }
func TestR116Sweep2bWorkflowTransportCells(t *testing.T) {
	cbcell.Parent(t, r116wcbTable, "TestR116Sweep2bWorkflowTransportCellChild")
}

var r116wcbUIErrorTable = cbcell.Table{
	"ToUIMessageChunkOptions": {Zero: ToUIMessageChunkOptions{}, Run: func(t *testing.T, plug func(interface{})) string {
		o := ToUIMessageChunkOptions{}
		plug(&o)
		chunk, ok := ToUIMessageChunkWithOptions(provider.StreamChunk{Type: provider.ChunkTypeError, Err: errors.New("model failed")}, o)
		if !ok || chunk["type"] != "error" || chunk["errorText"] != "An error occurred." {
			t.Errorf("expected a fallback error chunk, got %v (ok = %t)", chunk, ok)
		}
		return fmt.Sprint(chunk)
	}},
	"ModelCallToUIChunkTransformOptions": {Zero: ModelCallToUIChunkTransformOptions{}, Run: func(t *testing.T, plug func(interface{})) string {
		o := ModelCallToUIChunkTransformOptions{}
		plug(&o)
		transform, err := CreateModelCallToUIChunkTransform(o)
		if err != nil {
			t.Errorf("create transform: %v", err)
			return err.Error()
		}
		chunks := transform.Transform(provider.StreamChunk{Type: provider.ChunkTypeError, Err: errors.New("model failed")})
		if len(chunks) != 1 || chunks[0]["type"] != "error" || chunks[0]["errorText"] != "An error occurred." {
			t.Errorf("expected one fallback error chunk, got %v", chunks)
		}
		return fmt.Sprint(chunks)
	}},
}

func TestR116Sweep2bWorkflowUIErrorCellChild(t *testing.T) { cbcell.Child(t, r116wcbUIErrorTable) }

func TestR116Sweep2bWorkflowUIErrorCells(t *testing.T) {
	cbcell.Parent(t, r116wcbUIErrorTable, "TestR116Sweep2bWorkflowUIErrorCellChild")
}

func TestR116Sweep2bWorkflowCallbackLint(t *testing.T) {
	table := maps.Clone(r116wcbTable)
	maps.Copy(table, r116wcbUIErrorTable)
	cbcell.Lint(t, ".", table, map[string]string{
		"WorkflowAgent":            "TestR116Sweep2bWorkflowCallbackPanic (reflection)",
		"WorkflowGenerateOptions":  "TestR116Sweep2bWorkflowCallbackPanic (reflection)",
		"WorkflowStreamOptions":    "TestR116Sweep2bWorkflowCallbackPanic (reflection)",
		"LanguageModelCallOptions": "value handed to and returned by the hooks (PrepareCall / PrepareStep cells); ExperimentalDownload is covered through the agent options",
		"HarnessWorkflowAgent":     "interface, not a struct with func fields",
		"RunHarnessAgentOptions":   "no func field",
	})
}
