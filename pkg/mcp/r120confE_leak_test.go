//go:build unix

package mcp

import (
	"context"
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

// confEZombies counts unreaped children of this test binary.
func confEZombies() int {
	out, err := exec.Command("ps", "-axo", "pid=,ppid=,stat=").Output()
	if err != nil {
		return -1
	}
	n := 0
	me := strconv.Itoa(os.Getpid())
	for _, l := range strings.Split(string(out), "\n") {
		f := strings.Fields(l)
		if len(f) == 3 && f[1] == me && strings.HasPrefix(f[2], "Z") {
			n++
		}
	}
	return n
}

func confECycles(t *testing.T, site string, n int, cycle func(i int)) {
	t.Helper()
	snap := gosnap.Take()
	for i := 0; i < 5; i++ { // warm up
		cycle(i)
	}
	fd0, z0 := confEFDs(), confEZombies()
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
	z := confEZombies()
	t.Logf("%s: %d cycles: fds %d -> %d, zombie children %d -> %d", site, n, fd0, fd1, z0, z)
	if fd1 > fd0+2 {
		t.Errorf("%s: fd leak %d -> %d after %d cycles", site, fd0, fd1, n)
	}
	if z > z0 {
		t.Errorf("%s: %d zombie children (%d before)", site, z, z0)
	}
}

func TestConfELeakMCPStdio(t *testing.T) {
	scripts := []string{"sleep 30 & wait", "sleep 30 & exit 0", "exit 0", "cat"}
	confECycles(t, "mcp stdio Connect+Close", 200, func(i int) {
		tr := NewStdioTransport(StdioTransportConfig{Command: "sh", Args: []string{"-c", scripts[i%len(scripts)]}, Stderr: io.Discard})
		if err := tr.Connect(context.Background()); err != nil {
			t.Fatal(err)
		}
		if i%2 == 0 {
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
			_, _ = tr.Receive(ctx) // the exit of "exit 0" ends the stream; the others time out
			cancel()
		}
		_ = tr.Close()
	})
}
