package provider

import (
	"reflect"
	"strings"
	"testing"
)

// The 86 credential-like field names of the round-116 probe, each with the
// verdict decided for it: true = the value is dropped from SerializableConfig.
// 42 of them survived before the word rule of pkg/internal/credname.
var r116crprovNameVerdicts = []struct {
	name   string
	secret bool
	why    string
}{
	{"APIKey", true, ""}, {"ApiKey", true, ""}, {"Token", true, ""}, {"AccessToken", true, ""}, {"RefreshToken", true, ""},
	{"IDToken", true, ""}, {"BearerToken", true, ""}, {"Bearer", true, ""}, {"Secret", true, ""}, {"ClientSecret", true, ""},
	{"Password", true, ""}, {"Passwd", true, ""}, {"Pwd", true, ""}, {"Passphrase", true, ""}, {"Pass", true, ""},
	{"Credentials", true, ""}, {"Credential", true, ""}, {"Cred", true, ""}, {"Cookie", true, ""}, {"Cookies", true, ""},
	{"SessionID", true, "a session id is a bearer credential"}, {"Session", true, "a session object carries its credentials"},
	{"SessionToken", true, ""}, {"JWT", true, ""}, {"Jwt", true, ""}, {"PrivateKey", true, ""}, {"PrivKey", true, ""},
	{"SecretKey", true, ""}, {"SecretAccessKey", true, ""}, {"AccessKeyID", true, ""}, {"AccessKey", true, ""},
	{"SigningKey", true, ""}, {"SigningSecret", true, ""}, {"Signature", true, ""}, {"Sig", true, ""}, {"SAS", true, ""},
	{"SASToken", true, ""}, {"SharedAccessKey", true, ""}, {"ConnectionString", true, "carries the password"}, {"DSN", true, "carries the password"},
	{"DatabaseURL", true, "often carries the password"}, {"AuthHeader", true, ""}, {"Authorization", true, ""}, {"XAPIKey", true, ""},
	{"Key", true, "a bare Key field"}, {"PSK", true, ""}, {"PIN", true, ""}, {"OTP", true, ""},
	{"Seed", false, "a sampling seed is a setting"}, {"Nonce", false, "public by definition"}, {"Salt", true, ""},
	{"WebhookSecret", true, ""}, {"WebhookURL", true, "a webhook URL is the secret"}, {"Endpoint", false, ""}, {"BaseURL", false, ""},
	{"ProxyURL", false, "user info in the URL is scrubbed by the value rule"}, {"URL", false, ""}, {"Pat", true, ""}, {"PAT", true, ""},
	{"Oauth", true, ""}, {"OAuthToken", true, ""}, {"Bearer2", true, ""}, {"Licence", false, "a licence name or text; LicenseKey is the credential"},
	{"License", false, "a licence name or text; LicenseKey is the credential"}, {"LicenseKey", true, ""}, {"Cert", false, "public"},
	{"PEM", true, "PEM blocks hold private keys"}, {"Certificate", false, "public"}, {"KeyFile", false, "a path"}, {"Keyring", false, ""},
	{"Vault", false, "a name"}, {"Auth", true, ""}, {"AuthToken", true, ""}, {"Apikey", true, ""}, {"APIToken", true, ""},
	{"ServiceAccount", false, "an account name"}, {"ServiceAccountJSON", true, "holds the private key"},
	{"GoogleAuthOptions", false, "a container: its members are judged one by one"}, {"Headers", false, "a container"},
	{"HTTPHeaders", false, "a container"}, {"ExtraHeaders", false, "a container"}, {"QueryParams", false, "a container"},
	{"Params", false, "a container"}, {"Env", false, "a container"}, {"Environment", false, "a name"}, {"EnvVars", false, "a container"},
	// counts, limits and file names stay
	{"MaxTokens", false, "a limit"}, {"BudgetTokens", false, "a count"}, {"TokenCount", false, "a count"}, {"APIKeyEnvVar", false, "a name"},
	{"SharedCredentialsFile", false, "a path"}, {"SortKey", false, "not a credential"}, {"CacheKey", false, "not a credential"},
	{"IdempotencyKey", false, "not a credential"},
}

func TestR116crprovSerializableConfigCredentialNames(t *testing.T) {
	if len(r116crprovNameVerdicts) < 86 {
		t.Fatalf("the probe has 86 names, got %d", len(r116crprovNameVerdicts))
	}
	fields := make([]reflect.StructField, 0, len(r116crprovNameVerdicts))
	for _, c := range r116crprovNameVerdicts {
		fields = append(fields, reflect.StructField{Name: c.name, Type: reflect.TypeOf(""),
			Tag: reflect.StructTag(`json:"` + strings.ToLower(c.name[:1]) + c.name[1:] + `"`)})
	}
	v := reflect.New(reflect.StructOf(fields)).Elem()
	for i, c := range r116crprovNameVerdicts {
		v.Field(i).SetString("plain-value-" + c.name)
	}
	out := SerializableConfig(v.Interface())
	for _, c := range r116crprovNameVerdicts {
		key := strings.ToLower(c.name[:1]) + c.name[1:]
		_, kept := out[key]
		if c.secret && kept {
			t.Errorf("%s: a credential survived serialization", c.name)
		}
		if !c.secret && !kept {
			t.Errorf("%s: dropped although it is not a credential (%s)", c.name, c.why)
		}
	}
}
