// Generates testdata/r101cata_alibaba_unlisted.json from the TS catalog
// (packages/alibaba/src/alibaba-model-catalog.ts):
//   sed -n '/^function getUnlistedVideoModelRow/,/^export const alibabaModelCatalog/p' <TS catalog> | sed '$d' > ali_ts.ts
//   echo 'export { getUnlistedVideoModelRow };' >> ali_ts.ts
//   node gen_alibaba.mjs <TS catalog> > r101cata_alibaba_unlisted.json
import { getUnlistedVideoModelRow as f } from './ali_ts.ts';
import fs from 'node:fs';
const src = fs.readFileSync(process.argv[2], 'utf8');
const body = src.slice(src.indexOf('const videoModelDefinitions = {'), src.indexOf('} satisfies Record<string, AlibabaVideoModelRow>;'));
const listed = new Set([...body.matchAll(/\n  '([^']+)': \{/g)].map(m => m[1]));
let seed = 99;
const rnd = n => { seed = (seed + 0x6D2B79F5) | 0; let t = Math.imul(seed ^ (seed >>> 15), 1 | seed); t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t; return (((t ^ (t >>> 14)) >>> 0) % n); };
const toks = ['wan', 'wanx', 'Wan', '1', '2', '3', '0', '6', '7', '8', '9', '.', '-', 't2v', 'i2v', 'r2v', '-i2v', '-r2v', 'flash', '99999999999999999999', '٣', 'x', '\n', 'preview', '2026-06-12', 'video'];
const ids = new Set(['', 'wan2.8-t2v', 'wan2.6-vace-i2v', 'wanx2.1-t2v-turbo', 'wan2.7-i2v-x', 'wan2.7-r2v-x', 'wan1-t2v', 'custom-r2v', 'wan3.1', 'wan2.7x', 'wan2.12x', 'wan02.7', 'wan2.7.1', 'wan2', 'wan2-t2v', 'wan0.1', 'Wan2.7-t2v']);
for (const p of ['wan', 'wanx', 'Wan', 'wanxx', ''])
  for (const major of ['0', '1', '2', '3', '10', '٣', '02', '99999999999999999999'])
    for (const minor of ['', '.0', '.6', '.7', '.8', '.12', '.07', '.99999999999999999999', '.x', '.7.1', '.'])
      for (const suf of ['', '-t2v', '-i2v', '-r2v', '-r2v-i2v', '.1', '-x', 'x', '-2026-06-12', '\n', '-flash'])
        ids.add(p + major + minor + suf);
for (let i = 0; i < 300; i++) { let s = toks[rnd(4)]; for (let n = rnd(7); n > 0; n--) s += toks[rnd(toks.length)]; ids.add(s); }
console.log(JSON.stringify([...ids].filter(id => !listed.has(id)).map(id => { const r = f(id); return [id, r.protocol, r.mode]; })));
