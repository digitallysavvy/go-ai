package tsrec

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Derived-path evaluation. Some assertions are not on the unit's result but
// on a value read from it (`result.error.name`, `messages[0].parts[0]`). The
// recorder keeps the source text of the received expression. The engine
// evaluates such a text only when it is a plain access path (an identifier,
// then `.name`, `?.name`, `[index]`, `["key"]`, `.length`), and only when
// applying that path to the RECORDED TS result gives exactly the recorded TS
// received value. The same path is then read from the Go outcome and the
// assertion is checked on that. The engine never computes an expected value;
// any text that is not a path (a call, an operator, a variable that is not the
// result) or whose path does not reproduce the received value leaves the
// record partial.

type pathSeg struct {
	key      string // property name, or the index as text when idx >= 0
	idx      int    // -1 for a property
	optional bool   // reached through ?.
}

var (
	rootRe   = regexp.MustCompile(`^[A-Za-z_$][A-Za-z0-9_$]*`)
	dotRe    = regexp.MustCompile(`^(\?)?\.([A-Za-z_$][A-Za-z0-9_$]*)`)
	idxRe    = regexp.MustCompile(`^(\?\.)?\[([0-9]+)\]`)
	strIdxRe = regexp.MustCompile(`^(\?\.)?\[(?:"([^"\\]*)"|'([^'\\]*)')\]`)
)

// parsePath splits an access-path source text into its segments (without the
// root identifier). ok is false when the text is anything but a path.
func parsePath(src string) ([]pathSeg, bool) {
	src = strings.TrimSpace(src)
	loc := rootRe.FindStringIndex(src)
	if loc == nil {
		return nil, false
	}
	rest := src[loc[1]:]
	var segs []pathSeg
	for rest != "" {
		if m := dotRe.FindStringSubmatch(rest); m != nil {
			segs = append(segs, pathSeg{key: m[2], idx: -1, optional: m[1] != ""})
			rest = rest[len(m[0]):]
		} else if m := idxRe.FindStringSubmatch(rest); m != nil {
			n, err := strconv.Atoi(m[2])
			if err != nil {
				return nil, false
			}
			segs = append(segs, pathSeg{key: m[2], idx: n, optional: m[1] != ""})
			rest = rest[len(m[0]):]
		} else if m := strIdxRe.FindStringSubmatch(rest); m != nil {
			k := m[2]
			if k == "" {
				k = m[3]
			}
			segs = append(segs, pathSeg{key: k, idx: -1, optional: m[1] != ""})
			rest = rest[len(m[0]):]
		} else {
			return nil, false
		}
	}
	return segs, true
}

// evalPath reads the path from a decoded value. ok is false when JS would
// throw (a property of undefined or null without `?.`).
func evalPath(v interface{}, segs []pathSeg) (interface{}, bool) {
	for _, s := range segs {
		switch x := v.(type) {
		case Undefined:
			if !s.optional {
				return nil, false
			}
			return Undefined{}, true
		case nil:
			if !s.optional {
				return nil, false
			}
			return Undefined{}, true
		case *ErrVal:
			m := errAsMap(x)
			n, ok := m[s.key]
			if !ok {
				n = Undefined{}
			}
			v = n
		case map[string]interface{}:
			n, ok := x[s.key]
			if !ok {
				n = Undefined{}
			}
			v = n
		case []interface{}:
			switch {
			case s.idx >= 0:
				if s.idx < len(x) {
					v = x[s.idx]
				} else {
					v = Undefined{}
				}
			case s.key == "length":
				v = float64(len(x))
			default:
				return nil, false
			}
		case string:
			if s.idx < 0 && s.key == "length" {
				v = float64(len([]rune(x)))
				break
			}
			return nil, false
		default:
			return nil, false
		}
	}
	return v, true
}

// derivedPath reports whether the source text of an assertion's received
// expression is an access path that reproduces the recorded received value
// from the recorded result.
func derivedPath(src string, result, received interface{}) ([]pathSeg, bool) {
	segs, ok := parsePath(src)
	if !ok || len(segs) == 0 {
		return nil, false
	}
	got, ok := evalPath(result, segs)
	if !ok {
		return nil, false
	}
	if eq, err := equals(received, got, eqMode{strict: true}); err != nil || !eq {
		return nil, false
	}
	return segs, true
}

func pathText(segs []pathSeg) string {
	var b strings.Builder
	for _, s := range segs {
		if s.idx >= 0 {
			fmt.Fprintf(&b, "[%d]", s.idx)
		} else {
			b.WriteString("." + s.key)
		}
	}
	return b.String()
}
