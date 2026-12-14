#!/usr/bin/env bash
# Run a command with a heartbeat, a time limit and stdin from /dev/null.
#
#   scripts/heartbeat.sh <name> -- <command...>
#       Runs the command (stdin /dev/null; stdout and stderr pass through),
#       touches <cache>/heartbeat/<name> every 60 s while it runs, and kills it
#       (its whole process group) when HEARTBEAT_TIMEOUT passes. Prints one
#       line to stderr: "heartbeat: <name> exit=<code> elapsed=<n>s" (nothing
#       when HEARTBEAT_QUIET=1 and the exit code is 0). Exit status: the
#       command's, or 124 on a timeout.
#   scripts/heartbeat.sh --list
#       One line per beat file: name, age of the last beat, running or dead.
#       A beat file is removed when its command ends, so a file whose process
#       is gone (or has not beaten for 3 minutes) is a run that died or hung.
#
# Environment:
#   HEARTBEAT_TIMEOUT  seconds, or a number with s, m or h (default 45m)
#   HEARTBEAT_DEADLINE optional absolute deadline in epoch seconds
#   HEARTBEAT_QUIET    1: print the result line only for a non-zero exit
#   HEARTBEAT_DIR      the beat directory (default: <user cache dir>/go-ai-gate/heartbeat,
#                      ~/Library/Caches on macOS, $XDG_CACHE_HOME or ~/.cache elsewhere)
#
# Written for bash 3.2 (the macOS /bin/bash): no associative arrays, no wait -n.
set -u

if [ -n "${HEARTBEAT_DIR:-}" ]; then
  dir="$HEARTBEAT_DIR"
elif [ "$(uname -s)" = Darwin ]; then
  dir="$HOME/Library/Caches/go-ai-gate/heartbeat"
else
  dir="${XDG_CACHE_HOME:-$HOME/.cache}/go-ai-gate/heartbeat"
fi

mtime() { # <file>: seconds since the epoch
  if [ "$(uname -s)" = Darwin ]; then stat -f %m "$1" 2> /dev/null; else stat -c %Y "$1" 2> /dev/null; fi
}

to_seconds() { # 45m, 90s, 2h, 300
  case "$1" in
    *h) echo $(( ${1%h} * 3600 )) ;;
    *m) echo $(( ${1%m} * 60 )) ;;
    *s) echo $(( ${1%s} )) ;;
    *) echo $(( $1 )) ;;
  esac
}

if [ "${1:-}" = --list ]; then
  now="$(date +%s)"
  found=0
  for f in "$dir"/*; do
    [ -f "$f" ] || continue
    found=1
    name="$(basename "$f")"
    pid="$(sed -n 1p "$f" 2> /dev/null)"
    m="$(mtime "$f")"
    age=$(( now - ${m:-$now} ))
    state=dead
    if [ -n "$pid" ] && kill -0 "$pid" 2> /dev/null && [ "$age" -le 180 ]; then state=running; fi
    printf '%s\t%ss\t%s\n' "$name" "$age" "$state"
  done
  [ "$found" = 1 ] || echo "(no heartbeats)"
  exit 0
fi

name="${1:-}"
if [ -z "$name" ] || [ "${2:-}" != -- ] || [ $# -lt 3 ]; then
  echo "usage: heartbeat.sh <name> -- <command...> | --list" >&2
  exit 2
fi
case "$name" in
  *[!A-Za-z0-9._-]*) echo "heartbeat: the name may hold only letters, digits, . _ -" >&2; exit 2 ;;
esac
shift 2

limit="$(to_seconds "${HEARTBEAT_TIMEOUT:-45m}")" || exit 2
mkdir -p "$dir" || exit 2
file="$dir/$name"
start="$(date +%s)"
if [ -n "${HEARTBEAT_DEADLINE:-}" ]; then
  case "$HEARTBEAT_DEADLINE" in *[!0-9]*) exit 2 ;; esac
  remaining=$(( HEARTBEAT_DEADLINE - start ))
  if [ "$remaining" -le 0 ]; then
    echo "heartbeat: $name: total deadline already passed" >&2
    exit 124
  fi
  if [ "$remaining" -lt "$limit" ]; then limit="$remaining"; fi
fi
timedout=0

# Job control gives the command its own process group, so a timeout can end
# the command and everything it started without ending this script.
set -m
"$@" < /dev/null &
child=$!
printf '%s\n%s\n%s\n' "$$" "$start" "$*" > "$file"

kill_child() {
  kill -TERM -- "-$child" 2> /dev/null || kill -TERM "$child" 2> /dev/null
  local i=0
  while kill -0 "$child" 2> /dev/null && [ "$i" -lt 10 ]; do sleep 1; i=$((i + 1)); done
  kill -KILL -- "-$child" 2> /dev/null || kill -KILL "$child" 2> /dev/null
}
interrupted() {
  kill_child
  rm -f "$file"
  exit 130
}
trap interrupted INT TERM

# Poll often at first (most commands are short), then once a second. SECONDS
# is bash's own clock, so a poll starts no process but sleep.
lastbeat="$start"
SECONDS=0
while kill -0 "$child" 2> /dev/null; do
  if [ "$SECONDS" -lt 5 ]; then sleep 0.1; else sleep 1; fi
  now=$(( start + SECONDS ))
  if [ $(( now - lastbeat )) -ge 60 ]; then
    touch "$file"
    lastbeat="$now"
  fi
  if [ $(( now - start )) -ge "$limit" ] && kill -0 "$child" 2> /dev/null; then
    timedout=1
    echo "heartbeat: $name: no exit after ${limit}s, killing it" >&2
    kill_child
    break
  fi
done
wait "$child" 2> /dev/null
code=$?
[ "$timedout" = 1 ] && code=124
rm -f "$file"
elapsed=$(( $(date +%s) - start ))
if [ "$code" != 0 ] || [ "${HEARTBEAT_QUIET:-}" != 1 ]; then
  echo "heartbeat: $name exit=$code elapsed=${elapsed}s" >&2
fi
exit "$code"
