package tui

import "testing"

func TestTSPortCodexTailMarkdown(t *testing.T) {
	cases := []struct{ name, input, want string }{
		// TS: packages/tui/src/tui/markdown.test.ts :: renderMarkdown > escapes untrusted controls before adding Markdown styles
		{"escapes_controls", "**safe** \x1b[8mhidden\x1b[0m", "\x1b[1msafe\x1b[22m \\u001b[8mhidden\\u001b[0m"},
		// TS: packages/tui/src/tui/markdown.test.ts :: renderMarkdown > renders common markdown blocks as terminal text
		{"common_blocks", "# Title\n## Section\n### Detail\n- item\n* other\n+ extra\n> quote", "█ Title\n■ Section\n▶ Detail\n• item\n• other\n• extra\n│ quote"},
		// TS: packages/tui/src/tui/markdown.test.ts :: renderMarkdown > renders inline markdown styles as ANSI text
		{"inline_styles", "Use **bold**, *italic*, and `code`.", "Use \x1b[1mbold\x1b[22m, \x1b[3mitalic\x1b[23m, and code."},
		// TS: packages/tui/src/tui/markdown.test.ts :: renderMarkdown > supports underscore bold and italic markers
		{"underscore_markers", "Use __bold__ and _italic_.", "Use \x1b[1mbold\x1b[22m and \x1b[3mitalic\x1b[23m."},
		// TS: packages/tui/src/tui/markdown.test.ts :: renderMarkdown > does not treat unordered list markers on separate lines as italic text
		{"separate_list_markers", "* first\n* second", "• first\n• second"},
		// TS: packages/tui/src/tui/markdown.test.ts :: renderMarkdown > supports right and center aligned markdown table columns
		{"right_and_center_alignment", "| Name | Count | Status |\n| :--- | ---: | :---: |\n| A | 2 | ok |",
			"\x1b[1mName\x1b[22m  \x1b[1mCount\x1b[22m  \x1b[1mStatus\x1b[22m\n" +
				"────  ─────  ──────\n" +
				"A         2    ok  "},
		// TS: packages/tui/src/tui/markdown.test.ts :: renderMarkdown > supports escaped pipes in markdown table cells
		{"escaped_table_pipes", "| Expression | Meaning |\n| --- | --- |\n| a \\| b | either |",
			"\x1b[1mExpression\x1b[22m  \x1b[1mMeaning\x1b[22m\n" +
				"──────────  ───────\n" +
				"a | b       either "},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := RenderMarkdown(tc.input); got != tc.want {
				t.Fatalf("RenderMarkdown(%q) = %q, want %q", tc.input, got, tc.want)
			}
		})
	}

	// TS: packages/tui/src/tui/markdown.test.ts :: renderMarkdown > renders a streamed unordered list marker as a bullet once the marker is complete
	t.Run("streamed_list_marker", func(t *testing.T) {
		for _, tc := range []struct{ input, want string }{{"*", "*"}, {"* ", "•"}, {"* item", "• item"}} {
			if got := RenderMarkdown(tc.input); got != tc.want {
				t.Errorf("RenderMarkdown(%q) = %q, want %q", tc.input, got, tc.want)
			}
		}
	})
}
