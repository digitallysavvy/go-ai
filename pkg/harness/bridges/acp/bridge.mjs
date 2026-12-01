import { appendFile, lstat, mkdir, readdir, realpath, stat, writeFile } from "node:fs/promises";
import { existsSync, readFileSync } from "node:fs";
import { createPublicKey, randomBytes, randomUUID, timingSafeEqual, verify } from "node:crypto";
import { argv, env, execPath, pid, stdout } from "node:process";
import { WebSocketServer } from "ws";
import { Buffer as Buffer$1 } from "node:buffer";
import path from "node:path";
import * as acp from "@agentclientprotocol/sdk";
import { spawn } from "node:child_process";
import { Readable, Writable } from "node:stream";
import { z } from "zod/v4";
import { stripVTControlCharacters } from "node:util";
import { createServer } from "node:http";
import { StreamableHTTPServerTransport } from "@modelcontextprotocol/sdk/server/streamableHttp.js";
import { CallToolRequestSchema, ErrorCode, ListToolsRequestSchema, McpError, isInitializeRequest } from "@modelcontextprotocol/sdk/types.js";
import { Server } from "@modelcontextprotocol/sdk/server/index.js";
import { fileURLToPath } from "node:url";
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
//#region src/v1/bridge/acp-v1-bridge-environment.ts
const ACP_BRIDGE_CONFIGURATION_ENV = "AI_SDK_ACP_BRIDGE_CONFIGURATION";
const serializableValueSchema = z.json();
const profileValueSchema = z.lazy(() => z.union([
	z.string(),
	z.number(),
	z.boolean(),
	z.null(),
	z.object({
		$source: z.enum([
			"gateway-api-key",
			"gateway-base-url",
			"gateway-authorization",
			"client-app",
			"client-app-name",
			"client-app-version"
		]),
		prefix: z.string().optional(),
		suffix: z.string().optional(),
		ensureSuffix: z.string().optional()
	}),
	z.array(profileValueSchema),
	z.record(z.string(), profileValueSchema)
]));
const hostToolMcpTransportSchema = z.enum(["stdio", "http"]);
const serializableRecordSchema$1 = z.record(z.string(), serializableValueSchema);
const profileRecordSchema = z.record(z.string(), profileValueSchema);
const authenticationSchema = z.object({
	methodId: z.string(),
	meta: serializableRecordSchema$1.optional(),
	clientCapabilities: serializableRecordSchema$1.optional()
});
const providerAuthenticationSchema = z.discriminatedUnion("type", [z.object({ type: z.literal("direct") }), z.object({
	type: z.literal("ai-gateway"),
	env: profileRecordSchema
})]);
const agentLaunchSchema = z.object({
	command: z.string(),
	args: z.array(z.string()),
	home: z.string().optional()
});
const bridgeConfigurationSchema = z.object({
	agent: agentLaunchSchema,
	authentication: authenticationSchema.optional(),
	providerAuthentication: providerAuthenticationSchema.optional(),
	providerEnvironment: z.record(z.string(), z.string()).optional(),
	sessionMeta: serializableRecordSchema$1.optional(),
	clientCapabilities: serializableRecordSchema$1.optional(),
	askUserQuestionsRequestMethod: z.string().optional(),
	customExtensionMethods: z.array(z.string()).optional(),
	hostToolMcpTransport: hostToolMcpTransportSchema.optional(),
	nonTextContentTypes: z.array(z.literal("image")).optional(),
	writeProtectedPaths: z.array(z.string()).optional()
});
async function readACPBridgeEnvironment({ env }) {
	try {
		const result = bridgeConfigurationSchema.safeParse(JSON.parse(env["AI_SDK_ACP_BRIDGE_CONFIGURATION"] ?? ""));
		if (result.success) return result.data;
	} catch {}
	throw new Error("ACP bridge configuration environment is invalid.");
}
//#endregion
//#region src/v1/bridge/profile-values.ts
function resolveACPProfileValue({ value, gateway }) {
	if (Array.isArray(value)) return value.map((item) => resolveACPProfileValue({
		value: item,
		gateway
	}));
	if (value !== null && typeof value === "object") {
		if (isValueSource(value)) {
			const sourceValue = resolveSource({
				source: value.$source,
				gateway
			});
			const resolved = `${value.prefix ?? ""}${sourceValue}`;
			return value.ensureSuffix == null ? `${resolved}${value.suffix ?? ""}` : ensureSuffix({
				value: resolved,
				suffix: value.ensureSuffix
			});
		}
		return Object.fromEntries(Object.entries(value).map(([key, item]) => [key, resolveACPProfileValue({
			value: item,
			gateway
		})]));
	}
	return value;
}
function isValueSource(value) {
	return "$source" in value && typeof value.$source === "string";
}
function ensureSuffix({ value, suffix }) {
	const normalized = value.replace(/\/+$/, "");
	return normalized.endsWith(suffix) ? normalized : `${normalized}${suffix}`;
}
function resolveSource({ source, gateway }) {
	switch (source) {
		case "gateway-api-key": return gateway.apiKey;
		case "gateway-base-url": return gateway.baseUrl;
		case "gateway-authorization": return `Bearer ${gateway.apiKey}`;
		case "client-app": return `${gateway.clientAppName}/${gateway.clientAppVersion}`;
		case "client-app-name": return gateway.clientAppName;
		case "client-app-version": return gateway.clientAppVersion;
	}
}
//#endregion
//#region src/v1/bridge/protocol-configuration.ts
function isACPImagePromptSupported({ initialization, nonTextContentTypes }) {
	const promptCapabilities = initialization.agentCapabilities?.promptCapabilities;
	return isRecord$8(promptCapabilities) && promptCapabilities.image === true || nonTextContentTypes?.includes("image") === true;
}
function createACPInitializeRequest({ protocolVersion, clientApp, authentication, clientCapabilities: configuredClientCapabilities, supportsBooleanSessionConfigOptions = false }) {
	let clientCapabilities = mergeRecords({
		left: authentication?.clientCapabilities ?? {},
		right: configuredClientCapabilities ?? {}
	});
	if (supportsBooleanSessionConfigOptions) clientCapabilities = mergeRecords({
		left: clientCapabilities,
		right: { session: { configOptions: { boolean: {} } } }
	});
	return {
		protocolVersion,
		clientInfo: clientApp,
		clientCapabilities
	};
}
function resolveACPLaunchEnvironment({ providerAuthentication, gateway }) {
	if (providerAuthentication?.type !== "ai-gateway") return {};
	const resolved = asRecord(resolveACPProfileValue({
		value: providerAuthentication.env,
		gateway: requireGateway({ gateway })
	}));
	return Object.fromEntries(Object.entries(resolved).map(([key, value]) => [key, typeof value === "string" ? value : JSON.stringify(value)]));
}
function validateACPProtocolVersion({ requested, initialization }) {
	if (initialization.protocolVersion !== requested) throw new Error(`ACP protocol negotiation failed: requested v${requested}, agent selected v${initialization.protocolVersion}.`);
}
function assertACPAuthenticationMethod({ initialization, methodId }) {
	if (!initialization.authMethods?.some((method) => method.id === methodId)) {
		const advertised = initialization.authMethods?.map((method) => method.id).join(", ") || "none";
		throw new Error(`ACP authentication method ${JSON.stringify(methodId)} is not advertised by the agent. Advertised methods: ${advertised}.`);
	}
}
function mergeRecords({ left, right }) {
	const result = { ...left };
	for (const [key, value] of Object.entries(right)) {
		const previous = result[key];
		result[key] = isRecord$8(previous) && isRecord$8(value) ? mergeRecords({
			left: previous,
			right: value
		}) : value;
	}
	return result;
}
function requireGateway({ gateway }) {
	if (gateway == null) throw new Error("ACP Gateway profile values are unavailable.");
	return gateway;
}
function asRecord(value) {
	if (!isRecord$8(value)) throw new Error("ACP profile data must resolve to an object.");
	return value;
}
function isRecord$8(value) {
	return value != null && typeof value === "object" && !Array.isArray(value);
}
//#endregion
//#region src/v1/bridge/acp-stream-capture.ts
const KNOWN_SESSION_UPDATES = /* @__PURE__ */ new Set([
	"user_message_chunk",
	"agent_message_chunk",
	"agent_thought_chunk",
	"tool_call",
	"tool_call_update",
	"plan",
	"plan_update",
	"plan_removed",
	"available_commands_update",
	"current_mode_update",
	"config_option_update",
	"session_info_update",
	"usage_update"
]);
function captureACPStream({ stream }) {
	const updates = [];
	const readable = stream.readable.pipeThrough(new TransformStream({ transform(message, controller) {
		const rawUpdate = getRawSessionUpdate({ message });
		if (!rawUpdate.isSessionUpdate) {
			controller.enqueue(message);
			return;
		}
		const sessionUpdate = getStringProperty$1({
			value: rawUpdate.value,
			property: "sessionUpdate"
		});
		const forwarded = !rawUpdate.canFilterUnknown || sessionUpdate == null || KNOWN_SESSION_UPDATES.has(sessionUpdate);
		updates.push({
			rawUpdate: rawUpdate.value,
			forwarded
		});
		if (forwarded) controller.enqueue(message);
	} }));
	return {
		stream: {
			...stream,
			readable
		},
		capture: {
			takeForUpdate: ({ update }) => {
				const index = updates.findIndex((candidate) => candidate.forwarded && sessionUpdatesMatch({
					rawUpdate: candidate.rawUpdate,
					update
				}));
				if (index === -1) return {
					precedingRawValues: [],
					rawUpdate: update
				};
				const consumed = updates.splice(0, index + 1);
				return {
					precedingRawValues: consumed.slice(0, -1).map((candidate) => candidate.rawUpdate),
					rawUpdate: consumed.at(-1).rawUpdate
				};
			},
			drainRawValues: () => updates.splice(0).map((candidate) => candidate.rawUpdate)
		}
	};
}
function getRawSessionUpdate({ message }) {
	const record = message;
	if (record.method !== "session/update" || !isRecord$7(record.params)) return { isSessionUpdate: false };
	const params = record.params;
	return {
		isSessionUpdate: true,
		value: params.update,
		canFilterUnknown: typeof params.sessionId === "string" && isRecord$7(params.update)
	};
}
function sessionUpdatesMatch({ rawUpdate, update }) {
	if (!isRecord$7(rawUpdate)) return false;
	if (rawUpdate.sessionUpdate !== update.sessionUpdate) return false;
	if (update.sessionUpdate === "tool_call" || update.sessionUpdate === "tool_call_update") return rawUpdate.toolCallId === update.toolCallId;
	if (update.sessionUpdate === "user_message_chunk" || update.sessionUpdate === "agent_message_chunk" || update.sessionUpdate === "agent_thought_chunk") return rawUpdate.messageId === update.messageId;
	return true;
}
function getStringProperty$1({ value, property }) {
	if (!isRecord$7(value)) return void 0;
	const propertyValue = value[property];
	return typeof propertyValue === "string" ? propertyValue : void 0;
}
function isRecord$7(value) {
	return value != null && typeof value === "object" && !Array.isArray(value);
}
//#endregion
//#region src/v1/bridge/acp-diagnostics.ts
function createACPInitializationDiagnostic({ initialization, sessionId }) {
	const agentInfo = initialization.agentInfo;
	return {
		protocolVersion: initialization.protocolVersion,
		sessionId,
		agent: agentInfo == null ? null : {
			name: agentInfo.name,
			version: agentInfo.version,
			...agentInfo.title == null ? {} : { title: agentInfo.title }
		},
		capabilities: stripMetadata({ value: initialization.agentCapabilities ?? {} }),
		authMethods: (initialization.authMethods ?? []).map((method) => ({
			id: method.id,
			type: "type" in method ? method.type : "agent"
		}))
	};
}
function createACPBridgeError({ stage, cause }) {
	const causeMessage = getErrorMessage({ error: cause });
	const error = /* @__PURE__ */ new Error(causeMessage == null ? `ACP ${stage} failed.` : `ACP ${stage} failed: ${causeMessage}`);
	error.cause = cause;
	return error;
}
function getErrorMessage({ error }) {
	if (error instanceof Error) return error.message;
	if (error != null && typeof error === "object" && "message" in error && typeof error.message === "string") return error.message;
	if (typeof error === "string") return error;
}
function stripMetadata({ value }) {
	if (Array.isArray(value)) return value.map((item) => stripMetadata({ value: item }));
	if (value == null || typeof value !== "object") return value;
	const result = {};
	for (const [key, item] of Object.entries(value)) if (key !== "_meta") result[key] = stripMetadata({ value: item });
	return result;
}
//#endregion
//#region src/v1/bridge/agent-stderr-monitor.ts
function monitorACPAgentStderr({ stderr, onStderrLine }) {
	let rejectFailure;
	const failure = new Promise((_, reject) => {
		rejectFailure = reject;
	});
	failure.catch(() => {});
	(async () => {
		stderr.setEncoding("utf8");
		let pending = "";
		for await (const chunk of stderr) {
			pending += chunk;
			const lines = pending.split("\n");
			pending = lines.pop() ?? "";
			for (const line of lines) handleStderrLine({ line });
		}
		if (pending.length > 0) handleStderrLine({ line: pending });
	})().catch((error) => rejectFailure(error));
	return failure;
	function handleStderrLine({ line }) {
		if (line.length === 0) return;
		onStderrLine(line);
		if (stripVTControlCharacters(line).toLowerCase().includes("failed to deserialize responsestreamevent from stream")) rejectFailure(/* @__PURE__ */ new Error("ACP agent failed to deserialize a streamed response."));
	}
}
//#endregion
//#region src/v1/bridge/stream-translator.ts
function createACPStreamTranslator({ emit, emitToolCallCandidate, builtinTools = [] }) {
	let openBlock;
	let blockCounter = 0;
	let stepOpen = false;
	let finished = false;
	const blockIdCounts = /* @__PURE__ */ new Map();
	const toolStates = /* @__PURE__ */ new Map();
	const pendingToolCallIds = /* @__PURE__ */ new Set();
	const builtinToolsByName = indexBuiltinTools({ builtinTools });
	const closeBlock = () => {
		if (openBlock == null) return;
		emit({
			type: openBlock.type === "text" ? "text-end" : "reasoning-end",
			id: openBlock.id
		});
		openBlock = void 0;
	};
	const createBlockId = ({ type, messageId }) => {
		const base = messageId ?? `acp-${type}-${++blockCounter}`;
		const count = (blockIdCounts.get(base) ?? 0) + 1;
		blockIdCounts.set(base, count);
		return count === 1 ? base : `${base}-${count}`;
	};
	const emitContent = ({ type, text, messageId }) => {
		const normalizedMessageId = messageId ?? null;
		if (openBlock == null || openBlock.type !== type || openBlock.messageId !== normalizedMessageId) {
			closeBlock();
			const id = createBlockId({
				type,
				messageId: normalizedMessageId
			});
			emit({
				type: type === "text" ? "text-start" : "reasoning-start",
				id
			});
			openBlock = {
				type,
				id,
				messageId: normalizedMessageId
			};
		}
		emit({
			type: type === "text" ? "text-delta" : "reasoning-delta",
			id: openBlock.id,
			delta: text
		});
		stepOpen = true;
	};
	const emitInferredStep = ({ finishReason }) => {
		closeBlock();
		emit({
			type: "finish-step",
			finishReason,
			usage: unknownUsage$2(),
			harnessMetadata: { acp: { inferredStep: true } }
		});
		stepOpen = false;
	};
	const finishCompletedToolStep = () => {
		if (!stepOpen || pendingToolCallIds.size > 0) return;
		emitInferredStep({ finishReason: {
			unified: "tool-calls",
			raw: "tool-calls"
		} });
	};
	const emitToolUpdate = ({ update, rawUpdate, forceEmit = false }) => {
		closeBlock();
		const state = toolStates.get(update.toolCallId) ?? {
			toolCallId: update.toolCallId,
			values: {},
			emittedFilePaths: /* @__PURE__ */ new Set(),
			emittedCall: false,
			emittedResult: false
		};
		toolStates.set(update.toolCallId, state);
		mergeToolUpdate({
			state,
			update,
			rawUpdate
		});
		if (!forceEmit && !state.emittedCall && update.sessionUpdate === "tool_call" && update.status === "pending") return;
		if (!state.emittedCall) {
			const programmaticName = getStringProperty({
				value: state.values,
				property: "name"
			});
			const builtin = resolveBuiltinTool({
				programmaticName,
				metadata: state.values._meta,
				title: getStringProperty({
					value: state.values,
					property: "title"
				}),
				kind: isACPToolKind(state.values.kind) ? state.values.kind : void 0,
				rawInput: state.values.rawInput,
				builtinTools,
				builtinToolsByName
			});
			emitToolCallCandidate?.({ toolCall: createACPToolCall({ state }) });
			if (!forceEmit && builtin?.inputSchema != null && state.values.status !== "completed" && state.values.status !== "failed" && !hasRequiredBuiltinToolInput({
				rawInput: state.values.rawInput,
				inputSchema: builtin.inputSchema
			})) return;
			if (builtin != null) {
				state.toolName = builtin.toolName;
				state.nativeName = builtin.nativeName != null && builtin.toolName !== builtin.nativeName ? builtin.nativeName : void 0;
			} else state.toolName = createDynamicToolName({
				programmaticName,
				toolCallId: state.toolCallId
			});
			emit({
				type: "tool-call",
				toolCallId: state.toolCallId,
				toolName: state.toolName,
				input: stringifyToolInput({ input: state.values.rawInput }),
				providerExecuted: true,
				...state.nativeName == null ? {} : { nativeName: state.nativeName }
			});
			state.emittedCall = true;
			stepOpen = true;
			pendingToolCallIds.add(state.toolCallId);
		}
		emitFileChanges({
			state,
			emit
		});
		if (!state.emittedResult && (state.values.status === "completed" || state.values.status === "failed")) {
			emit({
				type: "tool-result",
				toolCallId: state.toolCallId,
				toolName: state.toolName,
				result: createToolResult({ state }),
				...state.values.status === "failed" ? { isError: true } : {}
			});
			state.emittedResult = true;
			pendingToolCallIds.delete(state.toolCallId);
			finishCompletedToolStep();
		}
	};
	const hostToolCall = ({ toolCallId, toolName, input }) => {
		closeBlock();
		emit({
			type: "tool-call",
			toolCallId,
			toolName,
			input: stringifyToolInput({ input }),
			providerExecuted: false
		});
		stepOpen = true;
		pendingToolCallIds.add(toolCallId);
		emit({
			type: "finish-step",
			finishReason: {
				unified: "tool-calls",
				raw: "host-input"
			},
			usage: unknownUsage$2(),
			harnessMetadata: { acp: { inferredStep: true } }
		});
	};
	const hostToolResult = ({ toolCallId, toolName, output, isError }) => {
		closeBlock();
		emit({
			type: "tool-result",
			toolCallId,
			toolName,
			result: toSafeJSONValue({
				value: output,
				fallback: {}
			}) ?? {},
			...isError ? { isError: true } : {}
		});
		pendingToolCallIds.delete(toolCallId);
		finishCompletedToolStep();
	};
	return {
		update: (options) => {
			const { update, rawUpdate, preserveRaw } = "update" in options ? {
				update: options.update,
				rawUpdate: options.rawUpdate,
				preserveRaw: options.preserveRaw
			} : {
				update: options,
				rawUpdate: options,
				preserveRaw: true
			};
			const preservedUpdate = rawUpdate === void 0 ? update : rawUpdate;
			if (preserveRaw !== false) emit({
				type: "raw",
				rawValue: preservedUpdate
			});
			if (update.sessionUpdate === "agent_message_chunk" && update.content?.type === "text" && typeof update.content.text === "string") {
				emitContent({
					type: "text",
					text: update.content.text,
					messageId: update.messageId
				});
				return;
			}
			if (update.sessionUpdate === "agent_thought_chunk" && update.content?.type === "text" && typeof update.content.text === "string") {
				emitContent({
					type: "reasoning",
					text: update.content.text,
					messageId: update.messageId
				});
				return;
			}
			if (update.sessionUpdate === "agent_message_chunk" || update.sessionUpdate === "agent_thought_chunk") {
				closeBlock();
				return;
			}
			if (update.sessionUpdate === "tool_call" || update.sessionUpdate === "tool_call_update") emitToolUpdate({
				update,
				rawUpdate: preservedUpdate
			});
		},
		permissionToolCall: ({ toolCall }) => {
			emitToolUpdate({
				update: toolCall,
				rawUpdate: toolCall,
				forceEmit: true
			});
		},
		raw: ({ rawValue }) => {
			emit({
				type: "raw",
				rawValue
			});
		},
		close: closeBlock,
		hostToolCall,
		hostToolResult,
		getToolCall: ({ toolCallId }) => {
			const state = toolStates.get(toolCallId);
			return state == null ? void 0 : createACPToolCall({ state });
		},
		finish: (response) => {
			if (finished) return;
			finished = true;
			emit({
				type: "raw",
				rawValue: response
			});
			const finishReason = mapACPFinishReason({ stopReason: response.stopReason });
			const usageMetadata = response.usage == null ? void 0 : mapACPUsageMetadata({ usage: response.usage });
			if (stepOpen) emitInferredStep({ finishReason });
			else closeBlock();
			emit({
				type: "finish",
				finishReason,
				totalUsage: mapACPUsage({ usage: response.usage }),
				harnessMetadata: { acp: {
					stopReason: response.stopReason,
					...usageMetadata == null ? {} : { usage: usageMetadata }
				} }
			});
		}
	};
}
function mapACPFinishReason({ stopReason }) {
	switch (stopReason) {
		case "end_turn": return {
			unified: "stop",
			raw: stopReason
		};
		case "max_tokens":
		case "max_turn_requests": return {
			unified: "length",
			raw: stopReason
		};
		case "refusal": return {
			unified: "content-filter",
			raw: stopReason
		};
		default: return {
			unified: "other",
			raw: stopReason
		};
	}
}
function indexBuiltinTools({ builtinTools }) {
	const matches = /* @__PURE__ */ new Map();
	for (const builtinTool of builtinTools) {
		addBuiltinToolMatch({
			matches,
			name: builtinTool.toolName,
			builtinTool
		});
		if (builtinTool.nativeName != null) addBuiltinToolMatch({
			matches,
			name: builtinTool.nativeName,
			builtinTool
		});
	}
	return new Map([...matches].filter((entry) => entry[1] != null));
}
function addBuiltinToolMatch({ matches, name, builtinTool }) {
	if (!matches.has(name)) {
		matches.set(name, builtinTool);
		return;
	}
	if (matches.get(name)?.toolName !== builtinTool.toolName) matches.set(name, null);
}
function resolveBuiltinTool({ programmaticName, metadata, title, kind, rawInput, builtinTools, builtinToolsByName }) {
	if (programmaticName != null) return builtinToolsByName.get(programmaticName);
	const metadataMatch = findBuiltinToolsInMetadata({
		metadata,
		builtinToolsByName
	});
	if (metadataMatch.hasProgrammaticName) return metadataMatch.matches.length === 1 ? metadataMatch.matches[0] : void 0;
	const titleMatch = findBuiltinToolByTitle({
		title,
		kind,
		builtinTools
	});
	if (titleMatch != null) return titleMatch;
	const schemaMatches = builtinTools.filter((tool) => matchesBuiltinToolInput({
		rawInput,
		inputSchema: tool.inputSchema
	}));
	if (schemaMatches.length <= 1) return schemaMatches[0];
	return findMostSpecificSchemaMatch({
		rawInput,
		schemaMatches
	});
}
function findMostSpecificSchemaMatch({ rawInput, schemaMatches }) {
	if (!isRecord$6(rawInput)) return void 0;
	const rawInputKeys = Object.keys(rawInput);
	const coverageOf = (tool) => {
		const properties = isRecord$6(tool.inputSchema) ? isRecord$6(tool.inputSchema.properties) ? tool.inputSchema.properties : {} : {};
		return rawInputKeys.filter((key) => key in properties).length;
	};
	const highestCoverage = Math.max(...schemaMatches.map(coverageOf));
	const mostSpecificMatches = schemaMatches.filter((tool) => coverageOf(tool) === highestCoverage);
	return mostSpecificMatches.length === 1 ? mostSpecificMatches[0] : void 0;
}
function findBuiltinToolByTitle({ title, kind, builtinTools }) {
	if (title == null) return void 0;
	const matches = builtinTools.filter((tool) => tool.title != null && title.startsWith(tool.title) && isCompatibleToolKind({
		toolUseKind: tool.toolUseKind,
		kind
	}));
	if (matches.length === 0) return void 0;
	const longestPrefixLength = Math.max(...matches.map((tool) => tool.title.length));
	const longestMatches = matches.filter((tool) => tool.title.length === longestPrefixLength);
	return longestMatches.length === 1 ? longestMatches[0] : void 0;
}
function isCompatibleToolKind({ toolUseKind, kind }) {
	if (toolUseKind == null || kind == null) return true;
	switch (toolUseKind) {
		case "readonly": return kind === "read" || kind === "search" || kind === "fetch" || kind === "think";
		case "edit": return kind === "edit" || kind === "delete" || kind === "move";
		case "bash": return kind === "execute";
	}
}
function findBuiltinToolsInMetadata({ metadata, builtinToolsByName }) {
	const matches = /* @__PURE__ */ new Map();
	let hasProgrammaticName = false;
	const seen = /* @__PURE__ */ new Set();
	const visit = (value) => {
		if (value == null || typeof value !== "object" || seen.has(value)) return;
		seen.add(value);
		for (const [property, child] of Array.isArray(value) ? value.entries() : Object.entries(value)) {
			if ((property === "name" || property === "toolName") && typeof child === "string") {
				hasProgrammaticName = true;
				const builtin = builtinToolsByName.get(child);
				if (builtin != null) matches.set(builtin.toolName, builtin);
			}
			visit(child);
		}
	};
	visit(metadata);
	return {
		hasProgrammaticName,
		matches: [...matches.values()]
	};
}
function matchesBuiltinToolInput({ rawInput, inputSchema }) {
	if (!isRecord$6(rawInput) || !isRecord$6(inputSchema)) return false;
	if (inputSchema.type !== "object") return false;
	const required = inputSchema.required;
	if (!Array.isArray(required) || required.length === 0 || !required.every((property) => typeof property === "string")) return false;
	if (!hasRequiredBuiltinToolInput({
		rawInput,
		inputSchema
	})) return false;
	const properties = isRecord$6(inputSchema.properties) ? inputSchema.properties : {};
	return Object.entries(properties).filter(([, schema]) => isJSONSchemaDiscriminator({ schema })).every(([property, schema]) => {
		if (!Object.prototype.hasOwnProperty.call(rawInput, property)) return false;
		return matchesJSONSchemaValue({
			value: rawInput[property],
			schema
		});
	});
}
function hasRequiredBuiltinToolInput({ rawInput, inputSchema }) {
	if (!isRecord$6(inputSchema) || inputSchema.type !== "object") return true;
	if (!isRecord$6(rawInput)) return false;
	const required = inputSchema.required;
	if (!Array.isArray(required) || required.length === 0) return true;
	if (!required.every((property) => typeof property === "string")) return true;
	const properties = isRecord$6(inputSchema.properties) ? inputSchema.properties : {};
	return required.every((property) => {
		if (!Object.prototype.hasOwnProperty.call(rawInput, property)) return false;
		return matchesJSONSchemaValue({
			value: rawInput[property],
			schema: properties[property]
		});
	});
}
function isJSONSchemaDiscriminator({ schema }) {
	return isRecord$6(schema) && ("const" in schema || Array.isArray(schema.enum) && schema.enum.length === 1);
}
function matchesJSONSchemaValue({ value, schema }) {
	if (schema === true) return true;
	if (schema === false || !isRecord$6(schema)) return false;
	if ("const" in schema && !Object.is(value, schema.const)) return false;
	if (Array.isArray(schema.enum) && !schema.enum.some((candidate) => Object.is(value, candidate))) return false;
	for (const alternatives of [schema.anyOf, schema.oneOf]) if (Array.isArray(alternatives) && !alternatives.some((alternative) => matchesJSONSchemaValue({
		value,
		schema: alternative
	}))) return false;
	if (typeof schema.type !== "string") return true;
	switch (schema.type) {
		case "null": return value === null;
		case "boolean": return typeof value === "boolean";
		case "integer": return typeof value === "number" && Number.isInteger(value);
		case "number": return typeof value === "number" && Number.isFinite(value);
		case "string": return typeof value === "string";
		case "array": return Array.isArray(value);
		case "object": return isRecord$6(value);
		default: return true;
	}
}
function mergeToolUpdate({ state, update, rawUpdate }) {
	const parsed = update;
	for (const property of [
		"title",
		"kind",
		"status",
		"content",
		"locations",
		"rawInput",
		"rawOutput",
		"_meta"
	]) if (Object.prototype.hasOwnProperty.call(parsed, property) && parsed[property] !== void 0) state.values[property] = parsed[property];
	const programmaticName = getStringProperty({
		value: update,
		property: "name"
	}) ?? getStringProperty({
		value: rawUpdate,
		property: "name"
	});
	if (programmaticName != null) state.values.name = programmaticName;
}
function createACPToolCall({ state }) {
	const name = getStringProperty({
		value: state.values,
		property: "name"
	});
	const title = getStringProperty({
		value: state.values,
		property: "title"
	});
	const kind = state.values.kind;
	const status = state.values.status;
	return {
		toolCallId: state.toolCallId,
		...name == null ? {} : { name },
		title: title ?? state.toolName ?? `Tool ${state.toolCallId}`,
		...isACPToolKind(kind) ? { kind } : {},
		...isACPToolCallStatus(status) ? { status } : {},
		...Array.isArray(state.values.content) ? { content: state.values.content } : {},
		...Array.isArray(state.values.locations) ? { locations: state.values.locations } : {},
		...Object.prototype.hasOwnProperty.call(state.values, "rawInput") ? { rawInput: state.values.rawInput } : {},
		...Object.prototype.hasOwnProperty.call(state.values, "rawOutput") ? { rawOutput: state.values.rawOutput } : {},
		...state.values._meta === null || isRecord$6(state.values._meta) ? { _meta: state.values._meta } : {}
	};
}
function isACPToolKind(value) {
	return value === "read" || value === "edit" || value === "delete" || value === "move" || value === "search" || value === "execute" || value === "think" || value === "fetch" || value === "switch_mode" || value === "other";
}
function isACPToolCallStatus(value) {
	return value === "pending" || value === "in_progress" || value === "completed" || value === "failed";
}
function emitFileChanges({ state, emit }) {
	const content = Array.isArray(state.values.content) ? state.values.content : [];
	for (const item of content) {
		if (!isRecord$6(item) || item.type !== "diff") continue;
		const path = getStringProperty({
			value: item,
			property: "path"
		});
		const newText = getStringProperty({
			value: item,
			property: "newText"
		});
		if (path == null || newText == null) continue;
		emitFileChange({
			state,
			emit,
			path,
			event: item.oldText == null ? "create" : "modify"
		});
	}
	if (state.values.kind !== "edit") return;
	const locations = Array.isArray(state.values.locations) ? state.values.locations : [];
	for (const location of locations) {
		const path = getStringProperty({
			value: location,
			property: "path"
		});
		if (path != null) emitFileChange({
			state,
			emit,
			path,
			event: "modify"
		});
	}
}
function emitFileChange({ state, emit, path, event }) {
	if (state.emittedFilePaths.has(path)) return;
	state.emittedFilePaths.add(path);
	emit({
		type: "file-change",
		path,
		event,
		harnessMetadata: { acp: { toolCallId: state.toolCallId } }
	});
}
function createDynamicToolName({ programmaticName, toolCallId }) {
	const normalized = (programmaticName ?? `acp_tool_${toolCallId}`).replace(/[^A-Za-z0-9_-]+/g, "_").replace(/^_+|_+$/g, "").slice(0, 128);
	if (normalized.length === 0) return "acp_tool";
	return /^[A-Za-z_]/.test(normalized) ? normalized : `acp_${normalized}`;
}
function stringifyToolInput({ input }) {
	return JSON.stringify(toSafeJSONValue({
		value: input,
		fallback: {}
	}));
}
function createToolResult({ state }) {
	return toSafeJSONValue({
		value: state.values.rawOutput != null ? state.values.rawOutput : state.values.content != null ? state.values.content : {},
		fallback: {}
	}) ?? {};
}
function toSafeJSONValue({ value, fallback, seen = /* @__PURE__ */ new Set() }) {
	if (value == null) return fallback;
	if (typeof value === "string" || typeof value === "boolean") return value;
	if (typeof value === "number") return Number.isFinite(value) ? value : null;
	if (typeof value === "bigint") return value.toString();
	if (typeof value !== "object") return fallback;
	if (seen.has(value)) return "[Circular]";
	seen.add(value);
	if (Array.isArray(value)) {
		const result = value.map((item) => toSafeJSONValue({
			value: item,
			fallback: null,
			seen
		}));
		seen.delete(value);
		return result;
	}
	const result = Object.create(null);
	try {
		for (const [key, item] of Object.entries(value)) result[key] = toSafeJSONValue({
			value: item,
			fallback: null,
			seen
		});
	} catch {
		seen.delete(value);
		return fallback;
	}
	seen.delete(value);
	return result;
}
function getStringProperty({ value, property }) {
	if (!isRecord$6(value)) return void 0;
	const propertyValue = value[property];
	return typeof propertyValue === "string" ? propertyValue : void 0;
}
function isRecord$6(value) {
	return value != null && typeof value === "object" && !Array.isArray(value);
}
function mapACPUsage({ usage }) {
	if (usage == null) return unknownUsage$2();
	const raw = mapACPUsageMetadata({ usage });
	return {
		inputTokens: {
			total: usage.inputTokens,
			noCache: void 0,
			cacheRead: usage.cachedReadTokens ?? void 0,
			cacheWrite: usage.cachedWriteTokens ?? void 0
		},
		outputTokens: {
			total: usage.outputTokens,
			text: void 0,
			reasoning: usage.thoughtTokens ?? void 0
		},
		raw
	};
}
function mapACPUsageMetadata({ usage }) {
	return {
		totalTokens: usage.totalTokens,
		inputTokens: usage.inputTokens,
		outputTokens: usage.outputTokens,
		...usage.thoughtTokens == null ? {} : { thoughtTokens: usage.thoughtTokens },
		...usage.cachedReadTokens == null ? {} : { cachedReadTokens: usage.cachedReadTokens },
		...usage.cachedWriteTokens == null ? {} : { cachedWriteTokens: usage.cachedWriteTokens }
	};
}
function unknownUsage$2() {
	return {
		inputTokens: {
			total: void 0,
			noCache: void 0,
			cacheRead: void 0,
			cacheWrite: void 0
		},
		outputTokens: {
			total: void 0,
			text: void 0,
			reasoning: void 0
		}
	};
}
//#endregion
//#region src/v1/bridge/canonical-json-fingerprint.ts
function canonicalFingerprint({ value }) {
	return JSON.stringify(canonicalizeJSON({ value }));
}
function canonicalizeJSON({ value }) {
	if (Array.isArray(value)) return value.map((item) => canonicalizeJSON({ value: item }));
	if (value == null || typeof value !== "object") return value;
	const record = value;
	return Object.fromEntries(Object.keys(record).sort().filter((key) => record[key] !== void 0).map((key) => [key, canonicalizeJSON({ value: record[key] })]));
}
//#endregion
//#region src/v1/bridge/merge-observed-tool-call.ts
function mergeObservedToolCall({ previous, update }) {
	return {
		...previous,
		toolCallId: update.toolCallId,
		...(update.name ?? previous?.name) == null ? {} : { name: update.name ?? previous?.name },
		title: update.title ?? previous?.title ?? `Tool ${update.toolCallId}`,
		...update.kind === void 0 ? {} : { kind: update.kind ?? void 0 },
		...update.status === void 0 ? {} : { status: update.status ?? void 0 },
		...update.content === void 0 ? {} : { content: update.content ?? void 0 },
		...update.locations === void 0 ? {} : { locations: update.locations ?? void 0 },
		...update.rawInput === void 0 ? {} : { rawInput: update.rawInput },
		...update.rawOutput === void 0 ? {} : { rawOutput: update.rawOutput },
		...update._meta === void 0 ? {} : { _meta: update._meta }
	};
}
//#endregion
//#region src/v1/bridge/host-tool-correlation.ts
const CORRELATION_WINDOW_MS = 1e3;
const MAX_BUFFERED_UPDATES = 128;
function createHostToolCorrelation({ emitSemanticUpdate, emitRawUpdate, hostToolServerName, hostTools, hostToolCallResolver }) {
	const invocations = /* @__PURE__ */ new Map();
	const candidates = /* @__PURE__ */ new Map();
	const suppressedToolCallIds = /* @__PURE__ */ new Set();
	const releasedToolCallIds = /* @__PURE__ */ new Set();
	const observedToolCalls = /* @__PURE__ */ new Map();
	let nextCandidateOrder = 0;
	let buffered = [];
	let flushTimer;
	let flushHolds = 0;
	let flushPending = false;
	const flush = () => {
		flushPending = false;
		if (flushTimer != null) {
			clearTimeout(flushTimer);
			flushTimer = void 0;
		}
		if (buffered.length === 0) return;
		const updates = buffered;
		buffered = [];
		for (const update of updates) {
			if (isToolUpdate(update.message) && suppressedToolCallIds.has(update.message.update.toolCallId)) continue;
			if (isToolUpdate(update.message)) releasedToolCallIds.add(update.message.update.toolCallId);
			emitSemanticUpdate(update);
		}
		for (const toolCallId of candidates.keys()) if (!suppressedToolCallIds.has(toolCallId)) releasedToolCallIds.add(toolCallId);
		candidates.clear();
	};
	const scheduleFlush = () => {
		if (flushTimer != null) return;
		flushTimer = setTimeout(() => {
			flushTimer = void 0;
			if (flushHolds > 0) {
				flushPending = true;
				return;
			}
			flush();
		}, CORRELATION_WINDOW_MS);
		flushTimer.unref?.();
	};
	const suppressBufferedToolCall = ({ toolCallId }) => {
		suppressedToolCallIds.add(toolCallId);
		candidates.delete(toolCallId);
		buffered = buffered.filter((item) => !isToolUpdate(item.message) || item.message.update.toolCallId !== toolCallId);
	};
	const suppressCandidate = ({ candidate, invocation }) => {
		invocation.toolCallId = candidate.toolCallId;
		suppressBufferedToolCall({ toolCallId: candidate.toolCallId });
		deleteInvocation({
			invocations,
			token: invocation.token
		});
	};
	const suppressToolCallUpdate = ({ toolCallId }) => {
		suppressBufferedToolCall({ toolCallId });
		if (candidates.size === 0) flush();
	};
	const reconcile = () => {
		const orderedInvocations = [...invocations.values()].sort((left, right) => left.order - right.order);
		const orderedCandidates = [...candidates.values()].sort((left, right) => left.order - right.order);
		for (const invocation of orderedInvocations) {
			if (invocation.toolCallId != null) continue;
			const candidate = orderedCandidates.find((item) => candidates.has(item.toolCallId) && hasPortableEvidence({
				candidate: item,
				invocation
			}));
			if (candidate != null) suppressCandidate({
				candidate,
				invocation
			});
		}
		if (candidates.size === 0) flush();
	};
	return {
		update: ({ message, rawUpdate, hostToolCall }) => {
			const preservedUpdate = rawUpdate === void 0 ? message.update : rawUpdate;
			emitRawUpdate({ rawUpdate: preservedUpdate });
			if (!isToolUpdate(message)) {
				if (buffered.length === 0) emitSemanticUpdate({
					message,
					rawUpdate: preservedUpdate
				});
				else {
					buffered.push({
						message,
						rawUpdate: preservedUpdate
					});
					if (buffered.length >= MAX_BUFFERED_UPDATES) flush();
				}
				return;
			}
			const toolCallId = message.update.toolCallId;
			observedToolCalls.set(toolCallId, mergeObservedToolCall({
				previous: observedToolCalls.get(toolCallId),
				update: message.update
			}));
			if (!releasedToolCallIds.has(toolCallId) && hostToolCall != null) suppressToolCallUpdate({ toolCallId });
			if (suppressedToolCallIds.has(toolCallId)) {
				if (isTerminalToolUpdate(message)) {
					suppressedToolCallIds.delete(toolCallId);
					removeInvocationForToolCall({
						invocations,
						toolCallId
					});
				}
				return;
			}
			if (releasedToolCallIds.has(toolCallId)) {
				emitSemanticUpdate({
					message,
					rawUpdate: preservedUpdate
				});
				if (isTerminalToolUpdate(message)) releasedToolCallIds.delete(toolCallId);
				return;
			}
			buffered.push({
				message,
				rawUpdate: preservedUpdate
			});
			const candidate = candidates.get(toolCallId) ?? {
				toolCallId,
				order: ++nextCandidateOrder,
				evidence: []
			};
			candidate.evidence.push(message.update, preservedUpdate);
			candidates.set(toolCallId, candidate);
			const tokenMatch = findTokenInvocation({
				value: preservedUpdate,
				invocations
			});
			if (tokenMatch != null) suppressCandidate({
				candidate,
				invocation: tokenMatch
			});
			reconcile();
			if (buffered.length >= MAX_BUFFERED_UPDATES) flush();
			else if (buffered.length > 0) scheduleFlush();
		},
		registerInvocation: ({ token, serverName, toolName, input, order }) => {
			const invocation = {
				token,
				serverName,
				toolName,
				inputFingerprint: canonicalFingerprint({ value: input }),
				order
			};
			invocations.set(token, invocation);
			invocation.expiryTimer = setTimeout(() => deleteInvocation({
				invocations,
				token
			}), CORRELATION_WINDOW_MS);
			invocation.expiryTimer.unref?.();
			const tokenCandidate = [...candidates.values()].find((candidate) => candidate.evidence.some((value) => containsExactValue({
				value,
				target: token
			})));
			if (tokenCandidate != null) suppressCandidate({
				candidate: tokenCandidate,
				invocation
			});
			reconcile();
		},
		applyHostToolCall: ({ toolCallId, hostToolCall }) => {
			if (hostToolCall == null || releasedToolCallIds.has(toolCallId)) return;
			if (suppressedToolCallIds.has(toolCallId)) return;
			suppressToolCallUpdate({ toolCallId });
		},
		claimHostToolPermission: async ({ toolCall }) => {
			const observedBeforeResolution = observedToolCalls.get(toolCall.toolCallId);
			if (toolCall.status === "completed" || toolCall.status === "failed" || observedBeforeResolution?.status === "completed" || observedBeforeResolution?.status === "failed" || observedBeforeResolution?.rawInput === null) return;
			const [observedHostCall, permissionCall] = await Promise.all([hostToolCallResolver.getResolution({ toolCallId: toolCall.toolCallId }), hostToolCallResolver.resolveToolCall({ toolCall })]);
			const candidate = candidates.get(toolCall.toolCallId);
			const observed = observedToolCalls.get(toolCall.toolCallId);
			if (observed != null && observedHostCall != null) {
				if (hasConflictingHostToolPermission({
					toolCall,
					observed,
					call: observedHostCall,
					permissionCall,
					serverName: hostToolServerName
				})) return;
				suppressToolCallUpdate({ toolCallId: toolCall.toolCallId });
				return observedHostCall;
			}
			const matches = [];
			for (const permission of resolvePermissionHostToolCandidates({
				toolCall,
				permissionCall,
				serverName: hostToolServerName,
				toolNames: hostTools.map((tool) => tool.name)
			})) if (candidate == null ? permission.hasRequestIdentity : hasPortableEvidence({
				candidate,
				invocation: {
					token: "",
					serverName: hostToolServerName,
					toolName: permission.toolName,
					inputFingerprint: canonicalFingerprint({ value: permission.input }),
					order: 0
				}
			})) matches.push({
				toolName: permission.toolName,
				input: permission.input
			});
			if (matches.length !== 1) return void 0;
			suppressToolCallUpdate({ toolCallId: toolCall.toolCallId });
			return matches[0];
		},
		suppressToolCall: suppressToolCallUpdate,
		getToolCall: ({ toolCallId }) => observedToolCalls.get(toolCallId),
		isToolCallReleased: ({ toolCallId }) => releasedToolCallIds.has(toolCallId),
		deferFlush: () => {
			flushHolds += 1;
			let released = false;
			return { release: () => {
				if (released) return;
				released = true;
				flushHolds -= 1;
				if (flushHolds === 0 && flushPending) flush();
			} };
		},
		flush,
		removeInvocation: ({ token }) => {
			deleteInvocation({
				invocations,
				token
			});
		},
		close: () => {
			flush();
			for (const invocation of invocations.values()) if (invocation.expiryTimer != null) clearTimeout(invocation.expiryTimer);
			invocations.clear();
			candidates.clear();
			suppressedToolCallIds.clear();
			releasedToolCallIds.clear();
			observedToolCalls.clear();
		}
	};
}
function hasConflictingHostToolPermission({ toolCall, observed, call, permissionCall, serverName }) {
	if (permissionCall != null) return permissionCall.toolName !== call.toolName || canonicalFingerprint({ value: permissionCall.input }) !== canonicalFingerprint({ value: call.input });
	if (toolCall.name != null && toolCall.name !== observed.name && toolCall.name !== call.toolName && !hasDelimitedPair({
		value: toolCall.name,
		serverName,
		toolName: call.toolName
	})) return true;
	if (toolCall.rawInput === void 0) return false;
	if (!isRecord$5(toolCall.rawInput)) return true;
	const fingerprint = canonicalFingerprint({ value: toolCall.rawInput });
	return fingerprint !== canonicalFingerprint({ value: observed.rawInput }) && fingerprint !== canonicalFingerprint({ value: call.input });
}
function hasPortableEvidence({ candidate, invocation }) {
	let hasServerIdentity = false;
	let hasToolName = false;
	let hasInput = false;
	for (const evidence of candidate.evidence) {
		const metadata = getProperty({
			value: evidence,
			property: "_meta"
		});
		const rawInput = getProperty({
			value: evidence,
			property: "rawInput"
		});
		const programmaticName = getProperty({
			value: evidence,
			property: "name"
		});
		if (programmaticName === invocation.toolName) hasToolName = true;
		if (containsCombinedIdentity({
			value: [metadata, programmaticName],
			serverName: invocation.serverName,
			toolName: invocation.toolName
		})) {
			hasServerIdentity = true;
			hasToolName = true;
		}
		if (containsExactValue({
			value: [metadata, rawInput],
			target: invocation.serverName
		})) hasServerIdentity = true;
		if (programmaticName === invocation.toolName || containsExactValue({
			value: [metadata, rawInput],
			target: invocation.toolName
		})) hasToolName = true;
		if (containsFingerprint({
			value: [metadata, rawInput],
			target: invocation.inputFingerprint
		})) hasInput = true;
	}
	return hasServerIdentity && hasToolName && hasInput;
}
function resolvePermissionHostToolCandidates({ toolCall, permissionCall, serverName, toolNames }) {
	if (permissionCall != null) return [{
		...permissionCall,
		hasRequestIdentity: true
	}];
	const rawInput = toolCall.rawInput;
	if (!isRecord$5(rawInput)) return [];
	return toolNames.map((toolName) => ({
		toolName,
		input: rawInput,
		hasRequestIdentity: containsCombinedIdentity({
			value: [
				getProperty({
					value: toolCall,
					property: "title"
				}),
				getProperty({
					value: toolCall,
					property: "name"
				}),
				getProperty({
					value: toolCall,
					property: "_meta"
				})
			],
			serverName,
			toolName
		})
	}));
}
function containsCombinedIdentity({ value, serverName, toolName }) {
	return containsString({
		value,
		matches: (candidate) => hasDelimitedPair({
			value: candidate,
			serverName,
			toolName
		})
	});
}
function hasDelimitedPair({ value, serverName, toolName }) {
	if (serverName.length === 0 || toolName.length === 0) return false;
	let serverIndex = value.indexOf(serverName);
	while (serverIndex !== -1) {
		const beforeServer = serverIndex === 0 ? void 0 : value[serverIndex - 1];
		const serverHasLeadingBoundary = beforeServer == null || value.slice(0, serverIndex).endsWith("__") || !/[A-Za-z0-9_-]/.test(beforeServer);
		const delimiterStart = serverIndex + serverName.length;
		let toolIndex = delimiterStart;
		while (toolIndex < value.length && !/[A-Za-z0-9-]/.test(value[toolIndex])) toolIndex += 1;
		const toolEnd = toolIndex + toolName.length;
		const afterTool = toolEnd === value.length ? void 0 : value[toolEnd];
		const toolHasTrailingBoundary = afterTool == null || value.startsWith("__", toolEnd) || !/[A-Za-z0-9_-]/.test(afterTool);
		if (serverHasLeadingBoundary && toolIndex > delimiterStart && value.startsWith(toolName, toolIndex) && toolHasTrailingBoundary) return true;
		serverIndex = value.indexOf(serverName, serverIndex + 1);
	}
	return false;
}
function findTokenInvocation({ value, invocations }) {
	for (const invocation of invocations.values()) if (containsExactValue({
		value,
		target: invocation.token
	})) return invocation;
}
function removeInvocationForToolCall({ invocations, toolCallId }) {
	for (const [token, invocation] of invocations) if (invocation.toolCallId === toolCallId) deleteInvocation({
		invocations,
		token
	});
}
function deleteInvocation({ invocations, token }) {
	const invocation = invocations.get(token);
	if (invocation?.expiryTimer != null) clearTimeout(invocation.expiryTimer);
	invocations.delete(token);
}
function isToolUpdate(message) {
	return message.update.sessionUpdate === "tool_call" || message.update.sessionUpdate === "tool_call_update";
}
function containsExactValue({ value, target }) {
	return containsString({
		value,
		matches: (candidate) => candidate === target
	});
}
function containsString({ value, matches }) {
	const seen = /* @__PURE__ */ new Set();
	const visit = (candidate) => {
		if (typeof candidate === "string") return matches(candidate);
		if (candidate == null || typeof candidate !== "object") return false;
		if (seen.has(candidate)) return false;
		seen.add(candidate);
		const values = Array.isArray(candidate) ? candidate : Object.values(candidate);
		for (const item of values) if (visit(item)) return true;
		return false;
	};
	return visit(value);
}
function containsFingerprint({ value, target }) {
	const seen = /* @__PURE__ */ new Set();
	const visit = (candidate) => {
		if (candidate != null && typeof candidate === "object") {
			if (canonicalFingerprint({ value: candidate }) === target) return true;
			if (seen.has(candidate)) return false;
			seen.add(candidate);
			const values = Array.isArray(candidate) ? candidate : Object.values(candidate);
			for (const item of values) if (visit(item)) return true;
		}
		return false;
	};
	return visit(value);
}
function getProperty({ value, property }) {
	if (value == null || typeof value !== "object" || Array.isArray(value)) return;
	return Reflect.get(value, property);
}
function isRecord$5(value) {
	return value != null && typeof value === "object" && !Array.isArray(value);
}
function isTerminalToolUpdate(message) {
	return isToolUpdate(message) && (message.update.status === "completed" || message.update.status === "failed");
}
//#endregion
//#region src/v1/bridge/create-emit-stream-event.ts
function createEmitStreamEvent({ emit, emitToolCallCandidate, builtinTools, hostToolServerName, hostTools, hostToolCallResolver }) {
	const translator = createACPStreamTranslator({
		emit,
		emitToolCallCandidate,
		builtinTools
	});
	const correlation = createHostToolCorrelation({
		emitSemanticUpdate: ({ message, rawUpdate }) => {
			translator.update({
				update: message.update,
				rawUpdate,
				preserveRaw: false
			});
		},
		emitRawUpdate: ({ rawUpdate }) => {
			translator.raw({ rawValue: rawUpdate });
		},
		hostToolServerName,
		hostTools,
		hostToolCallResolver
	});
	return {
		message: ({ message, rawUpdate, hostToolCall }) => {
			if (message.kind === "stop") {
				correlation.close();
				translator.finish(message.response);
				return true;
			}
			correlation.update({
				message,
				rawUpdate,
				hostToolCall
			});
			return false;
		},
		raw: translator.raw,
		close: () => {
			correlation.close();
			translator.close();
		},
		permissionToolCall: ({ toolCall }) => {
			translator.permissionToolCall({ toolCall: {
				sessionUpdate: "tool_call_update",
				...toolCall,
				rawInput: toolCall.rawInput === void 0 ? correlation.getToolCall({ toolCallId: toolCall.toolCallId })?.rawInput : toolCall.rawInput
			} });
		},
		claimHostToolPermission: correlation.claimHostToolPermission,
		applyHostToolCall: correlation.applyHostToolCall,
		hostToolCall: translator.hostToolCall,
		hostToolResult: translator.hostToolResult,
		registerHostToolCorrelationInvocation: correlation.registerInvocation,
		removeHostToolCorrelationInvocation: correlation.removeInvocation,
		suppressToolCall: correlation.suppressToolCall,
		getToolCall: ({ toolCallId }) => correlation.getToolCall({ toolCallId }) ?? translator.getToolCall({ toolCallId }),
		isToolCallReleased: correlation.isToolCallReleased,
		deferFlush: correlation.deferFlush
	};
}
//#endregion
//#region src/v1/bridge/host-tool-call-resolver.ts
function createHostToolCallResolver({ turn, serverName, toolNames }) {
	const snapshots = /* @__PURE__ */ new Map();
	const resolutions = /* @__PURE__ */ new Map();
	let closed = false;
	let resolveClosed;
	const closedPromise = new Promise((resolve) => {
		resolveClosed = () => resolve(void 0);
	});
	const abortedPromise = abortPromise({ abortSignal: turn.abortSignal });
	const request = async ({ toolCall }) => {
		if (closed || turn.abortSignal.aborted) return void 0;
		const requestId = crypto.randomUUID();
		turn.emit({
			type: "acp-host-tool-call-resolution-request",
			requestId,
			toolCall,
			serverName,
			toolNames: [...toolNames]
		});
		const result = await Promise.race([
			turn.requestToolResult(requestId),
			closedPromise,
			abortedPromise
		]);
		if (result == null || closed) return void 0;
		return parseHostToolCall({
			output: result.output,
			toolNames
		});
	};
	return {
		resolveUpdate: ({ update }) => {
			const toolCall = mergeObservedToolCall({
				previous: snapshots.get(update.toolCallId),
				update
			});
			snapshots.set(update.toolCallId, toolCall);
			const resolution = request({ toolCall });
			resolutions.set(update.toolCallId, resolution);
			return resolution;
		},
		resolveToolCall: ({ toolCall }) => request({ toolCall: mergeObservedToolCall({
			previous: void 0,
			update: toolCall
		}) }),
		getResolution: async ({ toolCallId }) => resolutions.get(toolCallId),
		close: () => {
			if (closed) return;
			closed = true;
			resolveClosed();
			snapshots.clear();
			resolutions.clear();
		}
	};
}
function abortPromise({ abortSignal }) {
	if (abortSignal.aborted) return Promise.resolve(void 0);
	return new Promise((resolve) => {
		abortSignal.addEventListener("abort", () => resolve(void 0), { once: true });
	});
}
function parseHostToolCall({ output, toolNames }) {
	if (!isRecord$4(output)) return void 0;
	const hostToolCall = output.hostToolCall;
	if (!isRecord$4(hostToolCall) || typeof hostToolCall.toolName !== "string" || !toolNames.includes(hostToolCall.toolName) || !isRecord$4(hostToolCall.input)) return;
	return {
		toolName: hostToolCall.toolName,
		input: hostToolCall.input
	};
}
function isRecord$4(value) {
	return value != null && typeof value === "object" && !Array.isArray(value);
}
//#endregion
//#region src/v1/bridge/instruction-mapping.ts
const UNSAFE_PATH_SEGMENTS = /* @__PURE__ */ new Set([
	"__proto__",
	"constructor",
	"prototype"
]);
const serializableRecordSchema = z.record(z.string(), z.json());
async function resolveACPInstructionConfiguration({ instructions, instructionMapping, sessionMeta, environment }) {
	const resolvedEnvironment = { ...environment };
	if (instructionMapping == null || instructions == null || instructions.length === 0) return {
		sessionMeta,
		environment: resolvedEnvironment
	};
	if (instructionMapping.type === "filesystem") {
		if (typeof instructionMapping.path !== "string" || instructionMapping.path.trim().length === 0) throw new Error("ACP instruction mapping filesystem path must be a non-empty string.");
		return {
			sessionMeta,
			environment: resolvedEnvironment
		};
	}
	assertSafePath({ path: instructionMapping.path });
	if (instructionMapping.type === "session-meta") return {
		sessionMeta: setStringAtPath({
			record: sessionMeta ?? {},
			path: instructionMapping.path,
			value: instructions
		}),
		environment: resolvedEnvironment
	};
	const serialized = resolvedEnvironment[instructionMapping.variable];
	let configuration = {};
	if (serialized != null && serialized.length > 0) configuration = parseSerializableRecord({
		serialized,
		variable: instructionMapping.variable
	});
	resolvedEnvironment[instructionMapping.variable] = JSON.stringify(setStringAtPath({
		record: configuration,
		path: instructionMapping.path,
		value: instructions
	}));
	return {
		sessionMeta,
		environment: resolvedEnvironment
	};
}
function parseSerializableRecord({ serialized, variable }) {
	try {
		const result = serializableRecordSchema.safeParse(JSON.parse(serialized));
		if (result.success) return result.data;
	} catch {}
	throw new Error(`ACP instruction mapping environment variable ${JSON.stringify(variable)} must contain a JSON object.`);
}
function setStringAtPath({ record, path, value }) {
	const [key, ...remainingPath] = path;
	if (key == null) return { ...record };
	return {
		...record,
		[key]: remainingPath.length === 0 ? value : setStringAtPath({
			record: isRecord$3(record[key]) ? record[key] : {},
			path: remainingPath,
			value
		})
	};
}
function assertSafePath({ path }) {
	if (path.length === 0 || path.some((segment) => segment.length === 0 || UNSAFE_PATH_SEGMENTS.has(segment))) throw new Error("ACP instruction mapping path must contain only safe, non-empty property names.");
}
function isRecord$3(value) {
	return value != null && typeof value === "object" && !Array.isArray(value);
}
//#endregion
//#region src/v1/bridge/host-tool-mcp-server.ts
const VERSION = "1.0.139";
function createHostToolMCPServer({ tools, revision = 1, invoke, onListTools }) {
	let catalog = createCatalog({
		revision,
		tools
	});
	let catalogAcknowledgmentError;
	const server = new Server({
		name: "@ai-sdk/harness-acp-host-tools",
		version: VERSION
	}, { capabilities: { tools: { listChanged: true } } });
	server.setRequestHandler(ListToolsRequestSchema, async () => {
		if (catalogAcknowledgmentError != null) throw catalogAcknowledgmentError;
		const current = catalog;
		if (onListTools != null) setImmediate(() => {
			onListTools({ revision: current.revision }).catch((error) => {
				catalogAcknowledgmentError = error;
			});
		});
		return { tools: current.tools.map(toMCPTool) };
	});
	server.setRequestHandler(CallToolRequestSchema, async (request) => {
		const current = catalog;
		const tool = current.byName.get(request.params.name);
		if (tool == null) throw new McpError(ErrorCode.InvalidParams, `Unknown host tool: ${request.params.name}`);
		const input = request.params.arguments ?? {};
		return toCallToolResult({ result: await invoke({
			toolName: tool.name,
			input,
			catalogRevision: current.revision
		}) });
	});
	return {
		server,
		updateCatalog: async ({ revision: nextRevision, tools: nextTools }) => {
			catalog = createCatalog({
				revision: nextRevision,
				tools: nextTools
			});
			await server.sendToolListChanged();
		}
	};
}
function createCatalog({ revision, tools }) {
	return {
		revision,
		tools: [...tools],
		byName: new Map(tools.map((tool) => [tool.name, tool]))
	};
}
function toMCPTool(tool) {
	return {
		name: tool.name,
		...tool.description == null ? {} : { description: tool.description },
		inputSchema: requireObjectSchema({
			toolName: tool.name,
			schema: tool.inputSchema ?? { type: "object" }
		})
	};
}
function requireObjectSchema({ toolName, schema }) {
	if (schema == null || typeof schema !== "object" || Array.isArray(schema) || Reflect.get(schema, "type") !== void 0 && Reflect.get(schema, "type") !== "object") throw new Error(`Host tool ${toolName} must use an object JSON Schema for MCP.`);
	return schema;
}
function toCallToolResult({ result }) {
	const converted = result.toolResult == null ? void 0 : convertHarnessToolModelOutput({ output: result.toolResult.output });
	return {
		content: converted == null ? [{
			type: "text",
			text: stringifyOutput({ output: result.output })
		}] : converted.content.map((part) => part.type === "text" ? part : {
			type: "image",
			data: part.data,
			mimeType: part.mediaType
		}),
		...result.isError === true || converted?.isError === true ? { isError: true } : {},
		_meta: { "ai-sdk-harness-acp-correlation": result.correlationToken }
	};
}
function stringifyOutput({ output }) {
	if (output === void 0) return "null";
	try {
		return JSON.stringify(output);
	} catch {
		return JSON.stringify({ error: "Host tool output could not be serialized as JSON." });
	}
}
//#endregion
//#region src/v1/bridge/host-tool-mcp-http.ts
const HOST_TOOL_MCP_ENDPOINT_PATH = "/mcp";
function createHostToolMCPHttpEndpoint({ tools, revision, invoke, onListTools }) {
	let catalog = {
		revision,
		tools: [...tools]
	};
	const sessions = /* @__PURE__ */ new Map();
	let closed = false;
	async function openSession({ request, response, body }) {
		const hostToolServer = createHostToolMCPServer({
			tools: catalog.tools,
			revision: catalog.revision,
			invoke,
			onListTools
		});
		const transport = new StreamableHTTPServerTransport({
			sessionIdGenerator: () => randomUUID(),
			onsessioninitialized: (sessionId) => {
				sessions.set(sessionId, {
					transport,
					hostToolServer
				});
			},
			onsessionclosed: (sessionId) => {
				sessions.delete(sessionId);
			}
		});
		transport.onclose = () => {
			const { sessionId } = transport;
			if (sessionId != null) sessions.delete(sessionId);
		};
		await hostToolServer.server.connect(transport);
		await transport.handleRequest(request, response, body);
	}
	return {
		handleRequest: async ({ request, response, body }) => {
			if (closed) {
				respondWithJSONRPCError({
					response,
					status: 503,
					code: -32e3,
					message: "The host tool MCP endpoint is closed."
				});
				return;
			}
			const sessionId = readSessionId({ request });
			if (sessionId != null) {
				const session = sessions.get(sessionId);
				if (session == null) {
					respondWithJSONRPCError({
						response,
						status: 404,
						code: -32001,
						message: "Unknown host tool MCP session."
					});
					return;
				}
				await session.transport.handleRequest(request, response, body);
				return;
			}
			if (request.method !== "POST" || !isInitializeRequest(body)) {
				respondWithJSONRPCError({
					response,
					status: 400,
					code: -32e3,
					message: "Host tool MCP requests without a session id must be an initialize request."
				});
				return;
			}
			await openSession({
				request,
				response,
				body
			});
		},
		updateCatalog: async ({ revision: nextRevision, tools: nextTools }) => {
			catalog = {
				revision: nextRevision,
				tools: [...nextTools]
			};
			await Promise.all([...sessions.values()].map((session) => session.hostToolServer.updateCatalog({
				revision: nextRevision,
				tools: nextTools
			})));
		},
		close: async () => {
			if (closed) return;
			closed = true;
			const live = [...sessions.values()];
			sessions.clear();
			await Promise.all(live.map((session) => session.hostToolServer.server.close()));
		}
	};
}
function readSessionId({ request }) {
	const value = request.headers["mcp-session-id"];
	const sessionId = Array.isArray(value) ? value[0] : value;
	return sessionId == null || sessionId.length === 0 ? void 0 : sessionId;
}
function respondWithJSONRPCError({ response, status, code, message }) {
	response.writeHead(status, { "content-type": "application/json" });
	response.end(JSON.stringify({
		jsonrpc: "2.0",
		error: {
			code,
			message
		},
		id: null
	}));
}
//#endregion
//#region src/v1/bridge/host-tool-relay.ts
async function startHostToolRelay({ tools, serverName, mcpTransport = "stdio", nonTextContentTypes = [] }) {
	const state = {
		tools: [...tools],
		fingerprint: catalogFingerprint({ tools }),
		revision: 1,
		servedRevision: 0,
		closed: false,
		changeWaiters: /* @__PURE__ */ new Set(),
		refreshWaiters: /* @__PURE__ */ new Set()
	};
	const credential = randomBytes(32).toString("hex");
	let activeTurn;
	let invocationOrder = 0;
	let closePromise;
	const mcpEndpoint = mcpTransport === "http" ? createHostToolMCPHttpEndpoint({
		tools: state.tools,
		revision: state.revision,
		invoke: ({ toolName, input, catalogRevision }) => handleInvocation({
			body: {
				requestId: randomUUID(),
				toolName,
				input,
				catalogRevision
			},
			state,
			serverName,
			nonTextContentTypes,
			turn: activeTurn,
			nextInvocationOrder: () => ++invocationOrder
		}),
		onListTools: async ({ revision }) => {
			acknowledgeCatalog({
				state,
				revision
			});
		}
	}) : void 0;
	const server = createServer(async (request, response) => {
		try {
			if (mcpEndpoint != null && request.url === "/mcp") {
				if (!credentialsMatch({
					expected: credential,
					actual: request.headers.authorization
				})) throw new RelayRequestError({
					status: 401,
					message: "Invalid host tool relay credential."
				});
				await mcpEndpoint.handleRequest({
					request,
					response,
					...request.method === "POST" ? { body: await readJSONBody({ request }) } : {}
				});
				return;
			}
			const result = await handleRequest({
				request,
				credential,
				state,
				serverName,
				nonTextContentTypes,
				turn: activeTurn,
				nextInvocationOrder: () => ++invocationOrder
			});
			response.writeHead(200, { "content-type": "application/json" });
			response.end(JSON.stringify(result));
		} catch (error) {
			if (response.headersSent) {
				response.end();
				return;
			}
			const status = error instanceof RelayRequestError ? error.status : 500;
			response.writeHead(status, { "content-type": "application/json" });
			response.end(JSON.stringify({ error: error instanceof Error ? error.message : String(error) }));
		}
	});
	await listen({ server });
	const address = server.address();
	return {
		url: `http://127.0.0.1:${address.port}/invoke`,
		...mcpEndpoint == null ? {} : { mcpUrl: `http://127.0.0.1:${address.port}${HOST_TOOL_MCP_ENDPOINT_PATH}` },
		credential,
		bindTurn: ({ turn }) => {
			if (activeTurn != null && activeTurn !== turn) throw new Error("A host tool relay turn is already active.");
			activeTurn = turn;
		},
		unbindTurn: ({ turn }) => {
			if (activeTurn === turn) activeTurn = void 0;
		},
		updateCatalog: ({ tools: nextTools }) => {
			const fingerprint = catalogFingerprint({ tools: nextTools });
			if (fingerprint === state.fingerprint) return {
				changed: false,
				revision: state.revision
			};
			state.tools = [...nextTools];
			state.fingerprint = fingerprint;
			state.revision += 1;
			resolveCatalogChanges({ state });
			mcpEndpoint?.updateCatalog({
				revision: state.revision,
				tools: state.tools
			});
			return {
				changed: true,
				revision: state.revision
			};
		},
		waitForCatalogRefresh: ({ revision, timeoutMs }) => waitForCatalogRefresh({
			state,
			revision,
			timeoutMs
		}),
		close: () => {
			if (closePromise != null) return closePromise;
			state.closed = true;
			resolveCatalogChanges({ state });
			resolveRefreshWaiters({
				state,
				closing: true
			});
			closePromise = (async () => {
				await mcpEndpoint?.close();
				await closeServer({ server });
			})();
			return closePromise;
		}
	};
}
async function handleRequest({ request, credential, state, serverName, nonTextContentTypes, turn, nextInvocationOrder }) {
	if (request.method !== "POST") throw new RelayRequestError({
		status: 404,
		message: "Unknown host tool relay endpoint."
	});
	if (!credentialsMatch({
		expected: credential,
		actual: request.headers.authorization
	})) throw new RelayRequestError({
		status: 401,
		message: "Invalid host tool relay credential."
	});
	const body = await readJSONBody({ request });
	if (request.url === "/catalog/next") return handleCatalogNext({
		body,
		state
	});
	if (request.url === "/catalog/seen") return handleCatalogSeen({
		body,
		state
	});
	if (request.url === "/invoke") return handleInvocation({
		body,
		state,
		serverName,
		nonTextContentTypes,
		turn,
		nextInvocationOrder
	});
	throw new RelayRequestError({
		status: 404,
		message: "Unknown host tool relay endpoint."
	});
}
async function handleCatalogNext({ body, state }) {
	if (!isRecord$2(body) || !Number.isSafeInteger(body.afterRevision) || body.afterRevision < 0) throw new RelayRequestError({
		status: 400,
		message: "Invalid host tool catalog poll request."
	});
	const afterRevision = body.afterRevision;
	if (!state.closed && afterRevision >= state.revision) await waitForCatalogChange({ state });
	if (state.closed) return {
		closed: true,
		revision: state.revision
	};
	return afterRevision < state.revision ? {
		revision: state.revision,
		tools: state.tools
	} : { revision: state.revision };
}
function handleCatalogSeen({ body, state }) {
	if (!isRecord$2(body) || !Number.isSafeInteger(body.revision) || body.revision < 1 || body.revision > state.revision) throw new RelayRequestError({
		status: 400,
		message: "Invalid host tool catalog acknowledgment."
	});
	acknowledgeCatalog({
		state,
		revision: body.revision
	});
	return { acknowledged: true };
}
function acknowledgeCatalog({ state, revision }) {
	state.servedRevision = Math.max(state.servedRevision, revision);
	resolveRefreshWaiters({
		state,
		closing: false
	});
}
async function handleInvocation({ body, state, serverName, nonTextContentTypes, turn, nextInvocationOrder }) {
	if (turn == null) throw new RelayRequestError({
		status: 409,
		message: "No ACP prompt turn is active."
	});
	if (!isRecord$2(body) || typeof body.requestId !== "string" || typeof body.toolName !== "string" || !isRecord$2(body.input) || !Number.isSafeInteger(body.catalogRevision)) throw new RelayRequestError({
		status: 400,
		message: "Invalid host tool relay request."
	});
	if (body.catalogRevision !== state.revision) throw new RelayRequestError({
		status: 409,
		message: `Host tool ${body.toolName} was invoked from stale catalog revision ${body.catalogRevision}; the active revision is ${state.revision}.`
	});
	const tool = state.tools.find((item) => item.name === body.toolName);
	if (tool == null) throw new RelayRequestError({
		status: 404,
		message: `Host tool ${body.toolName} is not active in catalog revision ${state.revision}.`
	});
	if (!await turn.waitForToolCallAuthorization({
		toolName: tool.name,
		input: body.input
	})) throw new RelayRequestError({
		status: 401,
		message: "Unauthorized host tool relay request."
	});
	const correlationToken = randomBytes(32).toString("hex");
	turn.registerCorrelationInvocation({
		token: correlationToken,
		serverName,
		toolName: tool.name,
		input: body.input,
		order: nextInvocationOrder()
	});
	turn.emitToolCall({
		toolCallId: body.requestId,
		toolName: tool.name,
		input: body.input
	});
	let result;
	try {
		result = await turn.requestToolResult(body.requestId);
	} catch (error) {
		turn.removeCorrelationInvocation({ token: correlationToken });
		throw error;
	}
	let toolResult = result.toolResult;
	if (toolResult?.output.type === "content" && !nonTextContentTypes.includes("image")) {
		const original = toolResult.output.value;
		const value = original.filter((part) => !(part.type === "file" && part.mediaType.startsWith("image/")));
		if (value.length !== original.length) {
			toolResult = {
				...toolResult,
				output: {
					...toolResult.output,
					value
				}
			};
			turn.emitWarning({ message: `Image content in tool model output for '${tool.name}' was omitted because this ACP harness does not declare image support.` });
		}
	}
	turn.emitToolResult({
		toolCallId: body.requestId,
		toolName: tool.name,
		output: result.output,
		...result.isError ? { isError: true } : {}
	});
	return {
		output: result.output,
		...toolResult == null ? {} : { toolResult },
		...result.isError ? { isError: true } : {},
		correlationToken
	};
}
function waitForCatalogChange({ state }) {
	let changeWaiter;
	const change = new Promise((resolve) => {
		changeWaiter = resolve;
		state.changeWaiters.add(changeWaiter);
	});
	let timer;
	const timeout = new Promise((resolve) => {
		timer = setTimeout(resolve, 2e4);
		timer.unref?.();
	});
	return Promise.race([change, timeout]).finally(() => {
		state.changeWaiters.delete(changeWaiter);
		if (timer != null) clearTimeout(timer);
	});
}
function resolveCatalogChanges({ state }) {
	for (const resolve of [...state.changeWaiters]) resolve();
}
function waitForCatalogRefresh({ state, revision, timeoutMs }) {
	if (state.servedRevision >= revision) return Promise.resolve(true);
	if (state.closed) return Promise.resolve(false);
	let waiter;
	const refresh = new Promise((resolve) => {
		waiter = {
			revision,
			resolve
		};
		state.refreshWaiters.add(waiter);
	});
	let timer;
	const timeout = new Promise((resolve) => {
		timer = setTimeout(() => resolve(false), timeoutMs);
		timer.unref?.();
	});
	return Promise.race([refresh, timeout]).finally(() => {
		state.refreshWaiters.delete(waiter);
		if (timer != null) clearTimeout(timer);
	});
}
function resolveRefreshWaiters({ state, closing }) {
	for (const waiter of [...state.refreshWaiters]) if (closing || state.servedRevision >= waiter.revision) waiter.resolve(!closing);
}
function catalogFingerprint({ tools }) {
	return canonicalFingerprint({ value: tools });
}
async function readJSONBody({ request }) {
	const chunks = [];
	let size = 0;
	for await (const chunk of request) {
		const buffer = Buffer.isBuffer(chunk) ? chunk : Buffer.from(chunk);
		size += buffer.length;
		if (size > 16777216) throw new RelayRequestError({
			status: 413,
			message: "Host tool relay request is too large."
		});
		chunks.push(buffer);
	}
	const text = Buffer.concat(chunks).toString("utf8");
	try {
		return await new Response(text, { headers: { "content-type": "application/json" } }).json();
	} catch {
		throw new RelayRequestError({
			status: 400,
			message: "Host tool relay request is not valid JSON."
		});
	}
}
function credentialsMatch({ expected, actual }) {
	const expectedValue = Buffer.from(`Bearer ${expected}`);
	const actualValue = Buffer.from(actual ?? "");
	return expectedValue.length === actualValue.length && timingSafeEqual(expectedValue, actualValue);
}
function listen({ server }) {
	return new Promise((resolve, reject) => {
		server.once("error", reject);
		server.listen(0, "127.0.0.1", () => {
			server.off("error", reject);
			resolve();
		});
	});
}
function closeServer({ server }) {
	return new Promise((resolve, reject) => {
		server.close((error) => {
			if (error == null) resolve();
			else reject(error);
		});
	});
}
function isRecord$2(value) {
	return value != null && typeof value === "object" && !Array.isArray(value);
}
var RelayRequestError = class extends Error {
	constructor({ status, message }) {
		super(message);
		this.name = "HostToolRelayRequestError";
		this.status = status;
	}
};
//#endregion
//#region src/v1/bridge/host-tool-relay-authorization.ts
const DEFAULT_AUTHORIZATION_WAIT_MS = 1e4;
function createHostToolRelayAuthorization({ ttlMs = DEFAULT_AUTHORIZATION_WAIT_MS } = {}) {
	const observedCalls = /* @__PURE__ */ new Map();
	const authorizations = /* @__PURE__ */ new Map();
	const pendingRequests = [];
	let closed = false;
	const authorizeCall = ({ toolCallId, call, observed }) => {
		const key = callKey(call);
		authorizations.set(toolCallId, key);
		const pendingIndex = pendingRequests.findIndex((request) => request.key === key);
		if (pendingIndex !== -1) {
			const [pending] = pendingRequests.splice(pendingIndex, 1);
			clearTimeout(pending.timeout);
			authorizations.delete(toolCallId);
			observed.consumed = true;
			pending.resolve(true);
		}
	};
	const observe = ({ toolCall, hostToolCall }) => {
		if (closed) return;
		const previous = observedCalls.get(toolCall.toolCallId);
		if (previous?.consumed || previous?.terminal) return;
		const merged = mergeObservedToolCall({
			previous: previous?.toolCall,
			update: toolCall
		});
		const permissionCall = toolCall.name == null && toolCall.rawInput === void 0 && toolCall._meta === void 0 ? previous?.permissionCall : void 0;
		const observed = {
			toolCall: merged,
			permissionCall,
			consumed: false,
			terminal: merged.status === "completed" || merged.status === "failed"
		};
		observedCalls.set(toolCall.toolCallId, observed);
		if (observed.terminal) {
			authorizations.delete(toolCall.toolCallId);
			return;
		}
		const call = permissionCall ?? hostToolCall;
		if (call == null) {
			authorizations.delete(toolCall.toolCallId);
			return;
		}
		authorizeCall({
			toolCallId: toolCall.toolCallId,
			call,
			observed
		});
	};
	return {
		observeUpdate: ({ update, hostToolCall }) => {
			if (update.sessionUpdate === "tool_call" || update.sessionUpdate === "tool_call_update") observe({
				toolCall: update,
				hostToolCall
			});
		},
		authorizePermission: ({ toolCallId, call }) => {
			if (closed) return;
			const previous = observedCalls.get(toolCallId);
			if (previous?.consumed || previous?.terminal) return;
			const observed = {
				toolCall: previous?.toolCall,
				permissionCall: call,
				consumed: false,
				terminal: false
			};
			observedCalls.set(toolCallId, observed);
			authorizeCall({
				toolCallId,
				call,
				observed
			});
		},
		waitForToolCallAuthorization: ({ toolName, input }) => {
			if (closed) return Promise.resolve(false);
			const key = callKey({
				toolName,
				input
			});
			for (const [toolCallId, authorizationKey] of authorizations) {
				if (authorizationKey !== key) continue;
				authorizations.delete(toolCallId);
				observedCalls.get(toolCallId).consumed = true;
				return Promise.resolve(true);
			}
			return new Promise((resolve) => {
				const pending = {
					key,
					timeout: setTimeout(() => {
						const index = pendingRequests.indexOf(pending);
						if (index !== -1) pendingRequests.splice(index, 1);
						resolve(false);
					}, ttlMs),
					resolve
				};
				pendingRequests.push(pending);
			});
		},
		close: () => {
			if (closed) return;
			closed = true;
			observedCalls.clear();
			authorizations.clear();
			for (const request of pendingRequests.splice(0)) {
				clearTimeout(request.timeout);
				request.resolve(false);
			}
		}
	};
}
function callKey({ toolName, input }) {
	return `${toolName}\0${canonicalFingerprint({ value: input })}`;
}
//#endregion
//#region src/v1/bridge/host-tool-mcp-definition.ts
function createHostToolMcpServerDefinition({ mcpTransport, relay, serverName, catalogPath, initialization, harnessId }) {
	if (mcpTransport === "stdio") return {
		name: serverName,
		command: execPath,
		args: [fileURLToPath(new URL("./host-tool-mcp.mjs", import.meta.url))],
		env: [
			{
				name: "AI_SDK_ACP_HOST_TOOLS_FILE",
				value: catalogPath
			},
			{
				name: "AI_SDK_ACP_HOST_TOOL_RELAY_URL",
				value: relay.url
			},
			{
				name: "AI_SDK_ACP_HOST_TOOL_RELAY_CREDENTIAL",
				value: relay.credential
			}
		]
	};
	if (initialization.agentCapabilities?.mcpCapabilities?.http !== true) throw new HarnessBridgeCapabilityUnsupportedError({
		harnessId,
		message: "This harness exposes host tools through an HTTP MCP server, but the ACP agent does not advertise support for HTTP MCP servers."
	});
	if (relay.mcpUrl == null) throw new Error("The host tool MCP HTTP endpoint is unavailable.");
	return {
		type: "http",
		name: serverName,
		url: relay.mcpUrl,
		headers: [{
			name: "Authorization",
			value: `Bearer ${relay.credential}`
		}]
	};
}
//#endregion
//#region src/v1/bridge/refresh-host-tool-catalog.ts
async function promptAndRefreshInitialHostToolCatalog({ startPrompt, relay, tools, harnessId, timeoutMs }) {
	startPrompt();
	await refreshHostToolCatalog({
		relay,
		tools,
		harnessId,
		timeoutMs
	});
}
async function refreshHostToolCatalog({ relay, tools, harnessId, timeoutMs }) {
	const catalog = relay.updateCatalog({ tools });
	if (!catalog.changed && tools.length === 0) return;
	if (await relay.waitForCatalogRefresh({
		revision: catalog.revision,
		timeoutMs
	})) return;
	throw new HarnessBridgeCapabilityUnsupportedError({
		harnessId,
		message: `The ACP agent did not load the active harness-owned MCP tool catalog to revision ${catalog.revision} before the next prompt, so host tools cannot be exposed safely.`
	});
}
//#endregion
//#region src/v1/bridge/permission-locations.ts
async function areACPToolLocationsTrusted({ toolCall, workDir }) {
	const locations = toolCall.locations;
	if (locations == null || locations.length === 0) return toolCall.kind === "think" || toolCall.kind === "fetch";
	try {
		const canonicalWorkDir = await realpath(workDir);
		for (const location of locations) {
			if (typeof location.path !== "string" || location.path.length === 0 || location.path !== location.path.trim() || location.path === "~" || location.path.startsWith("~/")) return false;
			const absolutePath = path.posix.isAbsolute(location.path) ? location.path : `${workDir}/${location.path}`;
			for (const candidatePath of [absolutePath, path.posix.normalize(absolutePath)]) if (!isInsidePath(canonicalWorkDir, await resolvePermissionPath(candidatePath))) return false;
		}
		return true;
	} catch {
		return false;
	}
}
async function areACPToolWriteLocationsProtected({ toolCall, workDir, writeProtectedPaths }) {
	const paths = (toolCall.locations ?? []).map((location) => location.path);
	if (paths.length === 0 || !paths.every((value) => typeof value === "string" && value.trim().length > 0)) return true;
	return isWriteProtectedPath({
		workDir,
		paths,
		writeProtectedPaths
	});
}
async function resolvePermissionPath(inputPath) {
	let existingPath = inputPath;
	const missingSegments = [];
	while (!await entryExists(existingPath)) {
		const parent = path.posix.dirname(existingPath);
		const segment = path.posix.basename(existingPath);
		if (parent === existingPath || segment === ".." || segment === ".") throw new Error(`Unable to resolve path ${JSON.stringify(inputPath)}.`);
		missingSegments.unshift(segment);
		existingPath = parent;
	}
	return path.posix.join(await realpath(existingPath), ...missingSegments);
}
async function entryExists(entryPath) {
	try {
		await lstat(entryPath);
		return true;
	} catch (error) {
		if (error != null && typeof error === "object" && "code" in error && error.code === "ENOENT") return false;
		throw error;
	}
}
function isInsidePath(parent, candidate) {
	const relative = path.posix.relative(parent, candidate);
	return relative === "" || relative !== ".." && !relative.startsWith("../") && !path.posix.isAbsolute(relative);
}
//#endregion
//#region src/v1/bridge/permission-controller.ts
const ACP_BUILTIN_WRITE_PROTECTED_PATHS = [".agents/skills"];
let permissionRequestCounter = 0;
function createACPPermissionController({ turn, sessionId, workDir, permissionMode, hasPermissionModeMapping, writeProtectedPaths, emitToolCall, claimHostToolPermission, onHostToolPermissionAllowed }) {
	const pendingPermissions = /* @__PURE__ */ new Map();
	let cancellationGeneration = 0;
	const effectiveWriteProtectedPaths = [...ACP_BUILTIN_WRITE_PROTECTED_PATHS, ...writeProtectedPaths ?? []];
	return {
		async requestPermission(request) {
			if (request.sessionId !== sessionId) {
				turn.emitWarning({ message: `ACP permission request for session ${JSON.stringify(request.sessionId)} was cancelled because the active session is ${JSON.stringify(sessionId)}.` });
				return cancelled();
			}
			const allowOnce = request.options.find((option) => option.kind === "allow_once");
			const rejectOnce = request.options.find((option) => option.kind === "reject_once");
			if (allowOnce == null || rejectOnce == null) {
				const missing = [...allowOnce == null ? ["allow_once"] : [], ...rejectOnce == null ? ["reject_once"] : []];
				turn.emitWarning({ message: `ACP permission request for tool call ${JSON.stringify(request.toolCall.toolCallId)} was cancelled because it did not advertise ${missing.join(" and ")}.` });
				return cancelled();
			}
			const generation = cancellationGeneration;
			const call = await claimHostToolPermission({ toolCall: request.toolCall });
			if (generation !== cancellationGeneration) return cancelled();
			if (call != null) {
				onHostToolPermissionAllowed?.({
					toolCallId: request.toolCall.toolCallId,
					call
				});
				return { outcome: {
					outcome: "selected",
					optionId: allowOnce.optionId
				} };
			}
			const autoApprove = !hasPermissionModeMapping && shouldAutoApprove({
				permissionMode,
				kind: request.toolCall.kind
			}) && (permissionMode === "allow-all" || await areACPToolLocationsTrusted({
				toolCall: request.toolCall,
				workDir
			}) && !(isWriteKind({ kind: request.toolCall.kind }) && await areACPToolWriteLocationsProtected({
				toolCall: request.toolCall,
				workDir,
				writeProtectedPaths: effectiveWriteProtectedPaths
			})));
			if (generation !== cancellationGeneration) return cancelled();
			if (autoApprove) return { outcome: {
				outcome: "selected",
				optionId: allowOnce.optionId
			} };
			const approvalId = `acp-permission-${++permissionRequestCounter}`;
			let cancelPermission;
			const cancellation = new Promise((resolve) => {
				cancelPermission = () => resolve(void 0);
			});
			pendingPermissions.set(approvalId, { cancel: cancelPermission });
			const approval = turn.requestToolApproval(approvalId);
			emitToolCall({ toolCall: request.toolCall });
			turn.emit({
				type: "tool-approval-request",
				approvalId,
				toolCallId: request.toolCall.toolCallId
			});
			turn.emit({
				type: "finish-step",
				finishReason: {
					unified: "tool-calls",
					raw: "host-input"
				},
				usage: unknownUsage$1(),
				harnessMetadata: { acp: { inferredStep: true } }
			});
			try {
				const response = await Promise.race([approval, cancellation]);
				if (response == null) return cancelled();
				return { outcome: {
					outcome: "selected",
					optionId: response.approved ? allowOnce.optionId : rejectOnce.optionId
				} };
			} finally {
				pendingPermissions.delete(approvalId);
			}
		},
		cancelAll() {
			cancellationGeneration += 1;
			for (const pending of pendingPermissions.values()) pending.cancel();
			pendingPermissions.clear();
		}
	};
}
function shouldAutoApprove({ permissionMode, kind }) {
	if (permissionMode === "allow-all") return true;
	if (kind === "read" || kind === "search" || kind === "think" || kind === "fetch") return true;
	return permissionMode === "allow-edits" && (kind === "edit" || kind === "delete" || kind === "move");
}
function isWriteKind({ kind }) {
	return kind === "edit" || kind === "delete" || kind === "move";
}
function cancelled() {
	return { outcome: { outcome: "cancelled" } };
}
function unknownUsage$1() {
	return {
		inputTokens: {
			total: void 0,
			noCache: void 0,
			cacheRead: void 0,
			cacheWrite: void 0
		},
		outputTokens: {
			total: void 0,
			text: void 0,
			reasoning: void 0
		}
	};
}
//#endregion
//#region src/v1/bridge/permission-mode.ts
const PERMISSION_MODES = [
	"allow-reads",
	"allow-edits",
	"allow-all"
];
async function configureACPPermissionMode({ agent, sessionId, sessionConfiguration, permissionModeMapping, permissionMode, harnessId }) {
	const target = permissionModeMapping[permissionMode];
	if (target == null) throw unsupported({
		harnessId,
		message: `Permission mode ${JSON.stringify(permissionMode)} is not supported by this ACP harness.` + (permissionModeMapping["allow-all"] == null ? "" : ` Use permissionMode: 'allow-all'.`)
	});
	for (const mappedPermissionMode of PERMISSION_MODES) {
		const mappedTarget = permissionModeMapping[mappedPermissionMode];
		if (mappedTarget != null) validateTarget({
			target: mappedTarget,
			permissionMode: mappedPermissionMode,
			sessionConfiguration,
			harnessId
		});
	}
	if (target.type === "session-mode") {
		await agent.request(acp.methods.agent.session.setMode, {
			sessionId,
			modeId: target.modeId
		});
		return;
	}
	await agent.request(acp.methods.agent.session.setConfigOption, {
		sessionId,
		configId: target.configId,
		value: target.value,
		...typeof target.value === "boolean" ? { type: "boolean" } : {}
	});
}
function validateTarget({ target, permissionMode, sessionConfiguration, harnessId }) {
	if (target.type === "session-mode") {
		const availableModeIds = sessionConfiguration.modes?.availableModes.map((mode) => mode.id) ?? [];
		if (!availableModeIds.includes(target.modeId)) throw unsupported({
			harnessId,
			message: `ACP permission mapping for ${JSON.stringify(permissionMode)} requires session mode ${JSON.stringify(target.modeId)}, but the agent advertised ${formatChoices({ values: availableModeIds })}.`
		});
		return;
	}
	const configOption = sessionConfiguration.configOptions?.find((option) => option.id === target.configId);
	if (configOption == null) {
		const availableConfigIds = sessionConfiguration.configOptions?.map((option) => option.id) ?? [];
		throw unsupported({
			harnessId,
			message: `ACP permission mapping for ${JSON.stringify(permissionMode)} requires session configuration ${JSON.stringify(target.configId)}, but the agent advertised ${formatChoices({ values: availableConfigIds })}.`
		});
	}
	if (configOption.type === "boolean") {
		if (typeof target.value !== "boolean") throw unsupported({
			harnessId,
			message: `ACP permission mapping for ${JSON.stringify(permissionMode)} assigns string value ${JSON.stringify(target.value)} to boolean session configuration ${JSON.stringify(target.configId)}.`
		});
		return;
	}
	if (typeof target.value !== "string") throw unsupported({
		harnessId,
		message: `ACP permission mapping for ${JSON.stringify(permissionMode)} assigns boolean value ${JSON.stringify(target.value)} to select session configuration ${JSON.stringify(target.configId)}.`
	});
	const availableValues = configOption.options.flatMap((option) => "options" in option ? option.options.map((value) => value.value) : [option.value]);
	if (!availableValues.includes(target.value)) throw unsupported({
		harnessId,
		message: `ACP permission mapping for ${JSON.stringify(permissionMode)} requires value ${JSON.stringify(target.value)} for session configuration ${JSON.stringify(target.configId)}, but the agent advertised ${formatChoices({ values: availableValues })}.`
	});
}
function formatChoices({ values }) {
	return values.length === 0 ? "no matching choices" : values.map((value) => JSON.stringify(value)).join(", ");
}
function unsupported({ harnessId, message }) {
	return new HarnessBridgeCapabilityUnsupportedError({
		harnessId,
		message
	});
}
//#endregion
//#region src/v1/bridge/resolve-acp-model-id.ts
/**
* Reads the model an ACP agent reports as currently selected for a session.
*
* `sessionState` is a raw `session/new`, `session/load`, `session/resume`,
* `session/set_config_option`, or `session/set_model` response, or a
* `config_option_update` session update. It is read without schema parsing
* because some agents (GitHub Copilot, Grok Build) report the model through
* the non-standard `models.currentModelId` field, which the ACP SDK types do
* not include.
*/
function resolveACPModelId({ sessionState, modelMapping }) {
	if (!isRecord$1(sessionState)) return void 0;
	const fromConfigOption = () => {
		const configOptions = Array.isArray(sessionState.configOptions) ? sessionState.configOptions.filter(isRecord$1) : [];
		return nonEmptyString(((modelMapping?.type === "session-config-option" ? configOptions.find((candidate) => candidate.id === modelMapping.path) : void 0) ?? configOptions.find((candidate) => candidate.category === "model"))?.currentValue);
	};
	const fromSessionModel = () => isRecord$1(sessionState.models) ? nonEmptyString(sessionState.models.currentModelId) : void 0;
	return modelMapping?.type === "session-model" ? fromSessionModel() ?? fromConfigOption() : fromConfigOption() ?? fromSessionModel();
}
function nonEmptyString(value) {
	return typeof value === "string" && value.length > 0 ? value : void 0;
}
function isRecord$1(value) {
	return value != null && typeof value === "object" && !Array.isArray(value);
}
//#endregion
//#region src/v1/bridge/model-mapping.ts
/**
* Applies the requested model to the ACP session and returns the model the
* agent reports as selected afterwards, falling back to the requested model
* when the agent's response does not report one. Returns `undefined` when no
* model is requested.
*/
async function configureACPModel({ agent, sessionId, model, mapping }) {
	if (model == null) return void 0;
	if (mapping == null) throw new Error("ACP model mapping is required when a model is set.");
	if (mapping.type === "session-model") return resolveACPModelId({
		sessionState: await agent.request("session/set_model", {
			sessionId,
			[mapping.path]: model
		}),
		modelMapping: mapping
	}) ?? model;
	return resolveACPModelId({
		sessionState: await agent.request(acp.methods.agent.session.setConfigOption, {
			sessionId,
			configId: mapping.path,
			value: model
		}),
		modelMapping: mapping
	}) ?? model;
}
//#endregion
//#region src/v1/bridge/recovered-session.ts
function assertACPResumeCapability({ initialization, harnessId }) {
	const sessionCapabilities = initialization.agentCapabilities?.sessionCapabilities;
	if (sessionCapabilities?.resume == null || sessionCapabilities.resume === false) throw new HarnessBridgeCapabilityUnsupportedError({
		harnessId,
		message: "ACP process-loss rerun requires the agent to advertise sessionCapabilities.resume; a fresh unrelated ACP session will not be created."
	});
}
function createACPRecoveredSession({ agent, sessionId, restorationResponse, updates }) {
	let disposed = false;
	return {
		sessionId,
		newSessionResponse: {
			sessionId,
			...restorationResponse
		},
		prompt: async (prompt) => {
			if (disposed) throw new Error("Recovered ACP session is disposed.");
			updates.clearErrors();
			const response = agent.request(acp.methods.agent.session.prompt, {
				sessionId,
				prompt
			});
			response.then((value) => {
				updates.enqueue({
					kind: "stop",
					response: value,
					stopReason: value.stopReason
				});
			}, (error) => updates.reject(error));
			return response;
		},
		promptWithMeta: async ({ prompt, meta }) => {
			if (disposed) throw new Error("Recovered ACP session is disposed.");
			updates.clearErrors();
			const response = agent.request(acp.methods.agent.session.prompt, {
				sessionId,
				prompt,
				_meta: meta
			});
			response.then((value) => {
				updates.enqueue({
					kind: "stop",
					response: value,
					stopReason: value.stopReason
				});
			}, (error) => updates.reject(error));
			return response;
		},
		nextUpdate: () => updates.next(),
		dispose: () => {
			if (disposed) return;
			disposed = true;
			updates.fail(/* @__PURE__ */ new Error("Recovered ACP session disposed."));
		}
	};
}
function createACPRecoveredSessionUpdates() {
	const values = [];
	const waiters = [];
	let failure;
	let failed = false;
	return {
		enqueue(value) {
			if (failed) return;
			const waiter = waiters.shift();
			if (waiter == null) values.push({
				type: "value",
				value
			});
			else waiter.resolve(value);
		},
		reject(error) {
			if (failed) return;
			const waiter = waiters.shift();
			if (waiter == null) values.push({
				type: "error",
				error
			});
			else waiter.reject(error);
		},
		clearErrors() {
			for (let index = values.length - 1; index >= 0; index--) if (values[index]?.type === "error") values.splice(index, 1);
		},
		fail(error) {
			if (failed) return;
			failed = true;
			failure = error;
			for (const waiter of waiters.splice(0)) waiter.reject(error);
		},
		next() {
			const entry = values.shift();
			if (entry?.type === "value") return Promise.resolve(entry.value);
			if (entry?.type === "error") return Promise.reject(entry.error instanceof Error ? entry.error : /* @__PURE__ */ new Error("Recovered ACP session update failed."));
			if (failed) return Promise.reject(failure instanceof Error ? failure : /* @__PURE__ */ new Error("Recovered ACP session update stream failed."));
			return new Promise((resolve, reject) => {
				waiters.push({
					resolve,
					reject
				});
			});
		}
	};
}
//#endregion
//#region src/v1/bridge/session-lifecycle.ts
function resolveACPSessionRestorationMethod({ initialization, harnessId }) {
	const sessionCapabilities = initialization.agentCapabilities?.sessionCapabilities;
	if (sessionCapabilities?.resume != null && sessionCapabilities.resume !== false) return "resume";
	if (initialization.agentCapabilities?.loadSession === true) return "load";
	throw new HarnessBridgeCapabilityUnsupportedError({
		harnessId,
		message: "Cold ACP session restoration requires the agent to advertise sessionCapabilities.resume or loadSession; a fresh unrelated ACP session will not be created."
	});
}
async function restoreACPBridgeSession({ agent, initialization, sessionId, cwd, mcpServers, meta, harnessId, setHistoricalUpdatesSuppressed, discardCapturedHistory }) {
	const method = resolveACPSessionRestorationMethod({
		initialization,
		harnessId
	});
	setHistoricalUpdatesSuppressed({ suppressed: true });
	try {
		const request = {
			sessionId,
			cwd,
			mcpServers: [...mcpServers],
			...meta == null ? {} : { _meta: meta }
		};
		const response = method === "resume" ? await agent.request(acp.methods.agent.session.resume, request) : await agent.request(acp.methods.agent.session.load, request);
		discardCapturedHistory();
		return {
			method,
			response
		};
	} finally {
		setHistoricalUpdatesSuppressed({ suppressed: false });
	}
}
//#endregion
//#region src/v1/bridge/index.ts
const HOST_TOOL_MCP_SERVER_NAME = "ai-sdk-harness-tools";
const CATALOG_REFRESH_TIMEOUT_MS = 1e4;
const args = parseArgs({ args: argv.slice(2) });
const workDir = requireArg({
	value: args.workDir,
	name: "--workdir"
});
const bridgeStateDir = requireArg({
	value: args.bridgeStateDir,
	name: "--bridge-state-dir"
});
const bridgeType = requireArg({
	value: args.bridgeType,
	name: "--bridge-type"
});
const bridgeConfiguration = await readACPBridgeEnvironment({ env });
let child;
let agentResponseStreamFailure;
let connection;
let session;
let recoveredSessionUpdates;
let recoveredSessionId;
let sessionSupportsImagePrompts = false;
let sessionConfigurationFingerprint;
let streamCapture;
let initializationDiagnostic;
let hostToolRelay;
let catalogRefreshError;
let sessionPrompted = false;
let sessionConfigurationFailure;
let historicalUpdatesSuppressed = false;
let coldRestorationMethod;
let currentModelId;
let activePermissionController;
let activeEmitStreamEvent;
let activeQuestionRequest;
await runBridge({
	bridgeType,
	bridgeStateDir,
	...args.hostDisconnectTimeoutMs !== void 0 ? { hostDisconnectTimeoutMs: args.hostDisconnectTimeoutMs } : {},
	onStart: runTurn,
	onStop: () => session == null ? {} : { sessionId: session.sessionId },
	onExit: () => {
		let exited = false;
		const finish = () => {
			if (exited) return;
			exited = true;
			session?.dispose();
			connection?.close();
			child?.kill();
			process.exit(0);
		};
		if (hostToolRelay == null) {
			finish();
			return;
		}
		const timer = setTimeout(finish, 1e3);
		timer.unref();
		hostToolRelay.close().finally(() => {
			clearTimeout(timer);
			finish();
		});
	}
});
async function runTurn(start, turn) {
	let initialHostToolCatalogRefreshRequired;
	try {
		({initialHostToolCatalogRefreshRequired} = await ensureSession({
			start,
			turn
		}));
		if (!sessionSupportsImagePrompts && start.prompt.some((part) => part.type === "image")) throw new HarnessBridgeCapabilityUnsupportedError({
			harnessId: bridgeType,
			message: "The ACP agent does not advertise support for image prompts."
		});
	} catch (error) {
		if (HarnessBridgeCapabilityUnsupportedError.isInstance(error)) throw error;
		throw createACPBridgeError({
			stage: "session initialization",
			cause: error
		});
	}
	const activeSession = session;
	if (activeSession == null) throw new Error("ACP session initialization did not produce a session.");
	const activeAgentResponseStreamFailure = agentResponseStreamFailure;
	if (activeAgentResponseStreamFailure == null) throw new Error("ACP session initialization did not start stderr monitoring.");
	const activeHostToolRelay = hostToolRelay;
	if (activeHostToolRelay == null) throw new Error("The host tool MCP relay is unavailable.");
	if (start.recoveryMode?.type === "lossy-rerun") {
		const marker = {
			type: "acp-recovery",
			mode: "lossy-rerun",
			reason: start.recoveryMode.reason
		};
		turn.emit({
			type: "raw",
			rawValue: marker
		});
		turn.bridgeLog({
			level: "warn",
			subsystem: "acp.recovery",
			message: "The ACP process was replaced; the original prompt is being rerun against the resumed ACP session.",
			attrs: marker
		});
		turn.emitWarning({ message: "ACP process-loss recovery is rerunning the interrupted prompt and may repeat work." });
	}
	turn.emit({
		type: "bridge-thread",
		threadId: activeSession.sessionId
	});
	if (initializationDiagnostic != null) turn.bridgeLog({
		level: "info",
		subsystem: "acp.protocol",
		message: "ACP session initialized.",
		attrs: initializationDiagnostic
	});
	if (start.recoveryMode?.type === "cold-restore") {
		const marker = {
			type: "acp-session-restored",
			method: coldRestorationMethod
		};
		turn.emit({
			type: "raw",
			rawValue: marker
		});
		turn.bridgeLog({
			level: "info",
			subsystem: "acp.lifecycle",
			message: "ACP session restored in a replacement bridge process.",
			attrs: marker
		});
		turn.emit({
			type: "finish",
			finishReason: {
				unified: "stop",
				raw: "acp-session-restored"
			},
			totalUsage: unknownUsage()
		});
		return;
	}
	const configuredModelId = await configureACPModel({
		agent: connection.agent,
		sessionId: activeSession.sessionId,
		model: start.model,
		mapping: start.modelMapping
	});
	if (configuredModelId != null) currentModelId = configuredModelId;
	let rejectCancellationFailure;
	const cancellationFailure = new Promise((_, reject) => {
		rejectCancellationFailure = reject;
	});
	cancellationFailure.catch(() => {});
	let cancellationRequested = false;
	let cancellationFailureError;
	const hostToolAuthorization = createHostToolRelayAuthorization();
	const hostToolCallResolver = createHostToolCallResolver({
		turn,
		serverName: HOST_TOOL_MCP_SERVER_NAME,
		toolNames: (start.tools ?? []).map((tool) => tool.name)
	});
	const cancel = async () => {
		if (cancellationRequested) return;
		cancellationRequested = true;
		hostToolAuthorization.close();
		hostToolCallResolver.close();
		activePermissionController?.cancelAll();
		try {
			if (connection == null) throw new Error("ACP connection closed before cancellation.");
			await connection.agent.notify(acp.methods.agent.session.cancel, { sessionId: activeSession.sessionId });
		} catch (error) {
			cancellationFailureError = createACPBridgeError({
				stage: "session cancellation",
				cause: error
			});
			rejectCancellationFailure(cancellationFailureError);
		}
	};
	const streamStartModelId = currentModelId ?? start.model;
	turn.emit({
		type: "stream-start",
		...streamStartModelId ? { modelId: streamStartModelId } : {}
	});
	const emitStreamEvent = createEmitStreamEvent({
		emit: (event) => turn.emit(event),
		emitToolCallCandidate: ({ toolCall }) => {
			const requestId = crypto.randomUUID();
			turn.emit({
				type: "acp-tool-call-candidate",
				requestId,
				toolCall
			});
			turn.requestToolResult(requestId).then((result) => {
				if (result.output != null && typeof result.output === "object" && "suppress" in result.output && result.output.suppress === true) emitStreamEvent.suppressToolCall({ toolCallId: toolCall.toolCallId });
			});
		},
		builtinTools: start.builtinTools,
		hostToolServerName: HOST_TOOL_MCP_SERVER_NAME,
		hostTools: start.tools ?? [],
		hostToolCallResolver
	});
	activeEmitStreamEvent = emitStreamEvent;
	if (bridgeConfiguration.askUserQuestionsRequestMethod != null) activeQuestionRequest = {
		method: bridgeConfiguration.askUserQuestionsRequestMethod,
		turn,
		emitStreamEvent
	};
	const permissionController = createACPPermissionController({
		turn,
		sessionId: activeSession.sessionId,
		workDir,
		permissionMode: start.permissionMode ?? "allow-all",
		hasPermissionModeMapping: start.permissionModeMapping != null,
		writeProtectedPaths: bridgeConfiguration.writeProtectedPaths,
		emitToolCall: emitStreamEvent.permissionToolCall,
		claimHostToolPermission: emitStreamEvent.claimHostToolPermission,
		onHostToolPermissionAllowed: hostToolAuthorization.authorizePermission
	});
	activePermissionController = permissionController;
	const relayTurn = {
		waitForToolCallAuthorization: hostToolAuthorization.waitForToolCallAuthorization,
		emitToolCall: emitStreamEvent.hostToolCall,
		emitToolResult: emitStreamEvent.hostToolResult,
		emitWarning: turn.emitWarning,
		requestToolResult: (toolCallId) => turn.requestToolResult(toolCallId),
		registerCorrelationInvocation: emitStreamEvent.registerHostToolCorrelationInvocation,
		removeCorrelationInvocation: emitStreamEvent.removeHostToolCorrelationInvocation
	};
	activeHostToolRelay.bindTurn({ turn: relayTurn });
	try {
		const promptMeta = createOutputSchemaPromptMeta({ start });
		const startPrompt = () => {
			sessionPrompted = true;
			return promptActiveSession({
				session: activeSession,
				agent: connection.agent,
				prompt: start.prompt,
				meta: promptMeta
			});
		};
		if (initialHostToolCatalogRefreshRequired) try {
			await promptAndRefreshInitialHostToolCatalog({
				startPrompt,
				relay: activeHostToolRelay,
				tools: start.tools ?? [],
				harnessId: bridgeType,
				timeoutMs: CATALOG_REFRESH_TIMEOUT_MS
			});
		} catch (error) {
			if (HarnessBridgeCapabilityUnsupportedError.isInstance(error)) catalogRefreshError = error;
			sessionConfigurationFailure = { error };
			throw error;
		}
		else startPrompt();
		if (turn.abortSignal.aborted) await cancel();
		else turn.abortSignal.addEventListener("abort", () => void cancel(), { once: true });
		let pendingHostToolResolutions = Promise.resolve();
		for (;;) {
			let message;
			try {
				message = await Promise.race([
					activeSession.nextUpdate(),
					cancellationFailure,
					activeAgentResponseStreamFailure
				]);
			} catch (error) {
				for (const rawValue of streamCapture?.drainRawValues() ?? []) emitStreamEvent.raw({ rawValue });
				emitStreamEvent.close();
				if (error === cancellationFailureError) throw error;
				throw createACPBridgeError({
					stage: "prompt update stream",
					cause: error
				});
			}
			if (message.kind === "session_update") {
				if (message.update.sessionUpdate === "config_option_update") currentModelId = resolveACPModelId({
					sessionState: message.update,
					modelMapping: start.modelMapping
				}) ?? currentModelId;
				const captured = streamCapture?.takeForUpdate({ update: message.update });
				const update = message.update;
				const isToolUpdate = update.sessionUpdate === "tool_call" || update.sessionUpdate === "tool_call_update";
				for (const rawValue of captured?.precedingRawValues ?? []) emitStreamEvent.raw({ rawValue });
				if (!isToolUpdate) {
					hostToolAuthorization.observeUpdate({ update });
					emitStreamEvent.message({
						message,
						rawUpdate: captured?.rawUpdate
					});
					continue;
				}
				const flushHold = emitStreamEvent.deferFlush();
				const resolution = hostToolCallResolver.resolveUpdate({ update });
				emitStreamEvent.message({
					message,
					rawUpdate: captured?.rawUpdate
				});
				pendingHostToolResolutions = pendingHostToolResolutions.then(() => resolution).catch(() => void 0).then((hostToolCall) => {
					hostToolAuthorization.observeUpdate({
						update,
						hostToolCall
					});
					emitStreamEvent.applyHostToolCall({
						toolCallId: update.toolCallId,
						hostToolCall
					});
				}).finally(() => flushHold.release());
				continue;
			}
			await pendingHostToolResolutions;
			for (const rawValue of streamCapture?.drainRawValues() ?? []) emitStreamEvent.raw({ rawValue });
			if (emitStreamEvent.message({ message })) return;
		}
	} finally {
		hostToolAuthorization.close();
		hostToolCallResolver.close();
		if (activeQuestionRequest?.turn === turn) activeQuestionRequest = void 0;
		if (activeEmitStreamEvent === emitStreamEvent) activeEmitStreamEvent = void 0;
		permissionController.cancelAll();
		activePermissionController = void 0;
		activeHostToolRelay.unbindTurn({ turn: relayTurn });
	}
}
async function ensureSession({ start, turn }) {
	if (sessionConfigurationFailure != null) throw sessionConfigurationFailure.error;
	const fingerprint = JSON.stringify({
		authentication: bridgeConfiguration.authentication,
		providerAuthentication: bridgeConfiguration.providerAuthentication,
		providerEnvironment: bridgeConfiguration.providerEnvironment,
		sessionMeta: bridgeConfiguration.sessionMeta,
		instructionMapping: start.instructionMapping,
		permissionMode: start.permissionMode,
		permissionModeMapping: start.permissionModeMapping,
		mcpServers: start.mcpServers
	});
	if (session != null) {
		if (catalogRefreshError != null) throw catalogRefreshError;
		if (sessionConfigurationFingerprint !== fingerprint) throw new Error("ACP authentication and session profile settings cannot change after the ACP session has started.");
		const relay = hostToolRelay;
		if (relay == null) throw new Error("The host tool MCP relay is unavailable.");
		if (!sessionPrompted) return { initialHostToolCatalogRefreshRequired: true };
		try {
			await refreshHostToolCatalog({
				relay,
				tools: start.tools ?? [],
				harnessId: bridgeType,
				timeoutMs: CATALOG_REFRESH_TIMEOUT_MS
			});
		} catch (error) {
			if (HarnessBridgeCapabilityUnsupportedError.isInstance(error)) catalogRefreshError = error;
			throw error;
		}
		return { initialHostToolCatalogRefreshRequired: false };
	}
	const clientApp = resolveClientApp();
	const authentication = bridgeConfiguration.authentication;
	const launchEnv = bridgeConfiguration.providerEnvironment ?? resolveACPLaunchEnvironment({
		providerAuthentication: bridgeConfiguration.providerAuthentication,
		gateway: bridgeConfiguration.providerAuthentication?.type === "ai-gateway" ? resolveGatewayValues({ clientApp }) : void 0
	});
	const instructionConfiguration = await resolveACPInstructionConfiguration({
		instructions: start.instructions,
		instructionMapping: start.instructionMapping,
		sessionMeta: bridgeConfiguration.sessionMeta,
		environment: { ...createChildEnvironment({
			launchEnv,
			home: bridgeConfiguration.agent.home
		}) }
	});
	child = spawn(bridgeConfiguration.agent.command, [...bridgeConfiguration.agent.args], {
		cwd: workDir,
		env: instructionConfiguration.environment,
		shell: false,
		stdio: [
			"pipe",
			"pipe",
			"pipe"
		]
	});
	agentResponseStreamFailure = monitorACPAgentStderr({
		stderr: child.stderr,
		onStderrLine: (line) => {
			turn.bridgeLog({
				level: "warn",
				subsystem: "acp.agent.stderr",
				message: line
			});
		}
	});
	const input = Writable.toWeb(child.stdin);
	const output = Readable.toWeb(child.stdout);
	const capturedStream = captureACPStream({ stream: acp.ndJsonStream(input, output) });
	streamCapture = capturedStream.capture;
	let client = acp.client({ name: clientApp.name }).onRequest(acp.methods.client.session.requestPermission, ({ params }) => activePermissionController?.requestPermission(params) ?? { outcome: { outcome: "cancelled" } }).onNotification(acp.methods.client.session.update, ({ params }) => {
		if (params.sessionId !== recoveredSessionId) return;
		if (historicalUpdatesSuppressed) return;
		recoveredSessionUpdates?.enqueue({
			kind: "session_update",
			notification: params,
			update: params.update
		});
	});
	if (bridgeConfiguration.askUserQuestionsRequestMethod != null) {
		const method = bridgeConfiguration.askUserQuestionsRequestMethod;
		client = client.onRequest(method, (value) => value, async ({ params }) => {
			const active = activeQuestionRequest;
			if (active == null || active.method !== method) throw acp.RequestError.methodNotFound(method);
			const requestId = crypto.randomUUID();
			const nativeToolCallId = getNativeQuestionToolCallId({ params });
			active.turn.emit({
				type: "acp-question-request",
				requestId,
				nativeRequest: params,
				...nativeToolCallId == null ? {} : { nativeToolCall: active.emitStreamEvent.getToolCall({ toolCallId: nativeToolCallId }) ?? void 0 }
			});
			const classification = (await active.turn.requestToolResult(requestId)).output;
			if (classification?.type !== "handled") throw acp.RequestError.methodNotFound(method);
			active.emitStreamEvent.suppressToolCall({ toolCallId: nativeToolCallId ?? classification.toolCallId });
			active.turn.emit({
				type: "finish-step",
				finishReason: {
					unified: "tool-calls",
					raw: "host-input"
				},
				usage: unknownUsage(),
				harnessMetadata: { acp: { inferredStep: true } }
			});
			try {
				return (await active.turn.requestToolResult(classification.toolCallId)).output;
			} finally {
				active.turn.emit({
					type: "acp-question-resolved",
					requestId
				});
			}
		});
	}
	for (const method of bridgeConfiguration.customExtensionMethods ?? []) client = client.onRequest(method, (value) => value, ({ params }) => {
		activeEmitStreamEvent?.raw({ rawValue: {
			method,
			params
		} });
		return {};
	});
	connection = client.connect(capturedStream.stream);
	const initializeRequest = createACPInitializeRequest({
		protocolVersion: acp.PROTOCOL_VERSION,
		clientApp,
		authentication,
		clientCapabilities: bridgeConfiguration.clientCapabilities,
		supportsBooleanSessionConfigOptions: Object.values(start.permissionModeMapping ?? {}).some((target) => target?.type === "session-config-option" && typeof target.value === "boolean")
	});
	const initialization = await connection.agent.request(acp.methods.agent.initialize, initializeRequest);
	validateACPProtocolVersion({
		requested: acp.PROTOCOL_VERSION,
		initialization
	});
	sessionSupportsImagePrompts = isACPImagePromptSupported({
		initialization,
		nonTextContentTypes: bridgeConfiguration.nonTextContentTypes
	});
	if (authentication != null) await authenticate({
		agent: connection.agent,
		initialization,
		authentication
	});
	const externalMcpServers = createExternalMcpServers({
		mcpServers: start.mcpServers,
		initialization
	});
	const tools = start.tools ?? [];
	const mcpTransport = bridgeConfiguration.hostToolMcpTransport ?? "stdio";
	const catalogPath = `${bridgeStateDir}/host-tools.json`;
	if (mcpTransport === "stdio") await writeFile(catalogPath, JSON.stringify(tools), { mode: 384 });
	hostToolRelay = await startHostToolRelay({
		tools,
		serverName: HOST_TOOL_MCP_SERVER_NAME,
		mcpTransport,
		nonTextContentTypes: bridgeConfiguration.nonTextContentTypes
	});
	const mcpServers = [...externalMcpServers, createHostToolMcpServerDefinition({
		mcpTransport,
		relay: hostToolRelay,
		serverName: HOST_TOOL_MCP_SERVER_NAME,
		catalogPath,
		initialization,
		harnessId: bridgeType
	})];
	let createdSession;
	if (start.recoveryMode?.type === "lossy-rerun") {
		assertACPResumeCapability({
			initialization,
			harnessId: bridgeType
		});
		recoveredSessionId = start.recoveryMode.acpSessionId;
		recoveredSessionUpdates = createACPRecoveredSessionUpdates();
		const resumeResponse = await connection.agent.request(acp.methods.agent.session.resume, {
			sessionId: recoveredSessionId,
			cwd: workDir,
			mcpServers,
			...instructionConfiguration.sessionMeta == null ? {} : { _meta: instructionConfiguration.sessionMeta }
		});
		createdSession = createACPRecoveredSession({
			agent: connection.agent,
			sessionId: recoveredSessionId,
			restorationResponse: resumeResponse,
			updates: recoveredSessionUpdates
		});
	} else if (start.recoveryMode?.type === "cold-restore") {
		recoveredSessionId = start.recoveryMode.acpSessionId;
		recoveredSessionUpdates = createACPRecoveredSessionUpdates();
		const restored = await restoreACPBridgeSession({
			agent: connection.agent,
			initialization,
			sessionId: recoveredSessionId,
			cwd: workDir,
			mcpServers,
			meta: instructionConfiguration.sessionMeta,
			harnessId: bridgeType,
			setHistoricalUpdatesSuppressed: ({ suppressed }) => {
				historicalUpdatesSuppressed = suppressed;
			},
			discardCapturedHistory: () => {
				streamCapture?.drainRawValues();
			}
		});
		coldRestorationMethod = restored.method;
		createdSession = createACPRecoveredSession({
			agent: connection.agent,
			sessionId: recoveredSessionId,
			restorationResponse: restored.response,
			updates: recoveredSessionUpdates
		});
	} else createdSession = await connection.agent.buildSession({
		cwd: workDir,
		mcpServers,
		...instructionConfiguration.sessionMeta == null ? {} : { _meta: instructionConfiguration.sessionMeta }
	}).start();
	try {
		if (start.permissionModeMapping != null) await configureACPPermissionMode({
			agent: connection.agent,
			sessionId: createdSession.sessionId,
			sessionConfiguration: createdSession.newSessionResponse,
			permissionModeMapping: start.permissionModeMapping,
			permissionMode: start.permissionMode ?? "allow-all",
			harnessId: bridgeType
		});
	} catch (error) {
		createdSession.dispose();
		if (HarnessBridgeCapabilityUnsupportedError.isInstance(error)) catalogRefreshError = error;
		sessionConfigurationFailure = { error };
		throw error;
	}
	session = createdSession;
	currentModelId = resolveACPModelId({
		sessionState: createdSession.newSessionResponse,
		modelMapping: start.modelMapping
	});
	initializationDiagnostic = createACPInitializationDiagnostic({
		initialization,
		sessionId: createdSession.sessionId
	});
	sessionConfigurationFingerprint = fingerprint;
	return { initialHostToolCatalogRefreshRequired: tools.length > 0 };
}
function getNativeQuestionToolCallId({ params }) {
	if (!isRecord(params)) return void 0;
	if (typeof params.toolCallId === "string") return params.toolCallId;
	const nestedParams = params.params;
	return isRecord(nestedParams) && typeof nestedParams.toolCallId === "string" ? nestedParams.toolCallId : void 0;
}
function createExternalMcpServers({ mcpServers, initialization }) {
	if (mcpServers == null) return [];
	return Object.entries(mcpServers).map(([name, value]) => {
		if (!isRecord(value)) throw new Error(`ACP MCP server ${JSON.stringify(name)} must be configured with an object value.`);
		if (value.type === "acp") throw new HarnessBridgeCapabilityUnsupportedError({
			harnessId: bridgeType,
			message: "ACP-transport MCP servers require client-side mcp/connect handling, which this harness does not provide."
		});
		const mcpCapabilities = initialization.agentCapabilities?.mcpCapabilities;
		if (value.type === "http" && mcpCapabilities?.http !== true || value.type === "sse" && mcpCapabilities?.sse !== true) throw new HarnessBridgeCapabilityUnsupportedError({
			harnessId: bridgeType,
			message: `The ACP agent does not advertise support for ${value.type.toUpperCase()} MCP servers.`
		});
		return {
			...value,
			name
		};
	});
}
function unknownUsage() {
	return {
		inputTokens: {
			total: void 0,
			noCache: void 0,
			cacheRead: void 0,
			cacheWrite: void 0
		},
		outputTokens: {
			total: void 0,
			text: void 0,
			reasoning: void 0
		}
	};
}
async function authenticate({ agent, initialization, authentication }) {
	assertACPAuthenticationMethod({
		initialization,
		methodId: authentication.methodId
	});
	await agent.request(acp.methods.agent.authenticate, {
		methodId: authentication.methodId,
		...authentication.meta == null ? {} : { _meta: authentication.meta }
	});
}
function resolveClientApp() {
	const name = env.AI_SDK_ACP_CLIENT_APP_NAME;
	const version = env.AI_SDK_ACP_CLIENT_APP_VERSION;
	if (name == null || version == null) throw new Error("ACP client app values were not supplied to the bridge.");
	return {
		name,
		version
	};
}
function resolveGatewayValues({ clientApp }) {
	const apiKey = env.AI_SDK_ACP_GATEWAY_API_KEY;
	const baseUrl = env.AI_SDK_ACP_GATEWAY_BASE_URL;
	if (apiKey == null || baseUrl == null) throw new Error("AI Gateway profile values were not supplied to the ACP bridge.");
	return {
		apiKey,
		baseUrl,
		clientAppName: clientApp.name,
		clientAppVersion: clientApp.version
	};
}
function createChildEnvironment({ launchEnv, home }) {
	const blocked = /* @__PURE__ */ new Set([
		"BRIDGE_AUTH_PUBLIC_KEY",
		"BRIDGE_WS_PORT",
		"AI_SDK_ACP_GATEWAY_API_KEY",
		"AI_SDK_ACP_GATEWAY_BASE_URL",
		"AI_SDK_ACP_CLIENT_APP_NAME",
		"AI_SDK_ACP_CLIENT_APP_VERSION",
		ACP_BRIDGE_CONFIGURATION_ENV
	]);
	const environment = {
		...Object.fromEntries(Object.entries(env).filter(([key, value]) => !blocked.has(key) && value != null)),
		...launchEnv
	};
	if (home == null) return environment;
	const inheritedPath = environment.PATH;
	return {
		...environment,
		HOME: home,
		PATH: [`${home}/.local/bin`, ...inheritedPath == null || inheritedPath.length === 0 ? [] : [inheritedPath]].join(":")
	};
}
function isRecord(value) {
	return value != null && typeof value === "object" && !Array.isArray(value);
}
function createOutputSchemaPromptMeta({ start }) {
	if (start.responseFormat?.type !== "json" || start.responseFormat.schema == null || start.outputSchemaMapping?.type !== "session-prompt-meta") return;
	const root = {};
	let target = root;
	const path = start.outputSchemaMapping.path;
	for (let index = 0; index < path.length - 1; index++) {
		const child = {};
		target[path[index]] = child;
		target = child;
	}
	target[path[path.length - 1]] = start.responseFormat.schema;
	return root;
}
function promptActiveSession({ session, agent, prompt, meta }) {
	if (meta == null) return session.prompt(prompt);
	if (session.promptWithMeta != null) return session.promptWithMeta({
		prompt,
		meta
	});
	const updates = session.updates;
	if (updates == null) throw new Error("The installed ACP SDK cannot send session prompt metadata while preserving streamed updates.");
	updates.clearErrors();
	const response = agent.request(acp.methods.agent.session.prompt, {
		sessionId: session.sessionId,
		prompt,
		_meta: meta
	});
	response.then((value) => {
		updates.enqueue({
			kind: "stop",
			response: value,
			stopReason: value.stopReason
		});
	}, (error) => updates.reject(error));
	return response;
}
function parseArgs({ args }) {
	const result = {};
	for (let index = 0; index < args.length; index++) {
		const value = args[index + 1];
		if (value == null) continue;
		if (args[index] === "--workdir") result.workDir = value;
		else if (args[index] === "--bridge-state-dir") result.bridgeStateDir = value;
		else if (args[index] === "--bridge-type") result.bridgeType = value;
		else if (args[index] === "--host-disconnect-timeout-ms") result.hostDisconnectTimeoutMs = Number(value);
	}
	return result;
}
function requireArg({ value, name }) {
	if (value == null || value.length === 0) throw new Error(`Missing ${name} argument.`);
	return value;
}
//#endregion
export {};

//# sourceMappingURL=index.mjs.map