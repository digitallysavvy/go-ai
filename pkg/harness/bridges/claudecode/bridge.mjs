import { appendFile, lstat, mkdir, readdir, realpath, stat, writeFile } from "node:fs/promises";
import { existsSync, readFileSync } from "node:fs";
import { createPublicKey, randomBytes, randomUUID, verify } from "node:crypto";
import { argv, env, pid, stdout } from "node:process";
import { WebSocketServer } from "ws";
import { Buffer as Buffer$1 } from "node:buffer";
import path from "node:path";
import * as claudeAgentSdk from "@anthropic-ai/claude-agent-sdk";
import * as mcpServerModule from "@modelcontextprotocol/sdk/server/mcp.js";
import { isDeepStrictEqual } from "node:util";
import { z } from "zod/v4";
//#region ../harness/dist/bridge/index.js
const BRIDGE_AUTH_TIMEOUT_MS = 1e4;
const BRIDGE_AUTH_MESSAGE_PREFIX = "ai-sdk-harness-bridge-auth-v1\0";
const PROOF_FRAME_REGEXP = /^\{"type":"bridge-auth-proof","signature":"([A-Za-z0-9_-]{86})"\}$/;
function createBridgeAuthMessage({ challenge }) {
	return Buffer$1.from(`${BRIDGE_AUTH_MESSAGE_PREFIX}${challenge}`, "utf8");
}
function serializeBridgeAuthChallengeFrame({ challenge }) {
	return JSON.stringify({
		type: "bridge-auth-challenge",
		challenge
	});
}
function parseBridgeAuthProofFrame({ text }) {
	return PROOF_FRAME_REGEXP.exec(text)?.[1];
}
const PUBLIC_KEY_REGEXP = /^[A-Za-z0-9_-]{43}$/;
const UNAUTHORIZED_CLOSE_CODE = 1008;
const INVALID_PUBLIC_KEY_MESSAGE = "The bridge requires a valid Ed25519 public key for authentication.";
function parseBridgeAuthPublicKey({ publicKey }) {
	if (publicKey == null || !PUBLIC_KEY_REGEXP.test(publicKey)) throw new Error(INVALID_PUBLIC_KEY_MESSAGE);
	let key;
	try {
		key = createPublicKey({
			key: {
				kty: "OKP",
				crv: "Ed25519",
				x: publicKey
			},
			format: "jwk"
		});
	} catch {
		throw new Error(INVALID_PUBLIC_KEY_MESSAGE);
	}
	if (key.asymmetricKeyType !== "ed25519") throw new Error(INVALID_PUBLIC_KEY_MESSAGE);
	return key;
}
function authenticateBridgeConnection({ ws, publicKey, timeoutMs = BRIDGE_AUTH_TIMEOUT_MS, onAuthenticated }) {
	const challenge = randomBytes(32).toString("hex");
	const timeout = setTimeout(() => ws.terminate(), timeoutMs);
	timeout.unref?.();
	const onError = () => {};
	ws.on("error", onError);
	ws.once("close", () => clearTimeout(timeout));
	ws.once("message", (raw, isBinary) => {
		clearTimeout(timeout);
		const text = isBinary ? void 0 : rawDataToString(raw);
		const signature = text == null ? void 0 : parseBridgeAuthProofFrame({ text });
		if (signature == null || !verify(null, createBridgeAuthMessage({ challenge }), publicKey, Buffer$1.from(signature, "base64url"))) {
			ws.close(UNAUTHORIZED_CLOSE_CODE, "unauthorized");
			return;
		}
		ws.off("error", onError);
		onAuthenticated();
	});
	ws.send(serializeBridgeAuthChallengeFrame({ challenge }));
}
function rawDataToString(raw) {
	const buffer = Array.isArray(raw) ? Buffer$1.concat(raw) : Buffer$1.isBuffer(raw) ? raw : Buffer$1.from(raw);
	if (buffer.byteLength > 1024) return void 0;
	return buffer.toString("utf8");
}
const name = "AI_HarnessBridgeCapabilityUnsupportedError";
/**
* Signals an unsupported capability discovered inside a sandbox bridge.
* `isInstance` also recognizes the serialized error shape received by the
* host, where it can be translated to `HarnessCapabilityUnsupportedError`.
*/
var HarnessBridgeCapabilityUnsupportedError = class extends Error {
	constructor({ message, harnessId, cause }) {
		super(message);
		Object.defineProperty(this, "name", { value: name });
		this.harnessId = harnessId;
		this.cause = cause;
	}
	static isInstance(error) {
		return error != null && typeof error === "object" && "name" in error && error.name === name && "message" in error && typeof error.message === "string";
	}
};
function assertWriteProtectedPathEntries(entries) {
	for (const entry of entries) if (typeof entry !== "string" || entry.length === 0 || path.posix.isAbsolute(entry) || entry.split("/").some((segment) => segment === "" || segment === "." || segment === "..")) throw new TypeError(`Write-protected path entries must be relative paths without empty, "." or ".." segments; received ${JSON.stringify(entry)}.`);
}
function isInsideWriteProtectionPath({ parent, candidate, pathIdentities }) {
	const parentSegments = path.posix.normalize(parent).split("/").filter(Boolean);
	const candidateSegments = path.posix.normalize(candidate).split("/").filter(Boolean);
	if (parentSegments.length > candidateSegments.length) return false;
	let parentPrefix = "";
	let candidatePrefix = "";
	for (let index = 0; index < parentSegments.length; index++) {
		const parentSegment = parentSegments[index];
		const candidateSegment = candidateSegments[index];
		parentPrefix += `/${parentSegment}`;
		candidatePrefix += `/${candidateSegment}`;
		if (parentSegment === candidateSegment) continue;
		if (pathIdentities != null) {
			const parentIdentity = pathIdentities.get(parentPrefix);
			const candidateIdentity = pathIdentities.get(candidatePrefix);
			if (parentIdentity === void 0 || candidateIdentity === void 0) return true;
			if (parentIdentity !== null && candidateIdentity !== null) {
				if (parentIdentity !== candidateIdentity) return false;
				continue;
			}
		}
		if (isAsciiSegment(parentSegment) && isAsciiSegment(candidateSegment) && parentSegment.toLowerCase() !== candidateSegment.toLowerCase()) return false;
	}
	return true;
}
function isAsciiSegment(segment) {
	for (const character of segment) if (character.charCodeAt(0) > 127) return false;
	return true;
}
function matchesWriteProtectedPath({ targets, protectedPaths, anyProtectedPathExists, pathIdentities }) {
	return targets.some((target) => protectedPaths.some((protectedPath) => isInsideWriteProtectionPath({
		parent: protectedPath,
		candidate: target.path,
		pathIdentities
	}) || isInsideWriteProtectionPath({
		parent: target.path,
		candidate: protectedPath,
		pathIdentities
	})) || anyProtectedPathExists && target.isMultiLinkFile);
}
/**
* Returns whether writing to any of `paths` touches a write-protected path and
* therefore requires the host's approval. Runs inside the sandbox, next to the
* files it checks.
*
* `writeProtectedPaths` entries are relative to `workDir` and must not contain
* empty, `.`, or `..` segments. Relative `paths` resolve against `cwd`, which
* defaults to `workDir`.
*
* A path matches when its canonical location is a protected path, lies inside
* one, or is a parent of one. Each protected entry is protected both at its
* literal location below the canonical working directory and at its canonical
* location. The literal location covers parents of a protected path that is
* itself a symlink, whose canonical location lies elsewhere.
*
* Protected paths are resolved on every call because the filesystem can change
* during a session. Symlinks inside protected directories protect their
* targets as well, so files reachable through a protected path cannot be
* written through an unprotected alias. While any protected path exists,
* writes to files with more than one link match too. Any resolution failure,
* including dangling or looping symlinks, reports the write as protected.
* Existing path components are compared by filesystem identity. Missing names
* are matched conservatively, including ASCII case variants and ambiguous
* Unicode spellings, even on case-sensitive filesystems.
*/
async function isWriteProtectedPath({ workDir, cwd = workDir, paths, writeProtectedPaths }) {
	assertWriteProtectedPathEntries(writeProtectedPaths);
	if (paths.length === 0) return true;
	try {
		const canonicalWorkDir = await realpath(workDir);
		const protection = await collectWriteProtectedPaths({
			canonicalWorkDir,
			protectedRoots: await Promise.all(writeProtectedPaths.map((entry) => resolveExistingPrefix(`${workDir}/${entry}`)))
		});
		if (protection == null) return true;
		const targets = [];
		for (const filePath of paths) {
			if (typeof filePath !== "string" || filePath.trim().length === 0) return true;
			if (!path.posix.isAbsolute(filePath) && !path.posix.isAbsolute(cwd)) return true;
			const absolutePath = path.posix.isAbsolute(filePath) ? filePath : `${cwd}/${filePath}`;
			for (const candidatePath of /* @__PURE__ */ new Set([absolutePath, path.posix.normalize(absolutePath)])) {
				const target = await resolveExistingPrefix(candidatePath);
				const stats = protection.anyRootExists ? await lstatIfExists(target) : void 0;
				targets.push({
					path: target,
					isMultiLinkFile: stats?.isFile() === true && stats.nlink > 1
				});
			}
		}
		const protectedPaths = [...writeProtectedPaths.map((entry) => path.posix.join(canonicalWorkDir, entry)), ...protection.paths];
		const pathIdentities = /* @__PURE__ */ new Map();
		for (const filePath of [...protectedPaths, ...targets.map((target) => target.path)]) {
			let prefix = filePath;
			while (!pathIdentities.has(prefix)) {
				try {
					const stats = await stat(prefix, { bigint: true });
					if (stats.ino === 0n) return true;
					pathIdentities.set(prefix, `${stats.dev}:${stats.ino}`);
				} catch (error) {
					if (error == null || typeof error !== "object" || !("code" in error) || error.code !== "ENOENT") throw error;
					pathIdentities.set(prefix, null);
				}
				const parent = path.posix.dirname(prefix);
				if (parent === prefix) break;
				prefix = parent;
			}
		}
		return matchesWriteProtectedPath({
			targets,
			protectedPaths,
			pathIdentities,
			anyProtectedPathExists: protection.anyRootExists
		});
	} catch {
		return true;
	}
}
async function collectWriteProtectedPaths({ canonicalWorkDir, protectedRoots }) {
	const paths = [...protectedRoots];
	const queue = [];
	let anyRootExists = false;
	for (const root of protectedRoots) {
		const stats = await lstatIfExists(root);
		if (stats == null) continue;
		anyRootExists = true;
		if (stats.isDirectory()) queue.push(root);
	}
	const scanned = /* @__PURE__ */ new Set();
	let entryCount = 0;
	while (queue.length > 0) {
		const directory = queue.shift();
		if (scanned.has(directory)) continue;
		scanned.add(directory);
		for (const entry of await readdir(directory, { withFileTypes: true })) {
			entryCount += 1;
			if (entryCount > 2e3) return void 0;
			const entryPath = path.posix.join(directory, entry.name);
			if (entry.isSymbolicLink()) {
				const target = await realpath(entryPath);
				paths.push(target);
				if (isInsideWriteProtectionPath({
					parent: canonicalWorkDir,
					candidate: target
				}) && (await lstat(target)).isDirectory()) queue.push(target);
			} else if (entry.isDirectory()) queue.push(entryPath);
		}
	}
	return {
		paths,
		anyRootExists
	};
}
async function resolveExistingPrefix(inputPath) {
	let existingPath = inputPath;
	const missingSegments = [];
	while (await lstatIfExists(existingPath) == null) {
		const parent = path.posix.dirname(existingPath);
		const segment = path.posix.basename(existingPath);
		if (parent === existingPath || segment === ".." || segment === ".") throw new Error(`Unable to resolve path ${JSON.stringify(inputPath)}.`);
		missingSegments.unshift(segment);
		existingPath = parent;
	}
	return path.posix.join(await realpath(existingPath), ...missingSegments);
}
async function lstatIfExists(entryPath) {
	try {
		return await lstat(entryPath);
	} catch (error) {
		if (error != null && typeof error === "object" && "code" in error && error.code === "ENOENT") return;
		throw error;
	}
}
function getNormalizedInlineImage(part) {
	if (part.type === "file" && part.mediaType.startsWith("image/") && part.mediaType !== "image/*" && part.data.type === "data" && typeof part.data.data === "string") return {
		data: part.data.data,
		mediaType: part.mediaType
	};
}
function convertHarnessToolModelOutput({ output }) {
	switch (output.type) {
		case "text":
		case "error-text": return {
			content: [{
				type: "text",
				text: output.value
			}],
			isError: output.type === "error-text"
		};
		case "json":
		case "error-json": return {
			content: [{
				type: "text",
				text: JSON.stringify(output.value)
			}],
			isError: output.type === "error-json"
		};
		case "execution-denied": return {
			content: [{
				type: "text",
				text: output.reason ?? "Tool execution denied."
			}],
			isError: true
		};
		case "content": return {
			content: output.value.map((part) => {
				if (part.type === "text") return {
					type: "text",
					text: part.text
				};
				const image = getNormalizedInlineImage(part);
				if (image != null) return {
					type: "image",
					...image
				};
				throw new HarnessBridgeCapabilityUnsupportedError({ message: `Harnesses support only text and inline images in tool model output; unsupported content '${part.type}'.` });
			}),
			isError: false
		};
	}
}
const DEBUG_LEVEL_WEIGHT = {
	error: 0,
	warn: 1,
	info: 2,
	debug: 3,
	trace: 4
};
/** Exact-or-dotted-prefix subsystem match (`'bridge'` matches `'bridge.turn'`). */
function subsystemMatches(filters, subsystem) {
	if (!filters || filters.length === 0) return true;
	return filters.some((filter) => subsystem === filter || subsystem.startsWith(`${filter}.`));
}
function formatBridgeError(err) {
	if (err instanceof Error) return {
		name: err.name,
		message: err.message,
		stack: err.stack
	};
	if (typeof err === "string") return { message: err };
	if (err !== null && typeof err === "object") try {
		return { message: JSON.stringify(err) };
	} catch {}
	return { message: String(err) };
}
function createBridgeUserMessageQueue(options) {
	const messages = [];
	const waiters = [];
	const entries = /* @__PURE__ */ new Map();
	let closed = false;
	let pendingCount = 0;
	const enqueue = (input) => {
		const existing = entries.get(input.messageId);
		if (existing != null) {
			if (existing.response != null) options.respond(existing.response);
			return;
		}
		let settled = false;
		const settle = (response) => {
			if (settled) return;
			settled = true;
			pendingCount--;
			const entry = entries.get(input.messageId);
			if (entry != null) entry.response = response;
			options.respond(response);
		};
		const message = {
			messageId: input.messageId,
			text: input.text,
			accept: () => {
				settle({
					type: "user-message-response",
					messageId: input.messageId,
					accepted: true
				});
			},
			reject: (error) => {
				settle({
					type: "user-message-response",
					messageId: input.messageId,
					accepted: false,
					error: { message: formatBridgeError(error).message }
				});
			}
		};
		entries.set(input.messageId, { reject: message.reject });
		pendingCount++;
		if (closed) {
			message.reject(/* @__PURE__ */ new Error("The bridge turn is no longer accepting user messages."));
			return;
		}
		const waiter = waiters.shift();
		if (waiter != null) waiter({
			done: false,
			value: message
		});
		else messages.push(message);
	};
	const close = (error) => {
		if (closed) return;
		closed = true;
		const reason = error ?? /* @__PURE__ */ new Error("The bridge turn ended before accepting the user message.");
		for (const entry of entries.values()) if (entry.response == null) entry.reject(reason);
		messages.length = 0;
		while (waiters.length > 0) waiters.shift()({
			done: true,
			value: void 0
		});
	};
	return {
		get pendingCount() {
			return pendingCount;
		},
		enqueue,
		close,
		[Symbol.asyncIterator]() {
			return { next: () => {
				const message = messages.shift();
				if (message != null) return Promise.resolve({
					done: false,
					value: message
				});
				if (closed) return Promise.resolve({
					done: true,
					value: void 0
				});
				return new Promise((resolve) => {
					waiters.push(resolve);
				});
			} };
		}
	};
}
function parseEnvList(value) {
	if (!value) return void 0;
	const items = value.split(",").map((item) => item.trim()).filter(Boolean);
	return items.length > 0 ? items : void 0;
}
const ENV_TRUTHY = /* @__PURE__ */ new Set([
	"1",
	"true",
	"yes",
	"on"
]);
const WS_OPEN = 1;
async function runBridge(options) {
	const { bridgeType, bridgeStateDir, onStart, onStop, onDestroy } = options;
	const teardownGraceMs = options.turnTeardownGraceMs ?? 1e4;
	const hostDisconnectTimeoutMs = options.hostDisconnectTimeoutMs != null && Number.isFinite(options.hostDisconnectTimeoutMs) && options.hostDisconnectTimeoutMs > 0 ? Math.min(options.hostDisconnectTimeoutMs, 2147483647) : void 0;
	let hostDisconnectTimer;
	const clearHostDisconnectTimer = () => {
		clearTimeout(hostDisconnectTimer);
		hostDisconnectTimer = void 0;
	};
	const authPublicKey = parseBridgeAuthPublicKey({ publicKey: options.publicKey ?? env["BRIDGE_AUTH_PUBLIC_KEY"] });
	const bridgeWsPort = options.port ?? parseInt(env.BRIDGE_WS_PORT ?? "0", 10);
	const bridgeMetaPath = `${bridgeStateDir}/bridge-meta.json`;
	const startConfigPath = `${bridgeStateDir}/start-config.json`;
	const rerunStartConfigPath = `${bridgeStateDir}/rerun-start-config.json`;
	const eventLogPath = `${bridgeStateDir}/event-log.ndjson`;
	try {
		await mkdir(bridgeStateDir, { recursive: true });
	} catch {}
	let currentBoundPort = 0;
	let currentTurnState = "init";
	let activeSocket;
	let isFirstTurn = true;
	let turnAbort;
	let currentUserMessages;
	/**
	* Settles when the in-flight turn has fully wound down — `onStart`
	* returned or threw AND its completion state was recorded. `undefined`
	* between turns. A new `start` fences on this so turns never overlap.
	*/
	let activeTurn;
	let lastStartId;
	let debugConfig;
	let consoleCaptureInstalled = false;
	const envDebugEnabled = ENV_TRUTHY.has((env.HARNESS_DEBUG ?? "").toLowerCase());
	let seqCounter = 0;
	let eventLog = [];
	let diskBuffer = "";
	let flushPromise = null;
	const flushEventsToDisk = async () => {
		while (diskBuffer.length > 0) {
			const buf = diskBuffer;
			diskBuffer = "";
			await appendFile(eventLogPath, buf).catch(() => {});
		}
	};
	const scheduleEventFlush = () => {
		if (flushPromise) return;
		flushPromise = new Promise((resolve) => {
			setImmediate(() => {
				flushEventsToDisk().finally(resolve);
			});
		}).finally(() => {
			flushPromise = null;
			if (diskBuffer.length > 0) scheduleEventFlush();
		});
	};
	const flushPendingEventsToDisk = async () => {
		if (diskBuffer.length > 0 && !flushPromise) scheduleEventFlush();
		let inFlight = flushPromise;
		while (inFlight) {
			await inFlight;
			inFlight = flushPromise;
		}
	};
	if (env.BRIDGE_REPLAY_FROM_DISK === "1" && existsSync(eventLogPath)) try {
		eventLog = readFileSync(eventLogPath, "utf8").split("\n").map((line) => line.trim()).filter(Boolean).map((line) => ({
			seq: JSON.parse(line).seq,
			line
		}));
		seqCounter = eventLog.at(-1)?.seq ?? 0;
	} catch {
		eventLog = [];
		seqCounter = 0;
	}
	const pendingToolResults = /* @__PURE__ */ new Map();
	const bufferedToolResults = [];
	const pendingToolApprovals = /* @__PURE__ */ new Map();
	const writeBridgeMeta = async (state) => {
		try {
			await writeFile(bridgeMetaPath, JSON.stringify({
				type: bridgeType,
				port: currentBoundPort,
				state,
				pid
			}));
		} catch {}
	};
	const writeStartConfig = async (start) => {
		try {
			const serialized = JSON.stringify(start);
			await writeFile(startConfigPath, serialized);
			if (!existsSync(rerunStartConfigPath)) await writeFile(rerunStartConfigPath, serialized);
		} catch {}
	};
	const emit = (event) => {
		const seq = ++seqCounter;
		const line = JSON.stringify({
			...event,
			seq
		});
		eventLog.push({
			seq,
			line
		});
		diskBuffer += `${line}\n`;
		scheduleEventFlush();
		if (activeSocket?.readyState === WS_OPEN) try {
			activeSocket.send(line);
		} catch {}
	};
	const replay = (ws, afterSeq) => {
		for (const entry of eventLog) if (entry.seq > afterSeq && ws.readyState === WS_OPEN) ws.send(entry.line);
	};
	const shouldEmitDebugEvent = (level, subsystem) => {
		if (!debugConfig?.enabled) return false;
		const threshold = debugConfig.level ?? "debug";
		if (DEBUG_LEVEL_WEIGHT[level] > DEBUG_LEVEL_WEIGHT[threshold]) return false;
		return subsystemMatches(debugConfig.subsystems, subsystem);
	};
	const rawStdoutWrite = process.stdout.write.bind(process.stdout);
	const rawStderrWrite = process.stderr.write.bind(process.stderr);
	const writeErrorToStderr = (input) => {
		try {
			const formatted = formatBridgeError(input.error);
			rawStderrWrite(`[harness:${bridgeType}:error] ${input.message}: ${formatted.message}\n`);
			if (formatted.stack) rawStderrWrite(`${formatted.stack}\n`);
		} catch {}
	};
	const emitWarning = (input) => {
		try {
			for (const line of input.message.split("\n")) if (line.trim().length > 0) rawStderrWrite(`[harness:${bridgeType}:warn] ${line}\n`);
		} catch {}
	};
	const emitError = (input) => {
		writeErrorToStderr({
			message: input.message ?? "bridge error",
			error: input.error
		});
		emit({
			type: "error",
			error: serialiseError(input.error)
		});
	};
	const installConsoleCapture = () => {
		if (consoleCaptureInstalled) return;
		consoleCaptureInstalled = true;
		const buffers = {
			stdout: "",
			stderr: ""
		};
		const patch = (stream, raw) => (chunk, encoding, cb) => {
			if (debugConfig?.enabled) try {
				const enc = typeof encoding === "string" ? encoding : "utf8";
				const text = typeof chunk === "string" ? chunk : Buffer.from(chunk).toString(enc);
				const parts = (buffers[stream] + text.replace(/\r\n/g, "\n")).split("\n");
				buffers[stream] = parts.pop() ?? "";
				for (const line of parts) {
					const trimmed = line.replace(/\s+$/, "");
					if (trimmed) emit({
						type: "sandbox-log",
						source: bridgeType,
						stream,
						line: trimmed
					});
				}
			} catch {}
			return raw(chunk, encoding, cb);
		};
		process.stdout.write = patch("stdout", rawStdoutWrite);
		process.stderr.write = patch("stderr", rawStderrWrite);
	};
	const handleInbound = async (msg, ws) => {
		switch (msg.type) {
			case "start": {
				const startId = msg.startId;
				if (startId != null) {
					if (startId === lastStartId) return;
					lastStartId = startId;
				}
				for (;;) {
					const pendingTurn = activeTurn;
					if (pendingTurn == null) break;
					turnAbort?.abort();
					currentUserMessages?.close(/* @__PURE__ */ new Error("A new bridge turn replaced the active turn."));
					let graceTimer;
					const settled = await Promise.race([pendingTurn.then(() => true), new Promise((resolve) => {
						graceTimer = setTimeout(() => resolve(false), teardownGraceMs);
						graceTimer.unref?.();
					})]);
					clearTimeout(graceTimer);
					if (!settled) break;
				}
				let turnFinished;
				const thisTurn = new Promise((resolve) => turnFinished = resolve);
				activeTurn = thisTurn;
				activeSocket = ws;
				clearHostDisconnectTimer();
				const firstTurn = isFirstTurn;
				isFirstTurn = false;
				eventLog = [];
				diskBuffer = "";
				writeFile(eventLogPath, "").catch(() => {});
				turnAbort = new AbortController();
				currentTurnState = "running";
				writeStartConfig(msg);
				writeBridgeMeta("running");
				const startDebug = msg.debug;
				debugConfig = {
					enabled: startDebug?.enabled ?? envDebugEnabled,
					level: startDebug?.level ?? env.HARNESS_DEBUG_LEVEL,
					subsystems: startDebug?.subsystems ?? parseEnvList(env.HARNESS_DEBUG_SUBSYSTEMS)
				};
				if (debugConfig.enabled) installConsoleCapture();
				const userMessages = createBridgeUserMessageQueue({ respond: emit });
				const turn = {
					emit,
					requestToolResult: (requestInput) => {
						const request = typeof requestInput === "string" ? { toolCallId: requestInput } : requestInput;
						const bufferedIndex = bufferedToolResults.findIndex((buffered) => buffered.toolCallId === request.toolCallId || request.matches?.(buffered.result) === true);
						if (bufferedIndex >= 0) return Promise.resolve(bufferedToolResults.splice(bufferedIndex, 1)[0].result);
						return new Promise((resolve) => {
							pendingToolResults.set(request.toolCallId, {
								resolve,
								matches: request.matches
							});
						});
					},
					requestToolApproval: (approvalId) => new Promise((resolve) => {
						pendingToolApprovals.set(approvalId, resolve);
					}),
					experimental_userMessages: userMessages,
					abortSignal: turnAbort.signal,
					firstTurn,
					bridgeLog: (input) => {
						const level = input.level ?? "debug";
						if (!shouldEmitDebugEvent(level, input.subsystem)) return;
						emit({
							type: "debug-event",
							level,
							subsystem: input.subsystem,
							message: input.message,
							...input.attrs ? { attrs: input.attrs } : {},
							...input.error !== void 0 ? { error: formatBridgeError(input.error) } : {}
						});
					},
					emitWarning,
					emitError
				};
				currentUserMessages = userMessages;
				try {
					await onStart(msg, turn);
				} catch (err) {
					emitError({
						error: err,
						message: "bridge turn failed"
					});
				} finally {
					userMessages.close();
					if (currentUserMessages === userMessages) currentUserMessages = void 0;
					if (activeTurn === thisTurn) {
						activeTurn = void 0;
						currentTurnState = "waiting";
						writeBridgeMeta("waiting");
						clearHostDisconnectTimer();
					}
					turnFinished();
				}
				return;
			}
			case "tool-result": {
				const result = {
					output: msg.output,
					isError: msg.isError,
					toolResult: msg.toolResult
				};
				const exactPending = pendingToolResults.get(msg.toolCallId);
				const matchingPending = exactPending == null ? Array.from(pendingToolResults.entries()).find(([, pending]) => pending.matches?.(result) === true) : void 0;
				const pending = exactPending ?? matchingPending?.[1];
				const pendingId = exactPending != null ? msg.toolCallId : matchingPending?.[0];
				if (pending != null && pendingId != null) {
					pendingToolResults.delete(pendingId);
					pending.resolve(result);
				} else bufferedToolResults.push({
					toolCallId: msg.toolCallId,
					result
				});
				return;
			}
			case "tool-approval-response": {
				const resolver = pendingToolApprovals.get(msg.approvalId);
				if (resolver) {
					pendingToolApprovals.delete(msg.approvalId);
					resolver({
						approved: msg.approved,
						reason: msg.reason
					});
				}
				return;
			}
			case "user-message": {
				const messageId = msg.messageId ?? randomUUID();
				if (currentUserMessages == null) {
					sendControl(ws, {
						type: "user-message-response",
						messageId,
						accepted: false,
						error: { message: "The bridge has no active turn to steer." }
					});
					return;
				}
				if (ws !== activeSocket) {
					sendControl(ws, {
						type: "user-message-response",
						messageId,
						accepted: false,
						error: { message: "The connection does not own the active bridge turn." }
					});
					return;
				}
				currentUserMessages.enqueue({
					messageId,
					text: msg.text
				});
				return;
			}
			case "abort":
				turnAbort?.abort();
				return;
			case "resume":
				activeSocket = ws;
				clearHostDisconnectTimer();
				replay(ws, msg.lastSeenEventId);
				return;
			case "destroy":
				currentTurnState = "done";
				writeBridgeMeta("done");
				await onDestroy?.();
				drainThenExit(ws, 1e3, "destroy");
				return;
			case "stop":
				currentTurnState = "done";
				writeBridgeMeta("done");
				sendControl(ws, {
					type: "bridge-stop",
					data: await onStop?.() ?? {}
				});
				drainThenExit(ws, 1e3, "stop");
		}
	};
	writeBridgeMeta("init");
	const wss = new WebSocketServer({
		port: bridgeWsPort,
		host: "0.0.0.0"
	});
	const exit = () => {
		if (options.onExit) {
			options.onExit();
			return;
		}
		wss.close(() => process.exit(0));
		setTimeout(() => process.exit(0), 1e3).unref();
	};
	const drainThenExit = (ws, code, reason) => {
		const start = Date.now();
		const tick = () => {
			if (ws.bufferedAmount === 0 || ws.readyState !== WS_OPEN || Date.now() - start >= 5e3) {
				flushPendingEventsToDisk().finally(() => {
					try {
						ws.close(code, reason);
					} finally {
						exit();
					}
				});
				return;
			}
			setTimeout(tick, 10).unref();
		};
		tick();
	};
	wss.on("listening", () => {
		const addr = wss.address();
		currentBoundPort = typeof addr === "object" && addr ? addr.port : 0;
		currentTurnState = "waiting";
		writeBridgeMeta("waiting");
		stdout.write(JSON.stringify({
			type: "bridge-ready",
			port: currentBoundPort
		}) + "\n");
		options.onListening?.(currentBoundPort);
	});
	wss.on("connection", (ws) => authenticateBridgeConnection({
		ws,
		publicKey: authPublicKey,
		onAuthenticated: () => acceptConnection(ws)
	}));
	const acceptConnection = (ws) => {
		sendControl(ws, {
			type: "bridge-hello",
			state: currentTurnState,
			lastSeq: seqCounter,
			capabilities: {
				idempotentStart: true,
				experimental_userMessageResponses: true
			}
		});
		ws.on("message", (raw) => {
			let parsed;
			try {
				const text = typeof raw === "string" ? raw : Buffer.from(raw).toString("utf8");
				parsed = JSON.parse(text);
			} catch (err) {
				sendControl(ws, {
					type: "error",
					error: `protocol parse error: ${err.message}`
				});
				return;
			}
			handleInbound(parsed, ws);
		});
		ws.on("close", (_code, reason) => {
			if (activeSocket === ws) {
				activeSocket = void 0;
				if (hostDisconnectTimeoutMs != null && activeTurn != null && reason.toString() !== "suspended") {
					clearHostDisconnectTimer();
					hostDisconnectTimer = setTimeout(() => {
						hostDisconnectTimer = void 0;
						if (activeSocket == null) turnAbort?.abort();
					}, hostDisconnectTimeoutMs);
					hostDisconnectTimer.unref?.();
				}
			}
		});
		ws.on("error", () => {});
	};
	process.on("uncaughtException", (err) => {
		emitError({
			error: err,
			message: "uncaught exception"
		});
	});
	process.on("unhandledRejection", (err) => {
		emitError({
			error: err,
			message: "unhandled rejection"
		});
	});
	await new Promise((resolve, reject) => {
		if (wss.address() != null) {
			resolve();
			return;
		}
		wss.once("listening", resolve);
		wss.once("error", reject);
	});
	return {
		port: currentBoundPort,
		close: () => new Promise((resolve) => {
			wss.close(() => resolve());
		})
	};
}
function sendControl(socket, message) {
	if (socket?.readyState === WS_OPEN) try {
		socket.send(JSON.stringify(message));
	} catch {}
}
function serialiseError(err) {
	if (err instanceof Error) return {
		name: err.name,
		message: err.message,
		stack: err.stack
	};
	return err;
}
//#endregion
//#region src/bridge/compaction-latch.ts
function createCompactionLatch(emit) {
	let boundary;
	let summary;
	const tryEmit = () => {
		if (!boundary || summary === void 0) return;
		emit({
			type: "compaction",
			trigger: boundary.trigger,
			summary,
			...boundary.tokensBefore !== void 0 ? { tokensBefore: boundary.tokensBefore } : {},
			...boundary.tokensAfter !== void 0 ? { tokensAfter: boundary.tokensAfter } : {}
		});
		boundary = void 0;
		summary = void 0;
	};
	return {
		onBoundary(next) {
			boundary = next;
			tryEmit();
		},
		onSummary(next) {
			summary = next;
			tryEmit();
		}
	};
}
//#endregion
//#region src/bridge/claude-code-system-prompt.ts
function createClaudeCodeSystemPrompt(instructions, options) {
	return {
		type: "preset",
		preset: "claude_code",
		...instructions ? { append: instructions } : {},
		...options?.excludeDynamicSections !== void 0 ? { excludeDynamicSections: options.excludeDynamicSections } : {}
	};
}
//#endregion
//#region src/bridge/claude-skills-option.ts
function toClaudeSkillsOption(skills) {
	return skills && skills.length > 0 ? "all" : void 0;
}
//#endregion
//#region src/bridge/host-tool-names.ts
const HOST_TOOL_PREFIX = "mcp__harness-tools__";
function resolveHostToolName(toolName, toolAliases) {
	const resolvedName = toolAliases != null && Object.hasOwn(toolAliases, toolName) ? toolAliases[toolName] : toolName;
	return resolvedName.startsWith("mcp__harness-tools__") ? resolvedName.slice(20) : void 0;
}
//#endregion
//#region src/bridge/create-emit-stream-event.ts
function createClaudeStreamEventState() {
	return {
		nativeToolCallNames: /* @__PURE__ */ new Map(),
		approvalRequestedToolUseIds: /* @__PURE__ */ new Set(),
		partialBlocks: /* @__PURE__ */ new Map(),
		stepUsage: void 0,
		pendingStepToolUseIds: /* @__PURE__ */ new Set(),
		pendingStepAssistantUsage: void 0,
		pendingStepDeltaUsage: void 0,
		pendingStepUsage: void 0,
		pendingResponseUsage: void 0,
		responseOpen: false,
		stepOpen: false,
		mcpToolCalls: /* @__PURE__ */ new Map(),
		mcpHandlerCalls: /* @__PURE__ */ new Map(),
		externalMcpToolUseIds: /* @__PURE__ */ new Set(),
		structuredOutputToolUseIds: /* @__PURE__ */ new Set(),
		observedTerminalError: void 0,
		hostInputWaitingToolUseIds: /* @__PURE__ */ new Set(),
		earlyFinishStepToolUseIds: /* @__PURE__ */ new Set(),
		emittedToolCallIds: /* @__PURE__ */ new Set(),
		modelResponseStreaming: false
	};
}
const UNRECOVERABLE_API_RETRY_STATUSES = /* @__PURE__ */ new Set([
	401,
	403,
	404
]);
const RAW_TASK_MESSAGE_SUBTYPES = /* @__PURE__ */ new Set([
	"background_tasks_changed",
	"task_started",
	"task_progress",
	"task_updated",
	"task_notification"
]);
function isExternalMcpTool(nativeName) {
	return nativeName.startsWith("mcp__") && !nativeName.startsWith("mcp__harness-tools__");
}
function createEmitStreamEvent({ state, emit, emitWarning, emitTerminalError, onCompactionBoundary, toCommonName, toHostToolName = resolveHostToolName }) {
	let streamStarted = false;
	return (msg) => {
		const type = msg.type;
		if (!streamStarted && type !== "command_lifecycle") {
			const initModel = type === "system" && msg.subtype === "init" && typeof msg.model === "string" ? msg.model : void 0;
			emit({
				type: "stream-start",
				...initModel ? { modelId: initModel } : {}
			});
			streamStarted = true;
		}
		if (type === "system" && (msg.subtype === "init" || msg.subtype === "status")) {
			emit({
				type: "raw",
				rawValue: {
					type,
					subtype: msg.subtype,
					...msg.subtype === "init" && typeof msg.session_id === "string" && msg.session_id.length > 0 ? { sessionId: msg.session_id } : {},
					...msg.permissionMode != null ? { permissionMode: msg.permissionMode } : {}
				}
			});
			return;
		}
		if (type === "system" && msg.subtype === "api_retry") {
			if (typeof msg.error_status === "number" && UNRECOVERABLE_API_RETRY_STATUSES.has(msg.error_status)) {
				emitTerminalError(`HTTP ${msg.error_status}: ${msg.error ?? "provider request failed"}`);
				return;
			}
			emitWarning({ message: formatApiRetryWarning(msg) });
			return;
		}
		if (typeof msg.error === "string" && msg.error.trim()) state.observedTerminalError = msg.error.trim();
		if (type === "auth_status" && typeof msg.error === "string" && msg.error.trim()) {
			emitTerminalError(msg.error);
			return;
		}
		if (type === "system" && msg.subtype === "task_updated" && msg.patch?.status === "failed" && typeof msg.patch.error === "string") {
			emitTerminalError(msg.patch.error);
			return;
		}
		if (type === "system" && msg.subtype === "compact_boundary") {
			const meta = msg.compact_metadata;
			if (meta) onCompactionBoundary({
				trigger: meta.trigger,
				...typeof meta.pre_tokens === "number" ? { tokensBefore: meta.pre_tokens } : {},
				...typeof meta.post_tokens === "number" ? { tokensAfter: meta.post_tokens } : {}
			});
			return;
		}
		if (type === "tool_progress" || type === "rate_limit_event" || type === "system" && msg.subtype != null && RAW_TASK_MESSAGE_SUBTYPES.has(msg.subtype)) {
			emit({
				type: "raw",
				rawValue: msg
			});
			return;
		}
		if (msg.parent_tool_use_id != null) {
			emit({
				type: "raw",
				rawValue: msg
			});
			const content = msg.message?.content;
			if (type === "user" && Array.isArray(content)) {
				for (const block of content) if (block.type === "tool_result" && typeof block.tool_use_id === "string") state.mcpHandlerCalls.delete(block.tool_use_id);
			}
			return;
		}
		if (type === "stream_event") {
			handleStreamEvent({
				event: msg.event,
				message: msg,
				state,
				send: emit,
				toCommonName,
				toHostToolName
			});
			return;
		}
		const messageContent = msg.message?.content;
		if (type === "assistant" && Array.isArray(messageContent)) {
			const usage = toUsageRecord(msg.message?.usage);
			const toolUseIds = [];
			let opensStep = false;
			for (const block of messageContent) if (block.type === "tool_use" && typeof block.id === "string" && typeof block.name === "string") {
				toolUseIds.push(block.id);
				if (block.name === "StructuredOutput") {
					state.structuredOutputToolUseIds.add(block.id);
					continue;
				}
				const hostToolName = toHostToolName(block.name);
				if (hostToolName !== void 0) {
					state.pendingStepToolUseIds.add(block.id);
					state.mcpToolCalls.set(block.id, {
						toolName: hostToolName,
						input: block.input ?? {}
					});
					opensStep = true;
					const handlerCallId = findMcpHandlerCallId({
						state,
						toolCallId: block.id,
						toolCall: state.mcpToolCalls.get(block.id)
					});
					if (handlerCallId != null) {
						state.mcpHandlerCalls.get(handlerCallId).toolUseId = block.id;
						state.emittedToolCallIds.add(block.id);
						continue;
					}
					state.hostInputWaitingToolUseIds.add(block.id);
					if (!state.emittedToolCallIds.has(block.id)) {
						state.emittedToolCallIds.add(block.id);
						emit({
							type: "tool-call",
							toolCallId: block.id,
							toolName: hostToolName,
							input: JSON.stringify(block.input ?? {}),
							providerExecuted: false
						});
					}
					continue;
				}
				state.nativeToolCallNames.set(block.id, block.name);
				if (block.name === "AskUserQuestion") {
					state.pendingStepToolUseIds.add(block.id);
					opensStep = true;
					continue;
				}
				const dynamic = isExternalMcpTool(block.name);
				if (dynamic) state.externalMcpToolUseIds.add(block.id);
				state.pendingStepToolUseIds.add(block.id);
				opensStep = true;
				if (state.emittedToolCallIds.has(block.id)) continue;
				state.emittedToolCallIds.add(block.id);
				emit({
					type: "tool-call",
					toolCallId: block.id,
					toolName: toCommonName(block.name),
					nativeName: block.name,
					input: JSON.stringify(block.input ?? {}),
					providerExecuted: true,
					...dynamic ? { dynamic: true } : {}
				});
			}
			if (opensStep || toolUseIds.length === 0) {
				state.stepOpen = true;
				if (usage) {
					state.pendingStepAssistantUsage = usage;
					updatePendingStepUsage(state);
				}
				if (state.hostInputWaitingToolUseIds.size > 0) closeStepIfReady({
					state,
					emit
				});
			}
			return;
		}
		if (type === "user" && Array.isArray(messageContent)) {
			const toolUseResult = messageContent.filter((block) => block.type === "tool_result").length === 1 ? msg.tool_use_result : void 0;
			for (const block of messageContent) if (block.type === "tool_result" && typeof block.tool_use_id === "string") {
				if (state.structuredOutputToolUseIds.delete(block.tool_use_id)) continue;
				const mcpToolCall = state.mcpToolCalls.get(block.tool_use_id);
				if (mcpToolCall != null) {
					const handlerReportedCall = takeMcpHandlerCall({
						state,
						toolCallId: block.tool_use_id,
						toolCall: mcpToolCall
					});
					state.mcpToolCalls.delete(block.tool_use_id);
					state.pendingStepToolUseIds.delete(block.tool_use_id);
					state.hostInputWaitingToolUseIds.delete(block.tool_use_id);
					if (handlerReportedCall) continue;
					const isError = !!block.is_error;
					const result = toolUseResult !== void 0 ? toolUseResult : resolveToolResult({
						toolName: mcpToolCall.toolName,
						dynamic: false,
						isError,
						rawContent: block.content
					});
					if (!state.emittedToolCallIds.has(block.tool_use_id)) {
						state.emittedToolCallIds.add(block.tool_use_id);
						emit({
							type: "tool-call",
							toolCallId: block.tool_use_id,
							toolName: mcpToolCall.toolName,
							input: JSON.stringify(mcpToolCall.input),
							providerExecuted: true
						});
					}
					emit({
						type: "tool-result",
						toolCallId: block.tool_use_id,
						toolName: mcpToolCall.toolName,
						result,
						isError
					});
					continue;
				}
				state.approvalRequestedToolUseIds.delete(block.tool_use_id);
				const nativeName = state.nativeToolCallNames.get(block.tool_use_id) ?? "unknown";
				state.nativeToolCallNames.delete(block.tool_use_id);
				const toolName = toCommonName(nativeName);
				const dynamic = state.externalMcpToolUseIds.delete(block.tool_use_id);
				const isError = !!block.is_error;
				const result = toolUseResult !== void 0 ? toolUseResult : resolveToolResult({
					toolName,
					dynamic,
					isError,
					rawContent: block.content
				});
				emit({
					type: "tool-result",
					toolCallId: block.tool_use_id,
					toolName,
					result,
					isError,
					...dynamic ? { dynamic: true } : {}
				});
				state.pendingStepToolUseIds.delete(block.tool_use_id);
			}
			closeStepIfReady({
				state,
				emit
			});
		}
	};
}
function takeMcpHandlerCall({ state, toolCallId, toolCall }) {
	const handlerCallId = findMcpHandlerCallId({
		state,
		toolCallId,
		toolCall
	});
	if (handlerCallId != null) return state.mcpHandlerCalls.delete(handlerCallId);
	const matchingHandlerCallIds = Array.from(state.mcpHandlerCalls).filter(([, handlerCall]) => handlerCall.toolName === toolCall.toolName).map(([handlerCallId]) => handlerCallId);
	const matchingToolCallCount = Array.from(state.mcpToolCalls.values()).filter((pendingCall) => pendingCall.toolName === toolCall.toolName).length;
	if (matchingHandlerCallIds.length > 0 && matchingHandlerCallIds.length === matchingToolCallCount) return state.mcpHandlerCalls.delete(matchingHandlerCallIds[0]);
	return false;
}
function findMcpHandlerCallId({ state, toolCallId, toolCall }) {
	if (state.mcpHandlerCalls.has(toolCallId)) return toolCallId;
	for (const [handlerCallId, handlerCall] of state.mcpHandlerCalls) {
		if (handlerCall.toolUseId != null && handlerCall.toolUseId !== toolCallId || handlerCallId !== toolCallId && state.mcpToolCalls.has(handlerCallId)) continue;
		if (handlerCall.toolName === toolCall.toolName && isDeepStrictEqual(handlerCall.input, toolCall.input)) return handlerCallId;
	}
}
function markWaitingOnHostInput({ state, emit, toolUseId }) {
	state.stepOpen = true;
	state.pendingStepToolUseIds.add(toolUseId);
	state.hostInputWaitingToolUseIds.add(toolUseId);
	closeStepIfReady({
		state,
		emit
	});
}
function clearWaitingOnHostInput({ state, toolUseId }) {
	state.hostInputWaitingToolUseIds.delete(toolUseId);
}
function resolveMcpHandlerToolUseId({ state, metadataToolUseId, toolName, input }) {
	if (metadataToolUseId != null) return metadataToolUseId;
	for (const [toolUseId, toolCall] of state.mcpToolCalls) if (!state.mcpHandlerCalls.has(toolUseId) && toolCall.toolName === toolName && isDeepStrictEqual(toolCall.input, input)) return toolUseId;
}
function emitFinishStep({ state, emit, usage }) {
	emit({
		type: "finish-step",
		finishReason: {
			unified: "stop",
			raw: "stop"
		},
		usage: usage ?? defaultUsage()
	});
	state.stepUsage = usage ?? state.stepUsage;
	state.pendingStepAssistantUsage = void 0;
	state.pendingStepDeltaUsage = void 0;
	state.pendingStepUsage = void 0;
	state.pendingStepToolUseIds = /* @__PURE__ */ new Set();
	state.earlyFinishStepToolUseIds = /* @__PURE__ */ new Set();
	state.stepOpen = false;
}
function closeStepIfReady({ state, emit }) {
	if (!state.stepOpen || state.responseOpen || state.partialBlocks.size > 0) return;
	if (state.pendingStepToolUseIds.size === 0) {
		emitFinishStep({
			state,
			emit,
			usage: state.pendingStepUsage
		});
		return;
	}
	emitEarlyFinishStepIfReady({
		state,
		emit
	});
}
function emitEarlyFinishStepIfReady({ state, emit }) {
	if (!state.stepOpen || state.partialBlocks.size > 0 || state.modelResponseStreaming || state.pendingStepToolUseIds.size === 0) return;
	const uncovered = [...state.hostInputWaitingToolUseIds].filter((toolUseId) => state.pendingStepToolUseIds.has(toolUseId) && !state.earlyFinishStepToolUseIds.has(toolUseId));
	if (uncovered.length === 0) return;
	for (const toolUseId of uncovered) state.earlyFinishStepToolUseIds.add(toolUseId);
	emit({
		type: "finish-step",
		finishReason: {
			unified: "tool-calls",
			raw: "host-input"
		},
		usage: defaultUsage(),
		harnessMetadata: { "claude-code": { inferredStep: true } }
	});
}
function formatApiRetryWarning(msg) {
	const details = [];
	if (typeof msg.attempt === "number") {
		const maxRetries = typeof msg.max_retries === "number" ? `/${msg.max_retries}` : "";
		details.push(`attempt ${msg.attempt}${maxRetries}`);
	}
	if (typeof msg.error_status === "number") details.push(`HTTP ${msg.error_status}`);
	if (typeof msg.retry_delay_ms === "number") details.push(`retrying in ${msg.retry_delay_ms}ms`);
	if (msg.error) details.push(msg.error);
	return details.length > 0 ? `Claude Code API retry: ${details.join("; ")}` : "Claude Code API retry";
}
function handleStreamEvent({ event, message, state, send, toCommonName, toHostToolName }) {
	if (!event) return;
	if (event.type === "message_start") {
		state.modelResponseStreaming = true;
		state.pendingResponseUsage = toUsageRecord(event.message?.usage);
		state.responseOpen = true;
		return;
	}
	if (event.type === "message_delta") {
		const usage = toUsageRecord(event.usage);
		if (usage) {
			state.pendingResponseUsage = mergeNonNullUsage(state.pendingResponseUsage, usage);
			state.pendingStepDeltaUsage = mergeNonNullUsage(state.pendingStepDeltaUsage, usage);
			updatePendingStepUsage(state);
		}
		return;
	}
	if (event.type === "message_stop") {
		send({
			type: "raw",
			rawValue: {
				...message,
				usage: state.pendingResponseUsage ?? {}
			}
		});
		state.pendingResponseUsage = void 0;
		state.modelResponseStreaming = false;
		state.responseOpen = false;
		closeStepIfReady({
			state,
			emit: send
		});
		return;
	}
	if (typeof event.index !== "number") return;
	const index = event.index;
	const partialBlocks = state.partialBlocks;
	if (event.type === "content_block_start") {
		const blockType = event.content_block?.type;
		if (blockType === "text") {
			const id = randomUUID();
			partialBlocks.set(index, {
				id,
				kind: "text"
			});
			send({
				type: "text-start",
				id
			});
		} else if (blockType === "thinking") {
			const id = randomUUID();
			partialBlocks.set(index, {
				id,
				kind: "thinking"
			});
			send({
				type: "reasoning-start",
				id
			});
		} else if (blockType === "tool_use" && typeof event.content_block?.id === "string" && typeof event.content_block.name === "string") {
			const id = event.content_block.id;
			const nativeName = event.content_block.name;
			if (nativeName === "StructuredOutput") return;
			if (nativeName === "AskUserQuestion") return;
			const hostToolName = toHostToolName(nativeName);
			const dynamic = isExternalMcpTool(nativeName);
			partialBlocks.set(index, {
				id,
				kind: "tool-input"
			});
			send({
				type: "tool-input-start",
				id,
				toolName: hostToolName ?? toCommonName(nativeName),
				providerExecuted: hostToolName === void 0,
				...dynamic ? { dynamic: true } : {}
			});
		}
		return;
	}
	if (event.type === "content_block_delta") {
		const block = partialBlocks.get(index);
		if (!block) return;
		if (block.kind === "text" && event.delta?.type === "text_delta" && typeof event.delta.text === "string") send({
			type: "text-delta",
			id: block.id,
			delta: event.delta.text
		});
		else if (block.kind === "thinking" && event.delta?.type === "thinking_delta" && typeof event.delta.thinking === "string") send({
			type: "reasoning-delta",
			id: block.id,
			delta: event.delta.thinking
		});
		else if (block.kind === "tool-input" && event.delta?.type === "input_json_delta" && typeof event.delta.partial_json === "string") send({
			type: "tool-input-delta",
			id: block.id,
			delta: event.delta.partial_json
		});
		return;
	}
	if (event.type === "content_block_stop") {
		const block = partialBlocks.get(index);
		if (!block) return;
		partialBlocks.delete(index);
		if (block.kind === "text") send({
			type: "text-end",
			id: block.id
		});
		else if (block.kind === "thinking") send({
			type: "reasoning-end",
			id: block.id
		});
		else send({
			type: "tool-input-end",
			id: block.id
		});
	}
}
function toUsageRecord(usage) {
	return usage != null && typeof usage === "object" ? usage : void 0;
}
function mergeNonNullUsage(current, update) {
	const merged = { ...current };
	for (const [key, value] of Object.entries(update)) if (value != null) merged[key] = value;
	return merged;
}
function updatePendingStepUsage(state) {
	const assistantUsage = state.pendingStepAssistantUsage;
	const deltaUsage = state.pendingStepDeltaUsage;
	state.pendingStepUsage = mapUsage(assistantUsage || deltaUsage ? {
		...assistantUsage,
		...deltaUsage
	} : void 0);
}
function isTextEntry(entry) {
	return entry != null && typeof entry === "object" && "text" in entry;
}
function stringifyContent(content) {
	if (typeof content === "string") return content;
	if (Array.isArray(content)) return content.map((entry) => isTextEntry(entry) ? String(entry.text ?? "") : JSON.stringify(entry)).join("");
	return JSON.stringify(content);
}
function hasNonTextContent(content) {
	return Array.isArray(content) && content.some((entry) => !isTextEntry(entry));
}
function resolveToolResult({ toolName, dynamic, isError, rawContent }) {
	if (toolName === "bash") return {
		exitCode: isError ? 1 : 0,
		stdout: stringifyContent(rawContent)
	};
	if (hasNonTextContent(rawContent)) return rawContent;
	const content = stringifyContent(rawContent);
	return dynamic ? parseMcpToolResult(content) : content;
}
function parseMcpToolResult(content) {
	try {
		const parsed = JSON.parse(content);
		return parsed !== null && typeof parsed === "object" ? parsed : content;
	} catch {
		return content;
	}
}
function mapUsage(usage) {
	if (!usage || typeof usage !== "object") return void 0;
	const u = usage;
	return {
		inputTokens: {
			total: (u.input_tokens ?? 0) + (u.cache_creation_input_tokens ?? 0) + (u.cache_read_input_tokens ?? 0),
			noCache: u.input_tokens ?? 0,
			cacheRead: u.cache_read_input_tokens ?? 0,
			cacheWrite: u.cache_creation_input_tokens ?? 0
		},
		outputTokens: {
			total: u.output_tokens ?? 0,
			text: u.output_tokens ?? 0
		}
	};
}
function defaultUsage() {
	return {
		inputTokens: {
			total: 0,
			noCache: 0,
			cacheRead: 0,
			cacheWrite: 0
		},
		outputTokens: {
			total: 0,
			text: 0
		}
	};
}
//#endregion
//#region src/bridge/json-schema-to-zod.ts
function jsonSchemaToZodObject(input) {
	const schema = isJsonSchemaObject(input) ? input : {};
	return withJsonSchemaMetadata(toZodObject(schema), schema);
}
function toZodObject(schema) {
	const object = z.object(toZodShape(schema));
	if (schema.additionalProperties === false) return object.strict();
	return object.catchall(isJsonSchemaObject(schema.additionalProperties) ? toZodType(schema.additionalProperties) : z.unknown());
}
function toZodShape(schema) {
	if (!schema?.properties) return {};
	const required = new Set(schema.required);
	const shape = {};
	for (const [key, propSchema] of Object.entries(schema.properties)) {
		const propType = toZodType(propSchema);
		let propertyType = required.has(key) ? propType : propType.optional();
		if (propSchema.description) propertyType = propertyType.describe(propSchema.description);
		shape[key] = propertyType;
	}
	return shape;
}
function toZodType(schema) {
	if (!schema) return z.any();
	let zType = zodForConst(schema) ?? zodForEnum(schema) ?? zodForUnion(schema) ?? zodForType(schema);
	if (isNullable(schema)) zType = zType.nullable();
	if (schema.description) zType = zType.describe(schema.description);
	return withJsonSchemaMetadata(zType, schema);
}
function withJsonSchemaMetadata(zType, schema) {
	const metadata = {};
	for (const key of [
		"minimum",
		"maximum",
		"exclusiveMinimum",
		"exclusiveMaximum",
		"minLength",
		"maxLength",
		"minItems",
		"maxItems",
		"default"
	]) if (schema[key] !== void 0) metadata[key] = schema[key];
	return zType.meta(metadata);
}
function zodForType(schema) {
	const types = getNonNullTypes(schema);
	if (types.length > 1) return z.any();
	if (Array.isArray(schema.type) && types.length === 0) return z.null();
	switch (types[0] ?? (schema.properties ? "object" : void 0)) {
		case "string": return z.string();
		case "number": return z.number();
		case "integer": return z.number().int();
		case "boolean": return z.boolean();
		case "array": return z.array(Array.isArray(schema.items) ? z.any() : toZodType(schema.items));
		case "object": return toZodObject(schema);
		case "null": return z.null();
		default: return z.any();
	}
}
function zodForConst(schema) {
	if (!("const" in schema)) return void 0;
	return isJsonLiteral(schema.const) ? z.literal(schema.const) : z.any();
}
function zodForEnum(schema) {
	if (!Array.isArray(schema.enum)) return void 0;
	if (!schema.enum.every(isJsonLiteral)) return z.any();
	return zodForLiterals(schema.enum);
}
function zodForUnion(schema) {
	const unionSchemas = schema.anyOf ?? schema.oneOf;
	if (!unionSchemas || unionSchemas.length < 2) return void 0;
	const options = unionSchemas.map((item) => toZodType(item));
	return z.union(options);
}
function zodForLiterals(values) {
	if (values.length === 0) return z.any();
	if (values.length === 1) return z.literal(values[0]);
	const literals = values.map((value) => z.literal(value));
	return z.union(literals);
}
function getNonNullTypes(schema) {
	return Array.isArray(schema.type) ? schema.type.filter((type) => type !== "null") : [schema.type].filter(Boolean);
}
function isNullable(schema) {
	return schema.nullable === true || Array.isArray(schema.type) && schema.type.includes("null");
}
function isJsonSchemaObject(input) {
	return input != null && typeof input === "object" && !Array.isArray(input);
}
function isJsonLiteral(value) {
	return value === null || typeof value === "string" || typeof value === "boolean" || typeof value === "number" && Number.isFinite(value);
}
//#endregion
//#region src/bridge/permission-paths.ts
async function areFileToolPathsTrusted(options) {
	if (options.paths.length === 0) return false;
	try {
		const roots = [await realpath(options.workDir)];
		const trustedRoots = [...(options.additionalDirectories ?? []).filter((root) => path.posix.isAbsolute(root)), ...options.access === "read" ? options.readableSkillRoots : []];
		for (const root of trustedRoots) try {
			roots.push(await realpath(root));
		} catch {
			continue;
		}
		for (const filePath of options.paths) {
			if (typeof filePath !== "string" || filePath.length === 0 || filePath !== filePath.trim() || filePath === "~" || filePath.startsWith("~/")) return false;
			if (!path.posix.isAbsolute(filePath) && !path.posix.isAbsolute(options.cwd)) return false;
			const absolutePath = path.posix.isAbsolute(filePath) ? filePath : `${options.cwd}/${filePath}`;
			for (const candidatePath of [absolutePath, path.posix.normalize(absolutePath)]) {
				const candidate = await resolvePermissionPath({ filePath: candidatePath });
				if (!roots.some((root) => {
					const relative = path.posix.relative(root, candidate);
					return relative === "" || relative !== ".." && !relative.startsWith("../") && !path.posix.isAbsolute(relative);
				})) return false;
			}
		}
		return true;
	} catch {
		return false;
	}
}
async function resolvePermissionPath(options) {
	let existingPath = options.filePath;
	const missing = [];
	for (;;) {
		let exists = true;
		try {
			await lstat(existingPath);
		} catch (error) {
			if (error == null || typeof error !== "object" || !("code" in error) || error.code !== "ENOENT") throw error;
			exists = false;
		}
		if (exists) return path.posix.join(await realpath(existingPath), ...missing);
		const parent = path.posix.dirname(existingPath);
		const segment = path.posix.basename(existingPath);
		if (parent === existingPath || segment === "." || segment === "..") throw new Error("Unable to resolve permission path.");
		missing.unshift(segment);
		existingPath = parent;
	}
}
//#endregion
//#region src/bridge/tool-filtering.ts
const PUBLIC_TO_NATIVE = {
	read: "Read",
	write: "Write",
	edit: "Edit",
	bash: "Bash",
	glob: "Glob",
	grep: "Grep",
	webSearch: "WebSearch",
	WebFetch: "WebFetch",
	NotebookEdit: "NotebookEdit",
	TodoWrite: "TodoWrite",
	Agent: "Agent",
	TaskCreate: "TaskCreate",
	TaskGet: "TaskGet",
	TaskUpdate: "TaskUpdate",
	TaskList: "TaskList",
	TaskStop: "TaskStop",
	TaskOutput: "TaskOutput",
	Monitor: "Monitor",
	ListMcpResources: "ListMcpResources",
	ReadMcpResource: "ReadMcpResource",
	ExitPlanMode: "ExitPlanMode",
	EnterWorktree: "EnterWorktree",
	ExitWorktree: "ExitWorktree",
	askUserQuestions: "AskUserQuestion",
	Skill: "Skill",
	ToolSearch: "ToolSearch"
};
const PUBLIC_TOOL_NAMES = Object.keys(PUBLIC_TO_NATIVE);
function toNativeName(toolName) {
	return PUBLIC_TO_NATIVE[toolName] ?? toolName;
}
function resolveNativeTools(toolFiltering) {
	if (toolFiltering == null || toolFiltering.mode === "deny") return void 0;
	return toolFiltering.toolNames.map((name) => toNativeName(name));
}
function resolveInactiveNativeTools(toolFiltering) {
	if (toolFiltering == null) return [];
	return (toolFiltering.mode === "allow" ? PUBLIC_TOOL_NAMES.filter((name) => !toolFiltering.toolNames.includes(name)) : toolFiltering.toolNames).map((name) => toNativeName(name));
}
//#endregion
//#region src/bridge/question-tool.ts
function claudeCodeQuestionKey(nativeInput) {
	return JSON.stringify(nativeInput.questions);
}
function toHarnessQuestionsInput(nativeInput) {
	return {
		allowPartialAnswers: true,
		questions: nativeInput.questions.map((question, questionIndex) => ({
			id: `question-${questionIndex + 1}`,
			question: question.question,
			header: question.header,
			options: question.options.map((option, optionIndex) => ({
				id: `option-${optionIndex + 1}`,
				label: option.label,
				description: option.description,
				...option.preview !== void 0 ? { preview: option.preview } : {}
			})),
			allowMultiple: question.multiSelect,
			allowFreeForm: true
		}))
	};
}
function toClaudeCodeQuestionResult(input) {
	const output = input.output;
	if (output.action === "declined" || output.action === "cancelled") return {
		behavior: "deny",
		message: `The user ${output.action} the questions.`
	};
	const canonicalInput = toHarnessQuestionsInput(input.nativeInput);
	const annotations = /* @__PURE__ */ new Map();
	const answers = Object.fromEntries(canonicalInput.questions.flatMap((question, questionIndex) => {
		const answer = output.answers[question.id];
		if (answer == null) return [];
		const nativeQuestion = input.nativeInput.questions[questionIndex];
		const selectedAnswer = toClaudeCodeAnswer({
			nativeQuestion,
			optionIds: answer.optionIds
		});
		if (selectedAnswer !== "" && answer.freeform !== void 0) annotations.set(nativeQuestion.question, {
			...input.nativeInput.annotations?.[nativeQuestion.question],
			notes: answer.freeform
		});
		return [[nativeQuestion.question, selectedAnswer === "" ? answer.freeform ?? "" : selectedAnswer]];
	}));
	return {
		behavior: "allow",
		updatedInput: {
			...input.nativeInput,
			answers,
			...annotations.size > 0 ? { annotations: {
				...input.nativeInput.annotations,
				...Object.fromEntries(annotations)
			} } : {}
		}
	};
}
function toClaudeCodeAnswer(input) {
	const labels = input.optionIds.flatMap((optionId) => {
		const index = positionalIdIndex({
			id: optionId,
			prefix: "option-"
		});
		const option = index == null ? void 0 : input.nativeQuestion.options[index];
		return option == null ? [] : [option.label];
	});
	return input.nativeQuestion.multiSelect ? labels.join(", ") : labels[0] ?? "";
}
function positionalIdIndex(input) {
	if (!input.id.startsWith(input.prefix)) return void 0;
	const oneBasedIndex = Number(input.id.slice(input.prefix.length));
	return Number.isInteger(oneBasedIndex) && oneBasedIndex > 0 ? oneBasedIndex - 1 : void 0;
}
//#endregion
//#region src/bridge/index.ts
const NATIVE_TO_COMMON = {
	Read: "read",
	Write: "write",
	Edit: "edit",
	Bash: "bash",
	Glob: "glob",
	Grep: "grep",
	WebSearch: "webSearch",
	AskUserQuestion: "askUserQuestions"
};
const CLAUDE_CODE_WRITE_PROTECTED_PATHS = [
	".agents/skills",
	".claude",
	".mcp.json"
];
const NATIVE_TOOL_KINDS = {
	Read: "readonly",
	Glob: "readonly",
	Grep: "readonly",
	WebSearch: "readonly",
	WebFetch: "readonly",
	TaskGet: "readonly",
	TaskList: "readonly",
	TaskOutput: "readonly",
	ListAgents: "readonly",
	ListMcpResources: "readonly",
	ReadMcpResource: "readonly",
	Write: "edit",
	Edit: "edit",
	NotebookEdit: "edit",
	TodoWrite: "edit",
	TaskCreate: "edit",
	TaskUpdate: "edit",
	TaskStop: "edit",
	EnterWorktree: "edit",
	ExitWorktree: "edit",
	ExitPlanMode: "edit",
	Skill: "readonly",
	AskUserQuestion: "readonly",
	ToolSearch: "readonly",
	Bash: "bash",
	Monitor: "bash"
};
function toCommonName(nativeName) {
	return NATIVE_TO_COMMON[nativeName] ?? nativeName;
}
const args = parseArgs(argv.slice(2));
const workdir = args.workdir;
const bridgeStateDir = args.bridgeStateDir;
if (!workdir) emitFatal("Missing --workdir argument.");
if (!bridgeStateDir) emitFatal("Missing --bridge-state-dir argument.");
const claudeSdk = claudeAgentSdk;
const mcpModule = mcpServerModule;
/**
* The Claude session id most recently reported by the SDK, captured from the
* message stream. Every turn in this bridge process may fork a new id (the
* SDK's `continue`/`resume` create a new session linked to the previous one),
* so the latest observation is the one a later resume must name.
*/
let lastClaudeSessionId;
await runBridge({
	bridgeType: "claude-code",
	bridgeStateDir,
	...args.hostDisconnectTimeoutMs !== void 0 ? { hostDisconnectTimeoutMs: args.hostDisconnectTimeoutMs } : {},
	onStart: async (start, turn) => {
		const emit = (event) => {
			if (turn.abortSignal.aborted) return;
			turn.emit({
				...event,
				...start.startId == null ? {} : { startId: start.startId }
			});
		};
		const emitError = ({ error, message }) => {
			if (turn.abortSignal.aborted) return;
			console.error(`[harness:claude-code:error] ${message ?? "bridge error"}:`, error);
			emit({
				type: "error",
				error: error instanceof Error ? {
					name: error.name,
					message: error.message,
					stack: error.stack
				} : error
			});
		};
		try {
			await runTurn(start, {
				...turn,
				emit,
				emitError
			});
		} catch (error) {
			emitError({
				error,
				message: "claude-code turn failed"
			});
		}
	},
	onStop: () => lastClaudeSessionId == null ? {} : { claudeSessionId: lastClaudeSessionId }
});
function createPermissionOptions(input) {
	const permissionMode = input.start.permissionMode ?? "allow-all";
	const autoMode = input.start.autoMode === true && permissionMode !== "allow-all";
	const inactiveNativeTools = new Set(input.inactiveNativeTools);
	const permissionSettings = createPermissionSettings({
		permissionMode,
		autoMode,
		inactiveNativeTools
	});
	const baseOptions = {
		permissionMode: permissionMode === "allow-all" ? "bypassPermissions" : autoMode ? "auto" : permissionMode === "allow-edits" ? "acceptEdits" : "default",
		...autoMode ? { allowedTools: ["mcp__harness-tools__*"] } : {},
		allowDangerouslySkipPermissions: permissionMode === "allow-all",
		...permissionSettings ? { settings: permissionSettings } : {}
	};
	if (permissionMode === "allow-all") return {
		...baseOptions,
		permissionPromptToolName: "stdio"
	};
	return {
		...baseOptions,
		canUseTool: async (toolName, toolInput, options) => {
			if (input.toHostToolName(toolName) !== void 0 || !autoMode && !await needsHostApproval({
				toolName,
				toHostToolName: input.toHostToolName,
				toolInput,
				permissionMode,
				inactiveNativeTools,
				cwd: input.toolCwds.get(options.toolUseID) ?? "",
				readableSkillRoots: input.start.readableSkillRoots ?? [],
				additionalDirectories: input.start.additionalDirectories ?? [],
				blockedPath: options.blockedPath
			})) return {
				behavior: "allow",
				updatedInput: toolInput
			};
			const approvalId = options.toolUseID;
			if (input.approvalDecisions.get(approvalId)?.approved === true) {
				input.approvalDecisions.delete(approvalId);
				return {
					behavior: "allow",
					updatedInput: toolInput,
					toolUseID: approvalId
				};
			}
			input.approvalRequestedToolUseIds.add(approvalId);
			input.nativeToolCallNames.set(approvalId, toolName);
			if (!input.emittedToolCallIds.has(approvalId)) {
				input.emittedToolCallIds.add(approvalId);
				input.emit({
					type: "tool-call",
					toolCallId: approvalId,
					toolName: toCommonName(toolName),
					nativeName: toolName,
					input: JSON.stringify(toolInput ?? {}),
					providerExecuted: true,
					...isExternalMcpTool(toolName) ? { dynamic: true } : {}
				});
			}
			const decisionPromise = input.turn.requestToolApproval(approvalId);
			input.emit({
				type: "tool-approval-request",
				approvalId,
				toolCallId: approvalId
			});
			input.markWaitingOnHostInput(approvalId);
			const decision = await decisionPromise.finally(() => input.clearWaitingOnHostInput(approvalId));
			return decision.approved ? {
				behavior: "allow",
				updatedInput: toolInput,
				toolUseID: approvalId
			} : {
				behavior: "deny",
				message: decision.reason ?? "Denied",
				toolUseID: approvalId
			};
		}
	};
}
function createQuestionPreToolUseHook(input) {
	return async (hookInput, toolUseID) => {
		if (hookInput.hook_event_name !== "PreToolUse" || hookInput.tool_name !== "AskUserQuestion") return {};
		const nativeInput = hookInput.tool_input;
		const canonicalInput = toHarnessQuestionsInput(nativeInput);
		const toolCallId = toolUseID ?? hookInput.tool_use_id;
		input.nativeToolCallNames.set(toolCallId, hookInput.tool_name);
		input.emit({
			type: "tool-call",
			toolCallId,
			toolName: "askUserQuestions",
			nativeName: hookInput.tool_name,
			input: JSON.stringify(canonicalInput),
			providerExecuted: false,
			providerMetadata: { "claude-code": { nativeRequest: nativeInput } }
		});
		const questionKey = claudeCodeQuestionKey(nativeInput);
		input.markWaitingOnHostInput(toolCallId);
		const nativeResult = toClaudeCodeQuestionResult({
			nativeInput,
			output: (await input.turn.requestToolResult({
				toolCallId,
				matches: (candidate) => {
					const nativeRequest = candidate.toolResult?.providerOptions?.["claude-code"]?.nativeRequest;
					return nativeRequest != null && claudeCodeQuestionKey(nativeRequest) === questionKey;
				}
			}).finally(() => input.clearWaitingOnHostInput(toolCallId))).output
		});
		return { hookSpecificOutput: {
			hookEventName: "PreToolUse",
			...nativeResult.behavior === "allow" ? {
				permissionDecision: "allow",
				updatedInput: { ...nativeResult.updatedInput }
			} : {
				permissionDecision: "deny",
				permissionDecisionReason: nativeResult.message
			}
		} };
	};
}
function createPermissionSettings(input) {
	const askRules = /* @__PURE__ */ new Set();
	for (const [nativeName, kind] of Object.entries(NATIVE_TOOL_KINDS)) if (input.inactiveNativeTools.has(nativeName) || !input.autoMode && (input.permissionMode === "allow-reads" ? kind === "edit" || kind === "bash" : input.permissionMode === "allow-edits" ? kind === "bash" : false)) askRules.add(`${nativeName}(*)`);
	if (askRules.size === 0) return void 0;
	return {
		permissions: { ask: [...askRules] },
		sandbox: { autoAllowBashIfSandboxed: false }
	};
}
/**
* Claude Code picks a model's output limit, system prompt and default effort
* from its own reading of the model id, and misreads AI Gateway ids with a
* dotted version such as `anthropic/claude-opus-5.5`. `modelOverrides` maps
* the id Claude Code expects (`claude-opus-5-5`) to the gateway id, which
* stays the id sent to the gateway.
*/
function toGatewayModelOverride(model) {
	if (!model?.startsWith("anthropic/")) return void 0;
	const id = model.slice(10).replace(/\[[^\]]*\]$/, "");
	return id.includes(".") ? { [id.replace(/\./g, "-")]: model } : void 0;
}
/**
* The `ANTHROPIC_DEFAULT_*_MODEL` variables point Claude Code's model aliases
* at other ids and `CLAUDE_CODE_SUBAGENT_MODEL` sets the model of subagents,
* which it misreads the same way. `model` comes last so that its entry wins a
* key it shares with one of them.
*/
function createGatewayModelOverrides(model, env) {
	const overrides = {
		...toGatewayModelOverride(env.ANTHROPIC_DEFAULT_OPUS_MODEL),
		...toGatewayModelOverride(env.ANTHROPIC_DEFAULT_SONNET_MODEL),
		...toGatewayModelOverride(env.ANTHROPIC_DEFAULT_HAIKU_MODEL),
		...toGatewayModelOverride(env.CLAUDE_CODE_SUBAGENT_MODEL),
		...toGatewayModelOverride(model)
	};
	return Object.keys(overrides).length > 0 ? overrides : void 0;
}
async function needsHostApproval(input) {
	if (input.toHostToolName(input.toolName) !== void 0) return false;
	if (input.inactiveNativeTools.has(input.toolName) || nativeToolRequiresApproval({
		nativeName: input.toolName,
		permissionMode: input.permissionMode
	})) return true;
	const args = input.toolInput != null && typeof input.toolInput === "object" ? input.toolInput : {};
	let paths;
	let access;
	if (input.toolName === "Glob" && (typeof args.pattern !== "string" || /\.\.|[{}()[\]]/.test(args.pattern) || args.pattern.includes("\\") || args.pattern.startsWith("/"))) return true;
	switch (input.toolName) {
		case "Read":
			paths = [args.file_path];
			access = "read";
			break;
		case "Write":
		case "Edit":
			paths = [args.file_path];
			access = "write";
			break;
		case "NotebookEdit":
			paths = [args.notebook_path];
			access = "write";
			break;
		case "Glob":
		case "Grep":
			paths = [args.path ?? input.cwd];
			access = "read";
			break;
		default:
			if (input.blockedPath == null) return false;
			paths = [];
			access = "read";
	}
	if (input.blockedPath != null) paths.push(input.blockedPath);
	if (!paths.every((value) => typeof value === "string")) return true;
	if (!await areFileToolPathsTrusted({
		workDir: workdir,
		cwd: input.cwd,
		paths,
		access,
		readableSkillRoots: input.readableSkillRoots,
		additionalDirectories: input.additionalDirectories
	})) return true;
	return access === "write" && await isWriteProtectedPath({
		workDir: workdir,
		cwd: input.cwd,
		paths,
		writeProtectedPaths: CLAUDE_CODE_WRITE_PROTECTED_PATHS
	});
}
async function isProtectedClaudeFileWrite(input) {
	const args = input.toolInput != null && typeof input.toolInput === "object" ? input.toolInput : {};
	let target;
	switch (input.toolName) {
		case "Write":
		case "Edit":
			target = args.file_path;
			break;
		case "NotebookEdit":
			target = args.notebook_path;
			break;
		default: return false;
	}
	if (typeof target !== "string") return true;
	return isWriteProtectedPath({
		workDir: workdir,
		cwd: input.cwd,
		paths: [target],
		writeProtectedPaths: CLAUDE_CODE_WRITE_PROTECTED_PATHS
	});
}
function createApprovalPreToolUseHook(input) {
	return async (hookInput, toolUseID) => {
		if (hookInput.hook_event_name !== "PreToolUse") return {};
		const toolName = hookInput.tool_name;
		if (toolUseID == null || typeof toolName !== "string" || toolName === "AskUserQuestion") return {};
		input.toolCwds.set(toolUseID, hookInput.cwd);
		const decision = input.decisions.get(toolUseID);
		if (decision != null) {
			input.nativeToolCallNames.set(toolUseID, toolName);
			if (!decision.approved) input.decisions.delete(toolUseID);
			return { hookSpecificOutput: {
				hookEventName: "PreToolUse",
				...decision.approved ? { permissionDecision: "allow" } : {
					permissionDecision: "deny",
					permissionDecisionReason: decision.reason ?? "Denied"
				}
			} };
		}
		if (!(input.autoMode ? await isProtectedClaudeFileWrite({
			toolName,
			toolInput: hookInput.tool_input,
			cwd: hookInput.cwd
		}) : await needsHostApproval({
			toolName,
			toHostToolName: input.toHostToolName,
			toolInput: hookInput.tool_input,
			cwd: hookInput.cwd,
			readableSkillRoots: input.readableSkillRoots,
			additionalDirectories: input.additionalDirectories,
			permissionMode: input.permissionMode,
			inactiveNativeTools: input.inactiveNativeTools
		}))) return {};
		input.deferredToolUseIds.add(toolUseID);
		return { hookSpecificOutput: {
			hookEventName: "PreToolUse",
			permissionDecision: "defer"
		} };
	};
}
function nativeToolRequiresApproval(input) {
	if (input.permissionMode === "allow-all") return false;
	if (input.nativeName === "EnterWorktree" || input.nativeName === "ExitWorktree") return true;
	if (!(input.nativeName in NATIVE_TOOL_KINDS)) return true;
	const kind = NATIVE_TOOL_KINDS[input.nativeName] ?? "edit";
	if (input.permissionMode === "allow-edits") return kind === "bash";
	return kind === "edit" || kind === "bash";
}
async function runTurn(start, turn) {
	const emit = (msg) => {
		if (!turn.abortSignal.aborted) turn.emit(msg);
	};
	const abortCtl = new AbortController();
	let gracefulAbort;
	let hardAbortTimer;
	const onHostAbort = () => {
		if (gracefulAbort) gracefulAbort();
		else abortCtl.abort();
	};
	if (turn.abortSignal.aborted) abortCtl.abort();
	else turn.abortSignal.addEventListener("abort", onHostAbort, { once: true });
	const streamEventState = createClaudeStreamEventState();
	const reservedToolNames = /* @__PURE__ */ new Set([
		...claudeAgentSdk.BUILTIN_TOOL_NAMES ?? [],
		...Object.keys(claudeAgentSdk.LEGACY_TOOL_NAME_ALIASES ?? {}),
		...Object.keys(NATIVE_TOOL_KINDS),
		...Object.keys(NATIVE_TO_COMMON),
		...Object.values(PUBLIC_TO_NATIVE),
		"StructuredOutput"
	]);
	const toolAliases = Object.fromEntries((start.tools ?? []).filter((tool) => !reservedToolNames.has(tool.name) && !tool.name.startsWith("mcp__")).map((tool) => [tool.name, `${HOST_TOOL_PREFIX}${tool.name}`]));
	const toHostToolName = (toolName) => resolveHostToolName(toolName, toolAliases);
	const mcpServers = { ...start.mcpServers };
	if (start.tools && start.tools.length > 0) {
		const server = new mcpModule.McpServer({
			name: "harness-tools",
			version: "1.0.0"
		});
		for (const tool of start.tools) {
			const hints = start.toolHints?.[tool.name];
			server.registerTool(tool.name, {
				description: tool.description ?? "",
				inputSchema: jsonSchemaToZodObject(tool.inputSchema),
				...hints?.readOnly == null ? {} : { annotations: { readOnlyHint: hints.readOnly } },
				...hints?.alwaysLoad == null ? {} : { _meta: { "anthropic/alwaysLoad": hints.alwaysLoad } }
			}, async (...handlerArgs) => {
				const [input, extra] = handlerArgs;
				const metadataToolCallId = extra._meta?.["claudecode/toolUseId"];
				const toolCallId = resolveMcpHandlerToolUseId({
					state: streamEventState,
					metadataToolUseId: typeof metadataToolCallId === "string" ? metadataToolCallId : void 0,
					toolName: tool.name,
					input
				}) ?? randomUUID();
				streamEventState.mcpHandlerCalls.set(toolCallId, {
					toolName: tool.name,
					input
				});
				if (!streamEventState.emittedToolCallIds.has(toolCallId)) {
					streamEventState.emittedToolCallIds.add(toolCallId);
					emit({
						type: "tool-call",
						toolCallId,
						toolName: tool.name,
						input: JSON.stringify(input),
						providerExecuted: false
					});
					markWaitingOnHostInput({
						state: streamEventState,
						emit,
						toolUseId: toolCallId
					});
				}
				const { output, isError, toolResult } = await turn.requestToolResult(toolCallId).finally(() => {
					clearWaitingOnHostInput({
						state: streamEventState,
						toolUseId: toolCallId
					});
					if (!streamEventState.mcpToolCalls.has(toolCallId)) streamEventState.pendingStepToolUseIds.delete(toolCallId);
				});
				emit({
					type: "tool-result",
					toolCallId,
					toolName: tool.name,
					result: output ?? null,
					isError: !!isError
				});
				if (toolResult != null) {
					const converted = convertHarnessToolModelOutput({ output: toolResult.output });
					return {
						content: converted.content.map((part) => part.type === "text" ? part : {
							type: "image",
							data: part.data,
							mimeType: part.mediaType
						}),
						isError: isError === true || converted.isError
					};
				}
				return {
					content: [{
						type: "text",
						text: JSON.stringify(output ?? null)
					}],
					isError
				};
			});
		}
		mcpServers["harness-tools"] = {
			type: "sdk",
			name: "harness-tools",
			instance: server
		};
	}
	const compaction = createCompactionLatch((event) => {
		const hasOpenStep = streamEventState.stepOpen;
		emit(event);
		if (!hasOpenStep) emitFinishStep({
			state: streamEventState,
			emit,
			usage: void 0
		});
	});
	const queryInput = createQueryInput({
		initialUserMessage: start.prompt,
		userMessages: turn.experimental_userMessages,
		abortSignal: abortCtl.signal
	});
	const skillsOption = toClaudeSkillsOption(start.skills);
	const nativeTools = resolveNativeTools(start.builtinToolFiltering);
	const inactiveNativeTools = resolveInactiveNativeTools(start.builtinToolFiltering);
	const permissionMode = start.permissionMode ?? "allow-all";
	const approvalDecisions = /* @__PURE__ */ new Map();
	const toolCwds = /* @__PURE__ */ new Map();
	const permissionOptions = createPermissionOptions({
		toHostToolName,
		toolCwds,
		approvalDecisions,
		start,
		inactiveNativeTools,
		turn,
		emit,
		markWaitingOnHostInput: (toolUseId) => markWaitingOnHostInput({
			state: streamEventState,
			emit,
			toolUseId
		}),
		clearWaitingOnHostInput: (toolUseId) => clearWaitingOnHostInput({
			state: streamEventState,
			toolUseId
		}),
		nativeToolCallNames: streamEventState.nativeToolCallNames,
		approvalRequestedToolUseIds: streamEventState.approvalRequestedToolUseIds,
		emittedToolCallIds: streamEventState.emittedToolCallIds
	});
	const sdkEnv = {
		...env,
		...start.env
	};
	const modelOverrides = createGatewayModelOverrides(start.model, sdkEnv);
	const deferredToolUseIds = /* @__PURE__ */ new Set();
	const approvalPreToolUseHook = createApprovalPreToolUseHook({
		toHostToolName,
		toolCwds,
		readableSkillRoots: start.readableSkillRoots ?? [],
		additionalDirectories: start.additionalDirectories ?? [],
		permissionMode,
		autoMode: start.autoMode === true,
		inactiveNativeTools: new Set(inactiveNativeTools),
		decisions: approvalDecisions,
		deferredToolUseIds,
		nativeToolCallNames: streamEventState.nativeToolCallNames
	});
	const settings = {
		...permissionOptions.settings,
		...start.skillOverrides !== void 0 ? { skillOverrides: start.skillOverrides } : {},
		...modelOverrides ? { modelOverrides } : {}
	};
	const questionPreToolUseHook = createQuestionPreToolUseHook({
		turn,
		emit,
		nativeToolCallNames: streamEventState.nativeToolCallNames,
		markWaitingOnHostInput: (toolUseId) => markWaitingOnHostInput({
			state: streamEventState,
			emit,
			toolUseId
		}),
		clearWaitingOnHostInput: (toolUseId) => clearWaitingOnHostInput({
			state: streamEventState,
			toolUseId
		})
	});
	const queryArgs = {
		prompt: queryInput.input,
		options: {
			...start.model ? { model: start.model } : {},
			...start.maxTurns !== void 0 ? { maxTurns: start.maxTurns } : {},
			...start.maxBudgetUsd !== void 0 ? { maxBudgetUsd: start.maxBudgetUsd } : {},
			...start.additionalDirectories !== void 0 ? { additionalDirectories: start.additionalDirectories } : {},
			...start.strictMcpConfig !== void 0 ? { strictMcpConfig: start.strictMcpConfig } : {},
			...start.agentProgressSummaries !== void 0 ? { agentProgressSummaries: start.agentProgressSummaries } : {},
			...start.forwardSubagentText !== void 0 ? { forwardSubagentText: start.forwardSubagentText } : {},
			...start.env !== void 0 ? { env: sdkEnv } : {},
			...skillsOption ? { skills: skillsOption } : {},
			...nativeTools !== void 0 ? { tools: nativeTools } : {},
			...inactiveNativeTools.length > 0 ? { disallowedTools: inactiveNativeTools } : {},
			systemPrompt: createClaudeCodeSystemPrompt(start.instructions, { excludeDynamicSections: start.excludeDynamicSections }),
			thinking: start.thinking,
			...start.effort !== void 0 ? { effort: start.effort } : {},
			...start.responseFormat?.type === "json" && start.responseFormat.schema != null ? { outputFormat: {
				type: "json_schema",
				schema: start.responseFormat.schema
			} } : {},
			includePartialMessages: true,
			hooks: {
				PreToolUse: [...permissionMode === "allow-all" ? [] : [{ hooks: [approvalPreToolUseHook] }], {
					matcher: "AskUserQuestion",
					hooks: [questionPreToolUseHook],
					...start.questionTimeoutMs !== void 0 ? { timeout: Math.ceil(start.questionTimeoutMs / 1e3) } : {}
				}],
				PostCompact: [{ hooks: [async (input) => {
					if (typeof input?.compact_summary === "string") compaction.onSummary(input.compact_summary);
					return {};
				}] }]
			},
			...start.resumeSessionId ?? lastClaudeSessionId ? { resume: start.resumeSessionId ?? lastClaudeSessionId } : start.continue === true || !turn.firstTurn ? { continue: true } : {},
			...permissionOptions,
			...Object.keys(settings).length > 0 ? { settings } : {},
			mcpServers,
			...Object.keys(toolAliases).length > 0 ? { toolAliases } : {},
			settingSources: ["user"],
			cwd: workdir,
			abortController: abortCtl
		}
	};
	let deferredToolUseId = start.deferredToolUseId;
	let resumingDeferredCall = false;
	let q = deferredToolUseId == null ? claudeSdk.query(queryArgs) : void 0;
	const hostAborted = new Promise((resolve) => {
		if (abortCtl.signal.aborted) resolve(void 0);
		abortCtl.signal.addEventListener("abort", () => resolve(void 0), { once: true });
	});
	gracefulAbort = () => {
		hardAbortTimer = setTimeout(() => abortCtl.abort(), 5e3);
		hardAbortTimer.unref?.();
		Promise.resolve().then(() => q?.interrupt()).catch(() => abortCtl.abort());
	};
	let turnUsage;
	let totalCostUsd;
	let deferredDecision;
	const requestDeferredApproval = (call) => {
		for (const droppedToolUseId of deferredToolUseIds) {
			if (droppedToolUseId === call.toolUseId) continue;
			const nativeName = streamEventState.nativeToolCallNames.get(droppedToolUseId) ?? "unknown";
			emit({
				type: "tool-result",
				toolCallId: droppedToolUseId,
				toolName: toCommonName(nativeName),
				result: "Claude Code can wait for only one approval at a time, so this call did not run.",
				isError: true
			});
			streamEventState.pendingStepToolUseIds.delete(droppedToolUseId);
		}
		deferredToolUseIds.clear();
		streamEventState.approvalRequestedToolUseIds.add(call.toolUseId);
		streamEventState.nativeToolCallNames.set(call.toolUseId, call.toolName);
		if (!streamEventState.emittedToolCallIds.has(call.toolUseId)) {
			streamEventState.emittedToolCallIds.add(call.toolUseId);
			emit({
				type: "tool-call",
				toolCallId: call.toolUseId,
				toolName: toCommonName(call.toolName),
				nativeName: call.toolName,
				input: JSON.stringify(call.toolInput ?? {}),
				providerExecuted: true,
				...isExternalMcpTool(call.toolName) ? { dynamic: true } : {}
			});
		}
		deferredDecision = turn.requestToolApproval(call.toolUseId);
		emit({
			type: "tool-approval-request",
			approvalId: call.toolUseId,
			toolCallId: call.toolUseId
		});
		markWaitingOnHostInput({
			state: streamEventState,
			emit,
			toolUseId: call.toolUseId
		});
	};
	let emittedTerminalError = false;
	let emittedTerminalFinish = false;
	const emitTerminalError = (message) => {
		const normalized = message?.trim();
		if (!normalized || emittedTerminalError || emittedTerminalFinish) return;
		streamEventState.observedTerminalError = normalized;
		emittedTerminalError = true;
		if (!turn.abortSignal.aborted) turn.emitError({
			error: normalized,
			message: "claude-code terminal error"
		});
		queryInput.close();
		abortCtl.abort();
	};
	const emitStreamEvent = createEmitStreamEvent({
		state: streamEventState,
		emit,
		emitWarning: turn.emitWarning,
		emitTerminalError,
		onCompactionBoundary: (boundary) => compaction.onBoundary(boundary),
		toCommonName,
		toHostToolName
	});
	async function* messages() {
		for (;;) {
			if (deferredToolUseId != null) {
				const toolUseId = deferredToolUseId;
				const decision = await Promise.race([deferredDecision ?? turn.requestToolApproval(toolUseId), hostAborted]).finally(() => clearWaitingOnHostInput({
					state: streamEventState,
					toolUseId
				}));
				deferredDecision = void 0;
				if (decision == null || abortCtl.signal.aborted) return;
				approvalDecisions.set(toolUseId, decision);
				deferredToolUseId = void 0;
				resumingDeferredCall = true;
				q = claudeSdk.query({
					prompt: withoutInitialMessage(queryInput.input),
					options: {
						...queryArgs.options,
						...lastClaudeSessionId != null ? {
							continue: void 0,
							resume: lastClaudeSessionId
						} : {}
					}
				});
			}
			for await (const msg of q) {
				yield msg;
				if (deferredToolUseId != null) break;
			}
			if (deferredToolUseId == null || abortCtl.signal.aborted) return;
			queryInput.retire();
			await disposeQuery(q);
		}
	}
	try {
		for await (const msg of messages()) {
			if (abortCtl.signal.aborted) break;
			const type = msg.type;
			if (type === "command_lifecycle") queryInput.handleLifecycle(msg);
			const sessionId = msg.session_id;
			if (typeof sessionId === "string" && sessionId.length > 0) lastClaudeSessionId = sessionId;
			emitStreamEvent(msg);
			if (type === "result" && msg.terminal_reason === "tool_deferred" && msg.deferred_tool_use?.id != null) {
				const harnessUsage = mapUsage(msg.usage ?? msg.message?.usage);
				if (harnessUsage) turnUsage = addUsage(turnUsage, harnessUsage);
				if (typeof msg.total_cost_usd === "number") totalCostUsd = msg.total_cost_usd;
				deferredToolUseId = msg.deferred_tool_use.id;
				requestDeferredApproval({
					toolUseId: msg.deferred_tool_use.id,
					toolName: msg.deferred_tool_use.name,
					toolInput: msg.deferred_tool_use.input
				});
				continue;
			}
			if (type === "result") {
				if (msg.subtype === "success") {
					if (msg.is_error) {
						emitTerminalError(msg.result?.trim() || streamEventState.observedTerminalError || (typeof msg.api_error_status === "number" ? `Claude Code reported an API error (HTTP ${msg.api_error_status})` : "Claude Code reported a failed result"));
						continue;
					}
					if (!msg.result?.trim?.() && streamEventState.observedTerminalError) {
						emitTerminalError(streamEventState.observedTerminalError);
						continue;
					}
					const harnessUsage = mapUsage(msg.usage ?? msg.message?.usage);
					if (harnessUsage) turnUsage = addUsage(turnUsage, harnessUsage);
					if (typeof msg.total_cost_usd === "number") totalCostUsd = msg.total_cost_usd;
					if (start.responseFormat?.type === "json" && msg.structured_output !== void 0) {
						const id = randomUUID();
						emit({
							type: "text-start",
							id
						});
						emit({
							type: "text-delta",
							id,
							delta: JSON.stringify(msg.structured_output)
						});
						emit({
							type: "text-end",
							id
						});
						streamEventState.stepOpen = true;
					}
					if (streamEventState.stepOpen) emitFinishStep({
						state: streamEventState,
						emit,
						usage: streamEventState.pendingStepUsage ?? harnessUsage
					});
					if (!resumingDeferredCall && !queryInput.answersSentMessage(msg)) continue;
					queryInput.observeResult();
					if (!queryInput.hasActiveUserMessages()) {
						queryInput.close();
						break;
					}
				} else emitTerminalError((Array.isArray(msg.errors) ? msg.errors.join("\n") : void 0) || streamEventState.observedTerminalError || msg.result || "Unknown error");
				continue;
			}
			if (queryInput.hasObservedResult && !queryInput.hasActiveUserMessages()) {
				queryInput.close();
				break;
			}
		}
	} catch (err) {
		if (!turn.abortSignal.aborted && !(abortCtl.signal.aborted && emittedTerminalError)) turn.emitError({
			error: err,
			message: "claude-code turn failed"
		});
		return;
	} finally {
		gracefulAbort = void 0;
		if (hardAbortTimer != null) clearTimeout(hardAbortTimer);
		turn.abortSignal.removeEventListener("abort", onHostAbort);
		queryInput.close();
		await disposeQuery(q);
	}
	if (emittedTerminalError) return;
	emittedTerminalFinish = true;
	emit({
		type: "finish",
		finishReason: {
			unified: "stop",
			raw: "stop"
		},
		totalUsage: turnUsage ?? streamEventState.stepUsage ?? defaultUsage(),
		...totalCostUsd !== void 0 || lastClaudeSessionId !== void 0 ? { harnessMetadata: { "claude-code": {
			...totalCostUsd !== void 0 ? { costUsd: totalCostUsd } : {},
			...lastClaudeSessionId !== void 0 ? { sessionId: lastClaudeSessionId } : {}
		} } } : {}
	});
}
function createQueryInput({ initialUserMessage, userMessages, abortSignal }) {
	let closed = false;
	let observedResult = false;
	const submittedMessages = /* @__PURE__ */ new Map();
	const initialMessageId = randomUUID();
	const sentMessageIds = /* @__PURE__ */ new Set([initialMessageId]);
	let cliEchoesMessageIds = false;
	const noteEcho = (ids) => {
		const echoed = ids.some((id) => typeof id === "string" && sentMessageIds.has(id));
		if (echoed) cliEchoesMessageIds = true;
		return echoed;
	};
	const close = (error) => {
		if (closed) return;
		closed = true;
		userMessages.close(error);
	};
	if (abortSignal.aborted) close(abortSignal.reason);
	else abortSignal.addEventListener("abort", () => close(abortSignal.reason), { once: true });
	const toUserMessage = (options) => ({
		type: "user",
		message: {
			role: "user",
			content: typeof options.content === "string" ? [{
				type: "text",
				text: options.content
			}] : options.content.map((part) => part.type === "text" ? part : {
				type: "image",
				source: {
					type: "base64",
					media_type: part.mediaType,
					data: part.data
				}
			})
		},
		parent_tool_use_id: null,
		uuid: options.messageId,
		...options.priority == null ? {} : { priority: options.priority }
	});
	const messageIterator = userMessages[Symbol.asyncIterator]();
	let liveInputId = 0;
	let bufferedMessage;
	let pulling;
	const takeMessage = async (inputId) => {
		for (;;) {
			if (inputId !== liveInputId) return void 0;
			if (bufferedMessage != null) {
				const message = bufferedMessage;
				bufferedMessage = void 0;
				return message;
			}
			pulling ??= messageIterator.next().then((result) => {
				bufferedMessage = result;
				pulling = void 0;
			});
			await pulling;
		}
	};
	return {
		close,
		handleLifecycle: (message) => {
			const lifecycle = message;
			if (lifecycle.command_uuid == null || lifecycle.state == null) return;
			noteEcho([lifecycle.command_uuid]);
			if (lifecycle.command_uuid === initialMessageId && (lifecycle.state === "cancelled" || lifecycle.state === "discarded")) observedResult = true;
			const submitted = submittedMessages.get(lifecycle.command_uuid);
			if (submitted == null) return;
			if (lifecycle.state === "queued" || lifecycle.state === "started") {
				submitted.accept();
				return;
			}
			if (lifecycle.state === "cancelled" || lifecycle.state === "discarded") submitted.reject(/* @__PURE__ */ new Error(`Claude Code ${lifecycle.state} the user message.`));
			submittedMessages.delete(lifecycle.command_uuid);
		},
		hasActiveUserMessages: () => submittedMessages.size > 0 || userMessages.pendingCount > 0,
		answersSentMessage: (result) => {
			const { user_message_uuid, user_message_uuids, origin } = result;
			return noteEcho([user_message_uuid, ...Array.isArray(user_message_uuids) ? user_message_uuids : []]) || !cliEchoesMessageIds && origin?.kind !== "task-notification";
		},
		observeResult: () => {
			observedResult = true;
		},
		retire: () => {
			liveInputId++;
		},
		get hasObservedResult() {
			return observedResult;
		},
		input: { [Symbol.asyncIterator]() {
			const inputId = ++liveInputId;
			let sentInitial = false;
			return { async next() {
				if (closed || abortSignal.aborted) return {
					value: void 0,
					done: true
				};
				if (!sentInitial) {
					sentInitial = true;
					return {
						value: toUserMessage({
							content: initialUserMessage,
							messageId: initialMessageId
						}),
						done: false
					};
				}
				const nextMessage = await takeMessage(inputId);
				if (nextMessage == null || nextMessage.done) return {
					value: void 0,
					done: true
				};
				submittedMessages.set(nextMessage.value.messageId, nextMessage.value);
				sentMessageIds.add(nextMessage.value.messageId);
				return {
					value: toUserMessage({
						content: nextMessage.value.text,
						messageId: nextMessage.value.messageId,
						priority: "next"
					}),
					done: false
				};
			} };
		} }
	};
}
function withoutInitialMessage(input) {
	return { [Symbol.asyncIterator]() {
		const iterator = input[Symbol.asyncIterator]();
		let skipped = false;
		return { async next() {
			if (!skipped) {
				skipped = true;
				await iterator.next();
			}
			return iterator.next();
		} };
	} };
}
async function disposeQuery(query) {
	try {
		await query?.return?.(void 0);
	} catch {}
}
function addUsage(total, usage) {
	if (total == null) return usage;
	const result = { ...total };
	for (const [key, value] of Object.entries(usage)) {
		const previous = result[key];
		if (typeof value === "number" && typeof previous === "number") result[key] = previous + value;
		else if (value != null && previous != null && typeof value === "object" && typeof previous === "object" && !Array.isArray(value) && !Array.isArray(previous)) result[key] = addUsage(previous, value);
		else result[key] = value;
	}
	return result;
}
function parseArgs(args) {
	const out = {};
	for (let i = 0; i < args.length; i++) if (args[i] === "--workdir" && i + 1 < args.length) out.workdir = args[++i];
	else if (args[i] === "--bridge-state-dir" && i + 1 < args.length) out.bridgeStateDir = args[++i];
	else if (args[i] === "--host-disconnect-timeout-ms" && i + 1 < args.length) out.hostDisconnectTimeoutMs = Number(args[++i]);
	return out;
}
function emitFatal(message) {
	stdout.write(JSON.stringify({
		type: "bridge-fatal",
		message
	}) + "\n");
	process.exit(1);
}
//#endregion
export {};

//# sourceMappingURL=index.mjs.map