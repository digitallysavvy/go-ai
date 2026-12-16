package vercel

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/toolbash"
)

// TS: packages/tool-bash/src/bash-tool.test.ts :: createBashTool > works with the Vercel Sandbox adapter with workingDirectory %s
//
// Go idiom: TS mocks the native Sandbox's runCommand; Go answers the adapter's
// HTTP wire (r87toolsWireServer) and reads the command request it sent. The
// bash tool starts the command with Spawn, the adapter's detached path, so
// the request is the detached command the TS mock records. TS passes
// `workingDirectory` undefined or a path: here the empty string or the path.
func TestTSBashToolWorksWithTheVercelSandboxAdapter(t *testing.T) {
	for _, workingDirectory := range []string{"", "/vercel/sandbox/workspace"} {
		name := "undefined"
		if workingDirectory != "" {
			name = workingDirectory
		}
		t.Run(name, func(t *testing.T) {
			client, reqs, mu := r87toolsWireServer(t, func(w http.ResponseWriter, r *http.Request, body string) {
				switch {
				case strings.HasSuffix(r.URL.Path, "/cmd") && strings.Contains(body, `"wait":true`):
					// the working directory's setup command runs to completion
					w.Header().Set("Content-Type", "application/x-ndjson")
					_, _ = r99toolsWrite(w, `{"command":{"id":"c0","name":"bash","args":[],"cwd":"/","sessionId":"sess","exitCode":null,"startedAt":1}}`+"\n"+
						`{"command":{"id":"c0","name":"bash","args":[],"cwd":"/","sessionId":"sess","exitCode":0,"startedAt":1}}`+"\n")
				case r.Method == http.MethodGet && r.URL.Path == "/v2/sandboxes/sb":
					_, _ = r99toolsWritef(w, r87toolsSandboxJSON, "running")
				case strings.HasSuffix(r.URL.Path, "/logs"):
					w.Header().Set("Content-Type", "application/x-ndjson")
					_, _ = r99toolsWrite(w, `{"stream":"stdout","data":"vercel output"}`+"\n")
				case strings.HasSuffix(r.URL.Path, "/cmd"):
					_, _ = r99toolsWrite(w, `{"command":{"id":"c1","name":"bash","args":[],"cwd":"/","sessionId":"sess","exitCode":null,"startedAt":1}}`)
				default:
					_, _ = r99toolsWrite(w, `{"command":{"id":"c1","exitCode":0}}`)
				}
			})
			sb, err := GetSandbox(context.Background(), client, "sb", nil)
			if err != nil {
				t.Fatal(err)
			}
			session := NewSession(sb)
			tool, err := toolbash.CreateBashTool(context.Background(), toolbash.Options{WorkingDirectory: workingDirectory})
			if err != nil {
				t.Fatal(err)
			}
			mu.Lock()
			setup := len(*reqs)
			mu.Unlock()
			v, err := tool.Execute(context.Background(), map[string]interface{}{"command": "cat input.txt"}, types.ToolExecutionOptions{ToolCallID: "test-call", ExperimentalSandbox: session})
			if err != nil {
				t.Fatal(err)
			}
			if got, want := v.(toolbash.Output), (toolbash.Output{Stdout: "vercel output"}); got != want {
				t.Fatalf("output = %+v, want %+v", got, want)
			}
			mu.Lock()
			defer mu.Unlock()
			var cmds []map[string]interface{}
			for _, r := range (*reqs)[setup:] {
				if r.method == http.MethodPost && strings.HasSuffix(r.path, "/cmd") && !strings.Contains(r.body, `"wait":true`) {
					var body map[string]interface{}
					if err := json.Unmarshal([]byte(r.body), &body); err != nil {
						t.Fatalf("cmd body %q: %v", r.body, err)
					}
					cmds = append(cmds, body)
				}
			}
			if len(cmds) != 1 {
				t.Fatalf("command requests = %d, want 1: %+v", len(cmds), *reqs)
			}
			if cmds[0]["command"] != "bash" {
				t.Fatalf("cmd = %v, want bash", cmds[0]["command"])
			}
			if args, _ := cmds[0]["args"].([]interface{}); len(args) != 2 || args[0] != "-c" || args[1] != "cat input.txt" {
				t.Fatalf("args = %v, want [-c cat input.txt]", cmds[0]["args"])
			}
			if cwd, has := cmds[0]["cwd"]; workingDirectory == "" && has && cwd != nil && cwd != "" || workingDirectory != "" && cwd != workingDirectory {
				t.Fatalf("cwd = %v (set %v), want %q", cwd, has, workingDirectory)
			}
		})
	}
}
