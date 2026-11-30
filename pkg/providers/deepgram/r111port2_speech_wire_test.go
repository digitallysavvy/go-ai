package deepgram

import (
	"math"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// The speech stream's dial query and client messages in every option
// combination, against values worked out from the TS source
// (deepgram-speech-stream.ts: url.searchParams.set / append in this order,
// String(number), URLSearchParams serialization; JSON.stringify for messages)
// and its tests (deepgram-speech-stream.test.ts 111-175), not from Go output.
func TestR111port2SpeechStreamQueryDifferential(t *testing.T) {
	f := func(v float64) *float64 { return &v }
	tenth, fifth := 0.1, 0.2 // a constant 0.1+0.2 is exactly 0.3 in Go; the float sum is not
	base := "model=flux-haley-en&encoding=linear16&sample_rate=24000"
	cases := []struct {
		name string
		opts provider.SpeechStreamOptions
		dg   map[string]interface{}
		want string
	}{
		{"defaults", provider.SpeechStreamOptions{}, nil, base},
		{"speed 1", provider.SpeechStreamOptions{Speed: f(1)}, nil, base + "&speed=1"},
		{"speed 1.1", provider.SpeechStreamOptions{Speed: f(1.1)}, nil, base + "&speed=1.1"},
		{"speed 0", provider.SpeechStreamOptions{Speed: f(0)}, nil, base + "&speed=0"},
		{"speed -0", provider.SpeechStreamOptions{Speed: f(math.Copysign(0, -1))}, nil, base + "&speed=0"},
		{"speed 0.1+0.2", provider.SpeechStreamOptions{Speed: f(tenth + fifth)}, nil, base + "&speed=0.30000000000000004"},
		{"speed 1e21", provider.SpeechStreamOptions{Speed: f(1e21)}, nil, base + "&speed=1e%2B21"},
		{"speed 1e-7", provider.SpeechStreamOptions{Speed: f(1e-7)}, nil, base + "&speed=1e-7"},
		{"speed 1.5e20", provider.SpeechStreamOptions{Speed: f(1.5e20)}, nil, base + "&speed=150000000000000000000"},
		{"speed 5e-324", provider.SpeechStreamOptions{Speed: f(5e-324)}, nil, base + "&speed=5e-324"},
		{"speed -2.5", provider.SpeechStreamOptions{Speed: f(-2.5)}, nil, base + "&speed=-2.5"},
		{"speed NaN", provider.SpeechStreamOptions{Speed: f(math.NaN())}, nil, base + "&speed=NaN"},
		{"speed Infinity", provider.SpeechStreamOptions{Speed: f(math.Inf(1))}, nil, base + "&speed=Infinity"},
		{"speed -Infinity", provider.SpeechStreamOptions{Speed: f(math.Inf(-1))}, nil, base + "&speed=-Infinity"},
		{"expressivity 2", provider.SpeechStreamOptions{}, map[string]interface{}{"expressivity": 2}, base + "&expressivity=2"},
		{"expressivity -2", provider.SpeechStreamOptions{}, map[string]interface{}{"expressivity": -2}, base + "&expressivity=-2"},
		{"expressivity 0", provider.SpeechStreamOptions{}, map[string]interface{}{"expressivity": 0}, base + "&expressivity=0"},
		{"expressivity 1.0", provider.SpeechStreamOptions{}, map[string]interface{}{"expressivity": 1.0}, base + "&expressivity=1"},
		{"mipOptOut true", provider.SpeechStreamOptions{}, map[string]interface{}{"mipOptOut": true}, base + "&mip_opt_out=true"},
		{"mipOptOut false", provider.SpeechStreamOptions{}, map[string]interface{}{"mipOptOut": false}, base + "&mip_opt_out=false"},
		{"null options", provider.SpeechStreamOptions{}, map[string]interface{}{"expressivity": nil, "mipOptOut": nil, "tag": nil}, base},
		{"tag string", provider.SpeechStreamOptions{}, map[string]interface{}{"tag": "one"}, base + "&tag=one"},
		{"tag empty string", provider.SpeechStreamOptions{}, map[string]interface{}{"tag": ""}, base + "&tag="},
		{"tag list", provider.SpeechStreamOptions{}, map[string]interface{}{"tag": []interface{}{"one", "two"}}, base + "&tag=one&tag=two"},
		{"tag typed list", provider.SpeechStreamOptions{}, map[string]interface{}{"tag": []string{"one", "two"}}, base + "&tag=one&tag=two"},
		{"tag empty list", provider.SpeechStreamOptions{}, map[string]interface{}{"tag": []interface{}{}}, base},
		{"tag specials", provider.SpeechStreamOptions{}, map[string]interface{}{"tag": "a b&c=d/é~!'()*+%#"}, base + "&tag=a+b%26c%3Dd%2F%C3%A9%7E%21%27%28%29*%2B%25%23"},
		{"all", provider.SpeechStreamOptions{Speed: f(0.5)}, map[string]interface{}{"expressivity": 1, "mipOptOut": true, "tag": []interface{}{"x", "y"}}, base + "&speed=0.5&expressivity=1&mip_opt_out=true&tag=x&tag=y"},
		{"pcm 8000", provider.SpeechStreamOptions{OutputFormat: &provider.AudioFormat{Type: "audio/pcm", Rate: r110s3Rate(8000)}}, nil, "model=flux-haley-en&encoding=linear16&sample_rate=8000"},
		{"pcm 16000", provider.SpeechStreamOptions{OutputFormat: &provider.AudioFormat{Type: "audio/pcm", Rate: r110s3Rate(16000)}}, nil, "model=flux-haley-en&encoding=linear16&sample_rate=16000"},
		{"pcm 32000", provider.SpeechStreamOptions{OutputFormat: &provider.AudioFormat{Type: "audio/pcm", Rate: r110s3Rate(32000)}}, nil, "model=flux-haley-en&encoding=linear16&sample_rate=32000"},
		{"pcm 44100", provider.SpeechStreamOptions{OutputFormat: &provider.AudioFormat{Type: "audio/pcm", Rate: r110s3Rate(44100)}}, nil, "model=flux-haley-en&encoding=linear16&sample_rate=44100"},
		{"pcm 48000", provider.SpeechStreamOptions{OutputFormat: &provider.AudioFormat{Type: "audio/pcm", Rate: r110s3Rate(48000)}}, nil, "model=flux-haley-en&encoding=linear16&sample_rate=48000"},
		{"pcmu default", provider.SpeechStreamOptions{OutputFormat: &provider.AudioFormat{Type: "audio/pcmu"}}, nil, "model=flux-haley-en&encoding=mulaw&sample_rate=8000"},
		{"pcmu 16000", provider.SpeechStreamOptions{OutputFormat: &provider.AudioFormat{Type: "audio/pcmu", Rate: r110s3Rate(16000)}}, nil, "model=flux-haley-en&encoding=mulaw&sample_rate=16000"},
		{"pcma default", provider.SpeechStreamOptions{OutputFormat: &provider.AudioFormat{Type: "audio/pcma"}}, nil, "model=flux-haley-en&encoding=alaw&sample_rate=8000"},
		{"pcma 16000", provider.SpeechStreamOptions{OutputFormat: &provider.AudioFormat{Type: "audio/pcma", Rate: r110s3Rate(16000)}}, nil, "model=flux-haley-en&encoding=alaw&sample_rate=16000"},
		{"rate only", provider.SpeechStreamOptions{OutputFormat: &provider.AudioFormat{Type: "audio/pcm", Rate: r110s3Rate(16000)}, Speed: f(2)}, map[string]interface{}{"expressivity": 1}, "model=flux-haley-en&encoding=linear16&sample_rate=16000&speed=2&expressivity=1"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := r110s3NewServer(t)
			opts := tc.opts
			opts.Text, opts.Voice = r110s3Parts("Hello"), "haley"
			if tc.dg != nil {
				opts.ProviderOptions = map[string]interface{}{"deepgram": tc.dg}
			}
			res, c := r110s3Open(t, srv, r110s3Model(srv, "flux", Config{}), &opts)
			if c.req.URL.Path != "/v2/speak" || c.req.URL.RawQuery != tc.want {
				t.Fatalf("got %s?%s\nwant /v2/speak?%s", c.req.URL.Path, c.req.URL.RawQuery, tc.want)
			}
			if body, _ := res.RequestBody.(string); !strings.HasSuffix(body, "/v2/speak?"+tc.want) {
				t.Fatalf("request body %s", body)
			}
		})
	}
}

// The outputFormat values the socket cannot emit are refused with the TS
// message and no dial.
func TestR111port2SpeechStreamRefusesOtherFormats(t *testing.T) {
	want := "Deepgram streaming speech emits raw audio only: audio/pcm (16-bit little-endian at 8000, 16000, 24000, 32000, 44100, or 48000 Hz), audio/pcmu, or audio/pcma (8000 or 16000 Hz)."
	for name, f := range map[string]provider.AudioFormat{
		"pcm 22050": {Type: "audio/pcm", Rate: r110s3Rate(22050)}, "pcm 0": {Type: "audio/pcm", Rate: r110s3Rate(0)},
		"pcm -8000": {Type: "audio/pcm", Rate: r110s3Rate(-8000)}, "pcmu 24000": {Type: "audio/pcmu", Rate: r110s3Rate(24000)},
		"pcma 44100": {Type: "audio/pcma", Rate: r110s3Rate(44100)}, "mp3": {Type: "audio/mp3"}, "wav": {Type: "audio/wav", Rate: r110s3Rate(16000)},
		"empty type": {Type: ""}, "case": {Type: "audio/PCM"},
	} {
		srv := r110s3NewServer(t)
		fmt := f
		text := r110s3Parts("Hello")
		_, err := r110s3Model(srv, "flux", Config{}).DoStreamSpeech(t.Context(), &provider.SpeechStreamOptions{Text: text, Voice: "haley", OutputFormat: &fmt})
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v", name, err)
		}
		if srv.hits.Load() != 0 || text.cancels.Load() == 0 {
			t.Errorf("%s: dialed %d times, text cancelled %d", name, srv.hits.Load(), text.cancels.Load())
		}
	}
}

// Client messages are JSON.stringify of {type, text}: quotes, backslashes and
// control characters escaped, U+2028/2029, DEL, <, >, & and non-ASCII left
// raw, key order type then text.
func TestR111port2SpeechStreamMessagesAreJSONStringify(t *testing.T) {
	for name, tc := range map[string]struct{ text, want string }{
		"plain":      {"Hello", `{"type":"Speak","text":"Hello"}`},
		"quote":      {`say "hi"`, `{"type":"Speak","text":"say \"hi\""}`},
		"backslash":  {`a\b`, `{"type":"Speak","text":"a\\b"}`},
		"newline":    {"a\nb\r\tc", `{"type":"Speak","text":"a\nb\r\tc"}`},
		"control":    {"a\x01\x1f\x08\x0c", `{"type":"Speak","text":"a\u0001\u001f\b\f"}`},
		"del":        {"a\x7fb", "{\"type\":\"Speak\",\"text\":\"a\x7fb\"}"},
		"html":       {"<a>&</a>", `{"type":"Speak","text":"<a>&</a>"}`},
		"separators": {"a b c", "{\"type\":\"Speak\",\"text\":\"a b c\"}"},
		"unicode":    {"é😀日本", `{"type":"Speak","text":"é😀日本"}`},
		"slash":      {"a/b", `{"type":"Speak","text":"a/b"}`},
	} {
		t.Run(name, func(t *testing.T) {
			srv := r110s3NewServer(t)
			opts := r110s3HelloOpts(r110s3Parts(tc.text), "haley")
			_, c := r110s3Open(t, srv, r110s3Model(srv, "flux", Config{}), opts)
			c.expect(t, tc.want, `{"type":"Flush"}`)
		})
	}
}
