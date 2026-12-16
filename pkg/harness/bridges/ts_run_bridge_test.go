package bridges

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// The TS runBridge cases (harness/src/bridge/index.test.ts and
// disk-replay.integration.test.ts), run against the runBridge in each embedded
// bridge.mjs bundle the Go SDK ships. The bundle's non-node imports (the `ws`
// package, agent SDKs) are not installed where these tests run, so the shared
// harness region of the bundle (everything before the first //#endregion) is
// cut out and loaded with `ws` replaced by testdata/runbridge/ws_shim.mjs, a
// small real-socket WebSocket server. The case bodies are in
// testdata/runbridge/cases.mjs (one entry per TS case, same inputs and
// expectations); each Go sub-test runs one case in its own node process per
// adapter. Cases that need a real model provider or network: none. Nothing is
// signalled; each node process exits on its own.

var importLine = regexp.MustCompile(`^import .* from "(.*)";$`)

// runBridgeModule turns an embedded bundle into an importable module that
// exports runBridge.
func runBridgeModule(t *testing.T, bundle string) string {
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

// runBridgeCase runs one cases.mjs case against every embedded adapter bundle.
func runBridgeCase(t *testing.T, node, key string) {
	t.Helper()
	for _, adapter := range []Adapter{ACP, ClaudeCode, Codex, OpenCode, DeepAgents} {
		data, ok, err := BridgeEntry(adapter)
		if err != nil || !ok {
			t.Fatalf("BridgeEntry(%s): ok=%v err=%v", adapter, ok, err)
		}
		// The opencode bundle does not ship the capability error class (its
		// source never throws it), so those cases run on the other four.
		if strings.HasPrefix(key, "capability-error") && !strings.Contains(string(data), "var HarnessBridgeCapabilityUnsupportedError") {
			continue
		}
		t.Run(string(adapter), func(t *testing.T) {
			dir := t.TempDir()
			for _, name := range []string{"ws_shim.mjs", "cases.mjs", "run.mjs"} {
				src, err := os.ReadFile(filepath.Join("testdata", "runbridge", name))
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, name), src, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(filepath.Join(dir, "bundle.mjs"), []byte(runBridgeModule(t, string(data))), 0o600); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, node, filepath.Join(dir, "run.mjs"), key)
			cmd.Dir = dir
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("case %s on the %s bundle: %v\n%s", key, adapter, err, out)
			}
		})
	}
}

func TestTSRunBridgeEmbeddedBundle(t *testing.T) {
	node := requireNode(t)

	// TS: packages/harness/src/bridge/index.test.ts :: runBridge > deduplicates a start that is waiting for the previous turn to tear down
	t.Run("dedup-start-waiting-teardown", func(t *testing.T) { runBridgeCase(t, node, "dedup-start-waiting-teardown") })

	// TS: packages/harness/src/bridge/index.test.ts :: runBridge > ignores duplicate start identifiers while running and after finishing
	t.Run("ignores-duplicate-start-ids", func(t *testing.T) { runBridgeCase(t, node, "ignores-duplicate-start-ids") })

	// TS: packages/harness/src/bridge/index.test.ts :: runBridge > rejects when the requested port is already in use
	t.Run("port-in-use", func(t *testing.T) { runBridgeCase(t, node, "port-in-use") })

	// TS: packages/harness/src/bridge/index.test.ts :: runBridge > greets with bridge-hello and stamps a monotonic seq on emitted events
	t.Run("hello-and-monotonic-seq", func(t *testing.T) { runBridgeCase(t, node, "hello-and-monotonic-seq") })

	// TS: packages/harness/src/bridge/index.test.ts :: runBridge > withholds live events from a replacement connection until replay completes
	t.Run("withholds-live-events-until-replay", func(t *testing.T) { runBridgeCase(t, node, "withholds-live-events-until-replay") })

	// TS: packages/harness/src/bridge/index.test.ts :: runBridge > routes a host tool result back to the awaiting requestToolResult
	t.Run("routes-host-tool-result", func(t *testing.T) { runBridgeCase(t, node, "routes-host-tool-result") })

	// TS: packages/harness/src/bridge/index.test.ts :: runBridge > host disconnect timeout > aborts the turn when no host reconnects in time
	t.Run("disconnect-timeout-aborts", func(t *testing.T) { runBridgeCase(t, node, "disconnect-timeout-aborts") })

	// TS: packages/harness/src/bridge/index.test.ts :: runBridge > host disconnect timeout > keeps the turn when the host reconnects in time
	t.Run("disconnect-timeout-reconnect-in-time", func(t *testing.T) { runBridgeCase(t, node, "disconnect-timeout-reconnect-in-time") })

	// TS: packages/harness/src/bridge/index.test.ts :: runBridge > host disconnect timeout > keeps the turn when the host suspends it
	t.Run("disconnect-timeout-suspend", func(t *testing.T) { runBridgeCase(t, node, "disconnect-timeout-suspend") })

	// TS: packages/harness/src/bridge/index.test.ts :: runBridge > host disconnect timeout > keeps the turn running when the timeout is %s
	t.Run("keeps the turn running when the timeout is each", func(t *testing.T) {
		t.Run("disconnect-timeout-invalid-NaN", func(t *testing.T) { runBridgeCase(t, node, "disconnect-timeout-invalid-NaN") })
		t.Run("disconnect-timeout-invalid-negative", func(t *testing.T) { runBridgeCase(t, node, "disconnect-timeout-invalid-negative") })
		t.Run("disconnect-timeout-invalid-zero", func(t *testing.T) { runBridgeCase(t, node, "disconnect-timeout-invalid-zero") })
		t.Run("disconnect-timeout-invalid-large", func(t *testing.T) { runBridgeCase(t, node, "disconnect-timeout-invalid-large") })
	})

	// TS: packages/harness/src/bridge/index.test.ts :: runBridge > host disconnect timeout > ignores a host disconnect timeout set through the environment
	t.Run("disconnect-timeout-env-ignored", func(t *testing.T) { runBridgeCase(t, node, "disconnect-timeout-env-ignored") })

	// TS: packages/harness/src/bridge/index.test.ts :: runBridge > host disconnect timeout > keeps the turn running without a timeout
	t.Run("disconnect-timeout-none", func(t *testing.T) { runBridgeCase(t, node, "disconnect-timeout-none") })

	// TS: packages/harness/src/bridge/index.test.ts :: runBridge > acknowledges a user message after the adapter accepts it
	t.Run("user-message-accepted", func(t *testing.T) { runBridgeCase(t, node, "user-message-accepted") })

	// TS: packages/harness/src/bridge/index.test.ts :: runBridge > accepts the original user-message payload without a messageId
	t.Run("user-message-without-id", func(t *testing.T) { runBridgeCase(t, node, "user-message-without-id") })

	// TS: packages/harness/src/bridge/index.test.ts :: runBridge > rejects user messages from a connection that does not own the turn
	t.Run("user-message-not-owner", func(t *testing.T) { runBridgeCase(t, node, "user-message-not-owner") })

	// TS: packages/harness/src/bridge/index.test.ts :: runBridge > deduplicates retried user messages by messageId
	t.Run("user-message-retry-dedup", func(t *testing.T) { runBridgeCase(t, node, "user-message-retry-dedup") })

	// TS: packages/harness/src/bridge/index.test.ts :: runBridge > rejects a user message when no turn is active
	t.Run("user-message-no-active-turn", func(t *testing.T) { runBridgeCase(t, node, "user-message-no-active-turn") })

	// TS: packages/harness/src/bridge/index.test.ts :: runBridge > reports non-fatal bridge warnings to stderr without emitting stream errors
	t.Run("warnings-to-stderr", func(t *testing.T) { runBridgeCase(t, node, "warnings-to-stderr") })

	// TS: packages/harness/src/bridge/index.test.ts :: runBridge > reports bridge errors to stderr without stringifying the stream error value
	t.Run("errors-to-stderr", func(t *testing.T) { runBridgeCase(t, node, "errors-to-stderr") })

	// TS: packages/harness/src/bridge/index.test.ts :: runBridge > clears the log per turn but keeps seq monotonic across turns
	t.Run("log-cleared-per-turn-seq-monotonic", func(t *testing.T) { runBridgeCase(t, node, "log-cleared-per-turn-seq-monotonic") })

	// TS: packages/harness/src/bridge/index.test.ts :: runBridge > serializes a start racing a slow turn teardown behind the old turn
	t.Run("start-serialized-behind-slow-teardown", func(t *testing.T) { runBridgeCase(t, node, "start-serialized-behind-slow-teardown") })

	// TS: packages/harness/src/bridge/index.test.ts :: runBridge > proceeds past a teardown that never settles instead of hanging
	t.Run("proceeds-past-teardown-that-never-settles", func(t *testing.T) { runBridgeCase(t, node, "proceeds-past-teardown-that-never-settles") })

	// TS: packages/harness/src/bridge/index.test.ts :: runBridge > emits bridge-stop runtime resume data from onStop
	t.Run("bridge-stop-resume-data", func(t *testing.T) { runBridgeCase(t, node, "bridge-stop-resume-data") })

	// TS: packages/harness/src/bridge/index.test.ts :: runBridge > keeps streaming to the running turn when a second client connects to abort it
	t.Run("second-client-abort-keeps-streaming", func(t *testing.T) { runBridgeCase(t, node, "second-client-abort-keeps-streaming") })

	// TS: packages/harness/src/bridge/index.test.ts :: runBridge > hands the stream to whichever socket asks for the next turn
	t.Run("stream-goes-to-socket-asking-next-turn", func(t *testing.T) { runBridgeCase(t, node, "stream-goes-to-socket-asking-next-turn") })

	// TS: packages/harness/src/bridge/index.test.ts :: runBridge > replies to the sending socket when it cannot parse a frame
	t.Run("parse-error-replies-to-sender", func(t *testing.T) { runBridgeCase(t, node, "parse-error-replies-to-sender") })

	// TS: packages/harness/src/bridge/index.test.ts :: runBridge > runs onDestroy before exiting
	t.Run("destroy-runs-onDestroy-before-exit", func(t *testing.T) { runBridgeCase(t, node, "destroy-runs-onDestroy-before-exit") })

	// TS: packages/harness/src/bridge/index.test.ts :: runBridge > fails to start without a valid authentication public key
	t.Run("invalid-public-key", func(t *testing.T) { runBridgeCase(t, node, "invalid-public-key") })

	// TS: packages/harness/src/bridge/index.test.ts :: runBridge > rejects $name without exposing the bridge
	t.Run("rejects each without exposing the bridge", func(t *testing.T) {
		t.Run("rejects-proof-signed-by-another-key", func(t *testing.T) { runBridgeCase(t, node, "rejects-proof-signed-by-another-key") })
		t.Run("rejects-command-instead-of-proof", func(t *testing.T) { runBridgeCase(t, node, "rejects-command-instead-of-proof") })
	})

	// TS: packages/harness/src/bridge/disk-replay.integration.test.ts :: runBridge disk replay > a respawned bridge replays a finished turn from event-log.ndjson
	t.Run("disk-replay", func(t *testing.T) { runBridgeCase(t, node, "disk-replay") })

	// TS: packages/harness/src/bridge/harness-bridge-capability-unsupported-error.test.ts :: HarnessBridgeCapabilityUnsupportedError > preserves the supplied context
	t.Run("capability-error-preserves-context", func(t *testing.T) { runBridgeCase(t, node, "capability-error-preserves-context") })

	// TS: packages/harness/src/bridge/harness-bridge-capability-unsupported-error.test.ts :: HarnessBridgeCapabilityUnsupportedError > recognizes the serialized bridge error shape
	t.Run("capability-error-recognizes-serialized-shape", func(t *testing.T) { runBridgeCase(t, node, "capability-error-recognizes-serialized-shape") })

	// TS: packages/harness/src/bridge/harness-bridge-capability-unsupported-error.test.ts :: HarnessBridgeCapabilityUnsupportedError > rejects unrelated errors and malformed serialized values
	t.Run("capability-error-rejects-unrelated", func(t *testing.T) { runBridgeCase(t, node, "capability-error-rejects-unrelated") })
}
