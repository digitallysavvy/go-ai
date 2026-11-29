// Generates testdata/r101cata_minimax_unlisted.json from the TS catalog
// (packages/minimax/src/minimax-model-catalog.ts):
//   sed -n '/^function getUnlistedLanguageModelRow/,/^}/p' <TS catalog> > mm_ts.ts
//   echo 'export { getUnlistedLanguageModelRow };' >> mm_ts.ts
//   node gen_minimax.mjs <TS catalog> > r101cata_minimax_unlisted.json
import { getUnlistedLanguageModelRow as f } from './mm_ts.ts';
import fs from 'node:fs';
const src = fs.readFileSync(process.argv[2], 'utf8');
const body = src.slice(src.indexOf('const languageModelDefinitions = {'), src.indexOf('} satisfies Record<string, MiniMaxLanguageModelRow>;'));
const listed = new Set([...body.matchAll(/\n  '([^']+)': \{/g)].map(m => m[1]));
let seed = 777;
const rnd = n => { seed = (seed + 0x6D2B79F5) | 0; let t = Math.imul(seed ^ (seed >>> 15), 1 | seed); t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t; return (((t ^ (t >>> 14)) >>> 0) % n); };
const toks = ['minimax-m', 'MiniMax-M', 'MINIMAX-m', '3', '1', '0', '2', '.', '-', 'flash', '10', '123', '99999999999999999999999', '٣', 'x', '\n', 'm', 'ı', 'İ', 'K', 'ſ'];
const ids = new Set(['', 'minimax-m3.1', 'minimax-m3.1-pro', 'minimax-m3.123', 'minimax-m3.1.2-preview', 'MiniMax-M3.1-Flash', 'minimax-m4', 'minimax-m10.0', 'minimax-m3.0', 'minimax-m3.0.9', 'minimax-m3-highspeed', 'minimax-m2.99', 'minimax-m2.7-new', 'minimax-x', 'prefix-minimax-m3.1', 'minimax-m3.1flash', 'toString', '__proto__', 'minimax-m3.1-flash-copy']);
for (const p of ['minimax-m', 'MiniMax-M', 'MINIMAX-M', 'minimax-x', 'minimax-m-'])
  for (const major of ['0', '1', '2', '3', '4', '10', '123', '٣', '99999999999999999999999'])
    for (const minor of ['', '.0', '.1', '.2', '.9', '.10', '.123', '.1.2', '.0.9', '.x', '.', '.99999999999999999999'])
      for (const suf of ['', '-flash', '-pro', 'x', '.5', '-', '\n', '-m3.1'])
        ids.add(p + major + minor + suf);
for (let i = 0; i < 300; i++) { let s = toks[rnd(3)]; for (let n = rnd(8); n > 0; n--) s += toks[rnd(toks.length)]; ids.add(s); }
console.log(JSON.stringify([...ids].filter(id => !listed.has(id)).map(id => [id, f(id).reasoning])));
