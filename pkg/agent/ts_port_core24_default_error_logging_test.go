package agent

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log"
	"os"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// Go idiom difference (documented, proposed N/A for the TS assertion): TS logs a
// stream error with console.error when no onError is set. A Go library does not
// write to stderr by default; the error is delivered to the caller through the
// stream result. This pin asserts the Go behaviour: the error reaches the caller
// (ReadAll returns NoOutputGeneratedError) and nothing is written to os.Stderr
// or to the default log output.
//
// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > onError > should keep the default stream error logging when no onError is set
func TestTSPortCore24AgentNoOnErrorDeliversErrorAndWritesNothing(t *testing.T) {
	// Capture os.Stderr through a pipe and the default logger through a buffer.
	origStderr := os.Stderr
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stderr = w
	var logBuf bytes.Buffer
	origLog := log.Writer()
	log.SetOutput(&logBuf)
	restored := false
	restore := func() {
		if !restored {
			restored = true
			os.Stderr = origStderr
			log.SetOutput(origLog)
		}
	}
	defer restore()
	stderrCh := make(chan []byte, 1)
	go func() { b, _ := io.ReadAll(r); stderrCh <- b }()

	a := NewToolLoopAgent(AgentConfig{
		Model: &functionalAgentLanguageModel{doStream: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
			return testutil.NewMockTextStream([]provider.StreamChunk{{Type: provider.ChunkTypeStreamStart}}), nil
		}},
	})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	res, err := a.Stream(ctx, AgentStreamOptions{AgentGenerateOptions: AgentGenerateOptions{Prompt: "Hello, world!"}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Close() }()
	_ = res.ConsumeStream()
	_, readErr := res.ReadAll()

	restore()
	_ = w.Close()
	var stderrBytes []byte
	select {
	case stderrBytes = <-stderrCh:
	case <-time.After(20 * time.Second):
		t.Fatal("watchdog: stderr pipe never closed")
	}

	var noOutput *ai.NoOutputGeneratedError
	if !errors.As(readErr, &noOutput) {
		t.Fatalf("result text error = %v, want NoOutputGeneratedError delivered to the caller", readErr)
	}
	if len(stderrBytes) != 0 {
		t.Errorf("os.Stderr received %q, want nothing", stderrBytes)
	}
	if logBuf.Len() != 0 {
		t.Errorf("default log received %q, want nothing", logBuf.String())
	}
}
