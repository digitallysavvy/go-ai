package tui

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"sort"
	"syscall"

	"github.com/digitallysavvy/go-ai/pkg/agent"
	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/google/uuid"
)

// AgentTUIRunnerOptions configures AgentTUIRunner.
//
// Exactly one of Agent or Transport must be set (TS run-agent-tui.ts's
// `agent`/`transport` mutually-exclusive union). When Transport is set, ChatID
// identifies the conversation sent on every SendMessages call; if empty, a
// random per-runner id is generated (mirrors TS AgentTUIRunner's
// `chatId = generateId()`).
type AgentTUIRunnerOptions struct {
	Agent              agent.Agent
	Transport          ai.ChatTransport
	ChatID             string
	Renderer           AgentTUIRenderer
	Input              io.Reader
	Title              string
	Tools              TerminalPartDisplayMode
	Reasoning          TerminalPartDisplayMode
	ResponseStatistics ResponseStatisticsMode
	ContextSize        int
	Sandbox            interface{}
}

// AgentTUIRenderer is the rendering contract used by AgentTUIRunner.
type AgentTUIRenderer interface {
	RenderStream(ctx context.Context, result AgentTUIStreamResult, options TerminalSessionOptions) ([]types.Message, error)
}

type AgentTUIPromptReader interface {
	ReadPrompt(ctx context.Context, options TerminalSessionOptions) (string, bool, error)
}

type AgentTUIToolApprovalReader interface {
	ReadToolApproval(ctx context.Context, request AgentTUIToolApprovalRequest, options TerminalSessionOptions) (AgentTUIToolApprovalResponse, error)
}

type AgentTUIToolApprovalRequest struct {
	ApprovalID string
	ToolCallID string
	ToolName   string
	Title      string
	Input      interface{}
	// RawInput is the input text as the model sent it. When it describes
	// the same input as Input, the renderer prints it in that key order
	// (TS prints the model's order); a Go map has none.
	RawInput         string
	ProviderExecuted bool
	MessageIndex     int
	PartIndex        int
}

type AgentTUIToolApprovalResponse struct {
	Approved bool
	Reason   string
}

// AgentTUIStreamResult is the stream payload passed to the renderer.
type AgentTUIStreamResult struct {
	Stream *StreamRenderSource
	Abort  func()
}

// AgentTUIRunner mirrors the TypeScript AgentTUIRunner loop using Go message types.
type AgentTUIRunner struct {
	agent              agent.Agent
	transport          ai.ChatTransport
	chatID             string
	renderer           AgentTUIRenderer
	input              io.Reader
	title              string
	tools              TerminalPartDisplayMode
	reasoning          TerminalPartDisplayMode
	responseStatistics ResponseStatisticsMode
	contextSize        int
	sandbox            interface{}

	// transportUI is the assistant message of the last ChatTransport turn and
	// transportUICount the number of history messages it was converted to. A
	// resumed turn replaces them with the merged message (TS upsertResponseMessage).
	transportUI      *ai.UIMessage
	transportUICount int
}

func NewAgentTUIRunner(options AgentTUIRunnerOptions) *AgentTUIRunner {
	tools := options.Tools
	if tools == "" {
		tools = defaultTerminalPartDisplayMode
	}
	reasoning := options.Reasoning
	if reasoning == "" {
		reasoning = defaultTerminalPartDisplayMode
	}
	stats := options.ResponseStatistics
	if stats == "" {
		stats = defaultResponseStatisticsMode
	}
	if options.Input == nil {
		options.Input = os.Stdin
	}
	if options.Renderer == nil {
		options.Renderer = NewTerminalRenderer(TerminalRendererOptions{
			Tools:              tools,
			Reasoning:          reasoning,
			ResponseStatistics: stats,
			ContextSize:        options.ContextSize,
		})
	}
	chatID := options.ChatID
	if chatID == "" && options.Transport != nil {
		chatID = uuid.NewString()
	}
	return &AgentTUIRunner{
		agent:              options.Agent,
		transport:          options.Transport,
		chatID:             chatID,
		renderer:           options.Renderer,
		input:              options.Input,
		title:              options.Title,
		tools:              tools,
		reasoning:          reasoning,
		responseStatistics: stats,
		contextSize:        options.ContextSize,
		sandbox:            options.Sandbox,
	}
}

func (r *AgentTUIRunner) Run(ctx context.Context) error {
	if r.agent == nil && r.transport == nil {
		return fmt.Errorf("agent or transport is required")
	}
	if r.agent != nil && r.transport != nil {
		return fmt.Errorf("agent and transport are mutually exclusive")
	}
	if r.renderer == nil {
		return fmt.Errorf("renderer is required")
	}
	ctx, stopSignals := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stopSignals()
	if terminalRenderer, ok := r.renderer.(*TerminalRenderer); ok {
		defer terminalRenderer.Stop()
	}

	var messages []types.Message
	hasRunTurn := false
	streamWithoutPrompt := false

	for {
		var prompt string
		if !streamWithoutPrompt {
			promptReader, ok := r.renderer.(AgentTUIPromptReader)
			if !ok {
				if hasRunTurn {
					return nil
				}
				return fmt.Errorf("No prompt was provided and the renderer does not support prompt input.") //nolint:staticcheck // matches TS SDK's exact error text
			}
			var promptOK bool
			var err error
			prompt, promptOK, err = promptReader.ReadPrompt(ctx, TerminalSessionOptions{Title: r.title, TitleSet: r.title != ""})
			if err != nil {
				if errors.Is(err, errInterrupted) || errors.Is(err, context.Canceled) {
					return nil
				}
				return err
			}
			if !promptOK {
				return nil
			}
			messages = append(messages, types.Message{
				Role:    types.RoleUser,
				Content: []types.ContentPart{types.TextContent{Text: prompt}},
			})
			hasRunTurn = true
		}

		streamCtx, cancel := context.WithCancel(ctx)
		var streamResult AgentTUIStreamResult
		var err error
		if r.transport != nil {
			var seed *ai.UIMessage
			if streamWithoutPrompt {
				seed = r.transportUI
			}
			streamResult, err = r.streamViaTransport(streamCtx, messages, seed)
		} else {
			var result *ai.StreamTextResult
			result, err = r.agent.Stream(streamCtx, agent.AgentStreamOptions{
				AgentGenerateOptions: agent.AgentGenerateOptions{
					Messages:            append([]types.Message(nil), messages...),
					ExperimentalSandbox: r.sandbox,
				},
			})
			if err == nil {
				streamResult = AgentTUIStreamResult{Stream: NewStreamRenderSource(result)}
			}
		}
		if err != nil {
			cancel()
			if errors.Is(err, context.Canceled) {
				return nil
			}
			return err
		}
		streamResult.Abort = cancel

		responseMessages, err := r.renderer.RenderStream(ctx, streamResult, TerminalSessionOptions{
			Title:              r.title,
			TitleSet:           r.title != "",
			SubmittedPrompt:    prompt,
			SubmittedPromptSet: !streamWithoutPrompt,
			ContinueSession:    rendererSupportsPrompt(r.renderer),
			Tools:              r.tools,
			Reasoning:          r.reasoning,
			ResponseStatistics: r.responseStatistics,
			ContextSize:        r.contextSize,
			WaitForExit:        false,
			WaitForExitSet:     true,
		})
		cancel()
		if err != nil {
			if errors.Is(err, errInterrupted) || errors.Is(err, context.Canceled) {
				return nil
			}
			return err
		}
		if len(responseMessages) > 0 {
			approvalRequests, err := findPendingToolApprovalRequests(responseMessages)
			if err != nil {
				// A request that cannot be tied to exactly one tool call is
				// never shown for approval (the user could not tell what
				// they approve) and never approved.
				return err
			}
			for i := range approvalRequests {
				approvalRequests[i].Title = r.approvalTitle(approvalRequests[i], streamResult.Stream)
			}
			if len(approvalRequests) > 0 {
				approvalReader, ok := r.renderer.(AgentTUIToolApprovalReader)
				if !ok {
					return fmt.Errorf("Tool approval was requested, but the renderer does not support tool approval input.") //nolint:staticcheck // matches TS SDK's exact error text
				}
				decisions := make([]toolApprovalDecision, 0, len(approvalRequests))
				for _, request := range approvalRequests {
					response, err := readToolApprovalRecovering(ctx, approvalReader, request, TerminalSessionOptions{Title: r.title, TitleSet: r.title != ""})
					if err != nil {
						// Nothing is written to the history until every
						// request is answered: an interrupt after the first
						// answer leaves no half-answered step behind.
						if errors.Is(err, errInterrupted) || errors.Is(err, context.Canceled) {
							return nil
						}
						return err
					}
					decisions = append(decisions, toolApprovalDecision{request: request, response: response})
				}
				responseMessages, err = applyToolApprovalResponses(responseMessages, decisions)
				if err != nil {
					return err
				}
				for _, d := range decisions {
					applyUIToolApproval(streamResult.Stream.uiMessage, d.request.ToolCallID, d.request.ApprovalID, d.response)
				}
				messages = r.recordResponse(messages, responseMessages, streamResult.Stream, streamWithoutPrompt)
				streamWithoutPrompt = true
				continue
			}
			messages = r.recordResponse(messages, responseMessages, streamResult.Stream, streamWithoutPrompt)
		}
		if !hasRunTurn {
			return nil
		}
		streamWithoutPrompt = false
	}
}

// LinePromptRenderer adapts a renderer to simple line-oriented stdin prompts.
type LinePromptRenderer struct {
	Renderer *TerminalRenderer
	Scanner  *bufio.Scanner
}

func rendererSupportsPrompt(renderer AgentTUIRenderer) bool {
	_, ok := renderer.(AgentTUIPromptReader)
	return ok
}

// upsertResponseMessages adds a turn's response messages to the history.
//
// TS replaces the last assistant UIMessage because the continuation stream
// keeps appending parts to it. Response messages here are deltas: after an
// approval, the resumed stream returns the tool message with the results and
// the new assistant message, not the assistant message that holds the tool
// call. Replacing the last assistant message (which holds that call and its
// approval response) with them would leave a tool result with no call in the
// next request. So they are always appended; replaceLast is kept for callers
// of the signature.
// recordResponse adds a turn's response to the history. A ChatTransport turn
// that resumed the previous assistant message returns that message merged with
// the new parts, so it replaces the messages the previous turn produced.
func (r *AgentTUIRunner) recordResponse(messages, responseMessages []types.Message, stream *StreamRenderSource, resumed bool) []types.Message {
	if r.transport == nil {
		return upsertResponseMessages(messages, responseMessages, resumed)
	}
	if resumed && r.transportUICount > 0 && r.transportUICount <= len(messages) {
		messages = messages[:len(messages)-r.transportUICount]
	}
	r.transportUI = stream.uiMessage
	r.transportUICount = len(responseMessages)
	return append(messages, responseMessages...)
}

func upsertResponseMessages(messages, responseMessages []types.Message, replaceLast bool) []types.Message {
	_ = replaceLast
	if len(responseMessages) == 0 {
		return messages
	}
	// A resumed step starts with the tool message holding the results of the
	// calls whose approval responses the previous message already carries. TS
	// has one tool message per assistant block, so the two are one message,
	// per call: response, then result.
	if n := len(messages); n >= 2 && responseMessages[0].Role == types.RoleTool && messages[n-1].Role == types.RoleTool && messages[n-2].Role == types.RoleAssistant {
		merged := types.Message{Role: types.RoleTool, Content: groupToolPartsByCall(messages[n-2], messages[n-1].Content, responseMessages[0].Content)}
		out := append([]types.Message(nil), messages[:n-1]...)
		out = append(out, merged)
		return append(out, responseMessages[1:]...)
	}
	return append(messages, responseMessages...)
}

// findPendingToolApprovalRequests lists the approval requests the user has to
// answer. Like TS (the tool UI part carries name and input of its own call),
// the tool name and input come from the tool call with the request's tool call
// id in the same message: a real agent leaves the request's embedded ToolCall
// empty. A request that matches no call, or more than one, is an error and is
// never offered: the user could not tell what they would approve.
func findPendingToolApprovalRequests(messages []types.Message) ([]AgentTUIToolApprovalRequest, error) {
	var requests []AgentTUIToolApprovalRequest
	// A request answered elsewhere in the messages (a resumed transport turn
	// returns the whole merged assistant message, with the response in the
	// tool message) is not pending.
	answered := map[string]bool{}
	for _, message := range messages {
		for _, part := range message.Content {
			if response, ok := part.(types.ToolApprovalResponseContent); ok {
				answered[response.ApprovalID] = true
			}
		}
	}
	for messageIndex, message := range messages {
		for partIndex, part := range message.Content {
			request, ok := part.(types.ToolApprovalRequestContent)
			if !ok || request.IsAutomatic || answered[request.ApprovalID] {
				continue
			}
			toolCallID := nonEmpty(request.ToolCallID, request.ToolCall.ID)
			call, err := matchApprovalToolCall(message, request, toolCallID)
			if err != nil {
				return nil, err
			}
			requests = append(requests, AgentTUIToolApprovalRequest{
				ApprovalID:       request.ApprovalID,
				ToolCallID:       toolCallID,
				ToolName:         call.ToolName,
				Title:            call.Title,
				Input:            call.Arguments,
				RawInput:         call.RawArguments,
				ProviderExecuted: call.ProviderExecuted,
				MessageIndex:     messageIndex,
				PartIndex:        partIndex,
			})
		}
	}
	return requests, nil
}

// matchApprovalToolCall returns the one tool call of the message that the
// request is for. The call content parts win; the message's call list and the
// request's embedded call are used only when the parts hold no call with that
// id (hand-built or transport-converted messages).
func matchApprovalToolCall(message types.Message, request types.ToolApprovalRequestContent, toolCallID string) (types.ToolCall, error) {
	unmatched := func(why string) error {
		return fmt.Errorf("Tool approval request %q cannot be shown: %s (tool call %q).", request.ApprovalID, why, toolCallID) //nolint:staticcheck // user-facing sentence
	}
	if toolCallID == "" {
		return types.ToolCall{}, unmatched("it names no tool call")
	}
	var found []types.ToolCall
	for _, part := range message.Content {
		switch p := part.(type) {
		case types.ToolCallContent:
			if p.ToolCallID == toolCallID {
				found = append(found, toolCallFromContent(p))
			}
		case *types.ToolCallContent:
			if p != nil && p.ToolCallID == toolCallID {
				found = append(found, toolCallFromContent(*p))
			}
		}
	}
	if len(found) == 0 {
		for _, call := range message.ToolCalls {
			if call.ID == toolCallID {
				found = append(found, call)
			}
		}
	}
	if len(found) == 0 && request.ToolCall.ToolName != "" && nonEmpty(request.ToolCall.ID, toolCallID) == toolCallID {
		found = append(found, request.ToolCall)
	}
	switch {
	case len(found) == 0:
		return types.ToolCall{}, unmatched("no tool call has that id")
	case len(found) > 1:
		return types.ToolCall{}, unmatched("several tool calls have that id")
	case found[0].ToolName == "":
		return types.ToolCall{}, unmatched("the tool call has no name")
	}
	return found[0], nil
}

func toolCallFromContent(p types.ToolCallContent) types.ToolCall {
	call := types.ToolCall{
		ID:               p.ToolCallID,
		ToolName:         p.ToolName,
		Title:            p.Title,
		Arguments:        p.Arguments,
		RawArguments:     p.Input,
		ProviderExecuted: p.ProviderExecuted,
	}
	if call.Arguments == nil && p.Input != "" {
		var decoded map[string]interface{}
		if json.Unmarshal([]byte(p.Input), &decoded) == nil {
			call.Arguments = decoded
		}
	}
	return call
}

type toolApprovalDecision struct {
	request  AgentTUIToolApprovalRequest
	response AgentTUIToolApprovalResponse
}

// applyToolApprovalResponses writes the user's decisions into the history the
// way TS convertToModelMessages shapes them: the assistant message keeps its
// tool call and approval request, and the response goes into the tool message
// that follows it (created when there is none), per tool call in call order:
// the approval response, then for a denial the execution-denied tool result,
// then any result the call already has. An agent validates this history: a
// response left inside the assistant message leaves the call without a result.
// The messages are not changed when any decision cannot be applied.
func applyToolApprovalResponses(messages []types.Message, decisions []toolApprovalDecision) ([]types.Message, error) {
	byMessage := map[int][]toolApprovalDecision{}
	var indexes []int
	for _, d := range decisions {
		request := d.request
		missing := fmt.Errorf("Could not find tool approval request %s.", request.ApprovalID) //nolint:staticcheck // matches TS SDK's exact error text
		if request.MessageIndex < 0 || request.MessageIndex >= len(messages) {
			return nil, missing
		}
		message := messages[request.MessageIndex]
		if request.PartIndex < 0 || request.PartIndex >= len(message.Content) {
			return nil, missing
		}
		part, ok := message.Content[request.PartIndex].(types.ToolApprovalRequestContent)
		if !ok || nonEmpty(part.ToolCallID, part.ToolCall.ID) != request.ToolCallID {
			return nil, missing
		}
		if _, seen := byMessage[request.MessageIndex]; !seen {
			indexes = append(indexes, request.MessageIndex)
		}
		byMessage[request.MessageIndex] = append(byMessage[request.MessageIndex], d)
	}
	out := append([]types.Message(nil), messages...)
	// Highest index first: inserting a tool message does not move the
	// messages still to be handled.
	sort.Sort(sort.Reverse(sort.IntSlice(indexes)))
	for _, index := range indexes {
		out = withToolApprovalResponses(out, index, byMessage[index])
	}
	return out, nil
}

func withToolApprovalResponses(messages []types.Message, index int, decisions []toolApprovalDecision) []types.Message {
	assistant := messages[index]
	var added []types.ContentPart
	for _, d := range decisions {
		call, _ := matchApprovalToolCallByID(assistant, d.request)
		added = append(added, types.ToolApprovalResponseContent{
			ApprovalID:       d.request.ApprovalID,
			Approved:         d.response.Approved,
			Reason:           d.response.Reason,
			ProviderExecuted: d.request.ProviderExecuted,
		})
		if !d.response.Approved {
			added = append(added, types.ToolResultContent{
				ToolCallID: d.request.ToolCallID,
				ToolName:   call.ToolName,
				Output: &types.ToolResultOutput{
					Type:   types.ToolResultOutputExecutionDenied,
					Reason: d.response.Reason,
				},
			})
		}
	}
	hasTool := index+1 < len(messages) && messages[index+1].Role == types.RoleTool
	var existing []types.ContentPart
	if hasTool {
		existing = messages[index+1].Content
	}
	// The new parts of a call come before the parts it already has.
	toolMessage := types.Message{Role: types.RoleTool, Content: groupToolPartsByCall(assistant, added, existing)}
	if hasTool {
		messages[index+1] = toolMessage
		return messages
	}
	messages = append(messages, types.Message{})
	copy(messages[index+2:], messages[index+1:])
	messages[index+1] = toolMessage
	return messages
}

// groupToolPartsByCall arranges the parts of one tool message the way TS
// convertToModelMessages writes it: per tool call of the assistant message, in
// the order the calls appear there, the parts of that call (the lists are
// concatenated in the order given within a call). Parts of no known call go
// last.
func groupToolPartsByCall(assistant types.Message, lists ...[]types.ContentPart) []types.ContentPart {
	order := map[string]int{}
	note := func(id string) {
		if _, ok := order[id]; !ok {
			order[id] = len(order)
		}
	}
	for _, part := range assistant.Content {
		switch p := part.(type) {
		case types.ToolCallContent:
			note(p.ToolCallID)
		case *types.ToolCallContent:
			if p != nil {
				note(p.ToolCallID)
			}
		case types.ToolApprovalRequestContent:
			note(nonEmpty(p.ToolCallID, p.ToolCall.ID))
		}
	}
	approvalCall := map[string]string{}
	for _, part := range assistant.Content {
		if p, ok := part.(types.ToolApprovalRequestContent); ok {
			approvalCall[p.ApprovalID] = nonEmpty(p.ToolCallID, p.ToolCall.ID)
		}
	}
	groups := map[string][]types.ContentPart{}
	var ids []string
	for _, list := range lists {
		for _, part := range list {
			id := toolPartCallID(part, approvalCall)
			if _, ok := groups[id]; !ok {
				ids = append(ids, id)
			}
			groups[id] = append(groups[id], part)
		}
	}
	sort.SliceStable(ids, func(a, b int) bool {
		ao, aok := order[ids[a]]
		bo, bok := order[ids[b]]
		switch {
		case aok && bok:
			return ao < bo
		case aok:
			return true
		}
		return false
	})
	var content []types.ContentPart
	for _, id := range ids {
		content = append(content, groups[id]...)
	}
	return content
}

func matchApprovalToolCallByID(message types.Message, request AgentTUIToolApprovalRequest) (types.ToolCall, bool) {
	for _, part := range message.Content {
		if p, ok := part.(types.ToolCallContent); ok && p.ToolCallID == request.ToolCallID {
			return toolCallFromContent(p), true
		}
	}
	return types.ToolCall{ID: request.ToolCallID, ToolName: request.ToolName}, false
}

func toolPartCallID(part types.ContentPart, approvalCall map[string]string) string {
	switch p := part.(type) {
	case types.ToolResultContent:
		return p.ToolCallID
	case types.ToolErrorContent:
		return p.ToolCallID
	case types.ToolApprovalResponseContent:
		return nonEmpty(nonEmpty(p.ToolCallID, p.ToolCall.ID), approvalCall[p.ApprovalID])
	}
	return ""
}

// readToolApprovalRecovering calls the renderer's ReadToolApproval. A panic or a
// runtime.Goexit is an error that ends the run with the call unapproved (fail
// closed), never an answer. The call is isolated (once per approval request,
// never per chunk) and waits for the reader however long it takes: the reader
// owns the terminal and reads ctx itself.
func readToolApprovalRecovering(ctx context.Context, reader AgentTUIToolApprovalReader, request AgentTUIToolApprovalRequest, opts TerminalSessionOptions) (response AgentTUIToolApprovalResponse, err error) {
	if f := guard.CallIsolated(context.Background(), "tool approval input", func() { response, err = reader.ReadToolApproval(ctx, request, opts) }, nil); f != nil {
		return AgentTUIToolApprovalResponse{}, f
	}
	return response, err
}

// approvalTitle is the title the approval prompt shows for a tool call. With
// an agent it is the title of the tool DEFINITION (TS: the tool-call part's
// title is `tool.title`, set by the SDK from the tool set); a title carried by
// a stream chunk never reaches the prompt, so what the model or a provider
// stream says cannot change what the user is asked to approve. Without an
// agent (a ChatTransport, whose tool set is on the server) the title the
// stream's tool part carries is the only source, as in TS.
func (r *AgentTUIRunner) approvalTitle(request AgentTUIToolApprovalRequest, stream *StreamRenderSource) string {
	if r.agent != nil {
		for _, tool := range r.agent.Tools() {
			if tool.Name == request.ToolName {
				return tool.Title
			}
		}
		return ""
	}
	if request.Title != "" {
		return request.Title
	}
	return stream.toolTitle(request.ToolCallID)
}
