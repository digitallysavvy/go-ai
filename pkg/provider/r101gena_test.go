package provider

import (
	"encoding/json"
	"strings"
	"testing"
)

const r101genaSecret = "R101-SECRET-VALUE"

type r101genaSecretBytes []byte

type r101genaConfig struct {
	APIKey                string
	Token                 string
	Password              string
	BearerToken           string
	ClientSecret          string
	PrivateKey            string
	Credentials           map[string]interface{}
	AuthHeaders           map[string]string
	Blob                  []byte
	Named                 r101genaSecretBytes
	Fixed                 [4]byte
	Raw                   json.RawMessage
	BlobPtr               *[]byte
	Callback              func() string
	Nested                struct{ Value string }
	Headers               map[string]string
	Query                 map[string]string
	Options               map[string]interface{}
	List                  []interface{}
	BaseURL               string
	APIKeyEnvVar          string
	NoAPIKey              bool
	SharedCredentialsFile string
}

func r101genaFull() r101genaConfig {
	blob := []byte(r101genaSecret)
	return r101genaConfig{
		APIKey:       r101genaSecret,
		Token:        r101genaSecret,
		Password:     r101genaSecret,
		BearerToken:  r101genaSecret,
		ClientSecret: r101genaSecret,
		PrivateKey:   r101genaSecret,
		Credentials:  map[string]interface{}{"x": r101genaSecret},
		AuthHeaders:  map[string]string{"x": r101genaSecret},
		Blob:         blob,
		Named:        r101genaSecretBytes(r101genaSecret),
		Fixed:        [4]byte{'S', 'E', 'C', 'R'},
		Raw:          json.RawMessage(`"` + r101genaSecret + `"`),
		BlobPtr:      &blob,
		Callback:     func() string { return r101genaSecret },
		Nested:       struct{ Value string }{"keep-nested"},
		Headers: map[string]string{
			"Ocp-Apim-Subscription-Key": r101genaSecret,
			"apikey":                    r101genaSecret,
			"x-functions-key":           r101genaSecret,
			"X-Authorization":           r101genaSecret,
			"X-Amz-Credential":          r101genaSecret,
			"X-Signature":               r101genaSecret,
			"api_key":                   r101genaSecret,
			"x_api_key":                 r101genaSecret,
			"X-Client-Secret":           r101genaSecret,
			"X-Custom":                  "Bearer " + r101genaSecret,
			"X-Other":                   "basic " + r101genaSecret,
			"X-Request-Id":              "keep-1",
			"Idempotency-Key":           "keep-2",
			"ai-gateway-auth-method":    "keep-3",
		},
		Query: map[string]string{"key": r101genaSecret, "sig": r101genaSecret, "api-version": "keep-4"},
		Options: map[string]interface{}{
			"auth":      map[string]interface{}{"token": r101genaSecret, "password": r101genaSecret},
			"nested":    map[string]interface{}{"api_key": r101genaSecret, "access_token": r101genaSecret, "private_key": r101genaSecret, "budget_tokens": 1024, "keep": "keep-5"},
			"items":     []interface{}{map[string]interface{}{"client_secret": r101genaSecret, "name": "keep-6"}},
			"maxTokens": 10,
		},
		List:                  []interface{}{"keep-7", nil},
		BaseURL:               "https://user:" + r101genaSecret + "@host.example/v1?api-version=keep-8&key=" + r101genaSecret + "&sig=" + r101genaSecret,
		APIKeyEnvVar:          "MY_API_KEY",
		NoAPIKey:              true,
		SharedCredentialsFile: "/home/u/.aws/credentials",
	}
}

// No path carries a credential into the serialized config: struct fields and
// map keys named like one in any spelling, header names outside the exact
// list, credential values under harmless names, raw byte slices of every
// type, functions, nested structs, and URL user info and query parameters.
func TestR101genaSerializableConfigNeverCarriesCredentials(t *testing.T) {
	for name, cfg := range map[string]interface{}{
		"struct":       r101genaFull(),
		"struct ptr":   func() *r101genaConfig { c := r101genaFull(); return &c }(),
		"as interface": interface{}(r101genaFull()),
	} {
		t.Run(name, func(t *testing.T) {
			got := SerializableConfig(cfg)
			b, err := json.Marshal(got)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(b), r101genaSecret) || strings.Contains(string(b), "SECR") {
				t.Fatalf("a credential reached the serialized config: %s", b)
			}
			for _, key := range []string{"APIKey", "Token", "Password", "BearerToken", "ClientSecret", "PrivateKey", "Credentials", "AuthHeaders", "Blob", "Named", "Fixed", "Raw", "BlobPtr", "Callback"} {
				if _, ok := got[key]; ok {
					t.Errorf("%s survived: %s", key, b)
				}
			}
		})
	}
}

// Everything that is not a credential still travels, including names that only
// mention a key and settings that are counts.
func TestR101genaSerializableConfigKeepsNonCredentials(t *testing.T) {
	got := SerializableConfig(r101genaFull())
	headers, _ := got["Headers"].(map[string]interface{})
	for key, want := range map[string]string{"X-Request-Id": "keep-1", "Idempotency-Key": "keep-2", "ai-gateway-auth-method": "keep-3"} {
		if headers[key] != want {
			t.Errorf("header %s = %v, want %s (headers %v)", key, headers[key], want, headers)
		}
	}
	if q, _ := got["Query"].(map[string]interface{}); q["api-version"] != "keep-4" || len(q) != 1 {
		t.Errorf("query = %v", got["Query"])
	}
	opts, _ := got["Options"].(map[string]interface{})
	nested, _ := opts["nested"].(map[string]interface{})
	if nested["keep"] != "keep-5" || nested["budget_tokens"] != int64(1024) && nested["budget_tokens"] != 1024 {
		t.Errorf("nested = %v", nested)
	}
	if opts["maxTokens"] == nil {
		t.Errorf("maxTokens dropped: %v", opts)
	}
	items, _ := opts["items"].([]interface{})
	if len(items) != 1 || items[0].(map[string]interface{})["name"] != "keep-6" {
		t.Errorf("items = %v", opts["items"])
	}
	if nested, _ := got["Nested"].(map[string]interface{}); nested["Value"] != "keep-nested" {
		t.Errorf("nested struct = %v", got["Nested"])
	}
	if got["APIKeyEnvVar"] != "MY_API_KEY" || got["NoAPIKey"] != true || got["SharedCredentialsFile"] != "/home/u/.aws/credentials" {
		t.Errorf("setting dropped: %v", got)
	}
	if got["BaseURL"] != "https://host.example/v1?api-version=keep-8" {
		t.Errorf("BaseURL = %v", got["BaseURL"])
	}
}

// A top-level map config (a provider that builds one) is held to the same rules.
func TestR101genaSerializableConfigMapTopLevel(t *testing.T) {
	blob := []byte(r101genaSecret)
	got := SerializableConfig(map[string]interface{}{
		"token":   r101genaSecret,
		"blob":    blob,
		"fn":      func() {},
		"headers": map[string]string{"Ocp-Apim-Subscription-Key": r101genaSecret, "X-Ok": "ok"},
		"baseURL": "https://u:" + r101genaSecret + "@h/p",
		"list":    []interface{}{blob},
		"keep":    "yes",
	})
	b, _ := json.Marshal(got)
	if strings.Contains(string(b), r101genaSecret) {
		t.Fatalf("credential in %s", b)
	}
	if want := `{"baseURL":"https://h/p","headers":{"X-Ok":"ok"},"keep":"yes"}`; string(b) != want {
		t.Fatalf("config = %s, want %s", b, want)
	}
}
