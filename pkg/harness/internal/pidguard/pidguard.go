// Package pidguard builds, and reads back, the shell commands that
// bridge.StopPreviousBridge runs inside a sandbox whose processes are isolated
// from the host, to signal a process of the previous bridge's tree.
//
// A process id from a listing names a process only at the moment of the
// listing. Every signal command therefore re-checks, in the same shell
// invocation and immediately before each `kill`, that the pid still names the
// process identified earlier: the same start time and the same command line
// (its cksum). A pid whose identity differs, or that is gone or a zombie, is
// not signalled. Nothing here ever addresses a process group (no 0 or negative
// id) or pid 1.
//
// The residual window is the time between the identity read and the `kill`
// builtin in one shell: the process would have to exit, be reaped, and its pid
// be handed to a new process in that interval. The commands are never run on
// the host: the caller only uses them when the sandbox reports
// harness.ProcessIsolationReporter.
package pidguard

import (
	"fmt"
	"hash/crc32"
	"regexp"
	"strconv"
	"strings"
)

const (
	// IdentifyMarker starts every identify command.
	IdentifyMarker = "# stop-previous-bridge: identify"
	// SignalMarker starts every signal command.
	SignalMarker = "# stop-previous-bridge: signal"
)

// prelude defines spb_cmd (the command line of a pid) and spb_id (its
// identity: start time, then the cksum of its command line). The start time
// is the same field the bridge's process listing prints: /proc/<pid>/stat
// field 22 on Linux, `ps -o lstart=` (words joined by one space) elsewhere.
// spb_id fails for a pid that is gone or a zombie.
const prelude = `set -f
spb_cmd() { { tr '\0' ' ' < "/proc/$1/cmdline" || ps -ww -o args= -p "$1"; } 2>/dev/null; }
spb_id() {
  spb_p=$1
  if [ -r /proc/self/stat ]; then
    read -r spb_s < "/proc/$spb_p/stat" || return 1
    case "$spb_s" in *') '*) ;; *) return 1 ;; esac
    set -- ${spb_s##*') '}
    case "$1" in Z*) return 1 ;; esac
    spb_t=${20}
  else
    set -- $(ps -o stat= -o lstart= -p "$spb_p")
    case "$1" in ''|Z*) return 1 ;; esac
    shift
    spb_t="$*"
  fi
  [ -n "$spb_t" ] || return 1
  spb_c=$(spb_cmd "$spb_p" | cksum) || return 1
  echo "$spb_t $spb_c"
} 2>/dev/null
`

const identifyFuncs = `spb_say() {
  if [ -n "$2" ]; then
    case "$(spb_cmd "$1")" in *"$2"*) ;; *) return 0 ;; esac
  fi
  spb_i=$(spb_id "$1") && echo "$1 $spb_i"
}
`

const signalFuncs = `spb_is() { [ "$(spb_id "$1")" = "$2" ]; }
`

// Signals are the only signal names a signal command may carry.
var Signals = map[string]bool{"TERM": true, "KILL": true}

var identityText = regexp.MustCompile(`^[0-9A-Za-z:]+( [0-9A-Za-z:]+)* [0-9]+ [0-9]+$`)

// ValidIdentity reports whether s has the identity shape spb_id prints: start
// time words, then the cksum checksum and length. Only such text is embedded
// in a command, so it never needs more than single quotes.
func ValidIdentity(s string) bool { return identityText.MatchString(s) }

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// Identify returns the command that prints `<pid> <identity>` for each pid of
// pids that still runs. root, when it is among pids, is printed only while its
// command line contains rootCommandContains. Pids of 1 or less are left out.
func Identify(root int, rootCommandContains string, pids []int) string {
	var b strings.Builder
	b.WriteString(IdentifyMarker + "\n" + prelude + identifyFuncs)
	for _, pid := range pids {
		if pid <= 1 {
			continue
		}
		if pid == root {
			fmt.Fprintf(&b, "spb_say %d %s\n", pid, shellQuote(rootCommandContains))
		} else {
			fmt.Fprintf(&b, "spb_say %d\n", pid)
		}
	}
	return b.String()
}

// ParseIdentities reads the output of an Identify command.
func ParseIdentities(out string) map[int]string {
	ids := map[int]string{}
	for _, line := range strings.Split(out, "\n") {
		pidText, identity, ok := strings.Cut(strings.TrimSpace(line), " ")
		if !ok {
			continue
		}
		pid, err := strconv.Atoi(pidText)
		if err != nil || pid <= 1 || strconv.Itoa(pid) != pidText {
			continue
		}
		identity = strings.Join(strings.Fields(identity), " ")
		if ValidIdentity(identity) {
			ids[pid] = identity
		}
	}
	return ids
}

// Target is a pid and the identity it must still have when it is signalled.
type Target struct {
	PID      int
	Identity string
}

// Signal returns the command that sends signal to each target whose pid still
// has its identity, checked right before its own `kill`. A target with a pid
// of 1 or less, or an identity that is not ValidIdentity, is left out; an
// unknown signal yields an error.
func Signal(signal string, targets []Target) (string, error) {
	if !Signals[signal] {
		return "", fmt.Errorf("pidguard: unsupported signal %q", signal)
	}
	var b strings.Builder
	b.WriteString(SignalMarker + " " + signal + "\n" + prelude + signalFuncs)
	for _, t := range targets {
		if t.PID <= 1 || !ValidIdentity(t.Identity) {
			continue
		}
		fmt.Fprintf(&b, "spb_is %d '%s' && kill -%s %d\n", t.PID, t.Identity, signal, t.PID)
	}
	return b.String(), nil
}

// IsIdentify reports whether command is an Identify command.
func IsIdentify(command string) bool { return strings.HasPrefix(command, IdentifyMarker+"\n") }

// IsSignal reports whether command is a Signal command.
func IsSignal(command string) bool { return strings.HasPrefix(command, SignalMarker+" ") }

var (
	sayLine    = regexp.MustCompile(`^spb_say ([0-9]+)(?: ('(?:[^']|'\\'')*'))?$`)
	signalLine = regexp.MustCompile(`^spb_is ([0-9]+) '([^']*)' && kill -([A-Z]+) ([0-9]+)$`)
)

func body(command, head, funcs string) ([]string, bool) {
	rest, ok := strings.CutPrefix(command, head+prelude+funcs)
	if !ok {
		return nil, false
	}
	lines := strings.Split(strings.TrimSuffix(rest, "\n"), "\n")
	if len(lines) == 1 && lines[0] == "" {
		return nil, true
	}
	return lines, true
}

// Request is one pid an Identify command asks about.
type Request struct {
	PID int
	// CommandContains is set for the root: it is reported only while its
	// command line contains this text.
	CommandContains string
}

// ParseIdentify reads an Identify command back (for test sandboxes).
func ParseIdentify(command string) ([]Request, error) {
	lines, ok := body(command, IdentifyMarker+"\n", identifyFuncs)
	if !ok {
		return nil, fmt.Errorf("pidguard: not an identify command")
	}
	var out []Request
	for _, line := range lines {
		m := sayLine.FindStringSubmatch(line)
		if m == nil {
			return nil, fmt.Errorf("pidguard: unexpected identify line %q", line)
		}
		pid, _ := strconv.Atoi(m[1])
		r := Request{PID: pid}
		if m[2] != "" {
			r.CommandContains = strings.ReplaceAll(m[2][1:len(m[2])-1], `'\''`, "'")
		}
		out = append(out, r)
	}
	return out, nil
}

// ParseSignal reads a Signal command back and checks its shape: every line
// sends the command's one signal to a pid greater than 1, guarded by the
// identity check of that same pid on the same line. Any other line is an
// error. Used by test sandboxes and guard tests.
func ParseSignal(command string) (signal string, targets []Target, err error) {
	head, _, ok := strings.Cut(command, "\n")
	if !ok || !strings.HasPrefix(head, SignalMarker+" ") {
		return "", nil, fmt.Errorf("pidguard: not a signal command")
	}
	signal = strings.TrimPrefix(head, SignalMarker+" ")
	if !Signals[signal] {
		return "", nil, fmt.Errorf("pidguard: unsupported signal %q", signal)
	}
	lines, ok := body(command, head+"\n", signalFuncs)
	if !ok {
		return "", nil, fmt.Errorf("pidguard: signal command without the identity prelude")
	}
	for _, line := range lines {
		m := signalLine.FindStringSubmatch(line)
		if m == nil {
			return "", nil, fmt.Errorf("pidguard: unguarded or malformed signal line %q", line)
		}
		if m[1] != m[4] {
			return "", nil, fmt.Errorf("pidguard: line checks pid %s but signals pid %s", m[1], m[4])
		}
		if m[3] != signal {
			return "", nil, fmt.Errorf("pidguard: line sends %s in a %s command", m[3], signal)
		}
		pid, _ := strconv.Atoi(m[1])
		if pid <= 1 || strconv.Itoa(pid) != m[1] {
			return "", nil, fmt.Errorf("pidguard: signal to pid %s", m[1])
		}
		if !ValidIdentity(m[2]) {
			return "", nil, fmt.Errorf("pidguard: malformed identity %q", m[2])
		}
		targets = append(targets, Target{PID: pid, Identity: m[2]})
	}
	return signal, targets, nil
}

// Canonical returns `kill -<signal> <pids>` for a Signal command (the TS
// command it replaces), or "" when command is not a well-formed one.
func Canonical(command string) string {
	signal, targets, err := ParseSignal(command)
	if err != nil {
		return ""
	}
	ids := make([]string, len(targets))
	for i, t := range targets {
		ids[i] = strconv.Itoa(t.PID)
	}
	return "kill -" + signal + " " + strings.Join(ids, " ")
}

// FakeIdentity is the identity a test sandbox reports for a process with this
// start time and command line: the start time, then a CRC-32 and the length of
// the command line, like spb_id's cksum.
func FakeIdentity(start, commandLine string) string {
	return fmt.Sprintf("%s %d %d", strings.Join(strings.Fields(start), " "), crc32.ChecksumIEEE([]byte(commandLine)), len(commandLine))
}

// FakeProcess is what a test sandbox knows of a pid.
type FakeProcess struct {
	Start       string
	CommandLine string
}

// AnswerIdentify answers an Identify command for a test sandbox from lookup
// (ok false: no such running process). It returns false when command is not
// an Identify command.
func AnswerIdentify(command string, lookup func(pid int) (FakeProcess, bool)) (string, bool) {
	if !IsIdentify(command) {
		return "", false
	}
	reqs, err := ParseIdentify(command)
	if err != nil {
		return "", true
	}
	var lines []string
	for _, r := range reqs {
		p, ok := lookup(r.PID)
		if !ok || (r.CommandContains != "" && !strings.Contains(p.CommandLine, r.CommandContains)) {
			continue
		}
		lines = append(lines, fmt.Sprintf("%d %s", r.PID, FakeIdentity(p.Start, p.CommandLine)))
	}
	if len(lines) == 0 {
		return "", true
	}
	return strings.Join(lines, "\n") + "\n", true
}

// ApplySignal simulates a Signal command for a test sandbox: it calls deliver
// for each target whose pid still has its identity per lookup, in order, and
// returns the canonical form. A malformed command returns an error.
func ApplySignal(command string, lookup func(pid int) (FakeProcess, bool), deliver func(pid int, signal string)) (string, error) {
	signal, targets, err := ParseSignal(command)
	if err != nil {
		return "", err
	}
	for _, t := range targets {
		if p, ok := lookup(t.PID); ok && FakeIdentity(p.Start, p.CommandLine) == t.Identity {
			deliver(t.PID, signal)
		}
	}
	return Canonical(command), nil
}
