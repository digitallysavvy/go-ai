//go:build unix

package procgroup

import (
	"bytes"
	"context"
	"os/exec"
	"syscall"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/procgroup/proctest"
	"golang.org/x/sys/unix"
)

// Contract (terminal): a command started through procgroup runs in a session
// of its own, so it has no controlling terminal: /dev/tty fails at once
// instead of stopping the command (SIGTTIN) until the ctx ends.
func TestTTYCellsProcgroupRun(t *testing.T) {
	if !proctest.EnterPTY(t) {
		return
	}
	proctest.RunTTYCells(t, func(ctx context.Context, script string) (string, error) {
		cmd := exec.Command("sh", "-c", script)
		var out bytes.Buffer
		cmd.Stdout = &out
		err := Run(ctx, cmd, 500*time.Millisecond)
		return out.String(), err
	})
}

// The child is a session leader and group leader (setsid, group id == pid), so
// the group kill reaches its grandchildren; and Setup cannot produce the
// setsid + setpgid combination that makes the child fail with EPERM, whatever
// attributes the caller had set.
func TestSetupSessionAttrs(t *testing.T) {
	cmd := exec.Command("sh", "-c", "exit 0")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Foreground: true, Setctty: true, Pgid: 7}
	Setup(cmd)
	a := cmd.SysProcAttr
	if !a.Setsid || a.Setpgid || a.Foreground || a.Setctty {
		t.Fatalf("SysProcAttr = %+v: want Setsid only", *a)
	}
	p, err := Start(cmd)
	if err != nil {
		t.Fatalf("start with an inherited Setpgid: %v", err)
	}
	if err := p.Reap(true); err != nil {
		t.Fatal(err)
	}
}

func TestChildLeadsItsSessionAndGroup(t *testing.T) {
	cmd := exec.Command("sleep", "300")
	p, err := Start(cmd)
	if err != nil {
		t.Fatal(err)
	}
	pid := cmd.Process.Pid
	if sid, err := unix.Getsid(pid); err != nil || sid != pid {
		t.Fatalf("session of the child = %d (%v), want its own pid %d", sid, err, pid)
	}
	if pg, err := unix.Getpgid(pid); err != nil || pg != pid {
		t.Fatalf("group of the child = %d (%v), want its own pid %d", pg, err, pid)
	}
	p.Kill()
	_ = p.Reap(false)
}
