//go:build ignore

// Run with: go test docs/scripts/mdx-safety.go docs/scripts/mdx_safety_test.go
package main

import (
	"strings"
	"testing"
)

func TestCheckMDX(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want []string // substrings of the hit messages, in line order; nil = clean
	}{
		// The four reported build errors, reduced.
		{"expression in prose", "Pass them as { type: \"url\", url } instead.\n", []string{"unescaped {", "unescaped }"}},
		{"unclosed issues", "message: <issues> before sending\n", []string{"not in the allow-list"}},
		{"unclosed id", "task <id> was not found\n", []string{"not in the allow-list"}},
		{"unclosed body", "reads `seq` from <status> and <body>\n", []string{"<status>", "<body>"}},
		// Rule (a): tags.
		{"unclosed allowed tag", "<details>\n\ntext\n", []string{"never closed"}},
		{"balanced allowed tags", "<details>\n<summary>x</summary>\n\ntext\n\n</details>\n", nil},
		{"self-closing", "line<br />next\n", nil},
		{"void without slash", "line<br>next\n", []string{"never closed"}},
		{"mismatched close", "<details>\n\n</summary>\n", []string{"never closed", "no matching"}},
		{"unterminated tag", "a <id and more text\n", []string{"never terminated"}},
		{"html comment", "<!-- hidden -->\n", []string{"HTML comment"}},
		{"autolink", "see <https://example.com>\n", []string{"not in the allow-list"}},
		{"spaced less-than", "a < b and c <\nd\n", nil},
		{"less-or-equal", "| a | x <= y |\n", []string{"`<=`"}},
		{"arrow", "x <- y\n", []string{"`<-`"}},
		{"digit", "<3 items\n", []string{"`<3`"}},
		{"tight less-than", "3<4\n", []string{"`<4`"}},
		{"double lt", "a << b\n", []string{"`<<`"}},
		{"quote and dollar", "<\"x\" <$ <.\n", []string{"`<\"`", "`<$`", "`<.`"}},
		{"reported quick-scan line", "| a | x <= 10 | b |\n", []string{"not valid MDX"}},
		{"lt in code", "`a <= b` and ``x <- y``\n", nil},
		{"escaped lt", "use \\<id> here\n", nil},
		{"entity", "use &lt;id&gt; here\n", nil},
		{"registered component", "<Note>\n  text\n</Note>\n", nil},
		{"attribute with brace and quote", "<a href=\"x>y\" data={1}>t</a>\n", nil},
		// Rule (b): braces.
		{"lone close brace", "a } b\n", []string{"unescaped }"}},
		{"escaped braces", "\\{x\\}\n", nil},
		{"mdx comment", "{/* note */}\n", nil},
		{"heading id", "## Title {#anchor}\n", nil},
		{"heading with braces", "### Becomes {} {#anchor}\n", []string{"unescaped {", "unescaped }"}},
		{"table cell", "| a | interface{} |\n", []string{"unescaped {", "unescaped }"}},
		{"table cell in code", "| a | `interface{}` |\n", nil},
		// Code handling.
		{"inline code", "use `<id>` and `{x}`\n", nil},
		{"double backtick span", "use ``a ` <id> {`` ok\n", nil},
		{"span across lines", "use `<id>\nand {x}` ok\n", nil},
		{"unmatched backtick is literal", "a ` <id> b\n", []string{"not in the allow-list"}},
		{"backtick fence", "```go\nx := map[string]any{}\n<id>\n```\n", nil},
		{"tilde fence", "~~~\n{ <id>\n~~~\n", nil},
		{"longer fence holds shorter", "````md\n```\n{\n```\n````\n", nil},
		{"indented fence in list", "- item\n\n  ```go\n  {<id>\n  ```\n\n  after {x}\n", []string{"unescaped {", "unescaped }"}},
		{"fence in blockquote", "> ```\n> {\n> ```\n", nil},
		// File structure.
		{"front matter", "---\ntitle: a {b} <c>\n---\n\ntext\n", nil},
		{"import export", "import X from './x';\nexport const a = {b: 1};\n\ntext\n", nil},
		{"import-like later in paragraph", "text\nimport {x}\n", []string{"unescaped {", "unescaped }"}},
		{"line numbers", "a\n\nb { c\n", []string{"unescaped {"}},
	}
	for _, c := range cases {
		hits := CheckMDX(c.src, allowedTags, nil)
		if len(hits) != len(c.want) {
			t.Errorf("%s: got %d hits %v, want %d %v", c.name, len(hits), hits, len(c.want), c.want)
			continue
		}
		for i, w := range c.want {
			if !strings.Contains(hits[i].Msg, w) {
				t.Errorf("%s: hit %d = %q, want it to contain %q", c.name, i, hits[i].Msg, w)
			}
		}
	}
}

func TestCheckMDXLineNumbers(t *testing.T) {
	hits := CheckMDX("---\na: b\n---\n\ntext\n\nbad { here\n", allowedTags, nil)
	if len(hits) != 1 || hits[0].Line != 7 {
		t.Fatalf("hits = %v, want one hit on line 7", hits)
	}
}
