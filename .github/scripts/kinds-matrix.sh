#!/usr/bin/env bash
# Run the adversarial kind matrices (TestAdversarialKinds) of the given
# packages, without coverage instrumentation.
#
#   .github/scripts/kinds-matrix.sh [go test flags...] < packages.txt
#
# Reads import paths or ./relative paths from stdin and keeps those whose
# directory defines `func TestAdversarialKinds(`. The CI race-test jobs run
# their packages with -coverprofile and -skip '^TestAdversarialKinds$', then
# this script: the matrices run every kind in a child process (re-executed
# test binary) that is not given -test.coverprofile, so their coverage was
# never collected, while the instrumentation (atomic counters under -race)
# made each child about 3x slower than the call it measures (round-111 gate,
# CI run 46730071913: provider.SerializableConfig on shared-dag-ladder-14
# used its 10 s CPU bound; 1.05 s under -race locally, 3.3 s under -race with
# -cover). Exits 0 when no package has a matrix.
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
root="$here/../.."
module="$(awk '$1 == "module" { print $2; exit }' "$root/go.mod")"

pkgs=()
while read -r p; do
  [ -n "$p" ] || continue
  case "$p" in
    "$module") rel="." ;;
    "$module"/*) rel="./${p#"$module"/}" ;;
    ./*) rel="$p" ;;
    *) rel="./$p" ;;
  esac
  if grep -l -q -E '^func TestAdversarialKinds\(' "$root/$rel"/*_test.go 2>/dev/null; then
    pkgs+=("$rel")
  fi
done

if [ "${#pkgs[@]}" -eq 0 ]; then
  echo "no package with TestAdversarialKinds"
  exit 0
fi
echo "kind matrices: ${pkgs[*]}"
cd "$root"
exec go test "$@" -run '^TestAdversarialKinds$' "${pkgs[@]}"
