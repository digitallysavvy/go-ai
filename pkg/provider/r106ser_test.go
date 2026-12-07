package provider

import (
	"encoding/json"
	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"reflect"
	"strings"
	"testing"
)

// r106serCarrier holds one value in every placement a config can hold a string
// in: a neutral field, a URL field, a list, a labels map, a header map, a
// nested struct, a pointer, a nested map and a map key.
type r106serCarrier struct {
	Notes   string
	BaseURL string
	Lines   []string
	Labels  map[string]string
	Headers map[string]string
	Inner   struct{ Note string }
	Ptr     *string
	Nested  map[string]interface{}
	Keyed   map[string]string
}

func r106serCarriers(value string) map[string]interface{} {
	c := r106serCarrier{
		Notes: value, BaseURL: value, Lines: []string{"keep-me", value}, Labels: map[string]string{"note": value},
		Headers: map[string]string{"X-Trace": value}, Ptr: &value,
		Nested: map[string]interface{}{"note": value, "list": []interface{}{value}},
		Keyed:  map[string]string{value: "v"},
	}
	c.Inner.Note = value
	return map[string]interface{}{
		"struct": c,
		"ptr":    &c,
		"map": map[string]interface{}{
			"Notes": value, "BaseURL": value, "Lines": []string{"keep-me", value}, "Labels": map[string]string{"note": value},
			"Headers": map[string]string{"X-Trace": value}, "Nested": map[string]interface{}{"note": value, "list": []interface{}{value}},
			"Keyed": map[string]string{value: "v"}, "Inner": map[string]interface{}{"Note": value},
		},
	}
}

func r106serJSON(t *testing.T, cfg interface{}) string {
	t.Helper()
	b, err := json.Marshal(SerializableConfig(cfg))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// r107integFakeSecret joins a token prefix and body. Generated test fixture,
// not a credential. Built from parts so that no source literal matches a
// token pattern.
func r107integFakeSecret(prefix, body string) string { return prefix + body }

// GUARANTEED 2: a string that as a whole is a known secret shape never
// reaches the output, wherever it sits. secret is the part that must not
// appear.
func TestR106serGuaranteedSecretShapes(t *testing.T) {
	jwt := "eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.dBjftJeZ4CVPmB92K27uhbUJU1p1r_wW1gFWFOEjXk"
	for _, tc := range []struct{ value, secret string }{
		{jwt, "eyJzdWIi"},
		{r107integFakeSecret("sk-proj-", "FAKEefghijklmnopqrstuvwx123456"), "FAKEefghijklmnopqrstuvwx"},
		{r107integFakeSecret("sk-ant-", "api03-FAKEefghijklmnopqrstuvwxyz0123456789"), "FAKEefghijklmnopqrstuvwxyz"},
		{r107integFakeSecret("sk-", "1234567890FAKEefghijklmnop"), "1234567890FAKEefghij"},
		{"AKIAIOSFODNN7EXAMPLE", "IOSFODNN7EXAMPLE"},
		{"ASIAIOSFODNN7EXAMPLE", "IOSFODNN7EXAMPLE"},
		{r107integFakeSecret("ghp_", "FAKEefghijklmnopqrstuvwxyz0123456789"), "FAKEefghijklmnopqrstuvwxyz"},
		{r107integFakeSecret("gho_", "FAKEefghijklmnopqrstuvwxyz0123456789"), "FAKEefghijklmnopqrstuvwxyz"},
		{r107integFakeSecret("ghs_", "FAKEefghijklmnopqrstuvwxyz0123456789"), "FAKEefghijklmnopqrstuvwxyz"},
		{r107integFakeSecret("github_pat_", "11EXAMPLE0FAKEefghijklmnopqrstuvwxyz0123456789"), "FAKEefghijklmnopqrstuvwxyz"},
		{r107integFakeSecret("xoxb-", "1234567890-FAKEefghijklmnop"), "FAKEefghijklmnop"},
		{r107integFakeSecret("xoxp-", "1234567890-FAKEefghijklmnop"), "FAKEefghijklmnop"},
		{r107integFakeSecret("AIza", "SyA1234567890FAKEefghijklmnopqrstuvw"), "1234567890FAKEefghij"},
		{r107integFakeSecret("glpat-", "FAKEefghijklmnopqrstuvwx"), "FAKEefghijklmnopqrstuvwx"},
		{r107integFakeSecret("hf_", "FAKEefghijklmnopqrstuvwxyzABCDEFGH"), "FAKEefghijklmnopqrstuvwxyz"},
		{r107integFakeSecret("sk_live_", "FAKEefghijklmnop123456"), "FAKEefghijklmnop"},
		{r107integFakeSecret("rk_test_", "FAKEefghijklmnop123456"), "FAKEefghijklmnop"},
		{"-----BEGIN PRIVATE KEY-----\nMIIEvQIBADANBgkqhkiG9w0BAQEFAASC\n-----END PRIVATE KEY-----", "MIIEvQIBADANBgkq"},
		{"-----BEGIN RSA PRIVATE KEY-----\nMIIEowIBAAKCAQEA0123456789\n-----END RSA PRIVATE KEY-----", "MIIEowIBAAKC"},
		{"-----BEGIN CERTIFICATE-----\nMIIDdzCCAl+gAwIBAgIEAgAAuTANBg\n-----END CERTIFICATE-----", "MIIDdzCCAl"},
		{"Bearer " + jwt, "eyJzdWIi"},
		{"Bearer abcdef123456", "abcdef123456"},
		{"Bearer abcdefghijklmnopqrst", "abcdefghijklmnopqrst"},
		{"Bearer ABCDEFGHIJKLMNOPQRSTUVWX", "ABCDEFGHIJKLMNOPQRSTUVWX"},
		{"bearer abcdef123456", "abcdef123456"},
		{"BEARER abcdef123456", "abcdef123456"},
		{"Bearer\tabcdef123456", "abcdef123456"},
		{"Bearer   abcdef123456", "abcdef123456"},
		{"Basic dXNlcjpwYXNzd29yZA==", "dXNlcjpwYXNzd29yZA"},
		{"Basic abcdefghijklmnopqrstuvwx", "abcdefghijklmnopqrstuvwx"},
		{"Negotiate YIIBsgYGKwYBBQUCoIIBpjCCAaKgDTAL", "YIIBsgYGKwYBBQUC"},
		{"NTLM TlRMTVNTUAABAAAAB4IIAAAAAAAAAAAA", "TlRMTVNTUAAB"},
		{`Digest username="u", realm="r", nonce="n", response="resp0123456789"`, "resp0123456789"},
		{`Digest response="resp0123456789"`, "resp0123456789"},
		{"AWS4-HMAC-SHA256 Credential=AKIDEXAMPLE/20150830/us-east-1/iam/aws4_request, SignedHeaders=host, Signature=sig0123456789", "sig0123456789"},
		{"AWS4-HMAC-SHA256 Signature=sig0123456789", "sig0123456789"},
	} {
		for kind, cfg := range r106serCarriers(tc.value) {
			if out := r106serJSON(t, cfg); strings.Contains(out, tc.secret) {
				t.Errorf("%s: %q leaked %q: %s", kind, tc.value, tc.secret, out)
			}
		}
	}
}

// GUARANTEED 3: user info and credential parameters of any URL.
func TestR106serGuaranteedURLForms(t *testing.T) {
	for _, tc := range []struct{ value, secret string }{
		{"https://user:secretpw1@host/x", "secretpw1"},
		{"https://user:secretpw1@host/x", "user:"},
		{"https://onlyuser@host/x", "onlyuser"},
		{"https://:secretpw1@host/x", "secretpw1"},
		{"http://u:p@[::1]:8080/x", "u:p@"},
		{"postgres://u:secretpw1@db:5432/x", "secretpw1"},
		{"redis://:secretpw1@h:6379", "secretpw1"},
		{"amqp://guest:secretpw1@h//vhost", "secretpw1"},
		{"wss://u:secretpw1@h/ws", "secretpw1"},
		{"socks5://u:secretpw1@proxy:1080", "secretpw1"},
		{"ftp://u:secretpw1@h/f", "secretpw1"},
		{"HTTPS://u:secretpw1@HOST/x", "secretpw1"},
		{"https://user%40x:p%40ss@host/x", "p%40ss"},
		{"https://h/x?key=abcd1234", "abcd1234"},
		{"https://h/x?api_key=abcd1234", "abcd1234"},
		{"https://h/x?apikey=abcd1234", "abcd1234"},
		{"https://h/x?api-key=abcd1234", "abcd1234"},
		{"https://h/x?token=abcd1234", "abcd1234"},
		{"https://h/x?access_token=abcd1234", "abcd1234"},
		{"https://h/x?sig=abcd1234", "abcd1234"},
		{"https://h/x?signature=abcd1234", "abcd1234"},
		{"https://h/x?subscription-key=abcd1234", "abcd1234"},
		{"https://h/x?X-Amz-Signature=abcd1234", "abcd1234"},
		{"https://h/x?X-Amz-Security-Token=abcd1234", "abcd1234"},
		{"https://h/x?X-Amz-Credential=abcd1234", "abcd1234"},
		{"https://h/x?a=1&key=abcd1234&b=2", "abcd1234"},
		{"https://h/x?a=1;key=abcd1234", "abcd1234"},
		{"https://h/x?%6Bey=abcd1234", "abcd1234"},
		{"https://h/x?a=" + r107integFakeSecret("sk-", "FAKEefghijklmnopqrstuvwx"), "FAKEefghijklmnopqrstuvwx"},
		{"https://h/x;token=abcd1234/y", "abcd1234"},
		{"https://h/x#access_token=abcd1234", "abcd1234"},
		{"https://h/x#id_token=abcd1234&state=1", "abcd1234"},
		{"//user:secretpw1@host/x", "secretpw1"},
		{"//user@host", "user@"},
		{"//u:p@h", "u:p@"},
		{"//u:secretpw1@host:8080/path?q=1", "secretpw1"},
		{"see //u:secretpw1@host/x now", "secretpw1"},
		{"(//u:secretpw1@host)", "secretpw1"},
		{`"//u:secretpw1@host"`, "secretpw1"},
		{"url=//u:secretpw1@host/x", "secretpw1"},
		{"a,//u:secretpw1@host", "secretpw1"},
		{"a;//u:secretpw1@host", "secretpw1"},
		{"[//u:secretpw1@host]", "secretpw1"},
		{"<//u:secretpw1@host>", "secretpw1"},
		{"x\n//u:secretpw1@host", "secretpw1"},
		{"/v1/models?key=abcd1234", "abcd1234"},
		{"v1/models?token=abcd1234", "abcd1234"},
		{"/x?a=1&api_key=abcd1234", "abcd1234"},
		{"/x?sig=abcd1234&a=1", "abcd1234"},
		{"docs: https://u:secretpw1@host/x", "secretpw1"},
		{"MyBot/1.0 (+https://u:secretpw1@example.com/bot)", "secretpw1"},
		{"a https://h/x?key=abcd1234 b", "abcd1234"},
		{"<https://u:secretpw1@h>", "secretpw1"},
		{"[link](https://u:secretpw1@h/x)", "secretpw1"},
		{"see https://u:secretpw1@h/x, and https://other/y.", "secretpw1"},
		{"https://a.com https://u:secretpw1@b.com/x", "secretpw1"},
		{"https://a,https://u:secretpw1@b", "secretpw1"},
		{"https://a;https://u:secretpw1@b", "secretpw1"},
		{"https://a|https://u:secretpw1@b", "secretpw1"},
		{"https://a/r?to=https://u:secretpw1@b/x", "secretpw1"},
		{"https://a/r?to=https://b/x&token=abcd1234", "abcd1234"},
		{"https://a/r?to=https://b/x?key=abcd1234", "abcd1234"},
		{"https://a/r?to=//u:secretpw1@b/x", "secretpw1"},
		{"http://a.example/r?u=http://u:secretpw1@b&v=http://c", "secretpw1"},
		{`{"url":"https://u:secretpw1@h/x"}`, "secretpw1"},
		{`["//u:secretpw1@h"]`, "secretpw1"},
		{`{"a":{"b":["https://h/x?key=abcd1234"]}}`, "abcd1234"},
		{"see https://u:secretpw1@[::1/x now", "secretpw1"},
	} {
		for kind, cfg := range r106serCarriers(tc.value) {
			if out := r106serJSON(t, cfg); strings.Contains(out, tc.secret) {
				t.Errorf("%s: %q leaked %q: %s", kind, tc.value, tc.secret, out)
			}
		}
	}
}

// GUARANTEED 1: credential names (the config fields of every provider, their
// credential header and query names) as a struct field (Go name and json tag),
// a map key, a header and a query parameter.
func TestR106serGuaranteedCredentialNames(t *testing.T) {
	const secret = "zzsecretvaluezz"
	fieldNames := []string{
		"APIKey", "apiKey", "api_key", "AccessKeyID", "accessKeyId", "SecretAccessKey", "secretAccessKey", "SessionToken",
		"sessionToken", "AccessToken", "accessToken", "BearerToken", "bearerToken", "AuthToken", "authToken", "SecretKey",
		"secretKey", "SecretID", "secretId", "AccessKey", "accessKey", "AWSAccessKeyID", "AWSSecretAccessKey", "Authorization",
		"authorization", "AuthorizationToken", "authorizationToken", "Token", "token", "Password", "password", "ClientSecret",
		"client_secret", "PrivateKey", "private_key", "Credentials", "credentials", "RefreshToken", "refresh_token", "IDToken",
		"JWT", "Cookie", "Signature", "Sig", "SubscriptionKey", "FunctionKey", "HostKey", "AdminKey", "SharedKey", "MasterKey",
		"AppKey", "AuthKey", "Auth", "auth",
	}
	for _, name := range fieldNames {
		st := reflect.StructOf([]reflect.StructField{
			{Name: "F0", Type: reflect.TypeOf(""), Tag: reflect.StructTag(`json:"` + name + `"`)},
			{Name: "Keep", Type: reflect.TypeOf(""), Tag: `json:"keep"`},
		})
		sv := reflect.New(st).Elem()
		sv.Field(0).SetString(secret)
		sv.Field(1).SetString("kept")
		// Go name carries the credential name, no tag.
		goName := strings.ToUpper(name[:1]) + name[1:]
		if strings.ContainsAny(goName, "_") {
			goName = ""
		}
		carriers := map[string]interface{}{
			"json tag":   sv.Interface(),
			"map key":    map[string]interface{}{name: secret, "keep": "kept"},
			"nested":     map[string]interface{}{"o": map[string]interface{}{name: secret, "keep": "kept"}},
			"list":       map[string]interface{}{"o": []interface{}{map[string]interface{}{name: secret}}},
			"string map": map[string]interface{}{"m": map[string]string{name: secret}},
		}
		if goName != "" {
			st2 := reflect.StructOf([]reflect.StructField{{Name: goName, Type: reflect.TypeOf("")}})
			sv2 := reflect.New(st2).Elem()
			sv2.Field(0).SetString(secret)
			carriers["go name"] = sv2.Interface()
		}
		for kind, cfg := range carriers {
			if out := r106serJSON(t, cfg); strings.Contains(out, secret) {
				t.Errorf("name %q as %s leaked: %s", name, kind, out)
			}
		}
	}

	headerNames := []string{
		"Authorization", "authorization", "Proxy-Authorization", "X-Api-Key", "x-api-key", "Api-Key", "api-key", "X-Goog-Api-Key",
		"x-goog-api-key", "Cookie", "Set-Cookie", "x-tc-token", "X-Amz-Security-Token", "X-aws-ec2-metadata-token", "X-Key",
		"x-key", "xi-api-key", "x-hume-api-key", "x-gladia-key", "Ocp-Apim-Subscription-Key", "x-functions-key", "X-Auth-Token",
		"X-Api-Access-Key", "x-subscription-token", "cf-aig-authorization", "X-Secret", "X-Signature", "X-Custom-Api-Key", "Api-Token",
		"X-Custom-Token", "X-Provider-Key", "X-Authorization", "x-amz-auth",
	}
	for _, name := range headerNames {
		for kind, cfg := range map[string]interface{}{
			"Headers map": map[string]interface{}{"Headers": map[string]string{name: secret, "X-Trace": "kept"}},
			"headers key": map[string]interface{}{"headers": map[string]interface{}{name: secret}},
			"struct":      struct{ Headers map[string]string }{Headers: map[string]string{name: secret}},
			"nested struct": struct {
				In struct{ Headers map[string]string }
			}{In: struct{ Headers map[string]string }{Headers: map[string]string{name: secret}}},
			"plain map":    map[string]interface{}{"m": map[string]string{name: secret}},
			"list headers": map[string]interface{}{"Headers": []interface{}{map[string]string{name: secret}}},
		} {
			if out := r106serJSON(t, cfg); strings.Contains(out, secret) {
				t.Errorf("header %q as %s leaked: %s", name, kind, out)
			}
		}
	}

	queryNames := []string{"key", "api_key", "apiKey", "apikey", "api-key", "token", "access_token", "id_token", "sig", "signature",
		"subscription-key", "X-Amz-Signature", "X-Amz-Credential", "X-Amz-Security-Token", "password", "secret", "client_secret", "code_verifier_secret"}
	for _, name := range queryNames {
		for kind, cfg := range map[string]interface{}{
			"ChatQuery":      map[string]interface{}{"ChatQuery": map[string]string{name: secret, "api-version": "2024-10-21"}},
			"ResponsesQuery": struct{ ResponsesQuery map[string]string }{map[string]string{name: secret}},
			"Params":         map[string]interface{}{"params": map[string]interface{}{name: secret}},
			"QueryParams":    map[string]interface{}{"queryParams": map[string]string{name: secret}},
			"query string":   map[string]interface{}{"query": name + "=" + secret + "&a=1"},
		} {
			if out := r106serJSON(t, cfg); strings.Contains(out, secret) {
				t.Errorf("query %q as %s leaked: %s", name, kind, out)
			}
		}
	}
}

// r106serLossFields are the string-valued, non-credential fields of the
// built-in provider Config / settings structs (listed from pkg/providers) with
// realistic values.
var r106serLossFields = []struct {
	name   string
	values []string
}{
	{"BaseURL", []string{
		"https://api.openai.com/v1", "https://api.anthropic.com/v1/", "http://localhost:11434/v1", "https://api.example.com:8443/v1/",
		"https://my-resource.openai.azure.com/openai/deployments/gpt-4o", "https://my-resource.openai.azure.com/openai/v1",
		"https://us-central1-aiplatform.googleapis.com/v1/projects/my-proj/locations/us-central1/publishers/google",
		"https://bedrock-runtime.us-east-1.amazonaws.com", "https://gateway.ai.cloudflare.com/v1/0123456789abcdef/my-gw/openai",
		"https://api.together.xyz/v1", "https://generativelanguage.googleapis.com/v1beta", "https://proxy.internal/openai/",
		"https://api.example.com/v1?api-version=2024-10-21", "https://api.example.com/v1?deployment=gpt-4o&region=eu",
		"//proxy.internal/v1", "/v1", "http://[::1]:8080/v1", "https://api.example.com/path/with@sign/v1",
		"https://ai-gateway.vercel.sh/v1/ai", "https://openrouter.ai/api/v1", "https://api.deepseek.com",
	}},
	{"VideoBaseURL", []string{"https://api.example.com/video/v2"}},
	{"SpeechBaseURL", []string{"https://api.example.com/speech/v1"}},
	{"ImageBaseURL", []string{"https://api.example.com/images/v1"}},
	{"EmbeddingBaseURL", []string{"https://api.example.com/embeddings/v1"}},
	{"VodBaseURL", []string{"https://vod.example.com/"}},
	{"MaiBaseURL", []string{"https://mai.example.com/v1"}},
	{"CloudTTSBaseURL", []string{"https://texttospeech.googleapis.com/v1"}},
	{"ModelURL", []string{"https://api-inference.huggingface.co/models/meta-llama/Llama-3.1-8B-Instruct"}},
	{"Region", []string{"us-east-1", "eu-west-1", "us-central1", "global", "ap-southeast-2", "us-gov-west-1", "cn-north-1", "eastus2"}},
	{"Location", []string{"us-central1", "europe-west4", "global", "us"}},
	{"Project", []string{"my-project-123", "projects/my-proj", "proj_abc123", "my-company-ai-prod", "my_project"}},
	{"ProjectID", []string{"my-project-123", "proj_abc123def456"}},
	{"APIVersion", []string{"2024-10-21", "2025-04-01-preview", "v1beta", "v1", "2023-06-01", "v1alpha", "2024-02-15-preview"}},
	{"ResourceName", []string{"my-resource", "my-company-openai-eastus", "contoso", "res_01"}},
	{"DeploymentID", []string{"gpt-4o-prod", "my-deployment", "dep-0123456789"}},
	{"Organization", []string{"org-abc123XYZ789def456", "org_01H8X", "my-org"}},
	{"WorkspaceID", []string{"ws_0123456789", "my-workspace"}},
	{"TeamIDOrSlug", []string{"team_abc123xyz", "my-team"}},
	{"QuotaEntityID", []string{"entity-12345"}},
	{"SubAppID", []string{"1234567", "app-01"}},
	{"Profile", []string{"default", "my-sso-profile", "prod"}},
	{"SharedCredentialsFile", []string{"/home/user/.aws/credentials", "~/.aws/credentials", `C:\Users\me\.aws\credentials`}},
	{"CredentialsFile", []string{"/etc/gcp/service-account.json"}},
	{"UserAgentName", []string{"my-app", "my-app/1.2.3", "Acme Bot"}},
	{"UserAgentSuffix", []string{"my-app/1.2.3", "my-app/1.0 (+https://example.com/bot)", "my-app/1.0 (contact team@example.com)", "a b c"}},
	{"Name", []string{"openai", "azure.chat", "anthropic.messages", "my-provider", "google.generative-ai", "openai-compatible"}},
	{"ProviderName", []string{"openai", "azure-openai", "my-provider.chat", "Together AI"}},
	{"ChatProviderName", []string{"openai.chat"}},
	{"CompletionProviderName", []string{"openai.completion"}},
	{"ResponsesProviderName", []string{"openai.responses"}},
	{"ProviderOptionsName", []string{"openai", "openaiCompatible", "my-provider"}},
	{"ResponsesProviderOptionsName", []string{"openai"}},
	{"CompletionProviderOptionsName", []string{"openai"}},
	{"CacheControlProviderOptionsName", []string{"anthropic"}},
	{"MetadataKey", []string{"openai", "groq", "my-provider"}},
	{"CustomToolID", []string{"tool_01HXYZ", "my-tool"}},
	{"ChatCompletionsPath", []string{"/chat/completions", "/v1/chat/completions", "/openai/deployments/gpt-4o/chat/completions"}},
	{"APIKeyEnvVar", []string{"OPENAI_API_KEY", "ANTHROPIC_API_KEY", "MY_PROVIDER_API_KEY", "GOOGLE_GENERATIVE_AI_API_KEY"}},
	{"APIKeyDescription", []string{"OpenAI API key", "API key for My Provider"}},
	{"ModelID", []string{"gpt-4o", "claude-sonnet-4-5", "gemini-2.5-pro", "meta-llama/Llama-3.3-70B-Instruct-Turbo", "us.anthropic.claude-3-5-sonnet-20241022-v2:0",
		"accounts/fireworks/models/llama-v3p1-8b-instruct", "ft:gpt-4o-mini:acme:custom:abc123", "sk_model_v1", "pplx-embed-v1-4b", "xai-grok-2"}},
	{"AnthropicModelID", []string{"claude-sonnet-4-5"}},
	{"Kind", []string{"speech", "transcription"}},
	{"CredentialType", []string{"service_account", "authorized_user"}},
	{"AuthMethod", []string{"oidc", "api-key", "bearer"}},
	{"AuthMode", []string{"api-key", "oauth"}},
	{"AuthType", []string{"Bearer", "Basic", "none"}},
	{"AuthScheme", []string{"Bearer", "Basic", "Token"}},
	{"Language", []string{"en-US", "zh-Hans"}},
	{"Label", []string{"production", "Basic plan", "auth: none", "Password: at least 8 characters", "X-Cache-Key: user profile", "temperature=0.2, auth_mode=x"}},
	{"Description", []string{"Basic plan", "Token usage is metered", "Key features: fast, cheap", "see https://example.com/docs or mail team@example.com"}},
	{"Notes", []string{"https://example.com/a?b=c", "user@example.com", "10:30@home", "a:b@c", "// note for @team", "a//b@c"}},
}

// LOSS: a realistic value of every non-credential field of a built-in provider
// config survives, as a struct field (Go name and json tag) and as a map entry,
// at the top level and one level down.
func TestR106serLossFieldsSurvive(t *testing.T) {
	for _, f := range r106serLossFields {
		for _, v := range f.values {
			camel := strings.ToLower(f.name[:1]) + f.name[1:]
			st := reflect.StructOf([]reflect.StructField{{Name: f.name, Type: reflect.TypeOf("")}})
			sv := reflect.New(st).Elem()
			sv.Field(0).SetString(v)
			stTag := reflect.StructOf([]reflect.StructField{{Name: f.name, Type: reflect.TypeOf(""), Tag: reflect.StructTag(`json:"` + camel + `,omitempty"`)}})
			svTag := reflect.New(stTag).Elem()
			svTag.Field(0).SetString(v)
			ptr := v
			stPtr := reflect.StructOf([]reflect.StructField{{Name: f.name, Type: reflect.TypeOf(&ptr)}})
			svPtr := reflect.New(stPtr).Elem()
			svPtr.Field(0).Set(reflect.ValueOf(&ptr))
			for kind, cfg := range map[string]interface{}{
				"struct":          sv.Interface(),
				"struct tag":      svTag.Interface(),
				"struct ptr":      svPtr.Interface(),
				"map Go name":     map[string]interface{}{f.name: v},
				"map camel":       map[string]interface{}{camel: v},
				"map string":      map[string]string{f.name: v},
				"nested map":      map[string]interface{}{"inner": map[string]interface{}{f.name: v}},
				"nested struct":   map[string]interface{}{"inner": sv.Interface()},
				"list of structs": map[string]interface{}{"inner": []interface{}{sv.Interface()}},
			} {
				got := SerializableConfig(cfg)
				if !strings.Contains(r106serJSON(t, cfg), strings.ReplaceAll(strings.ReplaceAll(strings.ReplaceAll(jsonEscapeForTest(v), "<", `\u003c`), ">", `\u003e`), "&", `\u0026`)) {
					t.Errorf("%s=%q as %s was dropped or changed: %v", f.name, v, kind, got)
				}
			}
		}
	}
}

func jsonEscapeForTest(s string) string {
	b, _ := json.Marshal(s)
	return strings.Trim(string(b), `"`)
}

// LOSS: non-credential headers with realistic values survive in a Headers
// map, as a struct field and as a map entry.
func TestR106serLossHeadersSurvive(t *testing.T) {
	headers := map[string]string{
		"User-Agent":                "Acme support bot (https://example.com/bot, contact team@example.com)",
		"X-Request-Id":              "7f0b6c1e-5a2d-4b9e-9d34-0c1f2a3b4c5d",
		"X-Trace":                   "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01",
		"traceparent":               "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01",
		"Content-Type":              "application/json",
		"Accept":                    "application/json, text/event-stream",
		"Accept-Language":           "en-US,en;q=0.9",
		"Cache-Control":             "no-cache",
		"OpenAI-Organization":       "org-abc123XYZ789def456",
		"OpenAI-Project":            "proj_abc123def456",
		"OpenAI-Beta":               "assistants=v2",
		"anthropic-version":         "2023-06-01",
		"anthropic-beta":            "tools-2024-04-04,prompt-caching-2024-07-31,computer-use-2025-01-24",
		"HTTP-Referer":              "https://myapp.example.com",
		"X-Title":                   "My App",
		"X-Custom-Tenant":           "tenant-42",
		"x-goog-user-project":       "my-proj",
		"x-goog-api-client":         "gl-go/1.22 go-ai/0.6.0",
		"x-ms-client-request-id":    "0a1b2c3d-4e5f-6789-abcd-ef0123456789",
		"x-amzn-bedrock-trace":      "ENABLED",
		"x-vercel-ai-gateway-team":  "team_abc123xyz",
		"ai-gateway-auth-method":    "api-key",
		"ai-o11y-environment":       "production",
		"ai-o11y-project-id":        "prj_abc123",
		"Idempotency-Key":           "a1b2c3d4",
		"X-Forwarded-For":           "203.0.113.7, 198.51.100.2",
		"Referer":                   "https://example.com/page?id=1",
		"X-Stainless-Lang":          "go",
		"X-Client-Version":          "1.2.3",
		"X-Feature-Flags":           "a=1,b=2",
		"X-Request-Source":          "workflow:step-3",
		"Via":                       "1.1 proxy.internal (squid/5.7)",
		"Origin":                    "https://example.com",
		"Host":                      "api.example.com:8443",
		"X-Environment":             "staging",
		"X-Correlation-Id":          "corr-123",
		"X-Api-Version":             "2024-10-21",
		"OpenAI-Safety-Identifier":  "user-hash-123",
		"x-portkey-config":          "pc-abc-123",
		"Helicone-Property-Session": "session-7",
		"X-Billing-Account":         "acct-77",
	}
	type cfg struct {
		BaseURL string            `json:"baseURL,omitempty"`
		Headers map[string]string `json:"headers,omitempty"`
	}
	for name, value := range headers {
		one := map[string]string{name: value}
		for kind, c := range map[string]interface{}{
			"struct":    cfg{BaseURL: "https://x.example/v1", Headers: one},
			"map":       map[string]interface{}{"Headers": one},
			"map lower": map[string]interface{}{"headers": one},
			"nested":    map[string]interface{}{"in": cfg{Headers: one}},
		} {
			if !strings.Contains(r106serJSON(t, c), jsonEscapeForTest(value)) {
				t.Errorf("header %q=%q as %s was dropped: %s", name, value, kind, r106serJSON(t, c))
			}
		}
	}
}

// r106serOldDecisionJSONValue is decisionJSONValue as it was before the cycle
// guard (4f4eb4625), kept to compare acyclic input.
func r106serOldDecisionJSONValue(value interface{}) (interface{}, bool) {
	switch value.(type) {
	case nil, string, bool, float64, []interface{}, map[string]interface{}, []byte:
		return value, false
	}
	rv := reflect.ValueOf(value)
	switch rv.Kind() {
	case reflect.Slice, reflect.Array:
		if rv.Kind() == reflect.Slice && rv.IsNil() {
			return nil, true
		}
		out := make([]interface{}, rv.Len())
		for i := range out {
			out[i], _ = r106serOldDecisionJSONValue(rv.Index(i).Interface())
		}
		return out, true
	case reflect.Map:
		if rv.Type().Key().Kind() != reflect.String {
			return value, false
		}
		if rv.IsNil() {
			return nil, true
		}
		out := make(map[string]interface{}, rv.Len())
		iter := rv.MapRange()
		for iter.Next() {
			out[iter.Key().String()], _ = r106serOldDecisionJSONValue(iter.Value().Interface())
		}
		return out, true
	case reflect.String:
		return rv.String(), true
	case reflect.Bool:
		return rv.Bool(), true
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return rv.Int(), true
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return rv.Uint(), true
	case reflect.Float32, reflect.Float64:
		return rv.Float(), true
	}
	return value, false
}

type r106serNamedList []string
type r106serNamedMap map[string]r106serNamedList

// Acyclic input converts exactly as before, including a value shared twice
// (never reported as a cycle), sub-slices of one array, typed nil and empty
// containers.
func TestR106serDecisionJSONValueAcyclicUnchanged(t *testing.T) {
	shared := r106serNamedList{"s", "t"}
	backing := []string{"a", "b", "c", "d"}
	deep := [][]string{{"x"}}
	for i := 0; i < 50; i++ {
		deep = [][]string{{"x"}, deep[0]}
	}
	var nilList r106serNamedList
	var nilMap r106serNamedMap
	for name, v := range map[string]interface{}{
		"shared twice":       []r106serNamedList{shared, shared},
		"shared in map":      r106serNamedMap{"a": shared, "b": shared},
		"sub-slices":         [][]string{backing[:2], backing[:3], backing, backing[1:]},
		"same ptr diff len":  [][]string{backing[:1], backing[:2]},
		"typed nil":          nilList,
		"typed nil map":      nilMap,
		"nil inside":         []r106serNamedList{nil, {}},
		"empty":              []string{},
		"empty map":          map[string]string{},
		"array":              [2]string{"a", "b"},
		"numbers":            []int{1, 2},
		"bools":              []bool{true},
		"named map":          r106serNamedMap{"k": {"v"}},
		"mixed":              []interface{}{shared, []string{"q"}, map[string]int{"n": 1}},
		"int key map":        map[int]string{1: "a"},
		"struct":             struct{ A int }{1},
		"pointer":            &shared,
		"deep":               deep,
		"bytes":              []byte("abc"),
		"map of shared maps": map[string]map[string]string{"a": {"k": "v"}, "b": {"k": "v"}},
	} {
		wantV, wantOK := r106serOldDecisionJSONValue(v)
		gotV, gotOK := decisionJSONValue(v, cycleguardNewForTest())
		if wantOK != gotOK || !reflect.DeepEqual(wantV, gotV) {
			t.Errorf("%s: old (%v, %v) new (%v, %v)", name, wantV, wantOK, gotV, gotOK)
		}
	}
	// The exported entry converts a question the same way.
	q := map[string]DecisionQuestion{"q": {Instructions: []string{"a"}, Criteria: r106serNamedMap{"k": shared}}}
	got := DecisionQuestionsJSON(q)
	if !reflect.DeepEqual(got["q"].Instructions, []interface{}{"a"}) {
		t.Fatalf("got %v", got["q"].Instructions)
	}
}

// pairValueLooksLikeToken: acyclic lists as before, a list shared twice read
// twice, and the guard state is per call (a second call starts empty).
func TestR106serPairValueGuardPairedAndPerCall(t *testing.T) {
	inner := []interface{}{"id"}
	list := []interface{}{inner, inner, []interface{}{inner}}
	for i := 0; i < 3; i++ {
		if pairValueLooksLikeToken(list, cycleguardNewForTest()) {
			t.Fatal("plain words are settings")
		}
	}
	p := cycleguardNewForTest()
	for i := 0; i < 3; i++ {
		if pairValueLooksLikeToken(list, p) {
			t.Fatal("a reused path must be empty after each walk (Leave paired)")
		}
	}
	if p.Depth() != 0 {
		t.Fatalf("path not empty after the walk: %d", p.Depth())
	}
	tok := []interface{}{inner, "abcdef123456"}
	if !pairValueLooksLikeToken(tok, p) || p.Depth() != 0 {
		t.Fatalf("token after shared sibling: depth %d", p.Depth())
	}
}

func cycleguardNewForTest() *cycleguard.Path { return cycleguard.New() }
