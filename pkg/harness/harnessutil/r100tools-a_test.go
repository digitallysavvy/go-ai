package harnessutil

import (
	"context"
	"encoding/base64"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// TS Number(count) > WRITE_PROTECTION_SCAN_LIMIT: huge scan counts report the
// write as protected, and two of them must not wrap the sum negative.
func TestR100toolsaHugeScanCountsReportProtected(t *testing.T) {
	b := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	// Identity records (TS 0f4f233358): without them a differing name fails closed.
	ids := "I 0 0 0 " + b("/w/.fx") + "\nI 0 0 0 " + b("/w/x") + "\n"
	for name, counts := range map[string]string{
		"one":  "C 9223372036854775807\n",
		"two":  "C 9223372036854775807\nC 9223372036854775807\n",
		"huge": "C 99999999999999999999\n",
	} {
		stdout := "W " + b("/w") + "\nP 0 0 " + b("/w/.fx") + "\nT 0 " + b("/w/x") + "\n" + ids + counts + "E\n"
		sb := &porttoolsSandbox{result: &providerutils.SandboxRunResult{Stdout: stdout}}
		protected, err := IsSandboxWriteProtectedPath(context.Background(), IsSandboxWriteProtectedPathOptions{
			Sandbox: sb, WorkDir: "/w", Paths: []string{"/w/x"}, WriteProtectedPaths: []string{".fx"},
		})
		if err != nil || !protected {
			t.Fatalf("%s: protected=%v err=%v, want true", name, protected, err)
		}
	}
	// A small count with the same records is not protected.
	stdout := "W " + b("/w") + "\nP 0 0 " + b("/w/.fx") + "\nT 0 " + b("/w/x") + "\n" + ids + "C 3\nE\n"
	sb := &porttoolsSandbox{result: &providerutils.SandboxRunResult{Stdout: stdout}}
	protected, err := IsSandboxWriteProtectedPath(context.Background(), IsSandboxWriteProtectedPathOptions{
		Sandbox: sb, WorkDir: "/w", Paths: []string{"/w/x"}, WriteProtectedPaths: []string{".fx"},
	})
	if err != nil || protected {
		t.Fatalf("control: protected=%v err=%v, want false", protected, err)
	}
}
