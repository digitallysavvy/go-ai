//go:build !windows

package harnessutil

import (
	"os"
	"path/filepath"
	"testing"
)

// The guard scripts behave the same whether or not the caller's shell options
// include nounset (SHELLOPTS, or a BASH_ENV file that runs set -u): the probe
// passes and an ordinary edit is written. On bash 3.2 (empty-array expansion)
// the scripts refused before the leading set +u.
func TestR116crharnessScriptsIgnoreCallerNounset(t *testing.T) {
	r116revguardEach(t, func(t *testing.T, ts r115guardTools, _ *r115guardEnv) {
		rc := filepath.Join(t.TempDir(), "rc")
		r116vgMust(t, os.WriteFile(rc, []byte("set -u\n"), 0o644))
		for name, env := range map[string][]string{
			"SHELLOPTS": {"SHELLOPTS=nounset"},
			"BASH_ENV":  {"BASH_ENV=" + rc},
			"both":      {"SHELLOPTS=nounset", "BASH_ENV=" + rc},
		} {
			t.Run(name, func(t *testing.T) {
				e := ts.env(t, nil)
				e.sb.env = append(e.sb.env, env...)
				r116vgWriteFile(t, filepath.Join(e.f.work, "a/cfg"), "old", 0o644)
				if !e.supported() {
					t.Fatal("the probe refused under nounset")
				}
				if err := e.write("a/cfg", "NEW\n"); err != nil {
					t.Fatalf("write under nounset: %v", err)
				}
				if got, _ := os.ReadFile(filepath.Join(e.f.work, "a/cfg")); string(got) != "NEW\n" {
					t.Fatalf("file = %q", got)
				}
			})
		}
	})
}

func TestR116crharnessSubscriptionsPanickingUnsubscribeDoesNotSkipTheRest(t *testing.T) {
	var s Subscriptions
	ran := false
	s.Add(func() { panic("x") })
	s.Add(func() { ran = true })
	var got any
	func() {
		defer func() { got = recover() }()
		s.UnsubscribeAll()
	}()
	if !ran {
		t.Fatal("second unsubscribe skipped")
	}
	if got != "x" {
		t.Fatalf("panic = %v, want the first panic raised again", got)
	}
}
