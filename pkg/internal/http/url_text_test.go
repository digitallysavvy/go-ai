package http

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// The text of a connection error is "Cannot connect to API: <cause>", as TS
// handleFetchError writes it: the request URL with its query, fragment or
// userinfo never reaches Error(). The URL stays available to errors.As
// (*url.Error).

const urlTextQuery = "key=q-marker-7"

func urlTextAssertClean(t *testing.T, what, text string) {
	t.Helper()
	for _, bad := range []string{"q-marker-7", "key=", "frag-marker", "u-marker", "p-marker"} {
		if strings.Contains(text, bad) {
			t.Fatalf("%s text %q contains %q", what, text, bad)
		}
	}
}

func urlTextRefusedAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skipf("no loopback listener: %v", err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	return addr
}

func TestURLTextConnectionErrorNamesNoURL(t *testing.T) {
	addr := urlTextRefusedAddr(t)
	for _, mode := range []string{"Do", "DoStream"} {
		t.Run(mode, func(t *testing.T) {
			client := NewClient(Config{BaseURL: "http://u-marker:p-marker@" + addr + "/v1", HTTPClient: &http.Client{Transport: &http.Transport{}}})
			req := Request{Method: http.MethodGet, Path: "/models?" + urlTextQuery + "#frag-marker"}
			var err error
			if mode == "Do" {
				_, err = client.Do(context.Background(), req)
			} else {
				var resp *http.Response
				resp, err = client.DoStream(context.Background(), req)
				if resp != nil {
					_ = resp.Body.Close()
				}
			}
			if err == nil {
				t.Fatal("err = nil, want the refused connection")
			}
			text := err.Error()
			urlTextAssertClean(t, "connection error", text)
			var uerr *url.Error
			if !errors.As(err, &uerr) || !strings.Contains(uerr.URL, urlTextQuery) {
				t.Fatalf("errors.As(*url.Error) = %v, want the full request URL kept in the chain", uerr)
			}
			if want := "Cannot connect to API: " + uerr.Err.Error(); text != want {
				t.Fatalf("text = %q, want %q", text, want)
			}
		})
	}
}

func TestURLTextQueryParamsNeverInConnectionErrorText(t *testing.T) {
	addr := urlTextRefusedAddr(t)
	client := NewClient(Config{BaseURL: "http://" + addr, HTTPClient: &http.Client{Transport: &http.Transport{}}})
	_, err := client.Do(context.Background(), Request{Method: http.MethodGet, Path: "/v1/models", Query: map[string]string{"key": "q-marker-7"}})
	if err == nil {
		t.Fatal("err = nil, want the refused connection")
	}
	urlTextAssertClean(t, "connection error", err.Error())
}
