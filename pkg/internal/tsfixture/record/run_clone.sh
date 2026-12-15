#!/bin/bash
# Records the TS test suite in place, in a clone of the TS repository that has
# had `pnpm install --frozen-lockfile --ignore-scripts` run (see README.md).
#
# usage: [REC_FN_FILES=a.ts,b.ts] run_clone.sh <ai clone> <out dir> [pkg...]
#
# Copies the recorder into <clone>/rec (untracked), writes a hooked copy of
# @ai-sdk/test-server there, then runs vitest in every packages/<pkg> that has
# test files (or the named ones), writing <out>/<pkg>.jsonl (one record per
# test), <out>/<pkg>.status.json (vitest's own result per test) and
# <out>/log-<pkg>.txt. Nothing under packages/ is modified.
set -uo pipefail
AI=$(cd "$1" && pwd)
OUT=$2; mkdir -p "$OUT"; OUT=$(cd "$OUT" && pwd)
shift 2
HERE=$(cd "$(dirname "$0")" && pwd)
mkdir -p "$AI/rec/test-server"
cp "$HERE/setup.mjs" "$HERE/vitest-shim.mjs" "$HERE/vitest.config.mjs" "$AI/rec/"
cp "$AI"/packages/test-server/src/*.ts "$AI/rec/test-server/"
rm -f "$AI/rec/test-server/with-vitest.test.ts"
python3 -I "$HERE/hook_test_server.py" "$AI/rec/test-server/create-test-server.ts" || exit 1
ln -sfn "$AI/packages/test-server/node_modules" "$AI/rec/node_modules"
export REC_PIN=$(git -C "$AI" rev-parse HEAD)
if [ $# -eq 0 ]; then
  set -- $(cd "$AI/packages" && for d in */; do d=${d%/}; [ -n "$(find "$d" -name '*.test.ts' -not -path '*/node_modules/*' -print -quit)" ] && echo "$d"; done)
fi
for n in "$@"; do
  rm -f "$OUT/$n.jsonl" "$OUT/$n.status.json"
  start=$(date +%s)
  (cd "$AI/packages/$n" && CI=true REC_OUT="$OUT" timeout 1500 "$AI/node_modules/.bin/vitest" run --config ../../rec/vitest.config.mjs </dev/null > "$OUT/log-$n.txt" 2>&1)
  echo "$n exit=$? $(( $(date +%s) - start ))s $(grep -E '^ *Tests ' "$OUT/log-$n.txt" | tail -1)"
done
