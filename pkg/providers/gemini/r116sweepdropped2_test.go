package gemini

import "testing"

// Round 116, sweep-dropped2: the image option googleSearch is the args of the
// google_search tool (TS googleSearchToolArgsBaseSchema).
func TestR116sweepdropped2ImageGoogleSearchArgs(t *testing.T) {
	obj := func(kv ...interface{}) map[string]interface{} {
		m := map[string]interface{}{}
		for i := 0; i+1 < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		return m
	}
	if _, set, err := ImageGoogleSearchArgs(obj()); set || err != nil {
		t.Errorf("absent: set=%v err=%v", set, err)
	}
	for name, v := range map[string]interface{}{
		"string": "x", "number": 7.0, "bool": true, "array": []interface{}{}, "null": nil,
		"searchTypes null": obj("searchTypes", nil),
		"webSearch string": obj("searchTypes", obj("webSearch", "x")),
		"timeRange no end": obj("timeRangeFilter", obj("startTime", "a")),
		"timeRange nonstr": obj("timeRangeFilter", obj("startTime", 1.0, "endTime", "b")),
		"timeRange nonobj": obj("timeRangeFilter", "x"),
	} {
		if _, set, err := ImageGoogleSearchArgs(obj("googleSearch", v)); err == nil || set {
			t.Errorf("%s: err=%v set=%v, want an error", name, err, set)
		}
	}
	for name, v := range map[string]interface{}{
		"empty": obj(), "unknown key": obj("zzz", 1.0), "web": obj("searchTypes", obj("webSearch", obj())),
		"time": obj("timeRangeFilter", obj("startTime", "a", "endTime", "b")),
	} {
		args, set, err := ImageGoogleSearchArgs(obj("googleSearch", v))
		if err != nil || !set || args == nil {
			t.Errorf("%s: args=%v set=%v err=%v, want the object", name, args, set, err)
		}
	}
}
