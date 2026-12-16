package claudecode_test

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge/bridgetest"
	"github.com/digitallysavvy/go-ai/pkg/harness/claudecode"
	"github.com/digitallysavvy/go-ai/pkg/harness/internal/pidguard"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// ccBridgeKillSandbox is the TS fakeNetworkSandboxSessionWithRecordedBridge:
// once record() ran, bridge-meta.json names pid 4242, which "runs session s1's
// bridge" until it gets `kill -TERM`. Like the TS sandbox it is remote: it
// reports processes isolated from the host, answers pidguard identify
// commands, and commands() shows a guarded signal command in its TS form.
type ccBridgeKillSandbox struct {
	*recAdderSandbox
	mu                sync.Mutex
	recorded          bool
	stopped           bool
	stateDir          string
	spawnsWhenStopped int
}

func (s *ccBridgeKillSandbox) Restricted() providerutils.SandboxSession { return s }

func (*ccBridgeKillSandbox) ProcessesIsolatedFromHost(context.Context) bool { return true }

// lookup: the caller holds s.mu.
func (s *ccBridgeKillSandbox) lookup(pid int) (pidguard.FakeProcess, bool) {
	if pid != 4242 || s.stopped || !s.recorded {
		return pidguard.FakeProcess{}, false
	}
	return pidguard.FakeProcess{Start: "100", CommandLine: "node bridge.mjs --bridge-state-dir " + s.stateDir}, true
}

func (s *ccBridgeKillSandbox) record() {
	s.mu.Lock()
	s.recorded = true
	s.mu.Unlock()
}

func (s *ccBridgeKillSandbox) ReadTextFile(ctx context.Context, o providerutils.SandboxReadTextFileOptions) (*string, error) {
	if strings.HasSuffix(o.Path, "/bridge-meta.json") {
		s.mu.Lock()
		s.stateDir = strings.TrimSuffix(o.Path, "/bridge-meta.json")
		recorded := s.recorded
		s.mu.Unlock()
		if recorded {
			m := `{"type":"claude-code","port":4319,"state":"running","pid":4242}`
			return &m, nil
		}
	}
	return s.recAdderSandbox.ReadTextFile(ctx, o)
}

func (s *ccBridgeKillSandbox) Run(ctx context.Context, o providerutils.SandboxProcessOptions) (providerutils.SandboxRunResult, error) {
	s.mu.Lock()
	out, identify := pidguard.AnswerIdentify(o.Command, s.lookup)
	s.mu.Unlock()
	if identify {
		return providerutils.SandboxRunResult{Stdout: out}, nil
	}
	res, err := s.recAdderSandbox.Run(ctx, o) // records the command
	s.mu.Lock()
	defer s.mu.Unlock()
	if pidguard.IsSignal(o.Command) {
		if _, aerr := pidguard.ApplySignal(o.Command, s.lookup, func(pid int, sig string) {
			if pid == 4242 && sig == "TERM" {
				s.stopped = true
				s.spawnsWhenStopped = s.SpawnCount()
			}
		}); aerr != nil {
			return res, aerr
		}
	}
	if s.stopped || !s.recorded {
		return res, err
	}
	switch {
	case strings.HasPrefix(o.Command, "{ tr "): // the /proc/4242/cmdline probe
		return providerutils.SandboxRunResult{Stdout: "node bridge.mjs --bridge-state-dir " + s.stateDir}, nil
	case strings.HasPrefix(o.Command, "if [ -r /proc/self/stat ]"): // the process listing
		return providerutils.SandboxRunResult{Stdout: "4242 1 S 100\n"}, nil
	}
	return res, err
}

func (s *ccBridgeKillSandbox) commands() []string {
	s.recSandbox.mu.Lock()
	defer s.recSandbox.mu.Unlock()
	out := make([]string, len(s.runs))
	for i, r := range s.runs {
		if c := pidguard.Canonical(r); c != "" {
			r = c
		}
		out[i] = r
	}
	return out
}

func ccRefuseConn(n int) func(o *bridgetest.Options) {
	return func(o *bridgetest.Options) { o.RefuseConn = func(i int) bool { return i == n } }
}

// Attach and respawn cases of claude-code-harness.test.ts. TS scripts a mocked
// WebSocket per connection (an `error` event makes that connection fail); Go
// refuses the HTTP upgrade of the numbered connection of the bridgetest
// server, and reads what each connection carried from Server.Conns.
func TestTSCCAttachConnections(t *testing.T) {
	headers := map[string]string{"E2B-Traffic-Access-Token": "traffic-token"}
	cases := []ccCase{
		// TS: packages/harness-claude-code/src/claude-code-harness.test.ts :: createClaudeCode adapter > passes port endpoint headers to fresh, retried, and attached WebSocket connections
		{name: "passes port endpoint headers to fresh, retried, and attached WebSocket connections", server: ccRefuseConn(1),
			settingsFn: func(srv *bridgetest.Server) claudecode.Settings {
				return claudecode.Settings{PortEndpoint: &harness.PortEndpoint{URL: srv.URL() + "?existing=value", Headers: headers}}
			},
			run: func(t *testing.T, sc *ccScenario) {
				first := sc.start(harness.StartOptions{})
				resume, err := first.DoDetach(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				attached := sc.start(harness.StartOptions{ResumeFrom: resume})
				conns := sc.srv.Conns()
				if len(conns) != 3 {
					t.Fatalf("connections = %d, want 3 (failed, retried, attached)", len(conns))
				}
				for i, c := range conns {
					if c.Header.Get("E2B-Traffic-Access-Token") != "traffic-token" || len(c.Header.Values("E2B-Traffic-Access-Token")) != 1 {
						t.Errorf("connection %d headers = %v, want exactly the endpoint headers", i+1, c.Header)
					}
					if !strings.Contains(c.URL, "existing=value") || strings.Contains(c.URL, "agent_bridge_token") {
						t.Errorf("connection %d url = %q", i+1, c.URL)
					}
				}
				if !conns[0].Refused {
					t.Error("the first connection was not the failed one")
				}
				for _, i := range []int{1, 2} {
					// The proof was verified (TS: the one sent frame is bridge-auth-proof)
					// and nothing else was sent before the hello.
					if conns[i].Refused || !conns[i].Authenticated || len(conns[i].Frames) != 0 {
						t.Errorf("connection %d = %+v, want authenticated with no frame after the proof", i+1, conns[i])
					}
				}
				if _, err := attached.DoDetach(t.Context()); err != nil {
					t.Fatal(err)
				}
			}},
		// TS: packages/harness-claude-code/src/claude-code-harness.test.ts :: createClaudeCode adapter > makes a single attempt when attaching and falls back to respawning
		{name: "makes a single attempt when attaching and falls back to respawning", server: ccRefuseConn(2), run: func(t *testing.T, sc *ccScenario) {
			first := sc.start(harness.StartOptions{})
			resume, err := first.DoDetach(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			resumed := sc.start(harness.StartOptions{ResumeFrom: resume})
			conns := sc.srv.Conns()
			if len(conns) != 3 {
				t.Fatalf("connections = %d, want 3 (fresh, one failed attach, respawned)", len(conns))
			}
			if !conns[1].Refused || conns[2].Refused || !conns[2].Authenticated {
				t.Fatalf("connections = %+v, want the attach refused and the respawn connected", conns)
			}
			// TS also asserts the failed socket was terminated and the last one
			// not; a refused upgrade leaves the host no socket to terminate, so
			// the last connection staying open is what is checked here.
			if conns[2].Closed {
				t.Fatal("the respawned connection was closed")
			}
			if n := sc.sandbox.SpawnCount(); n != 2 {
				t.Fatalf("spawns = %d, want the attach failure to respawn once (2 in all)", n)
			}
			if _, err := resumed.DoDetach(t.Context()); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { c.run(t, newCCScenario(t, c)) })
	}
}

// TS: packages/harness-claude-code/src/claude-code-harness.test.ts :: createClaudeCode adapter > stops the recorded bridge before respawning when attaching from %s fails
func TestTSCCStopsRecordedBridgeBeforeRespawn(t *testing.T) {
	for _, lifecycle := range []string{"continueFrom", "resumeFrom"} {
		t.Run(lifecycle, func(t *testing.T) {
			ccStopsRecordedBridge(t, newCCScenario(t, ccCase{server: ccRefuseConn(2)}), lifecycle)
		})
	}
}

func ccStopsRecordedBridge(t *testing.T, sc *ccScenario, lifecycle string) {
	t.Helper()
	killer := &ccBridgeKillSandbox{recAdderSandbox: sc.sandbox}
	session := sc.start(harness.StartOptions{SandboxSession: killer})
	killer.record()
	opts := harness.StartOptions{SandboxSession: killer}
	if lifecycle == "continueFrom" {
		state, err := session.DoSuspendTurn(t.Context())
		if err != nil {
			t.Fatalf("DoSuspendTurn: %v", err)
		}
		opts.ContinueFrom = state
	} else {
		state, err := session.DoDetach(t.Context())
		if err != nil {
			t.Fatalf("DoDetach: %v", err)
		}
		opts.ResumeFrom = state
	}
	sc.start(opts)
	runs := killer.commands()
	has := func(c string) bool {
		for _, r := range runs {
			if r == c {
				return true
			}
		}
		return false
	}
	if !has("kill -TERM 4242") || has("kill -KILL 4242") {
		t.Fatalf("commands = %q, want kill -TERM 4242 and no kill -KILL 4242", runs)
	}
	killer.mu.Lock()
	whenStopped := killer.spawnsWhenStopped
	killer.mu.Unlock()
	if whenStopped != 1 {
		t.Fatalf("spawns when the bridge was stopped = %d, want 1 (stopped before the respawn)", whenStopped)
	}
	if n := sc.sandbox.SpawnCount(); n != 2 {
		t.Fatalf("spawns = %d, want 2", n)
	}
}
