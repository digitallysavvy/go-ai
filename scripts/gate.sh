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
#   scripts/gate.sh ownership  only the areas and ownership steps (cheap; needs GATE_AREA)
#   scripts/gate.sh areas-check
#                              every tracked or new path has a row in scripts/areas.tsv
#   scripts/gate.sh area-of <path>...
#                              print "<path><TAB><area>" ("-" when no row matches)
#
# Steps of quick: gofmt, go build, go vet (native, linux/386, linux/arm,
# windows/amd64), golangci-lint on the changed packages, tmwc, appendonly,
# the partition checks (shard-packages, test-splits, norace), registrylint,
# guard, and the affected-package tests. Each step runs even when an earlier
# one failed; the exit code is non-zero when any step failed.
#
# Ownership: with GATE_AREA=<core|providers|transport|harness|platform|infra|docs>
# (or integrator, which may touch every path) the step "ownership" fails and lists
# every changed file outside the area, using the table scripts/areas.tsv. The one
# exception: rows appended to pkg/internal/registrylint/*.tsv and
# pkg/internal/guard/isolated_sites.tsv (the base content stays a prefix of the
# file). handback and ownership require GATE_AREA. After the human block it prints one line
# "GATE_JSON {...}" with the commit, the clean flag, each step's exit code, the
# changed packages and the out-of-area files.
#
# No command waits on stdin (it is /dev/null) and none runs without a time limit:
# every external command goes through scripts/heartbeat.sh (git, go and the steps),
# a step ends after GATE_STEP_TIMEOUT (default 30m; GATE_TEST_STEP_TIMEOUT, default
# 60m, for the go test steps) and the whole script after GATE_TOTAL_TIMEOUT
# (default 4h: a running command is stopped at that deadline, and the script
# exits 124 at the next step boundary). A step that timed out has exit 124.
#
# Environment:
#   GATE_AREA=<area>      see above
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
# exits 75 and names the lock; the kernel releases it when its descriptors close.
set -uo pipefail
export LC_ALL=C
exec < /dev/null

mode="${1:-}"
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
root="$(cd "$here/.." && pwd)"
cd "$root" || exit 2

# Every external command of this script runs through heartbeat.sh: stdin from
# /dev/null, a time limit, a beat file. git and go are wrapped as functions, so
# the calls below need no change; their result line is printed only on failure.
hb() {
  local n="$1"; shift
  HEARTBEAT_DEADLINE="${gate_deadline:-}" "$here/heartbeat.sh" "$n" -- "$@"
}
git() { HEARTBEAT_QUIET=1 HEARTBEAT_TIMEOUT="${HB_TIMEOUT:-5m}" hb gate-aux git "$@"; }
go() { HEARTBEAT_QUIET=1 HEARTBEAT_TIMEOUT="${HB_TIMEOUT:-5m}" hb gate-aux go "$@"; }
step_timeout() { # <kind>
  if [ "$1" = test ]; then echo "${GATE_TEST_STEP_TIMEOUT:-60m}"; else echo "${GATE_STEP_TIMEOUT:-30m}"; fi
}

default_refs="${GATE_BASE_REFS:-origin/catchup-7.0.140 catchup-7.0.140 oct14-integration}"

# resolve_base <head>: prints the base commit; the reason goes to stderr.
resolve_base() {
  local head="$1" x ref code
  if [ -n "${GATE_BASE:-}" ]; then
    x="$(git rev-parse --verify --quiet "${GATE_BASE}^{commit}")" || { echo "gate: GATE_BASE=$GATE_BASE is not a commit" >&2; return 1; }
    echo "base $x (GATE_BASE / workflow_dispatch input)" >&2
    echo "$x"; return 0
  fi
  # A "Ci-Base: <sha>" trailer in the head commit's message.
  x="$(git log -1 --format='%(trailers:key=Ci-Base,only,unfold)' "$head" --)" ||
    { echo "gate: could not read Ci-Base trailer from $head" >&2; return 1; }
  if [ -n "$x" ]; then
    x="${x##*$'\n'}"
    x="${x#*:}"
    x="${x#"${x%%[![:space:]]*}"}"
    [ -n "$x" ] || { echo "gate: empty Ci-Base trailer on $head" >&2; return 1; }
  fi
  if [ -n "$x" ]; then
    x="$(git rev-parse --verify --quiet "${x}^{commit}")" || { echo "gate: the Ci-Base trailer of $head does not name a commit here" >&2; return 1; }
    echo "base $x (Ci-Base trailer of $head)" >&2
    echo "$x"; return 0
  fi
  for ref in $default_refs; do
    if git rev-parse --verify --quiet "${ref}^{commit}" > /dev/null; then
      x="$(git merge-base "$head" "$ref")" ||
        { echo "gate: could not resolve merge base of $head with $ref" >&2; return 1; }
      echo "base $x (merge base of $head with $ref)" >&2
      echo "$x"; return 0
    else
      code=$?
      [ "$code" = 1 ] || { echo "gate: could not resolve $ref" >&2; return 1; }
    fi
  done
  echo "gate: none of [$default_refs] exists here; set GATE_BASE=<rev>" >&2
  return 1
}

if [ "$mode" = base ]; then
  resolve_base "${2:-HEAD}"
  exit $?
fi

# ---- ownership table ------------------------------------------------------------
areas_file="$here/areas.tsv"
valid_areas="core providers transport harness platform infra docs"

# area_of_paths: paths on stdin -> "<path><TAB><area>"; "-" when no row matches.
# The longest matching prefix wins.
area_of_paths() {
  awk -F'\t' '
    FNR == NR { if ($0 ~ /^#/ || NF < 2) next; n++; pre[n] = $1; ar[n] = $2; next }
    {
      best = 0; bl = -1
      for (i = 1; i <= n; i++) {
        p = pre[i]
        ok = (substr(p, length(p)) == "/") ? (index($0, p) == 1) : ($0 == p || index($0, p "/") == 1)
        if (ok && length(p) > bl) { best = i; bl = length(p) }
      }
      print $0 "\t" (best ? ar[best] : "-")
    }' "$areas_file" -
}

# areas_check: the table is well formed and covers every tracked or new path.
areas_check() {
  local bad files st=0
  bad="$(awk -F'\t' -v valid="$valid_areas" '
    BEGIN { m = split(valid, v, " "); for (i = 1; i <= m; i++) ok[v[i]] = 1 }
    /^#/ || NF == 0 { next }
    NF != 2 { print "line " NR ": want prefix<TAB>area"; next }
    !($2 in ok) { print "line " NR ": unknown area " $2 }
    ($1 in seen) { print "line " NR ": duplicate prefix " $1 }
    { seen[$1] = 1 }' "$areas_file")"
  if [ -n "$bad" ]; then echo "areas.tsv is malformed:"; echo "$bad"; st=1; fi
  files="$(git ls-files -co --exclude-standard)" || { echo "areas: git ls-files failed" >&2; return 1; }
  bad="$(printf "%s" "$files" | area_of_paths | awk -F'\t' '$2 == "-" { print $1 }')"
  if [ -n "$bad" ]; then
    echo "paths with no row in scripts/areas.tsv (add a row for each new directory):"
    echo "$bad" | head -n 50
    st=1
  fi
  [ "$st" = 0 ] && echo "areas: every path has an area ($(printf "%s" "$files" | awk 'END { print NR }') paths)"
  return $st
}

case "$mode" in
  areas-check) areas_check; exit $? ;;
  area-of) shift; printf '%s\n' "$@" | area_of_paths; exit 0 ;;
  quick|handback|ownership) ;;
  *) echo "usage: scripts/gate.sh quick|handback|ownership|base [head]|areas-check|area-of <path>..." >&2; exit 2 ;;
esac

area="${GATE_AREA:-}"
if [ -n "$area" ] && [ "$area" != integrator ]; then
  case " $valid_areas " in
    *" $area "*) ;;
    *) echo "gate: GATE_AREA=$area is not one of: $valid_areas integrator" >&2; exit 2 ;;
  esac
fi
if { [ "$mode" = handback ] || [ "$mode" = ownership ]; } && [ -z "$area" ]; then
  echo "gate: $mode needs GATE_AREA=<$valid_areas|integrator> (ownership is checked mechanically)" >&2
  exit 2
fi

export GOTMPDIR="$root/.scratch/gotmp"
mkdir -p "$GOTMPDIR"
if [ "${GATE_TRIMPATH:-}" = 1 ]; then
  export GOFLAGS="${GOFLAGS:-} -trimpath"
fi

# ---- machine lock -------------------------------------------------------------
if [ -z "${GATE_NO_LOCK:-}" ] && [ "$mode" != ownership ]; then
  if [ -n "${GATE_LOCK_DIR:-}" ]; then
    lockdir="$GATE_LOCK_DIR"
  elif [ "$(uname -s)" = Darwin ]; then
    lockdir="$HOME/Library/Caches/go-ai-gate"
  else
    lockdir="${XDG_CACHE_HOME:-$HOME/.cache}/go-ai-gate"
  fi
  mkdir -p "$lockdir" || exit 75
  lock="$lockdir/heavy.lock"
  # Use the legacy path so an older gate and the kernel lock cannot coexist.
  if [ -d "$lock" ]; then
    echo "gate: a legacy lock directory exists at $lock. Wait for the older gate to release it." >&2
    exit 75
  fi
  # Perl's flock on macOS/Linux locks this inherited open file description.
  # The gate keeps fd 9 open and never removes the lock file.
  exec 9>> "$lock" || exit 75
  perl -MFcntl=:flock -MErrno=EWOULDBLOCK,EAGAIN -e '
    open(my $lock, ">&=9") or die "cannot open machine lock descriptor: $!\n";
    exit 0 if flock($lock, LOCK_EX | LOCK_NB);
    exit 75 if $! == EWOULDBLOCK || $! == EAGAIN;
    die "cannot acquire machine lock: $!\n";
  ' || {
    code=$?
    if [ "$code" = 75 ]; then
      echo "gate: another heavy run holds $lock. Not starting a second one." >&2
    else
      echo "gate: could not acquire $lock (Perl with flock is required)" >&2
    fi
    exit 75
  }
fi

# ---- total time limit ----------------------------------------------------------
# No timer process: a timer would have to signal the gate by its pid (which may
# name another process once the gate has gone), and the gate would have to stop
# the timer by a pid that bash may already have reaped. Instead every external
# command runs through hb with HEARTBEAT_DEADLINE (heartbeat caps its time limit
# at the deadline and refuses to start after it), and the gate stops with 124 at
# the first step boundary after the deadline.
total_s=$(( $(echo "${GATE_TOTAL_TIMEOUT:-4h}" | sed -e 's/h$/*3600/' -e 's/m$/*60/' -e 's/s$//') ))
gate_deadline=$(( $(date +%s) + total_s ))
stop_if_past_deadline() {
  if [ "$(date +%s)" -ge "$gate_deadline" ]; then
    echo "gate: GATE_TOTAL_TIMEOUT passed, stopping" >&2
    exit 124
  fi
}
trap 'exit 130' INT TERM

# ---- inputs ------------------------------------------------------------------
head_sha="$(git rev-parse HEAD)" || exit 2
base_sha="$(resolve_base HEAD)" || exit 2
module=
if [ "$mode" != ownership ]; then
  gopath="$(go env GOPATH)" || exit 2
  export PATH="$PATH:$gopath/bin"
  module="$(go list -m)" || exit 2
fi
logdir="$root/.scratch/gate/$(date +%Y%m%d-%H%M%S)-$$"
mkdir -p "$logdir"
summary="$logdir/summary.tsv"
: > "$summary"
n=0
overall=0

# step <name> <command...>: run it, keep its log, record exit code and last line.
# A command runs through heartbeat.sh (stdin /dev/null, time limit, beat file);
# a shell function of this script runs in this shell.
step() {
  local name="$1"; shift
  stop_if_past_deadline
  n=$((n + 1))
  local log="$logdir/$(printf '%02d' "$n")-$name.log" code last t0 kind=other
  case "$name" in affected-tests|registrylint|guard|ci-scripts-test) kind=test ;; esac
  t0=$(date +%s)
  echo "== [$n] $name: $*" >&2
  if [ "$(type -t "$1")" = function ] && [ "$1" != go ] && [ "$1" != git ]; then
    "$@" > "$log" 2>&1
  else
    HEARTBEAT_TIMEOUT="$(step_timeout "$kind")" hb "gate-$name" "$@" > "$log" 2>&1
  fi
  code=$?
  last="$(grep -v '^[[:space:]]*$' "$log" | grep -v '^heartbeat: ' | tail -n 1 | tr '\t' ' ' | cut -c1-300)"
  if [ "$code" = 124 ]; then
    last="$(awk '/^heartbeat: .* (killing it|passed)$/ { diagnostic=$0 } END { print diagnostic }' "$log")"
    last="${last:-time limit reached (command stopped)}"
  fi
  [ -n "$last" ] || last="(no output)"
  printf '%s\t%s\t%s\t%s\t%s\n' "$name" "$code" "$(( $(date +%s) - t0 ))s" "$last" "$log" >> "$summary"
  echo "   exit $code, $(( $(date +%s) - t0 ))s: $last" >&2
  [ "$code" = 0 ] || overall=1
  stop_if_past_deadline
}

skipped() { # <name> <why>
  printf '%s\t%s\t%s\t%s\t%s\n' "$1" SKIP 0s "$2" - >> "$summary"
  echo "== $1: SKIP ($2)" >&2
}

# ---- what changed --------------------------------------------------------------
changed_files() {
  {
    git diff --name-only --no-renames "$base_sha" -- &&
      git diff --name-only --no-renames --cached "$base_sha" -- &&
      git ls-files -o --exclude-standard
  } | sort -u ||
    { echo "gate: could not list changed files" >&2; return 1; }
}

# changed_packages: import paths of the module's packages holding a changed file
# (a file in testdata or a table counts for the nearest package above it).
# Prints ALL when go.mod or go.sum changed.
changed_packages() {
  local files
  files="$(changed_files)" || return 1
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

# ownership: every changed file is in GATE_AREA's paths, or is a row appended
# to one of the two append-only tables. Sets out_of_area (one path per line).
out_of_area=""
appended_only_table() { # <path>: matches the two tables and only grew at the end
  case "$1" in
    pkg/internal/registrylint/*.tsv|pkg/internal/guard/isolated_sites.tsv) ;;
    *) return 1 ;;
  esac
  [ -f "$1" ] && [ ! -L "$1" ] || return 1
  local old="$logdir/appended-base.tmp" staged="$logdir/appended-index.tmp" entry index_entry base_mode sz
  entry="$(git ls-tree "$base_sha" -- "$1")" || return 1
  base_mode="${entry%% *}"
  case "$base_mode" in
    100644) [ ! -x "$1" ] || return 1 ;;
    100755) [ -x "$1" ] || return 1 ;;
    *) return 1 ;;
  esac
  index_entry="$(git ls-files --stage -- "$1")" || return 1
  [ "${index_entry%% *}" = "$base_mode" ] || return 1
  git show "$base_sha:$1" > "$old" && git show ":$1" > "$staged" || return 1
  sz="$(wc -c < "$old" | tr -d ' ')" || return 1
  # Both variants must preserve the base, and at least one must append rows.
  if cmp -s "$old" "$1" && cmp -s "$old" "$staged"; then return 1; fi
  unchanged_or_appended_rows "$old" "$1" "$sz" && unchanged_or_appended_rows "$old" "$staged" "$sz"
}

unchanged_or_appended_rows() {
  local old="$1" candidate="$2" sz="$3"
  if cmp -s "$old" "$candidate"; then return 0; fi
  [ "$(wc -c < "$candidate" | tr -d ' ')" -gt "$sz" ] || return 1
  head -c "$sz" "$candidate" | cmp -s - "$old" || return 1
  # The old content must end at a row boundary, and every appended line must
  # be a complete TSV row. The table's own lint checks the specific columns.
  if [ "$sz" -gt 0 ]; then
    [ "$(tail -c 1 "$old" | od -An -tu1 | tr -d ' ')" = 10 ] || return 1
  fi
  [ "$(tail -c 1 "$candidate" | od -An -tu1 | tr -d ' ')" = 10 ] || return 1
  tail -c "+$((sz + 1))" "$candidate" |
    awk -F '\t' 'NF < 2 || $1 ~ /^[[:space:]]*(#|$)/ || $0 ~ /\r/ { bad=1 } END { exit bad }'
}

ownership() {
  if [ -z "$area" ]; then echo "ownership: GATE_AREA not set, not checked"; return 0; fi
  local f files cand allowed=""
  files="$(changed_files)" || return 1
  if [ "$area" = integrator ]; then echo "ownership: integrator, every path is allowed"; return 0; fi
  cand="$(printf "%s\n" "$files" | area_of_paths | awk -F'\t' -v a="$area" '$2 != a { print $1 }')"
  out_of_area=""
  while IFS= read -r f; do
    [ -n "$f" ] || continue
    if appended_only_table "$f"; then allowed="$allowed $f"; continue; fi
    out_of_area="${out_of_area}${f}"$'\n'
  done <<< "$cand"
  if [ -n "$out_of_area" ]; then
    echo "changed files outside the area '$area' (send a change request to their owner):"
    printf '%s' "$out_of_area" | sed 's/^/  /'
    return 1
  fi
  if [ -n "$allowed" ]; then
    echo "ownership: every changed file is in the area '$area'; appended-only rows allowed in:$allowed"
  else
    echo "ownership: every changed file is in the area '$area'"
  fi
}

final_report() {
  # ---- report --------------------------------------------------------------------------
  echo >&2
  echo "logs: $logdir" >&2

  json_str() { printf '%s' "$1" | sed -e 's/\\/\\\\/g' -e 's/"/\\"/g'; }
  json_list() { # lines on stdin -> ["a","b"]
    local first=1 line out="["
    while IFS= read -r line; do
      [ -n "$line" ] || continue
      [ "$first" = 1 ] || out="$out,"
      first=0
      out="$out\"$(json_str "$line")\""
    done
    printf '%s]' "$out"
  }
  gate_json() {
    local dirty="$1" steps="" first=1 name code
    while IFS=$'\t' read -r name code _; do
      [ "$first" = 1 ] || steps="$steps,"
      first=0
      if [ "$code" = SKIP ]; then steps="$steps{\"name\":\"$name\",\"skipped\":true}"; else steps="$steps{\"name\":\"$name\",\"exit\":$code}"; fi
    done < "$summary"
    printf 'GATE_JSON {"commit":"%s","base":"%s","mode":"%s","area":"%s","clean_tree":%s,"result":"%s","steps":[%s],"changed_packages":%s,"out_of_area":%s}\n' \
      "$head_sha" "$base_sha" "$mode" "$area" "$([ "$dirty" = 0 ] && echo true || echo false)" "$([ "$overall" = 0 ] && echo PASS || echo FAIL)" "$steps" \
      "$(printf '%s\n' "$changed" | grep -v '^$' | rel | json_list)" "$(printf '%s' "$out_of_area" | json_list)"
  }

  local dirty=unknown status
  if status="$(git status --porcelain)"; then
    dirty="$(printf "%s" "$status" | awk 'END { print NR }')"
  else
    echo "gate: git status failed" >&2
    overall=1
  fi
  if [ "$mode" = handback ]; then
    [ "$dirty" = 0 ] || overall=1
    echo "=== GATE HANDBACK (paste this block) ==="
    echo "commit: $head_sha"
    echo "base: $base_sha"
    echo "area: $area"
    case "$dirty" in
      0) echo "tree: clean (git status --porcelain is empty)" ;;
      unknown) echo "tree: unknown (git status failed)" ;;
      *) echo "tree: DIRTY ($dirty entries)"; printf "%s\n" "$status" | head -n 20 ;;
    esac
    echo "go: $(go version)"
    echo "trimpath: ${GATE_TRIMPATH:-0}"
    awk -F'\t' '{ printf "step %-18s exit=%-4s %-7s last: %s\n", $1, $2, $3, $4 }' "$summary"
    if [ "$overall" = 0 ]; then echo "result: PASS (every step exit 0 or SKIP, tree clean)"; else echo "result: FAIL"; fi
    echo "=== END GATE HANDBACK ==="
  else
    awk -F'\t' '{ printf "step %-18s exit=%-4s %-7s last: %s\n", $1, $2, $3, $4 }' "$summary"
    if [ "$overall" = 0 ]; then echo "result: PASS"; else echo "result: FAIL"; fi
  fi
  gate_json "$dirty"

  return 0
}

changed=""
affected=""
if [ "$mode" != ownership ]; then
  changed="$(changed_packages)" || exit 2
fi
if [ "$changed" = ALL ]; then
  all_pkgs="$(go list ./...)"
  changed="$all_pkgs"
  affected="$all_pkgs"
  echo "gate: go.mod or go.sum changed: every package is affected" >&2
elif [ "$mode" != ownership ]; then
  affected="$(printf '%s\n' "$changed" | grep -v '^$' | with_dependents)"
fi
heavy_lints="$module/pkg/internal/registrylint $module/pkg/internal/guard"
affected="$(printf '%s\n' "$affected" | grep -v -x -F -e "${heavy_lints%% *}" -e "${heavy_lints##* }" | grep -v '^$' || true)"

if [ -n "${GATE_LIST_ONLY:-}" ]; then
  echo "changed packages:"; printf '%s\n' "$changed" | grep -v '^$' | rel | sed 's/^/  /'
  echo "affected packages (changed + direct dependents, without registrylint and guard):"; printf '%s\n' "$affected" | grep -v '^$' | rel | sed 's/^/  /'
  exit 0
fi

step areas areas_check
step ownership ownership
if [ "$mode" = ownership ]; then final_report; exit "$overall"; fi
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

infra_files="$(changed_files)" || exit 2
if printf "%s\n" "$infra_files" | grep -q '^\.github/scripts/'; then
  step ci-scripts-vet go vet ./.github/scripts/...
  step ci-scripts-test go test -count=1 -timeout "${GATE_TEST_TIMEOUT:-20m}" ./.github/scripts/...
fi

step tmwc go run ./.github/scripts/tmwc "$base_sha" HEAD
step appendonly go run ./.github/scripts/cichecks appendonly "$base_sha" HEAD

shards="$(awk -F"'" '/^  SHARDS:/ { print $2; exit }' .github/workflows/ci.yml)"
partition_checks() {
  local st=0 packages="$logdir/shard-packages.txt" limit code
  local codes=()
  limit="$(step_timeout other)"
  if go list ./... | grep -v -x "$module/pkg/providers" > "$packages"; then
    HEARTBEAT_TIMEOUT="$limit" hb gate-shard-packages bash -c 'exec "$1" --check "$2" < "$3"' bash \
      .github/scripts/shard-packages.sh "$shards" "$packages" | tail -n 1
    codes+=("$?")
  else
    codes+=("${PIPESTATUS[@]}")
  fi
  HEARTBEAT_TIMEOUT="$limit" hb gate-test-splits .github/scripts/test-splits.sh --check | tail -n 1
  codes+=("$?")
  HEARTBEAT_TIMEOUT="$limit" hb gate-norace .github/scripts/norace.sh --check | tail -n 1
  codes+=("$?")
  for code in "${codes[@]}"; do
    if [ "$code" = 124 ]; then return 124; fi
    if [ "$code" != 0 ]; then st=1; fi
  done
  return "$st"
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

final_report
exit "$overall"
