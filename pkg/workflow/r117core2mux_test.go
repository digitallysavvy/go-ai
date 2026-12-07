package workflow

// Round 117 core2: executable spec of the run multiplexer's live reader.
// Contract: a reader that connects with start index s sees every event of the
// run with index >= s exactly once and in order, then [DONE]; however slow it
// reads, however many readers there are, whenever the run finishes, whether
// events are appended before, during or after its catch-up. A reader that
// never reads, or leaves, does not stop the run's producer.

import (
	"bufio"
	"context"
	"fmt"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

type r117c2muxReader struct {
	spell   string // the startIndex query value, "" for none
	start   int    // the index it means
	speed   int    // 0 fast, 1 slow (a pause per event), 2 never reads, 3 leaves after leaveAt events
	leaveAt int
	delay   int // events appended before it connects
}

func r117c2muxRead(t *testing.T, srvURL string, rd r117c2muxReader) (got []int, done bool, err error) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	u := srvURL + "/?runId=r"
	if rd.spell != "" {
		u += "&startIndex=" + rd.spell
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = resp.Body.Close() }()
	if rd.speed == 2 {
		// never reads: hold the connection until the test ends the run
		<-ctx.Done()
		return nil, false, nil
	}
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 1<<16), 1<<20)
	for sc.Scan() {
		line := sc.Text()
		switch {
		case strings.HasPrefix(line, "data: {\"i\":"):
			n, _ := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(line, "data: {\"i\":"), "}"))
			got = append(got, n)
			if rd.speed == 1 {
				time.Sleep(time.Millisecond)
			}
			if rd.speed == 3 && len(got) >= rd.leaveAt {
				return got, false, nil
			}
		case line == "data: [DONE]":
			return got, true, nil
		}
	}
	return got, false, sc.Err()
}

func TestR117core2MuxReadersSeeEveryEvent(t *testing.T) {
	seeds := 40
	if testing.Short() {
		seeds = 8
	}
	for seed := 0; seed < seeds; seed++ {
		seed := seed
		t.Run(fmt.Sprintf("seed%d", seed), func(t *testing.T) {
			t.Parallel()
			rng := rand.New(rand.NewSource(int64(seed)))
			mux := &WorkflowRunMultiplexer{}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { mux.Resume("r").ServeHTTP(w, r) }))
			defer srv.Close()
			mux.getOrCreate("r")
			total := 20 + rng.Intn(400)
			nReaders := 1 + rng.Intn(12)
			readers := make([]r117c2muxReader, nReaders)
			for i := range readers {
				rd := &readers[i]
				switch rng.Intn(5) {
				case 0:
					rd.spell, rd.start = "", 0
				case 1:
					rd.spell, rd.start = "0", 0
				case 2:
					rd.start = rng.Intn(total + 10) // may be beyond the end
					rd.spell = strconv.Itoa(rd.start)
				case 3:
					rd.spell, rd.start = "abc", 0 // unparsable: from the start
				case 4:
					rd.start = rng.Intn(total)
					rd.spell = strconv.Itoa(rd.start)
				}
				rd.speed = rng.Intn(4)
				if rng.Intn(3) != 0 && rd.speed == 2 {
					rd.speed = 0
				}
				rd.leaveAt = 1 + rng.Intn(30)
				rd.delay = rng.Intn(total + 1) // connects after this many appends
			}
			type result struct {
				got  []int
				done bool
				err  error
			}
			results := make([]result, nReaders)
			// the producer appends events and tells each reader when to connect
			connectAt := make([]chan struct{}, nReaders)
			for i := range connectAt {
				connectAt[i] = make(chan struct{})
			}
			var wg sync.WaitGroup
			neverRead := make(chan struct{})
			for i := range readers {
				i := i
				wg.Add(1)
				go func() {
					defer wg.Done()
					<-connectAt[i]
					rd := readers[i]
					if rd.speed == 2 {
						ctx, cancel := context.WithCancel(context.Background())
						go func() { <-neverRead; cancel() }()
						req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/?runId=r&startIndex="+rd.spell, nil)
						resp, err := http.DefaultClient.Do(req)
						if err == nil {
							<-ctx.Done()
							_ = resp.Body.Close()
						}
						cancel()
						return
					}
					g, d, e := r117c2muxRead(t, srv.URL, rd)
					results[i] = result{g, d, e}
				}()
			}
			for i := 0; i < total; i++ {
				for r := range readers {
					if readers[r].delay == i {
						close(connectAt[r])
					}
				}
				mux.appendEvent("r", "progress", fmt.Sprintf(`{"i":%d}`, i))
				if rng.Intn(10) == 0 {
					time.Sleep(time.Duration(rng.Intn(3)) * time.Millisecond)
				}
			}
			for r := range readers {
				if readers[r].delay >= total {
					close(connectAt[r]) // connects while the run is still open, after all events
				}
			}
			time.Sleep(time.Duration(rng.Intn(20)) * time.Millisecond)
			mux.finish("r")
			// a reader that connects after the run finished
			late := r117c2muxReader{spell: strconv.Itoa(total / 2), start: total / 2}
			lg, ld, le := r117c2muxRead(t, srv.URL, late)
			if le != nil || !ld || !r117c2muxSeq(lg, total/2, total) {
				t.Errorf("late reader: done=%v err=%v got %d events, want %d..%d", ld, le, len(lg), total/2, total-1)
			}
			close(neverRead)
			wg.Wait()
			for i, rd := range readers {
				res := results[i]
				if rd.speed == 2 {
					continue
				}
				if res.err != nil {
					t.Errorf("reader %d %+v: %v", i, rd, res.err)
					continue
				}
				if rd.speed == 3 && !res.done {
					if !r117c2muxPrefix(res.got, rd.start) {
						t.Errorf("reader %d %+v (left): events not a consecutive run from %d: %v", i, rd, rd.start, res.got)
					}
					continue
				}
				if !res.done {
					t.Errorf("reader %d %+v: no [DONE] after %d events", i, rd, len(res.got))
					continue
				}
				if !r117c2muxSeq(res.got, rd.start, total) {
					t.Errorf("reader %d %+v: got %d events %v, want %d..%d exactly once in order", i, rd, len(res.got), res.got[:min(len(res.got), 10)], rd.start, total-1)
				}
			}
		})
	}
}

// r117c2muxSeq: got is exactly from..total-1, in order, once each (empty when from >= total).
func r117c2muxSeq(got []int, from, total int) bool {
	if from >= total {
		return len(got) == 0
	}
	if len(got) != total-from {
		return false
	}
	for i, v := range got {
		if v != from+i {
			return false
		}
	}
	return true
}

func r117c2muxPrefix(got []int, from int) bool {
	for i, v := range got {
		if v != from+i {
			return false
		}
	}
	return true
}

// A reader that never reads while 100000 events are appended must not stall
// the producer, and its queue stays at the watcher buffer size.
func TestR117core2MuxNonReaderDoesNotStallProducer(t *testing.T) {
	mux := &WorkflowRunMultiplexer{}
	rs := mux.getOrCreate("r")
	watch := make(chan runEvent, 16)
	rs.mu.Lock()
	rs.watchers[watch] = struct{}{}
	rs.mu.Unlock()
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 100000; i++ {
			mux.appendEvent("r", "progress", `{"i":1}`)
		}
		mux.finish("r")
	}()
	<-done
	if len(watch) != 16 {
		t.Fatalf("the watcher queue holds %d, want its buffer size 16", len(watch))
	}
}
