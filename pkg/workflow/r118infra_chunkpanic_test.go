package workflow

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Round 118: a method of a caller's type reached while a part is converted to a
// UI chunk runs on the goroutine of Pipe (an SDK goroutine). A panic in it must
// not end the process: Error() of an error the caller built (a tool error, an
// invalid tool call's error, a stream error), and the value methods the
// conversion may reach (MarshalJSON / MarshalText / String of an input or an
// output). Each cell runs in a child process; the process surviving, and the
// pipe closing after Flush, is the assertion.

type r118chunkBomb struct{ what string }

func (b r118chunkBomb) Error() string                { panic("r118 " + b.what + " Error") }
func (b r118chunkBomb) String() string               { panic("r118 " + b.what + " String") }
func (b r118chunkBomb) MarshalJSON() ([]byte, error) { panic("r118 " + b.what + " MarshalJSON") }
func (b r118chunkBomb) MarshalText() ([]byte, error) { panic("r118 " + b.what + " MarshalText") }

type r118chunkNilErr struct{ msg *string }

func (e *r118chunkNilErr) Error() string { return *e.msg } // typed nil receiver: nil dereference

var r118chunkCells = map[string]func() provider.StreamChunk{
	"stream-error-Err": func() provider.StreamChunk {
		return provider.StreamChunk{Type: provider.ChunkTypeError, Err: r118chunkBomb{"Err"}}
	},
	"stream-error-Err-typed-nil": func() provider.StreamChunk {
		var e *r118chunkNilErr
		return provider.StreamChunk{Type: provider.ChunkTypeError, Err: e, Text: "t"}
	},
	"invalid-toolcall-Error": func() provider.StreamChunk {
		return provider.StreamChunk{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: "c", ToolName: "t", Invalid: true, Error: r118chunkBomb{"call"}}}
	},
	"tool-result-Error": func() provider.StreamChunk {
		return provider.StreamChunk{Type: provider.ChunkTypeToolResult, ToolResult: &types.ToolResult{ToolCallID: "c", Error: r118chunkBomb{"result"}}}
	},
	"tool-result-Error-typed-nil": func() provider.StreamChunk {
		var e *r118chunkNilErr
		return provider.StreamChunk{Type: provider.ChunkTypeToolResult, ToolResult: &types.ToolResult{ToolCallID: "c", Error: e}}
	},
	"tool-input-value-methods": func() provider.StreamChunk {
		return provider.StreamChunk{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: "c", ToolName: "t", Arguments: map[string]any{"x": r118chunkBomb{"input"}}}}
	},
	"tool-output-value-methods": func() provider.StreamChunk {
		return provider.StreamChunk{Type: provider.ChunkTypeToolResult, ToolResult: &types.ToolResult{ToolCallID: "c", Result: r118chunkBomb{"output"}}}
	},
	"invalid-toolcall-value-methods": func() provider.StreamChunk {
		return provider.StreamChunk{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: "c", ToolName: "t", Invalid: true, Arguments: map[string]any{"x": r118chunkBomb{"invalid"}}}}
	},
	"approval-request-schema-input": func() provider.StreamChunk {
		return provider.StreamChunk{Type: provider.ChunkTypeToolApprovalRequest, ToolApprovalRequest: &types.ToolApprovalRequestContent{ApprovalID: "a", ToolCall: types.ToolCall{ID: "c", ToolName: "t", Arguments: map[string]any{"x": r118chunkBomb{"approval"}}}, InputSchemaInput: r118chunkBomb{"schema"}}}
	},
}

func TestR118infraChunkPanicChild(t *testing.T) {
	cell := os.Getenv("R118_CHUNK_CELL")
	if cell == "" {
		t.Skip("child of TestR118infraChunkPanic")
	}
	mk, ok := r118chunkCells[cell]
	if !ok {
		t.Fatalf("no cell %q", cell)
	}
	tr, err := CreateModelCallToUIChunkTransform()
	if err != nil {
		t.Fatal(err)
	}
	in := make(chan ModelCallStreamPart, 1)
	in <- mk()
	close(in)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var last ai.UIMessageChunk
	for c := range NormalizeUIMessageStreamParts(ctx, tr.Pipe(ctx, in)) {
		last = c
	}
	_ = json.Valid
	if last == nil {
		t.Fatal("the pipe produced no chunk")
	}
	_, _ = os.Stdout.WriteString("R118CHUNK-DONE\n")
}

func TestR118infraChunkPanic(t *testing.T) {
	for cell := range r118chunkCells {
		cell := cell
		t.Run(cell, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestR118infraChunkPanicChild$")
			cmd.Env = append(os.Environ(), "R118_CHUNK_CELL="+cell)
			out, err := cmd.CombinedOutput()
			if err != nil || !strings.Contains(string(out), "R118CHUNK-DONE") {
				t.Errorf("a panic in a caller's method ended the process (%v):\n%s", err, firstLines(string(out), 6))
			}
		})
	}
}

func firstLines(s string, n int) string {
	lines := strings.Split(s, "\n")
	if len(lines) > n {
		lines = lines[:n]
	}
	return strings.Join(lines, "\n")
}
