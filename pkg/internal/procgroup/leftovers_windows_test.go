//go:build windows

package procgroup

import (
	"io"
	"os"
	"os/exec"
	"testing"
	"time"
)

// Reap(true) ends what the child left behind in its job: the leader exits at
// once and leaves a ping holding the write end of a pipe; the read end sees
// EOF only when every holder is gone. (Windows only; it is compiled by vet on
// other systems but was not run when this was written.)
func TestReapLeftoversKillsTheJob(t *testing.T) {
	pr, pw, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer pr.Close()
	cmd := exec.Command("cmd.exe", "/c", "start /b ping -n 120 127.0.0.1")
	cmd.Stdout = pw
	p, err := Start(cmd)
	_ = pw.Close()
	if err != nil {
		t.Fatal(err)
	}
	eof := make(chan struct{})
	go func() { _, _ = io.Copy(io.Discard, pr); close(eof) }()
	_ = p.Reap(true)
	select {
	case <-eof:
	case <-time.After(30 * time.Second):
		t.Fatal("a process the child left in its job still holds the pipe after Reap(true)")
	}
}
