package vercel

import "testing"

// The snapshot template name is shared by every host of a Vercel project, so
// it must not depend on the Go release a host was built with, whatever the
// identity holds (invalid UTF-8 is written one way on every release).
func TestR121DeriveTemplateNameIsTheSameOnEveryGoRelease(t *testing.T) {
	params := CreateParams{Image: "node:22"}
	for _, c := range []struct{ identity, want string }{
		{"team-id", "ai-sdk-harness-v3-7ea5c9f77b20d2f8d1ebe008"},
		{"team\xffid", "ai-sdk-harness-v3-847668d35c5d919839ae2377"},
		{"team�id", "ai-sdk-harness-v3-847668d35c5d919839ae2377"}, // a valid U+FFFD is the same text as the replacement of an invalid byte
	} {
		if got := deriveTemplateName(c.identity, params); got != c.want {
			t.Errorf("deriveTemplateName(%q) = %s, want %s", c.identity, got, c.want)
		}
	}
}
