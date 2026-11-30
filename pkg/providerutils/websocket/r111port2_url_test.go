package websocket

import "testing"

// toWebSocketUrl is `new URL(url)` with `protocol` set to ws:/wss: for http:/
// https:. The expected strings are the WHATWG URL results (parser, then the
// protocol setter: a port equal to the NEW scheme's default is dropped, any
// other port stays), written from the specification, not from Go output.
func TestR111port2ToWebSocketURLWHATWG(t *testing.T) {
	for in, want := range map[string]string{
		"HTTPS://h/":                     "wss://h/",
		"HtTp://H/Path":                  "ws://h/Path",
		"http://u:p@h/":                  "ws://u:p@h/",
		"http://h/a b":                   "ws://h/a%20b",
		"http://h/%7e":                   "ws://h/%7e",
		"http://h?q=a b":                 "ws://h/?q=a%20b",
		"http://h/#frag":                 "ws://h/#frag",
		"http://h:80/":                   "ws://h/",
		"https://h:443/":                 "wss://h/",
		"https://h:80/":                  "wss://h:80/",
		"http://h:443/":                  "ws://h:443/",
		"http://h:8080":                  "ws://h:8080/",
		"ws://h:80/":                     "ws://h/",
		"wss://h:443/":                   "wss://h/",
		"ws://h:443/":                    "ws://h:443/",
		"http://h/a/../b":                "ws://h/b",
		"http://h/..":                    "ws://h/",
		"http://h/./a":                   "ws://h/a",
		"ftp://h/x":                      "ftp://h/x",
		"http://xn--bcher-kva.example/":  "ws://xn--bcher-kva.example/",
		"http://Bücher.example/":         "ws://xn--bcher-kva.example/",
		"http://0x7f.1/":                 "ws://127.0.0.1/",
		"http://[::1]:80/":               "ws://[::1]/",
		"http://[0:0:0:0:0:0:0:1]:8080/": "ws://[::1]:8080/",
		`http:\\h\p`:                     "ws://h/p",
		"http://h/a?x=1&y=2#z":           "ws://h/a?x=1&y=2#z",
		"https://h":                      "wss://h/",
		"  http://h/  ":                  "ws://h/",
	} {
		if got, err := ToWebSocketURL(in); err != nil || got != want {
			t.Errorf("%q: got %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"", "h", "//h", "http://", "http://h:99999/", "http://h:abc/", "http://[::1", "http://a b/"} {
		if got, err := ToWebSocketURL(in); err == nil || err.Error() != "Invalid URL" {
			t.Errorf("%q: got %q, %v; want Invalid URL", in, got, err)
		}
	}
}
