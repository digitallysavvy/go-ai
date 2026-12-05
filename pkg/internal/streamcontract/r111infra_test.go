package streamcontract

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

const r111infraEnv = "R111INFRA_STREAMCONTRACT_CHILD"

// Child of TestR111infraEmptySubjectFails: the contract over a Subject with no
// Next and no Close (a Maker that built nothing).
func TestR111infraChild(t *testing.T) {
	if os.Getenv(r111infraEnv) == "" {
		t.Skip("child of TestR111infraEmptySubjectFails")
	}
	Run(t, "emptyStream", func(*testing.T) Subject { return Subject{} })
}

// Vacuity (R111): a subject with nothing behind it fails the contract; it must
// not pass because no case could touch it.
func TestR111infraEmptySubjectFails(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^TestR111infraChild$", "-test.count=1")
	cmd.Env = append(os.Environ(), r111infraEnv+"=1")
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("an empty subject passed the contract:\n%s", out)
	}
	if !strings.Contains(string(out), "Maker built a Subject") {
		t.Fatalf("the failure does not name the stream:\n%s", out)
	}
}
