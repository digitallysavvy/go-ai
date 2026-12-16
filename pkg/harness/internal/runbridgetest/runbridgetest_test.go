package runbridgetest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const syntheticBundle = `import { WebSocketServer } from "ws";
import { readFile } from "node:fs/promises";
import { Agent } from "@some/agent-sdk";
//#region ../harness/dist/bridge/index.js
function runBridge() {}
var HarnessBridgeCapabilityUnsupportedError = class {};
//#endregion
//#region ../other/index.js
function notShared() {}
//#endregion
`

func TestModuleKeepsNodeImportsShimsWsAndCutsTheSharedRegion(t *testing.T) {
	got := Module(t, syntheticBundle)
	for _, want := range []string{
		`import { WebSocketServer } from "./ws_shim.mjs";`,
		`import { readFile } from "node:fs/promises";`,
		"function runBridge() {}",
		"export { runBridge };",
		"export { HarnessBridgeCapabilityUnsupportedError };",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("module lacks %q:\n%s", want, got)
		}
	}
	for _, bad := range []string{`from "ws"`, "@some/agent-sdk", "notShared"} {
		if strings.Contains(got, bad) {
			t.Errorf("module still holds %q:\n%s", bad, got)
		}
	}
}

func TestModuleExportsNoCapabilityErrorWhenTheBundleHasNone(t *testing.T) {
	bundle := strings.Replace(syntheticBundle, "var HarnessBridgeCapabilityUnsupportedError = class {};\n", "", 1)
	if got := Module(t, bundle); strings.Contains(got, "HarnessBridgeCapabilityUnsupportedError") {
		t.Errorf("module exports a class the bundle does not have:\n%s", got)
	}
}

func TestDirWritesTheBundleAndTheSharedScripts(t *testing.T) {
	dir := Dir(t, syntheticBundle)
	for _, name := range []string{"bundle.mjs", "ws_shim.mjs", "cases.mjs", "run.mjs", "serve.mjs"} {
		info, err := os.Stat(filepath.Join(dir, name))
		if err != nil {
			t.Errorf("%s: %v", name, err)
		} else if info.Size() == 0 {
			t.Errorf("%s is empty", name)
		}
	}
}
