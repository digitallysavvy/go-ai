package telemetry

import (
	"encoding/json"
	"os"
	"strconv"
	"testing"
)

// r115redactRender gives a redactBody result as comparable text.
func r115redactRender(out interface{}) string {
	switch v := out.(type) {
	case string:
		return strconv.Quote(v)
	case []byte:
		return strconv.Quote(string(v))
	case json.RawMessage:
		return strconv.Quote(string(v))
	}
	b, err := json.Marshal(out)
	if err != nil {
		return "ERR " + err.Error()
	}
	return string(b)
}

type r115redactGoldenEntry struct {
	Changed bool   `json:"changed"`
	Out     string `json:"out"`
}

// TestR115redactWriteGolden regenerates the golden file; it only runs when
// R115_WRITE_GOLDEN names the output path (used on the 8c5fdb72b export).
func TestR115redactWriteGolden(t *testing.T) {
	path := os.Getenv("R115_WRITE_GOLDEN")
	if path == "" {
		t.Skip("set R115_WRITE_GOLDEN to write the golden file")
	}
	got := map[string]r115redactGoldenEntry{}
	for _, c := range append(r115redactTextCases(), r115redactTypedCases()...) {
		bodies := []interface{}{c.Body}
		if s, ok := c.Body.(string); ok {
			bodies = []interface{}{s, []byte(s), json.RawMessage(s)}
		}
		for i, b := range bodies {
			out, changed := redactBody(b)
			got[c.Name+"#"+string(rune('0'+i))] = r115redactGoldenEntry{changed, r115redactRender(out)}
		}
	}
	b, _ := json.MarshalIndent(got, "", " ")
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
}
