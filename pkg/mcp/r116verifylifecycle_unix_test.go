//go:build unix

package mcp

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/procgroup/proctest"
)

// Round 116 verify-sweep-lifecycle. Contract: Close reaps the MCP server and
// its grandchild (the whole tree); when the host is interrupted, the table
// below records which signals leave the server running (the child is in its
// own process group, so a terminal Ctrl-C no longer reaches it).

func TestR116VerifyStdioHostChild(t *testing.T) {
	dir := os.Getenv("R116V_DIR")
	if dir == "" {
		t.Skip("child of TestR116VerifyStdioSignals")
	}
	// a server that ignores stdin EOF and has a grandchild (a waiter that
	// names dir and ends at dir/release, never signalled by the test)
	tr := NewStdioTransport(StdioTransportConfig{Command: "sh", Args: []string{"-c", proctest.Waiter(dir) + " & echo $! > " + dir + "/gc; echo $$ > " + dir + "/srv; " + os.Getenv("R116V_BODY")}})
	if err := tr.Connect(context.Background()); err != nil {
		fmt.Println("R116V-ERR", err)
		os.Exit(2)
	}
	fmt.Println("R116V-READY")
	if os.Getenv("R116V_CLOSE") == "1" {
		time.Sleep(700 * time.Millisecond)
		_ = tr.Close()
		fmt.Println("R116V-CLOSED")
	}
	time.Sleep(60 * time.Second)
}

func r116vReadPid(t *testing.T, p string) int {
	for i := 0; i < 100; i++ {
		if b, err := os.ReadFile(p); err == nil && strings.TrimSpace(string(b)) != "" {
			n, _ := strconv.Atoi(strings.TrimSpace(string(b)))
			return n
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("no pid file %s", p)
	return 0
}

func TestR116VerifyStdioSignals(t *testing.T) {
	if testing.Short() {
		t.Skip("child processes")
	}
	for _, eof := range []bool{false, true} {
		for _, mode := range []string{"close", "SIGINT-group", "SIGINT-host", "SIGTERM-host", "SIGKILL-host"} {
			mode := mode
			t.Run(fmt.Sprintf("%s/readsStdin=%v", mode, eof), func(t *testing.T) {
				dir := t.TempDir()
				cmd := exec.Command(os.Args[0], "-test.run=^TestR116VerifyStdioHostChild$", "-test.v")
				body := "wait"
				if eof { // a well-behaved server: exits on stdin EOF, taking its grandchild down
					// (by releasing it: a shell's `kill $!` may hit a job the
					// shell already reaped)
					body = "cat >/dev/null; : > " + dir + "/release; wait"
				}
				cmd.Env = append(os.Environ(), "R116V_DIR="+dir, "R116V_BODY="+body)
				if mode == "close" {
					cmd.Env = append(cmd.Env, "R116V_CLOSE=1")
				}
				cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
				out, _ := cmd.StdoutPipe()
				if err := cmd.Start(); err != nil {
					t.Fatal(err)
				}
				// The host is this test's direct child, held un-waited until
				// the deferred Wait: it is signalled only through its
				// os.Process handle. The server and its grandchild are read
				// back from files: they are released, never signalled.
				proctest.Cleanup(t, dir)
				gc := r116vReadPid(t, dir+"/gc")
				srv := r116vReadPid(t, dir+"/srv")
				r116vAlive := func(pid int) bool { return proctest.RunningIn(pid, dir) }
				defer func() {
					_ = cmd.Process.Kill() // the un-waited direct child (a zombie at worst)
					_ = cmd.Wait()
				}()
				buf := make([]byte, 4096)
				var seen string
				want := "R116V-READY"
				if mode == "close" {
					want = "R116V-CLOSED"
				}
				for !strings.Contains(seen, want) {
					n, err := out.Read(buf)
					seen += string(buf[:n])
					if err != nil {
						t.Fatalf("host output ended: %q", seen)
					}
				}
				// Every signal goes to the un-waited host through its handle.
				// "SIGINT-group" was kill(-host): the host leads a group of its
				// own (Setpgid) and its only children, the servers, run in
				// groups of their own, so the host is the group's only member
				// and the handle reaches the same process.
				switch mode {
				case "SIGINT-group", "SIGINT-host":
					_ = cmd.Process.Signal(syscall.SIGINT)
				case "SIGTERM-host":
					_ = cmd.Process.Signal(syscall.SIGTERM)
				case "SIGKILL-host":
					_ = cmd.Process.Kill()
				}
				time.Sleep(1500 * time.Millisecond)
				t.Logf("%s: server alive=%v grandchild alive=%v", mode, r116vAlive(srv), r116vAlive(gc))
				if (mode == "close" || eof) && (r116vAlive(srv) || r116vAlive(gc)) {
					t.Fatalf("%s left the server (%v) or its grandchild (%v) running", mode, r116vAlive(srv), r116vAlive(gc))
				}
			})
		}
	}
}
