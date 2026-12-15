//go:build unix

package local

import (
	"context"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/gosnap"
	"golang.org/x/sys/unix"
)

func confEFDs() int {
	n := 0
	for fd := 0; fd < 8192; fd++ {
		if _, err := unix.FcntlInt(uintptr(fd), unix.F_GETFD, 0); err == nil {
			n++
		}
	}
	return n
}

// confEZombies counts, as leaders, the unreaped children of this test binary
// that the code under test started: every one of them is started through procgroup (Setsid),
// so it leads its own process group (pid == pgid), and a leader the code failed
// to reap stays a zombie child of this binary with pid == pgid.
//
// Zombie children with pid != pgid are not counted: they are members of a
// group the code under test killed (a script's `sleep 30 &`). They become
// children of this binary only because procleak.Main makes the test binary a
// subreaper on Linux (orphans reparent to it instead of to init), and nothing
// in the binary reaps processes it did not start (reaping them here would
// race the waits of os/exec). On a system without a subreaper init reaps them.
// They are returned as orphans, for the log.
func confEZombies() (leaders, orphans int) {
	out, err := exec.Command("ps", "-axo", "pid=,ppid=,pgid=,stat=").Output()
	if err != nil {
		return -1, -1
	}
	me := strconv.Itoa(os.Getpid())
	for _, l := range strings.Split(string(out), "\n") {
		f := strings.Fields(l)
		if len(f) != 4 || f[1] != me || !strings.HasPrefix(f[3], "Z") {
			continue
		}
		if f[0] == f[2] {
			leaders++
		} else {
			orphans++
		}
	}
	return leaders, orphans
}

func confECycles(t *testing.T, site string, n int, cycle func(i int)) {
	t.Helper()
	snap := gosnap.Take()
	for i := 0; i < 5; i++ { // warm up
		cycle(i)
	}
	fd0 := confEFDs()
	z0, o0 := confEZombies()
	for i := 0; i < n; i++ {
		cycle(i)
	}
	snap.Settled(t)
	var fd1 int
	for dl := time.Now().Add(5 * time.Second); ; {
		fd1 = confEFDs()
		if fd1 <= fd0+2 || time.Now().After(dl) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	z, o := confEZombies()
	t.Logf("%s: %d cycles: fds %d -> %d, unreaped group leaders %d -> %d (zombie group members reparented to this subreaper, not counted: %d -> %d)", site, n, fd0, fd1, z0, z, o0, o)
	if fd1 > fd0+2 {
		t.Errorf("%s: fd leak %d -> %d after %d cycles", site, fd0, fd1, n)
	}
	if z > z0 {
		t.Errorf("%s: %d unreaped group leaders among the zombie children (%d before): the code under test did not reap a child it started", site, z, z0)
	}
}

func TestConfELeakLocal(t *testing.T) {
	s := r116lNew(t)
	cmds := []string{"echo hi", "exit 3", "sleep 30 & wait", "sleep 30 & echo x", "head -c 200000 /dev/zero"}
	confECycles(t, "local.Session.Run", 200, func(i int) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		if i%2 == 1 || strings.Contains(cmds[i%len(cmds)], "sleep") {
			cancel()
			ctx, cancel = context.WithTimeout(context.Background(), 30*time.Millisecond)
		}
		defer cancel()
		_, _ = s.Run(ctx, providerutils.SandboxProcessOptions{Command: cmds[i%len(cmds)]})
	})
	confECycles(t, "local.Session.Spawn+Kill+Wait", 200, func(i int) {
		p, err := s.Spawn(context.Background(), providerutils.SandboxProcessOptions{Command: "sleep 30 & wait", Stdin: i%2 == 0})
		if err != nil {
			t.Fatal(err)
		}
		_ = p.Kill()
		_, _ = p.Wait()
		confEClose(p)
	})
	confECycles(t, "local.Session.Spawn+ctx cancel+Wait", 200, func(i int) {
		ctx, cancel := context.WithCancel(context.Background())
		p, err := s.Spawn(ctx, providerutils.SandboxProcessOptions{Command: "sleep 30 & wait"})
		if err != nil {
			t.Fatal(err)
		}
		cancel()
		_, _ = p.Wait()
		confEClose(p)
	})
	confECycles(t, "local.Session.Spawn exits by itself+Wait", 200, func(i int) {
		p, err := s.Spawn(context.Background(), providerutils.SandboxProcessOptions{Command: "echo hi"})
		if err != nil {
			t.Fatal(err)
		}
		_, _ = p.Wait()
		confEClose(p)
	})
}

// The read ends (and the stdin write end) belong to the caller of Spawn.
func confEClose(p providerutils.SandboxProcess) {
	if c, ok := p.Stdout().(io.Closer); ok {
		_ = c.Close()
	}
	if c, ok := p.Stderr().(io.Closer); ok {
		_ = c.Close()
	}
	if w, ok := p.(providerutils.WritableSandboxProcess); ok {
		_ = w.Stdin().Close()
	}
}
