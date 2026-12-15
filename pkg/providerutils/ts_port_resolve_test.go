package providerutils_test

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"testing"

	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
)

// TS Resolvable<T> (value | promise | function | async function) is, for
// request headers, the Go provider client: Config.Headers is the plain value
// and Config.HeadersFunc is the function, called for every request (resolve.ts
// is used by providers as `resolve(config.headers)`). Go has no promises, so
// the TS promise and async-function spellings are the function spelling.

func tsPortResolveClient(tr http.RoundTripper, cfg internalhttp.Config) *internalhttp.Client {
	cfg.BaseURL = "https://api.example.test"
	cfg.HTTPClient = &http.Client{Transport: tr}
	return internalhttp.NewClient(cfg)
}

// TS: packages/provider-utils/src/resolve.test.ts :: resolve > resolve headers > should resolve header objects
func TestTSPortResolveHeaderObjects(t *testing.T) {
	tr := &tsPortDLTransport{routes: []tsPortDLRoute{tsPortJSONOKRoute()}}
	client := tsPortResolveClient(tr, internalhttp.Config{Headers: map[string]string{"Content-Type": "application/json"}})
	if _, err := client.Get(context.Background(), "/x"); err != nil {
		t.Fatal(err)
	}
	if got := tr.requests()[0].Header.Get("Content-Type"); got != "application/json" {
		t.Fatalf("Content-Type = %q, want application/json", got)
	}
}

// TS: packages/provider-utils/src/resolve.test.ts :: resolve > resolve headers > should resolve header functions
func TestTSPortResolveHeaderFunctions(t *testing.T) {
	tr := &tsPortDLTransport{routes: []tsPortDLRoute{tsPortJSONOKRoute()}}
	client := tsPortResolveClient(tr, internalhttp.Config{HeadersFunc: func() (map[string]string, error) {
		return map[string]string{"Authorization": "Bearer token"}, nil
	}})
	if _, err := client.Get(context.Background(), "/x"); err != nil {
		t.Fatal(err)
	}
	if got := tr.requests()[0].Header.Get("Authorization"); got != "Bearer token" {
		t.Fatalf("Authorization = %q, want Bearer token", got)
	}
}

// TS: packages/provider-utils/src/resolve.test.ts :: resolve > resolve headers > should call async header functions each time when resolved multiple times
func TestTSPortResolveHeaderFunctionsCalledEachTime(t *testing.T) {
	tr := &tsPortDLTransport{routes: []tsPortDLRoute{tsPortJSONOKRoute(), tsPortJSONOKRoute(), tsPortJSONOKRoute()}}
	counter := 0
	client := tsPortResolveClient(tr, internalhttp.Config{HeadersFunc: func() (map[string]string, error) {
		counter++
		return map[string]string{"X-Request-Number": strconv.Itoa(counter)}, nil
	}})
	for i := 1; i <= 3; i++ {
		if _, err := client.Get(context.Background(), "/x"); err != nil {
			t.Fatal(err)
		}
		if got := tr.requests()[i-1].Header.Get("X-Request-Number"); got != strconv.Itoa(i) {
			t.Fatalf("request %d: X-Request-Number = %q, want %d", i, got, i)
		}
	}
}

// TS: packages/provider-utils/src/resolve.test.ts :: resolve > should handle async function rejections
func TestTSPortResolveFunctionRejection(t *testing.T) {
	tr := &tsPortDLTransport{routes: []tsPortDLRoute{tsPortJSONOKRoute()}}
	boom := errors.New("async error")
	client := tsPortResolveClient(tr, internalhttp.Config{HeadersFunc: func() (map[string]string, error) { return nil, boom }})
	_, err := client.Get(context.Background(), "/x")
	if !errors.Is(err, boom) {
		t.Fatalf("error = %v, want the function's error", err)
	}
	if got := tr.requested(); len(got) != 0 {
		t.Fatalf("requested = %v, want no request after the header function failed", got)
	}
}
