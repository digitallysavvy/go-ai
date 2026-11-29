package provider

import (
	"encoding/json"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

const r102ser2Secret = "R102S2-SECRET"

type r102ser2Form struct {
	name  string
	key   string
	value interface{}
}

// r102ser2Forms is every credential form of r101-gena and r102-sec: names in
// any spelling, credential values under harmless names, URLs, encoded JSON,
// header and query maps, raw bytes.
func r102ser2Forms() []r102ser2Form {
	s := r102ser2Secret
	var forms []r102ser2Form
	for _, key := range []string{"APIKey", "apiKey", "api_key", "Token", "access_token", "Password", "BearerToken", "ClientSecret",
		"private_key", "Credentials", "Signature", "Passphrase", "SubscriptionKey", "LicenseKey", "SigningKey", "JWT", "AuthToken",
		"SessionToken", "AWSSecretAccessKey", "AWSAccessKeyID", "Ocp-Apim-Subscription-Key", "x-functions-key"} {
		forms = append(forms, r102ser2Form{"name " + key, key, s})
	}
	forms = append(forms,
		r102ser2Form{"list APIKeys", "APIKeys", []string{s}},
		r102ser2Form{"list AccessTokens", "AccessTokens", []string{s}},
		r102ser2Form{"jwt value", "Note", "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiJ4In0." + s},
		r102ser2Form{"pem value", "Note", "-----BEGIN PRIVATE KEY-----\n" + s + "\n-----END PRIVATE KEY-----"},
		r102ser2Form{"aws key id value", "Note", "AKIAABCDEFGHIJKLMNOP-" + s},
		r102ser2Form{"sk value", "Note", "sk-" + strings.Repeat("a", 30) + s},
		r102ser2Form{"github value", "Note", "ghp_" + strings.Repeat("b", 36) + s},
		r102ser2Form{"bearer value", "Note", "Bearer " + s},
		r102ser2Form{"basic value", "Note", "basic " + s},
		r102ser2Form{"url path param", "BaseURL", "https://api.example/v1;token=" + s},
		r102ser2Form{"url proxy user info", "Proxy", "http://user:" + s + "@proxy.example:8080"},
		r102ser2Form{"url signature and fragment", "Host", "https://h.example/x?X-Amz-Signature=" + s + "#access_token=" + s},
		r102ser2Form{"url query key", "Endpoint", "https://u:" + s + "@h/p?key=" + s + "&api-version=1"},
		r102ser2Form{"url unparsable with user info", "BaseURL", "http://u:" + s + "@h:badport/p"},
		r102ser2Form{"url inside plain string", "Notes", "see https://u:" + s + "@h/p"},
		r102ser2Form{"query string field", "Query", "a=1;sig=" + s},
		r102ser2Form{"raw query field", "RawQuery", "a=1&token=" + s},
		r102ser2Form{"encoded json", "ExtraBody", `{"inner":{"apiKey":"` + s + `"}}`},
		r102ser2Form{"raw message", "Body", json.RawMessage(`{"apiKey":"` + s + `"}`)},
		r102ser2Form{"bytes", "Blob", []byte(s)},
		r102ser2Form{"byte array", "Fixed", [13]byte{'R', '1', '0', '2', 'S', '2', '-', 'S', 'E', 'C', 'R', 'E', 'T'}},
		r102ser2Form{"headers map", "Headers", map[string]string{"Ocp-Apim-Subscription-Key": s, "x-functions-key": s, "X-Authorization": s,
			"X-Signature": s, "x_api_key": s, "apikey": s, "X-Amz-Credential": s}},
		r102ser2Form{"http header", "Sub", http.Header{"X-Api-Key": {s}, "Ocp-Apim-Subscription-Key": {s}}},
		r102ser2Form{"header lists", "RequestHeaders", map[string][]string{"x-functions-key": {s}}},
		r102ser2Form{"query map", "Query", map[string]string{"key": s, "sig": s}},
		r102ser2Form{"params map", "Params", map[string]interface{}{"sig": s, "token": s}},
		r102ser2Form{"any map", "Any", map[string]interface{}{"Secret-Thing": s, "list": []interface{}{"AKIAABCDEFGHIJKLMNOP"}}},
		r102ser2Form{"any list", "List", []interface{}{"ghp_" + strings.Repeat("b", 36), http.Header{"X-Api-Key": {s}}}},
		r102ser2Form{"headers struct", "Headers", struct {
			Sub   string `json:"Ocp-Apim-Subscription-Key"`
			Funcs string `json:"x-functions-key"`
		}{s, s}},
		r102ser2Form{"credential struct", "Options", struct {
			AccessKeyID string
			Secret      string
		}{s, s}},
	)
	return forms
}

type r102ser2Wrapper struct {
	name string
	wrap func(reflect.Value) reflect.Value
}

func r102ser2Wrappers() map[string]r102ser2Wrapper {
	structField := func(v reflect.Value) reflect.Value {
		t := reflect.StructOf([]reflect.StructField{{Name: "Inner", Type: v.Type(), Tag: `json:"inner"`}})
		out := reflect.New(t).Elem()
		out.Field(0).Set(v)
		return out
	}
	ptr := func(v reflect.Value) reflect.Value {
		out := reflect.New(v.Type())
		out.Elem().Set(v)
		return out
	}
	slice := func(v reflect.Value) reflect.Value {
		out := reflect.MakeSlice(reflect.SliceOf(v.Type()), 1, 1)
		out.Index(0).Set(v)
		return out
	}
	array := func(v reflect.Value) reflect.Value {
		out := reflect.New(reflect.ArrayOf(1, v.Type())).Elem()
		out.Index(0).Set(v)
		return out
	}
	mapOf := func(v reflect.Value) reflect.Value {
		out := reflect.MakeMap(reflect.MapOf(reflect.TypeOf(""), v.Type()))
		out.SetMapIndex(reflect.ValueOf("k"), v)
		return out
	}
	ifaceMap := func(v reflect.Value) reflect.Value {
		return reflect.ValueOf(map[string]interface{}{"i": v.Interface()})
	}
	ifaceSlice := func(v reflect.Value) reflect.Value {
		return reflect.ValueOf([]interface{}{v.Interface()})
	}
	return map[string]r102ser2Wrapper{
		"struct": {"struct", structField}, "ptr": {"ptr", ptr}, "slice": {"slice", slice}, "array": {"array", array},
		"map": {"map", mapOf}, "ifaceMap": {"ifaceMap", ifaceMap}, "ifaceSlice": {"ifaceSlice", ifaceSlice},
	}
}

// r102ser2Shapes are the nesting shapes, innermost wrapper first.
var r102ser2Shapes = [][]string{
	{}, {"struct"}, {"ptr", "struct"}, {"slice"}, {"array"}, {"map"}, {"ifaceMap"}, {"ifaceSlice"},
	{"slice", "struct"}, {"map", "struct", "slice"}, {"struct", "map", "slice", "ptr", "struct"},
	{"ifaceMap", "struct", "ifaceSlice", "map", "struct"},
}

func r102ser2Carriers(f r102ser2Form) map[string]reflect.Value {
	st := reflect.StructOf([]reflect.StructField{
		{Name: "F0", Type: reflect.TypeOf(f.value), Tag: reflect.StructTag(`json:"` + f.key + `"`)},
		{Name: "Keep", Type: reflect.TypeOf(""), Tag: `json:"Keep"`},
	})
	sv := reflect.New(st).Elem()
	sv.Field(0).Set(reflect.ValueOf(f.value))
	sv.Field(1).SetString("keep")
	return map[string]reflect.Value{
		"struct carrier": sv,
		"map carrier":    reflect.ValueOf(map[string]interface{}{f.key: f.value, "Keep": "keep"}),
	}
}

// Every credential form at every nesting shape, under a top-level struct and a
// top-level map, never reaches the serialized config.
func TestR102ser2NestedCredentialsNeverSerialized(t *testing.T) {
	wrappers := r102ser2Wrappers()
	checked := 0
	for _, form := range r102ser2Forms() {
		for carrierName, carrier := range r102ser2Carriers(form) {
			for _, shape := range r102ser2Shapes {
				v := carrier
				for _, w := range shape {
					v = wrappers[w].wrap(v)
				}
				topStructType := reflect.StructOf([]reflect.StructField{{Name: "Root", Type: v.Type(), Tag: `json:"root"`}})
				top := reflect.New(topStructType).Elem()
				top.Field(0).Set(v)
				for topName, config := range map[string]interface{}{
					"top map":    map[string]interface{}{"root": v.Interface()},
					"top struct": top.Interface(),
					"top ptr":    top.Addr().Interface(),
				} {
					checked++
					got := SerializableConfig(config)
					b, err := json.Marshal(got)
					if err != nil {
						t.Fatalf("%s %s %v %s: %v", form.name, carrierName, shape, topName, err)
					}
					if strings.Contains(string(b), r102ser2Secret) || strings.Contains(string(b), "AKIAABCDEFGHIJKLMNOP") || strings.Contains(string(b), "ghp_bbbb") {
						t.Errorf("%s / %s / %v / %s: a credential reached the serialized config: %s", form.name, carrierName, shape, topName, b)
					}
				}
			}
		}
	}
	if checked < 2000 {
		t.Fatalf("only %d combinations checked", checked)
	}
}

// Non-secret settings survive at every nesting shape.
func TestR102ser2NestedSettingsSurvive(t *testing.T) {
	wrappers := r102ser2Wrappers()
	type leaf struct {
		MaxBytes int64
		Name     string
		Tags     []string
		Opts     map[string]interface{}
		Limits   struct{ Lines int }
		Fn       func() string
		HTTP     *http.Client
	}
	base := leaf{MaxBytes: 12345, Name: "keep", Tags: []string{"a"}, Opts: map[string]interface{}{"n": 1}}
	base.Limits.Lines = 7
	for _, shape := range r102ser2Shapes {
		v := reflect.ValueOf(base)
		for _, w := range shape {
			v = wrappers[w].wrap(v)
		}
		got := SerializableConfig(map[string]interface{}{"root": v.Interface()})
		b, _ := json.Marshal(got)
		for _, want := range []string{`"MaxBytes":12345`, `"Name":"keep"`, `"Tags":["a"]`, `"Opts":{"n":1}`, `"Limits":{"Lines":7}`} {
			if !strings.Contains(string(b), want) {
				t.Errorf("shape %v: %s missing from %s", shape, want, b)
			}
		}
		if strings.Contains(string(b), `"HTTP"`) {
			t.Errorf("shape %v: http client survived: %s", shape, b)
		}
	}
}

type r102ser2Inner struct {
	MaxBytes int64
	Token    string
}

type r102ser2Embeds struct {
	r102ser2Inner
	*r102ser2Other
	sync.Mutex
	Name string
}

type r102ser2Other struct{ Region string }

type r102ser2Behavior struct {
	Name string
	Run  func()
}

type r102ser2SelfMarshal struct{ Name string }

func (r102ser2SelfMarshal) MarshalJSON() ([]byte, error) {
	return []byte(`"` + r102ser2Secret + `"`), nil
}

type r102ser2Hidden struct{ a, b string }

type r102ser2Node struct {
	A, B, C *r102ser2Node
	Name    string
	Peers   []*r102ser2Node
	Map     map[string]*r102ser2Node
}

func TestR102ser2NestedStructRules(t *testing.T) {
	type cfg struct {
		Embeds   r102ser2Embeds
		Behavior r102ser2Behavior
		Marshal  r102ser2SelfMarshal
		Hidden   r102ser2Hidden
		Client   http.Client
		ClientP  *http.Client
		When     time.Time
		Link     url.URL
		Timeout  time.Duration
		Plain    struct{ Name string }
	}
	got := SerializableConfig(cfg{
		Embeds:   r102ser2Embeds{r102ser2Inner{9, r102ser2Secret}, &r102ser2Other{"eu"}, sync.Mutex{}, "n"},
		Behavior: r102ser2Behavior{Name: "x", Run: func() {}},
		Marshal:  r102ser2SelfMarshal{"x"},
		Hidden:   r102ser2Hidden{"a", "b"},
		ClientP:  &http.Client{Timeout: time.Second},
		When:     time.Now(),
		Link:     url.URL{Scheme: "https", Host: "h", User: url.UserPassword("u", r102ser2Secret)},
		Timeout:  time.Second,
		Plain:    struct{ Name string }{"p"},
	})
	b, _ := json.Marshal(got)
	if strings.Contains(string(b), r102ser2Secret) {
		t.Fatalf("credential in %s", b)
	}
	if want := `{"Embeds":{"MaxBytes":9,"Name":"n","Region":"eu"},"Plain":{"Name":"p"},"Timeout":1000000000}`; string(b) != want {
		t.Fatalf("config = %s\nwant     %s", b, want)
	}
}

// A struct that reaches itself through pointers, slices or maps terminates.
func TestR102ser2StructCyclesTerminate(t *testing.T) {
	a := &r102ser2Node{Name: "a"}
	b := &r102ser2Node{Name: "b"}
	a.A, a.B, a.C = a, b, a
	b.A, b.B, b.C = a, b, b
	a.Peers = []*r102ser2Node{a, b, a, b}
	a.Map = map[string]*r102ser2Node{"a": a, "b": b}
	b.Peers = a.Peers
	b.Map = a.Map
	done := make(chan map[string]interface{}, 1)
	go func() {
		done <- SerializableConfig(map[string]interface{}{"n": a, "ok": "yes", "s": struct{ N *r102ser2Node }{b}})
	}()
	select {
	case got := <-done:
		if got["ok"] != "yes" {
			t.Fatalf("config = %v", got)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("SerializableConfig did not terminate on a cyclic struct")
	}
	// A shared (not cyclic) pointer is serialized at every place it appears.
	shared := &r102ser2Inner{MaxBytes: 3}
	got := SerializableConfig(struct{ X, Y *r102ser2Inner }{shared, shared})
	bs, _ := json.Marshal(got)
	if string(bs) != `{"X":{"MaxBytes":3},"Y":{"MaxBytes":3}}` {
		t.Fatalf("shared pointer = %s", bs)
	}
}

// The depth cap holds for structs that nest through types, too.
func TestR102ser2DeepStructTerminates(t *testing.T) {
	type level struct {
		Next *level
		Name string
	}
	head := &level{Name: "0"}
	cur := head
	for i := 0; i < 5000; i++ {
		cur.Next = &level{Name: "n"}
		cur = cur.Next
	}
	got := SerializableConfig(struct{ Head *level }{head})
	if got["Head"] == nil {
		t.Fatalf("config = %v", got)
	}
}

// A credential is recognized by the Go field name too when a json tag renames
// it, at any depth.
func TestR102ser2NestedRenamedCredentialFields(t *testing.T) {
	type inner struct {
		APIKey   string `json:"k1"`
		Password string `json:"k2"`
		Keep     string `json:"k3"`
	}
	b, _ := json.Marshal(SerializableConfig(struct {
		In  inner
		Ptr *inner
		Lst []inner
	}{inner{r102ser2Secret, r102ser2Secret, "keep"}, &inner{r102ser2Secret, r102ser2Secret, "keep"}, []inner{{r102ser2Secret, r102ser2Secret, "keep"}}}))
	if strings.Contains(string(b), r102ser2Secret) {
		t.Fatalf("credential in %s", b)
	}
	if !strings.Contains(string(b), `"In":{"k3":"keep"}`) {
		t.Fatalf("setting lost: %s", b)
	}
}

// A struct called headers, query or params follows the header-name rules like
// a header map does (a name ending in key or sig is a credential there).
func TestR102ser2HeaderLikeStructUsesHeaderRules(t *testing.T) {
	type hdr struct {
		Foo  string `json:"Foo-Key"`
		Sig  string `json:"sig"`
		Auth string `json:"X-Auth-Thing"`
		OK   string `json:"X-Ok"`
	}
	b, _ := json.Marshal(SerializableConfig(struct {
		Headers hdr
		Query   *hdr
		Other   hdr
	}{hdr{r102ser2Secret, r102ser2Secret, r102ser2Secret, "keep"}, &hdr{r102ser2Secret, r102ser2Secret, r102ser2Secret, "keep"}, hdr{"a", "b", "c", "keep"}}))
	if strings.Contains(string(b), r102ser2Secret) {
		t.Fatalf("credential in %s", b)
	}
	if !strings.Contains(string(b), `"Headers":{"X-Ok":"keep"}`) || !strings.Contains(string(b), `"Query":{"X-Ok":"keep"}`) {
		t.Fatalf("headers = %s", b)
	}
	// Outside a header-like field the names are ordinary settings.
	if !strings.Contains(string(b), `"Other":{"Foo-Key":"a"`) {
		t.Fatalf("other = %s", b)
	}
}
