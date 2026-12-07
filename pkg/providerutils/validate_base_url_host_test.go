package providerutils

import (
	"errors"
	"strings"
	"testing"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

func TestValidateBaseURLHostTable(t *testing.T) {
	accept := []string{
		"", "   ", // empty / whitespace: ValidateBaseURL's concern
		"https://api.example.com/v1", "http://localhost:8080/v1", "http://127.0.0.1:8080", "http://[::1]:8080/v1", "HTTPS://API.EXAMPLE.COM",
		"unix:///run/api.sock", "unix:/run/api.sock", "unix://run/api.sock", "custom://tunnel/v1", // any other scheme passes through
	}
	for _, v := range accept {
		if err := ValidateBaseURLHost(v); err != nil {
			t.Errorf("%q: unexpected error %v", v, err)
		}
	}
	const noHost = "baseURL must be an absolute URL that names a host (for example https://api.example.com/v1)"
	reject := map[string]string{
		"//": noHost, "https://": noHost, "http://": noHost, "https:///v1": noHost, "https://:8080/v1": noHost, "http://:8080/v1": noHost,
		"/": noHost, "api.example.com/v1": noHost,
		"localhost:11434": noHost, "localhost:8080/v1": noHost, // host:port read as a scheme (opaque)
		"127.0.0.1:8080/v1": "Invalid URL", "https://api example.com/v1": "Invalid URL",
		"http://[fe80::1%en0]:8080/v1": "Invalid URL", "http://[::1": "Invalid URL",
	}
	for v, want := range reject {
		err := ValidateBaseURLHost(v)
		var iae *providererrors.InvalidArgumentError
		if !errors.As(err, &iae) || iae.Field != "baseURL" || iae.Message != want {
			t.Errorf("%q: err = %v, want an InvalidArgumentError on baseURL with message %q", v, err, want)
		}
	}
	if err := CheckBaseURL("   "); err == nil || !strings.Contains(err.Error(), "non-empty") {
		t.Errorf("CheckBaseURL(whitespace) = %v", err)
	}
}
