package sdkversion_test

import (
	"regexp"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/sdkversion"
	"github.com/digitallysavvy/go-ai/pkg/version"
)

// semver is a strict MAJOR.MINOR.PATCH with an optional pre-release; the
// version is sent in every provider's user-agent header, so it must be a
// clean token (no spaces, no leading "v").
var semver = regexp.MustCompile(`^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)(-[0-9A-Za-z.-]+)?$`)

func TestVersionIsStrictSemver(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want bool
	}{
		{"release version", sdkversion.Version, true},
		{"plain", "1.2.3", true},
		{"prerelease", "0.6.0-rc.1", true},
		{"leading v", "v0.6.0", false},
		{"two parts", "0.6", false},
		{"leading zero", "01.2.3", false},
		{"whitespace", "0.6.0 ", false},
		{"empty", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := semver.MatchString(tt.in); got != tt.want {
				t.Fatalf("semver.MatchString(%q) = %v, want %v", tt.in, got, tt.want)
			}
		})
	}
}

// pkg/version re-exports the leaf constant; the two must never diverge.
func TestVersionMatchesPublicReExport(t *testing.T) {
	if version.Version != sdkversion.Version {
		t.Fatalf("version.Version = %q, sdkversion.Version = %q", version.Version, sdkversion.Version)
	}
	if got, want := version.UserAgent(), "ai/"+sdkversion.Version; got != want {
		t.Fatalf("UserAgent() = %q, want %q", got, want)
	}
	if got, want := version.SDKUserAgent(), "ai-sdk/"+sdkversion.Version; got != want {
		t.Fatalf("SDKUserAgent() = %q, want %q", got, want)
	}
}
