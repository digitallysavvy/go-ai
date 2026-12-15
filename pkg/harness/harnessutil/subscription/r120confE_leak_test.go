//go:build unix

package subscription

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/gosnap"
	"github.com/digitallysavvy/go-ai/pkg/internal/procgroup/proctest"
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

func TestConfELeakSubscription(t *testing.T) {
	confECycles(t, "RunCapped (exit / bg child / ctx)", 200, func(i int) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		scripts := []string{"echo hi", "exit 3", "sleep 30 & echo x", "sleep 30 & wait", "head -c 3000000 /dev/zero"}
		sc := scripts[i%len(scripts)]
		if sc == "sleep 30 & wait" {
			cancel()
			ctx, cancel = context.WithTimeout(context.Background(), 30*time.Millisecond)
			defer cancel()
		}
		_, _ = RunCapped(ctx, func() *exec.Cmd { return exec.Command("sh", "-c", sc) })
	})
	confECycles(t, "ExecFileInput", 200, func(i int) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		var b bytes.Buffer
		_ = b
		_ = ExecFileInput(ctx, "sh", []string{"-c", "cat >/dev/null; sleep 30 & exit 2"}, strings.Repeat("x", 100000), nil)
	})
}

// A setsid daemon that holds stdin, stdout AND stderr after the leader exited:
// RunCapped and ExecFileInput must return (bounded pipe grace) with a stdin
// larger than the pipe buffer still unwritten.
func TestConfEDaemonHoldsAllThreePipes(t *testing.T) {
	for _, site := range []string{"RunCapped", "ExecFileInput"} {
		t.Run(site, func(t *testing.T) {
			dir := t.TempDir()
			proctest.Cleanup(t, dir)
			script := proctest.SetsidDaemon(dir) + "; echo $$ > " + dir + "/leader.pid"
			done := make(chan error, 1)
			go func() {
				if site == "RunCapped" {
					_, err := RunCapped(context.Background(), func() *exec.Cmd {
						c := exec.Command("sh", "-c", script)
						c.Stdin = strings.NewReader(strings.Repeat("x", 4<<20))
						return c
					})
					done <- err
					return
				}
				done <- ExecFileInput(context.Background(), "sh", []string{"-c", script}, strings.Repeat("x", 4<<20), nil)
			}()
			select {
			case err := <-done:
				t.Logf("%s returned: %v", site, err)
			case <-time.After(15 * time.Second):
				t.Fatalf("%s did not return while a setsid daemon holds stdin, stdout and stderr", site)
			}
		})
	}
}

// Stdin is delivered in full to a slow reader (the pipe grace only starts at the
// exit), and the output cap is enforced exactly.
func TestConfEStdinInFullAndCapExact(t *testing.T) {
	dir := t.TempDir()
	in := strings.Repeat("0123456789abcdef", 1<<19) // 8 MiB
	if err := ExecFileInput(context.Background(), "sh", []string{"-c", "sleep 0.7; cat > " + dir + "/got"}, in, nil); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(dir + "/got")
	if err != nil || string(b) != in {
		t.Fatalf("stdin delivered %d of %d bytes (err %v)", len(b), len(in), err)
	}
	out, err := RunCapped(context.Background(), func() *exec.Cmd {
		return exec.Command("sh", "-c", "head -c "+strconv.Itoa(3*MaxBuffer)+" /dev/zero | tr '\\0' a")
	})
	t.Logf("cap case: len(out)=%d MaxBuffer=%d err=%v", len(out), MaxBuffer, err)
	if err == nil || len(out) > MaxBuffer {
		t.Fatalf("cap not enforced: len %d err %v", len(out), err)
	}
}
