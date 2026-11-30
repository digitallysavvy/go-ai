package streamcontract

import (
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
)

const r109coreEnv = "R109CORE_STREAMCONTRACT_CHILD"

// r109coreChild runs the contract over a stream built dead (its Next fails at
// once) or over a live idle one, as selected by the environment. It does
// nothing in a normal run.
func TestR109coreChild(t *testing.T) {
	switch os.Getenv(r109coreEnv) {
	case "dead":
		Run(t, "deadStream", func(*testing.T) Subject {
			return Subject{
				Next:  func() error { return errors.New("stream was never opened") },
				Close: func() error { return nil },
			}
		})
	case "live":
		Run(t, "liveStream", func(*testing.T) Subject {
			pr, write, release := PipeBody()
			_ = write
			return Subject{
				Next:    func() error { _, err := pr.Read(make([]byte, 1)); return err },
				Close:   pr.Close,
				Release: release,
			}
		})
	default:
		t.Skip("child of TestR109coreDeadSubjectIsReported")
	}
}

// A subject whose Next fails before Close passed every contract case without
// exercising anything; the blocked-Next case now fails it by name. A live
// idle stream still passes.
func TestR109coreDeadSubjectIsReported(t *testing.T) {
	run := func(mode string) (string, error) {
		cmd := exec.Command(os.Args[0], "-test.run=^TestR109coreChild$", "-test.count=1")
		cmd.Env = append(os.Environ(), r109coreEnv+"="+mode)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	out, err := run("dead")
	if err == nil || !strings.Contains(out, "not a live idle stream") {
		t.Errorf("dead subject: err=%v, want a failure naming it\n%s", err, out)
	}
	if out, err := run("live"); err != nil {
		t.Errorf("live idle subject failed: %v\n%s", err, out)
	}
}
