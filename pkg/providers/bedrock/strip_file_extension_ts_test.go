package bedrock

import "testing"

// The TS provider-utils stripFileExtension is used by exactly one provider:
// amazon-bedrock's sanitizeDocumentName (convert-to-amazon-bedrock-chat-messages.ts:80).
// Its Go counterpart is stripBedrockFileExtension; the TS cases run against it.
func TestTSStripFileExtension(t *testing.T) {
	for _, tc := range []struct{ title, in, want string }{
		// TS: packages/provider-utils/src/strip-file-extension.test.ts :: stripFileExtension > should strip the extension from a filename
		{"should strip the extension from a filename", "report.pdf", "report"},
		// TS: packages/provider-utils/src/strip-file-extension.test.ts :: stripFileExtension > should return the input when there is no extension
		{"should return the input when there is no extension", "report", "report"},
		// TS: packages/provider-utils/src/strip-file-extension.test.ts :: stripFileExtension > should strip all extension segments for multi-dot filenames
		{"should strip all extension segments for multi-dot filenames", "archive.tar.gz", "archive"},
		// TS: packages/provider-utils/src/strip-file-extension.test.ts :: stripFileExtension > should strip a trailing dot
		{"should strip a trailing dot", "report.", "report"},
	} {
		t.Run(tc.title, func(t *testing.T) {
			if got := stripBedrockFileExtension(tc.in); got != tc.want {
				t.Fatalf("stripBedrockFileExtension(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}
