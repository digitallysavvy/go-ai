package tui

import "testing"

// Round 19 ports of TS tui cases that had no Go test of the same assertions.

// TS: packages/tui/src/tui/sanitize-terminal-text.test.ts :: escapeFormatCharacters > escapes bidirectional controls, zero-width characters, and tag characters
func TestTSTUIEscapeFormatCharactersEscapesFormatControls(t *testing.T) {
	got := escapeFormatCharacters("a\u202eb\u2066c\u200bd\u200de\ufefff\U000e0041g")
	want := `a\u{202e}b\u{2066}c\u{200b}d\u{200d}e\u{feff}f\u{e0041}g`
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

// TS: packages/tui/src/tui/sanitize-terminal-text.test.ts :: escapeFormatCharacters > preserves visible characters
func TestTSTUIEscapeFormatCharactersPreservesVisibleCharacters(t *testing.T) {
	visible := "Hello 日本語 😀 e\u0301 ☀\ufe0f"
	if got := escapeFormatCharacters(visible); got != visible {
		t.Fatalf("got %q, want %q", got, visible)
	}
}

func tsTUINoSyncBuffer() (*recordingWriter, *TerminalFrameBuffer) {
	out := &recordingWriter{}
	useSync := false
	return out, NewTerminalFrameBuffer(out, TerminalFrameBufferOptions{UseSynchronizedUpdates: &useSync})
}

// TS: packages/tui/src/tui/terminal-frame-buffer.test.ts :: TerminalFrameBuffer > paints the first frame as a full refresh
func TestTSTUIFrameBufferPaintsFirstFrameAsFullRefresh(t *testing.T) {
	out, buffer := tsTUINoSyncBuffer()
	buffer.Present("one\ntwo")
	if got, want := out.String(), "\x1b[H\x1b[2Jone\ntwo"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

// TS: packages/tui/src/tui/terminal-frame-buffer.test.ts :: TerminalFrameBuffer > updates only changed lines after the first frame
func TestTSTUIFrameBufferUpdatesOnlyChangedLines(t *testing.T) {
	out, buffer := tsTUINoSyncBuffer()
	buffer.Present("one\ntwo\nthree")
	buffer.Present("one\nchanged\nthree")
	if got, want := out.Last(), "\x1b[2;1H\x1b[2Kchanged"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

// TS: packages/tui/src/tui/terminal-frame-buffer.test.ts :: TerminalFrameBuffer > does not write when the frame has not changed
func TestTSTUIFrameBufferDoesNotWriteUnchangedFrame(t *testing.T) {
	out, buffer := tsTUINoSyncBuffer()
	buffer.Present("same")
	buffer.Present("same")
	if len(out.chunks) != 1 || out.chunks[0] != "\x1b[H\x1b[2Jsame" {
		t.Fatalf("chunks = %q, want exactly the first full refresh", out.chunks)
	}
}

// TS: packages/tui/src/tui/terminal-frame-buffer.test.ts :: TerminalFrameBuffer > clears lines left behind by a shorter frame
func TestTSTUIFrameBufferClearsLinesLeftByShorterFrame(t *testing.T) {
	out, buffer := tsTUINoSyncBuffer()
	buffer.Present("one\ntwo\nthree")
	buffer.Present("one")
	if got, want := out.Last(), "\x1b[2;1H\x1b[2K\x1b[3;1H\x1b[2K"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

// TS: packages/tui/src/tui/terminal-frame-buffer.test.ts :: TerminalFrameBuffer > fully repaints after external writes move the cursor
//
// Go idiom: TS detects the write by wrapping output.write; an io.Writer cannot
// be wrapped, so the external write is reported with MarkExternalWrite. The
// TS assertion that the write itself is detected is not made.
// TS: packages/tui/src/tui/terminal-frame-buffer.test.ts :: TerminalFrameBuffer > fully repaints after external writes move the cursor
func TestTSTUIFrameBufferFullyRepaintsAfterExternalWrite(t *testing.T) {
	out, buffer := tsTUINoSyncBuffer()
	buffer.Present("one\ntwo")
	_, _ = out.Write([]byte("external\n"))
	buffer.MarkExternalWrite()
	buffer.Present("one\nchanged")
	if got, want := out.Last(), "\x1b[H\x1b[2Jone\nchanged"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

// TS: packages/tui/src/tui/terminal-frame-buffer.test.ts :: TerminalFrameBuffer > wraps writes in synchronized update markers by default
func TestTSTUIFrameBufferWrapsWritesInSynchronizedUpdateMarkers(t *testing.T) {
	out := &recordingWriter{}
	NewTerminalFrameBuffer(out).Present("frame")
	if got, want := out.String(), "\x1b[?2026h\x1b[H\x1b[2Jframe\x1b[?2026l"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

// TS: packages/tui/src/tui/terminal-frame-buffer.test.ts :: TerminalFrameBuffer > resets the previous frame
func TestTSTUIFrameBufferResetsPreviousFrame(t *testing.T) {
	out, buffer := tsTUINoSyncBuffer()
	buffer.Present("one")
	buffer.Reset()
	buffer.Present("one")
	want := []string{"\x1b[H\x1b[2Jone", "\x1b[H\x1b[2Jone"}
	if len(out.chunks) != 2 || out.chunks[0] != want[0] || out.chunks[1] != want[1] {
		t.Fatalf("chunks = %q, want %q", out.chunks, want)
	}
}
