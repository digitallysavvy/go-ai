package anthropic

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"golang.org/x/oauth2"
)

// Go does not implement the TS edge JWT exchange (generateAuthToken in
// edge/google-vertex-auth-edge.ts: WebCrypto RS256 signing, a fetch to the
// token endpoint). It hands service-account credentials to
// golang.org/x/oauth2/google, which signs the JWT and calls token_uri. These
// ports drive that product path (Options.CredentialsJSON) with the TS inputs
// and assert the token request shape: the JWT assertion claims and the bearer
// token the model then sends. The private key is generated at run time.

const tsaeEmail = "test@test.iam.gserviceaccount.com"
const tsaeTokenURL = "https://oauth2.googleapis.com/token"

func tsaeCredentials(t *testing.T, keyID string) []byte {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	pemKey := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
	creds := map[string]string{"type": "service_account", "client_email": tsaeEmail, "private_key": pemKey, "token_uri": tsaeTokenURL, "project_id": "test-project"}
	if keyID != "" {
		creds["private_key_id"] = keyID
	}
	out, _ := json.Marshal(creds)
	return out
}

type tsaeExchange struct {
	reqs    []*http.Request
	forms   []url.Values
	respond func(r *http.Request) (*http.Response, error)
}

func (e *tsaeExchange) RoundTrip(r *http.Request) (*http.Response, error) {
	raw, _ := io.ReadAll(r.Body)
	_ = r.Body.Close()
	form, _ := url.ParseQuery(string(raw))
	e.reqs = append(e.reqs, r)
	e.forms = append(e.forms, form)
	return e.respond(r)
}

func tsaeOK() func(*http.Request) (*http.Response, error) {
	return func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Status: "200 OK", Header: http.Header{"Content-Type": {"application/json"}}, Request: r,
			Body: io.NopCloser(strings.NewReader(`{"access_token":"mock.jwt.token","token_type":"Bearer","expires_in":3600}`))}, nil
	}
}

func tsaeFail(status int, text string) func(*http.Request) (*http.Response, error) {
	return func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: status, Status: text, Header: http.Header{"Content-Type": {"application/json"}}, Request: r,
			Body: io.NopCloser(strings.NewReader(`{"error":"invalid_grant"}`))}, nil
	}
}

// tsaeCall sends one model request whose token exchange goes through the
// fake token endpoint; it returns the exchange and the model request.
func tsaeCall(t *testing.T, creds []byte, respond func(*http.Request) (*http.Response, error)) (*tsaeExchange, *tsapRec, error) {
	t.Helper()
	ex := &tsaeExchange{respond: respond}
	ctx := context.WithValue(context.Background(), oauth2.HTTPClient, &http.Client{Transport: ex})
	rec := &tsapRec{}
	m, err := New(Options{BaseURL: "https://vertex.example.test", CredentialsJSON: creds, HTTPClient: &http.Client{Transport: rec}}).LanguageModel("claude-sonnet-4-6")
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.DoGenerate(ctx, &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}})
	return ex, rec, err
}

func tsaeJWT(t *testing.T, form url.Values) (header, payload map[string]interface{}) {
	t.Helper()
	if form.Get("grant_type") != "urn:ietf:params:oauth:grant-type:jwt-bearer" {
		t.Fatalf("grant_type = %q", form.Get("grant_type"))
	}
	parts := strings.Split(form.Get("assertion"), ".")
	if len(parts) != 3 {
		t.Fatalf("assertion has %d parts, want 3", len(parts))
	}
	for i, dst := range []*map[string]interface{}{&header, &payload} {
		raw, err := base64.RawURLEncoding.DecodeString(parts[i])
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(raw, dst); err != nil {
			t.Fatal(err)
		}
	}
	return header, payload
}

// TS: packages/google-vertex/src/edge/google-vertex-auth-edge.test.ts :: Google Vertex Edge Auth > should generate a valid JWT token
//
// TS decodes the returned token through a stubbed atob; the real contract is
// the signed assertion. Asserted here: three-part JWT assertion, header
// alg/typ/kid, payload iss/scope/aud/iat/exp with exp - iat = 3600, and the
// exchanged access token is the bearer the model request carries.
func TestTSPortEdgeAuthGeneratesValidJWT(t *testing.T) {
	ex, rec, err := tsaeCall(t, tsaeCredentials(t, "test-key-id"), tsaeOK())
	if err != nil {
		t.Fatal(err)
	}
	if len(ex.reqs) != 1 || ex.reqs[0].URL.String() != tsaeTokenURL {
		t.Fatalf("token requests = %d", len(ex.reqs))
	}
	header, payload := tsaeJWT(t, ex.forms[0])
	if header["alg"] != "RS256" || header["typ"] != "JWT" || header["kid"] != "test-key-id" {
		t.Fatalf("header = %v", header)
	}
	if payload["iss"] != tsaeEmail || payload["scope"] != "https://www.googleapis.com/auth/cloud-platform" || payload["aud"] != tsaeTokenURL {
		t.Fatalf("payload = %v", payload)
	}
	iat, ok1 := payload["iat"].(float64)
	exp, ok2 := payload["exp"].(float64)
	if !ok1 || !ok2 || exp-iat != 3600 {
		t.Fatalf("iat/exp = %v/%v", payload["iat"], payload["exp"])
	}
	if got := rec.reqs[0].Header.Get("Authorization"); got != "Bearer mock.jwt.token" {
		t.Fatalf("Authorization = %q", got)
	}
}

// TS: packages/google-vertex/src/edge/google-vertex-auth-edge.test.ts :: Google Vertex Edge Auth > should work without privateKeyId
func TestTSPortEdgeAuthWithoutPrivateKeyID(t *testing.T) {
	ex, rec, err := tsaeCall(t, tsaeCredentials(t, ""), tsaeOK())
	if err != nil {
		t.Fatal(err)
	}
	header, _ := tsaeJWT(t, ex.forms[0])
	if _, has := header["kid"]; has {
		t.Fatalf("header has kid without a private key id: %v", header)
	}
	if rec.reqs[0].Header.Get("Authorization") != "Bearer mock.jwt.token" {
		t.Fatalf("Authorization = %q", rec.reqs[0].Header.Get("Authorization"))
	}
}

// TS: packages/google-vertex/src/edge/google-vertex-auth-edge.test.ts :: Google Vertex Edge Auth > should work with or without private key ID
//
// TS sets GOOGLE_CLIENT_EMAIL / GOOGLE_PRIVATE_KEY(_ID) environment variables;
// Go has no such environment contract, so the two credential sets are given
// as service-account JSON, with and without private_key_id.
func TestTSPortEdgeAuthWithOrWithoutPrivateKeyID(t *testing.T) {
	for _, keyID := range []string{"test-key-id", ""} {
		_, rec, err := tsaeCall(t, tsaeCredentials(t, keyID), tsaeOK())
		if err != nil || rec.reqs[0].Header.Get("Authorization") != "Bearer mock.jwt.token" {
			t.Fatalf("keyID %q: err = %v", keyID, err)
		}
	}
}

// TS: packages/google-vertex/src/edge/google-vertex-auth-edge.test.ts :: Google Vertex Edge Auth > should throw error with invalid credentials
//
// The TS message is "Token request failed: Bad Request" from its own fetch
// code; the Go error comes from golang.org/x/oauth2 and carries the status
// line instead. No model request is sent.
func TestTSPortEdgeAuthRejectedCredentials(t *testing.T) {
	_, rec, err := tsaeCall(t, tsaeCredentials(t, "test-key-id"), tsaeFail(400, "400 Bad Request"))
	if err == nil || !strings.Contains(err.Error(), "400 Bad Request") || len(rec.reqs) != 0 {
		t.Fatalf("err = %v, model requests = %d", err, len(rec.reqs))
	}
}

// TS: packages/google-vertex/src/edge/google-vertex-auth-edge.test.ts :: Google Vertex Edge Auth > should throw error when token request fails
//
// Same as the rejected-credentials case with the 401 Unauthorized response.
func TestTSPortEdgeAuthTokenRequestFails(t *testing.T) {
	_, rec, err := tsaeCall(t, tsaeCredentials(t, "test-key-id"), tsaeFail(401, "401 Unauthorized"))
	if err == nil || !strings.Contains(err.Error(), "401 Unauthorized") || len(rec.reqs) != 0 {
		t.Fatalf("err = %v, model requests = %d", err, len(rec.reqs))
	}
}

// TS: packages/google-vertex/src/edge/google-vertex-auth-edge.test.ts :: Google Vertex Edge Auth > should throw error on fetch failure
func TestTSPortEdgeAuthFetchFailure(t *testing.T) {
	_, rec, err := tsaeCall(t, tsaeCredentials(t, "test-key-id"), func(*http.Request) (*http.Response, error) { return nil, errors.New("Network error") })
	if err == nil || !strings.Contains(err.Error(), "Network error") || len(rec.reqs) != 0 {
		t.Fatalf("err = %v, model requests = %d", err, len(rec.reqs))
	}
}
