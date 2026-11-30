package deepgram

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// sanitizeWarningText mirrors TS sanitizeWarningText (deepgram-warning-text.ts):
// warnings are written to plain-text logs, so a caller-controlled value
// interpolated into warning text must not be able to add a log line. Every
// control character (Unicode Cc: C0, DEL, C1), U+2028 and U+2029 becomes a
// visible escape: \n, \r, \t, or \u plus four lowercase hex digits. Any other
// text, including bytes that are not valid UTF-8, is returned unchanged (the
// same string when nothing needs escaping).
func sanitizeWarningText(value string) string {
	if !needsWarningEscape(value) {
		return value
	}
	var b strings.Builder
	b.Grow(len(value) + 16)
	for i := 0; i < len(value); {
		r, size := utf8.DecodeRuneInString(value[i:])
		if r == utf8.RuneError && size == 1 {
			b.WriteByte(value[i])
			i++
			continue
		}
		i += size
		if !isUnsafeWarningRune(r) {
			b.WriteRune(r)
			continue
		}
		switch r {
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			const hex = "0123456789abcdef"
			b.WriteString(`\u`)
			b.WriteByte(hex[(r>>12)&0xf])
			b.WriteByte(hex[(r>>8)&0xf])
			b.WriteByte(hex[(r>>4)&0xf])
			b.WriteByte(hex[r&0xf])
		}
	}
	return b.String()
}

func isUnsafeWarningRune(r rune) bool {
	return r == ' ' || r == ' ' || unicode.Is(unicode.Cc, r)
}

func needsWarningEscape(value string) bool {
	for i := 0; i < len(value); {
		r, size := utf8.DecodeRuneInString(value[i:])
		if !(r == utf8.RuneError && size == 1) && isUnsafeWarningRune(r) {
			return true
		}
		i += size
	}
	return false
}
