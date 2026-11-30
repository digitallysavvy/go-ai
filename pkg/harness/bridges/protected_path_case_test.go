package bridges

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The vendored bridges guard writes to protected paths on the host side of the
// sandbox with the bundled TS isWriteProtectedPath. TS 0f4f233358 made that
// guard compare filesystem identity (and, for names that do not exist yet,
// conservatively), so `CONFIG.JSON` no longer slips past a protected but
// still missing `config.json` on a case-insensitive volume. These tests run
// the functions bundled in each bridge.mjs under node.
//
// Scope: the guard functions are extracted from the embedded bundle and run on
// their own. The whole bridge (websocket server, agent SDK, CLI) is not
// started: it needs the adapter's npm dependencies and an external CLI or
// service, so the adapter process is not exercised here. githubcopilot,
// grokbuild and cursor reuse the acp bundle and are covered by it.

// protectedPathFuncs are the top-level functions of the guard, in bundle order.
var protectedPathFuncs = []string{
	"assertWriteProtectedPathEntries",
	"isInsideWriteProtectionPath",
	"isAsciiSegment",
	"matchesWriteProtectedPath",
	"isWriteProtectedPath",
	"collectWriteProtectedPaths",
	"resolveExistingPrefix",
	"lstatIfExists",
}

// extractTopLevelFunc returns the source of the top-level function name, from
// its declaration line to the closing brace at column 0, or "" if absent.
func extractTopLevelFunc(src, name string) string {
	lines := strings.Split(src, "\n")
	for i, line := range lines {
		if !strings.HasPrefix(line, "function "+name+"(") && !strings.HasPrefix(line, "async function "+name+"(") {
			continue
		}
		for j := i; j < len(lines); j++ {
			if lines[j] == "}" {
				return strings.Join(lines[i:j+1], "\n")
			}
		}
	}
	return ""
}

func guardModule(t *testing.T, bundle string) string {
	t.Helper()
	var b strings.Builder
	b.WriteString("import { lstat, readdir, realpath, stat } from \"node:fs/promises\";\nimport path from \"node:path\";\n")
	for _, name := range protectedPathFuncs {
		b.WriteString(extractTopLevelFunc(bundle, name))
		b.WriteString("\n")
	}
	if extractTopLevelFunc(bundle, "isWriteProtectedPath") == "" {
		t.Fatal("bundle has no isWriteProtectedPath")
	}
	b.WriteString(`
const [workDir, casesJSON] = process.argv.slice(2);
const out = [];
for (const c of JSON.parse(casesJSON)) {
  out.push(await isWriteProtectedPath({ workDir, paths: [c.path], writeProtectedPaths: c.protected }));
}
console.log(JSON.stringify(out));
`)
	return b.String()
}

func volumeIsCaseInsensitive(t *testing.T, dir string) bool {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "CaseProbe"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := os.Stat(filepath.Join(dir, "caseprobe"))
	_ = os.Remove(filepath.Join(dir, "CaseProbe"))
	return err == nil
}

func TestProtectedPathCaseVariantsInVendoredBridges(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Skipping: node not installed")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if !volumeIsCaseInsensitive(t, root) {
		t.Skip("Skipping: the temp volume is case-sensitive, a case variant names a different file there")
	}
	type testCase struct {
		name      string
		path      string
		protected []string
		want      bool
	}
	cases := []testCase{
		{"missing protected file, exact name", "config.json", []string{"config.json"}, true},
		{"missing protected file, case variant", "CONFIG.JSON", []string{"config.json"}, true},
		{"missing protected dir, case variant parent", ".AGENTS/skills/x.json", []string{".agents"}, true},
		{"unrelated file stays writable", "notes.txt", []string{"config.json"}, false},
	}
	for _, adapter := range []Adapter{ACP, ClaudeCode, OpenCode, DeepAgents} {
		t.Run(string(adapter), func(t *testing.T) {
			data, ok, err := BridgeEntry(adapter)
			if err != nil || !ok {
				t.Fatalf("BridgeEntry(%s): ok=%v err=%v", adapter, ok, err)
			}
			script := filepath.Join(t.TempDir(), "guard.mjs")
			if err := os.WriteFile(script, []byte(guardModule(t, string(data))), 0o600); err != nil {
				t.Fatal(err)
			}
			workDir := filepath.Join(root, string(adapter))
			if err := os.Mkdir(workDir, 0o700); err != nil {
				t.Fatal(err)
			}
			type jc struct {
				Path      string   `json:"path"`
				Protected []string `json:"protected"`
			}
			var in []jc
			for _, c := range cases {
				p := filepath.ToSlash(filepath.Join(workDir, c.path))
				in = append(in, jc{Path: p, Protected: c.protected})
			}
			enc, _ := json.Marshal(in)
			cmd := exec.Command(node, script, filepath.ToSlash(workDir), string(enc))
			cmd.Dir = workDir
			outBytes, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("node: %v\n%s", err, outBytes)
			}
			var got []bool
			if err := json.Unmarshal(outBytes, &got); err != nil || len(got) != len(cases) {
				t.Fatalf("unexpected node output %q: %v", outBytes, err)
			}
			for i, c := range cases {
				if got[i] != c.want {
					t.Errorf("%s: protected = %v, want %v", c.name, got[i], c.want)
				}
			}
		})
	}
}
