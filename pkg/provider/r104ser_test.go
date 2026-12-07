package provider

import (
	"encoding/json"
	"strings"
	"testing"
)

type r104serPair struct {
	Name  string      `json:"name"`
	Value interface{} `json:"value"`
}

// Ordinary values that look like a credential rule's prefix must survive in a
// field, a list, a map member and a nested map.
func TestR104serOrdinaryValuesSurvive(t *testing.T) {
	values := []string{
		"Basic plan", "Digest weekly", "Bearer of good news", "Negotiate with the server", "NTLM v2 is supported", "basic auth",
		"Note: token is optional", "auth: none", "Authorization: none", "Token: optional", "Secret: none", "Signature: none",
		"temperature=0.2, auth_mode=x", "auth_mode=x", "author=jane", "Password: at least 8 characters",
		"10:30@home", "a:b@c", "?author=x", "/p?sortkey=asc", "/p?monkey=1", "/p?author=x&limit=5",
		"https://api.example.com/v1?sortkey=asc&author=x",
	}
	for _, v := range values {
		for _, field := range []string{"label", "Headers", "Env"} {
			got := SerializableConfig(map[string]interface{}{
				field:  v,
				"list": []string{v, "keep"},
				"m":    map[string]interface{}{"n": map[string]interface{}{"x": v}, "o": 1},
			})
			b, _ := json.Marshal(got)
			if strings.Count(string(b), strings.ReplaceAll(strings.ReplaceAll(strings.Trim(mustJSON(t, v), `"`), "&", `&`), "", "")) < 3 {
				t.Errorf("%q under %s: %s", v, field, b)
			}
		}
	}
	// A map keyed by such strings keeps them.
	got := SerializableConfig(map[string]interface{}{"10:30@home": 1, "Basic plan": 2, "auth: none": 3})
	if len(got) != 3 {
		t.Errorf("keys dropped: %v", got)
	}
	// Names that start with auth or end in key but are settings.
	got = SerializableConfig(map[string]interface{}{"authMode": "x", "author": "jane", "sortKey": "id", "tags": map[string]string{"monkey": "a", "author": "b"}})
	if len(got) != 4 || len(got["tags"].(map[string]interface{})) != 2 {
		t.Errorf("setting names dropped: %v", got)
	}
}

func mustJSON(t *testing.T, v string) string {
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// {name, value} pairs whose name is a setting keep the value.
func TestR104serPairsOfSettingsSurvive(t *testing.T) {
	got := SerializableConfig(map[string]interface{}{"x": []r104serPair{{"auth_mode", "x"}, {"key", "id"}, {"password", "at least 8 characters"}, {"auth", "none"}}})
	b, _ := json.Marshal(got)
	if string(b) != `{"x":[{"name":"auth_mode","value":"x"},{"name":"key","value":"id"},{"name":"password","value":"at least 8 characters"},{"name":"auth","value":"none"}]}` {
		t.Fatalf("pairs = %s", b)
	}
}

// A flagged string drops only itself from a list and from a nested map.
func TestR104serFlaggedStringDropsOnlyItself(t *testing.T) {
	const s = "R104SER-LEAKED1"
	got := SerializableConfig(map[string]interface{}{
		"tags":  []string{"a", "X-Api-Key: " + s, "b"},
		"inner": map[string]interface{}{"ok": "fine", "line": "token=" + s, "n": map[string]interface{}{"h": "Authorization: Bearer " + s, "k": 1}},
		"lists": [][]string{{"x", "Bearer " + s}, {"y"}},
	})
	b, _ := json.Marshal(got)
	if strings.Contains(string(b), s) {
		t.Fatalf("credential in %s", b)
	}
	if string(b) != `{"inner":{"n":{"k":1},"ok":"fine"},"lists":[["x"],["y"]],"tags":["a","b"]}` {
		t.Fatalf("config = %s", b)
	}
}

// Real credential forms stay dropped under the tightened rules.
func TestR104serCredentialFormsStillDropped(t *testing.T) {
	const s = "R104SER-LEAKED1"
	forms := []string{
		"Bearer " + s, "Basic dXNlcjpwYXNz", "Basic " + s, "Negotiate " + s, "NTLM " + s,
		`Digest username="u", response="` + s + `"`, "AWS4-HMAC-SHA256 Credential=" + s,
		"Authorization: Bearer " + s, "Authorization: " + s, "auth=" + s, "password=" + s, "Password: " + s,
		`password="` + s + ` x"`, "a=1; token=" + s, "Cookie: sid=" + s, "Set-Cookie: sid=" + s + "; Path=/",
		"/p?key=" + s, "/p?api_key=" + s, "/p?x-functions-key=" + s, "/p?auth=" + s, "/p?subscription-key=" + s,
		"https://h/p?token=" + s, "root:" + s + "@db:5432", "user:" + s + "@proxy",
	}
	for _, f := range forms {
		for _, cfg := range []map[string]interface{}{
			{"Note": f}, {"Note": []string{f}}, {"Note": map[string]interface{}{"x": f}},
			{"Env": []string{f}}, {f: 1},
		} {
			b, _ := json.Marshal(SerializableConfig(cfg))
			if strings.Contains(string(b), s) || strings.Contains(string(b), "dXNlcjpwYXNz") {
				t.Errorf("%q leaked in %s", f, b)
			}
		}
	}
	for _, cfg := range []interface{}{
		[]r104serPair{{"x-functions-key", s}}, []r104serPair{{"key", s}}, []r104serPair{{"Auth", s}},
	} {
		b, _ := json.Marshal(SerializableConfig(map[string]interface{}{"Entries": cfg}))
		if strings.Contains(string(b), s) {
			t.Errorf("pair leaked in %s", b)
		}
	}
	// A declared headers map still drops any *key header; a plain string map does not.
	b, _ := json.Marshal(SerializableConfig(map[string]interface{}{"Headers": map[string]string{"Magic-Key": s, "Accept": "x"}}))
	if strings.Contains(string(b), s) {
		t.Errorf("headers leaked: %s", b)
	}
}
