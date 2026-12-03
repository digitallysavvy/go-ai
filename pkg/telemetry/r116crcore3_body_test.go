package telemetry

import (
	"strings"
	"testing"
)

// Round 116 crcore3, mutation survivors of redact_body_text.go.

func r116c3sse(payload string) string {
	return strings.ReplaceAll(`{"tools":[{"type":"mcp","authorization":"X"}]}`, "X", payload)
}

// redactSSE:10 and ssePayload:8: the rewritten data line is exactly the
// redacted payload, with no space added in front, and a one-space payload line
// next to it adds no space at the end.
func TestR116crcore3SSEExactOutput(t *testing.T) {
	secret := r116c3sse(r115redactMarker)
	clean := r116c3sse("[redacted]")
	for name, tc := range map[string]struct{ in, want string }{
		"one data line":                {"data: " + secret + "\n\n", "data: " + clean + "\n\n"},
		"no space after the colon":     {"data:" + secret + "\n", "data: " + clean + "\n"},
		"CRLF":                         {"data: " + secret + "\r\n\r\n", "data: " + clean + "\r\n\r\n"},
		"event field kept":             {"event: x\ndata: " + secret + "\n\n", "event: x\ndata: " + clean + "\n\n"},
		"empty data line after (join)": {"data: " + secret + "\ndata: \n\n", "data: " + clean + " \n\n"},
	} {
		out, ch, ok := redactSSE([]byte(tc.in), 0)
		if !ok || !ch || string(out) != tc.want {
			t.Errorf("%s: ok=%v changed=%v\n got %q\nwant %q", name, ok, ch, out, tc.want)
		}
	}
}

// splitSSELines:10 (a CR as the last byte must not index past the end) and :13
// (no empty trailing line after a final terminator).
func TestR116crcore3SplitSSELines(t *testing.T) {
	for _, tc := range []struct {
		in    string
		lines int
		last  string
	}{
		{"data: x\r", 1, "\r"},
		{"a\n", 1, "\n"},
		{"a\r\n", 1, "\r\n"},
		{"a\nb", 2, ""},
		{"", 0, ""},
		{"\n", 1, "\n"},
	} {
		got := splitSSELines([]byte(tc.in))
		if len(got) != tc.lines {
			t.Errorf("%q: %d lines, want %d", tc.in, len(got), tc.lines)
			continue
		}
		if tc.lines > 0 && string(got[len(got)-1].term) != tc.last {
			t.Errorf("%q: last terminator %q, want %q", tc.in, got[len(got)-1].term, tc.last)
		}
	}
}

// sseStructured:6 / :7 / :12: a data payload claims JSON by its first byte
// ({, [ or "), a payload of one byte counts, an empty payload does not (and
// must not be indexed).
func TestR116crcore3SSEStructured(t *testing.T) {
	for in, want := range map[string]bool{
		"data: {":           true,
		"data: [":           true,
		`data: "`:           true,
		"data:\t{x":         true,
		"data: x":           false,
		"data:":             false,
		"data: ":            false,
		"event: {":          false,
		"id: 1\ndata: x":    false,
		"nothing":           false,
		": data {":          false,
		"event: {\ndata: x": false,
		"id: [\r\ndata: y":  false,
		"retry: \"\ndata:":  false,
	} {
		if got := sseStructured([]byte(in)); got != want {
			t.Errorf("sseStructured(%q) = %v, want %v", in, got, want)
		}
	}
}
