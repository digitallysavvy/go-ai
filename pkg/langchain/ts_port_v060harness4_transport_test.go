package langchain

import (
	"context"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
)

// Ports of transport.test.ts. TS checks `'sendMessages' in transport`; in Go
// the transport has to satisfy ai.ChatTransport (SendMessages and
// ReconnectToStream), which the assignment below checks at compile time.
var _ ai.ChatTransport = (*LangSmithDeploymentTransport)(nil)

// TS: packages/langchain/src/transport.test.ts :: LangSmithDeploymentTransport > should create transport with options
func TestTSPortH4TransportWithOptions(t *testing.T) {
	transport := NewLangSmithDeploymentTransport(LangSmithDeploymentTransportOptions{URL: "https://test.langsmith.app", APIKey: "test-key"})
	if transport == nil || transport.url != "https://test.langsmith.app" || transport.apiKey != "test-key" {
		t.Fatalf("transport = %#v", transport)
	}
}

// TS: packages/langchain/src/transport.test.ts :: LangSmithDeploymentTransport > should create transport with only url
func TestTSPortH4TransportWithOnlyURL(t *testing.T) {
	t.Setenv("LANGGRAPH_API_KEY", "")
	t.Setenv("LANGSMITH_API_KEY", "")
	t.Setenv("LANGCHAIN_API_KEY", "")
	transport := NewLangSmithDeploymentTransport(LangSmithDeploymentTransportOptions{URL: "https://test.langsmith.app"})
	if transport == nil || transport.url != "https://test.langsmith.app" || transport.apiKey != "" {
		t.Fatalf("transport = %#v", transport)
	}
}

// TS: packages/langchain/src/transport.test.ts :: LangSmithDeploymentTransport > should create transport with custom graphId
func TestTSPortH4TransportWithGraphID(t *testing.T) {
	transport := NewLangSmithDeploymentTransport(LangSmithDeploymentTransportOptions{URL: "https://test.langsmith.app", GraphID: "custom-agent"})
	if transport == nil || transport.graphID != "custom-agent" {
		t.Fatalf("transport = %#v", transport)
	}
}

// TS: packages/langchain/src/transport.test.ts :: LangSmithDeploymentTransport > should throw error for reconnectToStream
func TestTSPortH4TransportReconnectNotImplemented(t *testing.T) {
	transport := NewLangSmithDeploymentTransport(LangSmithDeploymentTransportOptions{URL: "https://test.langsmith.app"})
	out, errs := transport.ReconnectToStream(context.Background(), ai.ChatTransportReconnectToStreamRequest{ChatID: "chat-1"})
	if _, open := <-out; open {
		t.Fatal("reconnect returned a chunk")
	}
	if err := <-errs; err == nil || err.Error() != "Method not implemented." {
		t.Fatalf("err = %v, want Method not implemented.", err)
	}
}
