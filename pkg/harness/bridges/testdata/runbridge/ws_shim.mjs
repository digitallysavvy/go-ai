// Minimal RFC 6455 server standing in for the `ws` npm package, which is not
// installed where the Go tests run. It implements only the WebSocketServer /
// socket surface the embedded runBridge uses: 'listening', 'connection',
// 'error' (EADDRINUSE comes from the real listening socket), address(),
// close(cb), and per socket send/close/terminate/readyState/bufferedAmount and
// the 'message' / 'close' / 'error' events.
import { createServer } from "node:http";
import { createHash } from "node:crypto";
import { EventEmitter } from "node:events";

const GUID = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11";

// Test hooks for cases.mjs, not part of the `ws` surface: "connection"
// (server socket) after the server's own connection handlers, "closed"
// (server socket) after the socket's own close handlers ran, "held" (server
// socket) when a held socket queued a message.
export const shimEvents = new EventEmitter();

class ShimSocket extends EventEmitter {
	constructor(socket) {
		super();
		this.socket = socket;
		this.readyState = 1;
		this.buffer = Buffer.alloc(0);
		this.fragments = [];
		this.fragmentOpcode = 0;
		this.held = null;
		socket.on("data", (chunk) => {
			this.buffer = Buffer.concat([this.buffer, chunk]);
			this.parse();
		});
		socket.on("error", (err) => this.emit("error", err));
		socket.on("close", () => this.finish(1006, Buffer.alloc(0)));
	}
	get bufferedAmount() {
		return this.socket.writableLength;
	}
	frame(opcode, payload) {
		const n = payload.length;
		let head;
		if (n < 126) head = Buffer.from([0x80 | opcode, n]);
		else if (n < 65536) {
			head = Buffer.alloc(4);
			head[0] = 0x80 | opcode;
			head[1] = 126;
			head.writeUInt16BE(n, 2);
		} else {
			head = Buffer.alloc(10);
			head[0] = 0x80 | opcode;
			head[1] = 127;
			head.writeBigUInt64BE(BigInt(n), 2);
		}
		return Buffer.concat([head, payload]);
	}
	send(data) {
		if (this.readyState !== 1) throw new Error("WebSocket is not open");
		const binary = typeof data !== "string";
		this.socket.write(this.frame(binary ? 2 : 1, binary ? Buffer.from(data) : Buffer.from(data, "utf8")));
	}
	close(code, reason) {
		if (this.readyState !== 1) return;
		this.readyState = 2;
		let payload = Buffer.alloc(0);
		if (code != null) {
			const r = Buffer.from(reason ?? "", "utf8");
			payload = Buffer.alloc(2 + r.length);
			payload.writeUInt16BE(code, 0);
			r.copy(payload, 2);
		}
		this.socket.write(this.frame(8, payload));
		this.closeTimer = setTimeout(() => this.socket.destroy(), 1000);
		this.closeTimer.unref();
	}
	terminate() {
		this.socket.destroy();
	}
	// hold queues the socket's incoming messages instead of emitting them;
	// release emits the queue, in order, synchronously (test hooks).
	hold() {
		this.held ??= [];
	}
	release() {
		const queued = this.held ?? [];
		this.held = null;
		for (const [data, binary] of queued) this.emit("message", data, binary);
	}
	finish(code, reason) {
		if (this.readyState === 3) return;
		this.readyState = 3;
		clearTimeout(this.closeTimer);
		this.emit("close", code, reason);
		shimEvents.emit("closed", this);
	}
	parse() {
		for (;;) {
			const b = this.buffer;
			if (b.length < 2) return;
			const fin = (b[0] & 0x80) !== 0;
			const opcode = b[0] & 0x0f;
			const masked = (b[1] & 0x80) !== 0;
			let len = b[1] & 0x7f;
			let off = 2;
			if (len === 126) {
				if (b.length < 4) return;
				len = b.readUInt16BE(2);
				off = 4;
			} else if (len === 127) {
				if (b.length < 10) return;
				len = Number(b.readBigUInt64BE(2));
				off = 10;
			}
			const total = off + (masked ? 4 : 0) + len;
			if (b.length < total) return;
			let payload = Buffer.from(b.subarray(off + (masked ? 4 : 0), total));
			if (masked) {
				const key = b.subarray(off, off + 4);
				for (let i = 0; i < payload.length; i++) payload[i] ^= key[i % 4];
			}
			this.buffer = b.subarray(total);
			if (opcode === 8) {
				const code = payload.length >= 2 ? payload.readUInt16BE(0) : 1005;
				const reason = payload.length > 2 ? payload.subarray(2) : Buffer.alloc(0);
				if (this.readyState === 1) {
					this.readyState = 2;
					this.socket.write(this.frame(8, payload.subarray(0, 2)));
				}
				this.closeCode = code;
				this.closeReason = reason;
				this.socket.end();
				this.finish(code, reason);
				continue;
			}
			if (opcode === 9) {
				this.socket.write(this.frame(10, payload));
				continue;
			}
			if (opcode === 10) continue;
			if (opcode === 1 || opcode === 2) {
				this.fragmentOpcode = opcode;
				this.fragments = [payload];
			} else if (opcode === 0) this.fragments.push(payload);
			if (fin) {
				const data = Buffer.concat(this.fragments);
				this.fragments = [];
				if (this.held) {
					this.held.push([data, this.fragmentOpcode === 2]);
					shimEvents.emit("held", this);
				} else this.emit("message", data, this.fragmentOpcode === 2);
			}
		}
	}
}

export class WebSocketServer extends EventEmitter {
	constructor({ port, host }) {
		super();
		this.clients = new Set();
		this.http = createServer();
		this.http.on("upgrade", (req, socket) => {
			const key = req.headers["sec-websocket-key"];
			const accept = createHash("sha1").update(key + GUID).digest("base64");
			socket.write(
				"HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: " +
					accept +
					"\r\n\r\n",
			);
			const ws = new ShimSocket(socket);
			this.clients.add(ws);
			ws.on("close", () => this.clients.delete(ws));
			this.emit("connection", ws, req);
			shimEvents.emit("connection", ws);
		});
		this.http.on("error", (err) => this.emit("error", err));
		this.http.listen(port, host, () => this.emit("listening"));
	}
	address() {
		return this.http.listening ? this.http.address() : null;
	}
	close(cb) {
		for (const ws of this.clients) ws.terminate();
		this.http.close(() => cb?.());
	}
}
