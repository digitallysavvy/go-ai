// Package jsontag reads the member name out of a `json` struct tag the way the
// running Go release's encoding/json does.
//
// Up to Go 1.26 the name is the text before the first comma, and a name with a
// character outside letters, digits and the punctuation of isValidTag is
// dropped (the Go field name is used). Go 1.27 implements encoding/json on top
// of encoding/json/v2, which takes the name up to the first comma, backslash
// or quote (so `a"b` names the member "a", and "n " is a name), and keeps
// no name when what follows it is malformed. Code that predicts which members
// encoding/json writes (a redaction walk, a cycle walk, a schema generator)
// needs the rule of the encoder that will write them: Name picks it by build,
// NameV1 and NameV2 expose both rules.
package jsontag

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// NameV1 is the member name of tag under encoding/json up to Go 1.26: "" when
// the tag names nothing usable (the Go field name is used then).
func NameV1(tag string) string {
	name, _, _ := strings.Cut(tag, ",")
	if !validV1(name) {
		return ""
	}
	return name
}

func validV1(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		switch {
		case strings.ContainsRune("!#$%&()*+-./:;<=>?@[]^_{|}~ ", c):
		case !unicode.IsLetter(c) && !unicode.IsDigit(c):
			return false
		}
	}
	return true
}

// NameV2 is the member name of tag under encoding/json on Go 1.27
// (encoding/json/v2 in its v1-compatible mode): "" when the tag names nothing
// usable.
func NameV2(tag string) string {
	name, _, _ := splitV2(tag)
	return name
}

// splitV2 reads the name off the front of tag and returns it with the rest of
// the tag (the options, from their comma); named is false when the tag names
// nothing usable.
func splitV2(tag string) (name, rest string, named bool) {
	if tag == "" || tag[0] == ',' {
		return "", tag, false
	}
	// A name runs up to a comma, backslash, quote or backquote.
	n := len(tag) - len(strings.TrimLeftFunc(tag, func(r rune) bool {
		return !strings.ContainsRune(",\\'\"`", r)
	}))
	name = tag[:n]
	if !strings.HasPrefix(tag[n:], ",") && len(name) != len(tag) {
		// Something other than a comma follows the name: it is a Go
		// identifier prefix (the rest of the tag is malformed), or the tag is
		// malformed from its first character and names nothing.
		r, _ := utf8.DecodeRuneInString(tag)
		if r != '_' && !unicode.IsLetter(r) {
			_, k := consumeV2(tag)
			return "", tag[k:], false
		}
		n = len(tag) - len(strings.TrimLeftFunc(tag, isIdentRune))
		name = tag[:n]
	}
	if !utf8.ValidString(name) {
		name = string([]rune(name)) // invalid UTF-8 becomes U+FFFD
	}
	return name, tag[n:], true
}

func isIdentRune(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsNumber(r) }

// consumeV2 reads one option off the front of in: a Go identifier, or, for
// anything else, the text up to the next comma (a malformed option, which
// matches no option name). It returns the option and the bytes it took.
func consumeV2(in string) (opt string, n int) {
	r, _ := utf8.DecodeRuneInString(in)
	if r == '_' || unicode.IsLetter(r) {
		n = len(in) - len(strings.TrimLeftFunc(in, isIdentRune))
		return in[:n], n
	}
	i := strings.IndexByte(in, ',')
	if i < 0 {
		i = len(in)
	}
	return "", i
}

// HasOptionV1 reports whether the tag lists the option want, under
// encoding/json up to Go 1.26: the comma-separated words after the name.
func HasOptionV1(tag, want string) bool {
	_, opts, _ := strings.Cut(tag, ",")
	for opts != "" {
		var o string
		o, opts, _ = strings.Cut(opts, ",")
		if o == want {
			return true
		}
	}
	return false
}

// HasOptionV2 reports whether the tag lists the option want, under
// encoding/json on Go 1.27: each option is a Go identifier (so `string<`
// is the option string followed by a malformed one), and the values of the
// case: and format: options are skipped.
func HasOptionV2(tag, want string) bool {
	_, tag, _ = splitV2(tag)
	for len(tag) > 0 {
		if tag[0] == ',' {
			tag = tag[1:]
			if len(tag) == 0 {
				break
			}
		}
		opt, n := consumeV2(tag)
		tag = tag[n:]
		switch opt {
		case "case", "format":
			if !strings.HasPrefix(tag, ":") {
				break
			}
			tag = tag[1:]
			if opt == "case" {
				if _, n := consumeV2(tag); n > 0 {
					tag = tag[n:]
				}
			} else if v, n := consumeFormatV2(tag); v {
				tag = tag[n:]
			}
		case want:
			return true
		}
	}
	return false
}

// consumeFormatV2 reads the value of a format: option: a Go identifier, or a
// single-quoted string.
func consumeFormatV2(in string) (ok bool, n int) {
	if strings.HasPrefix(in, "'") {
		for i := 1; i < len(in); i++ {
			switch in[i] {
			case '\\':
				i++
			case '\'':
				return true, i + 1
			}
		}
		return false, 0
	}
	if opt, n := consumeV2(in); opt != "" {
		return true, n
	}
	return false, 0
}
