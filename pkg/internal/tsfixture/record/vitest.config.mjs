import { defineConfig } from 'vitest/config';
import fs from 'node:fs';
import path from 'node:path';
import { createRequire } from 'node:module';
const ts = createRequire(import.meta.url)('typescript');
const W = path.resolve(import.meta.dirname, '..');
const pkgs = {};
for (const d of fs.readdirSync(path.join(W, 'packages'))) {
  const pj = path.join(W, 'packages', d, 'package.json');
  if (fs.existsSync(pj)) pkgs[JSON.parse(fs.readFileSync(pj, 'utf8')).name] = path.join(W, 'packages', d);
}
function resolveSrc(id) {
  if (id === '@ai-sdk/test-server' ) return path.join(W, 'rec/test-server/index.ts');
  if (id === '@ai-sdk/test-server/with-vitest') return path.join(W, 'rec/test-server/with-vitest.ts');
  const m = /^(@[^/]+\/[^/]+|[^@/][^/]*)(\/.*)?$/.exec(id);
  if (!m || !pkgs[m[1]]) return null;
  const sub = (m[2] || '').replace(/^\//, '');
  const base = path.join(pkgs[m[1]], 'src');
  const cands = sub ? [path.join(base, sub, 'index.ts'), path.join(base, sub + '.ts'), path.join(pkgs[m[1]], sub, 'index.ts')] : [path.join(base, 'index.ts')];
  return cands.find(c => fs.existsSync(c)) ?? null;
}
// REC_FN_AUTO=1: record the exported functions of every source file that has a sibling .test.ts
const FN_AUTO = !!process.env.REC_FN_AUTO;
const FN_FILES = (process.env.REC_FN_FILES ?? '').split(',').filter(Boolean);
// Rewrites `export function f` / `export const f =` into plain declarations and
// re-exports a recording wrapper of each under the same name. Calls inside the
// module reach the original, so only calls from outside are recorded.
function wrapExports(code, id) {
  const names = [];
  code = code.replace(/^export (async function\*?|function\*?|const) ([A-Za-z0-9_$]+)/gm, (m, kw, name) => { names.push(name); return kw + ' ' + name; });
  const rel = path.relative(W, id);
  for (const n of new Set(names)) code += `\nconst __rec_${n} = globalThis.__recWrapFn(${JSON.stringify(rel)}, ${JSON.stringify(n)}, ${n});\nexport { __rec_${n} as ${n} };`;
  return code;
}
// Rewrites each `expect(arg)` / `expect.soft(arg)` callee to
// `(globalThis.__recSrc = "<text of arg>", expect)`, so the shim can store the
// source of the received expression next to the value (a comma expression:
// the call itself is unchanged and nothing moves between lines).
function tagExpects(code, id) {
  let sf;
  try { sf = ts.createSourceFile(id, code, ts.ScriptTarget.Latest, true, id.endsWith('x') ? ts.ScriptKind.TSX : ts.ScriptKind.TS); } catch (e) { return code; }
  const edits = [];
  const visit = (n) => {
    if (ts.isCallExpression(n)) {
      const f = n.expression;
      const isExpect = (ts.isIdentifier(f) && f.text === 'expect') || (ts.isPropertyAccessExpression(f) && ts.isIdentifier(f.expression) && f.expression.text === 'expect' && f.name.text === 'soft');
      if (isExpect && n.arguments.length > 0) {
        const text = n.arguments[0].getText(sf).replace(/\s+/g, ' ').slice(0, 400);
        edits.push([f.getStart(sf), f.getEnd(), `(globalThis.__recSrc=${JSON.stringify(text)},${f.getText(sf)})`]);
      }
    }
    ts.forEachChild(n, visit);
  };
  visit(sf);
  edits.sort((a, b) => b[0] - a[0]);
  for (const [s, e, r] of edits) code = code.slice(0, s) + r + code.slice(e);
  return code;
}
const OUT = process.env.REC_OUT;
// A package may define build-time constants in its own vitest config
// (bridge package.json texts, ...): take its `define`, nothing else.
let ownDefine = {};
for (const n of ['vitest.node.config.js', 'vitest.config.js', 'vitest.config.mjs', 'vitest.config.ts']) {
  const p = path.join(process.cwd(), n);
  if (!fs.existsSync(p)) continue;
  try { const m = await import(p); const c = typeof m.default === 'function' ? await m.default({ mode: 'test', command: 'serve' }) : m.default; ownDefine = { ...ownDefine, ...(c?.define ?? {}) }; } catch (e) { /* the package config needs a build: no defines */ }
  break;
}
export default defineConfig({
  // Keep Vite's cache in the scratch directory, never in a linked TS
  // checkout node_modules (NO_INSTALL=1 leaves the checkout read-only).
  cacheDir: path.join(W, 'rec/.vite'),
  plugins: [{
    name: 'rec', enforce: 'pre',
    resolveId(id, importer) {
      // test files and test helpers import the recording shim, which wraps expect and vi
      if (!process.env.REC_NOSHIM && id === 'vitest' && importer && /\/packages\//.test(importer) && !/node_modules/.test(importer)) return path.join(W, 'rec/vitest-shim.mjs');
      return resolveSrc(id);
    },
    transform(code, id) {
      // REC_FN_FILES: comma-separated source paths (relative to the repo) whose
      // exported functions are recorded (arguments and result of each outermost call).
      if (!/\.test\.tsx?$/.test(id) && !/node_modules/.test(id) && (FN_FILES.some(f => id.endsWith('/' + f)) || (FN_AUTO && /\/packages\/[^/]+\/src\//.test(id) && /\.ts$/.test(id) && fs.existsSync(id.replace(/\.ts$/, '.test.ts'))))) return wrapExports(code, id);
      if (!/\.test\.tsx?$/.test(id)) return null;
      // xai-provider.test.ts mocks the responses model module with a factory
      // that lacks the `xaiResponsesSupportedUrls` export xai-batch.ts reads;
      // add it to the mock at transform time (the TS test file is untouched).
      if (/packages\/xai\/src\/xai-provider\.test\.ts$/.test(id)) {
        code = code.replace("XaiResponsesLanguageModel: vi.fn(),", "XaiResponsesLanguageModel: vi.fn(), xaiResponsesSupportedUrls: {},");
      }
      code = tagExpects(code, id);
      if (/\bvi\.(mock|doMock|hoisted)\(/.test(code)) code = "globalThis.__recFileVi ??= new Set(); globalThis.__recFileVi.add('mock');\n" + code;
      return code.replace(/\.(do(?:Generate|Stream|Embed|Rerank|Start|Status|Decide|Extract|GetBatchResults|StartBatch|GetBatchStatus|CancelBatch|CreateClientSecret|CreateWebRTCSession)|parseServerEvent|serializeClientEvent)\(/g, '.__cap_$1(');
    },
  }],
  esbuild: { tsconfigRaw: '{"compilerOptions":{"target":"ES2022","useDefineForClassFields":true}}' },
  define: { __PACKAGE_VERSION__: JSON.stringify('0.0.0-test'), ...ownDefine },
  test: { environment: 'node', include: ['**/*.test.ts'], setupFiles: [path.join(W, 'rec/setup.mjs')], reporters: ['dot', 'json'], outputFile: { json: path.join(OUT ?? W, path.basename(process.cwd()) + '.status.json') }, testTimeout: 20000 },
});
