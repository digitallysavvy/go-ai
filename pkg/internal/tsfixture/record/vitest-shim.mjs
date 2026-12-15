// Stands in for `vitest` in the TS test files (vitest.config.mjs aliases it):
// re-exports vitest, with `expect` and `vi` wrapped so that every assertion a
// test makes (matcher, modifiers, received value, the EXPECTED argument as the
// test wrote it, source line) and every `vi` helper it uses is written to the
// current test record (setup.mjs). The wrappers call the real vitest first and
// change no behaviour.
import { expect as realExpect, vi as realVi } from 'vitest';
export * from 'vitest';

// Frames of this file are dropped from every stack trace, so that vitest's
// stack arithmetic (inline snapshots find the test's own line by frame offset)
// sees the same frames as without the wrapper.
if (!globalThis.__recStackPatched) {
  globalThis.__recStackPatched = true;
  const prev = Error.prepareStackTrace;
  Error.prepareStackTrace = (err, sites) => {
    const kept = sites.filter(s => !String(s.getFileName() ?? '').endsWith('vitest-shim.mjs'));
    if (prev) return prev(err, kept);
    return String(err) + kept.map(s => '\n    at ' + s).join('');
  };
}

const MODS = new Set(['not', 'resolves', 'rejects']);

function cur() { return globalThis.__recCur; }

function callSite() {
  const lines = (new Error().stack ?? '').split('\n');
  for (const l of lines) {
    const m = /\((?:file:\/\/)?([^()]*\.test\.tsx?):(\d+):(\d+)\)|at (?:file:\/\/)?([^()\s]*\.test\.tsx?):(\d+):(\d+)/.exec(l);
    if (m) return { line: Number(m[2] ?? m[5]), col: Number(m[3] ?? m[6]) };
  }
  return null;
}

const snapCache = new Map();
const snapCounter = new Map();
// The snapshot text a `toMatchSnapshot()` compares with, from the committed
// __snapshots__/<file>.snap: the expected value is the TS repository's own.
function snapshotExpected(name) {
  const st = realExpect.getState();
  const file = st.testPath;
  if (!file) return undefined;
  const snapFile = file.replace(/([^/]+)$/, '__snapshots__/$1.snap');
  let snaps = snapCache.get(snapFile);
  if (snaps === undefined) {
    snaps = null;
    try {
      const fs = globalThis.process.getBuiltinModule('node:fs');
      const code = fs.readFileSync(snapFile, 'utf8');
      const exp = {};
      new Function('exports', code)(exp);
      snaps = exp;
    } catch (e) { /* no snapshot file */ }
    snapCache.set(snapFile, snaps);
  }
  if (!snaps) return undefined;
  const ck = file + '\0' + name;
  const n = (snapCounter.get(ck) ?? 0) + 1;
  snapCounter.set(ck, n);
  return snaps[`${name} ${n}`];
}

function begin(ctx, matcher, args) {
  const c = cur();
  if (!c) return null;
  const rec = { i: c.assertions.length, matcher, mods: ctx.mods.slice(), line: callSite()?.line ?? null, lastCall: c.fncalls.length - 1 };
  if (ctx.soft) rec.soft = true;
  if (ctx.src !== undefined) rec.src = ctx.src;
  const flags = new Set();
  const g = globalThis.__recWithFlags;
  const R = g(() => {
    const out = {};
    const a = ctx.actual;
    if (matcher.startsWith('toHaveBeen') || matcher.startsWith('toHaveReturned') || matcher.startsWith('toHaveLast') || matcher.startsWith('toHaveNth')) {
      rec.spy = true;
      out.received = globalThis.__recSer(a?.mock ? { calls: a.mock.calls, results: a.mock.results?.map(r => r.type) } : a);
    } else if (typeof a === 'function' && ctx.thrown && matcher.startsWith('toThrow')) {
      out.received = { $call: true };
    } else if (!ctx.mods.includes('resolves') && !ctx.mods.includes('rejects')) {
      out.received = globalThis.__recSer(ctx.rawActual ?? a);
    }
    out.expected = args.map(x => globalThis.__recSer(x));
    return out;
  }, true);
  rec.received = R.out.received;
  rec.expected = R.out.expected;
  if (R.flags.length) rec.flags = R.flags;
  if (matcher === 'toMatchSnapshot') {
    const st = realExpect.getState();
    const exp = snapshotExpected(st.currentTestName);
    rec.snapshot = exp === undefined ? { missing: true } : { text: exp };
  }
  c.assertions.push(rec);
  return rec;
}

function settle(ctx, rec) {
  if (!rec) return;
  const mod = ctx.mods.includes('rejects') ? 'rejected' : ctx.mods.includes('resolves') ? 'resolved' : null;
  if (!mod) return;
  rec.settled = mod;
  Promise.resolve(ctx.rawActual ?? ctx.actual).then(
    v => { const r = globalThis.__recWithFlags(() => globalThis.__recSer(v), true); rec.received = r.out; rec.receivedState = 'resolved'; if (r.flags.length) rec.flags = [...new Set([...(rec.flags ?? []), ...r.flags])].sort(); },
    e => { const r = globalThis.__recWithFlags(() => globalThis.__recSer(e), true); rec.received = r.out; rec.receivedState = 'rejected'; if (r.flags.length) rec.flags = [...new Set([...(rec.flags ?? []), ...r.flags])].sort(); },
  );
}

const matcher0 = (p) => p.startsWith('toThrow');
function wrapChain(real, ctx) {
  return new Proxy(real, {
    get(t, p) {
      const v = Reflect.get(t, p, t);
      if (typeof p === 'symbol') return v;
      if (MODS.has(p)) return wrapChain(v, { ...ctx, mods: [...ctx.mods, p] });
      if (typeof v !== 'function') return v;
      return (...args) => {
        const rec = begin(ctx, p, args);
        settle(ctx, rec);
        let r;
        try { r = v.apply(t, args); } catch (e) { if (rec) { rec.failed = true; rec.failure = String(e?.message ?? e).slice(0, 400); } throw e; }
        if (rec && ctx.thrown && matcher0(p)) rec.lastCall = cur() ? cur().fncalls.length - 1 : -1;
        if (rec && ctx.thrown && 'e' in ctx.thrown) rec.thrown = globalThis.__recWithFlags(() => globalThis.__recSer(ctx.thrown.e), true).out;
        if (r && typeof r.then === 'function') {
          return r.then(x => x, e => { if (rec) { rec.failed = true; rec.failure = String(e?.message ?? e).slice(0, 400); } throw e; });
        }
        return r;
      };
    },
  });
}

function makeAssertion(realFn, actual, extra, soft, src) {
  let passed = actual;
  const ctx = { actual, mods: [], soft, src };
  // A plain function under toThrow: wrap it to keep what it threw.
  if (typeof actual === 'function' && !actual._isMockFunction && !actual.mock) {
    const thrown = {};
    passed = function (...a) { try { return actual.apply(this, a); } catch (e) { thrown.e = e; throw e; } };
    ctx.thrown = thrown;
    ctx.rawActual = undefined;
  }
  const real = realFn(passed, ...extra);
  const c = wrapChain(real, ctx);
  if (typeof actual === 'function' && ctx.thrown) {
    // received is the function itself for toThrow; the thrown error is kept in rec.thrown
  }
  return c;
}

export const expect = new Proxy(realExpect, {
  apply(t, th, args) {
    const [actual, ...rest] = args;
    const src = globalThis.__recSrc; globalThis.__recSrc = undefined;
    return makeAssertion((a, ...r) => t(a, ...r), actual, rest, false, src);
  },
  get(t, p) {
    const v = Reflect.get(t, p, t);
    if (p === 'soft' && typeof v === 'function') {
      return (actual, ...rest) => { const src = globalThis.__recSrc; globalThis.__recSrc = undefined; return makeAssertion((a, ...r) => v.call(t, a, ...r), actual, rest, true, src); };
    }
    if (p === 'poll' && typeof v === 'function') {
      return (...a) => { const c = cur(); if (c) c.assertions.push({ i: c.assertions.length, matcher: 'poll', mods: [], flags: ['poll'], line: callSite()?.line ?? null }); return v.apply(t, a); };
    }
    return v;
  },
});

// `vi` helpers a test uses. Fake timers, spies on globals and module mocks
// change what the unit under test sees, so a record that uses them is partial.
// Only helpers that do not read their caller's stack are wrapped (vi.mock and
// vi.importActual resolve paths from it): module mocks are found by the config's
// source scan instead (vitest.config.mjs).
const WATCH = new Set(['useFakeTimers', 'setSystemTime', 'advanceTimersByTime', 'advanceTimersByTimeAsync', 'advanceTimersToNextTimer', 'runAllTimers', 'runAllTimersAsync', 'runOnlyPendingTimers', 'runOnlyPendingTimersAsync', 'spyOn', 'stubGlobal', 'stubEnv', 'fn', 'waitFor', 'waitUntil']);
globalThis.__recFileVi ??= new Set();
// Patched in place (the object stays the real `vi`): a wrapper object breaks
// vitest's hoisted-mock handling.
for (const p of WATCH) {
  const orig = realVi[p];
  if (typeof orig !== 'function' || orig.__recWrapped) continue;
  const w = function (...a) {
    const c = cur();
    if (c) c.vi[p] = (c.vi[p] ?? 0) + 1; else globalThis.__recFileVi.add(p);
    return orig.apply(this, a);
  };
  w.__recWrapped = true;
  try { realVi[p] = w; } catch (e) { /* not writable */ }
}
