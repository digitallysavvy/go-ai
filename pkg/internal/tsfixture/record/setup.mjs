import { beforeEach, afterEach, expect } from 'vitest';
import fs from 'node:fs';
import path from 'node:path';
import { createHash } from 'node:crypto';

// A string or byte array longer than this is recorded as its length, hash and head (flag 'truncated').
const MAXSTR = 1_000_000;

const OUT = process.env.REC_OUT;
let cur = null;

// Reasons a serialised value cannot be replayed from JSON alone. ser() adds
// them to FLAGS while a caller collects them with withFlags(); a record whose
// flags are not empty is partial (see tsrecjoin). In ASSERT mode (values of
// assertions) undefined, NaN and the infinities keep a marker, because the
// matchers tell them from null; the wire hooks keep the older JSON form.
let FLAGS = null;
let ASSERT = false;
const flag = (f) => { if (FLAGS) FLAGS.add(f); };
function withFlags(fn, assertMode = false) {
  const prevF = FLAGS, prevA = ASSERT;
  FLAGS = new Set(); ASSERT = assertMode;
  try { const out = fn(); return { out, flags: [...FLAGS].sort() }; } finally { FLAGS = prevF; ASSERT = prevA; }
}
globalThis.__recWithFlags = withFlags;
const ASYM = Symbol.for('vitest.asymmetricMatcher');
function ser(v, depth = 0, seen = new Set()) {
  if (v === undefined) return ASSERT ? { $undefined: true } : undefined;
  if (typeof v === 'string') {
    if (v.length <= MAXSTR) return v;
    flag('truncated');
    return { $trunc: { len: v.length, sha256: createHash('sha256').update(v).digest('hex'), head: v.slice(0, 64) } };
  }
  if (v === null || typeof v === 'boolean') return v;
  if (typeof v === 'number') return !ASSERT || Number.isFinite(v) ? v : { $num: String(v) };
  if (typeof v === 'bigint') return Number(v);
  if (typeof v === 'symbol') { flag('symbol'); return { $symbol: String(v) }; }
  if (typeof v === 'function') {
    if (v._isMockFunction || v.mock) { flag('spy'); return { $fn: true, spy: true }; }
    flag('function'); return { $fn: true, name: v.name };
  }
  if (v instanceof Uint8Array || v instanceof ArrayBuffer || ArrayBuffer.isView(v)) {
    const b = v instanceof ArrayBuffer ? Buffer.from(v) : Buffer.from(v.buffer, v.byteOffset, v.byteLength);
    if (b.length > MAXSTR) { flag('truncated'); return { $trunc: { len: b.length, sha256: createHash('sha256').update(b).digest('hex'), head: b.subarray(0, 48).toString('base64') } }; }
    const o = { $bytes: b.toString('base64') };
    if (!(v instanceof Uint8Array) && !(v instanceof ArrayBuffer)) o.type = v.constructor.name;
    return o;
  }
  if (v instanceof URL) return { $url: v.href };
  if (v instanceof RegExp) return { $regexp: { source: v.source, flags: v.flags } };
  if (v instanceof Date) return Number.isNaN(v.getTime()) ? null : { $date: v.toISOString() }; // an Invalid Date is null, like JSON.stringify
  if (v instanceof Error) {
    if (seen.has(v) || depth > 14) { flag('circular'); return { $circular: true }; }
    seen.add(v);
    try {
    const o = { $error: { name: v.name, message: v.message } };
    for (const k of ['statusCode', 'url', 'responseBody', 'isRetryable', 'data', 'type', 'code', 'param']) if (v[k] !== undefined) o.$error[k] = ser(v[k], depth + 1, seen);
    if (ASSERT) {
      if (v.cause !== undefined) o.$error.cause = ser(v.cause, depth + 1, seen);
      const cn = v.constructor?.name; if (cn && cn !== v.name) o.$error.cls = cn;
    }
    return o;
    } finally { seen.delete(v); }
  }
  if (typeof v === 'object') {
    if (v[ASYM] !== undefined || v.$$typeof === ASYM) {
      const cn = v.constructor?.name;
      if (cn === 'Any') return { $asym: 'Any', cls: v.sample?.name, inverse: !!v.inverse };
      if (cn === 'Anything') return { $asym: 'Anything', inverse: !!v.inverse };
      return { $asym: cn, sample: ser(v.sample, depth + 1, seen), inverse: !!v.inverse };
    }
    if (typeof v.aborted === 'boolean' && typeof v.addEventListener === 'function') return undefined; // AbortSignal
    if (v instanceof ReadableStream) { flag('stream'); return { $stream: true }; }
    if (typeof Blob !== 'undefined' && v instanceof Blob) { flag('blob'); return { $blob: true, size: v.size, type: v.type }; }
    if (seen.has(v) || depth > 14) { flag('circular'); return { $circular: true }; }
    seen.add(v);
    let out;
    if (Array.isArray(v)) out = v.map(x => ser(x, depth + 1, seen) ?? null);
    else if (v instanceof Map) out = { $map: [...v.entries()].map(([k, x]) => [ser(k, depth + 1, seen), ser(x, depth + 1, seen)]) };
    else if (v instanceof Set) out = { $set: [...v].map(x => ser(x, depth + 1, seen)) };
    else {
      const proto = Object.getPrototypeOf(v);
      if (proto !== Object.prototype && proto !== null) flag('class-instance:' + (v.constructor?.name ?? '?'));
      out = {};
      for (const k of Object.keys(v)) {
        const x = ser(v[k], depth + 1, seen);
        if (x !== undefined) out[k] = x;
      }
    }
    seen.delete(v);
    return out;
  }
  return String(v);
}
globalThis.__recSer = ser;
globalThis.__recWrapFn = (file, name, fn) => {
  if (typeof fn !== 'function') return fn;
  // keep classes, constructors with methods and functions that carry properties as they are
  if (/^class[\s{]/.test(Function.prototype.toString.call(fn))) return fn;
  if (Object.getOwnPropertyNames(fn).some(k => !['length', 'name', 'prototype', 'arguments', 'caller'].includes(k)) || Object.getOwnPropertySymbols(fn).length) return fn;
  if (fn.prototype && Object.getOwnPropertyNames(fn.prototype).length > 1) return fn;
  const w = function (...args) {
    const c = globalThis.__recCur;
    // Only the outermost call of the unit is recorded (not the calls its own
    // helpers make to other wrapped functions), with undefined kept.
    if (!c || globalThis.__recDepth > 0) return fn.apply(this, args);
    const rec = { fn: name, file, args: undefined };
    const a = withFlags(() => ser(args), true); rec.args = a.out; if (a.flags.length) rec.argsFlags = a.flags;
    c.fncalls.push(rec);
    let r;
    globalThis.__recDepth = (globalThis.__recDepth ?? 0) + 1;
    let async = false;
    try { r = fn.apply(this, args); } catch (e) { rec.error = withFlags(() => ser(e), true).out; throw e; } finally { if (!async && !(r && typeof r.then === 'function')) globalThis.__recDepth--; }
    if (r && typeof r.then === 'function') {
      async = true;
      return r.then(v => { globalThis.__recDepth--; setRes(rec, 'result', v, true); return v; }, e => { globalThis.__recDepth--; rec.error = withFlags(() => ser(e), true).out; throw e; });
    }
    setRes(rec, 'result', r, true);
    return r;
  };
  try { Object.defineProperty(w, 'name', { value: fn.name }); } catch (e) {}
  return w;
};

globalThis.__recHttpStart = (url, request) => {
  if (!cur) return null;
  const headers = {};
  request.headers.forEach((v, k) => { headers[k] = v; });
  const rec = { routeUrl: url, method: request.method, url: request.url, headers };
  cur.http.push(rec);
  return rec;
};
globalThis.__recHttpResponse = (rec, response) => {
  if (!rec) return;
  const r = { type: response.type, headers: response.headers ?? {} };
  if (response.type === 'json-value') r.body = ser(response.body);
  else if (response.type === 'stream-chunks') r.chunks = response.chunks;
  else if (response.type === 'binary') r.bodyB64 = Buffer.from(response.body).toString('base64');
  else if (response.type === 'error') { r.status = response.status ?? 500; r.body = response.body ?? 'Error'; }
  else if (response.type === 'empty') r.status = response.status ?? 200;
  rec.response = r;
};

// Some TS tests inject a mock `fetch` into the model config instead of using the
// test server. Wrap config.fetch once so those exchanges are recorded in the
// same shape the test server hook writes (marked mockFetch).
function recordMockFetch(cfg) {
  if (!cfg || typeof cfg.fetch !== 'function' || cfg.fetch.__recWrapped) return;
  const orig = cfg.fetch;
  const wrapped = async function (input, init) {
    const c = globalThis.__recCur;
    let rec = null;
    if (c) {
      try {
        const req = typeof Request !== 'undefined' && input instanceof Request ? input : null;
        const url = req ? req.url : input instanceof URL ? input.href : String(input);
        const headers = {};
        const h = init?.headers ?? req?.headers;
        if (h) {
          if (typeof h.forEach === 'function' && !Array.isArray(h)) h.forEach((v, k) => { headers[String(k).toLowerCase()] = v; });
          else if (Array.isArray(h)) for (const [k, v] of h) headers[String(k).toLowerCase()] = v;
          else for (const k of Object.keys(h)) headers[k.toLowerCase()] = h[k];
        }
        rec = { routeUrl: url, method: init?.method ?? req?.method ?? 'GET', url, headers, mockFetch: true };
        const body = init?.body;
        if (typeof body === 'string') rec.bodyB64 = Buffer.from(body).toString('base64');
        else if (body instanceof Uint8Array || body instanceof ArrayBuffer) rec.bodyB64 = Buffer.from(body).toString('base64');
        else if (typeof FormData !== 'undefined' && body instanceof FormData) {
          // serialize the multipart body the way fetch would send it
          const r = new Response(body);
          rec.headers['content-type'] = r.headers.get('content-type');
          rec.bodyB64 = Buffer.from(await r.arrayBuffer()).toString('base64');
        }
        c.http.push(rec);
      } catch (e) { rec = null; }
    }
    const res = await orig.apply(this, arguments);
    // The wrapped fetch may end in the test server, whose hook already
    // recorded the exchange: keep that one only.
    if (rec && globalThis.__recCur) {
      const list = globalThis.__recCur.http;
      const i = list.indexOf(rec);
      if (i >= 0 && list.slice(i + 1).some(x => !x.mockFetch)) {
        list.splice(i, 1);
        rec = null;
      }
    }
    if (rec) {
      try {
        const clone = res.clone();
        const rh = {};
        res.headers.forEach((v, k) => { rh[k] = v; });
        const ct = res.headers.get('content-type') ?? '';
        if (!res.ok) rec.response = { type: 'error', status: res.status, headers: rh, body: await clone.text() };
        else if (ct.includes('event-stream')) rec.response = { type: 'stream-chunks', headers: rh, chunks: [await clone.text()] };
        else if (ct.includes('json')) {
          const text = await clone.text();
          try { rec.response = { type: 'json-value', headers: rh, body: JSON.parse(text) }; }
          catch (e) { rec.response = { type: 'binary', headers: rh, bodyB64: Buffer.from(text).toString('base64') }; }
        } else rec.response = { type: 'binary', headers: rh, bodyB64: Buffer.from(await clone.arrayBuffer()).toString('base64') };
      } catch (e) { /* unreadable: the replay skips the test */ }
    }
    return res;
  };
  wrapped.__recWrapped = true;
  try { cfg.fetch = wrapped; } catch (e) { /* frozen config */ }
}

let curHeadersRec = null;
function watchHeaders(c) {
  if (c.headers.__recWrapped) return;
  const orig = c.headers;
  const keep = (h) => {
    const rec = curHeadersRec;
    if (!rec || !rec.model?.config || rec.model.config.headers !== undefined) return;
    try { rec.model.config.headers = ser(h); } catch (e) {}
  };
  const wrapped = function (...a) {
    const r = orig.apply(this, a);
    if (r && typeof r.then === 'function') r.then(keep, () => {}); else keep(r);
    return r;
  };
  wrapped.__recWrapped = true;
  try { c.headers = wrapped; } catch (e) { /* frozen config: no headers recorded */ }
}

const names = ['doGenerate','doStream','doEmbed','doRerank','doStart','doStatus','doDecide','doExtract','doGetBatchResults','doStartBatch','doGetBatchStatus','doCancelBatch','doCreateClientSecret','doCreateWebRTCSession','parseServerEvent','serializeClientEvent'];
let instSeq = 0;
function setRes(rec, key, v, assertMode = false) {
  const a = withFlags(() => ser(v), assertMode);
  rec[key] = a.out;
  if (a.flags.length) rec.resultFlags = [...new Set([...(rec.resultFlags ?? []), ...a.flags])].sort();
}
for (const n of names) {
  Object.defineProperty(Object.prototype, '__cap_' + n, {
    enumerable: false, configurable: true, writable: true,
    value: function (...args) {
      const rec = { method: n, args: undefined, model: undefined };
      { const a = withFlags(() => ser(args)); rec.args = a.out; if (a.flags.length) rec.argsFlags = a.flags; }
      try {
        rec.model = { modelId: this.modelId, provider: this.provider, cls: this.constructor?.name };
        if (n === 'parseServerEvent' || n === 'serializeClientEvent') { if (!this.__recInst) Object.defineProperty(this, '__recInst', { value: ++instSeq, enumerable: false }); rec.model.inst = this.__recInst; }
        if (this.config ?? this.model?.config) { // a decision model wraps a language model
          const c = this.config ?? this.model.config;
          rec.model.config = { provider: c.provider, baseURL: c.baseURL };
          // plain settings (booleans, numbers, strings, string lists) that change behavior
          for (const k of Object.keys(c)) {
            const v = c[k];
            if (['provider', 'baseURL', 'headers', 'url'].includes(k)) continue;
            if (['boolean', 'number', 'string'].includes(typeof v) || (Array.isArray(v) && v.every(x => typeof x === 'string'))) rec.model.config[k] = v;
          }
          rec.model.config.hasTransformRequestBody = typeof c.transformRequestBody === 'function';
          // Never call a headers supplier ourselves (a test may count the
          // token supplier calls behind it): wrap it once and keep what the
          // SDK's own call returns for the current recorded call.
          if (typeof c.headers === 'function') watchHeaders(c);
          else try { rec.model.config.headers = ser(c.headers); } catch (e) {}
          curHeadersRec = rec;
          try { if (typeof c.url === 'function') rec.model.config.url = c.url({ modelId: this.modelId, path: '/PATH' }); } catch (e) {}
        }
      } catch (e) {}
      if (cur) cur.calls.push(rec);
      try { recordMockFetch(this.config ?? this.model?.config); } catch (e) {} // decision models wrap a language model
      let r;
      try { r = this[n](...args); } catch (e) { rec.error = ser(e); throw e; }
      if (r && typeof r.then === 'function') {
        return r.then(v => {
          if (v && typeof v === 'object' && v.stream) {
            const { stream, ...rest } = v; setRes(rec, 'result', rest); rec.streamed = true;
            // Record the parts the test reads (streamDone once it read them
            // all, streamError when the stream failed).
            if (typeof ReadableStream !== 'undefined' && stream instanceof ReadableStream) {
              rec.parts = [];
              const reader = stream.getReader();
              v.stream = new ReadableStream({
                async pull(ctl) {
                  try {
                    const { done, value } = await reader.read();
                    if (done) { rec.streamDone = true; ctl.close(); return; }
                    rec.parts.push(ser(value) ?? null);
                    ctl.enqueue(value);
                  } catch (e) { rec.streamError = ser(e); ctl.error(e); }
                },
                cancel(reason) { return reader.cancel(reason); },
              });
            }
          }
          else setRes(rec, 'result', v);
          return v;
        }, e => { rec.error = ser(e); throw e; });
      }
      setRes(rec, 'result', r);
      return r;
    },
  });
}

// ---- per-test state and output -------------------------------------------
const fileSeq = new Map();
const PIN = process.env.REC_PIN ?? '';
beforeEach(() => {
  const st = expect.getState();
  const n = (fileSeq.get(st.testPath) ?? 0) + 1;
  fileSeq.set(st.testPath, n);
  cur = { seq: n, calls: [], http: [], fncalls: [], assertions: [], vi: {} };
  globalThis.__recCur = cur;
  globalThis.__recDepth = 0;
});
afterEach(() => {
  const st = expect.getState();
  const rel = path.relative(process.cwd(), st.testPath ?? 'unknown');
  const entry = {
    file: rel, test: st.currentTestName, seq: cur.seq, calls: cur.calls, http: cur.http,
    fncalls: cur.fncalls, assertions: cur.assertions, assertionCalls: st.assertionCalls,
    expectedAssertions: st.expectedAssertionsNumber ?? null, vi: cur.vi,
    fileVi: globalThis.__recFileVi ? [...globalThis.__recFileVi].sort() : [],
  };
  fs.mkdirSync(OUT, { recursive: true });
  fs.appendFileSync(path.join(OUT, path.basename(process.cwd()) + '.jsonl'), JSON.stringify(entry) + '\n');
  cur = null;
  globalThis.__recCur = null;
});
