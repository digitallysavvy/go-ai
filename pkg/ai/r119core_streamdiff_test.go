package ai

// Round 119 core: differential of StreamText between two trees. The same file
// runs in the round-118 tip and in an export of a774400df; with
// R119_DIFF_OUT set it writes one line per generated case (serialized chunk
// sequences seen by OnChunk and by the full stream, the final text, steps,
// finish reason, usage, error text and the PartialOutput after every chunk).
// The two output files must be byte-identical.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"os"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

type r119sdStream struct {
	cs     []provider.StreamChunk
	i      int
	failAt int // -1 none: Next returns an error instead of chunk failAt
}

func (s *r119sdStream) Next() (*provider.StreamChunk, error) {
	if s.failAt >= 0 && s.i == s.failAt {
		s.i++
		return nil, errors.New("r119 mid-stream failure")
	}
	if s.i >= len(s.cs) {
		return nil, io.EOF
	}
	c := s.cs[s.i]
	s.i++
	return &c, nil
}
func (s *r119sdStream) Err() error   { return nil }
func (s *r119sdStream) Close() error { return nil }

type r119sdModel struct {
	steps [][]provider.StreamChunk
	fails []int
	n     int
}

func (m *r119sdModel) SpecificationVersion() string   { return "v3" }
func (m *r119sdModel) Provider() string               { return "r119" }
func (m *r119sdModel) ModelID() string                { return "r119" }
func (m *r119sdModel) SupportsTools() bool            { return true }
func (m *r119sdModel) SupportsStructuredOutput() bool { return false }
func (m *r119sdModel) SupportsImageInput() bool       { return false }
func (m *r119sdModel) DoGenerate(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
	return nil, errors.New("unused")
}
func (m *r119sdModel) DoStream(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
	i := m.n
	m.n++
	if i >= len(m.steps) {
		return &r119sdStream{cs: []provider.StreamChunk{{Type: provider.ChunkTypeText, Text: "end"}, {Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop}}, failAt: -1}, nil
	}
	return &r119sdStream{cs: m.steps[i], failAt: m.fails[i]}, nil
}

func r119sdGen(rng *rand.Rand) (*r119sdModel, bool) {
	nsteps := 1 + rng.Intn(3)
	m := &r119sdModel{}
	for st := 0; st < nsteps; st++ {
		var cs []provider.StreamChunk
		id := fmt.Sprintf("b%d", rng.Intn(2))
		n := rng.Intn(12)
		open := false
		hasCall := false
		for k := 0; k < n; k++ {
			switch rng.Intn(14) {
			case 0:
				cs = append(cs, provider.StreamChunk{Type: provider.ChunkTypeTextStart, ID: id})
				open = true
			case 1:
				if open {
					cs = append(cs, provider.StreamChunk{Type: provider.ChunkTypeTextEnd, ID: id})
					open = false
				}
			case 2, 3, 4, 5:
				txt := []string{"a", "bb", "", "{\"x\":", "1}", "é"}[rng.Intn(6)]
				cid := id
				if rng.Intn(4) == 0 {
					cid = "other"
				}
				c := provider.StreamChunk{Type: provider.ChunkTypeText, Text: txt, ID: cid}
				if rng.Intn(5) == 0 {
					c.ProviderMetadata = json.RawMessage(`{"m":1}`)
				}
				cs = append(cs, c)
			case 6:
				cs = append(cs, provider.StreamChunk{Type: provider.ChunkTypeReasoning, Reasoning: "r"})
			case 7:
				if hasCall {
					break
				}
				name := []string{"t", "unknown"}[rng.Intn(2)]
				cs = append(cs, provider.StreamChunk{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: fmt.Sprintf("c%d_%d", st, k), ToolName: name, Arguments: map[string]interface{}{"a": 1.0}}})
				hasCall = true
			case 8:
				// orphaned provider-emitted tool result (no call before it)
				cs = append(cs, provider.StreamChunk{Type: provider.ChunkTypeToolResult, ToolResult: &types.ToolResult{ToolCallID: fmt.Sprintf("orph%d_%d", st, k), ToolName: "t", Result: "x"}})
			case 9:
				cs = append(cs, provider.StreamChunk{Type: provider.ChunkTypeError, Err: errors.New("r119 error chunk")})
			case 10:
				cs = append(cs, provider.StreamChunk{Type: provider.ChunkTypeUsage, Usage: &types.Usage{InputTokens: r119i64(3), OutputTokens: r119i64(4)}})
			case 11:
				cs = append(cs, provider.StreamChunk{Type: provider.ChunkTypePing})
			case 12:
				cs = append(cs, provider.StreamChunk{Type: provider.ChunkTypeToolInputStart, ID: "ti"}, provider.StreamChunk{Type: provider.ChunkTypeToolInputDelta, ID: "ti", Text: "{}"})
			case 13:
				cs = append(cs, provider.StreamChunk{Type: provider.ChunkTypeStartStep})
			}
		}
		fr := types.FinishReasonStop
		if hasCall {
			fr = types.FinishReasonToolCalls
		}
		if rng.Intn(6) != 0 {
			cs = append(cs, provider.StreamChunk{Type: provider.ChunkTypeFinish, FinishReason: fr})
		}
		fail := -1
		if rng.Intn(6) == 0 {
			fail = rng.Intn(len(cs) + 1)
		}
		m.steps = append(m.steps, cs)
		m.fails = append(m.fails, fail)
	}
	return m, true
}

func r119i64(i int64) *int64 { return &i }

func r119sdSer(c provider.StreamChunk) string {
	b, err := json.Marshal(c)
	e := ""
	if c.Err != nil {
		e = c.Err.Error()
	}
	if err != nil {
		return "MARSHALERR:" + err.Error() + e
	}
	return string(b) + "|" + e
}

func r119sdRun(seed int64, mode int) string {
	rng := rand.New(rand.NewSource(seed))
	m, _ := r119sdGen(rng)
	var onChunk []string
	var resp *StreamTextResult
	ready := make(chan struct{})
	opts := StreamTextOptions{
		Model:  m,
		Prompt: "p",
		Tools: []types.Tool{{Name: "t", Description: "d", Parameters: map[string]interface{}{"type": "object"},
			Execute: func(ctx context.Context, in map[string]interface{}, o types.ToolExecutionOptions) (interface{}, error) {
				return "ok", nil
			}}},
		StopWhen: []StopCondition{StepCountIs(4)},
		OnChunk: func(c provider.StreamChunk) {
			<-ready
			p := fmt.Sprint(resp.PartialOutput())
			onChunk = append(onChunk, r119sdSer(c)+"|P:"+p)
		},
	}
	switch mode {
	case 1:
		opts.Output = TextOutput()
	case 2:
		opts.ExperimentalTransform = []StreamTransformFunc{func(ctx context.Context, c provider.StreamChunk) []provider.StreamChunk {
			return []provider.StreamChunk{c}
		}}
	case 3:
		opts.Output = TextOutput()
		opts.ExperimentalTransform = []StreamTransformFunc{func(ctx context.Context, c provider.StreamChunk) []provider.StreamChunk {
			if c.Type == provider.ChunkTypeText && c.Text == "a" {
				return nil
			}
			if c.Type == provider.ChunkTypeText {
				c2 := c
				c2.Text += "!"
				return []provider.StreamChunk{c2, c}
			}
			return []provider.StreamChunk{c}
		}}
	}
	var sb strings.Builder
	res, err := StreamText(context.Background(), opts)
	resp = res
	close(ready)
	if err != nil {
		return fmt.Sprintf("seed=%d mode=%d startErr=%v\n", seed, mode, err)
	}
	st := res.Stream()
	for {
		c, err := st.Next()
		if err != nil {
			fmt.Fprintf(&sb, "nexterr=%v;", err)
			break
		}
		fmt.Fprintf(&sb, "F:%s;", r119sdSer(*c))
	}
	fmt.Fprintf(&sb, "\nonChunk=%s\n", strings.Join(onChunk, "\n"))
	fmt.Fprintf(&sb, "text=%q fr=%v err=%v partial=%v\n", res.Text(), res.FinishReason(), res.Err(), res.PartialOutput())
	u, _ := json.Marshal(res.Usage())
	fmt.Fprintf(&sb, "usage=%s\n", u)
	for _, s := range res.Steps() {
		b, _ := json.Marshal(s)
		fmt.Fprintf(&sb, "step=%s\n", b)
	}
	return fmt.Sprintf("seed=%d mode=%d\n%s", seed, mode, sb.String())
}

func TestR119coreStreamTextDifferentialDump(t *testing.T) {
	out := os.Getenv("R119_DIFF_OUT")
	if out == "" {
		t.Skip("R119_DIFF_OUT not set")
	}
	f, err := os.Create(out)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	cases := 0
	for seed := int64(0); seed < 1500; seed++ {
		for mode := 0; mode < 4; mode++ {
			_, _ = fmt.Fprint(f, r119sdRun(seed, mode))
			cases++
		}
	}
	t.Logf("%d cases", cases)
}
