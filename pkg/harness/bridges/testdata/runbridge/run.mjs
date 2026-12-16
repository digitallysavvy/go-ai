// usage: node run.mjs <case>; exits 0 when the case's assertions hold.
import { cases, cleanup } from "./cases.mjs";

const name = process.argv[2];
const fn = cases[name];
if (!fn) {
	console.error(`unknown case ${name}`);
	process.exit(2);
}
let code = 0;
const timer = setTimeout(() => {
	console.error(`case ${name} timed out`);
	process.exit(3);
}, 20000);
try {
	await fn();
} catch (e) {
	console.error(e?.stack ?? e);
	code = 1;
}
try {
	await cleanup();
} catch {}
clearTimeout(timer);
process.exit(code);
