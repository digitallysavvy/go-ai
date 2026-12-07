package tsfixture

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// TestWireServerOnServedCountsAnsweredRequests pins the hook the replay uses
// to abort a call at the point the TS test aborted its signal: f runs once
// per answered request, after the answer, with the running count.
func TestWireServerOnServedCountsAnsweredRequests(t *testing.T) {
	srv := NewWireServer(WireTest{})
	defer srv.Close()
	var got []int
	srv.OnServed(func(n int) { got = append(got, n) })
	for i := 0; i < 3; i++ {
		resp, err := http.Get(srv.URL + "/anything")
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
	}
	if fmt.Sprint(got) != "[1 2 3]" {
		t.Fatalf("OnServed counts = %v, want [1 2 3]", got)
	}
}

// TestWireAbortDiff pins what a call aborted by the replay must do: fail,
// because of the cancel (not the call timeout), with an error that wraps
// context.Canceled.
func TestWireAbortDiff(t *testing.T) {
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	timedOut, cancel2 := context.WithTimeout(context.Background(), 0)
	defer cancel2()
	<-timedOut.Done()
	wrapped := fmt.Errorf("Get http://x: %w", context.Canceled)
	for _, tc := range []struct {
		name string
		ctx  context.Context
		err  error
		want string // substring of the single diff, "" for none
	}{
		{"canceled and wrapped", canceled, wrapped, ""},
		{"returned a result", canceled, nil, "returned a result"},
		{"ran into the timeout", timedOut, context.DeadlineExceeded, "kept going"},
		{"error lost the cancellation", canceled, errors.New("stopped"), "not context.Canceled"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ds := wireAbortDiff(tc.ctx, tc.err, 2)
			switch {
			case tc.want == "" && len(ds) != 0:
				t.Fatalf("unexpected diffs: %v", ds)
			case tc.want != "" && (len(ds) != 1 || !strings.Contains(ds[0], tc.want)):
				t.Fatalf("diffs = %v, want one containing %q", ds, tc.want)
			}
		})
	}
}
