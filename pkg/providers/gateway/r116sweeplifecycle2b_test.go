package gateway

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Round 116, slice sweep-lifecycle2b: gateway.Provider.GetAvailableModels runs
// the metadata fetch on its own goroutine. A caller function that panics there
// (every func-typed Config field is made to panic, found by reflection, each in
// a child process) must not end the process and must not hand the waiter a nil
// result with a nil error.

func r116gwServer(calls *atomic.Int32, fail func(n int) bool) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := int(calls.Add(1))
		if fail != nil && fail(n) {
			http.Error(w, `{"error":{"message":"boom","type":"internal_server_error"}}`, 500)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"models":[]}`))
	}))
}

func TestR116Sweep2bGatewayMetadataPanicChild(t *testing.T) {
	field := os.Getenv("R116_GW_FIELD")
	if field == "" {
		t.Skip("child of TestR116Sweep2bGatewayMetadataPanic")
	}
	var calls atomic.Int32
	srv := r116gwServer(&calls, nil)
	defer srv.Close()
	cfg := Config{BaseURL: srv.URL, APIKey: "k"}
	if field == "APIKeyFunc" {
		cfg.APIKey = ""
	}
	f := reflect.ValueOf(&cfg).Elem().FieldByName(field)
	f.Set(reflect.MakeFunc(f.Type(), func([]reflect.Value) []reflect.Value { panic("r116 callback panic: " + field) }))
	p, err := New(cfg)
	if err != nil {
		fmt.Println("R116-OK constructor error:", err)
		return
	}
	type res struct {
		meta *MetadataResponse
		err  error
	}
	ch := make(chan res, 1)
	go func() {
		defer func() {
			if r := recover(); r != nil {
				ch <- res{nil, fmt.Errorf("recovered in caller: %v", r)}
			}
		}()
		m, err := p.GetAvailableModels(context.Background())
		ch <- res{m, err}
	}()
	select {
	case r := <-ch:
		if r.meta == nil && r.err == nil {
			fmt.Println("R116-NILNIL a waiter got a nil result with a nil error")
			os.Exit(5)
		}
		fmt.Println("R116-OK", r.err)
	case <-time.After(10 * time.Second):
		fmt.Println("R116-HANG")
		os.Exit(3)
	}
}

func TestR116Sweep2bGatewayMetadataPanic(t *testing.T) {
	if testing.Short() {
		t.Skip("child processes")
	}
	var fields []string
	ct := reflect.TypeOf(Config{})
	for i := 0; i < ct.NumField(); i++ {
		if f := ct.Field(i); f.Type.Kind() == reflect.Func {
			fields = append(fields, f.Name)
		}
	}
	if len(fields) == 0 {
		t.Fatal("no func fields found: the reflection walk is broken")
	}
	for _, name := range fields {
		name := name
		t.Run(name, func(t *testing.T) {
			cmd := exec.Command(os.Args[0], "-test.run=^TestR116Sweep2bGatewayMetadataPanicChild$", "-test.v")
			cmd.Env = append(os.Environ(), "R116_GW_FIELD="+name)
			out, err := cmd.CombinedOutput()
			if err != nil || !strings.Contains(string(out), "R116-OK") {
				tail := string(out)
				if len(tail) > 1500 {
					tail = tail[:1500]
				}
				t.Fatalf("child failed (%v):\n%s", err, tail)
			}
		})
	}
}

func TestR116Sweep2bGatewayMetadataExits(t *testing.T) {
	t.Run("first-caller-cancels-fetch-completes-and-serves-the-next", func(t *testing.T) {
		var calls atomic.Int32
		release := make(chan struct{})
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			<-release
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"models":[]}`))
		}))
		defer srv.Close()
		p, err := New(Config{BaseURL: srv.URL, APIKey: "k"})
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() { _, err := p.GetAvailableModels(ctx); done <- err }()
		deadline := time.Now().Add(3 * time.Second)
		for calls.Load() == 0 && time.Now().Before(deadline) {
			time.Sleep(2 * time.Millisecond)
		}
		cancel()
		select {
		case err := <-done:
			if err == nil {
				t.Error("cancelled caller got a result")
			}
		case <-time.After(3 * time.Second):
			t.Fatal("a cancelled waiter stayed blocked on the fetch")
		}
		close(release)
		m, err := p.GetAvailableModels(context.Background())
		if err != nil || m == nil {
			t.Fatalf("next call = %v %v", m, err)
		}
		if calls.Load() != 1 {
			t.Errorf("fetches = %d, want 1 (the in-flight fetch must be shared)", calls.Load())
		}
	})
	t.Run("failed-fetch-is-retried-after-the-refresh-window", func(t *testing.T) {
		var calls atomic.Int32
		srv := r116gwServer(&calls, func(n int) bool { return n == 1 })
		defer srv.Close()
		p, err := New(Config{BaseURL: srv.URL, APIKey: "k", MetadataCacheRefreshMillis: 20})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := p.GetAvailableModels(context.Background()); err == nil {
			t.Fatal("the failing fetch returned no error")
		}
		time.Sleep(60 * time.Millisecond)
		if m, err := p.GetAvailableModels(context.Background()); err != nil || m == nil {
			t.Fatalf("after the refresh window: %v %v (a failure must not stick)", m, err)
		}
	})
}
