package providers_test

import (
	"context"
	"testing"
	"time"
)

// Round 117 CR (crprov item 4): a wrong-type imageConfig image option is an
// error with zero requests (google, googlevertex), like the other wrong-type
// options; a valid object still reaches the wire.
func TestR117crprovGoogleImageConfigWrongTypeIsAnError(t *testing.T) {
	for _, c := range []struct{ dir, fam string }{{"google", "google"}, {"googlevertex", "googleVertex"}, {"googlevertex", "vertex"}} {
		rig, err := r116newRig(c.dir)
		if err != nil {
			t.Fatal(err)
		}
		m, err := rig.p.ImageModel("gemini-2.5-flash-image")
		if err != nil {
			rig.stop()
			t.Fatalf("%s: %v", c.dir, err)
		}
		run := func(v interface{}) (int, error) {
			rig.srv.mu.Lock()
			rig.srv.reqs = nil
			rig.srv.mu.Unlock()
			ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
			defer cancel()
			_, err := confCallModel(ctx, m, confCell{Kind: "image", Method: "generate"}, confCall{po: map[string]interface{}{c.fam: map[string]interface{}{"imageConfig": v}}})
			return len(rig.srv.Requests()), err
		}
		if reqs, _ := run(map[string]interface{}{"aspectRatio": "1:1"}); reqs != 1 {
			t.Errorf("%s/%s: a valid imageConfig sent %d requests, want 1", c.dir, c.fam, reqs)
		}
		for _, bad := range []interface{}{"16:9", 7.0, true, []interface{}{"x"}} {
			if reqs, err := run(bad); err == nil || reqs != 0 {
				t.Errorf("%s/%s: imageConfig %#v: err=%v requests=%d, want an error and zero requests", c.dir, c.fam, bad, err, reqs)
			}
		}
		rig.stop()
	}
}
