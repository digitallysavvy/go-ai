package pidguard

import (
	"io"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestSignalCommandGuardsEachKillOnItsOwnLine(t *testing.T) {
	cmd, err := Signal("TERM", []Target{
		{PID: 42, Identity: "1042 3315 61"},
		{PID: 1, Identity: "1 1 1"},       // init: left out
		{PID: 0, Identity: "1 1 1"},       // a group: left out
		{PID: -42, Identity: "1 1 1"},     // a group: left out
		{PID: 43, Identity: "x'; rm -rf"}, // not an identity: left out
		{PID: 44, Identity: "Mon Dec 15 10:00:00 2026 1 2"},
	})
	if err != nil {
		t.Fatal(err)
	}
	sig, targets, err := ParseSignal(cmd)
	if err != nil {
		t.Fatalf("%v\n%s", err, cmd)
	}
	if sig != "TERM" || len(targets) != 2 || targets[0].PID != 42 || targets[1].PID != 44 {
		t.Fatalf("parsed %s %+v", sig, targets)
	}
	if got := Canonical(cmd); got != "kill -TERM 42 44" {
		t.Fatalf("Canonical = %q", got)
	}
	if !IsSignal(cmd) || IsIdentify(cmd) {
		t.Fatal("marker")
	}
	if _, err := Signal("HUP", nil); err == nil {
		t.Fatal("HUP accepted")
	}
}

// ParseSignal rejects every shape that is not a guarded kill of the checked
// pid (the test sandboxes fail on these).
func TestParseSignalRejectsUnguardedShapes(t *testing.T) {
	good, _ := Signal("KILL", []Target{{PID: 42, Identity: "1042 1 2"}})
	for name, cmd := range map[string]string{
		"plain TS kill":         "kill -TERM 42 43",
		"no prelude":            SignalMarker + " TERM\nspb_is 42 '1 2 3' && kill -TERM 42\n",
		"check of another pid":  strings.Replace(good, "kill -KILL 42", "kill -KILL 43", 1),
		"group id":              strings.Replace(good, "&& kill -KILL 42", "&& kill -KILL -42", 1),
		"unguarded extra line":  good + "kill -KILL 43\n",
		"kill before the check": strings.Replace(good, "spb_is 42 '1042 1 2' && kill -KILL 42", "kill -KILL 42; spb_is 42 '1042 1 2'", 1),
		"other signal in line":  strings.Replace(good, "kill -KILL 42", "kill -TERM 42", 1),
		"pid one":               strings.ReplaceAll(good, " 42", " 1"),
		"or instead of and":     strings.Replace(good, "&&", "||", 1),
		"identity with a quote": strings.Replace(good, "'1042 1 2'", `'1042 1 2'\''x'`, 1),
	} {
		if _, _, err := ParseSignal(cmd); err == nil {
			t.Errorf("%s: accepted\n%s", name, cmd)
		}
	}
}

func TestIdentifyRoundTrip(t *testing.T) {
	cmd := Identify(42, "/home/o'neil/.state/bridge", []int{42, 43, 1, 0, -5})
	reqs, err := ParseIdentify(cmd)
	if err != nil {
		t.Fatal(err)
	}
	if len(reqs) != 2 || reqs[0].PID != 42 || reqs[0].CommandContains != "/home/o'neil/.state/bridge" || reqs[1].PID != 43 || reqs[1].CommandContains != "" {
		t.Fatalf("requests = %+v", reqs)
	}
	ids := ParseIdentities("42 1042 33 7\n43  Mon Dec 15 10:00:00 2026 5 6\n1 1 1 1\n-3 1 1 1\nx 1 1 1\n44 1042 33\n")
	if len(ids) != 2 || ids[42] != "1042 33 7" || ids[43] != "Mon Dec 15 10:00:00 2026 5 6" {
		t.Fatalf("identities = %v", ids)
	}
}

// startHeldChild starts `cat` as a direct child of this test, held unreaped
// (no Wait) until wait runs. closeInput makes it exit (EOF on stdin), never
// a signal; between the two it is an unreaped zombie whose pid stays reserved.
func startHeldChild(t *testing.T) (pid int, closeInput, wait func()) {
	t.Helper()
	cmd := exec.Command("cat")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stdout = io.Discard
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	closed, waited := false, false
	closeInput = func() {
		if !closed {
			closed = true
			_ = stdin.Close()
		}
	}
	wait = func() {
		closeInput()
		if !waited {
			waited = true
			_ = cmd.Wait()
		}
	}
	t.Cleanup(wait)
	return cmd.Process.Pid, closeInput, wait
}

func runShell(t *testing.T, script string) string {
	t.Helper()
	out, err := exec.Command("/bin/sh", "-c", script).Output()
	if err != nil {
		if _, ok := err.(*exec.ExitError); !ok {
			t.Fatal(err)
		}
	}
	return string(out)
}

// dryKill replaces the `kill` builtin with a function that only prints, so
// the real shell runs every check and no signal is sent. (Were the override
// ignored, the only pid in these commands is this test's own unreaped `cat`.)
const dryKill = "kill() { echo \"dry kill $*\"; }\n"

// The identify and signal commands run in a real /bin/sh: a live child is
// identified, identified the same way twice, and "signalled" only while its
// identity matches; a zombie is not identified at all.
func TestCommandsInARealShellWithoutSignals(t *testing.T) {
	pid, closeInput, wait := startHeldChild(t)
	p := strconv.Itoa(pid)

	ids := ParseIdentities(runShell(t, Identify(pid, "cat", []int{pid})))
	identity := ids[pid]
	if identity == "" {
		t.Fatalf("live child %d was not identified", pid)
	}
	if again := ParseIdentities(runShell(t, Identify(pid, "cat", []int{pid})))[pid]; again != identity {
		t.Fatalf("identity changed between two reads: %q then %q", identity, again)
	}
	if other := ParseIdentities(runShell(t, Identify(pid, "no-such-marker", []int{pid}))); len(other) != 0 {
		t.Fatalf("root identified although its command line lacks the marker: %v", other)
	}

	match, err := Signal("TERM", []Target{{PID: pid, Identity: identity}})
	if err != nil {
		t.Fatal(err)
	}
	if out := runShell(t, dryKill+match); strings.TrimSpace(out) != "dry kill -TERM "+p {
		t.Fatalf("matching identity: output %q, want the dry kill", out)
	}
	fields := strings.Fields(identity)
	fields[len(fields)-2] = "1" // another command line checksum
	mismatch, _ := Signal("KILL", []Target{{PID: pid, Identity: strings.Join(fields, " ")}})
	if out := runShell(t, dryKill+mismatch); out != "" {
		t.Fatalf("mismatched identity: output %q, want nothing", out)
	}

	// The child exits but is not reaped yet: a zombie, its pid reserved. It
	// is not identified, so it would not be signalled.
	closeInput()
	deadline := time.Now().Add(5 * time.Second)
	for len(ParseIdentities(runShell(t, Identify(0, "", []int{pid})))) != 0 {
		if time.Now().After(deadline) {
			t.Fatalf("the exited, unreaped child %d is still identified", pid)
		}
		time.Sleep(20 * time.Millisecond)
	}
	wait()
}
