package mcp

import (
	"context"
	"encoding/json"
	"io"
	"sync"
	"testing"
)

// tsMockTransport is the Go counterpart of the TS test helper
// packages/mcp/src/tool/mock-mcp-transport.ts (MockMCPTransport): a scripted
// legacy-protocol server behind the Transport interface. The existing
// mockTransport in client_test.go answers one fixed script and cannot be
// configured per test, so the ported TS cases use this one. Replies are
// queued synchronously inside Send, so no timer or sleep is involved.
type tsMockTransport struct {
	tools             []MCPTool
	resources         []map[string]interface{}
	resourceTemplates []map[string]interface{}
	resourceContents  []map[string]interface{}
	prompts           []map[string]interface{}
	promptResults     map[string]map[string]interface{}
	toolCallResults   map[string]interface{}
	completionResult  map[string]interface{}
	initializeResult  map[string]interface{}
	failOnInvalid     bool
	protocolVersion   string

	// hook, when set, sees every request first; handled=true means the hook
	// replied (or deliberately stayed silent) and the default script is skipped;
	// a non-nil error is returned from Send (a transport-level failure).
	hook func(msg *MCPMessage, m *tsMockTransport) (bool, error)

	mu        sync.Mutex
	sent      []*MCPMessage
	sendCtx   map[string]context.Context // last Send context per method
	deadlines map[string]bool            // whether that context had a deadline when Send ran
	connects  int
	connected bool
	closed    int
	out       chan *MCPMessage
	done      chan struct{}
	doneOnce  sync.Once
}

func tsDefaultTools() []MCPTool {
	return []MCPTool{
		{
			Name:        "mock-tool",
			Description: "A mock tool for testing",
			InputSchema: map[string]interface{}{
				"type":       "object",
				"properties": map[string]interface{}{"foo": map[string]interface{}{"type": "string"}},
			},
		},
		{
			Name:        "mock-tool-no-args",
			Description: "A mock tool for testing",
			InputSchema: map[string]interface{}{"type": "object"},
		},
	}
}

func newTSMockTransport() *tsMockTransport {
	return &tsMockTransport{
		tools: tsDefaultTools(),
		resources: []map[string]interface{}{{
			"uri": "file:///mock/resource.txt", "name": "resource.txt",
			"description": "Mock resource", "mimeType": "text/plain",
		}},
		prompts: []map[string]interface{}{{
			"name": "code_review", "title": "Request Code Review",
			"description": "Asks the LLM to analyze code quality and suggest improvements",
			"arguments": []interface{}{map[string]interface{}{
				"name": "code", "description": "The code to review", "required": true,
			}},
		}},
		promptResults: map[string]map[string]interface{}{
			"code_review": {
				"description": "Code review prompt",
				"messages": []interface{}{map[string]interface{}{
					"role": "user",
					"content": map[string]interface{}{
						"type": "text",
						"text": "Please review this code:\nfunction add(a, b) { return a + b; }",
					},
				}},
			},
		},
		resourceTemplates: []map[string]interface{}{{
			"uriTemplate": "file:///{path}", "name": "mock-template", "description": "Mock template",
		}},
		resourceContents: []map[string]interface{}{{
			"uri": "file:///mock/resource.txt", "text": "Mock resource content", "mimeType": "text/plain",
		}},
		toolCallResults: map[string]interface{}{},
		out:             make(chan *MCPMessage, 1024),
		done:            make(chan struct{}),
	}
}

func (m *tsMockTransport) Connect(context.Context) error {
	m.mu.Lock()
	m.connects++
	m.connected = true
	m.mu.Unlock()
	return nil
}

func (m *tsMockTransport) Close() error {
	m.mu.Lock()
	m.connected = false
	m.closed++
	m.mu.Unlock()
	m.doneOnce.Do(func() { close(m.done) })
	return nil
}

func (m *tsMockTransport) IsConnected() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.connected
}

func (m *tsMockTransport) SetProtocolVersion(v string) {
	m.mu.Lock()
	m.protocolVersion = v
	m.mu.Unlock()
}

func (m *tsMockTransport) negotiated() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.protocolVersion
}

func (m *tsMockTransport) closeCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.closed
}

func (m *tsMockTransport) Receive(ctx context.Context) (*MCPMessage, error) {
	select {
	case msg := <-m.out:
		return msg, nil
	case <-m.done:
		return nil, io.EOF
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// reply queues a result for request id.
func (m *tsMockTransport) reply(id interface{}, result interface{}) {
	raw, _ := json.Marshal(result)
	m.out <- &MCPMessage{JSONRpc: "2.0", ID: id, Result: raw}
}

// replyError queues a JSON-RPC error for request id.
func (m *tsMockTransport) replyError(id interface{}, code int, message string, data interface{}) {
	e := &MCPError{Code: code, Message: message, Data: data}
	m.out <- &MCPMessage{JSONRpc: "2.0", ID: id, Error: e}
}

// requests returns the sent messages with the given method.
func (m *tsMockTransport) requests(method string) []*MCPMessage {
	m.mu.Lock()
	defer m.mu.Unlock()
	var res []*MCPMessage
	for _, s := range m.sent {
		if s.Method == method {
			res = append(res, s)
		}
	}
	return res
}

func (m *tsMockTransport) capabilities() map[string]interface{} {
	caps := map[string]interface{}{}
	if len(m.tools) > 0 {
		caps["tools"] = map[string]interface{}{}
	}
	if len(m.resources) > 0 {
		caps["resources"] = map[string]interface{}{}
	}
	if len(m.prompts) > 0 {
		caps["prompts"] = map[string]interface{}{}
	}
	if m.completionResult != nil {
		caps["completions"] = map[string]interface{}{}
	}
	return caps
}

func (m *tsMockTransport) Send(ctx context.Context, msg *MCPMessage) error {
	m.mu.Lock()
	m.sent = append(m.sent, msg)
	if m.sendCtx == nil {
		m.sendCtx = map[string]context.Context{}
	}
	m.sendCtx[msg.Method] = ctx
	if m.deadlines == nil {
		m.deadlines = map[string]bool{}
	}
	_, hasDeadline := ctx.Deadline()
	m.deadlines[msg.Method] = hasDeadline
	hook := m.hook
	m.mu.Unlock()
	if msg.Method == "" || msg.ID == nil {
		return nil
	}
	if hook != nil {
		if handled, err := hook(msg, m); handled || err != nil {
			return err
		}
	}
	var params map[string]interface{}
	if len(msg.Params) > 0 {
		_ = json.Unmarshal(msg.Params, &params)
	}
	switch msg.Method {
	case "initialize":
		if m.initializeResult != nil {
			m.reply(msg.ID, m.initializeResult)
			return nil
		}
		m.reply(msg.ID, map[string]interface{}{
			"protocolVersion": LatestLegacyProtocolVersion,
			"serverInfo":      map[string]interface{}{"name": "mock-mcp-server", "version": "1.0.0"},
			"capabilities":    m.capabilities(),
		})
	case "completion/complete":
		if m.completionResult == nil {
			m.replyError(msg.ID, -32601, "Method not supported", nil)
			return nil
		}
		m.reply(msg.ID, m.completionResult)
	case "resources/list":
		m.reply(msg.ID, map[string]interface{}{"resources": m.resources})
	case "resources/read":
		uri, _ := params["uri"].(string)
		var contents []map[string]interface{}
		for _, c := range m.resourceContents {
			if c["uri"] == uri {
				contents = append(contents, c)
			}
		}
		if len(contents) == 0 {
			m.replyError(msg.ID, -32002, "Resource "+uri+" not found", nil)
			return nil
		}
		m.reply(msg.ID, map[string]interface{}{"contents": contents})
	case "resources/templates/list":
		m.reply(msg.ID, map[string]interface{}{"resourceTemplates": m.resourceTemplates})
	case "prompts/list":
		m.reply(msg.ID, map[string]interface{}{"prompts": m.prompts})
	case "prompts/get":
		name, _ := params["name"].(string)
		res, ok := m.promptResults[name]
		if !ok {
			m.replyError(msg.ID, -32602, "Invalid params: Unknown prompt "+name, nil)
			return nil
		}
		m.reply(msg.ID, res)
	case "tools/list":
		if len(m.tools) == 0 {
			m.replyError(msg.ID, -32000, "Method not supported", nil)
			return nil
		}
		m.reply(msg.ID, map[string]interface{}{"tools": m.tools})
	case "tools/call":
		name, _ := params["name"].(string)
		var tool *MCPTool
		var names []string
		for i := range m.tools {
			names = append(names, m.tools[i].Name)
			if m.tools[i].Name == name {
				tool = &m.tools[i]
			}
		}
		if tool == nil {
			m.replyError(msg.ID, -32601, "Tool "+name+" not found",
				map[string]interface{}{"availableTools": names, "requestedTool": name})
			return nil
		}
		if m.failOnInvalid {
			args, _ := json.Marshal(params["arguments"])
			m.replyError(msg.ID, -32602, "Invalid tool inputSchema: "+string(args),
				map[string]interface{}{"expectedSchema": tool.InputSchema, "receivedArguments": params["arguments"]})
			return nil
		}
		if custom, ok := m.toolCallResults[name]; ok {
			m.reply(msg.ID, custom)
			return nil
		}
		m.reply(msg.ID, map[string]interface{}{
			"content": []interface{}{map[string]interface{}{"type": "text", "text": "Mock tool call result"}},
		})
	}
	return nil
}

// tsConnect connects a client over tr and registers cleanup.
func tsConnect(t *testing.T, tr Transport, cfg MCPClientConfig) *MCPClient {
	t.Helper()
	c := NewMCPClient(tr, cfg)
	if err := c.Connect(t.Context()); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

// contextOf returns the context of the last Send of method.
func (m *tsMockTransport) contextOf(method string) context.Context {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.sendCtx[method]
}

// hadDeadlineAtSend reports whether the last Send of method carried a context
// with a deadline (TS: the request signal exists when send runs).
func (m *tsMockTransport) hadDeadlineAtSend(method string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.deadlines[method]
}

func (m *tsMockTransport) connectCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.connects
}
