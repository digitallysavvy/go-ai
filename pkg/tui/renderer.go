package tui

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rivo/uniseg"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonorder"
	"github.com/digitallysavvy/go-ai/pkg/jsonparser"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
)

var errInterrupted = errors.New("Interrupted")

const (
	colorDim       = "\x1b[2m"
	colorUser      = "\x1b[96m"
	colorAssistant = "\x1b[92m"
	colorReasoning = "\x1b[94m"
	colorTool      = "\x1b[95m"
	colorError     = "\x1b[91m"
	colorApproval  = "\x1b[93m"

	activeControls              = "↑/↓ · PgUp/PgDn · Esc/Ctrl+C"
	doneControls                = "↑/↓ · PgUp/PgDn · q/Esc/Ctrl+C"
	processingStatus            = "Processing input... " + activeControls
	processingToolResultsStatus = "Processing tool results... " + activeControls
	streamingStatus             = "Streaming... " + activeControls
	executingToolsStatus        = "Executing tools... " + activeControls
	inputCursorBlink            = 500 * time.Millisecond
)

// TerminalRendererOptions configures TerminalRenderer.
type TerminalRendererOptions struct {
	Input              io.Reader
	Output             io.Writer
	FrameBuffer        *TerminalFrameBuffer
	Tools              TerminalPartDisplayMode
	Reasoning          TerminalPartDisplayMode
	ResponseStatistics ResponseStatisticsMode
	ContextSize        int
	Columns            int
	Rows               int
}

// TerminalSessionOptions configures a prompt or render session.
type TerminalSessionOptions struct {
	Title              string
	TitleSet           bool
	InitialPrompt      string
	SubmittedPrompt    string
	SubmittedPromptSet bool
	WaitForExit        bool
	WaitForExitSet     bool
	ContinueSession    bool
	Tools              TerminalPartDisplayMode
	Reasoning          TerminalPartDisplayMode
	ResponseStatistics ResponseStatisticsMode
	ContextSize        int
}

// keyListenerWindDownTimeout bounds how long the renderer waits, once the
// stream has ended, for the stream-key listener to return (a variable so tests
// can shorten it).
var keyListenerWindDownTimeout = 5 * time.Second

// TerminalRenderer renders agent streams as ANSI terminal frames.
type TerminalRenderer struct {
	mu                 sync.Mutex
	input              io.Reader
	output             io.Writer
	frameBuffer        *TerminalFrameBuffer
	interactive        bool
	tools              TerminalPartDisplayMode
	reasoning          TerminalPartDisplayMode
	responseStatistics ResponseStatisticsMode
	defaultContextSize int
	columns            int
	rows               int
	columnsFixed       bool
	rowsFixed          bool
	keyReader          *bufio.Reader
	scrollOffset       int
	restoreRawMode     func()
	stopResizeWatcher  func()

	sections       []chatSection
	title          string
	status         string
	totalTokens    *int64
	outputTokens   *int64
	outputTokensPS *float64
	lastPaint      paintState
	streamCounter  int
	lastStreamID   string

	// pendingToolResults is set once a tool output arrived in this stream, so
	// the next step shows "Processing tool results..." (TS
	// hasPendingToolResults).
	pendingToolResults bool

	// approvalSectionID is the section of the tool call that awaits an
	// approval decision (TS #toolApprovalSectionId); empty when none does.
	approvalSectionID string
}

type paintState struct {
	input         string
	inputActive   bool
	cursorVisible bool
	contextSize   int
}

type chatSectionKind string

const (
	sectionUser      chatSectionKind = "user"
	sectionAssistant chatSectionKind = "assistant"
	sectionReasoning chatSectionKind = "reasoning"
	sectionTool      chatSectionKind = "tool"
	sectionApproval  chatSectionKind = "approval"
	sectionError     chatSectionKind = "error"
)

type chatSection struct {
	kind       chatSectionKind
	title      string
	rightTitle string
	content    string
	collapsed  bool
	id         string
}

type toolSectionState struct {
	id               string
	toolName         string
	title            string
	input            map[string]interface{}
	inputText        string
	output           interface{}
	errorText        string
	deniedReason     string
	status           string
	providerExecuted bool
	// inputComplete is set once the full input arrived (TS input-available).
	inputComplete bool
	// outputDenied is set once the tool output was denied (TS
	// output-denied); a denied approval response alone renders as a plain
	// tool section with the "denied" status (TS approval-responded).
	outputDenied bool
}

func NewTerminalRenderer(options TerminalRendererOptions) *TerminalRenderer {
	input := options.Input
	if input == nil {
		input = os.Stdin
	}
	output := options.Output
	if output == nil {
		output = os.Stdout
	}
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
	frameBuffer := options.FrameBuffer
	if frameBuffer == nil {
		frameBuffer = NewTerminalFrameBuffer(output)
	}
	columns := options.Columns
	rows := options.Rows
	return &TerminalRenderer{
		input:              input,
		output:             output,
		frameBuffer:        frameBuffer,
		tools:              tools,
		reasoning:          reasoning,
		responseStatistics: stats,
		defaultContextSize: options.ContextSize,
		columns:            columns,
		rows:               rows,
		columnsFixed:       options.Columns > 0,
		rowsFixed:          options.Rows > 0,
		status:             streamingStatus,
	}
}

func (r *TerminalRenderer) ReadPrompt(ctx context.Context, options TerminalSessionOptions) (string, bool, error) {
	inputText := options.InitialPrompt
	contextSize := effectiveContextSize(options.ContextSize, r.defaultContextSize)
	cursorVisible := true
	r.mu.Lock()
	r.startLocked(options)
	r.status = "Type a prompt and press Enter · " + activeControls
	r.paintLocked(inputText, true, cursorVisible, contextSize)
	r.mu.Unlock()
	blinkDone := make(chan struct{})
	defer close(blinkDone)
	// The blink repaint writes to the caller's output writer: a fault there ends
	// the blink and is recorded as an error section (the lock is released by
	// the deferred unlock, so the record below can take it).
	blink := func() bool {
		r.mu.Lock()
		defer r.mu.Unlock()
		select {
		case <-blinkDone:
			return false
		default:
		}
		cursorVisible = !cursorVisible
		r.paintLocked(inputText, true, cursorVisible, contextSize)
		return true
	}
	guard.Go("cursor blink", func() {
		ticker := time.NewTicker(inputCursorBlink)
		defer ticker.Stop()
		for {
			select {
			case <-blinkDone:
				return
			case <-ticker.C:
				if !blink() {
					return
				}
			}
		}
	}, func(f *guard.Fault) {
		if f != nil {
			r.mu.Lock()
			defer r.mu.Unlock()
			r.addErrorSectionLocked("Error", f.Error())
		}
	})

	for {
		key, err := readTerminalKey(ctx, r.input, &r.keyReader)
		if err != nil {
			if errors.Is(err, io.EOF) {
				return "", false, nil
			}
			return "", false, err
		}
		switch key.Type {
		case TerminalKeyCharacter:
			r.mu.Lock()
			inputText += key.Value
			cursorVisible = true
			r.paintLocked(inputText, true, cursorVisible, contextSize)
			r.mu.Unlock()
		case TerminalKeyBackspace:
			r.mu.Lock()
			inputText = dropLastRune(inputText)
			cursorVisible = true
			r.paintLocked(inputText, true, cursorVisible, contextSize)
			r.mu.Unlock()
		case TerminalKeyEnter:
			r.mu.Lock()
			cursorVisible = true
			r.status = processingStatus
			r.addUserSectionLocked(inputText, contextSize)
			r.paintLocked("", false, cursorVisible, contextSize)
			r.mu.Unlock()
			return inputText, true, nil
		case TerminalKeyUp:
			r.mu.Lock()
			r.handleScroll("up", 1)
			r.paintLocked(inputText, true, cursorVisible, contextSize)
			r.mu.Unlock()
		case TerminalKeyDown:
			r.mu.Lock()
			r.handleScroll("down", 1)
			r.paintLocked(inputText, true, cursorVisible, contextSize)
			r.mu.Unlock()
		case TerminalKeyPageUp:
			r.mu.Lock()
			r.handleScroll("up", r.bodyContentHeight())
			r.paintLocked(inputText, true, cursorVisible, contextSize)
			r.mu.Unlock()
		case TerminalKeyPageDown:
			r.mu.Lock()
			r.handleScroll("down", r.bodyContentHeight())
			r.paintLocked(inputText, true, cursorVisible, contextSize)
			r.mu.Unlock()
		case TerminalKeyCtrlL:
			r.mu.Lock()
			r.frameBuffer.Reset()
			r.paintLocked(inputText, true, cursorVisible, contextSize)
			r.mu.Unlock()
		case TerminalKeyEscape, TerminalKeyCtrlC:
			r.mu.Lock()
			r.stopLocked()
			r.mu.Unlock()
			return "", false, errInterrupted
		}
	}
}

func (r *TerminalRenderer) RenderStream(ctx context.Context, result AgentTUIStreamResult, options TerminalSessionOptions) ([]types.Message, error) {
	if result.Stream == nil {
		return nil, fmt.Errorf("stream is required")
	}
	contextSize := effectiveContextSize(options.ContextSize, r.defaultContextSize)
	r.mu.Lock()
	r.startLocked(options)
	r.status = processingStatus
	r.totalTokens = nil
	r.outputTokens = nil
	r.outputTokensPS = nil
	r.pendingToolResults = false
	if options.SubmittedPromptSet || options.SubmittedPrompt != "" {
		r.addSubmittedPromptLocked(options.SubmittedPrompt, contextSize)
	}
	streamID := r.nextStreamSectionIDLocked(options)
	r.paintLocked("", false, true, contextSize)
	r.mu.Unlock()

	display := displayModes{
		tools:              effectivePartMode(options.Tools, r.tools),
		reasoning:          effectivePartMode(options.Reasoning, r.reasoning),
		responseStatistics: effectiveStatsMode(options.ResponseStatistics, r.responseStatistics),
	}
	model := newRenderModel(display, streamID)
	streamCtx, cancelStream := context.WithCancel(ctx)
	defer cancelStream()
	interrupt := make(chan struct{}, 1)
	// listenerDone is closed when the stream-key listener has returned. The
	// renderer waits for it before it paints the final status, so a key the
	// user presses after "Done" is read by waitForExit, never swallowed (or
	// raced over the shared key reader) by a listener that is still winding down.
	listenerDone := make(chan struct{})
	if _, ok := r.input.(TerminalKeyReader); ok || isTerminalInput(r.input) {
		// The caller's key reader runs here: a panic or a runtime.Goexit must not
		// end the process or the renderer, it ends the listener like a read
		// error; the guard's done closes listenerDone after the fault is recorded.
		guard.Go("the key reader", func() {
			r.listenForStreamKeys(streamCtx, cancelStream, interrupt, options)
		}, func(f *guard.Fault) {
			defer close(listenerDone)
			if f != nil {
				// Not silent: the fault becomes an error section of the
				// render (a panic while recording it is dropped by the guard).
				r.mu.Lock()
				defer r.mu.Unlock()
				r.addErrorSectionLocked("Error", f.Error())
			}
		})
	} else {
		close(listenerDone)
	}

	for {
		chunk, err := result.Stream.Next(streamCtx)
		if err == io.EOF {
			break
		}
		if err != nil {
			select {
			case <-interrupt:
				if result.Abort != nil {
					result.Abort()
				}
				r.mu.Lock()
				r.status = "Interrupted"
				r.paintLocked("", false, true, contextSize)
				// TS stops the session on an interrupt whatever continueSession is.
				r.stopLocked()
				r.mu.Unlock()
				return nil, errInterrupted
			default:
			}
			if errors.Is(err, context.Canceled) {
				if result.Abort != nil {
					result.Abort()
				}
				r.mu.Lock()
				r.status = "Interrupted"
				r.paintLocked("", false, true, contextSize)
				// TS stops the session on an interrupt whatever continueSession is.
				r.stopLocked()
				r.mu.Unlock()
				return nil, errInterrupted
			}
			r.mu.Lock()
			r.addErrorSectionLocked("Error", err.Error())
			r.mu.Unlock()
			break
		}
		if chunk == nil {
			continue
		}
		r.mu.Lock()
		r.observeStatus(chunk)
		model.apply(*chunk)
		if (chunk.Type == provider.ChunkTypeFinish || chunk.Type == provider.ChunkTypeUsage) && chunk.Usage != nil {
			r.applyUsage(*chunk.Usage)
		}
		if chunk.Type == provider.ChunkTypeError {
			// TS adds the section when it observes the chunk and again from
			// readUIMessageStream's onError, which fires for the same chunk.
			text := streamChunkErrorText(*chunk)
			r.addErrorSectionLocked("Error", text)
			r.addErrorSectionLocked("Error", text)
		}
		r.renderModel(model, display)
		r.paintLocked("", false, true, contextSize)
		r.mu.Unlock()
	}

	cancelStream()
	// A key reader that honours its ctx returns at once. One that does not
	// must not hang the renderer after the stream ended: give up waiting.
	select {
	case <-listenerDone:
	case <-time.After(keyListenerWindDownTimeout):
	}

	finalStep := result.Stream.FinalStep()
	r.mu.Lock()
	if finalStep.Usage.TotalTokens != nil || finalStep.Usage.OutputTokens != nil {
		r.applyUsage(finalStep.Usage)
	}
	if finalStep.Performance.OutputTokensPerSecond != nil {
		r.outputTokensPS = finalStep.Performance.OutputTokensPerSecond
	}
	r.renderModel(model, display)
	r.status = finalStatus(options.ContinueSession)
	r.paintLocked("", false, true, contextSize)
	r.mu.Unlock()
	cancelStream()
	if err := r.waitForExit(ctx, options); err != nil {
		if errors.Is(err, errInterrupted) || errors.Is(err, context.Canceled) {
			if result.Abort != nil {
				result.Abort()
			}
			r.mu.Lock()
			r.status = "Interrupted"
			r.paintLocked("", false, true, contextSize)
			// TS stops the session on an interrupt whatever continueSession is.
			r.stopLocked()
			r.mu.Unlock()
			return nil, errInterrupted
		}
		return nil, err
	}
	if !options.ContinueSession {
		r.mu.Lock()
		r.stopLocked()
		r.mu.Unlock()
	}
	return result.Stream.ResponseMessages(), nil
}

func (r *TerminalRenderer) ReadToolApproval(ctx context.Context, request AgentTUIToolApprovalRequest, options TerminalSessionOptions) (AgentTUIToolApprovalResponse, error) {
	contextSize := effectiveContextSize(options.ContextSize, r.defaultContextSize)
	r.mu.Lock()
	r.startLocked(options)
	r.status = "Approve " + formatToolApprovalTitle(request) + "? y/n · " + activeControls
	finishToolApprovalRequest := r.showToolApprovalRequestLocked(request)
	r.paintLocked("", false, true, contextSize)
	r.mu.Unlock()

	for {
		key, err := readTerminalKey(ctx, r.input, &r.keyReader)
		if err != nil {
			r.mu.Lock()
			if errors.Is(err, io.EOF) {
				finishToolApprovalRequest("denied")
				r.mu.Unlock()
				return AgentTUIToolApprovalResponse{Approved: false, Reason: "Denied by user."}, nil
			}
			r.approvalSectionID = ""
			r.mu.Unlock()
			return AgentTUIToolApprovalResponse{}, err
		}
		switch key.Type {
		case TerminalKeyCharacter:
			switch strings.ToLower(key.Value) {
			case "y":
				r.mu.Lock()
				// 25972d7857: y is ignored until the end of the input was shown.
				if r.toolApprovalContinuesBelowViewportLocked() {
					r.mu.Unlock()
					continue
				}
				r.status = "Approved · " + processingStatus
				finishToolApprovalRequest("approved")
				r.paintLocked("", false, true, contextSize)
				r.mu.Unlock()
				return AgentTUIToolApprovalResponse{Approved: true}, nil
			case "n":
				r.mu.Lock()
				r.status = "Denied · " + processingStatus
				finishToolApprovalRequest("denied")
				r.paintLocked("", false, true, contextSize)
				r.mu.Unlock()
				return AgentTUIToolApprovalResponse{Approved: false, Reason: "Denied by user."}, nil
			}
		case TerminalKeyUp:
			r.mu.Lock()
			r.handleScroll("up", 1)
			r.paintLocked("", false, true, contextSize)
			r.mu.Unlock()
		case TerminalKeyDown:
			r.mu.Lock()
			r.handleScroll("down", 1)
			r.paintLocked("", false, true, contextSize)
			r.mu.Unlock()
		case TerminalKeyPageUp:
			r.mu.Lock()
			r.handleScroll("up", r.bodyContentHeight())
			r.paintLocked("", false, true, contextSize)
			r.mu.Unlock()
		case TerminalKeyPageDown:
			r.mu.Lock()
			r.handleScroll("down", r.bodyContentHeight())
			r.paintLocked("", false, true, contextSize)
			r.mu.Unlock()
		case TerminalKeyCtrlL:
			r.mu.Lock()
			r.frameBuffer.Reset()
			r.paintLocked("", false, true, contextSize)
			r.mu.Unlock()
		case TerminalKeyEscape, TerminalKeyCtrlC:
			r.mu.Lock()
			r.stopLocked()
			r.mu.Unlock()
			return AgentTUIToolApprovalResponse{}, errInterrupted
		}
	}
}

// showToolApprovalRequestLocked shows the tool call that the next approval
// decision applies to: its section is expanded with the exact input, marked as
// the one awaiting the decision, and scrolled into view, whatever the tool
// display mode (TS showToolApprovalRequest, 2d2fc466c4). It returns a function
// that records the decision in the section header and restores how the section
// was displayed before.
func (r *TerminalRenderer) showToolApprovalRequestLocked(request AgentTUIToolApprovalRequest) func(decision string) {
	prefix := ""
	if r.lastStreamID != "" {
		prefix = r.lastStreamID + ":"
	}
	id := prefix + "tool:" + request.ToolCallID
	var previous *chatSection
	for i := range r.sections {
		if r.sections[i].id == id {
			section := r.sections[i]
			previous = &section
			break
		}
	}

	r.approvalSectionID = id
	r.upsertSection(chatSection{
		id:         id,
		kind:       sectionApproval,
		title:      "Tool · " + nonEmpty(request.Title, request.ToolName),
		rightTitle: "approve? y/n",
		content:    approvalInputText(request),
	})
	r.scrollSectionIntoViewLocked(id)

	return func(decision string) {
		if previous != nil {
			restored := *previous
			restored.rightTitle = decision
			r.upsertSection(restored)
		} else {
			// the section only existed for the decision, e.g. with hidden tools:
			kept := r.sections[:0]
			for _, section := range r.sections {
				if section.id != id {
					kept = append(kept, section)
				}
			}
			r.sections = kept
		}
		r.approvalSectionID = ""
		r.scrollOffset = 0
	}
}

// scrollSectionIntoViewLocked ends the section at the bottom of the viewport,
// or starts it at the top when it is taller than the viewport.
func (r *TerminalRenderer) scrollSectionIntoViewLocked(id string) {
	start, end, ok := r.sectionLineRange(id)
	if !ok {
		return
	}
	height := r.bodyContentHeight()
	firstVisibleLine := minInt(start, end-height)
	r.scrollOffset = r.clampScrollOffset(r.bodyLineCount() - height - firstVisibleLine)
}

// toolApprovalContinuesBelowViewportLocked reports whether the input of the
// tool call that awaits the approval decision continues below the visible part
// of the transcript.
func (r *TerminalRenderer) toolApprovalContinuesBelowViewportLocked() bool {
	if r.approvalSectionID == "" {
		return false
	}
	_, end, ok := r.sectionLineRange(r.approvalSectionID)
	if !ok {
		return false
	}
	height := r.bodyContentHeight()
	firstVisibleLine := maxInt(0, r.bodyLineCount()-height-r.scrollOffset)
	// the last line of the section is its border:
	return end-1 > firstVisibleLine+height
}

func (r *TerminalRenderer) sectionLineRange(id string) (start, end int, ok bool) {
	width := r.width() - 4
	for _, section := range r.sections {
		end = start + len(renderSectionLines(section, width))
		if section.id == id {
			return start, end, true
		}
		start = end
	}
	return 0, 0, false
}

// handleResizeLocked repaints after a terminal resize, keeping the tool call
// that awaits an approval decision in view.
func (r *TerminalRenderer) handleResizeLocked() {
	if r.approvalSectionID != "" {
		r.scrollSectionIntoViewLocked(r.approvalSectionID)
	}
	r.frameBuffer.Reset()
	r.repaintLastLocked()
}

func (r *TerminalRenderer) Stop() {
	r.mu.Lock()
	r.stopLocked()
	r.mu.Unlock()
}

func (r *TerminalRenderer) startLocked(options TerminalSessionOptions) {
	if options.TitleSet || options.Title != "" {
		r.title = options.Title
	}
	if r.interactive {
		return
	}
	r.interactive = true
	r.frameBuffer.Reset()
	_, _ = io.WriteString(r.output, "\x1b[?1049h\x1b[?25l")
	if r.restoreRawMode == nil {
		r.restoreRawMode = enableRawTerminalMode(r.input)
	}
	if r.stopResizeWatcher == nil {
		r.stopResizeWatcher = startTerminalResizeWatcher(r.output, func() {
			r.mu.Lock()
			defer r.mu.Unlock()
			r.handleResizeLocked()
		})
	}
}

func (r *TerminalRenderer) stopLocked() {
	r.approvalSectionID = ""
	if !r.interactive {
		return
	}
	if r.restoreRawMode != nil {
		r.restoreRawMode()
		r.restoreRawMode = nil
	}
	if r.stopResizeWatcher != nil {
		r.stopResizeWatcher()
		r.stopResizeWatcher = nil
	}
	_, _ = io.WriteString(r.output, "\x1b[?25h\x1b[?1049l")
	r.frameBuffer.Reset()
	r.interactive = false
}

// observeStatus mirrors TS observeUIMessageStream: statusForStreamChunk takes
// precedence, then any chunk that starts visible assistant output switches to
// the streaming status.
func (r *TerminalRenderer) observeStatus(chunk *provider.StreamChunk) {
	next := ""
	switch chunk.Type {
	case provider.ChunkTypeStartStep:
		if r.pendingToolResults {
			next = processingToolResultsStatus
		} else {
			next = processingStatus
		}
		r.pendingToolResults = false
	case provider.ChunkTypeToolResult:
		// A result that only asks for approval is not a tool output.
		if _, inputErr := chunk.Raw.(toolInputErrorMarker); inputErr {
			// TS tool-input-error does not change the status line.
		} else if chunk.ToolResult == nil || chunk.ToolResult.ApprovalStatus != types.ToolApprovalStatusUserApproval {
			next = processingToolResultsStatus
			r.pendingToolResults = true
		}
	case provider.ChunkTypeToolOutputDenied:
		next = processingToolResultsStatus
		r.pendingToolResults = true
	case provider.ChunkTypeToolCall:
		next = executingToolsStatus
	case provider.ChunkTypeToolApprovalResponse:
		if chunk.ToolApprovalResponse != nil && chunk.ToolApprovalResponse.Approved {
			next = executingToolsStatus
		}
	}
	if next != "" {
		r.status = next
		return
	}
	switch chunk.Type {
	case provider.ChunkTypeTextStart, provider.ChunkTypeText, provider.ChunkTypeReasoningStart, provider.ChunkTypeReasoning, provider.ChunkTypeToolInputStart, provider.ChunkTypeToolInputDelta:
		r.status = streamingStatus
	}
}

// withLock runs fn under r.mu with a deferred unlock: a fault of the caller's
// output writer in a paint must not leave the lock held (the fault's done
// records it under the same lock).
func (r *TerminalRenderer) withLock(fn func()) {
	r.mu.Lock()
	defer r.mu.Unlock()
	fn()
}

func (r *TerminalRenderer) listenForStreamKeys(ctx context.Context, cancelStream context.CancelFunc, interrupt chan<- struct{}, options TerminalSessionOptions) {
	for {
		key, err := readTerminalKey(ctx, r.input, &r.keyReader)
		if err != nil {
			return
		}
		switch key.Type {
		case TerminalKeyUp:
			r.withLock(func() {
				r.handleScroll("up", 1)
				r.paintLocked("", false, true, effectiveContextSize(options.ContextSize, r.defaultContextSize))
			})
		case TerminalKeyDown:
			r.withLock(func() {
				r.handleScroll("down", 1)
				r.paintLocked("", false, true, effectiveContextSize(options.ContextSize, r.defaultContextSize))
			})
		case TerminalKeyPageUp:
			r.withLock(func() {
				r.handleScroll("up", r.bodyContentHeight())
				r.paintLocked("", false, true, effectiveContextSize(options.ContextSize, r.defaultContextSize))
			})
		case TerminalKeyPageDown:
			r.withLock(func() {
				r.handleScroll("down", r.bodyContentHeight())
				r.paintLocked("", false, true, effectiveContextSize(options.ContextSize, r.defaultContextSize))
			})
		case TerminalKeyCtrlL:
			r.withLock(func() {
				r.frameBuffer.Reset()
				r.paintLocked("", false, true, effectiveContextSize(options.ContextSize, r.defaultContextSize))
			})
		case TerminalKeyEscape, TerminalKeyCtrlC:
			select {
			case interrupt <- struct{}{}:
			default:
			}
			cancelStream()
			return
		}
	}
}

func (r *TerminalRenderer) waitForExit(ctx context.Context, options TerminalSessionOptions) error {
	if (options.WaitForExitSet && !options.WaitForExit) || !supportsTerminalWaitInput(r.input) {
		return nil
	}
	for {
		key, err := readTerminalKey(ctx, r.input, &r.keyReader)
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
		switch key.Type {
		case TerminalKeyUp:
			r.mu.Lock()
			r.handleScroll("up", 1)
			r.paintLocked("", false, true, effectiveContextSize(options.ContextSize, r.defaultContextSize))
			r.mu.Unlock()
		case TerminalKeyDown:
			r.mu.Lock()
			r.handleScroll("down", 1)
			r.paintLocked("", false, true, effectiveContextSize(options.ContextSize, r.defaultContextSize))
			r.mu.Unlock()
		case TerminalKeyPageUp:
			r.mu.Lock()
			r.handleScroll("up", r.bodyContentHeight())
			r.paintLocked("", false, true, effectiveContextSize(options.ContextSize, r.defaultContextSize))
			r.mu.Unlock()
		case TerminalKeyPageDown:
			r.mu.Lock()
			r.handleScroll("down", r.bodyContentHeight())
			r.paintLocked("", false, true, effectiveContextSize(options.ContextSize, r.defaultContextSize))
			r.mu.Unlock()
		case TerminalKeyCtrlL:
			r.mu.Lock()
			r.frameBuffer.Reset()
			r.paintLocked("", false, true, effectiveContextSize(options.ContextSize, r.defaultContextSize))
			r.mu.Unlock()
		case TerminalKeyEscape:
			return nil
		case TerminalKeyCtrlC:
			return nil
		case TerminalKeyCharacter:
			if key.Value == "q" {
				return nil
			}
		}
	}
}

func supportsTerminalWaitInput(input io.Reader) bool {
	if _, ok := input.(TerminalKeyReader); ok {
		return true
	}
	return isTerminalInput(input)
}

func (r *TerminalRenderer) nextStreamSectionIDLocked(options TerminalSessionOptions) string {
	if !options.SubmittedPromptSet && r.lastStreamID != "" {
		return r.lastStreamID
	}
	r.streamCounter++
	r.lastStreamID = "response-" + strconv.Itoa(r.streamCounter)
	return r.lastStreamID
}

func (r *TerminalRenderer) renderModel(model *renderModel, display displayModes) {
	previous := r.bodyLineCount()
	activeSectionIDs := map[string]bool{}
	for _, section := range model.sections() {
		if section.kind == sectionAssistant {
			section.rightTitle = formatResponseStatistics(r.totalTokens, r.outputTokens, r.outputTokensPS, display.responseStatistics)
		}
		if section.id != "" {
			activeSectionIDs[section.id] = true
		}
		r.upsertSection(section)
	}
	r.removeStaleAssistantSections(model.sectionIDPrefix(), activeSectionIDs)
	r.adjustScrollAfterBodyChange(previous)
}

func (r *TerminalRenderer) applyUsage(usage types.Usage) {
	total := usage.TotalTokens
	if total == nil && usage.InputTokens != nil && usage.OutputTokens != nil {
		value := *usage.InputTokens + *usage.OutputTokens
		total = &value
	}
	if total != nil {
		r.totalTokens = total
	}
	if usage.OutputTokens != nil {
		r.outputTokens = usage.OutputTokens
	}
}

func (r *TerminalRenderer) addSubmittedPromptLocked(prompt string, contextSize int) {
	if len(r.sections) > 0 {
		last := r.sections[len(r.sections)-1]
		if last.kind == sectionUser && last.content == prompt {
			return
		}
	}
	r.addUserSectionLocked(prompt, contextSize)
}

func (r *TerminalRenderer) addUserSectionLocked(prompt string, contextSize int) {
	previous := r.bodyLineCount()
	r.sections = append(r.sections, chatSection{kind: sectionUser, title: "User", content: prompt})
	r.adjustScrollAfterBodyChange(previous)
	r.paintLocked("", false, true, contextSize)
}

func (r *TerminalRenderer) addErrorSectionLocked(title, content string) {
	previous := r.bodyLineCount()
	r.sections = append(r.sections, chatSection{kind: sectionError, title: title, content: content})
	r.adjustScrollAfterBodyChange(previous)
}

func (r *TerminalRenderer) upsertSection(section chatSection) {
	if section.id != "" {
		for i := range r.sections {
			if r.sections[i].id == section.id {
				r.sections[i] = section
				return
			}
		}
	}
	r.sections = append(r.sections, section)
}

func (r *TerminalRenderer) removeStaleAssistantSections(prefix string, activeSectionIDs map[string]bool) {
	if prefix == "" {
		return
	}
	var next []chatSection
	for _, section := range r.sections {
		if section.id == "" || !strings.HasPrefix(section.id, prefix) || activeSectionIDs[section.id] {
			next = append(next, section)
		}
	}
	r.sections = next
}

func (r *TerminalRenderer) paintLocked(input string, inputActive bool, cursorVisible bool, contextSize int) {
	r.lastPaint = paintState{input: input, inputActive: inputActive, cursorVisible: cursorVisible, contextSize: contextSize}
	frame := renderScreenViewport(screenViewportState{
		width:            r.width(),
		height:           r.height(),
		title:            r.title,
		rightTitle:       formatTokenCount(r.totalTokens, contextSize),
		visibleBodyLines: r.visibleBodyLines(),
		input:            input,
		inputActive:      inputActive,
		cursorVisible:    cursorVisible,
		status:           r.paintStatusLocked(),
	})
	r.frameBuffer.Present(frame)
}

func (r *TerminalRenderer) paintStatusLocked() string {
	if r.toolApprovalContinuesBelowViewportLocked() {
		return "Scroll to the end to approve · n to deny · " + activeControls
	}
	return r.status
}

func (r *TerminalRenderer) repaintLastLocked() {
	state := r.lastPaint
	r.paintLocked(state.input, state.inputActive, state.cursorVisible, state.contextSize)
}

func (r *TerminalRenderer) visibleBodyLines() []string {
	if len(r.sections) == 0 {
		return []string{"Waiting for input..."}
	}
	contentHeight := r.bodyContentHeight()
	totalLineCount := r.bodyLineCount()
	start := maxInt(0, totalLineCount-contentHeight-r.scrollOffset)
	end := start + contentHeight
	var lines []string
	sectionStart := 0
	sectionWidth := r.width() - 4
	for _, section := range r.sections {
		sectionLines := renderSectionLines(section, sectionWidth)
		sectionEnd := sectionStart + len(sectionLines)
		if sectionEnd > start && sectionStart < end {
			from := maxInt(0, start-sectionStart)
			to := minInt(len(sectionLines), end-sectionStart)
			lines = append(lines, sectionLines[from:to]...)
		}
		if len(lines) >= contentHeight {
			break
		}
		sectionStart = sectionEnd
	}
	return lines
}

func (r *TerminalRenderer) bodyContentHeight() int {
	return maxInt(1, r.height()-5)
}

func (r *TerminalRenderer) bodyLineCount() int {
	if len(r.sections) == 0 {
		return 1
	}
	count := 0
	sectionWidth := r.width() - 4
	for _, section := range r.sections {
		count += len(renderSectionLines(section, sectionWidth))
	}
	return count
}

func (r *TerminalRenderer) width() int {
	if r.columnsFixed {
		return maxInt(20, r.columns)
	}
	if columns, _ := terminalOutputSize(r.output); columns > 0 {
		return maxInt(20, columns)
	}
	return maxInt(20, terminalColumns())
}

func (r *TerminalRenderer) height() int {
	if r.rowsFixed {
		return maxInt(8, r.rows)
	}
	if _, rows := terminalOutputSize(r.output); rows > 0 {
		return maxInt(8, rows)
	}
	return 24
}

func (r *TerminalRenderer) handleScroll(direction string, lines int) {
	delta := lines
	if direction == "down" {
		delta = -lines
	}
	r.scrollOffset = r.clampScrollOffset(r.scrollOffset + delta)
}

func (r *TerminalRenderer) adjustScrollAfterBodyChange(previousBodyLineCount int) {
	if r.scrollOffset == 0 {
		return
	}
	delta := r.bodyLineCount() - previousBodyLineCount
	r.scrollOffset = r.clampScrollOffset(r.scrollOffset + delta)
}

func (r *TerminalRenderer) clampScrollOffset(offset int) int {
	maxOffset := maxInt(0, r.bodyLineCount()-r.bodyContentHeight())
	return minInt(maxInt(0, offset), maxOffset)
}

type displayModes struct {
	tools              TerminalPartDisplayMode
	reasoning          TerminalPartDisplayMode
	responseStatistics ResponseStatisticsMode
}

type renderModel struct {
	display      displayModes
	streamID     string
	order        []string
	text         map[string]string
	reasoning    map[string]string
	tools        map[string]*toolSectionState
	activeTextID string
	approvals    map[string]string // approval id -> tool call id
}

func newRenderModel(display displayModes, streamID string) *renderModel {
	return &renderModel{
		display:   display,
		streamID:  streamID,
		text:      map[string]string{},
		reasoning: map[string]string{},
		tools:     map[string]*toolSectionState{},
		approvals: map[string]string{},
	}
}

func (m *renderModel) apply(chunk provider.StreamChunk) {
	switch chunk.Type {
	case provider.ChunkTypeTextStart:
		id := nonEmpty(chunk.ID, "text")
		m.ensureOrder("text:" + id)
		m.activeTextID = id
	case provider.ChunkTypeText:
		id := nonEmpty(chunk.ID, m.activeTextID)
		if id == "" {
			id = "text"
		}
		m.ensureOrder("text:" + id)
		m.activeTextID = id
		m.text[id] += chunk.Text
	case provider.ChunkTypeTextEnd:
		if chunk.ID == m.activeTextID {
			m.activeTextID = ""
		}
	case provider.ChunkTypeReasoningStart:
		id := nonEmpty(chunk.ID, "reasoning")
		m.ensureOrder("reasoning:" + id)
	case provider.ChunkTypeReasoning:
		id := nonEmpty(chunk.ID, "reasoning")
		m.ensureOrder("reasoning:" + id)
		m.reasoning[id] += chunk.Reasoning
	case provider.ChunkTypeToolInputStart:
		if chunk.ToolCall != nil {
			tool := m.ensureTool(chunk.ToolCall.ID, chunk.ToolCall.ToolName, chunk.ToolCall.Title)
			tool.status = "waiting"
		} else if chunk.ID != "" {
			tool := m.ensureTool(chunk.ID, "", "")
			tool.status = "waiting"
		}
	case provider.ChunkTypeToolInputDelta:
		if chunk.ToolCall != nil {
			tool := m.ensureTool(chunk.ToolCall.ID, chunk.ToolCall.ToolName, chunk.ToolCall.Title)
			tool.inputText += chunk.Text
			tool.status = "waiting"
		} else if chunk.ID != "" {
			tool := m.ensureTool(chunk.ID, "", "")
			tool.inputText += chunk.Text
			tool.status = "waiting"
		}
	case provider.ChunkTypeToolInputEnd:
		if chunk.ToolCall != nil {
			m.ensureTool(chunk.ToolCall.ID, chunk.ToolCall.ToolName, chunk.ToolCall.Title)
		} else if chunk.ID != "" {
			m.ensureTool(chunk.ID, "", "")
		}
	case provider.ChunkTypeToolCall:
		if chunk.ToolCall != nil {
			tool := m.ensureTool(chunk.ToolCall.ID, chunk.ToolCall.ToolName, chunk.ToolCall.Title)
			tool.input = chunk.ToolCall.Arguments
			tool.inputText = chunk.ToolCall.RawArguments
			tool.inputComplete = true
			tool.providerExecuted = chunk.ToolCall.ProviderExecuted
			tool.status = "executing"
		}
	case provider.ChunkTypeToolApprovalRequest:
		if req := chunk.ToolApprovalRequest; req != nil {
			tool := m.ensureTool(nonEmpty(req.ToolCallID, req.ToolCall.ID), req.ToolCall.ToolName, req.ToolCall.Title)
			if tool.input == nil && req.ToolCall.Arguments != nil {
				tool.input = req.ToolCall.Arguments
			}
			tool.status = "approval requested"
			if req.ApprovalID != "" {
				m.approvals[req.ApprovalID] = tool.id
			}
		}
	case provider.ChunkTypeToolApprovalResponse:
		if resp := chunk.ToolApprovalResponse; resp != nil {
			id := nonEmpty(m.approvals[resp.ApprovalID], resp.ToolCallID, resp.ToolCall.ID)
			if id != "" {
				tool := m.ensureTool(id, resp.ToolCall.ToolName, resp.ToolCall.Title)
				if resp.Approved {
					tool.status = "executing"
				} else {
					tool.status = "denied"
					tool.deniedReason = nonEmpty(resp.Reason, "denied")
				}
			}
		}
	case provider.ChunkTypeToolOutputDenied:
		if chunk.ToolResult != nil {
			tool := m.ensureTool(chunk.ToolResult.ToolCallID, chunk.ToolResult.ToolName, chunk.ToolResult.Title)
			tool.status = "denied"
			tool.outputDenied = true
			tool.deniedReason = nonEmpty(tool.deniedReason, "denied")
		}
	case provider.ChunkTypeToolResult:
		if chunk.ToolResult != nil {
			tool := m.ensureTool(chunk.ToolResult.ToolCallID, chunk.ToolResult.ToolName, chunk.ToolResult.Title)
			// A result that carries no input (an approval request or an
			// output chunk from a ChatTransport) keeps the input the call
			// already had, like TS where the part retains its input.
			if chunk.ToolResult.Input != nil {
				tool.input = chunk.ToolResult.Input
			}
			tool.inputComplete = true
			tool.output = chunk.ToolResult.Result
			tool.status = "done"
			if chunk.ToolResult.Error != nil {
				tool.errorText = chunk.ToolResult.Error.Error()
			}
			switch chunk.ToolResult.ApprovalStatus {
			case types.ToolApprovalStatusUserApproval:
				tool.status = "approval requested"
				tool.output = nil
				if chunk.ToolResult.ApprovalID != "" {
					m.approvals[chunk.ToolResult.ApprovalID] = tool.id
				}
			case types.ToolApprovalStatusApproved:
				if chunk.ToolResult.ProviderExecuted && chunk.ToolResult.Result == nil && chunk.ToolResult.Error == nil {
					tool.status = "executing"
				}
			case types.ToolApprovalStatusDenied:
				tool.status = "denied"
				tool.outputDenied = true
				if chunk.ToolResult.ApprovalReason != nil && *chunk.ToolResult.ApprovalReason != "" {
					tool.deniedReason = *chunk.ToolResult.ApprovalReason
				} else {
					tool.deniedReason = "denied"
				}
			}
			if chunk.ToolResult.ProviderExecuted && chunk.ToolResult.Result == nil && chunk.ToolResult.Error == nil && chunk.ToolResult.ApprovalStatus == "" {
				tool.status = "executing"
			}
		}
	}
}

func (m *renderModel) ensureTool(id, name, title string) *toolSectionState {
	id = nonEmpty(id, name)
	key := "tool:" + id
	m.ensureOrder(key)
	tool := m.tools[id]
	if tool == nil {
		tool = &toolSectionState{id: id, toolName: name, title: title, status: "waiting"}
		m.tools[id] = tool
	}
	if name != "" {
		tool.toolName = name
	}
	if title != "" {
		tool.title = title
	}
	return tool
}

func (m *renderModel) ensureOrder(key string) {
	for _, existing := range m.order {
		if existing == key {
			return
		}
	}
	m.order = append(m.order, key)
}

func (m *renderModel) sections() []chatSection {
	var sections []chatSection
	visibleIndexes := map[int]bool{}
	for i, key := range m.order {
		if m.isVisible(key) {
			visibleIndexes[i] = true
		}
	}
	for i, key := range m.order {
		if !visibleIndexes[i] {
			continue
		}
		collapsed := m.shouldCollapse(i, key)
		switch {
		case strings.HasPrefix(key, "text:"):
			id := strings.TrimPrefix(key, "text:")
			content := jsTrim(m.text[id])
			sections = append(sections, chatSection{id: m.sectionID("assistant", id), kind: sectionAssistant, title: "Assistant", content: content})
		case strings.HasPrefix(key, "reasoning:"):
			id := strings.TrimPrefix(key, "reasoning:")
			sections = append(sections, chatSection{id: m.sectionID("reasoning", id), kind: sectionReasoning, title: "Reasoning", content: jsTrim(m.reasoning[id]), collapsed: collapsed})
		case strings.HasPrefix(key, "tool:"):
			id := strings.TrimPrefix(key, "tool:")
			if tool := m.tools[id]; tool != nil {
				sections = append(sections, renderToolSection(m.sectionID("tool", tool.id), tool, collapsed))
			}
		}
	}
	return sections
}

func (m *renderModel) sectionID(kind, id string) string {
	return m.sectionIDPrefix() + kind + ":" + id
}

func (m *renderModel) sectionIDPrefix() string {
	if m.streamID == "" {
		return ""
	}
	return m.streamID + ":"
}

func (m *renderModel) isVisible(key string) bool {
	switch {
	case strings.HasPrefix(key, "text:"):
		return jsTrim(m.text[strings.TrimPrefix(key, "text:")]) != ""
	case strings.HasPrefix(key, "reasoning:"):
		return m.display.reasoning != TerminalPartDisplayHidden && jsTrim(m.reasoning[strings.TrimPrefix(key, "reasoning:")]) != ""
	case strings.HasPrefix(key, "tool:"):
		return m.display.tools != TerminalPartDisplayHidden
	}
	return false
}

func (m *renderModel) shouldCollapse(index int, key string) bool {
	mode := TerminalPartDisplayFull
	if strings.HasPrefix(key, "reasoning:") {
		mode = m.display.reasoning
	} else if strings.HasPrefix(key, "tool:") {
		mode = m.display.tools
	}
	switch mode {
	case TerminalPartDisplayCollapsed:
		return true
	case TerminalPartDisplayAutoCollapsed:
		for i := index + 1; i < len(m.order); i++ {
			if m.isVisible(m.order[i]) {
				return true
			}
		}
	}
	return false
}

func renderToolSection(sectionID string, tool *toolSectionState, collapsed bool) chatSection {
	name := nonEmpty(tool.title, tool.toolName)
	title := "Tool · " + name
	if collapsed {
		// TS renders every collapsed tool, errors and denials included, as a
		// plain tool header with the status on the right.
		return chatSection{id: sectionID, kind: sectionTool, title: title, rightTitle: nonEmpty(tool.status, "waiting"), collapsed: true}
	}
	content := toolInputText(tool)
	if tool.output != nil || (tool.status == "done" && tool.errorText == "") {
		// TS output-available always prints the output, even null.
		content += "\n\nOutput:\n" + formatValue(tool.output)
	}
	if tool.errorText != "" {
		return chatSection{id: sectionID, kind: sectionError, title: "Tool Error · " + name, rightTitle: "done", content: content + "\n\nError:\n" + tool.errorText, collapsed: collapsed}
	}
	if tool.status == "denied" && tool.outputDenied {
		reason := nonEmpty(tool.deniedReason, "denied")
		return chatSection{id: sectionID, kind: sectionError, title: "Tool Denied · " + name, rightTitle: "denied", content: content + "\n\nReason: " + reason, collapsed: collapsed}
	}
	return chatSection{id: sectionID, kind: sectionTool, title: title, rightTitle: nonEmpty(tool.status, "waiting"), content: content, collapsed: collapsed}
}

// approvalInputText is the "Input:" block of an approval section. TS prints
// the input in the key order the model sent it; the raw input text keeps that
// order, so it is used when it describes the same input as request.Input.
func approvalInputText(request AgentTUIToolApprovalRequest) string {
	if tree, ok := orderedInputTree(request.RawInput, request.Input); ok {
		return "Input:\n" + prettyJSON(tree, "")
	}
	return "Input:\n" + formatValue(request.Input)
}

func formatToolApprovalTitle(request AgentTUIToolApprovalRequest) string {
	title := request.Title
	if title == "" {
		title = request.ToolName
	}
	return "tool " + escapeFormatCharacters(title)
}

// toolInputText is the "Input:" block of a tool section. TS prints
// JSON.stringify(part.input, null, 2): the input object in the key order the
// model sent it, or, while the input is still streaming, the repaired partial
// JSON parsed so far.
func toolInputText(tool *toolSectionState) string {
	if tool.inputComplete || tool.input != nil {
		if tree, ok := orderedToolInput(tool); ok {
			return "Input:\n" + prettyJSON(tree, "")
		}
		if tool.input != nil {
			return "Input:\n" + formatValue(tool.input)
		}
		if tool.inputComplete {
			return "Input:\n{}"
		}
	}
	if tool.inputText != "" {
		if tree, ok := parsePartialOrdered(tool.inputText); ok {
			return "Input:\n" + prettyJSON(tree, "")
		}
	}
	return "Input: (streaming...)"
}

// orderedToolInput returns the raw tool input text as an ordered tree when it
// parses and describes the same input as tool.input (so a repaired or edited
// input is still printed from tool.input).
func orderedToolInput(tool *toolSectionState) (interface{}, bool) {
	return orderedInputTree(tool.inputText, tool.input)
}

// orderedInputTree parses raw as an ordered tree when it describes the same
// input as want.
func orderedInputTree(raw string, want interface{}) (interface{}, bool) {
	if raw == "" {
		return nil, false
	}
	tree, ok := jsonorder.Parse([]byte(raw))
	if !ok {
		return nil, false
	}
	if want == nil {
		want = map[string]interface{}{}
	}
	a, errA := jsonstr.StdMarshalRecovering(want)
	b, errB := jsonstr.StdMarshal(jsonorder.Plain(tree))
	if errA != nil || errB != nil || !bytes.Equal(a, b) {
		return nil, false
	}
	return tree, true
}

// parsePartialOrdered parses possibly incomplete JSON text, repairing it like
// the TS parsePartialJson, and keeps the key order.
func parsePartialOrdered(text string) (interface{}, bool) {
	if tree, ok := jsonorder.Parse([]byte(text)); ok {
		return tree, true
	}
	fixed := jsonparser.FixJSON(text)
	if fixed == "" {
		return nil, false
	}
	return jsonorder.Parse([]byte(fixed))
}

// prettyJSON is JSON.stringify(value, null, 2) for an ordered tree; a string
// at the top level is printed as is, like formatValue.
func prettyJSON(v interface{}, indent string) string {
	if indent == "" {
		if str, ok := v.(string); ok {
			return str
		}
	}
	switch x := v.(type) {
	case *jsonorder.Object:
		keys := x.Keys()
		if len(keys) == 0 {
			return "{}"
		}
		inner := indent + "  "
		parts := make([]string, len(keys))
		for i, k := range keys {
			val, _ := x.Get(k)
			parts[i] = inner + jsonScalar(k) + ": " + prettyJSON(val, inner)
		}
		return "{\n" + strings.Join(parts, ",\n") + "\n" + indent + "}"
	case []interface{}:
		if len(x) == 0 {
			return "[]"
		}
		inner := indent + "  "
		parts := make([]string, len(x))
		for i, e := range x {
			parts[i] = inner + prettyJSON(e, inner)
		}
		return "[\n" + strings.Join(parts, ",\n") + "\n" + indent + "]"
	case json.Number:
		return jsonScalar(jsonorder.Plain(x))
	}
	return jsonScalar(v)
}

func jsonScalar(v interface{}) string {
	b, err := jsonstr.Marshal(v)
	if err != nil {
		return cycleguard.Sprint(v)
	}
	return string(b)
}

func renderSectionLines(section chatSection, width int) []string {
	width = maxInt(8, width)
	styleColor, border := sectionStyle(section.kind)
	contentWidth := maxInt(1, width-4)
	right := ""
	if section.rightTitle != "" {
		right = " " + sanitizeTerminalText(section.rightTitle, false) + " "
	}
	title := " " + escapeFormatCharacters(sanitizeTerminalText(section.title, false)) + " "
	if section.kind == sectionApproval {
		// shorten a long title so that the marker of the tool call that awaits
		// the approval decision is not cut off:
		title = truncateSectionTitle(title, width-2-visibleLength(right))
	}
	// Section headers are laid out by their width in terminal columns
	// (2d2fc466c4).
	borderWidth := maxInt(0, width-2-visibleLength(title)-visibleLength(right))
	top := styleColor + "╭" + title + strings.Repeat(border, borderWidth) + right + "╮" + ansiReset
	bottom := styleColor + "╰" + strings.Repeat(border, maxInt(0, width-2)) + "╯" + ansiReset
	if section.collapsed {
		return []string{top, bottom}
	}
	// TS: an empty section shows the placeholder; content that merely renders
	// to nothing does not.
	content := colorDim + "(streaming...)" + ansiReset
	switch {
	case section.content == "":
	case section.kind == sectionTool || section.kind == sectionApproval || section.kind == sectionError:
		// tool input, tool output and errors are data: show them exactly,
		// without markdown formatting, and make format characters visible
		// (25972d7857).
		content = escapeFormatCharacters(sanitizeTerminalText(section.content, true))
	default:
		content = RenderMarkdown(section.content)
	}
	var lines []string
	for _, line := range strings.Split(content, "\n") {
		for _, wrapped := range wrapVisibleLine(line, contentWidth) {
			lines = append(lines, sectionLine(wrapped, contentWidth, styleColor))
		}
	}
	return append(append([]string{top}, lines...), bottom)
}

func truncateSectionTitle(title string, maxWidth int) string {
	if visibleLength(title) <= maxWidth {
		return title
	}
	if maxWidth < 3 {
		return ""
	}
	return sliceVisible(title, maxWidth-2) + "… "
}

func sectionLine(line string, width int, color string) string {
	visible := sliceVisible(line, width)
	padding := strings.Repeat(" ", maxInt(0, width-visibleLength(visible)))
	return color + "│" + ansiReset + " " + visible + padding + " " + color + "│" + ansiReset
}

func sectionStyle(kind chatSectionKind) (string, string) {
	switch kind {
	case sectionUser:
		return colorUser, "─"
	case sectionAssistant:
		return colorAssistant, "─"
	case sectionReasoning:
		return colorReasoning, "·"
	case sectionTool:
		return colorTool, "─"
	case sectionApproval:
		return colorApproval, "─"
	case sectionError:
		return colorError, "─"
	default:
		return "", "─"
	}
}

type screenViewportState struct {
	width            int
	height           int
	title            string
	rightTitle       string
	visibleBodyLines []string
	input            string
	inputActive      bool
	cursorVisible    bool
	status           string
}

func renderScreenViewport(state screenViewportState) string {
	width := maxInt(20, state.width)
	height := maxInt(8, state.height)
	bodyContentHeight := height - 5
	visible := append([]string(nil), state.visibleBodyLines...)
	if len(visible) > bodyContentHeight {
		visible = visible[:bodyContentHeight]
	}
	for len(visible) < bodyContentHeight {
		visible = append(visible, "")
	}
	lines := []string{topBorder(width, state.title, state.rightTitle)}
	for _, line := range visible {
		lines = append(lines, boxLine(line, width))
	}
	lines = append(lines, bottomBorder(width), topBorder(width, mapInputTitle(state.inputActive), ""), boxLine(statusLine(state), width), bottomBorder(width))
	return strings.Join(lines, "\n")
}

func mapInputTitle(active bool) string {
	if active {
		return "Input"
	}
	return "Status"
}

func statusLine(state screenViewportState) string {
	if state.inputActive {
		cursor := "█"
		if !state.cursorVisible {
			cursor = " "
		}
		return "> " + sanitizeTerminalText(state.input, false) + cursor
	}
	if state.status != "" {
		return sanitizeTerminalText(state.status, false)
	}
	return sanitizeTerminalText(streamingStatus, false)
}

func topBorder(width int, title, rightTitle string) string {
	title = sanitizeTerminalText(title, false)
	rightTitle = sanitizeTerminalText(rightTitle, false)
	contentWidth := maxInt(0, width-2)
	label := ""
	if title != "" {
		label = sliceVisible(" "+title+" ", contentWidth)
	}
	right := ""
	if rightTitle != "" {
		right = sliceVisible(" "+rightTitle+" ", maxInt(0, contentWidth-visibleLength(label)))
	}
	remaining := maxInt(0, contentWidth-visibleLength(label)-visibleLength(right))
	return "┌" + label + strings.Repeat("─", remaining) + right + "┐"
}

func bottomBorder(width int) string {
	return "└" + strings.Repeat("─", width-2) + "┘"
}

func boxLine(line string, width int) string {
	contentWidth := width - 4
	visible := sliceVisible(line, contentWidth)
	padding := strings.Repeat(" ", maxInt(0, contentWidth-visibleLength(visible)))
	return "│ " + visible + padding + " │"
}

func formatValue(value interface{}) (out string) {
	if s, ok := value.(string); ok {
		return s
	}
	// A value whose MarshalJSON panics is shown like an unencodable one.
	var buf bytes.Buffer
	var encErr error
	if f := guard.Call("value MarshalJSON", func() {
		// JSON.stringify(value, null, 2): no HTML escaping of <, > and &.
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		enc.SetIndent("", "  ")
		encErr = jsonstr.StdEncode(enc, value)
	}); f != nil || encErr != nil {
		return cycleguard.Sprint(value)
	}
	return strings.TrimSuffix(buf.String(), "\n")
}

func formatTokenCount(tokens *int64, contextSize int) string {
	if tokens == nil {
		return ""
	}
	count := formatInt(*tokens) + " tokens"
	if *tokens == 1 {
		count = "1 token"
	}
	if contextSize > 0 {
		percent := int64(math.Round((float64(*tokens) / float64(contextSize)) * 100))
		count += " " + formatInt(percent) + "%"
	}
	return count
}

func formatResponseStatistics(totalTokens, outputTokens *int64, outputTokensPS *float64, mode ResponseStatisticsMode) string {
	if mode == ResponseStatisticsOutputTokensPerSecond {
		if outputTokensPS == nil {
			return ""
		}
		return formatFloat(*outputTokensPS) + " tok/s"
	}
	return formatTokenCount(outputTokens, 0)
}

// formatFloat is JS value.toLocaleString(undefined, { maximumFractionDigits: 1 })
// (en-US): thousands separators, at most one fraction digit, no trailing zero.
func formatFloat(value float64) string {
	rounded := math.Round(value*10) / 10
	whole := math.Trunc(rounded)
	if whole == rounded {
		return formatInt(int64(whole))
	}
	frac := int64(math.Round(math.Abs(rounded-whole) * 10))
	sign := ""
	if rounded < 0 && whole == 0 {
		sign = "-"
	}
	return sign + formatInt(int64(whole)) + "." + strconv.FormatInt(frac, 10)
}

func formatInt(value int64) string {
	sign := ""
	if value < 0 {
		sign = "-"
		value = -value
	}
	s := strconv.FormatInt(value, 10)
	var parts []string
	for len(s) > 3 {
		parts = append([]string{s[len(s)-3:]}, parts...)
		s = s[:len(s)-3]
	}
	parts = append([]string{s}, parts...)
	return sign + strings.Join(parts, ",")
}

func streamChunkErrorText(chunk provider.StreamChunk) string {
	if chunk.AbortReason != "" {
		return chunk.AbortReason
	}
	if chunk.Text != "" {
		return chunk.Text
	}
	return "stream error"
}

func terminalColumns() int {
	if value := os.Getenv("COLUMNS"); value != "" {
		if parsed, err := strconv.Atoi(value); err == nil && parsed > 0 {
			return parsed
		}
	}
	return 80
}

func effectivePartMode(value, fallback TerminalPartDisplayMode) TerminalPartDisplayMode {
	if value != "" {
		return value
	}
	return fallback
}

func effectiveStatsMode(value, fallback ResponseStatisticsMode) ResponseStatisticsMode {
	if value != "" {
		return value
	}
	return fallback
}

func effectiveContextSize(value, fallback int) int {
	if value > 0 {
		return value
	}
	return fallback
}

func finalStatus(continueSession bool) string {
	if continueSession {
		return "Done · Enter another prompt · " + activeControls
	}
	return "Done · " + doneControls
}

func nonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// dropLastRune removes the last full grapheme cluster from value, mirroring
// the TS terminal-renderer's removeLastGrapheme (uses Intl.Segmenter with
// granularity: 'grapheme'). A single backspace/DEL keypress must delete an
// entire user-perceived character in one step, so multi-rune clusters such as
// ZWJ emoji sequences ("👨‍👩‍👧‍👦"), regional-indicator flag pairs ("🇺🇸"),
// and base+combining-mark sequences ("e" + U+0301) are removed as one unit
// rather than one rune at a time.
func dropLastRune(value string) string {
	if value == "" {
		return ""
	}
	lastClusterStart := 0
	gr := uniseg.NewGraphemes(value)
	for gr.Next() {
		lastClusterStart, _ = gr.Positions()
	}
	return value[:lastClusterStart]
}
