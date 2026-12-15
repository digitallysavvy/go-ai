package harness

import (
	"path"
	"testing"
)

// Ports harness-state-directory-path.test.ts.

const tsStateDirectory = "/home/agent/.ai-sdk-harness"
const tsAgentRunsDirectory = tsStateDirectory + "/.agent-runs"

var tsEncodedSegments = [][2]string{
	{"../../../../work/project", "..%2F..%2F..%2F..%2Fwork%2Fproject"},
	{"/work/project", "%2Fwork%2Fproject"},
	{"..", "%2E%2E"},
	{".", "%2E"},
	{"", "%"},
	{"%", "%25"},
	{"a/b", "a%2Fb"},
	{"a%2Fb", "a%252Fb"},
	{"a\\..", "a%5C.."},
	{"a\x00b", "a%00b"},
}

// TS: packages/harness/src/utils/harness-state-directory-path.test.ts :: harnessStateDirectoryPath > uses the sandbox HOME for state
func TestTSStateDirectoryUsesSandboxHome(t *testing.T) {
	if got := StateDirectoryPath("/home/agent"); got != "/home/agent/.ai-sdk-harness" {
		t.Fatal(got)
	}
}

// TS: packages/harness/src/utils/harness-state-directory-path.test.ts :: harnessStateDirectoryPath > can form the symbolic path used by the bootstrap hash
func TestTSStateDirectorySymbolicHome(t *testing.T) {
	if got := StateDirectoryPath("$HOME"); got != "$HOME/.ai-sdk-harness" {
		t.Fatal(got)
	}
}

// TS: packages/harness/src/utils/harness-state-directory-path.test.ts :: encodeHarnessPathSegment > encodes %j as %j
func TestTSEncodePathSegmentTable(t *testing.T) {
	for _, tc := range tsEncodedSegments {
		if got := EncodePathSegment(tc[0]); got != tc[1] {
			t.Errorf("EncodePathSegment(%q) = %q, want %q", tc[0], got, tc[1])
		}
	}
}

// TS: packages/harness/src/utils/harness-state-directory-path.test.ts :: encodeHarnessPathSegment > maps distinct values to distinct segments
func TestTSEncodePathSegmentDistinct(t *testing.T) {
	if EncodePathSegment("a/b") == EncodePathSegment("a-b") {
		t.Error(`"a/b" and "a-b" encode to the same segment`)
	}
	if EncodePathSegment(".") == EncodePathSegment("%2E") {
		t.Error(`"." and "%2E" encode to the same segment`)
	}
}

// TS: packages/harness/src/utils/harness-state-directory-path.test.ts :: harnessSessionDataDirectoryPath > keeps ordinary session IDs readable
func TestTSSessionDataDirectoryKeepsOrdinaryIDs(t *testing.T) {
	if got := SessionDataDirectoryPath(tsStateDirectory, "s1-abc"); got != tsAgentRunsDirectory+"/s1-abc" {
		t.Fatal(got)
	}
}

// TS: packages/harness/src/utils/harness-state-directory-path.test.ts :: harnessSessionDataDirectoryPath > encodes session ID %j as one path segment
func TestTSSessionDataDirectoryEncodesSessionIDs(t *testing.T) {
	for _, tc := range tsEncodedSegments {
		dir := SessionDataDirectoryPath(tsStateDirectory, tc[0])
		if dir != tsAgentRunsDirectory+"/"+tc[1] {
			t.Errorf("session %q => %q, want %q", tc[0], dir, tsAgentRunsDirectory+"/"+tc[1])
		}
		if path.Dir(dir) != tsAgentRunsDirectory {
			t.Errorf("session %q: dirname = %q, want %q", tc[0], path.Dir(dir), tsAgentRunsDirectory)
		}
	}
}
