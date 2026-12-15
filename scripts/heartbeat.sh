#!/usr/bin/env bash
# Run a command with a heartbeat, a time limit and stdin from /dev/null.
#
#   scripts/heartbeat.sh <name> -- <command...>
#       Runs the command (stdin /dev/null; stdout and stderr pass through),
#       touches <cache>/heartbeat/<name> every 60 s while it runs, and kills it
#       (its whole process group: TERM, then KILL 10 s later) when
#       HEARTBEAT_TIMEOUT passes. Prints one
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
#   HEARTBEAT_DRY_SIGNALS  test hook: a file; the leader appends the signals it
#                      would send (and sends none), then waits for the command
#
# How the command is stopped. This script never signals a pid (or a group id
# named after a pid): bash reaps its children as soon as they exit, so a pid
# it remembers may already name another process. The command runs under a
# small perl "leader", the first process of the job (set -m), and so the leader
# of the job's process group. The leader starts the command as its child and
# reaps it itself. To stop it, this script creates a stop file; the leader then
# signals its OWN group: it is alive and a member of the group at that moment,
# so the group id cannot have been reused. Requires perl (as gate.sh does).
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
stop="$dir/.$name.$$.stop"
done="$dir/.$name.$$.done"
rm -f "$stop" "$done"

# The leader (see the header). Arguments: stop file, done file, grace seconds,
# dry-run log ("" for real signals), then the command. It ignores TERM, INT and
# HUP itself (so a TERM to its group does not end it before the KILL) and gives
# the command the dispositions it was started with. It exits with the
# command's status (128 + signal for a signal), after creating the done file.
# On a stop it sends TERM to its group, waits up to the grace for the command,
# then sends KILL to its group (ending the command's leftovers and itself).
# Without a group of its own (job control unavailable) it signals only its
# child, and only before it reaped it (it is the only one that reaps it).
leader_pl='
use strict; use POSIX ();
my ($stop, $done, $grace, $dry) = splice(@ARGV, 0, 4);
my %orig = map { $_ => (defined $SIG{$_} ? $SIG{$_} : "DEFAULT") } qw(TERM INT HUP);
$SIG{$_} = "IGNORE" for qw(TERM INT HUP);
# With SIGCHLD ignored (inherited) the kernel would reap the child by itself
# and its pid could be reused before a signal: only waitpid here may reap it.
# The command gets the inherited disposition back (kill-audit-2 L-4).
my $chld = POSIX::SigAction->new;
POSIX::sigaction(POSIX::SIGCHLD(), undef, $chld);
POSIX::sigaction(POSIX::SIGCHLD(), POSIX::SigAction->new("DEFAULT"));
my $own = getpgrp() == $$;
my $pid = fork;
defined $pid or die "heartbeat: fork: $!\n";
if (!$pid) {
  $SIG{$_} = $orig{$_} for keys %orig;
  POSIX::sigaction(POSIX::SIGCHLD(), $chld);
  open(STDIN, "<", "/dev/null");
  { no warnings; exec { $ARGV[0] } @ARGV; }
  print STDERR "heartbeat: $ARGV[0]: $!\n";
  POSIX::_exit(127);
}
my ($reaped, $status) = (0, 0);
sub reap_nb {
  if (!$reaped && waitpid($pid, POSIX::WNOHANG()) == $pid) { ($reaped, $status) = (1, $?) }
  return $reaped;
}
sub signal {
  if ($dry ne "") {
    open(my $f, ">>", $dry) or die "heartbeat: $dry: $!\n";
    print $f "$_[0] ", ($own ? "group=" . getpgrp() . " leader=$$" : "child=$pid reaped=$reaped"), "\n";
    close $f;
    return;
  }
  if ($own) { kill("-$_[0]", $$) } else { kill($_[0], $pid) unless $reaped }
}
my $stopped;
while (!reap_nb()) {
  if (!defined $stopped && -e $stop) { signal("TERM"); $stopped = time }
  last if defined $stopped && time - $stopped >= $grace;
  select(undef, undef, undef, 0.1);
}
if (defined $stopped) {
  signal("KILL");
  waitpid($pid, 0) unless $reaped;
  exit 137;
}
if (open(my $d, ">", $done)) { close $d }
exit(POSIX::WIFEXITED($status) ? POSIX::WEXITSTATUS($status) : 128 + POSIX::WTERMSIG($status));
'

# Job control makes the leader (the job) the leader of a process group of its
# own, so a stop can end the command and everything it started without
# ending this script.
set -m
perl -e "$leader_pl" "$stop" "$done" 10 "${HEARTBEAT_DRY_SIGNALS:-}" "$@" < /dev/null &
leader=$!
printf '%s\n%s\n%s\n' "$$" "$start" "$*" > "$file"

# stop_leader asks the leader to stop the command and waits for it (at most
# the 10 s grace and a poll): nothing here signals a pid.
stop_leader() {
  : > "$stop"
  wait "$leader" 2> /dev/null
}
interrupted() {
  stop_leader
  rm -f "$file" "$stop" "$done"
  exit 130
}
trap interrupted INT TERM

# Poll often at first (most commands are short), then once a second. SECONDS
# is bash's own clock, so a poll starts no process but sleep. The done file
# says the command ended; `kill -0` (a probe, it sends nothing) ends the loop
# early if the leader died without one.
lastbeat="$start"
SECONDS=0
while [ ! -e "$done" ] && kill -0 "$leader" 2> /dev/null; do
  if [ "$SECONDS" -lt 5 ]; then sleep 0.1; else sleep 1; fi
  now=$(( start + SECONDS ))
  if [ $(( now - lastbeat )) -ge 60 ]; then
    touch "$file"
    lastbeat="$now"
  fi
  if [ $(( now - start )) -ge "$limit" ] && [ ! -e "$done" ]; then
    timedout=1
    echo "heartbeat: $name: no exit after ${limit}s, killing it" >&2
    : > "$stop"
    break
  fi
done
wait "$leader" 2> /dev/null
code=$?
[ "$timedout" = 1 ] && code=124
rm -f "$file" "$stop" "$done"
elapsed=$(( $(date +%s) - start ))
if [ "$code" != 0 ] || [ "${HEARTBEAT_QUIET:-}" != 1 ]; then
  echo "heartbeat: $name exit=$code elapsed=${elapsed}s" >&2
fi
exit "$code"
