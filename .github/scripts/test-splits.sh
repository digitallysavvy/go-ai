#!/usr/bin/env bash
# Packages whose race tests are split by top-level test name into several CI
# jobs (test-splits.txt; see the format there).
#
#   .github/scripts/test-splits.sh packages        import paths of the split packages
#   .github/scripts/test-splits.sh groups          group names, one per line
#   .github/scripts/test-splits.sh run <group> [go test flags...]
#                                                  go test the group's part of its package
#   .github/scripts/test-splits.sh package <group> the group's package (./pkg/...)
#   .github/scripts/test-splits.sh --check         the groups partition each package's
#                                                  top-level tests (needs the Go toolchain)
#
# With SPLITS_FILE=<path> set, the groups come from that file instead of
# test-splits.txt (norace-splits.txt: the non-race PR job, see norace.sh).
#
# With SPLIT_SKIP_ALSO=<Name1|Name2> set, "run" also leaves those top-level
# tests out of every group (ci.yml runs TestAdversarialKinds in a step of its
# own, without coverage).
#
# A regex is "^Name$" or "^(Name1|Name2|...)$" with Go identifiers only, so
# --check can require that it selects exactly the names it lists.
set -euo pipefail
export LC_ALL=C

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
splits="${SPLITS_FILE:-$here/test-splits.txt}"
module="$(awk '$1 == "module" { print $2; exit }' "$here/../../go.mod")"

entries() { # "<package> <group> <regex>" per line
  grep -v -E '^[[:space:]]*(#|$)' "$splits" | awk 'NF { print $1, $2, $3 }'
}

pkgs() { entries | awk '!seen[$1]++ { print $1 }'; }

names() { # $1 = regex; prints the test names it lists, one per line
  printf '%s\n' "$1" | sed -E 's/^\^\(?//; s/\)?\$$//' | tr '|' '\n'
}

rest_regex() { # $1 = package; the union of its regexes, as ^(A|B|...)$
  printf '^(%s)$\n' "$(entries | awk -v p="$1" '$1 == p { print $3 }' | while read -r r; do names "$r"; done | paste -sd'|' -)"
}

package_of() { # $1 = group; prints the package path, or nothing
  entries | awk -v g="$1" '$2 == g { print $1; exit }'
  pkgs | while read -r p; do [ "${p##*/}-rest" = "$1" ] && echo "$p"; done
  true
}

case "${1:-}" in
  packages)
    pkgs | while read -r pkg; do printf '%s/%s\n' "$module" "$pkg"; done
    ;;
  groups)
    pkgs | while read -r pkg; do
      entries | awk -v p="$pkg" '$1 == p { print $2 }'
      printf '%s-rest\n' "${pkg##*/}"
    done
    ;;
  run)
    group="${2:?usage: test-splits.sh run <group> [go test flags...]}"
    shift 2
    while read -r pkg g regex; do
      if [ "$g" = "$group" ]; then
        set -x
        if [ -n "${SPLIT_SKIP_ALSO:-}" ]; then
          exec go test "$@" -run "$regex" -skip "^(${SPLIT_SKIP_ALSO})\$" "./$pkg"
        fi
        exec go test "$@" -run "$regex" "./$pkg"
      fi
    done < <(entries)
    while read -r pkg; do
      if [ "${pkg##*/}-rest" = "$group" ]; then
        regex="$(rest_regex "$pkg")"
        if [ -n "${SPLIT_SKIP_ALSO:-}" ]; then
          regex="${regex%)\$}|${SPLIT_SKIP_ALSO})\$"
        fi
        set -x
        exec go test "$@" -skip "$regex" "./$pkg"
      fi
    done < <(pkgs)
    echo "unknown split group: $group (see $splits)" >&2
    exit 1
    ;;
  package)
    pkg="$(package_of "${2:?usage: test-splits.sh package <group>}")"
    if [ -z "$pkg" ]; then
      echo "unknown split group: $2 (see $splits)" >&2
      exit 1
    fi
    printf './%s\n' "$pkg"
    ;;
  --check)
    status=0
    dups="$("$0" groups | sort | uniq -d)"
    if [ -n "$dups" ]; then
      echo "duplicate split groups: $dups" >&2
      status=1
    fi
    tmp="$(mktemp -d)"
    trap 'rm -rf "$tmp"' EXIT
    while read -r pkg g regex; do
      if ! printf '%s' "$regex" | grep -Eq '^\^([A-Za-z_][A-Za-z0-9_]*|\(([A-Za-z_][A-Za-z0-9_]*\|)*[A-Za-z_][A-Za-z0-9_]*\))\$$'; then
        echo "$g: regex $regex must be ^Name\$ or ^(Name1|Name2)\$ (Go identifiers only)" >&2
        status=1
        continue
      fi
      names "$regex" | sort > "$tmp/want"
      go test "./$pkg" -list "$regex" | grep -E '^(Test|Example|Fuzz|Benchmark)' | sort > "$tmp/got" || true
      if ! diff "$tmp/want" "$tmp/got" > "$tmp/diff"; then
        echo "$g: $regex does not select exactly the tests it names in $pkg (< named, > selected):" >&2
        cat "$tmp/diff" >&2
        status=1
      fi
      cat "$tmp/got" >> "$tmp/selected-${pkg//\//_}"
      echo "ok: $g: $(wc -l < "$tmp/got" | tr -d ' ') top-level tests of $pkg"
    done < <(entries)
    while read -r pkg; do
      sel="$tmp/selected-${pkg//\//_}"
      twice="$(sort "$sel" | uniq -d)"
      if [ -n "$twice" ]; then
        echo "$pkg: selected by more than one group: $twice" >&2
        status=1
      fi
      total="$(go test "./$pkg" -list '.*' | grep -c -E '^(Test|Example|Fuzz|Benchmark)')"
      echo "ok: ${pkg##*/}-rest: the other $((total - $(wc -l < "$sel" | tr -d ' '))) of $total top-level tests of $pkg (-skip $(rest_regex "$pkg"))"
    done < <(pkgs)
    exit "$status"
    ;;
  *)
    echo "usage: test-splits.sh packages|groups|run <group> [flags...]|--check" >&2
    exit 2
    ;;
esac
