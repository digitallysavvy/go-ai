package elevenlabs

import (
	"bytes"
	"reflect"
	"strings"
	"testing"
)

var p8MusicAudio = append(append([]byte{255, 0, 128, 13, 10}, []byte("--music-boundary-extra")...), 0, 255, 13, 10)

const p8MusicMetadata = `{"words_timestamps":[{"word":"Hello 🌍","start_ms":120,"end_ms":945}]}`

type p8MultipartOpts struct {
	json    *string
	audio   []byte
	noAudio bool
	reverse bool
	open    bool
}

func p8Multipart(o p8MultipartOpts) []byte {
	var parts [][]byte
	json := p8MusicMetadata
	if o.json != nil {
		json = *o.json
	}
	if o.json == nil || *o.json != "\x00" {
		parts = append(parts, []byte("--music-boundary\r\nContent-Type: application/json\r\n\r\n"+json+"\r\n"))
	}
	if !o.noAudio {
		audio := p8MusicAudio
		if o.audio != nil {
			audio = o.audio
		}
		var b bytes.Buffer
		b.WriteString("--music-boundary\r\nContent-Type: audio/mpeg\r\nContent-Disposition: attachment; filename=\"music.mp3\"\r\n\r\n")
		b.Write(audio)
		b.WriteString("\r\n")
		parts = append(parts, b.Bytes())
	}
	if o.reverse {
		for i, j := 0, len(parts)-1; i < j; i, j = i+1, j-1 {
			parts[i], parts[j] = parts[j], parts[i]
		}
	}
	if !o.open {
		parts = append(parts, []byte("--music-boundary--\r\n"))
	}
	return bytes.Join(parts, nil)
}

const p8MusicCT = "multipart/mixed; boundary=music-boundary"

func p8Str(s string) *string { return &s }

// "\x00" as the json option means "no metadata part" (TS json: null).
var p8NoMetadata = p8Str("\x00")

func TestP8TSElevenLabsMusicTimestampResponse(t *testing.T) {
	// TS: packages/elevenlabs/src/elevenlabs-music-response.test.ts :: ElevenLabs music timestamp response > preserves binary audio and lyric timings with reverse=%s
	t.Run("binary audio and lyric timings", func(t *testing.T) {
		for _, reverse := range []bool{false, true} {
			res, err := parseMusicTimestampsResponse(p8MusicCT, p8Multipart(p8MultipartOpts{reverse: reverse}))
			if err != nil {
				t.Fatalf("reverse=%v: %v", reverse, err)
			}
			if !bytes.Equal(res.audio, p8MusicAudio) || !reflect.DeepEqual(res.wordTimestamps, []MusicWordTimestamp{{Word: "Hello 🌍", StartMs: 120, EndMs: 945}}) {
				t.Fatalf("reverse=%v: audio %v words %#v", reverse, res.audio, res.wordTimestamps)
			}
			if !reflect.DeepEqual(res.raw, p8Decode(t, p8MusicMetadata)) {
				t.Fatalf("reverse=%v: raw = %#v", reverse, res.raw)
			}
			// TS also checks responseHeaders['song-id']; the Go parser takes
			// the content type only (headers are attached by DoGenerate).
		}
	})

	// TS: packages/elevenlabs/src/elevenlabs-music-response.test.ts :: ElevenLabs music timestamp response > accepts a quoted boundary and case-insensitive content type
	t.Run("quoted boundary", func(t *testing.T) {
		res, err := parseMusicTimestampsResponse(`Multipart/Mixed; boundary="music-boundary"; charset=utf-8`, p8Multipart(p8MultipartOpts{}))
		if err != nil || !bytes.Equal(res.audio, p8MusicAudio) {
			t.Fatalf("res %+v err %v", res, err)
		}
	})

	// TS: packages/elevenlabs/src/elevenlabs-music-response.test.ts :: ElevenLabs music timestamp response > handles optional lyric metadata: %j
	t.Run("optional lyric metadata", func(t *testing.T) {
		for _, tc := range []struct {
			json      string
			wantWords bool
		}{{`{}`, false}, {`{"words_timestamps":null}`, false}, {`{"words_timestamps":[]}`, true}} {
			res, err := parseMusicTimestampsResponse(p8MusicCT, p8Multipart(p8MultipartOpts{json: p8Str(tc.json)}))
			if err != nil || !bytes.Equal(res.audio, p8MusicAudio) {
				t.Fatalf("%s: res %+v err %v", tc.json, res, err)
			}
			// TS: [] for an array, undefined otherwise.
			if res.hasWords != tc.wantWords || len(res.wordTimestamps) != 0 {
				t.Fatalf("%s: hasWords %v words %#v", tc.json, res.hasWords, res.wordTimestamps)
			}
		}
	})

	// TS: packages/elevenlabs/src/elevenlabs-music-response.test.ts :: ElevenLabs music timestamp response > preserves empty audio for core no-audio handling
	t.Run("empty audio", func(t *testing.T) {
		res, err := parseMusicTimestampsResponse(p8MusicCT, p8Multipart(p8MultipartOpts{audio: []byte{}}))
		if err != nil || res.audio == nil || len(res.audio) != 0 {
			t.Fatalf("res %+v err %v", res, err)
		}
	})

	// TS: packages/elevenlabs/src/elevenlabs-music-response.test.ts :: ElevenLabs music timestamp response > rejects a response missing %s
	t.Run("missing part", func(t *testing.T) {
		for name, o := range map[string]p8MultipartOpts{"metadata": {json: p8NoMetadata}, "audio": {noAudio: true}, "closing boundary": {open: true}} {
			_, err := parseMusicTimestampsResponse(p8MusicCT, p8Multipart(o))
			if err == nil || !strings.Contains(err.Error(), "complete metadata and audio parts") {
				t.Fatalf("%s: err = %v", name, err)
			}
		}
	})

	// TS: packages/elevenlabs/src/elevenlabs-music-response.test.ts :: ElevenLabs music timestamp response > rejects invalid multipart content type %s
	t.Run("invalid content type", func(t *testing.T) {
		for _, ct := range []string{"application/json", "multipart/mixed", `multipart/mixed; boundary="wrong"`} {
			if _, err := parseMusicTimestampsResponse(ct, p8Multipart(p8MultipartOpts{})); err == nil {
				t.Fatalf("%s: no error", ct)
			}
		}
	})

	// TS: packages/elevenlabs/src/elevenlabs-music-response.test.ts :: ElevenLabs music timestamp response > rejects malformed lyric metadata: %s
	t.Run("malformed metadata", func(t *testing.T) {
		for _, js := range []string{`{`, `{"words_timestamps":[{"word":"Hello","start_ms":"invalid","end_ms":1}]}`} {
			if _, err := parseMusicTimestampsResponse(p8MusicCT, p8Multipart(p8MultipartOpts{json: p8Str(js)})); err == nil {
				t.Fatalf("%s: no error", js)
			}
		}
	})
}
