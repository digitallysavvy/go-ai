package workflow

import (
	"bufio"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

// Contract (round 117 serveRun rewrite, neighbours): on a finished run the
// startIndex query is read as: absent / unparsable / out of int range -> from
// the start; n >= 0 -> events n.. in order, exactly once, none below n; n < 0
// -> tail-relative (total+n, clamped at 0); n >= total -> no event; always
// followed by [DONE]. A reference reader written from this sentence is compared
// over every spelling x every run length.
func TestR118infraMuxStartIndexSpellings(t *testing.T) {
	refFrom := func(spell string, total int) int {
		if spell == "" {
			return 0
		}
		n, err := strconv.Atoi(spell)
		if err != nil {
			return 0
		}
		if n < 0 {
			return max(total+n, 0)
		}
		return n
	}
	spellings := []string{"", "0", "1", "2", "5", "-1", "-2", "-5", "-1000", "abc", "1.5", "+2", " 2", "0x2", "99999999999999999999", "-99999999999999999999", "9223372036854775807", "2147483648", "007"}
	for _, total := range []int{0, 1, 2, 5, 17, 40} {
		mux := &WorkflowRunMultiplexer{}
		mux.getOrCreate("r")
		for i := 0; i < total; i++ {
			mux.appendEvent("r", "progress", fmt.Sprintf(`{"i":%d}`, i))
		}
		mux.finish("r")
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { mux.Resume("r").ServeHTTP(w, r) }))
		for _, spell := range spellings {
			q := url.Values{"runId": {"r"}}
			if spell != "" {
				q.Set("startIndex", spell)
			}
			resp, err := http.Get(srv.URL + "/?" + q.Encode())
			if err != nil {
				t.Fatal(err)
			}
			var got []int
			done := false
			sc := bufio.NewScanner(resp.Body)
			for sc.Scan() {
				line := sc.Text()
				if strings.HasPrefix(line, `data: {"i":`) {
					n, _ := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(line, `data: {"i":`), "}"))
					got = append(got, n)
				}
				if line == "data: [DONE]" {
					done = true
				}
			}
			_ = resp.Body.Close()
			var want []int
			for i := refFrom(spell, total); i < total; i++ {
				want = append(want, i)
			}
			if fmt.Sprint(got) != fmt.Sprint(want) || !done {
				t.Errorf("total %d startIndex %q: got %v (done %v), want %v", total, spell, got, done, want)
			}
		}
		srv.Close()
	}
}
