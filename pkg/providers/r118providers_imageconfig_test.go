package providers_test

// Round 118: google / googlevertex Gemini image model, imageConfig value pool x
// provider-options family key. Reference from the JSON form of the value:
// an object or null is accepted (one request, an object reaches the wire); any
// other JSON kind is an error with zero requests.

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestR118providersImageConfigPool(t *testing.T) {
	type S string
	type cfg struct {
		AspectRatio string `json:"aspectRatio"`
	}
	var nilMap map[string]interface{}
	var nilPtr *cfg
	pool := map[string]interface{}{
		"nil": nil, "typed-nil-map": nilMap, "typed-nil-ptr": nilPtr,
		"struct": cfg{"1:1"}, "struct-ptr": &cfg{"1:1"}, "map-string": map[string]string{"aspectRatio": "1:1"},
		"map-iface": map[string]interface{}{"aspectRatio": "1:1"}, "map-typed": map[string]interface{}{"aspectRatio": S("1:1")},
		"raw-object": json.RawMessage(`{"aspectRatio":"1:1"}`), "raw-string": json.RawMessage(`"x"`), "bytes-object": []byte(`{"aspectRatio":"1:1"}`),
		"empty-map": map[string]interface{}{}, "string": "16:9", "typed-string": S("16:9"), "int": 7, "float": 1.5, "bool": false,
		"list": []interface{}{"x"}, "array": [1]string{"x"}, "empty-list": []interface{}{},
	}
	cells := 0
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
		for name, v := range pool {
			rig.srv.mu.Lock()
			rig.srv.reqs = nil
			rig.srv.mu.Unlock()
			ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
			_, cerr := confCallModel(ctx, m, confCell{Kind: "image", Method: "generate"}, confCall{po: map[string]interface{}{c.fam: map[string]interface{}{"imageConfig": v}}})
			cancel()
			reqs := rig.srv.Requests()
			cells++
			// reference from the JSON form
			b, merr := json.Marshal(v)
			accept := false
			isObj := false
			if merr == nil {
				var j interface{}
				_ = json.Unmarshal(b, &j)
				switch j.(type) {
				case nil:
					accept = true
				case map[string]interface{}:
					accept, isObj = true, true
				}
			}
			switch {
			case accept && len(reqs) != 1:
				t.Errorf("%s/%s %s: accepted shape sent %d requests (err=%v)", c.dir, c.fam, name, len(reqs), cerr)
			case !accept && (cerr == nil || len(reqs) != 0):
				t.Errorf("%s/%s %s: wrong shape: err=%v requests=%d", c.dir, c.fam, name, cerr != nil, len(reqs))
			case accept && isObj && strings.Contains(string(b), "1:1") && !strings.Contains(string(reqs[0].Body), "1:1"):
				t.Errorf("%s/%s %s: the imageConfig object never reached the wire: %s", c.dir, c.fam, name, reqs[0].Body)
			}
		}
		rig.stop()
	}
	t.Logf("%d cells", cells)
}
