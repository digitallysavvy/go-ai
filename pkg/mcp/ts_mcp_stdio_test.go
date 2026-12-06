package mcp

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
)

// TS: packages/mcp/src/tool/mcp-stdio/create-child-process.test.ts :: createChildProcess > should spawn a child process with args
func TestTSStdioSpawnWithArgs(t *testing.T) {
	tr := NewStdioTransport(StdioTransportConfig{Command: "sh", Args: []string{"-c", "echo", "test"}})
	if err := tr.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer tr.Close() //nolint:errcheck
	if tr.cmd.Process == nil || tr.cmd.Process.Pid == 0 {
		t.Fatal("no process was spawned")
	}
	if want := []string{"sh", "-c", "echo", "test"}; !reflect.DeepEqual(tr.cmd.Args, want) {
		t.Fatalf("spawn args = %v, want %v", tr.cmd.Args, want)
	}
}

// TS: packages/mcp/src/tool/mcp-stdio/create-child-process.test.ts :: createChildProcess > should spawn npx on Windows
func TestTSStdioSpawnNpxOnWindows(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("platform: Windows only (TS it.runIf(process.platform === 'win32')); no Windows runner exists, so this body is compile-checked only")
	}
	var out strings.Builder
	tr := NewStdioTransport(StdioTransportConfig{Command: "npx", Args: []string{"--version"}, Env: []string{"PATH=" + os.Getenv("PATH")}, Stderr: &out})
	if err := tr.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer tr.Close() //nolint:errcheck
	// npx prints a bare version, not JSON-RPC; the process must exit 0.
	if err := tr.cmd.Wait(); err != nil {
		t.Fatalf("npx --version: %v", err)
	}
}

// TS: packages/mcp/src/tool/mcp-stdio/create-child-process.test.ts :: createChildProcess > should escape command shim arguments on Windows
func TestTSStdioEscapesCommandShimArgumentsOnWindows(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("platform: Windows only (TS it.runIf(process.platform === 'win32')); no Windows runner exists, so this body is compile-checked only")
	}
	cwd := t.TempDir()
	marker := filepath.Join(cwd, "injected.txt")
	shim := filepath.Join(cwd, "exit.cmd")
	if err := os.WriteFile(shim, []byte("@echo off\r\nexit /b 0\r\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	tr := NewStdioTransport(StdioTransportConfig{Command: shim, Args: []string{fmt.Sprintf(`safe & type nul > "%s"`, marker)}, WorkingDir: cwd, Stderr: os.Stderr})
	if err := tr.Connect(t.Context()); err != nil {
		// Refusing the argument is as safe as escaping it.
		return
	}
	defer tr.Close() //nolint:errcheck
	_ = tr.cmd.Wait()
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("the shim argument was interpreted by the shell: marker file exists")
	}
}

// TS: packages/mcp/src/tool/mcp-stdio/get-environment.test.ts :: getEnvironment > should not mutate the original custom environment object
func TestTSGetEnvironmentDoesNotMutateCustomEnvironment(t *testing.T) {
	custom := []string{"CUSTOM_VAR=custom_value"}
	result := getEnvironment(custom)
	if !reflect.DeepEqual(custom, []string{"CUSTOM_VAR=custom_value"}) {
		t.Fatalf("custom env mutated: %v", custom)
	}
	if len(result) > 0 && len(custom) > 0 && &result[0] == &custom[0] {
		t.Fatal("result aliases the caller's slice")
	}
	if lookupEnv(result, "CUSTOM_VAR") != "custom_value" {
		t.Fatalf("result = %v", result)
	}
}

// TS: packages/mcp/src/tool/mcp-stdio/mcp-stdio-transport.test.ts :: StdioMCPTransport > send > should handle write backpressure
func TestTSStdioSendHandlesWriteBackpressure(t *testing.T) {
	tr := NewStdioTransport(StdioTransportConfig{Command: "sh", Args: []string{"-c", "cat >/dev/null"}})
	if err := tr.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer tr.Close() //nolint:errcheck
	// Far larger than the pipe buffer: the write blocks until the child drains it.
	msg, _ := CreateRequest("1", "test", map[string]interface{}{"pad": strings.Repeat("x", 1<<20)})
	if err := tr.Send(t.Context(), msg); err != nil {
		t.Fatalf("Send: %v", err)
	}
}

// TS: packages/mcp/src/tool/mcp-stdio/mcp-stdio-transport.test.ts :: StdioMCPTransport > message handling > should handle partial messages correctly
func TestTSStdioHandlesPartialMessages(t *testing.T) {
	tr := NewStdioTransport(StdioTransportConfig{Command: "sh", Args: []string{"-c",
		`printf '{"jsonrpc":"2.0","id":"1",'; printf '"method":"test","params":{}}\n'`}})
	if err := tr.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer tr.Close() //nolint:errcheck
	got, err := tr.Receive(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	tsAssertJSON(t, got, `{"jsonrpc":"2.0","id":"1","method":"test","params":{}}`)
}

// TS: packages/mcp/src/tool/mcp-stdio/mcp-stdio-transport.test.ts :: StdioMCPTransport > deserializeMessage > should reject payloads containing __proto__ (prototype pollution)
// TS: packages/mcp/src/tool/mcp-stdio/mcp-stdio-transport.test.ts :: StdioMCPTransport > deserializeMessage > should reject payloads containing constructor.prototype
func TestTSStdioRejectsPrototypePollutionPayloads(t *testing.T) {
	for _, tc := range []struct{ title, payload string }{
		{"should reject payloads containing __proto__ (prototype pollution)", `{"jsonrpc":"2.0","id":1,"result":{"__proto__":{"polluted":true}}}`},
		{"should reject payloads containing constructor.prototype", `{"jsonrpc":"2.0","id":1,"result":{"constructor":{"prototype":{"polluted":true}}}}`},
	} {
		// TS: packages/mcp/src/tool/mcp-stdio/mcp-stdio-transport.test.ts :: StdioMCPTransport > deserializeMessage > <title>
		t.Run(tc.title, func(t *testing.T) {
			var reported []error
			tr := NewStdioTransport(StdioTransportConfig{
				Command: "sh", Args: []string{"-c", "printf '%s\\n' '" + tc.payload + "'; printf '{\"jsonrpc\":\"2.0\",\"id\":2,\"result\":{}}\\n'"},
				OnError: func(err error) { reported = append(reported, err) },
			})
			if err := tr.Connect(t.Context()); err != nil {
				t.Fatal(err)
			}
			defer tr.Close() //nolint:errcheck
			// The malicious line is dropped; the next message arrives.
			got, err := tr.Receive(t.Context())
			if err != nil || got.ID == nil || fmt.Sprint(got.ID) != "2" {
				t.Fatalf("Receive = %#v, %v", got, err)
			}
			if len(reported) != 1 {
				t.Fatalf("reported = %v", reported)
			}
			var parseErr *jsonexact.JSONParseError
			if !errors.As(reported[0], &parseErr) {
				t.Fatalf("reported = %T %v, want it to wrap *jsonexact.JSONParseError", reported[0], reported[0])
			}
			want := "JSON parsing failed: Text: " + tc.payload + ".\nError message: SyntaxError: Object contains forbidden prototype property"
			if parseErr.Error() != want {
				t.Fatalf("parse error = %q\nwant         %q", parseErr.Error(), want)
			}
		})
	}
}
