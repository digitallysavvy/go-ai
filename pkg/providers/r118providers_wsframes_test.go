package providers_test

// Round 118: the frames every streaming WebSocket entry point sends after the
// dial (deepgram, elevenlabs, gateway and every other entry of confWSEntries,
// so a new entry cannot skip it). For each entry and each way to say "no
// options" (absent, nil map, empty family map, typed nil under the family key,
// nil value of a key): the text frames are the same as with absent options
// (metamorphic); every text frame is a JSON object (an array / scalar frame
// would be a builder that sent a Go rendering); no frame carries a Go
// rendering ("<nil>", "map[", "0xc").

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"
)

var r118provRandRe = regexp.MustCompile(`[0-9a-fA-F]{8}-[0-9a-fA-F-]{27}|[0-9a-f]{24,}`)

func r118provWSFrames(e confWSEntry, po map[string]interface{}) (frames []string, err error) {
	srv, serr := confStartWS(wsOK, confWSFamilies[e.Family])
	if serr != nil {
		return nil, serr
	}
	defer srv.Close()
	m, merr := confWSModel(e, srv.URL(), nil)
	if merr != nil {
		return nil, merr
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	pnc, hang := confGuard("frames "+e.Name, 12*time.Second, func() {
		c := confWSInvoke(ctx, e, m, confWSInput{Audio: "finite", ProviderOptions: po})
		if c.err != nil {
			err = c.err
			return
		}
		if c.stream == nil {
			return
		}
		done := make(chan struct{})
		go func() {
			defer close(done)
			for i := 0; i < 400; i++ {
				p, e := c.stream.next()
				if e != nil || confIsNil(p) {
					return
				}
			}
		}()
		// Work-bounded settle (no wall-clock assertion): the finite source was
		// read to its end (a fourth pull), then the client's frames stopped
		// arriving for a run of polls; the stream ended on its own when done is
		// closed first. The 20 s net is a hang net only.
		net := time.Now().Add(20 * time.Second)
		last, stable := int64(-1), 0
		for time.Now().Before(net) {
			select {
			case <-done:
				stable = 1 << 30
			default:
			}
			if stable >= 1<<30 {
				break
			}
			if c.audio.n.Load() >= 4 {
				if n := srv.clientMsg.Load(); n == last {
					stable++
					if stable >= 50 {
						break
					}
				} else {
					last, stable = n, 0
				}
			}
			runtime.Gosched()
			time.Sleep(time.Millisecond)
		}
		_ = c.stream.close()
		<-done
	})
	if pnc != "" || hang != "" {
		return nil, fmt.Errorf("PANIC/HANG %s %s", pnc, hang)
	}
	for _, f := range srv.Texts() {
		text := r118provRandRe.ReplaceAllString(string(f), "ID")
		if e.Dir == "gateway" {
			// The gateway forwards the caller's providerOptions to its server as given
			// (TS too): that member is the one place the options are meant to show.
			var obj map[string]json.RawMessage
			if json.Unmarshal([]byte(text), &obj) == nil {
				delete(obj, "providerOptions")
				if b, merr := json.Marshal(obj); merr == nil {
					text = string(b)
				}
			}
		}
		frames = append(frames, text)
	}
	return frames, nil
}

func TestR118providersWSFramesNoOptionsAreAllTheSame(t *testing.T) {
	if testing.Short() {
		t.Skip("dials every streaming entry point")
	}
	cells := 0
	for _, e := range confWSEntries {
		if e.Kind == "" {
			continue
		}
		key := e.ProviderKey
		if key == "" {
			key = e.Dir
		}
		var nilMap map[string]interface{}
		var nilPtr *string
		base, baseErr := r118provWSFrames(e, nil)
		if baseErr != nil && strings.HasPrefix(baseErr.Error(), "PANIC/HANG") {
			t.Errorf("%s/%s: %v", e.Name, e.Kind, baseErr)
			continue
		}
		for _, f := range base {
			var j interface{}
			if jerr := json.Unmarshal([]byte(f), &j); jerr != nil {
				t.Errorf("%s/%s: a text frame is not JSON: %q", e.Name, e.Kind, f)
				continue
			}
			if _, isObj := j.(map[string]interface{}); !isObj {
				t.Errorf("%s/%s: a text frame is not a JSON object: %q", e.Name, e.Kind, f)
			}
			for _, bad := range []string{"<nil>", "map[", "0xc0"} {
				if strings.Contains(f, bad) {
					t.Errorf("%s/%s: a frame carries a Go rendering %q: %s", e.Name, e.Kind, bad, f)
				}
			}
		}
		variants := map[string]map[string]interface{}{
			"nil-map":             nilMap,
			"empty":               {},
			"family-empty":        {key: map[string]interface{}{}},
			"family-nil-map":      {key: nilMap},
			"family-typed-nil":    {key: nilPtr},
			"family-nil":          {key: nil},
			"other-family-empty":  {"zz-other": map[string]interface{}{}},
			"streaming-empty-map": {key: map[string]interface{}{"streaming": map[string]interface{}{}}},
		}
		for vn, po := range variants {
			got, err := r118provWSFrames(e, po)
			cells++
			if err != nil && strings.HasPrefix(err.Error(), "PANIC/HANG") {
				t.Errorf("%s/%s %s: %v", e.Name, e.Kind, vn, err)
				continue
			}
			if (err == nil) != (baseErr == nil) && vn != "family-nil" {
				t.Errorf("%s/%s %s: error differs from absent options: %v", e.Name, e.Kind, vn, err)
				continue
			}
			if !bytes.Equal([]byte(strings.Join(got, "\n")), []byte(strings.Join(base, "\n"))) {
				t.Errorf("%s/%s %s: frames differ from absent options:\n  absent: %q\n  got:    %q", e.Name, e.Kind, vn, base, got)
			}
		}
	}
	t.Logf("%d cells over %d entries", cells, len(confWSEntries))
}
