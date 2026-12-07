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
	// a server that ignores stdin EOF and has a grandchild
	tr := NewStdioTransport(StdioTransportConfig{Command: "sh", Args: []string{"-c", "sleep 300 & echo $! > " + dir + "/gc; echo $$ > " + dir + "/srv; " + os.Getenv("R116V_BODY")}})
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

func r116vAlive(pid int) bool { return syscall.Kill(pid, 0) == nil }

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
					body = "cat >/dev/null; kill $!"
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
				host := cmd.Process.Pid
				gc := r116vReadPid(t, dir+"/gc")
				srv := r116vReadPid(t, dir+"/srv")
				defer func() { // only PIDs this test started
					for _, p := range []int{gc, srv} {
						_ = syscall.Kill(p, syscall.SIGKILL)
					}
					_ = syscall.Kill(-host, syscall.SIGKILL)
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
				switch mode {
				case "SIGINT-group":
					_ = syscall.Kill(-host, syscall.SIGINT)
				case "SIGINT-host":
					_ = syscall.Kill(host, syscall.SIGINT)
				case "SIGTERM-host":
					_ = syscall.Kill(host, syscall.SIGTERM)
				case "SIGKILL-host":
					_ = syscall.Kill(host, syscall.SIGKILL)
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
