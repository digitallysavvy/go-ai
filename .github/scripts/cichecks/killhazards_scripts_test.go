package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// killWord finds a kill command in a line of shell or of embedded perl.
var killWord = regexp.MustCompile(`(^|[^A-Za-z0-9_$-])kill([ \t(]|$)`)

// The dev scripts never signal a pid they remember: bash reaps its children
// as they exit (SIGCHLD), so a remembered pid, or a group id named after one,
// can be reused by an unrelated process before the signal. The only signal is
// the one the heartbeat leader sends to its OWN process group while it is
// alive (it is a member, so the group id cannot be reused), or, without a
// group of its own, to its child before it reaped it (it is the only reaper).
// `kill -0` is an existence probe and sends nothing.
func TestScriptsSignalOnlyTheirOwnLiveGroup(t *testing.T) {
	root := repoRoot(t)
	allowed := map[string][]string{
		"heartbeat.sh": {`if ($own) { kill("-$_[0]", $$) } else { kill($_[0], $pid) unless $reaped }`},
		"gate.sh":      nil,
	}
	for file, allow := range allowed {
		b, err := os.ReadFile(filepath.Join(root, "scripts", file))
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(b), "\n") {
			code := strings.TrimSpace(line)
			if strings.HasPrefix(code, "#") || !killWord.MatchString(code) {
				continue
			}
			ok := false
			for _, m := range killWord.FindAllStringIndex(code, -1) {
				rest := code[m[0]:]
				if strings.Contains(rest[:min(len(rest), 12)], "kill -0 ") {
					ok = true
					continue
				}
				ok = false
				for _, a := range allow {
					if strings.Contains(code, a) {
						ok = true
					}
				}
				if !ok {
					break
				}
			}
			if !ok {
				t.Errorf("scripts/%s:%d signals something other than its own live group: %s", file, i+1, code)
			}
		}
	}
}

// A timeout in dry-run mode (HEARTBEAT_DRY_SIGNALS): the leader records the
// signals it would send and sends none; the command (a 2 s sleep) ends by
// itself. Both would-be signals target the leader's own group, named by the
// leader while it is alive: TERM at the timeout, KILL after the command ended
// (its leftovers). Nothing in this test signals anything.
func TestHeartbeatDryTimeoutSignalsOnlyTheLeadersOwnGroup(t *testing.T) {
	root := repoRoot(t)
	hb := filepath.Join(root, "scripts", "heartbeat.sh")
	dir := t.TempDir()
	log := filepath.Join(dir, "signals.log")
	start := time.Now()
	out, code := runIn(t, root, []string{"HEARTBEAT_DIR=" + dir, "HEARTBEAT_TIMEOUT=1s", "HEARTBEAT_DRY_SIGNALS=" + log}, "/bin/bash", hb, "t-dry", "--", "sleep", "2")
	if code != 124 || !strings.Contains(out, "killing it") || !strings.Contains(out, "heartbeat: t-dry exit=124") {
		t.Fatalf("code %d after %v: %s", code, time.Since(start), out)
	}
	b, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(lines) != 2 || !strings.HasPrefix(lines[0], "TERM ") || !strings.HasPrefix(lines[1], "KILL ") {
		t.Fatalf("signals %q, want TERM then KILL", lines)
	}
	own := regexp.MustCompile(`^(TERM|KILL) group=(\d+) leader=(\d+)$`)
	var leader string
	for _, l := range lines {
		m := own.FindStringSubmatch(l)
		if m == nil || m[2] != m[3] {
			t.Fatalf("signal %q is not to the leader's own group", l)
		}
		if leader != "" && m[3] != leader {
			t.Fatalf("two leaders: %q", lines)
		}
		leader = m[3]
	}
	if pg, _ := strconv.Atoi(leader); pg == syscall.Getpgrp() {
		t.Fatalf("the leader's group %s is the test's group", leader)
	}
	if entries, _ := filepath.Glob(filepath.Join(dir, ".t-dry.*")); len(entries) != 0 {
		t.Fatalf("stop / done files left: %v", entries)
	}
}

// The command runs under the leader: stdin is /dev/null, the exit code and
// the output pass through, it is in the leader's group (not the caller's),
// and it gets the signal dispositions it would get without heartbeat (the
// leader ignores TERM, INT and HUP only for itself). No signal is sent.
func TestHeartbeatLeaderPassesTheCommandThrough(t *testing.T) {
	root := repoRoot(t)
	hb := filepath.Join(root, "scripts", "heartbeat.sh")
	dir := t.TempDir()
	env := []string{"HEARTBEAT_DIR=" + dir, "HEARTBEAT_DRY_SIGNALS=" + filepath.Join(dir, "signals.log")}
	probe := `my @d = map { "$_=" . (defined $SIG{$_} ? $SIG{$_} : "DEFAULT") } qw(TERM INT HUP); my $in = <STDIN>; print "@d stdin=", (defined $in ? "data" : "eof"), " pgid=", getpgrp(), " ppid=", getppid(), "\n"; exit 7`
	out, code := runIn(t, root, env, "/bin/bash", hb, "t-pass", "--", "perl", "-e", probe)
	if code != 7 || !strings.Contains(out, "heartbeat: t-pass exit=7") {
		t.Fatalf("code %d: %s", code, out)
	}
	direct := exec.Command("perl", "-e", probe)
	base, _ := direct.Output()
	want := strings.Fields(string(base))[:3] // the dispositions without heartbeat
	m := regexp.MustCompile(`(TERM=\S+) (INT=\S+) (HUP=\S+) stdin=(\S+) pgid=(\d+) ppid=(\d+)`).FindStringSubmatch(out)
	if m == nil {
		t.Fatalf("no probe line: %s", out)
	}
	if m[1] != want[0] || m[2] != want[1] || m[3] != want[2] {
		t.Fatalf("dispositions %v, want %v", m[1:4], want)
	}
	if m[4] != "eof" {
		t.Fatalf("stdin is not /dev/null: %s", out)
	}
	if m[5] != m[6] {
		t.Fatalf("the command's group %s is not its leader's (pid %s)", m[5], m[6])
	}
	if pg, _ := strconv.Atoi(m[5]); pg == syscall.Getpgrp() {
		t.Fatalf("the command runs in the test's group %d", pg)
	}
	if _, err := os.Stat(filepath.Join(dir, "signals.log")); err == nil {
		t.Fatal("a signal was recorded for a command that ended by itself")
	}
	if _, code = runIn(t, root, env, "/bin/bash", hb, "t-missing", "--", "no-such-command-goai"); code != 127 {
		t.Fatalf("a missing command exits %d, want 127", code)
	}
}
