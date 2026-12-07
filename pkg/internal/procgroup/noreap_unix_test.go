//go:build unix

package procgroup

import (
	"os/exec"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/procgroup/proctest"
)

func pgAlive(pid int) bool { return proctest.Alive(pid) }

// A kill is never issued once the child is reaped: its pid (and group id) may
// belong to another process by then. The "victim" below stands for that process:
// a group leader whose pid the reaped stdioProcess still records.
func TestNoKillAfterReap(t *testing.T) {
	victim := exec.Command("sleep", "30")
	victim.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := victim.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = syscall.Kill(-victim.Process.Pid, syscall.SIGKILL); _ = victim.Wait() })
	p := &Proc{cmd: &exec.Cmd{Process: victim.Process}, reaped: true, killed: make(chan struct{})}
	p.Kill()
	time.Sleep(50 * time.Millisecond)
	if !pgAlive(victim.Process.Pid) {
		t.Fatal("killTree signalled a process after the child was reaped")
	}
	p.reaped = false
	p.Kill()
	deadline := time.Now().Add(5 * time.Second)
	for pgAlive(victim.Process.Pid) && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if pgAlive(victim.Process.Pid) {
		t.Fatal("killTree did not kill an unreaped child")
	}
}

// syncBuf is a goroutine-safe writer (the stdout and stderr copy goroutines of
// an exec.Cmd write to it at once).
type syncBuf struct {
	mu sync.Mutex
	b  []byte
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.b = append(s.b, p...)
	return len(p), nil
}
