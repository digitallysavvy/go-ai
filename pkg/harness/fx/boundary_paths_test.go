package fx

// W11a (harness fx): the workspace containment boundary of the remote file
// tools. Boundary: a tool path never reaches the sandbox when it is outside the
// workspace, lexically (an absolute path, "..") or after symlink resolution
// (the canonical path of the target is outside the canonical workspace).
// Paths (rows): read, write, edit, grep, glob and ls, the six tools that take
// a path; each goes through remoteOps.resolvePath. A tool that stops resolving
// its path would run its sandbox command (find / grep / read / write) on the
// outside target; the oracle is that no such command ran and no file was read
// or written. To run one row:
//
//	go test ./pkg/harness/fx -run 'TestBoundaryPathsRemoteOps/<tool>' -v

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

var bfTools = []struct{ name, input string }{
	{"read", `{"file_path":%q}`},
	{"write", `{"file_path":%q,"content":"x"}`},
	{"edit", `{"file_path":%q,"old_string":"a","new_string":"b"}`},
	{"grep", `{"pattern":"p","path":%q}`},
	{"glob", `{"pattern":"*","path":%q}`},
	{"ls", `{"path":%q}`},
}

func TestBoundaryPathsRemoteOps(t *testing.T) {
	lexical := []string{"/etc/passwd", "../outside", "a/../../outside", "/workspace/../etc", "/workspacex/file"}
	for _, tool := range bfTools {
		for _, p := range lexical {
			t.Run(tool.name+"/lexical "+p, func(t *testing.T) {
				r, sb := newRemote("/workspace")
				_, err := r.execute(context.Background(), tool.name, json.RawMessage(strings.Replace(tool.input, "%q", `"`+p+`"`, 1)))
				if err == nil || !strings.Contains(err.Error(), "escapes the workspace") {
					t.Fatalf("%s %q: err = %v, want an escape error", tool.name, p, err)
				}
				if n := len(sb.commandList()); n != 0 || len(sb.reads) != 0 || len(sb.writes) != 0 {
					t.Errorf("%s %q reached the sandbox: %d commands, %d reads, %d writes", tool.name, p, n, len(sb.reads), len(sb.writes))
				}
			})
		}
		t.Run(tool.name+"/symlink out of the workspace", func(t *testing.T) {
			sb := newFakeSandbox()
			sb.files["/workspace/link"] = "secret"
			resolved := 0
			sb.handle = func(_ context.Context, opts providerutils.SandboxProcessOptions) (providerutils.SandboxRunResult, error) {
				if strings.Contains(opts.Command, "realpath") {
					// the first resolution is the workspace itself (kept as the
					// canonical root); every later target resolves outside
					resolved++
					if resolved == 1 {
						return providerutils.SandboxRunResult{Stdout: b64("/workspace\x00")}, nil
					}
					return providerutils.SandboxRunResult{Stdout: b64("/outside/secret\x00")}, nil
				}
				return providerutils.SandboxRunResult{Stdout: "ran"}, nil
			}
			r := newRemoteOps(sb, "/workspace")
			_, err := r.execute(context.Background(), tool.name, json.RawMessage(strings.Replace(tool.input, "%q", `"link"`, 1)))
			if err == nil || !strings.Contains(err.Error(), "escapes the workspace") {
				t.Fatalf("%s: err = %v, want an escape error", tool.name, err)
			}
			for _, c := range sb.commandList() {
				if !strings.Contains(c, "realpath") {
					t.Errorf("%s ran %q on a target outside the workspace", tool.name, c)
				}
			}
			if len(sb.reads) != 0 || len(sb.writes) != 0 {
				t.Errorf("%s read or wrote through a symlink out of the workspace", tool.name)
			}
		})
	}
}

// A path inside the workspace must still work for every tool: a table that
// only rejects would pass a broken resolvePath.
func TestBoundaryPathsRemoteOpsInside(t *testing.T) {
	for _, tool := range bfTools {
		t.Run(tool.name, func(t *testing.T) {
			r, sb := newRemote("/workspace")
			sb.files["/workspace/file"] = "a"
			in := strings.Replace(tool.input, "%q", `"file"`, 1)
			if _, err := r.execute(context.Background(), tool.name, json.RawMessage(in)); err != nil && strings.Contains(err.Error(), "escapes the workspace") {
				t.Errorf("%s rejected a path inside the workspace: %v", tool.name, err)
			}
		})
	}
}
