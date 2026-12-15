package acp

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"testing/synctest"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge/bridgetest"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/stretchr/testify/require"
)

type sessionTestConn struct {
	bridge.Conn
	sent chan<- []byte
}

func (c sessionTestConn) Send(data []byte) error {
	if err := c.Conn.Send(data); err != nil {
		return err
	}
	c.sent <- append([]byte(nil), data...)
	return nil
}

func openSessionTestBridge(t *testing.T) (*bridge.Channel, *bridgetest.MemBridge, <-chan []byte) {
	t.Helper()
	mem := bridgetest.NewMemBridge()
	sent := make(chan []byte, 32)
	channel := bridge.NewChannel(bridge.ChannelOptions{
		Connect: func(ctx context.Context) (bridge.Conn, error) {
			conn, err := mem.Connect(ctx)
			if err != nil {
				return nil, err
			}
			return sessionTestConn{Conn: conn, sent: sent}, nil
		},
		Decode: decodeOutbound,
	})
	require.NoError(t, channel.Open(context.Background(), false))
	t.Cleanup(channel.Close)
	return channel, mem, sent
}

func nextSessionTestCommand(t *testing.T, sent <-chan []byte) []byte {
	t.Helper()
	synctest.Wait()
	select {
	case data := <-sent:
		return data
	default:
		t.Fatal("bridge received no host command")
		return nil
	}
}

func emitSessionTestFinish(mem *bridgetest.MemBridge) {
	mem.Emit(map[string]any{
		"type": "finish", "finishReason": map[string]any{"unified": "stop"},
		"totalUsage": map[string]any{"inputTokens": map[string]any{}, "outputTokens": map[string]any{}},
	})
}

func TestACPSessionLossyContinuation(t *testing.T) {
	for _, reason := range []string{"bridge process loss", "persisted bridge went away"} {
		t.Run(reason, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				channel, mem, sent := openSessionTestBridge(t)
				sandbox := bridgetest.NewSandbox()
				prompt := []ContentBlock{{Type: "text", Text: "original prompt"}}
				tools := []harness.ToolSpec{{Name: "lookup"}}
				output := &OutputSchemaMapping{Path: []string{"output", "schema"}}
				format := &harness.ResponseFormat{Type: harness.ResponseFormatJSON, Schema: map[string]any{"type": "object"}}
				persisted := TurnStartConfig{
					Version: 1, ConfigurationFingerprint: "persisted", Prompt: prompt, Tools: tools,
					BuiltinTools:   []BuiltinToolMapping{{ToolName: "search", NativeName: "Find"}},
					PermissionMode: "default", Model: "previous-model", ResponseFormat: format,
					OutputSchemaMapping: output,
				}
				p := sessionParams{
					sessionID: "session", harnessID: "test-acp", channel: channel, sandbox: sandbox, homePath: "/workspace", skillsDir: ".skills",
					isResume: true, turnInFlight: true, acpSessionID: "native-session", lossyRerun: true,
					turnStartConfig: &persisted, streamStartFallbackModelID: "fallback-model",
					modelMapping:        ModelMapping{Type: ModelMappingSessionConfigOption, Path: "model"},
					instructionMapping:  &InstructionMapping{Type: InstructionMappingFilesystem, FilePath: "RULES.md"},
					outputSchemaMapping: output, mcpServers: map[string]any{"local": map[string]any{"command": "fixture"}},
				}
				if reason != "bridge process loss" {
					p.recoveryStatus = &recoveryInfo{Mode: "lossy-rerun", Reason: reason}
				}
				s := newSession(p)
				require.Equal(t, "session", s.SessionID())
				require.True(t, s.IsResume())
				var parts []harness.StreamPart
				ctl, err := s.DoContinueTurn(context.Background(), harness.ContinueTurnOptions{
					TurnSettings: harness.TurnSettings{Tools: tools, Instructions: "updated instructions"}, ResponseFormat: format,
					Emit: func(part harness.StreamPart) { parts = append(parts, part) },
				})
				require.NoError(t, err)
				var start StartMessage
				require.NoError(t, json.Unmarshal(nextSessionTestCommand(t, sent), &start))
				require.Equal(t, &RecoveryMode{Type: "lossy-rerun", ACPSessionID: "native-session", Reason: reason}, start.RecoveryMode)
				require.Equal(t, persisted, start.TurnStartConfig)
				require.Equal(t, prompt, start.Prompt)
				require.Equal(t, tools, start.Tools)
				require.Equal(t, persisted.BuiltinTools, start.BuiltinTools)
				require.Equal(t, persisted.PermissionMode, start.PermissionMode)
				require.Equal(t, "previous-model", start.Model)
				require.Equal(t, &p.modelMapping, start.ModelMapping)
				require.Equal(t, output, start.OutputSchemaMapping)
				require.Equal(t, format, start.ResponseFormat)
				require.Equal(t, p.mcpServers, start.MCPServers)
				require.Equal(t, p.instructionMapping, start.InstructionMapping)
				require.Equal(t, "updated instructions", start.Instructions)
				gotInstructions, ok := sandbox.File("/workspace/RULES.md")
				require.True(t, ok)
				require.Equal(t, "updated instructions\n", gotInstructions)

				mem.Emit(map[string]any{"type": "stream-start"})
				mem.Emit(map[string]any{"type": "stream-start", "modelId": "reported-model"})
				mem.Emit(map[string]any{"type": "reasoning-start", "id": "thought"})
				mem.Emit(map[string]any{"type": "reasoning-end", "id": "thought"})
				emitSessionTestFinish(mem)
				synctest.Wait()
				require.Len(t, parts, 5)
				require.Equal(t, &harness.StreamStartPart{ModelID: "fallback-model"}, parts[0])
				require.Equal(t, &harness.StreamStartPart{ModelID: "reported-model"}, parts[1])
				require.Equal(t, &harness.ReasoningStartPart{ID: "thought"}, parts[2])
				require.Equal(t, &harness.ReasoningEndPart{ID: "thought"}, parts[3])
				require.IsType(t, &harness.FinishPart{}, parts[4])
				require.True(t, channelClosed(ctl.Done()), "finish did not settle continuation")
				require.NoError(t, ctl.Err())
				require.Empty(t, sent)
			})
		})
	}
}

func channelClosed(ch <-chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

func TestACPSessionContinueValidation(t *testing.T) {
	format := &harness.ResponseFormat{Type: harness.ResponseFormatJSON, Schema: map[string]any{"type": "object"}}
	persisted := &TurnStartConfig{Tools: []harness.ToolSpec{{Name: "original"}}}
	for _, tc := range []struct {
		name            string
		inFlight, lossy bool
		config          *TurnStartConfig
		opts            harness.ContinueTurnOptions
		want            string
		capability      bool
	}{
		{name: "invalid skill", opts: harness.ContinueTurnOptions{TurnSettings: harness.TurnSettings{Skills: []harness.Skill{{Name: "Invalid Skill"}}}}, want: `Invalid ACP skill name "Invalid Skill": expected a kebab-case slug.`},
		{name: "missing schema", opts: harness.ContinueTurnOptions{ResponseFormat: &harness.ResponseFormat{Type: harness.ResponseFormatJSON}}, want: "test-acp requires a JSON schema for structured output.", capability: true},
		{name: "missing mapping", opts: harness.ContinueTurnOptions{ResponseFormat: format}, want: "test-acp does not support structured output through ACP.", capability: true},
		{name: "idle", want: "test-acp has no in-flight ACP turn to continue."},
		{name: "missing persisted config", inFlight: true, lossy: true, want: "test-acp cannot perform lossy ACP rerun without persisted start configuration and an ACP session identifier."},
		{name: "changed tool catalog", inFlight: true, lossy: true, config: persisted, opts: harness.ContinueTurnOptions{TurnSettings: harness.TurnSettings{Tools: []harness.ToolSpec{{Name: "changed"}}}}, want: "ACP lossy rerun requires the same active host tool catalog as the original turn."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				channel, _, sent := openSessionTestBridge(t)
				s := newSession(sessionParams{
					harnessID: "test-acp", channel: channel, sandbox: bridgetest.NewSandbox(),
					homePath: "/workspace", skillsDir: ".skills", turnInFlight: tc.inFlight, lossyRerun: tc.lossy, turnStartConfig: tc.config, acpSessionID: "native",
				})
				ctl, err := s.DoContinueTurn(context.Background(), tc.opts)
				require.Nil(t, ctl)
				if tc.capability {
					var capability *harness.CapabilityUnsupportedError
					require.ErrorAs(t, err, &capability)
					require.Equal(t, tc.want, capability.Message)
				} else {
					require.EqualError(t, err, tc.want)
				}
				require.Empty(t, sent)
			})
		})
	}
}

func TestACPSessionColdRestoration(t *testing.T) {
	for _, tc := range []struct {
		name, method, wantErr string
		failWith              string
	}{
		{name: "native resume", method: "resume"},
		{name: "native load", method: "load"},
		{name: "no recognized method", method: "other", wantErr: "test-acp ACP cold restoration completed without identifying the negotiated method."},
		{name: "native error", failWith: "error", wantErr: "cannot load session"},
		{name: "channel closes", failWith: "close", wantErr: "test-acp ACP bridge closed during cold restoration: closed"},
		{name: "context canceled", failWith: "cancel", wantErr: "context canceled"},
		{name: "closed before start", failWith: "send", wantErr: "SandboxChannel: cannot send start — channel is closed."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				channel, mem, sent := openSessionTestBridge(t)
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				start := StartMessage{
					Prompt: []ContentBlock{}, BuiltinTools: []BuiltinToolMapping{},
					RecoveryMode: &RecoveryMode{Type: "cold-restore", ACPSessionID: "native-session"},
				}
				if tc.failWith == "send" {
					channel.Close()
					synctest.Wait()
				}
				type result struct {
					method string
					err    error
				}
				out := make(chan result, 1)
				go func() {
					method, err := restoreColdACPSession(ctx, channel, "test-acp", start)
					out <- result{method, err}
				}()
				if tc.failWith != "send" {
					var cmd StartMessage
					require.NoError(t, json.Unmarshal(nextSessionTestCommand(t, sent), &cmd))
					require.Equal(t, start.RecoveryMode, cmd.RecoveryMode)
					require.Equal(t, []ContentBlock{}, cmd.Prompt)
				}
				switch tc.failWith {
				case "error":
					mem.Emit(map[string]any{"type": "error", "error": "cannot load session"})
				case "close":
					channel.Close()
				case "cancel":
					cancel()
				case "":
					mem.Emit(map[string]any{"type": "raw", "rawValue": "unrelated diagnostic"})
					mem.Emit(map[string]any{"type": "raw", "rawValue": map[string]any{"type": "acp-session-restored", "method": tc.method}})
					synctest.Wait()
					require.Empty(t, out, "restoration returned before finish")
					emitSessionTestFinish(mem)
				}
				synctest.Wait()
				select {
				case got := <-out:
					if tc.wantErr != "" {
						require.Empty(t, got.method)
						require.EqualError(t, got.err, tc.wantErr)
					} else {
						require.NoError(t, got.err)
						require.Equal(t, tc.method, got.method)
					}
				default:
					t.Fatal("cold restoration did not settle")
				}
				require.Zero(t, channel.CloseHandlerCount(), "restoration left its close handler registered")
			})
		})
	}
}

func TestACPSessionBufferedQuestions(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		channel, mem, sent := openSessionTestBridge(t)
		s := newSession(sessionParams{
			harnessID: "test-acp", channel: channel, sandbox: bridgetest.NewSandbox(), homePath: "/workspace", skillsDir: ".skills",
			turnInFlight: true, lossyRerun: true, acpSessionID: "native-session",
			turnStartConfig: &TurnStartConfig{Tools: []harness.ToolSpec{}},
			askUserQuestions: &AskUserQuestionsSettings{
				FromNativeRequest: func(request any, _ *ToolCall) *harness.ToolCallPart {
					native := request.(map[string]any)
					return &harness.ToolCallPart{
						ToolCallID: native["call"].(string), ToolName: "askUserQuestions", Input: "{}",
						ProviderMetadata: harness.ProviderMetadata{"test-acp": {"adapter": true}},
					}
				},
				MatchesNativeRequest: func(previous, current any) bool {
					return previous.(map[string]any)["question"] == current.(map[string]any)["question"]
				},
				ToNativeResponse: func(request any, answer types.ToolResultContent) any {
					return map[string]any{"nativeCall": request.(map[string]any)["call"], "answer": answer.Output.Value}
				},
			},
		})
		var parts []harness.StreamPart
		ctx := context.Background()
		ctl, err := s.DoContinueTurn(ctx, harness.ContinueTurnOptions{Emit: func(part harness.StreamPart) {
			parts = append(parts, part)
		}})
		require.NoError(t, err)
		var start StartMessage
		require.NoError(t, json.Unmarshal(nextSessionTestCommand(t, sent), &start))
		require.Equal(t, &RecoveryMode{Type: "lossy-rerun", ACPSessionID: "native-session", Reason: "bridge process loss"}, start.RecoveryMode)

		submit := func(id string, result *types.ToolResultContent, failed bool) {
			t.Helper()
			require.NoError(t, ctl.SubmitToolResult(ctx, harness.ToolResultSubmission{
				ToolCallID: id, Output: "untranslated", IsError: failed, ToolResult: result,
			}))
		}
		old := &types.ToolResultContent{
			ToolCallID: "old-call", ToolName: "askUserQuestions",
			Output: &types.ToolResultOutput{Type: types.ToolResultOutputJSON, Value: "blue"},
			ProviderOptions: map[string]any{"test-acp": map[string]any{
				"nativeRequest": map[string]any{"call": "old-call", "question": "color"},
			}},
		}
		unrelated := &types.ToolResultContent{
			ToolCallID: "unrelated", ToolName: "askUserQuestions",
			Output:          &types.ToolResultOutput{Type: types.ToolResultOutputJSON, Value: "yes"},
			ProviderOptions: map[string]any{"different-harness": map[string]any{"nativeRequest": map[string]any{"question": "color"}}},
		}
		submit("old-call", old, true)
		submit("unrelated", unrelated, false)
		require.Empty(t, sent, "answers from the old bridge were sent before a request from the new bridge")

		ask := func(req, call, question string) {
			t.Helper()
			mem.Emit(map[string]any{
				"type": TypeQuestionRequest, "requestId": req,
				"nativeRequest": map[string]any{"call": call, "question": question},
			})
			got := nextSessionTestCommand(t, sent)
			var reply map[string]any
			require.NoError(t, json.Unmarshal(got, &reply))
			require.Equal(t, map[string]any{
				"type": "tool-result", "toolCallId": req,
				"output": map[string]any{"type": "handled", "toolCallId": call},
			}, reply)
		}

		ask("req-new", "new-call", "size")
		require.Len(t, parts, 1)
		require.Equal(t, &harness.ToolCallPart{
			ToolCallID: "new-call", ToolName: "askUserQuestions", Input: "{}",
			ProviderMetadata: harness.ProviderMetadata{"test-acp": {
				"adapter": true, "nativeRequest": map[string]any{"call": "new-call", "question": "size"},
			}},
		}, parts[0])
		require.Empty(t, sent)

		ask("req-color", "fresh-call", "color")
		var answer struct {
			bridge.ToolResultCommand
			Type       string          `json:"type"`
			ToolResult json.RawMessage `json:"toolResult"`
		}
		require.NoError(t, json.Unmarshal(nextSessionTestCommand(t, sent), &answer))
		require.Equal(t, "tool-result", answer.Type)
		require.Equal(t, "fresh-call", answer.ToolCallID)
		require.Equal(t, map[string]any{"nativeCall": "fresh-call", "answer": "blue"}, answer.Output)
		require.True(t, answer.IsError)
		oldJSON, err := json.Marshal(old)
		require.NoError(t, err)
		require.JSONEq(t, string(oldJSON), string(answer.ToolResult))
		require.Len(t, parts, 1, "buffered answer surfaced a duplicate tool call")

		// An already consumed answer must not answer a later equivalent question.
		ask("req-later", "later-call", "color")
		require.Len(t, parts, 2)
		require.Equal(t, "later-call", parts[1].(*harness.ToolCallPart).ToolCallID)
		require.Empty(t, sent)

		// Resolution drops the active request. Submitting later must wait for a
		// replacement request and be translated against that request.
		mem.Emit(map[string]any{"type": TypeQuestionResolved, "requestId": "req-new"})
		synctest.Wait()
		late := &types.ToolResultContent{
			ToolCallID: "new-call", ToolName: "askUserQuestions",
			Output: &types.ToolResultOutput{Type: types.ToolResultOutputJSON, Value: "large"},
		}
		submit("new-call", late, false)
		require.Empty(t, sent)
		ask("req-replacement", "new-call", "replacement size")
		answer.IsError = false // omitted fields otherwise retain their prior decoded values
		require.NoError(t, json.Unmarshal(nextSessionTestCommand(t, sent), &answer))
		require.False(t, answer.IsError)
		require.Equal(t, "new-call", answer.ToolCallID)
		require.Equal(t, map[string]any{"nativeCall": "new-call", "answer": "large"}, answer.Output)
		require.Len(t, parts, 2)
		emitSessionTestFinish(mem)
		synctest.Wait()
		require.True(t, channelClosed(ctl.Done()))
		require.NoError(t, ctl.Err())
	})
}

func TestACPSessionSavedQuestionResult(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		channel, mem, sent := openSessionTestBridge(t)
		rejected := errors.New("cannot translate saved answer")
		s := newSession(sessionParams{
			harnessID: "test-acp", channel: channel, sandbox: bridgetest.NewSandbox(), homePath: "/workspace", skillsDir: ".skills",
			turnInFlight: true,
			askUserQuestions: &AskUserQuestionsSettings{
				FromNativeRequest: func(any, *ToolCall) *harness.ToolCallPart { return nil },
				ToNativeResponse: func(request any, answer types.ToolResultContent) any {
					if answer.ToolCallID == "bad" {
						panic(rejected)
					}
					return map[string]any{"request": request, "answer": answer.Output.Value}
				},
			},
		})
		var parts []harness.StreamPart
		ctx := context.Background()
		ctl, err := s.DoContinueTurn(ctx, harness.ContinueTurnOptions{Emit: func(part harness.StreamPart) {
			parts = append(parts, part)
		}})
		require.NoError(t, err)
		require.Empty(t, sent, "replaying a continued turn sent a fresh start command")
		mem.Emit(map[string]any{"type": TypeQuestionRequest, "requestId": "ignored", "nativeRequest": "unknown"})
		require.JSONEq(t, `{"type":"tool-result","toolCallId":"ignored","output":{"type":"unhandled"}}`, string(nextSessionTestCommand(t, sent)))
		require.Empty(t, parts)

		bad := &types.ToolResultContent{
			ToolCallID: "bad", ToolName: "askUserQuestions",
			ProviderOptions: map[string]any{"test-acp": map[string]any{"nativeRequest": "stored"}},
		}
		err = ctl.SubmitToolResult(ctx, harness.ToolResultSubmission{ToolCallID: "bad", ToolResult: bad})
		require.ErrorIs(t, err, rejected)
		require.Empty(t, sent, "translation failure sent a response")
		require.False(t, channelClosed(ctl.Done()), "translation failure unexpectedly ended the turn")

		saved := &types.ToolResultContent{
			ToolCallID: "saved", ToolName: "askUserQuestions",
			Output:          &types.ToolResultOutput{Type: types.ToolResultOutputJSON, Value: "green"},
			ProviderOptions: map[string]any{"test-acp": map[string]any{"nativeRequest": "stored"}},
		}
		require.NoError(t, ctl.SubmitToolResult(ctx, harness.ToolResultSubmission{
			ToolCallID: "saved", Output: "untranslated", ToolResult: saved,
		}))
		var reply bridge.ToolResultCommand
		require.NoError(t, json.Unmarshal(nextSessionTestCommand(t, sent), &reply))
		require.Equal(t, "saved", reply.ToolCallID)
		require.Equal(t, map[string]any{"request": "stored", "answer": "green"}, reply.Output)
		require.False(t, reply.IsError)
		require.NotNil(t, reply.ToolResult)

		require.NoError(t, ctl.SubmitToolResult(ctx, harness.ToolResultSubmission{ToolCallID: "regular", Output: "as supplied", IsError: true}))
		require.JSONEq(t, `{"type":"tool-result","toolCallId":"regular","output":"as supplied","isError":true}`, string(nextSessionTestCommand(t, sent)))
		emitSessionTestFinish(mem)
		synctest.Wait()
		require.True(t, channelClosed(ctl.Done()))
		require.NoError(t, ctl.Err())
		require.Len(t, parts, 1)
		require.IsType(t, &harness.FinishPart{}, parts[0])
	})
}

func TestACPSessionSuspendAtCheckpoint(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		channel, mem, sent := openSessionTestBridge(t)
		s := newSession(sessionParams{
			sessionID: "session", harnessID: "test-acp", channel: channel, sandbox: bridgetest.NewSandbox(),
			homePath: "/workspace", skillsDir: ".skills", skillsDirectory: ".skills",
			bridgePort: 4321, bridgePrivateKey: "fixture-private-key", bridgeStateDir: "/bridge/state",
			sandboxID: "sandbox",
		})
		var parts []harness.StreamPart
		ctx := context.Background()
		opts := harness.PromptTurnOptions{
			Prompt: harness.TextPrompt("perform task"), TurnSettings: harness.TurnSettings{Instructions: "first guidance"},
			Emit: func(part harness.StreamPart) { parts = append(parts, part) },
		}
		ctl, err := s.DoPromptTurn(ctx, opts)
		require.NoError(t, err)
		var start StartMessage
		require.NoError(t, json.Unmarshal(nextSessionTestCommand(t, sent), &start))
		require.Len(t, start.Prompt, 2)
		require.Contains(t, start.Prompt[0].Text, "<instructions>\nfirst guidance\n</instructions>")
		require.Equal(t, ContentBlock{Type: "text", Text: "perform task"}, start.Prompt[1])
		require.Equal(t, start.Prompt[1:], start.TurnStartConfig.Prompt)
		duplicate, err := s.DoPromptTurn(ctx, opts)
		require.Nil(t, duplicate)
		require.EqualError(t, err, "test-acp cannot start a new ACP prompt while a turn is in flight.")
		_, err = s.DoDetach(ctx)
		require.EqualError(t, err, "test-acp ACP session session has an in-flight turn; suspend it instead.")
		require.Empty(t, sent)

		mem.Emit(map[string]any{"type": "bridge-thread", "threadId": "new-native-session"})
		mem.Emit(map[string]any{
			"type": "finish-step", "finishReason": map[string]any{"unified": "stop"},
			"usage": map[string]any{"inputTokens": map[string]any{"total": 2}, "outputTokens": map[string]any{"total": 3}},
		})
		checkpoint := mem.LastSeq()
		mem.Emit(map[string]any{"type": "raw", "rawValue": "later frame"})
		synctest.Wait()
		require.Len(t, parts, 2)
		require.IsType(t, &harness.FinishStepPart{}, parts[0])
		require.Equal(t, &harness.RawPart{RawValue: "later frame"}, parts[1])
		require.Greater(t, channel.LastSeenEventID(), checkpoint)

		pinner, ok := ctl.(harness.CheckpointPinner)
		require.True(t, ok)
		release := pinner.PinCheckpoint()
		defer release()
		state, err := s.DoSuspendTurn(ctx)
		require.NoError(t, err)
		require.Equal(t, harness.LifecycleStateContinueTurn, state.Type)
		require.Equal(t, "test-acp", state.HarnessID)
		var data resumeStateData
		require.NoError(t, json.Unmarshal(state.Data, &data))
		require.Equal(t, &bridgeCoords{
			Port: 4321, PrivateKey: "fixture-private-key", LastSeenEventID: checkpoint,
			SandboxID: "sandbox", StateDir: "/bridge/state",
		}, data.Bridge)
		require.Equal(t, "new-native-session", data.ACPSessionID)
		require.Equal(t, &start.TurnStartConfig, data.TurnStartConfig)
		require.NotNil(t, data.ColdSession)
		require.Equal(t, start.TurnStartConfig.ConfigurationFingerprint, data.ColdSession.ConfigurationFingerprint)
		require.NotNil(t, data.InitialGuidanceApplied)
		require.True(t, *data.InitialGuidanceApplied)
		synctest.Wait()
		require.True(t, channelClosed(ctl.Done()))
		require.NoError(t, ctl.Err())
		require.Len(t, parts, 2)
		_, err = s.DoSuspendTurn(ctx)
		require.EqualError(t, err, "test-acp ACP session session is stopped; cannot suspend.")
		_, err = s.DoDetach(ctx)
		require.EqualError(t, err, "test-acp ACP session session is stopped; cannot detach.")
	})
}

func TestACPSessionDynamicToolResult(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		channel, mem, sent := openSessionTestBridge(t)
		s := newSession(sessionParams{
			harnessID: "test-acp", channel: channel, sandbox: bridgetest.NewSandbox(), homePath: "/workspace", skillsDir: ".skills",
			turnInFlight: true, isMcpToolCall: func(call ToolCall) bool { return call.ToolCallID == "mcp-call" },
		})
		var parts []harness.StreamPart
		ctl, err := s.DoContinueTurn(context.Background(), harness.ContinueTurnOptions{Emit: func(part harness.StreamPart) {
			parts = append(parts, part)
		}})
		require.NoError(t, err)
		mem.Emit(map[string]any{
			"type": TypeToolCallCandidate, "requestId": "classify",
			"toolCall": map[string]any{"toolCallId": "mcp-call", "title": "Lookup"},
		})
		require.JSONEq(t, `{"type":"tool-result","toolCallId":"classify","output":{"suppress":false}}`, string(nextSessionTestCommand(t, sent)))

		mem.Emit(map[string]any{"type": "tool-call", "toolCallId": "mcp-call", "toolName": "lookup", "input": "{}", "providerExecuted": true})
		mem.Emit(map[string]any{"type": "tool-result", "toolCallId": "mcp-call", "toolName": "lookup", "result": "first"})
		mem.Emit(map[string]any{"type": "tool-result", "toolCallId": "another-call", "toolName": "local", "result": "second"})

		// Close an active reasoning block even when a bridge reports an
		// error before explicitly ending the block.
		mem.Emit(map[string]any{"type": "reasoning-start", "id": "thought"})
		mem.Emit(map[string]any{"type": "error", "error": map[string]any{
			"name": "AI_HarnessBridgeCapabilityUnsupportedError", "message": "model is unavailable",
		}})
		synctest.Wait()
		require.True(t, channelClosed(ctl.Done()))
		var capability *harness.CapabilityUnsupportedError
		require.ErrorAs(t, ctl.Err(), &capability)
		require.Equal(t, "test-acp", capability.HarnessID)
		require.Equal(t, "model is unavailable", capability.Message)
		require.Len(t, parts, 6)
		require.Equal(t, &harness.ToolCallPart{
			ToolCallID: "mcp-call", ToolName: "lookup", Input: "{}", ProviderExecuted: true, Dynamic: true,
		}, parts[0])
		require.Equal(t, &harness.ToolResultPart{
			ToolCallID: "mcp-call", ToolName: "lookup", Result: "first", Dynamic: true,
		}, parts[1])
		require.Equal(t, &harness.ToolResultPart{ToolCallID: "another-call", ToolName: "local", Result: "second"}, parts[2])
		require.Equal(t, &harness.ReasoningStartPart{ID: "thought"}, parts[3])
		require.Equal(t, &harness.ReasoningEndPart{ID: "thought"}, parts[4])
		require.Equal(t, &harness.ErrorPart{Error: ctl.Err()}, parts[5])
		require.Empty(t, sent)
	})
}
