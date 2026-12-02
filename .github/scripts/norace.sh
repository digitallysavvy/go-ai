#!/usr/bin/env bash
# The tests that a -race binary skips or reduces (a file with a `race` /
# `!race` build tag) run nowhere in the -race jobs, so the "Test without -race"
# job of ci.yml (and the nightly job of the same name) runs the packages that
# have such a file without -race. pkg/workflow alone is longer than a job
# should be, so it is split by test name (norace-splits.txt, the format of
# test-splits.txt, read by test-splits.sh with SPLITS_FILE).
#
#   .github/scripts/norace.sh packages     the packages with a race / !race build-tag file (./pkg/...)
#   .github/scripts/norace.sh others       those packages that norace-splits.txt does not split
#   .github/scripts/norace.sh groups       the job groups: the split groups
#   .github/scripts/norace.sh run <group> [go test flags...]
#                                          go test the group without -race; the "-rest"
#                                          group of the first split package also runs
#                                          the packages of "others"
#   .github/scripts/norace.sh --check      the split groups partition the split package's
#                                          tests (test-splits.sh --check) and every package
#                                          is in the split file or in "others" (needs Go)
#
# Every test of every one of these packages is in exactly one group.
set -euo pipefail
export LC_ALL=C

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
root="$here/../.."
export SPLITS_FILE="$here/norace-splits.txt"
module="$(awk '$1 == "module" { print $2; exit }' "$root/go.mod")"

packages() { # ./pkg/... directories holding a file with a race / !race build tag
  (cd "$root" && grep -rl --include='*.go' -E '^//go:build !?race' pkg | xargs -n1 dirname | sort -u | sed 's#^#./#')
}

split_pkgs() { "$here/test-splits.sh" packages | sed "s#^$module/#./#"; }

others() {
  local split
  split="$(split_pkgs)"
  packages | while read -r p; do grep -q -x -F "$p" <<< "$split" || echo "$p"; done
}

case "${1:-}" in
  packages) packages ;;
  others) others ;;
  groups) "$here/test-splits.sh" groups ;;
  run)
    group="${2:?usage: norace.sh run <group> [go test flags...]}"
    shift 2
    first="$(split_pkgs | head -n1)"
    if [ "${group}" = "$(basename "$first")-rest" ]; then
      # Two go test runs: the first must not hide the second's failure.
      status=0
      "$here/test-splits.sh" run "$group" "$@" || status=$?
      # xargs runs its command once on empty input: never "go test" of the root.
      others_list="$(others)"
      if [ -n "$others_list" ]; then
        printf '%s\n' "$others_list" | xargs go test "$@" || status=$?
      fi
      exit "$status"
    fi
    exec "$here/test-splits.sh" run "$group" "$@"
    ;;
  --check)
    status=0
    "$here/test-splits.sh" --check || status=1
    all="$(packages)"
    union="$( (split_pkgs; others) | sort -u)"
    if [ "$all" != "$union" ]; then
      echo "norace.sh: the split file and 'others' do not cover exactly the packages with a race build-tag file" >&2
      diff <(printf '%s\n' "$all") <(printf '%s\n' "$union") >&2 || true
      status=1
    fi
    for p in $(split_pkgs); do
      grep -q -x -F "$p" <<< "$all" || { echo "norace.sh: $p is in norace-splits.txt but has no race build-tag file" >&2; status=1; }
    done
    echo "ok: $(printf '%s\n' "$all" | wc -l | tr -d ' ') packages, $(split_pkgs | wc -l | tr -d ' ') split, $(others | wc -l | tr -d ' ') run whole"
    exit "$status"
    ;;
  *)
    echo "usage: norace.sh packages|others|groups|run <group> [flags...]|--check" >&2
    exit 2
    ;;
esac
