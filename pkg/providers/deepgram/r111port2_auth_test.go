package deepgram

import "testing"

// /^(Token|Bearer) (\S+)$/i as JavaScript evaluates it: ASCII-only case
// folding (U+212A is not "k"), and \S excludes every JS whitespace character
// (\v, NBSP, U+2028, U+FEFF ...). toLowerCase of a header name is JS's too:
// "AuthorİZation" is not the authorization header.
func TestR111port2AuthorizationPatternIsJavaScriptRegExp(t *testing.T) {
	for v, ok := range map[string]bool{
		"Token abc": true, "token abc": true, "TOKEN abc": true, "bearer abc": true, "Bearer a.b-c_d": true,
		"To\u212aen abc": false, "Token a\u00a0c": false, "Token a\x0bc": false, "Token a\u2028c": false,
		"Token a\ufeffc": false, "Token a\u3000c": false, "Token a\u2003c": false, "Token  abc": false, "Token ": false,
		"Token a\u200bc": true, // ZERO WIDTH SPACE is not whitespace in JS
		"Token é":        true,
	} {
		if got := deepgramAuthorizationPattern.MatchString(v); got != ok {
			t.Errorf("%q: match = %v, want %v", v, got, ok)
		}
	}
	p := New(Config{APIKey: "k"})
	headers, protocols, err := p.websocketHandshake(map[string]string{"Authorizİation": "x"})
	if err != nil {
		t.Fatal(err)
	}
	if _, set := headers["authorization"]; !set || len(protocols) != 2 || protocols[1] != "k" {
		t.Errorf("headers %v protocols %v", headers, protocols)
	}
	if _, set := headers["authoriz"+"i\u0307"+"ation"]; !set {
		t.Errorf("the İ header was folded to i: %v", headers)
	}
}
