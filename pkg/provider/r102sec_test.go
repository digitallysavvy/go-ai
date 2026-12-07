package provider

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"testing"
)

const r102secSecret = "R102-SECRET-VALUE"

type r102secStringer string

func (r102secStringer) String() string { return r102secSecret }

type r102secMarshaler struct{ Safe string }

func (r102secMarshaler) MarshalJSON() ([]byte, error) { return []byte(`"` + r102secSecret + `"`), nil }

type r102secEmbedded struct{ Inner string }

type r102secCfg struct {
	r102secEmbedded
	BaseURL         string
	Proxy           string
	Host            string
	Notes           string
	ExtraBody       string
	Body            json.RawMessage
	Sub             http.Header
	ExtraHeaders    map[string]interface{}
	RequestHeaders  map[string][]string
	Params          map[string]interface{}
	RawQuery        string
	Query           string
	Signature       string
	Passphrase      string
	SubscriptionKey string
	LicenseKey      string
	SigningKey      string
	APIKeys         []string
	AccessTokens    []string
	JWT             string
	Name            string
	Model           string
	Stringer        r102secStringer
	Marshaler       r102secMarshaler
	URLValue        url.URL
	URLPtr          *url.URL
	Any             interface{}
	List            []interface{}
	Chan            chan string
	Fn              func() string
}

func r102secAttack() r102secCfg {
	jwt := "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiJ4In0." + r102secSecret
	u, _ := url.Parse("https://u:" + r102secSecret + "@h/p")
	return r102secCfg{
		BaseURL:         "https://api.example/v1;token=" + r102secSecret,
		Proxy:           "http://user:" + r102secSecret + "@proxy.example:8080",
		Host:            "https://h.example/x?X-Amz-Signature=" + r102secSecret + "#access_token=" + r102secSecret,
		Notes:           "-----BEGIN PRIVATE KEY-----\n" + r102secSecret + "\n-----END PRIVATE KEY-----",
		ExtraBody:       `{"inner":{"apiKey":"` + r102secSecret + `"}}`,
		Body:            json.RawMessage(`{"apiKey":"` + r102secSecret + `"}`),
		Sub:             http.Header{"Ocp-Apim-Subscription-Key": {r102secSecret}, "X-Ok": {"ok"}},
		ExtraHeaders:    map[string]interface{}{"Ocp-Apim-Subscription-Key": r102secSecret, "X-Ok": "ok"},
		RequestHeaders:  map[string][]string{"x-functions-key": {r102secSecret}, "X-Ok": {"ok"}},
		Params:          map[string]interface{}{"sig": r102secSecret, "ok": "ok"},
		RawQuery:        "a=1&token=" + r102secSecret,
		Query:           "a=1;sig=" + r102secSecret,
		Signature:       r102secSecret,
		Passphrase:      r102secSecret,
		SubscriptionKey: r102secSecret,
		LicenseKey:      r102secSecret,
		SigningKey:      r102secSecret,
		APIKeys:         []string{r102secSecret},
		AccessTokens:    []string{r102secSecret},
		JWT:             jwt,
		Name:            "sk-" + strings.Repeat("a", 30) + r102secSecret,
		Model:           "AKIAABCDEFGHIJKLMNOP" + "-" + r102secSecret,
		Stringer:        "x",
		Marshaler:       r102secMarshaler{Safe: "x"},
		URLValue:        *u,
		URLPtr:          u,
		Any:             map[string]interface{}{"Secret-Thing": r102secSecret, "list": []interface{}{"AKIAABCDEFGHIJKLMNOP"}},
		List:            []interface{}{"ghp_" + strings.Repeat("b", 36), http.Header{"X-Api-Key": {r102secSecret}}},
	}
}

func TestR102secSerializableConfigNeverCarriesCredentials(t *testing.T) {
	got := SerializableConfig(r102secAttack())
	b, _ := json.Marshal(got)
	for _, leak := range []string{r102secSecret, "AKIAABCDEFGHIJKLMNOP", "ghp_bbbb", "sk-aaaa", "eyJhbGci", "BEGIN"} {
		if strings.Contains(string(b), leak) {
			t.Errorf("%q reached the serialized config: %s", leak, b)
		}
	}
	for _, key := range []string{"ExtraBody", "Body", "Notes", "JWT", "Name", "Model", "Signature", "Passphrase", "SubscriptionKey", "LicenseKey", "SigningKey", "APIKeys", "AccessTokens"} {
		if _, ok := got[key]; ok {
			t.Errorf("%s survived", key)
		}
	}
}

func TestR102secSerializableConfigKeepsSettings(t *testing.T) {
	type cfg struct {
		MaxTokens        int
		TokenLimit       int
		Keyframes        []string
		SecretName       string
		Author           string
		AuthMethod       string
		IdempotencyKey   string
		Version          string
		SignatureVersion string
		BaseURL          string
		ExtraHeaders     map[string]string
		Sub              http.Header
	}
	got := SerializableConfig(cfg{MaxTokens: 5, TokenLimit: 6, Keyframes: []string{"a"}, Author: "me", AuthMethod: "x",
		IdempotencyKey: "i", Version: "v", SignatureVersion: "v4", BaseURL: "https://h/p?api-version=1;x=2",
		ExtraHeaders: map[string]string{"X-Request-Id": "r"}, Sub: http.Header{"X-Request-Id": {"r"}}})
	for _, k := range []string{"MaxTokens", "TokenLimit", "Keyframes", "Author", "AuthMethod", "IdempotencyKey", "Version", "SignatureVersion", "BaseURL", "ExtraHeaders", "Sub"} {
		if _, ok := got[k]; !ok {
			t.Errorf("%s dropped: %v", k, got)
		}
	}
	if got["BaseURL"] != "https://h/p?api-version=1;x=2" {
		t.Errorf("BaseURL = %v", got["BaseURL"])
	}
}

// A map, slice or interface that contains itself must terminate.
func TestR102secSerializableConfigCyclesTerminate(t *testing.T) {
	if os.Getenv("R102SEC_CYCLE_CHILD") == "1" {
		m := map[string]interface{}{"keep": "x"}
		m["self"] = m
		s := []interface{}{"a"}
		s[0] = s
		nested := map[string]interface{}{"m": m}
		var loop interface{}
		loop = &loop
		got := SerializableConfig(map[string]interface{}{"m": m, "s": s, "n": nested, "loop": &loop, "ok": "yes"})
		if got["ok"] != "yes" {
			os.Exit(3)
		}
		deep := map[string]interface{}{}
		cur := deep
		for i := 0; i < 200000; i++ {
			next := map[string]interface{}{}
			cur["d"] = next
			cur = next
		}
		_ = SerializableConfig(map[string]interface{}{"deep": deep, "ok": "yes"})
		return
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestR102secSerializableConfigCyclesTerminate$")
	cmd.Env = append(os.Environ(), "R102SEC_CYCLE_CHILD=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("child failed: %v\n%.600s", err, out)
	}
}
