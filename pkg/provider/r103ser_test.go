package provider

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

const r103serSecret = "R103SER-LEAKED"

type r103serPair struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type r103serHeaderEntry struct {
	Header string
	Value  string
}

// r103serForms are credential shapes that no name rule reaches: header lines
// and environment assignments in a string list, name / value pairs, a relative
// reference with a credential query, user info without a scheme, and a map keyed
// by a credential.
func r103serForms() []r102ser2Form {
	s := r103serSecret
	return []r102ser2Form{
		{"header lines", "Lines", []string{"X-Api-Key: " + s, "Accept: text/plain"}},
		{"authorization line", "Lines", []string{"Authorization: Bearer " + s}},
		{"digest value", "Note", "Digest username=\"u\", response=\"" + s + "\""},
		{"aws4 value", "Note", "AWS4-HMAC-SHA256 Credential=" + s},
		{"env list", "Env", []string{"MY_API_TOKEN=" + s, "REGION=eu"}},
		{"env string", "Env", "REGION=eu;DB_PASSWORD=" + s},
		{"cookie string", "Note", "a=1; token=" + s},
		{"query pairs string", "Note", "a=1&password=" + s},
		{"pair struct", "Entries", []r103serPair{{"X-Api-Key", s}, {"Accept", "text/plain"}}},
		{"pair struct header", "Entries", []r103serHeaderEntry{{"x-functions-key", s}}},
		{"pair map", "Entries", []map[string]string{{"name": "Ocp-Apim-Subscription-Key", "value": s}}},
		{"pair any", "Entries", []interface{}{map[string]interface{}{"Key": "client_secret", "Values": []string{s}}}},
		{"relative query", "Path", "/v1/models?key=" + s + "&x=1"},
		{"relative query other name", "Route", "models?api_key=" + s},
		{"scheme-less user info", "Proxy", "user:" + s + "@proxy.example:8080"},
		{"key is a credential", "Keyed", map[string]int{"sk-" + strings.Repeat("a", 30) + s: 1}},
		{"key is a github token", "Keyed", map[string]string{"ghp_" + strings.Repeat("b", 36) + s: "x"}},
		{"key is a jwt", "Keyed", map[string]interface{}{"eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiJ4In0." + s: true}},
		{"key is a url with user info", "Keyed", map[string][]string{"https://u:" + s + "@h/p": {"a"}}},
		{"key is a header line", "Keyed", map[string]string{"Authorization: Bearer " + s: "x"}},
		{"http.Header of lines", "Hdr", http.Header{"Accept": {"X-Api-Key: " + s}}},
	}
}

// Every shape above, at every nesting shape of the r102 matrix, never reaches
// the serialized config.
func TestR103serMoreCredentialShapesNeverSerialized(t *testing.T) {
	wrappers := r102ser2Wrappers()
	checked := 0
	for _, form := range r103serForms() {
		for carrierName, carrier := range r102ser2Carriers(form) {
			for _, shape := range r102ser2Shapes {
				v := carrier
				for _, w := range shape {
					v = wrappers[w].wrap(v)
				}
				top := reflect.New(reflect.StructOf([]reflect.StructField{{Name: "Root", Type: v.Type(), Tag: `json:"root"`}})).Elem()
				top.Field(0).Set(v)
				for topName, config := range map[string]interface{}{
					"top map":    map[string]interface{}{"root": v.Interface()},
					"top struct": top.Interface(),
					"top ptr":    top.Addr().Interface(),
				} {
					checked++
					b, err := json.Marshal(SerializableConfig(config))
					if err != nil {
						t.Fatalf("%s %s %v %s: %v", form.name, carrierName, shape, topName, err)
					}
					if strings.Contains(string(b), r103serSecret) {
						t.Errorf("%s / %s / %v / %s: a credential reached the serialized config: %s", form.name, carrierName, shape, topName, b)
					}
				}
			}
		}
	}
	if checked < 700 {
		t.Fatalf("only %d combinations checked", checked)
	}
}

// Strings and keys that only look like the shapes above stay.
func TestR103serBenignStringsAndKeysSurvive(t *testing.T) {
	cfg := map[string]interface{}{
		"Lines":  []string{"Accept: text/plain", "Content-Type: application/json", "REGION=eu", "PATH=/usr/bin"},
		"Model":  "anthropic.claude-3-5-sonnet:0",
		"Arn":    "arn:aws:bedrock:us-east-1::foundation-model/x",
		"Mail":   "a@example.com",
		"Time":   "10:30",
		"Route":  "/v1/models?limit=5&x=1",
		"Pairs":  []r103serPair{{"Accept", "text/plain"}},
		"Models": map[string]int{"gpt-4o": 1, "https://api.example.com/v1": 2},
		"Plain":  "key lime pie",
	}
	b, _ := json.Marshal(SerializableConfig(cfg))
	for _, want := range []string{`"Accept: text/plain"`, `"REGION=eu"`, `"anthropic.claude-3-5-sonnet:0"`, `"arn:aws:bedrock:us-east-1::foundation-model/x"`,
		`"a@example.com"`, `"10:30"`, `"/v1/models?limit=5\u0026x=1"`, `"name":"Accept","value":"text/plain"`, `"gpt-4o":1`,
		`"https://api.example.com/v1":2`, `"key lime pie"`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("%s dropped from %s", want, b)
		}
	}
}

// A relative reference keeps its other parameters.
func TestR103serRelativeQueryKeepsOtherParameters(t *testing.T) {
	got := SerializableConfig(map[string]interface{}{"Path": "/v1/models?key=" + r103serSecret + "&limit=5"})
	if got["Path"] != "/v1/models?limit=5" {
		t.Fatalf("Path = %v", got["Path"])
	}
}

// A typed nil map or slice is absent (TS undefined), as a typed nil pointer is;
// inside a list or a map it is a null.
func TestR103serTypedNilContainersAreAbsent(t *testing.T) {
	type cfg struct {
		Stop    []string
		Headers map[string]string
		Empty   []string
		Name    string
	}
	b, _ := json.Marshal(SerializableConfig(cfg{Empty: []string{}, Name: "n"}))
	if string(b) != `{"Empty":[],"Name":"n"}` {
		t.Fatalf("config = %s", b)
	}
	var nilSlice []string
	var nilMap map[string]string
	b, _ = json.Marshal(SerializableConfig(map[string]interface{}{
		"top":   nilSlice,
		"list":  []interface{}{nilSlice, nilMap, "x"},
		"inner": map[string]interface{}{"a": nilMap, "b": 1},
	}))
	if string(b) != `{"inner":{"a":null,"b":1},"list":[null,null,"x"]}` {
		t.Fatalf("config = %s", b)
	}
}

// A function inside a list or map member makes the nested struct not plain
// data, like a function member does; a nil function is just absent.
func TestR103serFunctionInListOrMapMemberDropsNestedStruct(t *testing.T) {
	type inner struct {
		Name     string
		Handlers map[string]func()
		Hooks    []func()
	}
	type nilFn struct {
		Name string
		Fn   func()
		Hs   map[string]func()
	}
	type cfg struct {
		A    inner
		B    inner
		C    nilFn
		Keep string
	}
	b, _ := json.Marshal(SerializableConfig(cfg{
		A:    inner{Name: "a", Handlers: map[string]func(){"x": func() {}}},
		B:    inner{Name: "b", Hooks: []func(){func() {}}},
		C:    nilFn{Name: "c", Hs: map[string]func(){"x": nil}},
		Keep: "k",
	}))
	if string(b) != `{"C":{"Hs":{"x":null},"Name":"c"},"Keep":"k"}` {
		t.Fatalf("config = %s", b)
	}
}

// A list keeps its field name for its elements: a list of header maps called
// headers follows the header-name rules, a list of URLs strips credentials.
func TestR103serListElementsKeepTheFieldName(t *testing.T) {
	s := r103serSecret
	b, _ := json.Marshal(SerializableConfig(map[string]interface{}{
		"headers": []map[string]interface{}{{"key": s, "Accept": "x"}},
		"urls":    []string{"https://u:" + s + "@h/p?token=" + s},
		"other":   []map[string]interface{}{{"key": "cache-key", "n": 1}},
	}))
	if strings.Contains(string(b), s) {
		t.Fatalf("credential in %s", b)
	}
	for _, want := range []string{`"headers":[{"Accept":"x"}]`, `"urls":["https://h/p"]`, `"other":[{"key":"cache-key","n":1}]`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("%s missing from %s", want, b)
		}
	}
}
