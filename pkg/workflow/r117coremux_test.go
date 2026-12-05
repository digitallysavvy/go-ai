package workflow

import (
	"bufio"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// Contract: a live Resume reader sees every event of the run, in order,
// exactly once, even when it reads slower than the run produces (the
// watcher buffer is 16): a run of 200 events produced in a burst.
func TestR117coreMuxSlowReaderSeesEveryEvent(t *testing.T) {
	mux := &WorkflowRunMultiplexer{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mux.Resume("run1").ServeHTTP(w, r)
	}))
	defer srv.Close()
	mux.getOrCreate("run1")
	respCh := make(chan *http.Response, 1)
	go func() {
		resp, err := http.Get(srv.URL + "/?runId=run1")
		if err != nil {
			t.Error(err)
			respCh <- nil
			return
		}
		respCh <- resp
	}()
	// wait until the watcher is registered
	for i := 0; i < 200; i++ {
		rs := mux.getOrCreate("run1")
		rs.mu.Lock()
		n := len(rs.watchers)
		rs.mu.Unlock()
		if n == 1 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	const total = 200
	go func() {
		for i := 0; i < total; i++ {
			mux.appendEvent("run1", "progress", fmt.Sprintf(`{"i":%d}`, i))
		}
		mux.finish("run1")
	}()
	resp := <-respCh
	if resp == nil {
		return
	}
	defer func() { _ = resp.Body.Close() }()
	sc := bufio.NewScanner(resp.Body)
	var got []string
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "data: {\"i\":") {
			got = append(got, line)
			time.Sleep(2 * time.Millisecond) // a slow reader
		}
	}
	if len(got) != total {
		t.Fatalf("slow live reader saw %d of %d events", len(got), total)
	}
}
