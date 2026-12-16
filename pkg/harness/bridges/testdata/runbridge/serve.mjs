// usage: node serve.mjs <scenario> <publicKey> [hostDisconnectTimeoutMs]
// Starts runBridge from ./bundle.mjs for a Go host test, prints
// {"port":N} and, on later lines, {"aborts":[...]} when the turn aborts.
// "release\n" on stdin lets a held turn continue; stdin EOF ends the process
// (a watchdog ends it after 60 s). No signals are involved.
import { runBridge } from "./bundle.mjs";
import { mkdtempSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

const [scenario, publicKey, timeout] = process.argv.slice(2);
let release;
const released = new Promise((r) => (release = r));
let buf = "";
process.stdin.on("data", (d) => {
	buf += d;
	if (buf.includes("release\n")) release();
});
process.stdin.on("end", () => process.exit(0));
setTimeout(() => process.exit(3), 60000);

const out = (o) => console.log(JSON.stringify(o));
const onStart = async (_start, turn) => {
	if (scenario === "hold-until-abort") {
		turn.emit({ type: "turn-running" });
		await new Promise((resolve) => {
			turn.abortSignal.addEventListener("abort", () => {
				out({ aborted: true });
				resolve();
			});
			void released.then(resolve);
		});
	} else {
		turn.emit({ type: "text-delta", id: "m", delta: "one" });
		turn.emit({ type: "text-delta", id: "m", delta: "two" });
		await released;
		if (scenario === "events-then-finish") {
			turn.emit({ type: "text-delta", id: "m", delta: "three" });
			turn.emit({ type: "finish" });
		} else {
			turn.emit({ type: "text-delta", id: "m", delta: "three" });
			turn.emit({ type: "text-delta", id: "m", delta: "four" });
			turn.emit({ type: "finish" });
		}
	}
};
await runBridge({
	bridgeType: "test",
	bridgeStateDir: mkdtempSync(join(tmpdir(), "harness-serve-")),
	port: 0,
	publicKey,
	onStart,
	...(timeout ? { hostDisconnectTimeoutMs: Number(timeout) } : {}),
	onExit: () => {},
	onListening: (port) => out({ port }),
});
