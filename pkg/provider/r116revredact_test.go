package provider

import (
	"encoding/json"
	"math/rand"
	"net/http"
	"strings"
	"testing"
	"unicode/utf8"
)

func r116RefHasSuffix(name, suffix string) bool {
	return strings.HasSuffix(compactConfigName(name), suffix)
}

func TestR116revredactCompactHasSuffix(t *testing.T) {
	alphabet := []string{"h", "e", "a", "d", "r", "s", "H", "E", "A", "D", "R", "S", "-", "_", " ", ".", "0", "9", "\x00", "\x7f",
		"K", "İ", "ſ", "ı", "é", "\xff", "\xc3", "\u200b", "\u0000", "ſ", "K", "headers", "Header", "HEADERS", "x-", "ẞ", "\U0001F600", "Ω", "Å", "Å", "ǅ"}
	suffixes := []string{"headers", "header", "key", "s", "", "h"}
	rng := rand.New(rand.NewSource(116))
	for i := 0; i < 2000000; i++ {
		var b strings.Builder
		n := rng.Intn(9)
		for j := 0; j < n; j++ {
			b.WriteString(alphabet[rng.Intn(len(alphabet))])
		}
		name := b.String()
		for _, s := range suffixes {
			if got, want := compactHasSuffix(name, s), r116RefHasSuffix(name, s); got != want {
				t.Fatalf("compactHasSuffix(%q, %q) = %v, reference %v (valid utf8 %v)", name, s, got, want, utf8.ValidString(name))
			}
		}
	}
	long := strings.Repeat("a-", 1<<20) + "Headers"
	if !compactHasSuffix(long, "headers") || compactHasSuffix(long, "header") {
		t.Fatal("long name")
	}
	if compactHasSuffix("", "header") || !compactHasSuffix("", "") {
		t.Fatal("empty")
	}
}

type r116Inner struct {
	Headers map[string]string
}
type r116Cfg struct {
	Headers        map[string]string
	Header         http.Header
	ExtraHeaders   map[string]string
	RequestHeaders *map[string]string
	LowerJSON      map[string]string `json:"headers"`
	AnyHeaders     interface{}
	AnyList        map[string]interface{}
	PtrChain       **map[string]string `json:"customHeaders"`
	Nested         r116Inner
	NestedPtr      *r116Inner
	Opts           map[string]interface{}
	MaxTokens      int
}

func TestR116revredactHeaderContainerMatrix(t *testing.T) {
	names := []string{"Authorization", " authorization ", "X-Authorization", "Proxy-Authorization", "x-api-key", "X_API_KEY", "Cookie", "Set-Cookie", "xi-api-key",
		"x-gladia-key", "x-hume-api-key", "Ocp-Apim-Subscription-Key", "cf-aig-authorization", "X-Credential-Id", "X-Token-Id", "X-Amz-Security-Token", "x-subscription-token",
		"X-Api-Access-Key", "X-aws-ec2-metadata-token", "x-goog-api-key", "Api-Key", "DeepL-Auth-Key", "x-access-token"}
	mk := func() map[string]string {
		m := map[string]string{"X-Request-Id": "keep-1", "x-amzn-bedrock-input-token-count": "10"}
		for _, n := range names {
			m[n] = "r116-SECRET"
		}
		return m
	}
	pm := mk()
	ppm := &pm
	cfg := r116Cfg{Headers: mk(), Header: http.Header{"Authorization": {"r116-SECRET"}, "X-Credential-Id": {"r116-SECRET"}, "Accept": {"x"}}, ExtraHeaders: mk(), RequestHeaders: &pm,
		LowerJSON: mk(), AnyHeaders: mk(), PtrChain: &ppm, Nested: r116Inner{mk()}, NestedPtr: &r116Inner{mk()}, MaxTokens: 5,
		AnyList: map[string]interface{}{"Headers": mk(), "headers": map[string]interface{}{"Authorization": "r116-SECRET", "X-Token-Id": "r116-SECRET"}},
		Opts:    map[string]interface{}{"Headers": []interface{}{map[string]interface{}{"Authorization": "r116-SECRET"}}}}
	out := SerializableConfig(cfg)
	b, _ := json.Marshal(out)
	if strings.Contains(string(b), "r116-SECRET") {
		t.Errorf("credential survived: %s", b)
	}
	if !strings.Contains(string(b), "keep-1") || !strings.Contains(string(b), `"MaxTokens":5`) {
		t.Errorf("ordinary values dropped: %s", b)
	}
}
