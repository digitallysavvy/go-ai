package ai

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"runtime/debug"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/schema"
)

func r105cycMap() map[string]interface{} {
	m := map[string]interface{}{}
	m["self"] = m
	return m
}

// r105cycMap2 holds itself twice: a walk guarded by a depth cap alone visits
// 2^cap nodes.
func r105cycMap2() map[string]interface{} {
	m := map[string]interface{}{}
	m["a"] = m
	m["b"] = m
	return m
}

func r105cycSlice() []interface{} {
	s := make([]interface{}, 1)
	s[0] = s
	return s
}

var r105cycProbes = map[string]func(){
	"toolResultFromErrorContent":       func() { _ = toolResultFromErrorContent(types.ToolErrorContent{Error: r105cycMap2()}) },
	"toolResultFromErrorContentSlice":  func() { _ = toolResultFromErrorContent(types.ToolErrorContent{Error: r105cycSlice()}) },
	"SignToolApproval":                 func() { _, _ = SignToolApproval([]byte("k"), "a", "b", "c", r105cycMap()) },
	"VerifyToolApprovalSignature":      func() { _, _ = VerifyToolApprovalSignature([]byte("k"), "AAAA", "a", "b", "c", r105cycMap2()) },
	"VerifyToolApprovalSignatureSlice": func() { _, _ = VerifyToolApprovalSignature([]byte("k"), "AAAA", "a", "b", "c", r105cycSlice()) },
	"FingerprintTools":                 func() { _, _ = FingerprintTools([]types.Tool{{Name: "t", Parameters: r105cycMap()}}) },
	"buildStreamObjectResponseFormat": func() {
		_, _ = buildStreamObjectResponseFormat(StreamObjectOptions{OutputMode: ObjectModeArray, Schema: schema.NewSimpleJSONSchema(r105cycMap())})
	},
	"jsMergeUIMetadata": func() { jsMergeUIMetadata(r105cycMap(), r105cycMap()) },
	"jsMergeUIMetadata2": func() {
		jsMergeUIMetadata(map[string]interface{}{"a": r105cycMap()}, map[string]interface{}{"a": r105cycMap2()})
	},
	"cloneUIValue":           func() { cloneUIValue(r105cycMap2()) },
	"cloneUIValueSlice":      func() { cloneUIValue(r105cycSlice()) },
	"cloneApprovalArguments": func() { cloneApprovalArguments(r105cycMap2()) },
	"cloneApprovalJSONSlice": func() { cloneApprovalJSON(r105cycSlice()) },
	"ValidateUIMessagesMetadata": func() {
		_, _ = ValidateUIMessages(context.Background(), ValidateUIMessagesOptions{Messages: []UIMessage{{ID: "1", Role: "user", Metadata: r105cycMap2()}}})
	},
	"uiErrorMessage":      func() { _ = uiErrorMessage(r105cycMap2()) },
	"uiErrorMessageSlice": func() { _ = uiErrorMessage(r105cycSlice()) },
}

// TestR105cycProbeChild runs one probe in a child process (see
// TestR105cycNoStackOverflow); alone it does nothing.
func TestR105cycProbeChild(t *testing.T) {
	name := os.Getenv("R105CYC_PROBE")
	if name == "" {
		t.Skip("child of TestR105cycNoStackOverflow")
	}
	debug.SetMaxStack(8 << 20)
	r105cycProbes[name]()
}

// TestR105cycNoStackOverflow feeds each caller-reachable recursive walker a
// self-referencing value; a fatal stack overflow cannot be recovered, so each
// probe runs in its own process.
func TestR105cycNoStackOverflow(t *testing.T) {
	for name := range r105cycProbes {
		name := name
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestR105cycProbeChild$")
			cmd.Env = append(os.Environ(), "R105CYC_PROBE="+name)
			var buf bytes.Buffer
			cmd.Stdout, cmd.Stderr = &buf, &buf
			err := cmd.Run()
			if ctx.Err() != nil {
				t.Fatalf("%s: did not finish on a self-referencing value", name)
			}
			if err != nil && (strings.Contains(buf.String(), "stack overflow") || strings.Contains(buf.String(), "goroutine stack exceeds")) {
				t.Fatalf("%s: fatal stack overflow on a self-referencing value", name)
			}
		})
	}
}
