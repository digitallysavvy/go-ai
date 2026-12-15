package tui

import (
	"reflect"
	"strings"
	"testing"
)

// Ports of packages/tui/src/tui/layout.test.ts.
//
// Go idiom: TS layout.ts has wrapText, renderScreen and renderScreenLines;
// Go has wrapVisibleLine (one line) and renderScreenViewport (the boxed
// frame), and the body wrap + windowing lives in TerminalRenderer. The two
// helpers below only do what TS wrapText/renderScreen do around those
// product functions: split on "\n" and wrap each line (the markdown step is
// the product RenderMarkdown).

func tsWrapText(input string, width int) []string {
	if width <= 0 {
		return []string{""}
	}
	var out []string
	for _, raw := range strings.Split(input, "\n") {
		out = append(out, wrapVisibleLine(raw, width)...)
	}
	return out
}

type tsScreen struct {
	width, height int
	title         string
	rightTitle    string
	body          string
	bodyLines     []string
	input         string
	inputActive   bool
	cursorHidden  bool
}

// render is renderScreen (body) / renderScreenLines (bodyLines) for
// scrollOffset 0.
func (s tsScreen) render() string {
	width := maxInt(20, s.width)
	lines := s.bodyLines
	if lines == nil {
		lines = tsWrapText(RenderMarkdown(s.body), width-4)
	}
	height := maxInt(8, s.height)
	if contentHeight := height - 5; len(lines) > contentHeight {
		lines = lines[len(lines)-contentHeight:]
	}
	return renderScreenViewport(screenViewportState{
		width: s.width, height: s.height, title: s.title, rightTitle: s.rightTitle,
		visibleBodyLines: lines, input: s.input, inputActive: s.inputActive, cursorVisible: !s.cursorHidden,
	})
}

func TestTSLayoutWrapText(t *testing.T) {
	// TS: packages/tui/src/tui/layout.test.ts :: wrapText > wraps text at word boundaries
	t.Run("wraps text at word boundaries", func(t *testing.T) {
		if got := tsWrapText("hello from the terminal", 10); !reflect.DeepEqual(got, []string{"hello from", "the", "terminal"}) {
			t.Fatalf("got %#v", got)
		}
	})
	// TS: packages/tui/src/tui/layout.test.ts :: wrapText > wraps wide unicode by terminal cell width
	t.Run("wraps wide unicode by terminal cell width", func(t *testing.T) {
		if got := tsWrapText("hello 世界", 8); !reflect.DeepEqual(got, []string{"hello", "世界"}) {
			t.Fatalf("got %#v", got)
		}
	})
	// TS: packages/tui/src/tui/layout.test.ts :: wrapText > does not count combining marks as extra terminal cells
	t.Run("does not count combining marks as extra terminal cells", func(t *testing.T) {
		if got := visibleLength("e\u0301"); got != 1 {
			t.Fatalf("visibleLength = %d", got)
		}
		if got := tsWrapText("e\u0301clair", 6); !reflect.DeepEqual(got, []string{"e\u0301clair"}) {
			t.Fatalf("got %#v", got)
		}
	})
	// TS: packages/tui/src/tui/layout.test.ts :: wrapText > preserves blank markdown lines
	t.Run("preserves blank markdown lines", func(t *testing.T) {
		if got := tsWrapText("one\n\nthree", 20); !reflect.DeepEqual(got, []string{"one", "", "three"}) {
			t.Fatalf("got %#v", got)
		}
	})
	// TS: packages/tui/src/tui/layout.test.ts :: wrapText > wraps ANSI colored text by visible width
	t.Run("wraps ANSI colored text by visible width", func(t *testing.T) {
		var got []string
		for _, l := range tsWrapText("\x1b[92mhello from the terminal\x1b[0m", 10) {
			got = append(got, stripANSI(l))
		}
		if !reflect.DeepEqual(got, []string{"hello from", "the", "terminal"}) {
			t.Fatalf("got %#v", got)
		}
	})
}

func tsContains(t *testing.T, output string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(output, want) {
			t.Errorf("output lacks %q:\n%s", want, output)
		}
	}
}

func tsEveryLineWidth(t *testing.T, output string, width int) {
	t.Helper()
	for _, line := range strings.Split(output, "\n") {
		if got := visibleLength(line); got != width {
			t.Errorf("line %q has width %d, want %d", line, got, width)
		}
	}
}

func TestTSLayoutRenderScreen(t *testing.T) {
	// TS: packages/tui/src/tui/layout.test.ts :: renderScreen > renders boxed body and pinned input
	t.Run("renders boxed body and pinned input", func(t *testing.T) {
		out := tsScreen{width: 30, height: 8, title: "Chat", body: "# Hello\nStreaming **markdown**", input: "question", inputActive: true}.render()
		tsContains(t, out, "┌ Chat ──────────────────────┐", "│ █ Hello                    │", "┌ Input ─────────────────────┐", "│ > question█                │")
	})
	// TS: packages/tui/src/tui/layout.test.ts :: renderScreen > renders a right-aligned outer frame title
	t.Run("renders a right-aligned outer frame title", func(t *testing.T) {
		out := tsScreen{width: 30, height: 8, title: "Chat", rightTitle: "13 tokens", body: "Hello"}.render()
		tsContains(t, out, "┌ Chat ─────────── 13 tokens ┐")
	})
	// TS: packages/tui/src/tui/layout.test.ts :: renderScreen > renders no outer frame title when title is empty
	t.Run("renders no outer frame title when title is empty", func(t *testing.T) {
		out := tsScreen{width: 30, height: 8, title: "", body: "Hello"}.render()
		tsContains(t, out, "┌────────────────────────────┐")
	})
	// TS: packages/tui/src/tui/layout.test.ts :: renderScreen > renders a blank cursor during the hidden blink phase
	t.Run("renders a blank cursor during the hidden blink phase", func(t *testing.T) {
		out := tsScreen{width: 30, height: 8, title: "Chat", body: "Hello", input: "question", inputActive: true, cursorHidden: true}.render()
		tsContains(t, out, "│ > question                 │")
	})
	// TS: packages/tui/src/tui/layout.test.ts :: renderScreen > renders precomputed body lines without reprocessing markdown
	t.Run("renders precomputed body lines without reprocessing markdown", func(t *testing.T) {
		out := tsScreen{width: 30, height: 8, title: "Chat", bodyLines: []string{"# kept literal", "already wrapped"}}.render()
		tsContains(t, out, "│ # kept literal             │", "│ already wrapped            │")
	})
	// TS: packages/tui/src/tui/layout.test.ts :: renderScreen > pads ANSI colored body lines by visible width
	t.Run("pads ANSI colored body lines by visible width", func(t *testing.T) {
		out := tsScreen{width: 24, height: 8, title: "Chat", bodyLines: []string{"\x1b[92mgreen\x1b[0m"}}.render()
		var green string
		for _, l := range strings.Split(out, "\n") {
			if strings.Contains(l, "green") {
				green = l
				break
			}
		}
		if green == "" || visibleLength(green) != 24 {
			t.Fatalf("green line %q width %d", green, visibleLength(green))
		}
	})
	// TS: packages/tui/src/tui/layout.test.ts :: renderScreen > preserves trailing ANSI resets when colored content exactly fills a line
	t.Run("preserves trailing ANSI resets when colored content exactly fills a line", func(t *testing.T) {
		g := strings.Repeat("g", 20)
		out := tsScreen{width: 24, height: 8, title: "Chat", bodyLines: []string{"\x1b[92m" + g + "\x1b[0m"}}.render()
		var line string
		for _, l := range strings.Split(out, "\n") {
			if strings.Contains(l, g) {
				line = l
				break
			}
		}
		if want := "│ \x1b[92m" + g + "\x1b[0m │"; line != want {
			t.Fatalf("line = %q, want %q", line, want)
		}
	})
	// TS: packages/tui/src/tui/layout.test.ts :: renderScreen > keeps wide unicode body lines within the screen width
	t.Run("keeps wide unicode body lines within the screen width", func(t *testing.T) {
		out := tsScreen{width: 20, height: 8, title: "Chat", body: strings.Repeat("世界", 10)}.render()
		tsEveryLineWidth(t, out, 20)
	})
	// TS: packages/tui/src/tui/layout.test.ts :: renderScreen > renders markdown tables without raw pipe borders inside the body box
	t.Run("renders markdown tables without raw pipe borders inside the body box", func(t *testing.T) {
		out := tsScreen{width: 72, height: 10, title: "Chat", body: "| Feature | Detail |\n" +
			"| :--- | :--- |\n" +
			"| Language | German (Swiss German dialect) |\n" +
			"| Transport | World-class public transit (trams, trains, and buses) |"}.render()
		tsContains(t, stripANSI(out), "│ Feature    Detail")
		tsContains(t, out,
			"│ ─────────  ─────────────────────────────────────────────────────",
			"│ Language   German (Swiss German dialect)")
		if strings.Contains(out, "| Feature | Detail |") {
			t.Errorf("raw pipe border kept:\n%s", out)
		}
		tsEveryLineWidth(t, out, 72)
	})
}
