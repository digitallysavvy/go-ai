#!/usr/bin/env bash
# Split the TestTSWire wire recordings of pkg/providers into groups that CI
# runs in parallel. TestTSWire reads TSWIRE_PKG, a comma-separated list of TS
# packages (the part of a recording's file name before "__" or ".jsonl.gz"
# under pkg/providers/testdata/tswire).
#
#   .github/scripts/wire-groups.sh <group> <total>   print TSWIRE_PKG for a group
#   .github/scripts/wire-groups.sh --check <total>   fail unless every recording
#                                                    is in exactly one group
#
# The split reuses shard-packages.sh: each recording is named "tswire/<pkg>"
# and weighed by shard-weights.txt (default 1). The weights only balance the
# groups; --check decides whether the split is complete.
set -euo pipefail
export LC_ALL=C

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
dir="$here/../../pkg/providers/testdata/tswire"

recordings() {
  local f
  for f in "$dir"/*.jsonl.gz; do
    f="$(basename "$f" .jsonl.gz)"
    printf 'tswire/%s\n' "${f%%__*}"
  done | sort -u
}

if [ "${1:-}" = "--check" ]; then
  total="${2:?usage: wire-groups.sh --check <total>}"
  recordings | "$here/shard-packages.sh" --check "$total"
  want="$(recordings | wc -l | tr -d ' ')"
  got=0
  for ((i = 0; i < total; i++)); do
    n="$("$0" "$i" "$total" | tr ',' '\n' | grep -c . || true)"
    got=$((got + n))
  done
  if [ "$got" -ne "$want" ]; then
    echo "groups hold $got recordings, there are $want" >&2
    exit 1
  fi
  exit 0
fi

group="${1:?usage: wire-groups.sh <group> <total>}"
total="${2:?usage: wire-groups.sh <group> <total>}"
recordings | "$here/shard-packages.sh" "$group" "$total" | sed 's|^tswire/||' | sort | paste -sd, -
