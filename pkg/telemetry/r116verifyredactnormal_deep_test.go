package telemetry

import (
	"encoding/base64"
	"testing"
)

func TestR116verifyredactnormalDeepWraps(t *testing.T) {
	body := r116vrnTemplates()["mcp"]
	b64 := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	wraps := map[string]func(string) string{"str": r116vrnStrWrap, "b64": b64, "sse": func(s string) string { return r116vrnSSE(s, "\n", ": ", false) }}
	names := []string{"str", "b64", "sse"}
	// all sequences of wraps up to length 6 over {str,b64,sse}
	var seqs [][]string
	var gen func(cur []string)
	gen = func(cur []string) {
		if len(cur) > 0 {
			seqs = append(seqs, append([]string(nil), cur...))
		}
		if len(cur) == 6 {
			return
		}
		for _, n := range names {
			gen(append(cur, n))
		}
	}
	gen(nil)
	bad := 0
	for _, sq := range seqs {
		// an SSE data payload that is bare base64 is not JSON: outside the grammar
		skip := false
		for i := 1; i < len(sq); i++ {
			skip = skip || sq[i] == "sse" && sq[i-1] == "b64"
		}
		if skip {
			continue
		}
		s := body
		for _, n := range sq {
			s = wraps[n](s)
		}
		for _, gw := range []string{"string", "bytes", "list-str", "list-bytes", "named", "raw-str"} {
			var v interface{}
			switch gw {
			case "string":
				v = s
			case "bytes":
				v = []byte(s)
			case "list-str":
				v = []interface{}{s}
			case "list-bytes":
				v = []interface{}{[]byte(s)}
			case "named":
				v = r116vrnNamedStr(s)
			case "raw-str":
				v = []interface{}{r116vrnStrWrap(s)}
			}
			out, _ := redactBody(v)
			if r116vrnLeaks(out) {
				bad++
				if bad < 100000 {
					t.Logf("leak seq=%v go=%s", sq, gw)
				}
			}
		}
	}
	if bad > 0 {
		t.Errorf("%d leaks over %d sequences", bad, len(seqs))
	}
}
