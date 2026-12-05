package ai

// Round 119 core: generated contract test over CreateUIMessageChunksResponse
// WithContext. Cross product: chunk count x ConsumeSSEStream consumer (none /
// reads all) x body action (close before any read / after k events / twice
// concurrently / while the writer is blocked on an unread body / racing the
// last chunk / ctx cancelled then Close / Close then ctx cancelled / ctx
// cancelled only). Contracts: the consumer branch gets every chunk exactly
// once, in order (sequence numbers), and one [DONE]; no goroutine is left;
// a body read after Close or cancel fails.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/gosnap"
)

var r119crDelta = regexp.MustCompile(`"delta":"(\d+)"`)

func r119crCtxAction(a string) bool {
	return a == "cancel-then-close" || a == "close-then-cancel" || a == "cancel-only"
}

func r119crSeqs(s string) (seqs []int, done int) {
	for _, ev := range strings.Split(s, "\n\n") {
		ev = strings.TrimSpace(ev)
		if ev == "" || strings.HasPrefix(ev, ":") {
			continue
		}
		if ev == "data: [DONE]" {
			done++
			continue
		}
		if m := r119crDelta.FindStringSubmatch(ev); m != nil {
			n, _ := strconv.Atoi(m[1])
			seqs = append(seqs, n)
		} else {
			seqs = append(seqs, -1)
		}
	}
	return
}

func TestR119coreChunksResponseGenerated(t *testing.T) {
	actions := []string{"close-first", "close-after-k", "close-twice-concurrent", "close-while-write-blocked", "close-races-last", "cancel-then-close", "close-then-cancel", "cancel-only"}
	cases := 0
	for _, n := range []int{0, 1, 3, 8} {
		for _, consumer := range []bool{false, true} {
			for _, action := range actions {
				for _, k := range []int{0, 1, 2} {
					if k > n || (action != "close-after-k" && action != "cancel-then-close" && action != "close-then-cancel" && action != "cancel-only" && k > 0) {
						continue
					}
					for rep := 0; rep < 8; rep++ {
						cases++
						name := fmt.Sprintf("n%d/consumer=%v/%s/k%d/%d", n, consumer, action, k, rep)
						r119crRun(t, name, n, consumer, action, k)
					}
				}
			}
		}
	}
	t.Logf("%d generated cases", cases)
}

func r119crRun(t *testing.T, name string, n int, consumer bool, action string, k int) {
	t.Helper()
	snap := gosnap.Take()
	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	cause := errors.New("r119 gone")
	chunks := make(chan UIMessageChunk)
	stopSrc := make(chan struct{})
	srcDone := make(chan struct{})
	gotCh := make(chan string, 1)
	var init *UIMessageStreamResponseInit
	if consumer {
		init = &UIMessageStreamResponseInit{ConsumeSSEStream: func(r io.Reader) error {
			b, _ := io.ReadAll(r)
			gotCh <- string(b)
			return nil
		}}
	}
	resp, err := CreateUIMessageChunksResponseWithContext(ctx, chunks, init)
	if err != nil {
		t.Fatal(err)
	}
	var sent atomic.Int32
	sendAll := func() {
		defer close(srcDone)
		defer close(chunks)
		for i := 0; i < n; i++ {
			select {
			case chunks <- UIMessageChunk{"type": "text-delta", "id": "s", "delta": fmt.Sprint(i)}:
				sent.Add(1)
			case <-stopSrc:
				return
			}
		}
	}
	readEvents := func(want int) {
		buf := make([]byte, 1)
		seen := 0
		var acc []byte
		for seen < want {
			m, err := resp.Body.Read(buf)
			acc = append(acc, buf[:m]...)
			if strings.HasSuffix(string(acc), "\n\n") {
				seen++
				acc = nil
			}
			if err != nil {
				t.Errorf("%s: body ended after %d of %d events: %v", name, seen, want, err)
				return
			}
		}
	}
	switch action {
	case "close-first":
		go sendAll()
		_ = resp.Body.Close()
	case "close-after-k":
		go sendAll()
		readEvents(k)
		_ = resp.Body.Close()
	case "close-twice-concurrent":
		go sendAll()
		var wg sync.WaitGroup
		for i := 0; i < 2; i++ {
			wg.Add(1)
			go func() { defer wg.Done(); _ = resp.Body.Close() }()
		}
		wg.Wait()
	case "close-while-write-blocked":
		go sendAll()
		// the writer takes the first chunk and blocks writing it: nobody reads
		if n > 0 {
			for sent.Load() < 1 {
				runtime.Gosched()
			}
		}
		_ = resp.Body.Close()
	case "close-races-last":
		go sendAll()
		go func() { _ = resp.Body.Close() }()
	case "cancel-then-close":
		go sendAll()
		readEvents(k)
		cancel(cause)
		_ = resp.Body.Close()
	case "close-then-cancel":
		go sendAll()
		readEvents(k)
		_ = resp.Body.Close()
		cancel(cause)
	case "cancel-only":
		go sendAll()
		readEvents(k)
		cancel(cause)
	}
	if !consumer || r119crCtxAction(action) {
		// nothing reads the source any more: stop the producer
		close(stopSrc)
	}
	<-srcDoneOrConsumer(srcDone, consumer, name, t)
	if consumer {
		select {
		case got := <-gotCh:
			seqs, done := r119crSeqs(got)
			if r119crCtxAction(action) {
				// ctx ended the branch (round 119): an in-order prefix, at most one [DONE]
				if len(seqs) > n || done > 1 {
					t.Errorf("%s: consumer branch got %d chunks, %d [DONE]: %q", name, len(seqs), done, got)
				}
			} else if len(seqs) != n || done != 1 {
				t.Errorf("%s: consumer branch got %d chunks, %d [DONE] (want %d, 1): %q", name, len(seqs), done, n, got)
			}
			for i, s := range seqs {
				if s != i {
					t.Errorf("%s: consumer chunk %d has sequence %d: %q", name, i, s, got)
					break
				}
			}
		case <-time.After(10 * time.Second):
			t.Errorf("%s: consumer branch never ended", name)
		}
	}
	_ = resp.Body.Close()
	if _, err := resp.Body.Read(make([]byte, 8)); err == nil && action != "close-races-last" {
		// a closed or cancelled body must not deliver bytes any more
		t.Errorf("%s: read after close/cancel succeeded", name)
	}
	if left := snap.Wait(5 * time.Second); len(left) > 0 {
		t.Errorf("%s: %d goroutine(s) left:\n%s", name, len(left), left[0])
	}
}

func srcDoneOrConsumer(srcDone chan struct{}, consumer bool, name string, t *testing.T) <-chan struct{} {
	out := make(chan struct{})
	go func() {
		select {
		case <-srcDone:
		case <-time.After(10 * time.Second):
			t.Errorf("%s: source goroutine never finished", name)
		}
		close(out)
	}()
	return out
}

// Column added in the completion round: ctx cancelled while the source never
// closes. The ConsumeSSEStream branch ends with the cause of ctx after the
// bytes already queued (an in-order prefix of the chunks that reached the
// writer, no [DONE]); no goroutine is left although the source is still open.
func TestR119coreChunksResponseCtxCancelSourceNeverCloses(t *testing.T) {
	cells := 0
	for _, n := range []int{0, 1, 3, 8} {
		for _, readBody := range []bool{false, true} {
			for rep := 0; rep < 8; rep++ {
				cells++
				name := fmt.Sprintf("n%d/readBody=%v/%d", n, readBody, rep)
				snap := gosnap.Take()
				ctx, cancel := context.WithCancelCause(context.Background())
				cause := errors.New("r119 ctx cause")
				chunks := make(chan UIMessageChunk)
				type res struct {
					data string
					err  error
				}
				got := make(chan res, 1)
				init := &UIMessageStreamResponseInit{ConsumeSSEStream: func(r io.Reader) error {
					b, err := io.ReadAll(r)
					got <- res{string(b), err}
					return nil
				}}
				resp, err := CreateUIMessageChunksResponseWithContext(ctx, chunks, init)
				if err != nil {
					t.Fatal(err)
				}
				var bodyDone chan struct{}
				if readBody {
					bodyDone = make(chan struct{})
					go func() { _, _ = io.Copy(io.Discard, resp.Body); close(bodyDone) }()
				}
				// the source is never closed; with an unread body the writer
				// takes one chunk and blocks, so only that one is awaited
				want := n
				if !readBody && want > 1 {
					want = 1
				}
				var sent atomic.Int32
				stopSrc := make(chan struct{})
				srcDone := make(chan struct{})
				go func() {
					defer close(srcDone)
					for i := 0; i < n; i++ {
						select {
						case chunks <- UIMessageChunk{"type": "text-delta", "id": "s", "delta": fmt.Sprint(i)}:
							sent.Add(1)
						case <-stopSrc:
							return
						}
					}
				}()
				for int(sent.Load()) < want {
					runtime.Gosched()
				}
				cancel(cause)
				select {
				case r := <-got:
					seqs, done := r119crSeqs(r.data)
					if !errors.Is(r.err, cause) {
						t.Errorf("%s: consumer error = %v, want the cause", name, r.err)
					}
					if done != 0 || len(seqs) > n {
						t.Errorf("%s: consumer got %d chunks, %d [DONE] (n=%d): %q", name, len(seqs), done, n, r.data)
					}
					for i, s := range seqs {
						if s != i {
							t.Errorf("%s: chunk %d has sequence %d", name, i, s)
						}
					}
				case <-time.After(10 * time.Second):
					t.Fatalf("%s: consumer branch never ended after the cancel (source still open)", name)
				}
				close(stopSrc)
				<-srcDone
				if bodyDone != nil {
					<-bodyDone
				} else {
					_ = resp.Body.Close()
				}
				if left := snap.Wait(5 * time.Second); len(left) > 0 {
					t.Errorf("%s: %d goroutine(s) left with the source open:\n%s", name, len(left), left[0])
				}
				close(chunks)
			}
		}
	}
	t.Logf("%d generated cells", cells)
}
