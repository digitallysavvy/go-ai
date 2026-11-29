#!/usr/bin/env bash
# Print the Go packages that belong to one test shard.
#
#   go list ./... | .github/scripts/shard-packages.sh <shard> <total>
#   go list ./... | .github/scripts/shard-packages.sh --check <total>
#
# Packages are read from stdin, one import path per line. Each package has a
# weight from shard-weights.txt (default 1). They are sorted by weight
# (heaviest first, ties by name) and each goes to the shard with the lowest
# total so far, lowest index on a tie (greedy longest-processing-time). The
# result depends only on the input list and the weights file, so every shard
# job computes the same split.
#
# --check reads the same list, splits it into <total> shards, and fails unless
# every package is in exactly one shard.
set -euo pipefail
export LC_ALL=C

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
weights="$here/shard-weights.txt"

split_all() { # $1 = total; prints "<shard> <package>" for every package
  local total="$1" module input
  input="$(cat)"
  module="$(awk '$1 == "module" { print $2; exit }' "$here/../../go.mod")"
  printf '%s\n' "$input" | awk -v module="$module" -v wfile="$weights" '
    BEGIN {
      while ((getline line < wfile) > 0) {
        if (line ~ /^[[:space:]]*(#|$)/) continue
        split(line, f, /[[:space:]]+/)
        w[f[1]] = f[2]
      }
    }
    NF {
      rel = $0
      if (rel == module) rel = "."
      else sub("^" module "/", "", rel)
      printf "%d %s\n", (($0 in w) ? w[$0] : (rel in w) ? w[rel] : 1), $0
    }' |
    sort -k1,1nr -k2,2 |
    awk -v total="$total" '
      BEGIN { for (i = 0; i < total; i++) load[i] = 0 }
      {
        best = 0
        for (i = 1; i < total; i++) if (load[i] < load[best]) best = i
        load[best] += $1
        print best, $2
      }'
}

if [ "${1:-}" = "--check" ]; then
  total="${2:?usage: shard-packages.sh --check <total>}"
  list="$(cat)"
  want="$(printf '%s\n' "$list" | sort)"
  assigned="$(printf '%s\n' "$list" | split_all "$total")"
  got="$(printf '%s\n' "$assigned" | awk '{ print $2 }' | sort)"
  if [ "$want" != "$got" ]; then
    echo "shard union differs from go list ./..." >&2
    diff <(printf '%s\n' "$want") <(printf '%s\n' "$got") >&2 || true
    exit 1
  fi
  if [ "$(printf '%s\n' "$got" | uniq -d | wc -l)" -ne 0 ]; then
    echo "a package is in more than one shard" >&2
    exit 1
  fi
  for ((i = 0; i < total; i++)); do
    n="$(printf '%s\n' "$assigned" | awk -v s="$i" '$1 == s' | wc -l | tr -d ' ')"
    echo "shard $i: $n packages"
  done
  echo "ok: $(printf '%s\n' "$want" | wc -l | tr -d ' ') packages, each in exactly one of $total shards"
  exit 0
fi

shard="${1:?usage: shard-packages.sh <shard> <total>}"
total="${2:?usage: shard-packages.sh <shard> <total>}"
split_all "$total" | awk -v s="$shard" '$1 == s { print $2 }'
