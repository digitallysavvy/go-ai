// Package runbridgetest prepares a directory in which the runBridge of an
// embedded bridge.mjs bundle can be imported under node (test support only).
// The bundle's non-node imports (the `ws` package, agent SDKs) are not
// installed where the tests run, so the shared harness region of the bundle
// (everything before its first //#endregion) is cut out, and `ws` is replaced
// by testdata/runbridge/ws_shim.mjs.
package runbridgetest

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

var importLine = regexp.MustCompile(`^import .* from "(.*)";$`)

// Module turns an embedded bundle into an importable module that exports
// runBridge (and the capability error class when the bundle has it).
func Module(t testing.TB, bundle string) string {
	t.Helper()
	lines := strings.Split(bundle, "\n")
	var b strings.Builder
	start := -1
	for i, line := range lines {
		if strings.HasPrefix(line, "//#region ../harness/dist/bridge/index.js") {
			start = i
			break
		}
		m := importLine.FindStringSubmatch(line)
		switch {
		case m == nil:
		case m[1] == "ws":
			b.WriteString("import { WebSocketServer } from \"./ws_shim.mjs\";\n")
		case strings.HasPrefix(m[1], "node:"):
			b.WriteString(line + "\n")
		}
	}
	if start < 0 {
		t.Fatal("bundle has no shared harness bridge region")
	}
	end := -1
	for i := start; i < len(lines); i++ {
		if lines[i] == "//#endregion" {
			end = i
			break
		}
	}
	if end < 0 {
		t.Fatal("bundle region is not closed")
	}
	b.WriteString(strings.Join(lines[start:end+1], "\n"))
	b.WriteString("\nexport { runBridge };\n")
	if strings.Contains(bundle, "var HarnessBridgeCapabilityUnsupportedError") {
		b.WriteString("export { HarnessBridgeCapabilityUnsupportedError };\n")
	}
	return b.String()
}

// Dir writes bundle.mjs plus the shared test scripts (ws_shim.mjs, cases.mjs,
// run.mjs, serve.mjs) into a fresh temp directory and returns it.
func Dir(t testing.TB, bundle string) string {
	t.Helper()
	_, thisFile, _, _ := runtime.Caller(0)
	src := filepath.Join(filepath.Dir(thisFile), "..", "..", "bridges", "testdata", "runbridge")
	dir := t.TempDir()
	for _, name := range []string{"ws_shim.mjs", "cases.mjs", "run.mjs", "serve.mjs"} {
		data, err := os.ReadFile(filepath.Join(src, name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "bundle.mjs"), []byte(Module(t, bundle)), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}
