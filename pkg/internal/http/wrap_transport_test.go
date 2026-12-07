package http

import (
	stdhttp "net/http"
	"net/http/cookiejar"
	"testing"
	"time"
)

type wrapTestRT struct{ base stdhttp.RoundTripper }

func (w wrapTestRT) RoundTrip(req *stdhttp.Request) (*stdhttp.Response, error) {
	return w.base.RoundTrip(req)
}

func TestWrapTransportNilBaseInheritsDefaultHTTPClient(t *testing.T) {
	var seenBase stdhttp.RoundTripper
	wrapped := WrapTransport(nil, func(base stdhttp.RoundTripper) stdhttp.RoundTripper {
		seenBase = base
		return wrapTestRT{base: base}
	})
	if seenBase != DefaultHTTPClient.Transport {
		t.Fatalf("base transport = %T, want DefaultHTTPClient.Transport", seenBase)
	}
	tr, ok := seenBase.(*stdhttp.Transport)
	if !ok || tr.ResponseHeaderTimeout != 5*time.Minute {
		t.Fatalf("ResponseHeaderTimeout = %v, want 5m", tr.ResponseHeaderTimeout)
	}
	if wrapped == DefaultHTTPClient {
		t.Fatal("WrapTransport returned DefaultHTTPClient instead of a copy")
	}
}

func TestWrapTransportPreservesCallerClientFieldsWithoutMutatingCaller(t *testing.T) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	checkRedirect := func(*stdhttp.Request, []*stdhttp.Request) error { return stdhttp.ErrUseLastResponse }
	callerRT := wrapTestRT{}
	caller := &stdhttp.Client{
		Timeout:       17 * time.Second,
		Jar:           jar,
		CheckRedirect: checkRedirect,
		Transport:     callerRT,
	}

	var seenBase stdhttp.RoundTripper
	wrapped := WrapTransport(caller, func(base stdhttp.RoundTripper) stdhttp.RoundTripper {
		seenBase = base
		return wrapTestRT{base: base}
	})

	if seenBase != callerRT {
		t.Fatal("WrapTransport did not pass caller.Transport to wrap")
	}
	if caller.Transport != callerRT {
		t.Fatal("WrapTransport mutated caller.Transport")
	}
	if wrapped.Timeout != 17*time.Second {
		t.Fatalf("Timeout = %v, want 17s", wrapped.Timeout)
	}
	if wrapped.Jar != jar {
		t.Fatal("Jar was dropped")
	}
	if wrapped.CheckRedirect == nil {
		t.Fatal("CheckRedirect was dropped")
	}
}
