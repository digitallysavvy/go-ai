#!/usr/bin/env bash
# Local gate for agents. The full suite (race, macOS, both Go versions) runs in
# CI on a ci/<slice> scratch branch; this script is the cheap local part.
#
#   scripts/gate.sh quick      static checks, then go test (no -race) of the packages changed
#                              against the base and their direct reverse dependencies
#   scripts/gate.sh handback   quick, then print the checklist block a report must paste
#   scripts/gate.sh base [head]
#                              print the base commit CI and this script compare against
#                              (used by the "Resolve the base" job of ci.yml)
#
# Steps of quick: gofmt, go build, go vet (native, linux/386, linux/arm,
# windows/amd64), golangci-lint on the changed packages, tmwc, appendonly,
# the partition checks (shard-packages, test-splits, norace), registrylint,
# guard, and the affected-package tests. Each step runs even when an earlier
# one failed; the exit code is non-zero when any step failed.
#
# Environment:
#   GATE_BASE=<rev>       the base. Default: the merge base of HEAD with the first of
#                         GATE_BASE_REFS that exists.
#   GATE_BASE_REFS        default "origin/catchup-7.0.140 catchup-7.0.140 oct14-integration"
#   GATE_TRIMPATH=1       add -trimpath to GOFLAGS (off by default: not verified against
#                         every path-dependent lint)
#   GATE_P=<n>            go test -p (default 2)
#   GATE_TEST_TIMEOUT     go test -timeout per package (default 20m)
#   GATE_LOCK_DIR         lock directory (default: <user cache dir>/go-ai-gate)
#   GATE_LIST_ONLY=1      print the changed and affected packages and stop
#   GATE_NO_LOCK=1        do not take the machine lock (never use this on the shared laptop)
#
# Temp files go to <repo>/.scratch/gotmp (GOTMPDIR) and step logs to
# <repo>/.scratch/gate/<time>/. Only one heavy run per machine: a second start
# exits 75 and names the holder; a lock whose process is gone is taken over.
set -uo pipefail
export LC_ALL=C

mode="${1:-}"
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
root="$(cd "$here/.." && pwd)"
cd "$root" || exit 2

default_refs="${GATE_BASE_REFS:-origin/catchup-7.0.140 catchup-7.0.140 oct14-integration}"

# resolve_base <head>: prints the base commit; the reason goes to stderr.
resolve_base() {
  local head="$1" x ref
  if [ -n "${GATE_BASE:-}" ]; then
    x="$(git rev-parse --verify --quiet "${GATE_BASE}^{commit}")" || { echo "gate: GATE_BASE=$GATE_BASE is not a commit" >&2; return 1; }
    echo "base $x (GATE_BASE / workflow_dispatch input)" >&2
    echo "$x"; return 0
  fi
  # A "Ci-Base: <sha>" trailer in the head commit's message.
  x="$(git log -1 --format=%B "$head" | git interpret-trailers --parse | sed -n 's/^Ci-Base:[[:space:]]*//p' | tail -n 1)"
  if [ -n "$x" ]; then
    x="$(git rev-parse --verify --quiet "${x}^{commit}")" || { echo "gate: the Ci-Base trailer of $head does not name a commit here" >&2; return 1; }
    echo "base $x (Ci-Base trailer of $head)" >&2
    echo "$x"; return 0
  fi
  for ref in $default_refs; do
    if git rev-parse --verify --quiet "${ref}^{commit}" > /dev/null; then
      x="$(git merge-base "$head" "$ref")" || continue
      echo "base $x (merge base of $head with $ref)" >&2
      echo "$x"; return 0
    fi
  done
  echo "gate: none of [$default_refs] exists here; set GATE_BASE=<rev>" >&2
  return 1
}

if [ "$mode" = base ]; then
  resolve_base "${2:-HEAD}"
  exit $?
fi

case "$mode" in
  quick|handback) ;;
  *) echo "usage: scripts/gate.sh quick|handback|base [head]" >&2; exit 2 ;;
esac

export PATH="$PATH:$(go env GOPATH)/bin"
export GOTMPDIR="$root/.scratch/gotmp"
mkdir -p "$GOTMPDIR"
if [ "${GATE_TRIMPATH:-}" = 1 ]; then
  export GOFLAGS="${GOFLAGS:-} -trimpath"
fi

# ---- machine lock (mkdir is atomic; a dead holder is taken over) -------------
if [ -z "${GATE_NO_LOCK:-}" ]; then
  if [ -n "${GATE_LOCK_DIR:-}" ]; then
    lockdir="$GATE_LOCK_DIR"
  elif [ "$(uname -s)" = Darwin ]; then
    lockdir="$HOME/Library/Caches/go-ai-gate"
  else
    lockdir="${XDG_CACHE_HOME:-$HOME/.cache}/go-ai-gate"
  fi
  mkdir -p "$lockdir"
  lock="$lockdir/heavy.lock"
  started="$(ps -o lstart= -p $$ | sed 's/^ *//')"
  take_lock() {
    if mkdir "$lock" 2> /dev/null; then
      printf '%s\n%s\n%s\n%s\n' "$$" "$started" "$root" "$mode" > "$lock/info"
      return 0
    fi
    return 1
  }
  tries=0
  until take_lock; do
    hpid="$(sed -n 1p "$lock/info" 2> /dev/null)"
    hstart="$(sed -n 2p "$lock/info" 2> /dev/null)"
    alive=0
    if [ -n "$hpid" ] && kill -0 "$hpid" 2> /dev/null; then
      # Same pid and same start time: the holder. A reused pid has another start time.
      now="$(ps -o lstart= -p "$hpid" 2> /dev/null | sed 's/^ *//')"
      [ "$now" = "$hstart" ] && alive=1
    fi
    if [ "$alive" = 1 ]; then
      echo "gate: another heavy run holds $lock (pid $hpid, $(sed -n 3p "$lock/info"), mode $(sed -n 4p "$lock/info")). Not starting a second one." >&2
      exit 75
    fi
    # Stale, or the holder is still writing its info file: give a live writer a moment.
    if [ ! -s "$lock/info" ] && [ "$tries" -lt 3 ]; then tries=$((tries + 1)); sleep 1; continue; fi
    echo "gate: removing the stale lock of pid ${hpid:-unknown}" >&2
    rm -f "$lock/info"; rmdir "$lock" 2> /dev/null || { echo "gate: cannot remove the stale lock $lock" >&2; exit 75; }
  done
  release_lock() { rm -f "$lock/info"; rmdir "$lock" 2> /dev/null; }
  trap release_lock EXIT
  trap 'exit 130' INT TERM
fi

# ---- inputs ------------------------------------------------------------------
head_sha="$(git rev-parse HEAD)"
base_sha="$(resolve_base HEAD)" || exit 2
module="$(go list -m)"
logdir="$root/.scratch/gate/$(date +%Y%m%d-%H%M%S)-$$"
mkdir -p "$logdir"
summary="$logdir/summary.tsv"
: > "$summary"
n=0
overall=0

# step <name> <command...>: run it, keep its log, record exit code and last line.
step() {
  local name="$1"; shift
  n=$((n + 1))
  local log="$logdir/$(printf '%02d' "$n")-$name.log" code last t0
  t0=$(date +%s)
  echo "== [$n] $name: $*" >&2
  "$@" > "$log" 2>&1
  code=$?
  last="$(grep -v '^[[:space:]]*$' "$log" | tail -n 1 | tr '\t' ' ' | cut -c1-300)"
  [ -n "$last" ] || last="(no output)"
  printf '%s\t%s\t%s\t%s\t%s\n' "$name" "$code" "$(( $(date +%s) - t0 ))s" "$last" "$log" >> "$summary"
  echo "   exit $code, $(( $(date +%s) - t0 ))s: $last" >&2
  [ "$code" = 0 ] || overall=1
}

skipped() { # <name> <why>
  printf '%s\t%s\t%s\t%s\t%s\n' "$1" SKIP 0s "$2" - >> "$summary"
  echo "== $1: SKIP ($2)" >&2
}

# ---- what changed --------------------------------------------------------------
changed_files() { { git diff --name-only "$base_sha" --; git ls-files -o --exclude-standard; } | sort -u; }

# changed_packages: import paths of the module's packages holding a changed file
# (a file in testdata or a table counts for the nearest package above it).
# Prints ALL when go.mod or go.sum changed.
changed_packages() {
  local files
  files="$(changed_files)"
  if printf '%s\n' "$files" | grep -q -x -E 'go\.(mod|sum)'; then echo ALL; return; fi
  go list -f '{{.Dir}} {{.ImportPath}}' ./... | GATE_FILES="$files" awk -v root="$root" '
    { dir[$1] = $2 }
    END {
      n = split(ENVIRON["GATE_FILES"], f, "\n")
      for (i = 1; i <= n; i++) {
        if (f[i] == "") continue
        d = root "/" f[i]
        while (1) {
          sub("/[^/]*$", "", d)
          if (d in dir) { seen[dir[d]] = 1; break }
          if (length(d) <= length(root)) break
        }
      }
      for (p in seen) print p
    }' | sort
}

# with_dependents <changed packages on stdin>: the same set plus the module's
# packages that import one of them (imports, test imports, external test imports).
with_dependents() {
  local set
  set="$(cat)"
  go list -f '{{.ImportPath}} {{join .Imports " "}} {{join .TestImports " "}} {{join .XTestImports " "}}' ./... |
    GATE_SET="$set" awk '
      BEGIN { n = split(ENVIRON["GATE_SET"], s, "\n"); for (i = 1; i <= n; i++) if (s[i] != "") ch[s[i]] = 1 }
      { if ($1 in ch) { print $1; next }
        for (i = 2; i <= NF; i++) if ($i in ch) { print $1; break } }' | sort -u
}

rel() { sed -e "s#^$module/#./#" -e "s#^$module\$#.#"; }

# ---- steps -----------------------------------------------------------------------
gofmt_all() {
  local bad="" f
  while IFS= read -r f; do
    [ -f "$f" ] || continue
    printf '%s\0' "$f"
  done < <(git ls-files -co --exclude-standard '*.go') | xargs -0 gofmt -l > "$logdir/gofmt.out" 2>&1
  bad="$(cat "$logdir/gofmt.out")"
  if [ -n "$bad" ]; then echo "gofmt would change these files:"; echo "$bad"; return 1; fi
  echo "gofmt: no changes"
}

changed="$(changed_packages)"
if [ "$changed" = ALL ]; then
  all_pkgs="$(go list ./...)"
  changed="$all_pkgs"
  affected="$all_pkgs"
  echo "gate: go.mod or go.sum changed: every package is affected" >&2
else
  affected="$(printf '%s\n' "$changed" | grep -v '^$' | with_dependents)"
fi
heavy_lints="$module/pkg/internal/registrylint $module/pkg/internal/guard"
affected="$(printf '%s\n' "$affected" | grep -v -x -F -e "${heavy_lints%% *}" -e "${heavy_lints##* }" | grep -v '^$' || true)"

if [ -n "${GATE_LIST_ONLY:-}" ]; then
  echo "changed packages:"; printf '%s\n' "$changed" | grep -v '^$' | rel | sed 's/^/  /'
  echo "affected packages (changed + direct dependents, without registrylint and guard):"; printf '%s\n' "$affected" | grep -v '^$' | rel | sed 's/^/  /'
  exit 0
fi

step gofmt gofmt_all
step build go build ./...
step vet-native go vet ./...
step vet-linux-386 env GOOS=linux GOARCH=386 go vet ./...
step vet-linux-arm env GOOS=linux GOARCH=arm go vet ./...
step vet-windows-amd64 env GOOS=windows GOARCH=amd64 go vet ./...

if ! command -v golangci-lint > /dev/null; then
  skipped golangci-lint "not installed (CI runs v2.14.0 on the whole tree)"
elif [ -z "$(printf '%s\n' "$changed" | grep -v '^$')" ]; then
  skipped golangci-lint "no changed package"
else
  # shellcheck disable=SC2046
  step golangci-lint golangci-lint run $(printf '%s\n' "$changed" | grep -v '^$' | rel)
fi

if changed_files | grep -q '^\.github/scripts/'; then
  step ci-scripts-vet go vet ./.github/scripts/...
  step ci-scripts-test go test -count=1 -timeout "${GATE_TEST_TIMEOUT:-20m}" ./.github/scripts/...
fi

step tmwc go run ./.github/scripts/tmwc "$base_sha" HEAD
step appendonly go run ./.github/scripts/cichecks appendonly "$base_sha" HEAD

shards="$(awk -F"'" '/^  SHARDS:/ { print $2; exit }' .github/workflows/ci.yml)"
partition_checks() {
  local st=0
  go list ./... | grep -v -x "$module/pkg/providers" | .github/scripts/shard-packages.sh --check "$shards" | tail -n 1 || st=1
  .github/scripts/test-splits.sh --check | tail -n 1 || st=1
  .github/scripts/norace.sh --check | tail -n 1 || st=1
  return $st
}
step partition-checks partition_checks

step registrylint go test -count=1 -timeout "${GATE_TEST_TIMEOUT:-20m}" ./pkg/internal/registrylint
step guard go test -count=1 -timeout "${GATE_TEST_TIMEOUT:-20m}" ./pkg/internal/guard

if [ -z "$(printf '%s\n' "$affected" | grep -v '^$')" ]; then
  skipped affected-tests "no affected package besides registrylint and guard"
else
  echo "gate: affected packages ($(printf '%s\n' "$affected" | grep -c -v '^$')):" >&2
  printf '%s\n' "$affected" | rel | sed 's/^/   /' >&2
  # shellcheck disable=SC2046
  step affected-tests go test -count=1 -p "${GATE_P:-2}" -timeout "${GATE_TEST_TIMEOUT:-20m}" $(printf '%s\n' "$affected" | grep -v '^$' | rel)
fi

# ---- report --------------------------------------------------------------------------
echo >&2
echo "logs: $logdir" >&2

if [ "$mode" = handback ]; then
  dirty="$(git status --porcelain | wc -l | tr -d ' ')"
  [ "$dirty" = 0 ] || overall=1
  echo "=== GATE HANDBACK (paste this block) ==="
  echo "commit: $head_sha"
  echo "base: $base_sha"
  if [ "$dirty" = 0 ]; then echo "tree: clean (git status --porcelain is empty)"; else echo "tree: DIRTY ($dirty entries)"; git status --porcelain | head -n 20; fi
  echo "go: $(go version)"
  echo "trimpath: ${GATE_TRIMPATH:-0}"
  awk -F'\t' '{ printf "step %-18s exit=%-4s %-7s last: %s\n", $1, $2, $3, $4 }' "$summary"
  if [ "$overall" = 0 ]; then echo "result: PASS (every step exit 0 or SKIP, tree clean)"; else echo "result: FAIL"; fi
  echo "=== END GATE HANDBACK ==="
else
  awk -F'\t' '{ printf "step %-18s exit=%-4s %-7s last: %s\n", $1, $2, $3, $4 }' "$summary"
  if [ "$overall" = 0 ]; then echo "result: PASS"; else echo "result: FAIL"; fi
fi
exit "$overall"
