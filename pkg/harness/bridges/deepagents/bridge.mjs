import { createPublicKey, randomBytes, randomUUID, verify } from "node:crypto";
import path, { dirname } from "node:path";
import { argv, env, pid, stdout } from "node:process";
import { rgPath } from "@vscode/ripgrep";
import { appendFile, lstat, mkdir, open, readFile, readdir, realpath, rename, rm, stat, writeFile } from "node:fs/promises";
import { existsSync, readFileSync } from "node:fs";
import { WebSocketServer } from "ws";
import { Buffer as Buffer$1 } from "node:buffer";
import { ChatAnthropic } from "@langchain/anthropic";
import { tool } from "@langchain/core/tools";
import { Command, MemorySaver, Overwrite } from "@langchain/langgraph";
import { MultiServerMCPClient } from "@langchain/mcp-adapters";
import { CompositeBackend, FilesystemBackend, LocalShellBackend, StateBackend, createDeepAgent, createMemoryMiddleware, createSkillsMiddleware } from "deepagents";
import { createMiddleware, toolStrategy } from "langchain";
import { z } from "zod/v4";
import { AIMessage, ToolMessage } from "@langchain/core/messages";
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
//#region src/bridge/permission-paths.ts
async function areFileToolPathsTrusted(options) {
	if (options.paths.length === 0) return false;
	try {
		const roots = [await realpath(options.workDir)];
		if (options.access === "read") for (const root of options.readableSkillRoots) try {
			roots.push(await realpath(root));
		} catch {
			continue;
		}
		for (const filePath of options.paths) {
			if (typeof filePath !== "string" || filePath.trim().length === 0) return false;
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
//#region src/bridge/approvals.ts
const DEEPAGENTS_WRITE_PROTECTED_PATHS = [".agents/skills", ".deepagents"];
const NATIVE_TOOL_KIND = {
	read_file: "readonly",
	write_file: "edit",
	edit_file: "edit",
	delete: "edit",
	execute: "bash",
	grep: "readonly",
	glob: "readonly",
	ls: "readonly",
	task: "edit",
	write_todos: "edit"
};
const NATIVE_TO_COMMON$1 = {
	read_file: "read",
	write_file: "write",
	edit_file: "edit",
	execute: "bash"
};
function toCommonName$1(nativeName) {
	return NATIVE_TO_COMMON$1[nativeName] ?? nativeName;
}
function isBuiltinToolIncluded(input) {
	if (input.toolFiltering == null) return true;
	const toolName = toCommonName$1(input.nativeName);
	return input.toolFiltering.mode === "allow" ? input.toolFiltering.toolNames.includes(toolName) : !input.toolFiltering.toolNames.includes(toolName);
}
function builtinToolRequiresApproval(kind, permissionMode) {
	if (permissionMode === "allow-all") return false;
	if (permissionMode === "allow-edits") return kind === "bash";
	return kind === "edit" || kind === "bash";
}
function buildInterruptOn(options) {
	if (options.permissionMode == null || options.permissionMode === "allow-all") return void 0;
	const config = {};
	for (const [nativeName, kind] of Object.entries(NATIVE_TOOL_KIND)) {
		if (!isBuiltinToolIncluded({
			nativeName,
			toolFiltering: options.builtinToolFiltering
		})) continue;
		if (builtinToolRequiresApproval(kind, options.permissionMode)) config[nativeName] = { allowedDecisions: ["approve", "reject"] };
		else if ([
			"read_file",
			"write_file",
			"edit_file",
			"delete",
			"ls",
			"grep",
			"glob"
		].includes(nativeName)) config[nativeName] = {
			allowedDecisions: ["approve", "reject"],
			when: async ({ toolCall }) => {
				const args = toolCall.args;
				let target;
				let globPrefix;
				const access = kind === "edit" ? "write" : "read";
				if (nativeName === "glob") {
					if (typeof args.pattern !== "string" || /\.\.|[{}()[\]]/.test(args.pattern) || args.pattern.includes("\\") || args.pattern.startsWith("/")) return true;
					target = args.path == null || args.path === "/" ? options.workDir : args.path;
					const segments = args.pattern.split("/");
					const wildcardIndex = segments.findIndex((segment) => /[*?]/.test(segment));
					globPrefix = (wildcardIndex === -1 ? segments : segments.slice(0, wildcardIndex)).join("/");
				} else if (nativeName === "ls" || nativeName === "grep") target = args.path ?? "/";
				else target = "file_path" in args ? args.file_path : args.path;
				if (typeof target !== "string") return true;
				const paths = [target];
				if (globPrefix) paths.push(`${path.posix.resolve(options.workDir, target)}/${globPrefix}`);
				if (!await areFileToolPathsTrusted({
					workDir: options.workDir,
					cwd: options.workDir,
					paths,
					access,
					readableSkillRoots: options.readableSkillRoots
				})) return true;
				return access === "write" && await isWriteProtectedPath({
					workDir: options.workDir,
					paths,
					writeProtectedPaths: DEEPAGENTS_WRITE_PROTECTED_PATHS
				});
			}
		};
	}
	return Object.keys(config).length > 0 ? config : void 0;
}
function collectActionRequests(interrupts) {
	const out = [];
	for (const interrupt of interrupts) {
		const value = interrupt.value;
		for (const action of value?.actionRequests ?? []) out.push({
			name: action.name,
			args: action.args ?? {}
		});
	}
	return out;
}
//#endregion
//#region src/bridge/create-emit-stream-event.ts
function createDeepAgentsStreamEventState() {
	return {
		streamStarted: false,
		textBlockId: void 0,
		reasoningBlockId: void 0,
		inputTokens: 0,
		outputTokens: 0,
		streamedStepInput: 0,
		streamedStepOutput: 0,
		pendingStep: void 0,
		approvedToolQueue: /* @__PURE__ */ new Map(),
		approvedRunIds: /* @__PURE__ */ new Map(),
		dynamicToolRunIds: /* @__PURE__ */ new Map(),
		settledMcpRunIds: /* @__PURE__ */ new Set(),
		unsettledStepToolCallCount: void 0,
		observedStepHostInputCount: 0,
		hostInputWaitingToolCallIds: /* @__PURE__ */ new Set(),
		earlyFinishStepToolCallIds: /* @__PURE__ */ new Set()
	};
}
const NATIVE_TO_COMMON = {
	read_file: "read",
	write_file: "write",
	edit_file: "edit",
	execute: "bash"
};
function toCommonName(nativeName) {
	return NATIVE_TO_COMMON[nativeName] ?? nativeName;
}
function createEmitStreamEvent({ state, configuredModel, hostToolNames, mcpToolNames, structuredOutputToolNames = /* @__PURE__ */ new Set(), abortSignal, emit }) {
	return (event) => {
		const kind = event.event;
		const data = event.data ?? {};
		const nested = (event.metadata?.langgraph_checkpoint_ns ?? "").includes("|");
		if (kind === "on_chat_model_start") {
			if (!nested) {
				if (!state.streamStarted) {
					state.streamStarted = true;
					const modelId = resolveDeepAgentsModelId({
						configuredModel,
						metadata: event.metadata
					});
					emit({
						type: "stream-start",
						...modelId ? { modelId } : {}
					});
				}
				flushStep({
					state,
					emit
				});
			}
		} else if (kind === "on_chat_model_stream") {
			if (nested) return;
			const chunk = data.chunk;
			if (!chunk) return;
			const content = chunk.content;
			if (typeof content === "string" && content) emitText({
				state,
				emit,
				delta: content
			});
			else if (Array.isArray(content)) {
				for (const block of content) if (block && typeof block === "object") {
					const value = block;
					if ((value.type === "text" || value.type === "text-delta") && value.text) emitText({
						state,
						emit,
						delta: value.text
					});
					else if (value.type === "thinking" && value.thinking) emitReasoning({
						state,
						emit,
						delta: value.thinking
					});
					else if ((value.type === "reasoning" || value.type === "reasoning-delta") && value.reasoning) emitReasoning({
						state,
						emit,
						delta: value.reasoning
					});
				}
			}
			const usage = chunk.usage_metadata;
			if (usage) {
				state.streamedStepInput = Math.max(state.streamedStepInput, usage.input_tokens ?? 0);
				state.streamedStepOutput = Math.max(state.streamedStepOutput, usage.output_tokens ?? 0);
			}
		} else if (kind === "on_chat_model_end") {
			const output = data.output;
			const usage = output?.usage_metadata;
			const stepInput = usage?.input_tokens ?? state.streamedStepInput;
			const stepOutput = usage?.output_tokens ?? state.streamedStepOutput;
			state.inputTokens += stepInput;
			state.outputTokens += stepOutput;
			state.streamedStepInput = 0;
			state.streamedStepOutput = 0;
			if (!nested) {
				endTextBlock({
					state,
					emit
				});
				endReasoningBlock({
					state,
					emit
				});
				state.pendingStep = {
					input: stepInput,
					output: stepOutput
				};
				state.unsettledStepToolCallCount = Array.isArray(output?.tool_calls) ? output.tool_calls.filter((toolCall) => !structuredOutputToolNames.has(toolCall?.name)).length : void 0;
				emitEarlyFinishStepIfReady({
					state,
					emit
				});
			}
		} else if (kind === "on_tool_start") {
			const toolName = event.name ?? "unknown";
			if (structuredOutputToolNames.has(toolName)) return;
			const runId = event.run_id ?? "";
			if (!nested && hostToolNames.has(toolName) && state.pendingStep) {
				state.observedStepHostInputCount += 1;
				emitEarlyFinishStepIfReady({
					state,
					emit
				});
			}
			if (!nested && !hostToolNames.has(toolName)) {
				const isMcpTool = mcpToolNames.has(toolName);
				if (isMcpTool && runId) {
					if (state.dynamicToolRunIds.has(runId) || state.settledMcpRunIds.has(runId)) return;
					state.dynamicToolRunIds.set(runId, toolName);
				}
				const queued = state.approvedToolQueue.get(toolName);
				if (queued && queued.length > 0) {
					const approvalId = queued.shift();
					if (runId) state.approvedRunIds.set(runId, approvalId);
				} else {
					endTextBlock({
						state,
						emit
					});
					endReasoningBlock({
						state,
						emit
					});
					emit({
						type: "tool-call",
						toolCallId: runId,
						toolName: toCommonName(toolName),
						input: toToolCallInput(data.input),
						providerExecuted: true,
						nativeName: toolName,
						...isMcpTool ? { dynamic: true } : {}
					});
				}
			}
		} else if (kind === "on_tool_error") {
			const toolName = event.name ?? "unknown";
			const runId = event.run_id ?? "";
			if (nested || hostToolNames.has(toolName) || structuredOutputToolNames.has(toolName) || abortSignal?.aborted || !runId || data.error === void 0 || state.dynamicToolRunIds.get(runId) !== toolName || state.settledMcpRunIds.has(runId)) return;
			state.settledMcpRunIds.add(runId);
			const error = data.error;
			const message = error instanceof Error ? error.message : error && typeof error === "object" && "message" in error && typeof error.message === "string" ? error.message : String(error);
			emit({
				type: "tool-result",
				toolCallId: state.approvedRunIds.get(runId) ?? runId,
				toolName: toCommonName(toolName),
				result: message,
				isError: true,
				dynamic: true
			});
			state.approvedRunIds.delete(runId);
			settleStepToolCall({
				state,
				emit
			});
		} else if (kind === "on_tool_end") {
			const toolName = event.name ?? "unknown";
			if (structuredOutputToolNames.has(toolName)) return;
			const runId = event.run_id ?? "";
			if (!nested && !hostToolNames.has(toolName)) {
				const nativeMcpName = state.dynamicToolRunIds.get(runId);
				if (nativeMcpName !== void 0 ? nativeMcpName !== toolName || state.settledMcpRunIds.has(runId) : mcpToolNames.has(toolName)) return;
				const dynamic = nativeMcpName !== void 0;
				if (dynamic) state.settledMcpRunIds.add(runId);
				const isError = dynamic && data.output !== null && typeof data.output === "object" && "status" in data.output && data.output.status === "error";
				let output = data.output ?? "";
				if (output && typeof output === "object" && "content" in output) output = output.content;
				emit({
					type: "tool-result",
					toolCallId: state.approvedRunIds.get(runId) ?? runId,
					toolName: toCommonName(toolName),
					result: output ?? null,
					...isError ? { isError: true } : {},
					...dynamic ? { dynamic: true } : {}
				});
				state.approvedRunIds.delete(runId);
				settleStepToolCall({
					state,
					emit
				});
			}
		}
	};
}
function endTextBlock({ state, emit }) {
	if (state.textBlockId) {
		emit({
			type: "text-end",
			id: state.textBlockId
		});
		state.textBlockId = void 0;
	}
}
function endReasoningBlock({ state, emit }) {
	if (state.reasoningBlockId) {
		emit({
			type: "reasoning-end",
			id: state.reasoningBlockId
		});
		state.reasoningBlockId = void 0;
	}
}
function flushStep({ state, emit }) {
	if (!state.pendingStep) return;
	emit({
		type: "finish-step",
		finishReason: { unified: "stop" },
		usage: {
			inputTokens: { total: state.pendingStep.input },
			outputTokens: { total: state.pendingStep.output }
		}
	});
	state.pendingStep = void 0;
	state.unsettledStepToolCallCount = void 0;
	state.observedStepHostInputCount = 0;
	state.earlyFinishStepToolCallIds = /* @__PURE__ */ new Set();
}
function markHostToolWaiting({ state, emit, toolCallId }) {
	state.hostInputWaitingToolCallIds.add(toolCallId);
	emitEarlyFinishStepIfReady({
		state,
		emit
	});
}
function markApprovalsWaiting({ state, emit, approvalIds }) {
	state.pendingStep ??= {
		input: 0,
		output: 0
	};
	state.observedStepHostInputCount += approvalIds.length;
	for (const approvalId of approvalIds) state.hostInputWaitingToolCallIds.add(approvalId);
	emitEarlyFinishStepIfReady({
		state,
		emit
	});
}
function clearHostInputWaiting({ state, toolCallId }) {
	state.hostInputWaitingToolCallIds.delete(toolCallId);
}
function settleHostToolCall({ state, emit, toolCallId }) {
	state.hostInputWaitingToolCallIds.delete(toolCallId);
	settleStepToolCall({
		state,
		emit
	});
}
function settleStepToolCall({ state, emit }) {
	if (state.unsettledStepToolCallCount != null) state.unsettledStepToolCallCount = Math.max(0, state.unsettledStepToolCallCount - 1);
	emitEarlyFinishStepIfReady({
		state,
		emit
	});
}
function emitEarlyFinishStepIfReady({ state, emit }) {
	const waiting = state.hostInputWaitingToolCallIds;
	if (!state.pendingStep || waiting.size === 0 || waiting.size > state.observedStepHostInputCount) return;
	if (state.unsettledStepToolCallCount != null && state.unsettledStepToolCallCount > waiting.size) return;
	const uncovered = [...waiting].filter((toolCallId) => !state.earlyFinishStepToolCallIds.has(toolCallId));
	if (uncovered.length === 0) return;
	for (const toolCallId of uncovered) state.earlyFinishStepToolCallIds.add(toolCallId);
	emit({
		type: "finish-step",
		finishReason: {
			unified: "tool-calls",
			raw: "host-input"
		},
		usage: {
			inputTokens: { total: 0 },
			outputTokens: { total: 0 }
		},
		harnessMetadata: { deepagents: { inferredStep: true } }
	});
}
function ensureTextBlock({ state, emit }) {
	if (!state.textBlockId) {
		state.textBlockId = `text-${randomUUID()}`;
		emit({
			type: "text-start",
			id: state.textBlockId
		});
	}
	return state.textBlockId;
}
function emitText({ state, emit, delta }) {
	endReasoningBlock({
		state,
		emit
	});
	emit({
		type: "text-delta",
		id: ensureTextBlock({
			state,
			emit
		}),
		delta
	});
}
function emitReasoning({ state, emit, delta }) {
	endTextBlock({
		state,
		emit
	});
	if (!state.reasoningBlockId) {
		state.reasoningBlockId = `reasoning-${randomUUID()}`;
		emit({
			type: "reasoning-start",
			id: state.reasoningBlockId
		});
	}
	emit({
		type: "reasoning-delta",
		id: state.reasoningBlockId,
		delta
	});
}
function resolveDeepAgentsModelId({ configuredModel, metadata }) {
	if (metadata && typeof metadata === "object" && !Array.isArray(metadata)) {
		const modelId = metadata.ls_model_name;
		if (typeof modelId === "string" && modelId.length > 0) return modelId;
	}
	return configuredModel;
}
function toToolCallInput(raw) {
	if (raw && typeof raw === "object" && !Array.isArray(raw) && Object.keys(raw).length === 1 && typeof raw.input === "string") {
		const inner = raw.input;
		if (/^\s*[[{]/.test(inner)) return inner;
	}
	return JSON.stringify(raw ?? {});
}
//#endregion
//#region src/bridge/json-schema-to-zod.ts
function jsonSchemaToZodObject(input) {
	const schema = input && typeof input === "object" ? input : {};
	return z.object(toZodShape(schema));
}
function toZodShape(schema) {
	if (!schema.properties) return {};
	const required = new Set(schema.required);
	const shape = {};
	for (const [key, propSchema] of Object.entries(schema.properties)) {
		const propType = toZodType(propSchema);
		shape[key] = required.has(key) ? propType : propType.optional();
	}
	return shape;
}
function toZodType(schema) {
	if (!schema) return z.any();
	const types = Array.isArray(schema.type) ? schema.type.filter((t) => t !== "null") : [schema.type].filter(Boolean);
	let zType;
	switch (types[0]) {
		case "string":
			zType = z.string();
			break;
		case "number":
			zType = z.number();
			break;
		case "integer":
			zType = z.number().int();
			break;
		case "boolean":
			zType = z.boolean();
			break;
		case "array":
			zType = z.array(toZodType(schema.items));
			break;
		case "object":
			zType = z.object(toZodShape(schema));
			break;
		case "null":
			zType = z.null();
			break;
		default: zType = z.any();
	}
	if (schema.description) zType = zType.describe(schema.description);
	if (schema.nullable) zType = zType.nullable();
	return zType;
}
function createLocalShellBackend({ rootDir, env = process.env }) {
	return new LocalShellBackend({
		rootDir,
		env: { PATH: env.PATH ?? "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin" }
	});
}
//#endregion
//#region src/bridge/mcp-tool-errors.ts
/** Keep native MCP failures in the tool loop without recovering aborts or host-tool exceptions. */
function createMcpToolErrorMiddleware({ mcpToolNames, abortSignal }) {
	return createMiddleware({
		name: "harnessMcpToolErrors",
		wrapToolCall: async (request, handler) => {
			const signal = abortSignal();
			try {
				signal?.throwIfAborted();
				return await handler(request);
			} catch (error) {
				if (!signal || signal.aborted || !mcpToolNames().has(request.toolCall.name) || !(error instanceof Error) || error.name !== "ToolException" || typeof request.toolCall.id !== "string" || !request.toolCall.id) throw error;
				return new ToolMessage({
					content: error.message,
					tool_call_id: request.toolCall.id,
					status: "error"
				});
			}
		}
	});
}
//#endregion
//#region src/bridge/persistent-memory-saver.ts
const SNAPSHOT_HEADER = "deepagents-memory-saver-v1";
function encodeString(value) {
	return Buffer.from(value, "utf8").toString("base64");
}
function decodeString(value) {
	return Buffer.from(value, "base64").toString("utf8");
}
function encodeBytes(value) {
	return Buffer.from(value).toString("base64");
}
function decodeBytes(value) {
	return Buffer.from(value, "base64");
}
function getLatestCheckpointId(checkpoints) {
	return Object.keys(checkpoints).sort((a, b) => b.localeCompare(a))[0];
}
function getCheckpointStorageKey({ threadId, namespace, checkpointId }) {
	return JSON.stringify([
		threadId,
		namespace,
		checkpointId
	]);
}
function pruneMemorySaver({ saver }) {
	const retainedCheckpointKeys = /* @__PURE__ */ new Set();
	for (const [threadId, namespaces] of Object.entries(saver.storage)) {
		for (const [namespace, checkpoints] of Object.entries(namespaces)) {
			const latestCheckpointId = getLatestCheckpointId(checkpoints);
			if (latestCheckpointId === void 0) {
				delete namespaces[namespace];
				continue;
			}
			for (const checkpointId of Object.keys(checkpoints)) if (checkpointId !== latestCheckpointId) delete checkpoints[checkpointId];
			const latestCheckpoint = checkpoints[latestCheckpointId];
			if (latestCheckpoint !== void 0) latestCheckpoint[2] = void 0;
			retainedCheckpointKeys.add(getCheckpointStorageKey({
				threadId,
				namespace,
				checkpointId: latestCheckpointId
			}));
		}
		if (Object.keys(namespaces).length === 0) delete saver.storage[threadId];
	}
	for (const key of Object.keys(saver.writes)) if (!retainedCheckpointKeys.has(key)) delete saver.writes[key];
}
async function loadMemorySaver({ path, saver }) {
	let snapshot;
	try {
		snapshot = await readFile(path, "utf8");
	} catch (error) {
		if (error.code === "ENOENT") return;
		throw error;
	}
	const [header, ...lines] = snapshot.split("\n");
	if (header !== SNAPSHOT_HEADER) throw new Error("Unsupported Deep Agents conversation checkpoint format");
	const storage = Object.create(null);
	const writes = Object.create(null);
	for (const line of lines) {
		if (line === "") continue;
		const fields = line.split("	");
		if (fields[0] === "S" && fields.length === 7) {
			const [, threadIdValue, namespaceValue, checkpointIdValue] = fields;
			const threadId = decodeString(threadIdValue);
			const namespace = decodeString(namespaceValue);
			const checkpointId = decodeString(checkpointIdValue);
			storage[threadId] ??= Object.create(null);
			storage[threadId][namespace] ??= Object.create(null);
			storage[threadId][namespace][checkpointId] = [
				decodeBytes(fields[4]),
				decodeBytes(fields[5]),
				fields[6] === "" ? void 0 : decodeString(fields[6])
			];
			continue;
		}
		if (fields[0] === "W" && fields.length === 6) {
			const [, keyValue, indexValue, taskIdValue, channelValue, value] = fields;
			const key = decodeString(keyValue);
			const index = decodeString(indexValue);
			writes[key] ??= Object.create(null);
			writes[key][index] = [
				decodeString(taskIdValue),
				decodeString(channelValue),
				decodeBytes(value)
			];
			continue;
		}
		throw new Error("Invalid Deep Agents conversation checkpoint");
	}
	saver.storage = storage;
	saver.writes = writes;
	pruneMemorySaver({ saver });
}
async function saveMemorySaver({ path, saver }) {
	await mkdir(dirname(path), { recursive: true });
	const temporaryPath = `${path}.${process.pid}.tmp`;
	const retainedCheckpointKeys = /* @__PURE__ */ new Set();
	try {
		const file = await open(temporaryPath, "w");
		try {
			const writeLine = async (line) => {
				await file.writeFile(`${line}\n`, "utf8");
			};
			await writeLine(SNAPSHOT_HEADER);
			for (const [threadId, namespaces] of Object.entries(saver.storage)) for (const [namespace, checkpoints] of Object.entries(namespaces)) {
				const checkpointId = getLatestCheckpointId(checkpoints);
				if (checkpointId === void 0) continue;
				retainedCheckpointKeys.add(getCheckpointStorageKey({
					threadId,
					namespace,
					checkpointId
				}));
				const [checkpoint, metadata] = checkpoints[checkpointId];
				await writeLine([
					"S",
					encodeString(threadId),
					encodeString(namespace),
					encodeString(checkpointId),
					encodeBytes(checkpoint),
					encodeBytes(metadata),
					""
				].join("	"));
			}
			for (const [key, indexedWrites] of Object.entries(saver.writes)) {
				if (!retainedCheckpointKeys.has(key)) continue;
				for (const [index, [taskId, channel, value]] of Object.entries(indexedWrites)) await writeLine([
					"W",
					encodeString(key),
					encodeString(index),
					encodeString(taskId),
					encodeString(channel),
					encodeBytes(value)
				].join("	"));
			}
		} finally {
			await file.close();
		}
		await rename(temporaryPath, path);
	} catch (error) {
		await rm(temporaryPath, { force: true }).catch(() => void 0);
		throw error;
	}
}
async function removeMemorySaverSnapshot(path) {
	await rm(path, { force: true });
}
//#endregion
//#region src/bridge/tool-filtering.ts
const MIDDLEWARE_BRAND = Symbol.for("AgentMiddleware");
function getBuiltinToolFilteringDenialReason(input) {
	return `Tool '${input.toolName}' is inactive due to the HarnessAgent tool filtering policy.`;
}
function stringifyToolInput(input) {
	return JSON.stringify(input ?? {});
}
function isNativeBuiltinToolCall(input) {
	return Object.keys(NATIVE_TOOL_KIND).includes(input.toolCall.name);
}
function isInactiveBuiltinToolCall(input) {
	return isNativeBuiltinToolCall({ toolCall: input.toolCall }) && !isBuiltinToolIncluded({
		nativeName: input.toolCall.name,
		toolFiltering: input.builtinToolFiltering
	});
}
function createBuiltinToolFilteringMiddleware(input) {
	if (input.builtinToolFiltering == null) return void 0;
	return {
		[MIDDLEWARE_BRAND]: true,
		name: "HarnessBuiltinToolFilteringMiddleware",
		afterModel: {
			canJumpTo: ["model"],
			hook: (state) => {
				const lastMessage = [...state.messages].reverse().find((message) => AIMessage.isInstance(message));
				if (!lastMessage?.tool_calls?.length) return void 0;
				let hasActiveToolCalls = false;
				const deniedToolMessages = [];
				for (const toolCall of lastMessage.tool_calls) {
					if (!isInactiveBuiltinToolCall({
						toolCall,
						builtinToolFiltering: input.builtinToolFiltering
					})) {
						hasActiveToolCalls = true;
						continue;
					}
					const nativeName = toolCall.name;
					toolCall.id ??= `${nativeName}-filtered-${deniedToolMessages.length}`;
					const toolName = toCommonName$1(nativeName);
					const reason = getBuiltinToolFilteringDenialReason({ toolName });
					input.emit({
						type: "tool-call",
						toolCallId: toolCall.id,
						toolName,
						input: stringifyToolInput(toolCall.args),
						providerExecuted: true,
						nativeName
					});
					input.emit({
						type: "tool-result",
						toolCallId: toolCall.id,
						toolName,
						result: reason
					});
					deniedToolMessages.push(new ToolMessage({
						content: reason,
						name: nativeName,
						tool_call_id: toolCall.id,
						status: "error"
					}));
				}
				if (deniedToolMessages.length === 0) return void 0;
				return {
					messages: [lastMessage, ...deniedToolMessages],
					...hasActiveToolCalls ? {} : { jumpTo: "model" }
				};
			}
		}
	};
}
//#endregion
//#region src/bridge/repository-resources.ts
function createDeepAgentsRepositoryResourceMiddlewares({ workDir, homeDir, skillsPaths }) {
	const backend = new CompositeBackend(new StateBackend(), {
		[`${path.resolve(workDir)}/`]: new FilesystemBackend({
			rootDir: workDir,
			virtualMode: true
		}),
		[`${path.resolve(homeDir)}/`]: new FilesystemBackend({
			rootDir: homeDir,
			virtualMode: true
		})
	});
	return {
		memory: createMemoryMiddleware({
			backend,
			sources: [path.join(workDir, "AGENTS.md")]
		}),
		...skillsPaths?.length ? { skills: createSkillsMiddleware({
			backend,
			sources: [...skillsPaths]
		}) } : {}
	};
}
//#endregion
//#region src/bridge/index.ts
const HARNESS_CLIENT_APP = env.AI_SDK_HARNESS_CLIENT_APP;
env.PATH = [env.PATH ?? "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin", path.dirname(rgPath)].join(path.delimiter);
function parseArgs(rawArgs) {
	const out = {};
	for (let i = 0; i < rawArgs.length; i++) {
		const arg = rawArgs[i];
		if (arg.startsWith("--")) {
			const key = arg.slice(2).replace(/-([a-z])/g, (_, c) => c.toUpperCase());
			out[key] = rawArgs[i + 1];
			i++;
		}
	}
	return out;
}
function buildModel({ rawModel, thinking, effort, headers }) {
	if (!rawModel) return void 0;
	const baseUrl = env.ANTHROPIC_BASE_URL;
	const model = baseUrl ? rawModel : rawModel.replace(/^anthropic[/:]/, "");
	return new ChatAnthropic({
		model,
		...thinking ? { thinking } : {},
		...effort ? { outputConfig: { effort } } : {},
		...env.ANTHROPIC_API_KEY ? { apiKey: env.ANTHROPIC_API_KEY } : {},
		...baseUrl ? { anthropicApiUrl: baseUrl } : {},
		...headers != null || env.AI_GATEWAY_API_KEY ? { clientOptions: { defaultHeaders: {
			...headers,
			...env.AI_GATEWAY_API_KEY && HARNESS_CLIENT_APP ? {
				"User-Agent": HARNESS_CLIENT_APP,
				"x-client-app": HARNESS_CLIENT_APP
			} : {}
		} } } : {}
	});
}
function createModelMiddleware() {
	return createMiddleware({
		name: "harnessModel",
		wrapModelCall: async (request, handler) => {
			if (!activeModel && !activeThinking && !activeEffort && !activeHeaders) return handler(request);
			if (activeModel) {
				const configuredModel = buildModel({
					rawModel: activeModel,
					thinking: activeThinking,
					effort: activeEffort,
					headers: activeHeaders
				});
				if (!configuredModel) throw new Error("Deep Agents model is missing");
				return handler({
					...request,
					model: configuredModel
				});
			}
			let model = request.model;
			if ("_getModelInstance" in model && typeof model._getModelInstance === "function") model = await model._getModelInstance();
			if (!(model instanceof ChatAnthropic)) throw new Error("Deep Agents reasoning requires ChatAnthropic");
			const configuredModel = buildModel({
				rawModel: model.model,
				thinking: activeThinking,
				effort: activeEffort,
				headers: activeHeaders
			});
			if (!configuredModel) throw new Error("Deep Agents model is missing");
			return handler({
				...request,
				model: configuredModel
			});
		}
	});
}
const args = parseArgs(argv.slice(2));
const workdir = args.workdir;
const homeDir = args.homeDir;
const bridgeStateDir = args.bridgeStateDir;
if (!workdir || !homeDir || !bridgeStateDir) {
	console.error("deepagents bridge: missing --workdir / --home-dir / --bridge-state-dir");
	process.exit(1);
}
const conversationCheckpointPath = `${bridgeStateDir}/conversation.checkpoint`;
let agent;
let currentTurn;
let currentStreamEventState;
let mcpClient;
let mcpToolNames = /* @__PURE__ */ new Set();
let currentResponseFormat;
const checkpointer = new MemorySaver();
if (args.resume === "true") await loadMemorySaver({
	path: conversationCheckpointPath,
	saver: checkpointer
});
else await removeMemorySaverSnapshot(conversationCheckpointPath);
let agentConfigurationSignature;
let activeModel;
let activeThinking;
let activeEffort;
let activeHeaders;
const modelMiddleware = createModelMiddleware();
const responseFormatMiddleware = createMiddleware({
	name: "HarnessResponseFormat",
	wrapModelCall(request, handler) {
		return handler({
			...request,
			...currentResponseFormat == null ? {} : { responseFormat: currentResponseFormat }
		});
	}
});
function buildHostTools(toolSchemas) {
	return (toolSchemas ?? []).map((schema) => tool(async (input) => {
		const turn = currentTurn;
		if (!turn) throw new Error("no active turn");
		const toolCallId = `${schema.name}-${randomUUID()}`;
		turn.emit({
			type: "tool-call",
			toolCallId,
			toolName: schema.name,
			input: JSON.stringify(input),
			providerExecuted: false
		});
		const streamEventState = currentStreamEventState;
		const emit = (event) => turn.emit(event);
		if (streamEventState != null) markHostToolWaiting({
			state: streamEventState,
			emit,
			toolCallId
		});
		const { output, isError, toolResult } = await turn.requestToolResult(toolCallId).finally(() => {
			if (streamEventState != null) clearHostInputWaiting({
				state: streamEventState,
				toolCallId
			});
		});
		turn.emit({
			type: "tool-result",
			toolCallId,
			toolName: schema.name,
			result: output ?? null,
			...isError !== void 0 ? { isError } : {}
		});
		if (streamEventState != null) settleHostToolCall({
			state: streamEventState,
			emit,
			toolCallId
		});
		if (toolResult != null) return convertHarnessToolModelOutput({ output: toolResult.output }).content.map((part) => part.type === "text" ? part : {
			type: "image_url",
			image_url: { url: `data:${part.mediaType};base64,${part.data}` }
		});
		return typeof output === "string" ? output : JSON.stringify(output);
	}, {
		name: schema.name,
		description: schema.description ?? "",
		schema: jsonSchemaToZodObject(schema.inputSchema)
	}));
}
async function runTurn(start, turn) {
	currentTurn = turn;
	if (start.model) activeModel = start.model;
	activeThinking = start.thinking;
	activeEffort = start.effort;
	activeHeaders = start.headers;
	currentResponseFormat = start.responseFormat?.type === "json" && start.responseFormat.schema != null ? toolStrategy(start.responseFormat.schema) : void 0;
	const emit = (event) => turn.emit(event);
	const interruptOn = buildInterruptOn({
		permissionMode: start.permissionMode,
		builtinToolFiltering: start.builtinToolFiltering,
		workDir: workdir,
		readableSkillRoots: start.readableSkillRoots ?? []
	});
	const config = {
		version: "v2",
		configurable: { thread_id: "bridge-session" },
		...start.recursionLimit != null ? { recursionLimit: start.recursionLimit } : {},
		signal: turn.abortSignal
	};
	const nextAgentConfigurationSignature = JSON.stringify({
		instructions: start.instructions,
		tools: start.tools,
		skillsPaths: start.skillsPaths,
		permissionMode: start.permissionMode,
		builtinToolFiltering: start.builtinToolFiltering,
		readableSkillRoots: start.readableSkillRoots
	});
	if (agent == null || agentConfigurationSignature !== nextAgentConfigurationSignature || start.skillsChanged === true) {
		if (agent != null && start.skillsChanged === true) await agent.updateState(config, { skillsMetadata: new Overwrite([]) });
		await closeMcpClient();
		const builtinToolFilteringMiddleware = createBuiltinToolFilteringMiddleware({
			builtinToolFiltering: start.builtinToolFiltering,
			emit: (event) => {
				const turn = currentTurn;
				if (!turn) throw new Error("no active turn");
				turn.emit(event);
			}
		});
		const middleware = [
			...Object.values(createDeepAgentsRepositoryResourceMiddlewares({
				workDir: workdir,
				homeDir,
				skillsPaths: start.skillsPaths
			})),
			createMcpToolErrorMiddleware({
				mcpToolNames: () => mcpToolNames,
				abortSignal: () => currentTurn?.abortSignal
			}),
			responseFormatMiddleware,
			modelMiddleware,
			...builtinToolFilteringMiddleware ? [builtinToolFilteringMiddleware] : []
		];
		const hostTools = buildHostTools(start.tools);
		const hostToolNames = new Set(hostTools.map((hostTool) => hostTool.name));
		const mcpTools = (await loadMcpTools({ mcpServers: start.mcpServers })).filter((externalTool) => !hostToolNames.has(externalTool.name));
		mcpToolNames = new Set(mcpTools.map((mcpTool) => mcpTool.name));
		agent = createDeepAgent({
			tools: [...mcpTools, ...hostTools],
			backend: createLocalShellBackend({ rootDir: workdir }),
			systemPrompt: start.instructions ? { suffix: start.instructions } : void 0,
			...middleware.length > 0 ? { middleware } : {},
			...interruptOn ? { interruptOn } : {},
			checkpointer
		});
		agentConfigurationSignature = nextAgentConfigurationSignature;
	}
	const activeAgent = agent;
	if (activeAgent == null) throw new Error("Deep Agents runtime was not initialized");
	const hostToolNames = new Set((start.tools ?? []).map((t) => t.name));
	const streamEventState = createDeepAgentsStreamEventState();
	currentStreamEventState = streamEventState;
	const emitStreamEvent = createEmitStreamEvent({
		state: streamEventState,
		abortSignal: turn.abortSignal,
		configuredModel: activeModel,
		hostToolNames,
		mcpToolNames,
		structuredOutputToolNames: new Set(currentResponseFormat?.map((format) => format.name)),
		emit
	});
	const readPendingApprovals = async () => {
		try {
			return collectActionRequests(((await activeAgent.getState({ configurable: { thread_id: "bridge-session" } })).tasks ?? []).flatMap((t) => t.interrupts ?? []));
		} catch {
			return [];
		}
	};
	let resumeInput = { messages: [{
		role: "user",
		content: typeof start.prompt === "string" ? start.prompt : start.prompt.map((part) => part.type === "text" ? part : {
			type: "image",
			mimeType: part.mediaType,
			data: part.data
		})
	}] };
	let emittedStructuredOutput = false;
	while (true) {
		const stream = await activeAgent.streamEvents(resumeInput, config);
		for await (const event of stream) {
			emitStreamEvent(event);
			const streamEvent = event;
			const namespace = streamEvent.metadata?.langgraph_checkpoint_ns ?? "";
			const output = streamEvent.data?.output;
			if (!emittedStructuredOutput && streamEvent.event === "on_chain_end" && !namespace.includes("|") && output?.structuredResponse !== void 0) {
				const id = `structured-output-${randomUUID()}`;
				emit({
					type: "text-start",
					id
				});
				emit({
					type: "text-delta",
					id,
					delta: JSON.stringify(output.structuredResponse)
				});
				emit({
					type: "text-end",
					id
				});
				emittedStructuredOutput = true;
			}
		}
		const actionRequests = await readPendingApprovals();
		if (actionRequests.length === 0) break;
		const decisions = [];
		const approvals = actionRequests.map((action) => ({
			action,
			approvalId: `approval-${randomUUID()}`
		}));
		for (const { action, approvalId } of approvals) {
			endTextBlock({
				state: streamEventState,
				emit
			});
			endReasoningBlock({
				state: streamEventState,
				emit
			});
			emit({
				type: "tool-call",
				toolCallId: approvalId,
				toolName: toCommonName(action.name),
				input: JSON.stringify(action.args ?? {}),
				providerExecuted: true,
				nativeName: action.name
			});
			emit({
				type: "tool-approval-request",
				approvalId,
				toolCallId: approvalId
			});
		}
		const decisionPromises = approvals.map(({ approvalId }) => turn.requestToolApproval(approvalId).finally(() => clearHostInputWaiting({
			state: streamEventState,
			toolCallId: approvalId
		})));
		markApprovalsWaiting({
			state: streamEventState,
			emit,
			approvalIds: approvals.map(({ approvalId }) => approvalId)
		});
		const settledDecisions = await Promise.all(decisionPromises);
		for (const [index, { action, approvalId }] of approvals.entries()) {
			const decision = settledDecisions[index];
			if (decision.approved) {
				const queue = streamEventState.approvedToolQueue.get(action.name) ?? [];
				queue.push(approvalId);
				streamEventState.approvedToolQueue.set(action.name, queue);
				decisions.push({ type: "approve" });
			} else {
				emit({
					type: "tool-result",
					toolCallId: approvalId,
					toolName: toCommonName(action.name),
					result: decision.reason ?? "Rejected by user."
				});
				settleHostToolCall({
					state: streamEventState,
					emit,
					toolCallId: approvalId
				});
				decisions.push({
					type: "reject",
					...decision.reason ? { message: decision.reason } : {}
				});
			}
		}
		resumeInput = new Command({ resume: { decisions } });
	}
	endTextBlock({
		state: streamEventState,
		emit
	});
	endReasoningBlock({
		state: streamEventState,
		emit
	});
	flushStep({
		state: streamEventState,
		emit
	});
	emit({
		type: "finish",
		finishReason: { unified: "stop" },
		totalUsage: {
			inputTokens: { total: streamEventState.inputTokens },
			outputTokens: { total: streamEventState.outputTokens }
		}
	});
}
await runBridge({
	bridgeType: "deepagents",
	bridgeStateDir,
	...args.hostDisconnectTimeoutMs !== void 0 ? { hostDisconnectTimeoutMs: Number(args.hostDisconnectTimeoutMs) } : {},
	onStart: async (start, turn) => {
		try {
			await runTurn(start, turn);
		} finally {
			pruneMemorySaver({ saver: checkpointer });
		}
	},
	onStop: async () => {
		await closeMcpClient();
		await saveMemorySaver({
			path: conversationCheckpointPath,
			saver: checkpointer
		});
		return {};
	},
	onDestroy: async () => {
		await closeMcpClient();
		await removeMemorySaverSnapshot(conversationCheckpointPath);
	}
});
async function loadMcpTools({ mcpServers }) {
	if (mcpServers == null || Object.keys(mcpServers).length === 0) return [];
	for (const [name, value] of Object.entries(mcpServers)) if (value == null || typeof value !== "object" || Array.isArray(value)) throw new Error(`DeepAgents MCP server ${JSON.stringify(name)} must be configured with an object value.`);
	mcpClient = new MultiServerMCPClient({
		mcpServers,
		prefixToolNameWithServerName: true,
		additionalToolNamePrefix: "mcp"
	});
	return mcpClient.getTools();
}
async function closeMcpClient() {
	const client = mcpClient;
	mcpClient = void 0;
	mcpToolNames = /* @__PURE__ */ new Set();
	await client?.close();
}
//#endregion
export {};

//# sourceMappingURL=index.mjs.map