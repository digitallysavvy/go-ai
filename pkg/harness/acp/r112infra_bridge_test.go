package acp

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness/bridges"
)

// End-to-end write protection through the vendored ACP bridge's permission
// controller, driven by the configuration the Go adapter really sends.
//
// What this does not run: the bridge process itself. The bundle imports ws,
// @agentclientprotocol/sdk, @modelcontextprotocol/sdk and zod from node_modules
// (installed into the sandbox by the adapter at start-up, not vendored), and
// then spawns the agent CLI named by the configuration and speaks ACP to it
// over stdio; without those packages `node bridge.mjs` stops at its first
// import, and without the agent CLI there is nobody to send the write request.
// The closest runnable layer is the bundle's own permission controller
// (createACPPermissionController, the code that decides whether an agent's
// `session/request_permission` for an edit is approved at once or goes to the
// host), cut out of bridge.mjs unchanged and fed the writeProtectedPaths the
// adapter's createBridgeEnvironment put into AI_SDK_ACP_BRIDGE_CONFIGURATION.

const r112infraControllerHarness = `
const [workDir, configJSON, mode, casesJSON] = process.argv.slice(2);
const configuration = JSON.parse(configJSON);
let signalAsked = () => {};
const turn = {
  emitWarning() {},
  emit() {},
  requestToolApproval() { signalAsked(); return new Promise(() => {}); },
};
const controller = createACPPermissionController({
  turn, sessionId: "s", workDir, permissionMode: mode, hasPermissionModeMapping: false,
  writeProtectedPaths: configuration.writeProtectedPaths,
  emitToolCall() {}, claimHostToolPermission: async () => null,
});
const out = [];
for (const c of JSON.parse(casesJSON)) {
  const asked = new Promise((resolve) => { signalAsked = () => resolve("host-approval"); });
  const decided = controller.requestPermission({
    sessionId: "s",
    toolCall: { toolCallId: "t", kind: c.kind, locations: [{ path: c.path }] },
    options: [{ kind: "allow_once", optionId: "yes" }, { kind: "reject_once", optionId: "no" }],
  });
  // Either the controller answers at once or it hands the request to the host
  // (the approval promise then never settles); no timer decides which.
  const first = await Promise.race([decided, asked]);
  out.push(first === "host-approval" ? first : first.outcome.outcome + ":" + first.outcome.optionId);
}
console.log(JSON.stringify(out));
process.exit(0);
`

func r112infraControllerScript(t *testing.T, bundle string) string {
	t.Helper()
	b := &strings.Builder{}
	b.WriteString("import { lstat, readdir, realpath, stat } from \"node:fs/promises\";\nimport path from \"node:path\";\n")
	for _, name := range []string{
		"assertWriteProtectedPathEntries", "isInsideWriteProtectionPath", "isAsciiSegment",
		"matchesWriteProtectedPath", "isWriteProtectedPath", "collectWriteProtectedPaths",
		"resolveExistingPrefix", "lstatIfExists",
	} {
		fn := r112infraTopLevelFunc(bundle, name)
		if fn == "" {
			t.Fatalf("bridge.mjs has no top-level function %s", name)
		}
		b.WriteString(fn + "\n")
	}
	start := strings.Index(bundle, "//#region src/v1/bridge/permission-locations.ts")
	end := strings.Index(bundle, "//#region src/v1/bridge/permission-mode.ts")
	if start < 0 || end < start {
		t.Fatal("bridge.mjs permission-locations / permission-controller regions not found")
	}
	b.WriteString(bundle[start:end])
	b.WriteString(r112infraControllerHarness)
	return b.String()
}

func r112infraTopLevelFunc(src, name string) string {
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

func TestR112infraBridgeControllerBlocksProtectedWrites(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Skipping: node is not installed (ubuntu-latest runners of CI have it)")
	}
	data, ok, err := bridges.BridgeEntry(bridges.ACP)
	if err != nil || !ok {
		t.Fatalf("BridgeEntry(acp): ok=%v err=%v", ok, err)
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	workDir := filepath.Join(root, "work")
	if err := os.MkdirAll(filepath.Join(workDir, ".agents", "skills"), 0o700); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(root, "controller.mjs")
	if err := os.WriteFile(script, []byte(r112infraControllerScript(t, string(data))), 0o600); err != nil {
		t.Fatal(err)
	}

	// The adapter's own serialization of the setting.
	env := mustCreateBridgeEnvironment(bridgeConfiguration{WriteProtectedPaths: []string{"config.json", ".cursor"}})
	configJSON := env["AI_SDK_ACP_BRIDGE_CONFIGURATION"]
	if !strings.Contains(configJSON, `"writeProtectedPaths":["config.json",".cursor"]`) {
		t.Fatalf("the adapter did not put the protected paths into the bridge configuration: %s", configJSON)
	}

	type testCase struct {
		Kind string `json:"kind"`
		Path string `json:"path"`
	}
	var runScript func(script, mode string, cases []testCase) []string
	run := func(mode string, cases []testCase) []string {
		t.Helper()
		return runScript(script, mode, cases)
	}
	runScript = func(script, mode string, cases []testCase) []string {
		t.Helper()
		for i := range cases {
			cases[i].Path = filepath.ToSlash(filepath.Join(workDir, cases[i].Path))
		}
		in, _ := json.Marshal(cases)
		cmd := exec.Command(node, script, filepath.ToSlash(workDir), configJSON, mode, string(in))
		cmd.Dir = workDir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("node: %v\n%s", err, out)
		}
		var got []string
		if err := json.Unmarshal(out, &got); err != nil || len(got) != len(cases) {
			t.Fatalf("unexpected node output %q: %v", out, err)
		}
		return got
	}

	const approved, host = "selected:yes", "host-approval"
	// allow-edits auto-approves an edit inside the work dir, except a write to
	// a protected path: that one goes to the host. The names are missing on
	// disk, so the case variants are decided by the conservative comparison on
	// every filesystem (case-sensitive volumes included).
	cases := []struct {
		name string
		testCase
		want string
	}{
		{"unprotected edit", testCase{"edit", "notes.txt"}, approved},
		{"protected file", testCase{"edit", "config.json"}, host},
		{"protected file, case variant", testCase{"edit", "CONFIG.JSON"}, host},
		{"protected file, mixed case", testCase{"edit", "Config.Json"}, host},
		{"protected file, delete", testCase{"delete", "config.json"}, host},
		{"protected file, move, case variant", testCase{"move", "CONFIG.json"}, host},
		{"inside protected dir", testCase{"edit", ".cursor/rules/a.mdc"}, host},
		{"inside protected dir, case variant", testCase{"edit", ".CURSOR/rules/a.mdc"}, host},
		{"built-in protected dir", testCase{"edit", ".agents/skills/x/SKILL.md"}, host},
		{"built-in protected dir, case variant", testCase{"edit", ".AGENTS/SKILLS/x/SKILL.md"}, host},
		{"dot segments", testCase{"edit", "sub/../config.json"}, host},
		{"double separators", testCase{"edit", ".//config.json"}, host},
		{"parent of a protected path", testCase{"delete", "."}, host},
		{"read is not a write", testCase{"read", "config.json"}, approved},
	}
	var in []testCase
	for _, c := range cases {
		in = append(in, c.testCase)
	}
	got := run("allow-edits", in)
	for i, c := range cases {
		if got[i] != c.want {
			t.Errorf("allow-edits, %s (%s %s): %s, want %s", c.name, c.Kind, c.Path, got[i], c.want)
		}
	}

	// allow-reads sends every edit to the host.
	if got := run("allow-reads", []testCase{{"edit", "notes.txt"}}); got[0] != host {
		t.Errorf("allow-reads edit: %s, want %s", got[0], host)
	}
	// allow-all is "no approvals" by definition: protected paths do not apply
	// (the documented trade of that mode). Pinned so a change is noticed.
	if got := run("allow-all", []testCase{{"edit", "config.json"}}); got[0] != approved {
		t.Errorf("allow-all edit of a protected path: %s, want %s (allow-all disables approvals)", got[0], approved)
	}

	// Not vacuous: with the guard call taken out of the bundle's controller the
	// same protected write is approved at once, so the cases above do test it.
	guard := "&& await areACPToolWriteLocationsProtected"
	src := r112infraControllerScript(t, string(data))
	if !strings.Contains(src, guard) {
		t.Fatal("the controller no longer calls areACPToolWriteLocationsProtected the way this test expects")
	}
	mutated := filepath.Join(root, "mutated.mjs")
	if err := os.WriteFile(mutated, []byte(strings.Replace(src, guard, "&& false "+guard, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := runScript(mutated, "allow-edits", []testCase{{"edit", "config.json"}}); got[0] != approved {
		t.Errorf("without the guard the protected write was %s, want %s: the test cannot see a missing guard", got[0], approved)
	}
}

// r112infraAwait waits for a signal from the bridge test server; the 30 s is a
// hang net, never a pause the test depends on.
func r112infraAwait(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(30 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
	}
}
