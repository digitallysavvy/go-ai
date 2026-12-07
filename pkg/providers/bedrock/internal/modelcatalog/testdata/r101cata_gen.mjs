// Generates testdata/r101cata_bedrock_unlisted.json from the TS catalog
// (packages/amazon-bedrock/src/amazon-bedrock-model-catalog.ts): run from the
// directory that holds a copy of the functions as diff_ts.ts:
//   sed -n '/^function getUnlistedLanguageModelRow/,/^\/\/ Language model entries/p' <TS catalog> > diff_ts.ts
//   echo 'export { getUnlistedLanguageModelRow };' >> diff_ts.ts
//   node gen_bedrock.mjs <TS catalog> > r101cata_bedrock_unlisted.json
import { getUnlistedLanguageModelRow as f } from './diff_ts.ts';
import fs from 'node:fs';
const src = fs.readFileSync(process.argv[2], 'utf8');
const body = src.slice(src.indexOf('const languageModelDefinitions = {'), src.indexOf('} satisfies Record<string, AmazonBedrockLanguageModelRow>;'));
const listed = new Set([...body.matchAll(/\n  '([^']+)': \{/g)].map(m => m[1]));
let seed = 12345;
const rnd = n => { seed = (seed + 0x6D2B79F5) | 0; let t = Math.imul(seed ^ (seed >>> 15), 1 | seed); t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t; return (((t ^ (t >>> 14)) >>> 0) % n); };
const pre = ['', 'us.', 'eu.', 'global.', 'apac.', 'x.y.', 'arn:aws:bedrock:us-east-1:1:inference-profile/us.', 'arn:aws:bedrock:us-east-1:1:application-inference-profile/'];
const fam = ['anthropic.claude-', 'claude-', 'anthropic.', 'openai.', 'openai.gpt-oss-', 'openai.gpt-', 'mistral.', 'amazon.nova-2-lite-v1:0', 'meta.', 'claude-v', 'anthropic.claude-instant', 'anthropic.claude-3-5-', 'anthropic.claude-3-'];
const mid = ['opus', 'sonnet', 'haiku', 'fable', 'opus-4', 'opus-4-1', 'opus-4-7', 'opus-4-8', 'sonnet-4-6', 'sonnet-4-5', 'haiku-4-5', 'opus-5', 'sonnet-5', 'sonnet-5-5', 'opus-5-5', 'haiku-5-5', 'fable-5', 'fable-5-1', 'fable-5-2', 'opus-4-10', 'opus-4-123', 'opus-4-5x', 'haiku-3', 'sonnet-3-7', '2', '2.1', '3', 'instant', 'v2', 'gpt-5.5', 'oss-120b', 'x', 'future-9', 'opus-6', 'sonnet-4', 'opus-4-', '-5'];
const suf = ['', '-20250514', '-v1', '-v1:0', ':0', '-20250514-v1:0', '-preview', '.1', '-1', ':1:2', '-20250514-v2', '\n', '\r', ' ', '-v', 'x', '-2025051', '-202505145'];
const toks = ['claude-', 'anthropic', '.', '-', ':', '4', '5', '10', 'opus', 'sonnet', 'haiku', 'v1', 'v', '2', '3', '20250514', 'openai', 'gpt-oss-', 'mistral.', 'amazon.nova-2-lite-v1:0', 'application-inference-profile/', '\n', 'instant', 'fable', 'é'];
const ids = new Set();
for (const p of pre) for (const a of fam) for (const m of mid) for (const s of suf) if (rnd(300) === 0) ids.add(p + a + m + s);
for (let i = 0; i < 500; i++) { let s = ''; for (let n = rnd(9) + 1; n > 0; n--) s += toks[rnd(toks.length)]; ids.add(s); }
for (const x of ['', 'anthropic', 'openai.', 'openai.x', 'us.openai.gpt-5.5', 'openai.gpt\r5', 'openai.gpt\n5', 'openai.gpt 5', 'us.amazon.nova-2-lite-v1:0', 'my.mistral.large', 'anthropic.claude-opus-4-60-v1', 'global.anthropic.claude-haiku-5-5', 'anthropic.claude-haiku-5-5-9'])
  ids.add(x);
for (const k of [...src.slice(src.indexOf("const unlistedClaudeStructuredOutput"), src.indexOf("function getUnlistedClaudeStructuredOutput")).matchAll(/'(claude-[a-z0-9-]+)':/g)].map(m => m[1])) for (const x of ["us.anthropic." + k + "-20250514-v1:0", "anthropic." + k + "-v1:0", "anthropic." + k, "global.anthropic." + k + ":0", "anthropic." + k + "-preview", "anthropic." + k + "-9", "anthropic." + k + ".1"]) ids.add(x);
const out = [];
for (const id of ids) {
  if (listed.has(id)) continue;
  const r = f(id);
  out.push([id, r.claude === true ? 'yes' : r.claude === 'unknown' ? 'unknown' : 'no',
    r.strictTools ?? null, r.nativeStructuredOutput ?? null, r.thinkingField ?? null,
    r.reasoningEffort ?? null, r.rejectedSettings ?? null, r.toolCallIdFormat ?? null]);
}
console.log(JSON.stringify(out));
