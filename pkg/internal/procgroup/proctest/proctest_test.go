//go:build unix

package proctest

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestAliveSeesLiveAndGoneAndZombie(t *testing.T) {
	if !Alive(os.Getpid()) {
		t.Fatal("this process is not alive")
	}
	if Alive(0) || Alive(-1) {
		t.Fatal("a non-pid is alive")
	}
	cmd := exec.Command("true")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pid := cmd.Process.Pid
	if !WaitGone(pid) { // exits, stays a zombie until Wait: not alive
		t.Fatal("an exited, unreaped child counts as alive")
	}
	_ = cmd.Wait()
	if Alive(pid) {
		t.Fatal("a reaped child is alive")
	}
}

func TestShapesRecordTheirPids(t *testing.T) {
	names := map[string]bool{}
	for _, s := range Shapes() {
		names[s.Name] = true
		script := s.Script("/dir")
		if !strings.Contains(script, "/dir/leader.pid") || !strings.Contains(script, "/dir/gc.pid") {
			t.Errorf("shape %s does not record its pids: %s", s.Name, script)
		}
	}
	for _, want := range []string{"plain", "ignores-sigterm", "fifo", "holds-stdout", "setsid-daemon"} {
		if !names[want] {
			t.Errorf("shape %s missing", want)
		}
	}
}
