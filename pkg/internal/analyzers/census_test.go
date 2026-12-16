package analyzers

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A file is left out of the census only when no setting of its tags builds
// it. A negated tag is buildable somewhere: `!goexperiment.jsonv2` is the
// default up to Go 1.26, `unix && !linux && !darwin` is solaris. Counting
// such a file as unbuildable hid it from the census on the release whose
// default excludes it.
func TestIgnoredFileIsOnlyAnUnsatisfiableConstraint(t *testing.T) {
	dir := t.TempDir()
	for i, c := range []struct {
		build   string
		ignored bool
	}{
		{"", false},
		{"//go:build ignore", true},
		{"//go:build ignore && linux", true},
		{"//go:build linux && !linux", true},
		{"//go:build !goexperiment.jsonv2", false},
		{"//go:build goexperiment.jsonv2", false},
		{"//go:build unix && !linux && !darwin && !freebsd && !openbsd && !netbsd && !dragonfly", false},
		{"//go:build !unix && !windows", false},
		{"//go:build !race", false},
		{"//go:build tsportred", false},
		{"//go:build ignore || linux", false},
	} {
		p := filepath.Join(dir, "f"+strings.Repeat("x", i)+".go")
		src := c.build + "\n\npackage p\n"
		if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := ignoredFile(p, nil); got != c.ignored {
			t.Errorf("ignoredFile(%q) = %v, want %v", c.build, got, c.ignored)
		}
		// an overlay is read instead of the file
		if got := ignoredFile(p, map[string]string{p: "//go:build ignore\n\npackage p\n"}); !got {
			t.Errorf("ignoredFile with an ignore overlay over %q = false", c.build)
		}
	}
}

// Both encoding/json implementations are type-checked whichever Go release
// runs the scan, and the procgroup fallbacks of the other unix systems and
// of the non-unix, non-windows systems have a variant.
func TestDefaultVariantsCoverEveryBuildOfTheModule(t *testing.T) {
	want := map[string]bool{
		"linux/amd64+GOEXPERIMENT=jsonv2":   false,
		"linux/amd64+GOEXPERIMENT=nojsonv2": false,
		"solaris/amd64":                     false,
		"wasip1/wasm":                       false,
	}
	for _, v := range DefaultVariants {
		if _, ok := want[v.String()]; ok {
			want[v.String()] = true
		}
	}
	for v, ok := range want {
		if !ok {
			t.Errorf("no default variant %s", v)
		}
	}
	env := strings.Join(Variant{GOOS: "linux", GOARCH: "amd64", Experiment: "nojsonv2"}.env(), " ")
	if env != "GOOS=linux GOARCH=amd64 GOEXPERIMENT=nojsonv2" {
		t.Errorf("env = %q", env)
	}
	if env := (Variant{GOOS: "linux", GOARCH: "amd64"}).env(); len(env) != 2 {
		t.Errorf("env without an experiment = %q", env)
	}
}
