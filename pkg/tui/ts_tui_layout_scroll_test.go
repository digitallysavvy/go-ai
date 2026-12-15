package tui

import (
	"strings"
	"testing"
)

// Analogs of two layout.test.ts cases on the renderer's sections. TS windows a
// plain-text body (renderScreen, clampScrollOffset(offset, body, bodyHeight,
// width)); Go has no unit over a plain-text body: its body is the lines of the
// renderer's sections, windowed by visibleBodyLines and clamped by
// clampScrollOffset with the same arithmetic (first visible line =
// total - contentHeight - scrollOffset; maximum offset = total -
// contentHeight, never below 0), with contentHeight = height - 5 as in TS
// (height 8 gives 3). The inputs are the same numbers: offset, total number of
// body lines and content height. A section's own top and bottom border count
// as body lines, so the bodies are chosen to have the TS line counts (6 and 5).

func scrollRenderer(rows int, content string) *TerminalRenderer {
	_, r := newTSRenderer("", func(o *TerminalRendererOptions) { o.Columns, o.Rows = 24, rows })
	r.sections = []chatSection{{kind: sectionAssistant, title: "Chat", content: content}}
	return r
}

// TS: packages/tui/src/tui/layout.test.ts :: renderScreen > scrolls up through older body lines
// Analog: TS body one..six (6 lines), height 8 (3 visible), scrollOffset 2
// shows lines 1..3 (two, three, four). Here the body is a section of 6 lines
// (border, two, three, four, five, border), height 8, scrollOffset 2: the
// window is the same lines 1..3 (two, three, four). TS "not six" (a line
// outside the window) is: the border lines and "five" are not shown.
func TestTSLayoutScrollsUpThroughOlderBodyLines(t *testing.T) {
	r := scrollRenderer(8, "two\nthree\nfour\nfive")
	if got := r.bodyLineCount(); got != 6 {
		t.Fatalf("body lines = %d, want 6 (the TS body has 6)", got)
	}
	if got := r.bodyContentHeight(); got != 3 {
		t.Fatalf("content height = %d, want 3 for height 8", got)
	}
	r.scrollOffset = 2
	window := stripANSI(strings.Join(r.visibleBodyLines(), "\n"))
	lines := strings.Split(window, "\n")
	if len(lines) != 3 {
		t.Fatalf("window = %q, want 3 lines", lines)
	}
	for i, want := range []string{"two", "three", "four"} {
		if !strings.Contains(lines[i], want) {
			t.Errorf("window line %d = %q, want it to contain %q", i, lines[i], want)
		}
	}
	for _, outside := range []string{"five", "╭", "╰"} {
		if strings.Contains(window, outside) {
			t.Errorf("window shows %q, which is outside lines 1..3:\n%s", outside, window)
		}
	}
	// and the bottom of the body at offset 0, for contrast with the TS default
	r.scrollOffset = 0
	if bottom := stripANSI(strings.Join(r.visibleBodyLines(), "\n")); !strings.Contains(bottom, "five") || strings.Contains(bottom, "two") {
		t.Errorf("window at offset 0 = %q, want the last 3 lines (four, five, border)", bottom)
	}
}

// TS: packages/tui/src/tui/layout.test.ts :: clampScrollOffset > keeps scroll offset in range
// Analog: TS clampScrollOffset(99, 5 lines, bodyHeight 5, width 24) = 2 and
// clampScrollOffset(-1, 2 lines, ...) = 0. Here: a body of 5 lines (a section
// of border + 3 + border) and height 8 (3 visible): 99 clamps to 2; -1 to 0.
// The TS second call has a 2-line body (no scroll range) and expects 0 for the
// negative offset; here the lower bound is -1 on the 5-line body (range 0..2).
func TestTSLayoutClampScrollOffsetKeepsOffsetInRange(t *testing.T) {
	r := scrollRenderer(8, "one\ntwo\nthree")
	if got := r.bodyLineCount(); got != 5 {
		t.Fatalf("body lines = %d, want 5", got)
	}
	for _, c := range []struct{ in, want int }{{99, 2}, {-1, 0}, {0, 0}, {2, 2}, {3, 2}} {
		if got := r.clampScrollOffset(c.in); got != c.want {
			t.Errorf("clampScrollOffset(%d) = %d, want %d", c.in, got, c.want)
		}
	}
	// a body that fits has no scroll range at all (the TS 2-line body): 0
	short := scrollRenderer(8, "one")
	if got := short.bodyLineCount(); got != 3 {
		t.Fatalf("short body lines = %d, want 3", got)
	}
	if got := short.clampScrollOffset(-1); got != 0 {
		t.Errorf("clampScrollOffset(-1) on a body that fits = %d, want 0", got)
	}
	if got := short.clampScrollOffset(99); got != 0 {
		t.Errorf("clampScrollOffset(99) on a body that fits = %d, want 0", got)
	}
}
