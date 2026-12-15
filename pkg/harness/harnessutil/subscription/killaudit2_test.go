package subscription

import (
	"context"
	"errors"
	"os/exec"
	"testing"
)

// kill-audit-2 L-1: the runners build their commands with exec.Command, so
// cancellation is procgroup's alone. RunCapped refuses a command from
// exec.CommandContext and starts nothing.
func TestRunCappedRefusesCommandContext(t *testing.T) {
	var cmd *exec.Cmd
	_, err := RunCapped(context.Background(), func() *exec.Cmd {
		cmd = exec.CommandContext(context.Background(), "true")
		return cmd
	})
	if err == nil || cmd.Process != nil {
		t.Fatalf("err = %v, started = %v; want a refusal before the start", err, cmd.Process != nil)
	}
}

// The contract kept from exec.CommandContext: a done ctx starts nothing and
// returns its error. A shell builtin only (no child of its own).
func TestRunnersWithADoneContextStartNothing(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := ExecFile(ctx, "sh", []string{"-c", "printf started"}, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("ExecFile = %v", err)
	}
	if err := ExecFileInput(ctx, "sh", []string{"-c", "printf started"}, "", nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("ExecFileInput = %v", err)
	}
	out, err := ExecFile(context.Background(), "sh", []string{"-c", "printf hello"}, nil)
	if err != nil || out != "hello" {
		t.Fatalf("ExecFile = %q, %v", out, err)
	}
}

// ExecFileInput's result: stderr text for a failure, the failure itself
// without stderr, ctx's error for a clean exit after ctx ended, else nil.
func TestExecInputResult(t *testing.T) {
	done, cancel := context.WithCancel(context.Background())
	cancel()
	exitErr := errors.New("exit status 2")
	for name, tc := range map[string]struct {
		ctx    context.Context
		err    error
		stderr string
		want   string
	}{
		"failure with stderr":        {context.Background(), exitErr, "denied\n", "denied\n"},
		"failure without stderr":     {context.Background(), exitErr, "", "exit status 2"},
		"clean exit":                 {context.Background(), nil, "warning\n", ""},
		"clean exit after ctx ended": {done, nil, "", context.Canceled.Error()},
		"killed after ctx ended":     {done, exitErr, "", "exit status 2"},
	} {
		got := execInputResult(tc.ctx, tc.err, tc.stderr)
		if (got == nil && tc.want != "") || (got != nil && got.Error() != tc.want) {
			t.Errorf("%s: %v, want %q", name, got, tc.want)
		}
	}
}
