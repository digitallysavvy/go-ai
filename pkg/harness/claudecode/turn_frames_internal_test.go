package claudecode

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge/bridgetest"
)

// A turn only consumes the frames that belong to it. A claude-code frame names
// its turn by startId; a frame of an earlier turn, of an unknown turn, or one
// that failed to decode but still names another turn is dropped and counted,
// whether it arrives before, during or after the live turn, and across a
// reconnect. A frame that names no turn at all and cannot be decoded is the one
// thing nothing can tie to another turn: it is the live turn's protocol error
// (as in TS).

// dropConn is r88carryConn whose socket can drop mid-stream (a transient close
// that makes the channel reconnect).
type dropConn struct {
	*r88carryConn
	drop chan struct{}
}

func (c *dropConn) Receive() ([]byte, error) {
	select {
	case m := <-c.in:
		return m, nil
	case <-c.drop:
		return nil, &bridge.CloseError{Code: 1006}
	case <-c.closed:
		return nil, &bridge.CloseError{Code: 1000}
	}
}

type tfHarness struct {
	t     *testing.T
	s     *session
	ch    *bridge.Channel
	conns []*dropConn
	mu    sync.Mutex
	next  int
	cur   *dropConn // the connection the channel is on
}

func newTFHarness(t *testing.T) *tfHarness {
	t.Helper()
	h := &tfHarness{t: t}
	for i := 0; i < 2; i++ {
		h.conns = append(h.conns, &dropConn{r88carryConn: newR88carryConn(), drop: make(chan struct{})})
	}
	h.ch = bridge.NewChannel(bridge.ChannelOptions{
		Connect: func(context.Context) (bridge.Conn, error) {
			h.mu.Lock()
			defer h.mu.Unlock()
			c := h.conns[h.next]
			h.cur = c
			if h.next < len(h.conns)-1 {
				h.next++
			}
			return c, nil
		},
		Reconnect: bridge.ReconnectOptions{InitialDelay: 1, MaxDelay: 2, MaxElapsed: 3e9},
	})
	if err := h.ch.Open(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.ch.Close)
	h.s = newSession(sessionOptions{sessionID: "s1", channel: h.ch, sandboxHomeDir: "/home/user", sandbox: bridgetest.NewSandbox()})
	return h
}

func (h *tfHarness) conn() *dropConn {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.cur
}

type tfTurn struct {
	control harness.PromptControl
	id      string
	mu      sync.Mutex
	parts   []string
}

func (tt *tfTurn) joined() string {
	tt.mu.Lock()
	defer tt.mu.Unlock()
	return strings.Join(tt.parts, ",")
}

func (h *tfHarness) startTurn(prompt string) *tfTurn {
	h.t.Helper()
	tt := &tfTurn{}
	c, err := h.s.DoPromptTurn(context.Background(), harness.PromptTurnOptions{Prompt: harness.TextPrompt(prompt), Emit: func(p harness.StreamPart) {
		tt.mu.Lock()
		tt.parts = append(tt.parts, p.PartType())
		tt.mu.Unlock()
	}})
	if err != nil {
		h.t.Fatal(err)
	}
	tt.control = c
	tt.id, _ = h.conn().lastStart(h.t)["startId"].(string)
	return tt
}

var tfFinish = map[string]interface{}{"type": "finish", "finishReason": map[string]interface{}{"unified": "stop"}, "totalUsage": map[string]interface{}{"inputTokens": map[string]interface{}{}, "outputTokens": map[string]interface{}{}}}

func tfEvent(typ string) map[string]interface{} {
	switch typ {
	case "finish":
		m := map[string]interface{}{}
		for k, v := range tfFinish {
			m[k] = v
		}
		return m
	case "text-start", "text-end":
		return map[string]interface{}{"type": typ, "id": "t"}
	case "text-delta":
		return map[string]interface{}{"type": typ, "id": "t", "delta": "x"}
	case "malformed": // an invalid compaction frame: valid JSON, fails the wire schema
		return map[string]interface{}{"type": "compaction", "phase": "start"}
	}
	return map[string]interface{}{"type": typ}
}

// tfStep is one frame the bridge sends: its type, and whose turn it is tagged
// for ("1" the aborted turn, "2" the live turn, "3" the next one, "x" a turn
// nobody started, "" no startId). "drop" is a transient socket drop.
type tfStep struct{ typ, turn string }

func (h *tfHarness) send(steps []tfStep, ids map[string]string) {
	h.t.Helper()
	for _, st := range steps {
		if st.typ == "drop" {
			reconnected := make(chan struct{})
			var once sync.Once
			unsub := h.ch.OnReconnect(func() { once.Do(func() { close(reconnected) }) })
			close(h.conn().drop)
			r88carryWait(h.t, reconnected, "the reconnect")
			unsub()
			continue
		}
		r88carryDispatch(h.conn().r88carryConn, tfEvent(st.typ), ids[st.turn])
	}
}

func TestTurnOnlyConsumesItsOwnFrames(t *testing.T) {
	own := func(turn string) []tfStep {
		return []tfStep{{"stream-start", turn}, {"text-start", turn}, {"text-delta", turn}, {"text-end", turn}, {"finish", turn}}
	}
	ownParts := "stream-start,text-start,text-delta,text-end,finish"
	cat := func(parts ...[]tfStep) []tfStep {
		var out []tfStep
		for _, p := range parts {
			out = append(out, p...)
		}
		return out
	}
	cases := []struct {
		name string
		// during: frames sent while turn 2 is live (turn 2 must settle from them)
		during []tfStep
		// between: frames sent after turn 2 settled and before turn 3 starts;
		// when set, turn 3 is the turn asserted.
		between   []tfStep
		wantParts string // the asserted turn's parts, exactly
		wantErr   string // substring of the asserted turn's error, "" none
		wantStale int64
	}{
		{name: "late terminal of turn 1 before turn 2's first frame", during: cat([]tfStep{{"finish", "1"}}, own("2")), wantParts: ownParts, wantStale: 1},
		{name: "late terminal of turn 1 in the middle of turn 2", during: cat([]tfStep{{"stream-start", "2"}, {"text-start", "2"}, {"finish", "1"}, {"text-delta", "2"}, {"text-end", "2"}, {"finish", "2"}}), wantParts: ownParts, wantStale: 1},
		{name: "late terminal of turn 1 after turn 2 settled, before turn 3", during: own("2"), between: []tfStep{{"finish", "1"}}, wantParts: ownParts, wantStale: 1},
		{name: "late frame of turn 1 replayed after a reconnect", during: cat([]tfStep{{"stream-start", "2"}, {"drop", ""}, {"text-start", "1"}, {"finish", "1"}, {"text-start", "2"}, {"text-delta", "2"}, {"text-end", "2"}, {"finish", "2"}}), wantParts: ownParts, wantStale: 2},
		{name: "malformed frame of turn 1 between valid frames", during: cat([]tfStep{{"stream-start", "2"}, {"malformed", "1"}}, []tfStep{{"text-start", "2"}, {"text-delta", "2"}, {"text-end", "2"}, {"finish", "2"}}), wantParts: ownParts, wantStale: 1},
		{name: "malformed frame of turn 2 itself is its protocol error", during: []tfStep{{"stream-start", "2"}, {"malformed", "2"}, {"text-start", "2"}}, wantParts: "stream-start,error", wantErr: "invalid compaction frame"},
		{name: "malformed frame naming no turn is the live turn's protocol error", during: []tfStep{{"stream-start", "2"}, {"malformed", ""}}, wantParts: "stream-start,error", wantErr: "invalid compaction frame"},
		{name: "duplicate terminal frame of turn 2 does not reach turn 3", during: cat(own("2"), []tfStep{{"finish", "2"}}), between: nil, wantParts: ownParts, wantStale: 0},
		{name: "frame of a turn nobody started", during: cat([]tfStep{{"stream-start", "2"}, {"text-start", "x"}, {"finish", "x"}}, []tfStep{{"text-start", "2"}, {"text-delta", "2"}, {"text-end", "2"}, {"finish", "2"}}), wantParts: ownParts, wantStale: 2},
		{name: "frames of turn 1 and turn 2 interleaved", during: []tfStep{{"stream-start", "2"}, {"text-start", "1"}, {"text-start", "2"}, {"text-delta", "1"}, {"text-delta", "2"}, {"text-end", "1"}, {"text-end", "2"}, {"finish", "1"}, {"finish", "2"}}, wantParts: ownParts, wantStale: 4},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newTFHarness(t)
			ctx, cancel := context.WithCancelCause(context.Background())
			first, err := h.s.DoPromptTurn(ctx, harness.PromptTurnOptions{Prompt: harness.TextPrompt("Count."), Emit: func(harness.StreamPart) {}})
			if err != nil {
				t.Fatal(err)
			}
			id1, _ := h.conn().lastStart(t)["startId"].(string)
			cancel(errors.New("cancelled"))
			r88carryWait(t, first.Done(), "the aborted turn")
			second := h.startTurn("Answer.")
			ids := map[string]string{"1": id1, "2": second.id, "x": "no-such-turn", "": ""}
			asserted := second
			h.send(tc.during, ids)
			r88carryWait(t, second.control.Done(), "the live turn")
			if tc.between != nil {
				h.send(tc.between, ids)
				asserted = h.startTurn("Again.")
				ids["3"] = asserted.id
				h.send(own("3"), ids)
				r88carryWait(t, asserted.control.Done(), "the next turn")
			}
			if tc.name == "duplicate terminal frame of turn 2 does not reach turn 3" {
				asserted = h.startTurn("Again.")
				ids["3"] = asserted.id
				h.send(own("3"), ids)
				r88carryWait(t, asserted.control.Done(), "the next turn")
				tc.wantStale = 1
			}
			if got := asserted.joined(); got != tc.wantParts {
				t.Fatalf("parts = %q, want %q", got, tc.wantParts)
			}
			switch err := asserted.control.Err(); {
			case tc.wantErr == "" && err != nil:
				t.Fatalf("err = %v", err)
			case tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)):
				t.Fatalf("err = %v, want it to contain %q", err, tc.wantErr)
			}
			if got := h.ch.StaleFrames(); got != tc.wantStale {
				t.Fatalf("stale frames counted = %d, want %d", got, tc.wantStale)
			}
		})
	}
}
