// The TS runBridge cases (harness/src/bridge/index.test.ts and
// disk-replay.integration.test.ts), run against the runBridge in a Go-embedded
// bridge.mjs bundle. Same inputs, same expectations; vitest's expect/vi.waitFor
// are node:assert and a polling helper. The websocket client is node's global
// WebSocket, the server side is ./ws_shim.mjs. Differences from the TS file are
// stated where they matter.
import assert from "node:assert/strict";
import { generateKeyPairSync, sign } from "node:crypto";
import { mkdtempSync, readFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import * as bundle from "./bundle.mjs";
import { shimEvents } from "./ws_shim.mjs";

const { runBridge, HarnessBridgeCapabilityUnsupportedError } = bundle;

const pair = generateKeyPairSync("ed25519");
const PUBLIC_KEY = pair.publicKey.export({ format: "jwk" }).x;
const OTHER = generateKeyPairSync("ed25519");
const cleanups = [];
export async function cleanup() {
	while (cleanups.length) await cleanups.pop()();
}

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
async function waitFor(fn, timeoutMs = 2000) {
	const start = performance.now();
	for (;;) {
		try {
			return fn();
		} catch (e) {
			if (performance.now() - start > timeoutMs) throw e;
		}
		await sleep(5);
	}
}
const stateDir = (name) => mkdtempSync(join(tmpdir(), `harness-bridge-${name}-`));

async function startBridge({ onStart, onStop, turnTeardownGraceMs, hostDisconnectTimeoutMs }) {
	const handle = await runBridge({
		bridgeType: "test",
		bridgeStateDir: stateDir("test"),
		port: 0,
		publicKey: PUBLIC_KEY,
		onStart,
		...(onStop ? { onStop } : {}),
		...(turnTeardownGraceMs != null ? { turnTeardownGraceMs } : {}),
		...(hostDisconnectTimeoutMs != null ? { hostDisconnectTimeoutMs } : {}),
		onExit: () => {},
	});
	cleanups.push(() => handle.close());
	return handle;
}

function proofFor(key, challengeFrame) {
	const { challenge } = JSON.parse(challengeFrame);
	const sig = sign(null, Buffer.from(`ai-sdk-harness-bridge-auth-v1\0${challenge}`, "utf8"), key);
	return JSON.stringify({ type: "bridge-auth-proof", signature: sig.toString("base64url") });
}

async function connect(port, key = pair.privateKey) {
	const ws = new WebSocket(`ws://127.0.0.1:${port}/`);
	const frames = [];
	const waiters = [];
	let authed = false;
	await new Promise((resolve, reject) => {
		ws.addEventListener("error", reject, { once: true });
		ws.addEventListener("message", (ev) => {
			if (!authed) {
				authed = true;
				ws.send(proofFor(key, ev.data));
				resolve();
				return;
			}
			const frame = JSON.parse(ev.data);
			frames.push(frame);
			for (let i = waiters.length - 1; i >= 0; i--) {
				if (waiters[i].pred(frame)) {
					waiters[i].resolve(frame);
					waiters.splice(i, 1);
				}
			}
		});
	});
	const client = {
		ws,
		frames,
		waitFor(pred) {
			const existing = frames.find(pred);
			if (existing) return Promise.resolve(existing);
			return new Promise((resolve) => waiters.push({ pred, resolve }));
		},
		send: (msg) => ws.send(JSON.stringify(msg)),
		sendRaw: (text) => ws.send(text),
		seqs: () => frames.map((f) => f.seq).filter((s) => typeof s === "number"),
		close: () => ws.close(),
	};
	cleanups.push(() => ws.close());
	return client;
}

// connectWithServer is connect that also returns the bridge's side of the
// socket (ws_shim's ShimSocket), for the hooks below.
async function connectWithServer(port) {
	const server = new Promise((resolve) => shimEvents.once("connection", resolve));
	const client = await connect(port);
	return { client, server: await server };
}

// serverClosed resolves once the bridge's own close handlers for the server
// socket ran (ws_shim reports "closed" right after emitting the socket's
// close); then, if given, runs onClosed synchronously in that same tick.
function serverClosed(server, onClosed) {
	return new Promise((resolve) => {
		const on = (socket) => {
			if (socket !== server) return;
			shimEvents.off("closed", on);
			onClosed?.();
			resolve();
		};
		shimEvents.on("closed", on);
	});
}

function gate() {
	let release;
	const promise = new Promise((r) => (release = r));
	return { promise, release };
}

function match(actual, expected) {
	for (const [k, v] of Object.entries(expected)) {
		if (v !== null && typeof v === "object") match(actual[k], v);
		else assert.equal(actual[k], v, k);
	}
}

function captureStderr() {
	const lines = [];
	const orig = process.stderr.write;
	process.stderr.write = (chunk, enc, cb) => {
		lines.push(typeof chunk === "string" ? chunk : Buffer.from(chunk).toString());
		(typeof enc === "function" ? enc : cb)?.();
		return true;
	};
	return { lines, restore: () => (process.stderr.write = orig) };
}

const runUntilAborted = (aborts) => {
	const g = gate();
	const aborted = gate();
	return {
		release: g.release,
		aborted: aborted.promise,
		onStart: async (_start, turn) => {
			turn.emit({ type: "turn-running" });
			await new Promise((resolve) => {
				turn.abortSignal.addEventListener("abort", () => {
					aborts.push("aborted");
					aborted.release();
					resolve();
				});
				void g.promise.then(resolve);
			});
		},
	};
};

// starve blocks the event loop for ms, standing in for a process that is not
// scheduled for that long under load (Go-only starved cases).
function starve(ms) {
	const end = performance.now() + ms;
	while (performance.now() < end) {}
}

// disconnectCase closes the host socket mid-turn. An expected abort is
// awaited as the abort event itself (bounded by run.mjs's watchdog), not
// after a sleep raced against the bridge's timer. An expected absence of an
// abort is checked once a `wait` ms timer, started after the bridge's own
// close handler ran, has fired: the bridge arms its disconnect timer
// synchronously in that handler, every delay it could arm in these cases
// (the configured or env 50 ms, 1 ms for a value Node would reject or
// overflow) is shorter than `wait`, so its timer expires strictly earlier,
// Node runs timers in expiry order, and the abort it would cause is
// synchronous in its callback.
async function disconnectCase({ opts, wait, close, expected, starved = false }) {
	const aborts = [];
	const turn = runUntilAborted(aborts);
	const handle = await startBridge({ onStart: turn.onStart, ...opts });
	const { client, server } = await connectWithServer(handle.port);
	await client.waitFor((f) => f.type === "bridge-hello");
	client.send({ type: "start" });
	await client.waitFor((f) => f.type === "turn-running");
	const closed = serverClosed(server);
	close(client, handle);
	if (starved) starve(wait + 50);
	if (expected.length > 0) await turn.aborted;
	else {
		await closed;
		const slept = sleep(wait);
		if (starved) starve(wait + 50);
		await slept;
	}
	assert.deepEqual(aborts, expected);
	turn.release();
}

async function reconnectInTime(starved) {
	const aborts = [];
	const turn = runUntilAborted(aborts);
	const handle = await startBridge({ onStart: turn.onStart, hostDisconnectTimeoutMs: 100 });
	const { client, server } = await connectWithServer(handle.port);
	await client.waitFor((f) => f.type === "bridge-hello");
	client.send({ type: "start" });
	await client.waitFor((f) => f.type === "turn-running");
	const { client: reconnected, server: replacement } = await connectWithServer(handle.port);
	await reconnected.waitFor((f) => f.type === "bridge-hello");
	replacement.hold();
	const held = new Promise((resolve) => {
		const on = (socket) => {
			if (socket !== replacement) return;
			shimEvents.off("held", on);
			resolve();
		};
		shimEvents.on("held", on);
	});
	reconnected.send({ type: "resume", lastSeenEventId: 0 });
	await held;
	const closed = serverClosed(server, () => replacement.release());
	client.close();
	await closed;
	const slept = sleep(200);
	if (starved) starve(250);
	await slept;
	assert.deepEqual(aborts, []);
	turn.release();
}

export const cases = {
	"capability-error-preserves-context": async () => {
		const cause = new Error("inner");
		const error = new HarnessBridgeCapabilityUnsupportedError({
			message: "The bridge does not support this capability.",
			harnessId: "example",
			cause,
		});
		assert.equal(error.name, "AI_HarnessBridgeCapabilityUnsupportedError");
		assert.equal(error.message, "The bridge does not support this capability.");
		assert.equal(error.harnessId, "example");
		assert.equal(error.cause, cause);
		assert.equal(HarnessBridgeCapabilityUnsupportedError.isInstance(error), true);
	},

	"capability-error-recognizes-serialized-shape": async () => {
		assert.equal(
			HarnessBridgeCapabilityUnsupportedError.isInstance({
				name: "AI_HarnessBridgeCapabilityUnsupportedError",
				message: "Unsupported.",
				stack: "stack",
			}),
			true,
		);
	},

	"capability-error-rejects-unrelated": async () => {
		assert.equal(HarnessBridgeCapabilityUnsupportedError.isInstance(new Error("x")), false);
		assert.equal(
			HarnessBridgeCapabilityUnsupportedError.isInstance({ name: "AI_HarnessBridgeCapabilityUnsupportedError" }),
			false,
		);
		assert.equal(HarnessBridgeCapabilityUnsupportedError.isInstance(null), false);
	},

	"dedup-start-waiting-teardown": async () => {
		const g = gate();
		const starts = [];
		const handle = await startBridge({
			onStart: async (_start, turn) => {
				starts.push(turn);
				turn.emit({ type: "text-delta", delta: "started" });
				if (starts.length === 1) await g.promise;
				else turn.emit({ type: "finish" });
			},
		});
		const client = await connect(handle.port);
		await client.waitFor((f) => f.type === "bridge-hello");
		client.send({ type: "start", startId: "turn-1" });
		await client.waitFor((f) => f.type === "text-delta");
		client.send({ type: "start", startId: "turn-2" });
		client.send({ type: "start", startId: "turn-2" });
		await waitFor(() => assert.equal(starts[0].abortSignal.aborted, true));
		assert.equal(starts.length, 1);
		g.release();
		await client.waitFor((f) => f.type === "finish");
		assert.equal(starts.length, 2);
	},

	"ignores-duplicate-start-ids": async () => {
		const g = gate();
		const starts = [];
		const handle = await startBridge({
			onStart: async (_start, turn) => {
				starts.push(turn);
				turn.emit({ type: "text-delta", delta: "started" });
				await g.promise;
				turn.emit({ type: "finish" });
			},
		});
		const client = await connect(handle.port);
		match(await client.waitFor((f) => f.type === "bridge-hello"), { capabilities: { idempotentStart: true } });
		client.send({ type: "start", startId: "turn-1" });
		await client.waitFor((f) => f.type === "text-delta");
		client.send({ type: "start", startId: "turn-1" });
		client.send({ type: "resume", lastSeenEventId: 0 });
		await waitFor(() => assert.equal(client.frames.filter((f) => f.type === "text-delta").length, 2));
		assert.equal(starts.length, 1);
		assert.equal(starts[0].abortSignal.aborted, false);
		g.release();
		await client.waitFor((f) => f.type === "finish");

		const replacement = await connect(handle.port);
		await replacement.waitFor((f) => f.type === "bridge-hello");
		replacement.send({ type: "start", startId: "turn-1" });
		replacement.send({ type: "resume", lastSeenEventId: 0 });
		await replacement.waitFor((f) => f.type === "finish");
		assert.equal(starts.length, 1);
		assert.deepEqual(replacement.seqs(), [1, 2]);

		replacement.send({ type: "start", startId: "turn-2" });
		await waitFor(() => assert.equal(starts.length, 2));
	},

	"port-in-use": async () => {
		const handle = await startBridge({ onStart: async () => {} });
		await assert.rejects(
			runBridge({
				bridgeType: "test",
				bridgeStateDir: stateDir("port-conflict"),
				port: handle.port,
				publicKey: PUBLIC_KEY,
				onStart: async () => {},
				onExit: () => {},
			}),
			(e) => e.code === "EADDRINUSE",
		);
	},

	"hello-and-monotonic-seq": async () => {
		const handle = await startBridge({
			onStart: async (_start, turn) => {
				turn.emit({ type: "text-delta", delta: "a" });
				turn.emit({ type: "text-delta", delta: "b" });
				turn.emit({ type: "finish" });
			},
		});
		const client = await connect(handle.port);
		const hello = await client.waitFor((f) => f.type === "bridge-hello");
		match(hello, { type: "bridge-hello", state: "waiting", capabilities: { experimental_userMessageResponses: true } });
		client.send({ type: "start" });
		await client.waitFor((f) => f.type === "finish");
		const events = client.frames.filter((f) => f.type === "text-delta" || f.type === "finish");
		assert.deepEqual(events.map((e) => e.seq), [1, 2, 3]);
	},

	"withholds-live-events-until-replay": async () => {
		const g = gate();
		const finished = gate();
		const handle = await startBridge({
			onStart: async (_start, turn) => {
				turn.emit({ type: "text-delta", delta: "one" });
				turn.emit({ type: "text-delta", delta: "two" });
				await g.promise;
				turn.emit({ type: "text-delta", delta: "three" });
				turn.emit({ type: "finish" });
				finished.release();
			},
		});
		const a = await connect(handle.port);
		await a.waitFor((f) => f.type === "bridge-hello");
		a.send({ type: "start" });
		await a.waitFor((f) => f.seq === 2);
		a.close();
		const b = await connect(handle.port);
		await b.waitFor((f) => f.type === "bridge-hello");
		g.release();
		await finished.promise;
		b.send({ type: "resume", lastSeenEventId: 2 });
		await b.waitFor((f) => f.seq === 4);
		const events = b.frames.filter((f) => typeof f.seq === "number");
		assert.equal(events.length, 2);
		match(events[0], { type: "text-delta", delta: "three", seq: 3 });
		match(events[1], { type: "finish", seq: 4 });
	},

	"routes-host-tool-result": async () => {
		const handle = await startBridge({
			onStart: async (_start, turn) => {
				turn.emit({ type: "tool-call", toolCallId: "tc1", toolName: "foo", input: "{}" });
				const result = await turn.requestToolResult("tc1");
				turn.emit({ type: "tool-observed", output: result.output });
				turn.emit({ type: "finish" });
			},
		});
		const client = await connect(handle.port);
		await client.waitFor((f) => f.type === "bridge-hello");
		client.send({ type: "start" });
		await client.waitFor((f) => f.type === "tool-call");
		client.send({ type: "tool-result", toolCallId: "tc1", output: "OK" });
		const observed = await client.waitFor((f) => f.type === "tool-observed");
		assert.equal(observed.output, "OK");
	},

	"disconnect-timeout-aborts": () =>
		disconnectCase({ opts: { hostDisconnectTimeoutMs: 50 }, wait: 150, close: (c) => c.close(), expected: ["aborted"] }),

	// The replacement connection is opened before the close and its resume is
	// held by the shim until the bridge's close handler armed the 100 ms
	// timer; it is then delivered in that same tick, so the resume clears the
	// timer before any timer can run (TS reconnects after the close over real
	// sockets, which raced the timer under load). The absence of an abort is
	// checked after a 200 ms timer started after the close: see disconnectCase.
	"disconnect-timeout-reconnect-in-time": () => reconnectInTime(false),

	// Go-only: the cases above in a process that is not scheduled for longer
	// than the bridge's timer, after the host closed its socket (and, for the
	// absence of an abort, after the bridge's close handler ran).
	"disconnect-timeout-aborts-starved": () =>
		disconnectCase({ opts: { hostDisconnectTimeoutMs: 50 }, wait: 150, close: (c) => c.close(), expected: ["aborted"], starved: true }),
	"disconnect-timeout-reconnect-in-time-starved": () => reconnectInTime(true),
	"disconnect-timeout-suspend-starved": () =>
		disconnectCase({
			opts: { hostDisconnectTimeoutMs: 50 },
			wait: 150,
			close: (c) => c.ws.close(1000, "suspended"),
			expected: [],
			starved: true,
		}),


	"disconnect-timeout-suspend": () =>
		disconnectCase({
			opts: { hostDisconnectTimeoutMs: 50 },
			wait: 150,
			close: (c) => c.ws.close(1000, "suspended"),
			expected: [],
		}),

	"disconnect-timeout-invalid-NaN": () =>
		disconnectCase({ opts: { hostDisconnectTimeoutMs: Number.NaN }, wait: 150, close: (c) => c.close(), expected: [] }),
	"disconnect-timeout-invalid-negative": () =>
		disconnectCase({ opts: { hostDisconnectTimeoutMs: -50 }, wait: 150, close: (c) => c.close(), expected: [] }),
	"disconnect-timeout-invalid-zero": () =>
		disconnectCase({ opts: { hostDisconnectTimeoutMs: 0 }, wait: 150, close: (c) => c.close(), expected: [] }),
	"disconnect-timeout-invalid-large": () =>
		disconnectCase({ opts: { hostDisconnectTimeoutMs: 3_000_000_000 }, wait: 150, close: (c) => c.close(), expected: [] }),

	"disconnect-timeout-env-ignored": async () => {
		process.env.BRIDGE_HOST_DISCONNECT_TIMEOUT_MS = "50";
		try {
			await disconnectCase({ opts: {}, wait: 150, close: (c) => c.close(), expected: [] });
		} finally {
			delete process.env.BRIDGE_HOST_DISCONNECT_TIMEOUT_MS;
		}
	},

	"disconnect-timeout-none": () =>
		disconnectCase({ opts: {}, wait: 150, close: (c) => c.close(), expected: [] }),

	"user-message-accepted": async () => {
		const g = gate();
		const pendingCounts = [];
		const handle = await startBridge({
			onStart: async (_start, turn) => {
				pendingCounts.push(turn.experimental_userMessages.pendingCount);
				for await (const message of turn.experimental_userMessages) {
					pendingCounts.push(turn.experimental_userMessages.pendingCount);
					turn.emit({ type: "user-message-observed", text: message.text });
					message.accept();
					pendingCounts.push(turn.experimental_userMessages.pendingCount);
					await g.promise;
					return;
				}
			},
		});
		const client = await connect(handle.port);
		await client.waitFor((f) => f.type === "bridge-hello");
		client.send({ type: "start" });
		client.send({ type: "user-message", messageId: "message-1", text: "Change course." });
		match(await client.waitFor((f) => f.type === "user-message-response"), {
			type: "user-message-response",
			messageId: "message-1",
			accepted: true,
		});
		match(await client.waitFor((f) => f.type === "user-message-observed"), { text: "Change course." });
		assert.deepEqual(pendingCounts, [0, 1, 0]);
		g.release();
	},

	"user-message-without-id": async () => {
		const handle = await startBridge({
			onStart: async (_start, turn) => {
				for await (const message of turn.experimental_userMessages) {
					message.accept();
					return;
				}
			},
		});
		const client = await connect(handle.port);
		await client.waitFor((f) => f.type === "bridge-hello");
		client.send({ type: "start" });
		client.send({ type: "user-message", text: "/compact" });
		const response = await client.waitFor((f) => f.type === "user-message-response");
		assert.equal(typeof response.messageId, "string");
		assert.equal(response.accepted, true);
	},

	"user-message-not-owner": async () => {
		const g = gate();
		let userMessages;
		const handle = await startBridge({
			onStart: async (_start, turn) => {
				userMessages = turn.experimental_userMessages;
				await g.promise;
			},
		});
		const owner = await connect(handle.port);
		await owner.waitFor((f) => f.type === "bridge-hello");
		owner.send({ type: "start" });
		await waitFor(() => assert.notEqual(userMessages, undefined));
		const other = await connect(handle.port);
		await other.waitFor((f) => f.type === "bridge-hello");
		other.send({ type: "user-message", messageId: "message-1", text: "Change course." });
		match(await other.waitFor((f) => f.type === "user-message-response"), {
			messageId: "message-1",
			accepted: false,
			error: { message: "The connection does not own the active bridge turn." },
		});
		assert.equal(userMessages?.pendingCount, 0);
		g.release();
	},

	"user-message-retry-dedup": async () => {
		const g = gate();
		let observedCount = 0;
		const handle = await startBridge({
			onStart: async (_start, turn) => {
				for await (const message of turn.experimental_userMessages) {
					observedCount++;
					message.accept();
					await g.promise;
					return;
				}
			},
		});
		const client = await connect(handle.port);
		await client.waitFor((f) => f.type === "bridge-hello");
		client.send({ type: "start" });
		const request = { type: "user-message", messageId: "message-1", text: "Change course." };
		client.send(request);
		await client.waitFor((f) => f.type === "user-message-response");
		client.send(request);
		await waitFor(() => assert.equal(client.frames.filter((f) => f.type === "user-message-response").length, 2));
		assert.equal(observedCount, 1);
		g.release();
	},

	"user-message-no-active-turn": async () => {
		const handle = await startBridge({ onStart: async () => {} });
		const client = await connect(handle.port);
		await client.waitFor((f) => f.type === "bridge-hello");
		client.send({ type: "user-message", messageId: "message-1", text: "Too late." });
		match(await client.waitFor((f) => f.type === "user-message-response"), {
			messageId: "message-1",
			accepted: false,
			error: { message: "The bridge has no active turn to steer." },
		});
	},

	"warnings-to-stderr": async () => {
		const cap = captureStderr();
		try {
			const handle = await startBridge({
				onStart: async (_start, turn) => {
					turn.emitWarning({ message: "watch this" });
					turn.emit({ type: "finish" });
				},
			});
			const client = await connect(handle.port);
			await client.waitFor((f) => f.type === "bridge-hello");
			client.send({ type: "start" });
			await client.waitFor((f) => f.type === "finish");
			assert.ok(cap.lines.includes("[harness:test:warn] watch this\n"), JSON.stringify(cap.lines));
			assert.equal(client.frames.some((f) => f.type === "error"), false);
		} finally {
			cap.restore();
		}
	},

	"errors-to-stderr": async () => {
		const cap = captureStderr();
		try {
			const error = { name: "AdapterError", data: { message: "boom" } };
			const handle = await startBridge({
				onStart: async (_start, turn) => {
					turn.emitError({ error, message: "adapter failed" });
					turn.emit({ type: "finish" });
				},
			});
			const client = await connect(handle.port);
			await client.waitFor((f) => f.type === "bridge-hello");
			client.send({ type: "start" });
			const errorFrame = await client.waitFor((f) => f.type === "error");
			await client.waitFor((f) => f.type === "finish");
			assert.deepEqual(errorFrame.error, error);
			assert.ok(
				cap.lines.includes('[harness:test:error] adapter failed: {"name":"AdapterError","data":{"message":"boom"}}\n'),
				JSON.stringify(cap.lines),
			);
		} finally {
			cap.restore();
		}
	},

	"log-cleared-per-turn-seq-monotonic": async () => {
		let turnNo = 0;
		const handle = await startBridge({
			onStart: async (_start, turn) => {
				turnNo++;
				turn.emit({ type: "text-delta", delta: `t${turnNo}` });
				turn.emit({ type: "finish" });
			},
		});
		const a = await connect(handle.port);
		await a.waitFor((f) => f.type === "bridge-hello");
		a.send({ type: "start" });
		await a.waitFor((f) => f.type === "finish");
		a.send({ type: "start" });
		await a.waitFor((f) => f.seq === 4);
		const b = await connect(handle.port);
		await b.waitFor((f) => f.type === "bridge-hello");
		b.send({ type: "resume", lastSeenEventId: 0 });
		await b.waitFor((f) => f.seq === 4);
		assert.deepEqual(b.seqs(), [3, 4]);
	},

	"start-serialized-behind-slow-teardown": async () => {
		let active = 0;
		let maxActive = 0;
		const teardown = gate();
		let turnNo = 0;
		const handle = await startBridge({
			onStart: async (_start, turn) => {
				active++;
				maxActive = Math.max(maxActive, active);
				if (++turnNo === 1) {
					await new Promise((resolve) => {
						if (turn.abortSignal.aborted) return resolve();
						turn.abortSignal.addEventListener("abort", () => resolve(), { once: true });
					});
					await teardown.promise;
					turn.emit({ type: "text-delta", delta: "late-from-old-turn" });
				} else {
					turn.emit({ type: "text-delta", delta: "new-turn" });
					turn.emit({ type: "finish" });
				}
				active--;
			},
		});
		const client = await connect(handle.port);
		await client.waitFor((f) => f.type === "bridge-hello");
		client.send({ type: "start" });
		client.send({ type: "abort" });
		client.send({ type: "start" });
		setTimeout(teardown.release, 50);
		await client.waitFor((f) => f.type === "finish");
		assert.equal(maxActive, 1);
		const deltas = client.frames.filter((f) => f.type === "text-delta").map((f) => f.delta);
		assert.ok(deltas.indexOf("late-from-old-turn") < deltas.indexOf("new-turn"), JSON.stringify(deltas));
	},

	"proceeds-past-teardown-that-never-settles": async () => {
		const first = gate();
		const second = gate();
		let turnNo = 0;
		const handle = await startBridge({
			turnTeardownGraceMs: 50,
			onStart: async (_start, turn) => {
				if (++turnNo === 1) await first.promise;
				else {
					turn.emit({ type: "text-delta", delta: "second-turn-live" });
					await second.promise;
					turn.emit({ type: "finish" });
				}
			},
		});
		const client = await connect(handle.port);
		await client.waitFor((f) => f.type === "bridge-hello");
		client.send({ type: "start" });
		client.send({ type: "abort" });
		client.send({ type: "start" });
		await client.waitFor((f) => f.delta === "second-turn-live");
		first.release();
		await sleep(20);
		const probe = await connect(handle.port);
		const hello = await probe.waitFor((f) => f.type === "bridge-hello");
		assert.equal(hello.state, "running");
		second.release();
		await client.waitFor((f) => f.type === "finish");
	},

	"bridge-stop-resume-data": async () => {
		let exited = false;
		const exit = gate();
		const handle = await runBridge({
			bridgeType: "test",
			bridgeStateDir: stateDir("stop"),
			port: 0,
			publicKey: PUBLIC_KEY,
			onStart: async () => {},
			onStop: () => ({ threadId: "th_42" }),
			onExit: () => {
				exited = true;
				exit.release();
			},
		});
		cleanups.push(() => handle.close());
		const client = await connect(handle.port);
		await client.waitFor((f) => f.type === "bridge-hello");
		client.send({ type: "stop" });
		const stop = await client.waitFor((f) => f.type === "bridge-stop");
		assert.deepEqual(stop.data, { threadId: "th_42" });
		// The bridge exits after it drained the socket and flushed its event
		// log to disk (file I/O): wait for onExit itself, bounded by run.mjs's
		// watchdog, not a 50 ms sleep.
		await exit.promise;
		assert.equal(exited, true);
	},

	"second-client-abort-keeps-streaming": async () => {
		const abortObserved = gate();
		const handle = await startBridge({
			onStart: async (_start, turn) => {
				turn.emit({ type: "text-delta", delta: "one" });
				turn.abortSignal.addEventListener("abort", () => abortObserved.release(), { once: true });
				await abortObserved.promise;
				turn.emit({ type: "aborted" });
				turn.emit({ type: "finish" });
			},
		});
		const a = await connect(handle.port);
		await a.waitFor((f) => f.type === "bridge-hello");
		a.send({ type: "start" });
		await a.waitFor((f) => f.seq === 1);
		const b = await connect(handle.port);
		await b.waitFor((f) => f.type === "bridge-hello");
		b.send({ type: "abort" });
		await a.waitFor((f) => f.type === "finish");
		assert.deepEqual(a.frames.map((f) => f.type), ["bridge-hello", "text-delta", "aborted", "finish"]);
		assert.deepEqual(b.seqs(), []);
	},

	"stream-goes-to-socket-asking-next-turn": async () => {
		const handle = await startBridge({ onStart: async (_start, turn) => turn.emit({ type: "finish" }) });
		const a = await connect(handle.port);
		await a.waitFor((f) => f.type === "bridge-hello");
		a.send({ type: "start" });
		await a.waitFor((f) => f.type === "finish");
		const b = await connect(handle.port);
		await b.waitFor((f) => f.type === "bridge-hello");
		b.send({ type: "start" });
		await b.waitFor((f) => f.type === "finish");
		assert.deepEqual(a.seqs(), [1]);
		assert.deepEqual(b.seqs(), [2]);
	},

	"parse-error-replies-to-sender": async () => {
		const handle = await startBridge({ onStart: async (_start, turn) => turn.emit({ type: "finish" }) });
		const a = await connect(handle.port);
		await a.waitFor((f) => f.type === "bridge-hello");
		a.send({ type: "start" });
		await a.waitFor((f) => f.type === "finish");
		const b = await connect(handle.port);
		await b.waitFor((f) => f.type === "bridge-hello");
		b.sendRaw("not json");
		const error = await b.waitFor((f) => f.type === "error");
		assert.ok(String(error.error).includes("protocol parse error"), String(error.error));
		assert.equal(a.frames.some((f) => f.type === "error"), false);
	},

	"destroy-runs-onDestroy-before-exit": async () => {
		let exited = false;
		let destroyed = 0;
		const handle = await runBridge({
			bridgeType: "test",
			bridgeStateDir: stateDir("destroy"),
			port: 0,
			publicKey: PUBLIC_KEY,
			onStart: async () => {},
			onDestroy: async () => {
				destroyed++;
			},
			onExit: () => {
				exited = true;
			},
		});
		cleanups.push(() => handle.close());
		const client = await connect(handle.port);
		await client.waitFor((f) => f.type === "bridge-hello");
		client.send({ type: "destroy" });
		await waitFor(() => {
			assert.equal(destroyed, 1);
			assert.equal(exited, true);
		});
	},

	"invalid-public-key": async () => {
		await assert.rejects(
			runBridge({
				bridgeType: "test",
				bridgeStateDir: stateDir("missing-key"),
				port: 0,
				publicKey: "not-a-key",
				onStart: async () => {},
				onExit: () => {},
			}),
			{ message: "The bridge requires a valid Ed25519 public key for authentication." },
		);
	},

	"rejects-proof-signed-by-another-key": () => rejectsProof((frame) => proofFor(OTHER.privateKey, frame)),
	"rejects-command-instead-of-proof": () => rejectsProof(() => JSON.stringify({ type: "start" })),

	"disk-replay": async () => {
		const dir = stateDir("replay");
		const eventLogPath = `${dir}/event-log.ndjson`;
		const first = await runBridge({
			bridgeType: "test",
			bridgeStateDir: dir,
			port: 0,
			publicKey: PUBLIC_KEY,
			onStart: async (_s, turn) => {
				turn.emit({ type: "text-delta", id: "m", delta: "one" });
				turn.emit({ type: "text-delta", id: "m", delta: "two" });
				turn.emit({ type: "text-delta", id: "m", delta: "three" });
				turn.emit({ type: "finish" });
			},
			onExit: () => {},
		});
		const c1 = await connect(first.port);
		await c1.waitFor((f) => f.type === "bridge-hello");
		c1.send({ type: "start" });
		await c1.waitFor((f) => f.type === "finish");
		assert.deepEqual(c1.frames.filter((f) => f.type === "text-delta").map((f) => f.delta), ["one", "two", "three"]);
		assert.equal(c1.seqs().at(-1), 4);
		await waitFor(() => assert.equal(readFileSync(eventLogPath, "utf8").split("\n").filter(Boolean).length, 4));
		c1.close();
		await first.close();

		process.env.BRIDGE_REPLAY_FROM_DISK = "1";
		try {
			const second = await runBridge({
				bridgeType: "test",
				bridgeStateDir: dir,
				port: 0,
				publicKey: PUBLIC_KEY,
				onStart: async () => {
					throw new Error("onStart must not run during replay");
				},
				onExit: () => {},
			});
			cleanups.push(() => second.close());
			const c2 = await connect(second.port);
			await c2.waitFor((f) => f.type === "bridge-hello");
			c2.send({ type: "resume", lastSeenEventId: 2 });
			await c2.waitFor((f) => f.type === "finish");
			assert.deepEqual(c2.frames.filter((f) => f.type === "text-delta").map((f) => f.delta), ["three"]);
			assert.equal(c2.seqs().at(-1), 4);
		} finally {
			delete process.env.BRIDGE_REPLAY_FROM_DISK;
		}
	},
};

async function rejectsProof(createProof) {
	let started = 0;
	const handle = await startBridge({
		onStart: async () => {
			started++;
		},
	});
	const ws = new WebSocket(`ws://127.0.0.1:${handle.port}/?agent_bridge_token=legacy-token`);
	cleanups.push(() => ws.close());
	const frames = [];
	const closed = new Promise((resolve) => ws.addEventListener("close", (ev) => resolve(ev.code)));
	ws.addEventListener("message", (ev) => {
		frames.push(ev.data);
		if (frames.length === 1) ws.send(createProof(ev.data));
	});
	assert.equal(await closed, 1008);
	assert.equal(frames.length, 1);
	assert.equal(JSON.parse(frames[0]).type, "bridge-auth-challenge");
	assert.equal(started, 0);
}
