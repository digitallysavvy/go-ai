package mcp

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

// tsEventTransport is the TS EventTransport of mcp-events.test.ts: a modern
// (server/discover) server with the events methods.
type tsEventTransport struct {
	*tsMockTransport
	eventsSupported  bool
	eventsCapability map[string]interface{}
	listResult       map[string]interface{}
	beforeSubscribe  func(msg *MCPMessage) error
	subscribeError   *MCPError
	subscribeCursor  interface{} // nil: JSON null; tsNoCursor: member omitted
}

type tsNoCursorT struct{}

var tsNoCursor = tsNoCursorT{}

func (tsEventTransport) SupportsProtocolVersionDiscovery() bool { return true }

func newTSEventTransport() *tsEventTransport {
	tr := &tsEventTransport{
		tsMockTransport:  newTSMockTransport(),
		eventsSupported:  true,
		eventsCapability: map[string]interface{}{"events": map[string]interface{}{}},
		listResult:       map[string]interface{}{"events": []interface{}{eventDefMap()}},
		subscribeCursor:  "cursor_1",
	}
	tr.hook = func(msg *MCPMessage, m *tsMockTransport) (bool, error) {
		var params map[string]interface{}
		_ = json.Unmarshal(msg.Params, &params)
		var result map[string]interface{}
		switch msg.Method {
		case "server/discover":
			caps := map[string]interface{}{"tools": map[string]interface{}{}}
			if tr.eventsSupported {
				for k, v := range tr.eventsCapability {
					caps[k] = v
				}
			}
			result = map[string]interface{}{"supportedVersions": []interface{}{LatestProtocolVersion}, "capabilities": caps}
		case "events/list":
			result = tr.listResult
		case "events/subscribe":
			if tr.beforeSubscribe != nil {
				if err := tr.beforeSubscribe(msg); err != nil {
					return true, err
				}
			}
			if tr.subscribeError != nil {
				m.out <- &MCPMessage{JSONRpc: "2.0", ID: msg.ID, Error: tr.subscribeError}
				return true, nil
			}
			var refresh interface{} = time.Now().Add(time.Minute).UTC().Format(time.RFC3339)
			if v, ok := params["ttlMs"]; ok && v == nil {
				refresh = nil
			}
			result = map[string]interface{}{"id": "sub_1", "refreshBefore": refresh, "truncated": false}
			if tr.subscribeCursor != tsNoCursor {
				result["cursor"] = tr.subscribeCursor
			}
		case "events/unsubscribe":
			result = map[string]interface{}{}
		default:
			return false, nil
		}
		out := map[string]interface{}{"resultType": "complete"}
		for k, v := range result {
			out[k] = v
		}
		m.reply(msg.ID, out)
		return true, nil
	}
	return tr
}

// eventRequests are the requests the client sent, in order.
func (tr *tsEventTransport) eventRequests() []*MCPMessage {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	var out []*MCPMessage
	for _, s := range tr.sent {
		if s.ID != nil {
			out = append(out, s)
		}
	}
	return out
}

func (tr *tsEventTransport) lastParams(t *testing.T) map[string]interface{} {
	t.Helper()
	reqs := tr.eventRequests()
	var p map[string]interface{}
	if err := json.Unmarshal(reqs[len(reqs)-1].Params, &p); err != nil {
		t.Fatal(err)
	}
	return p
}

func tsEventsValidate(_ context.Context, d MCPEventDefinition, args map[string]interface{}) error {
	if d.Name != "comment.created" {
		return fmt.Errorf("unexpected definition %q", d.Name)
	}
	if _, ok := args["document_id"].(string); !ok || len(args) != 1 {
		return errors.New("arguments must be exactly {document_id: string}")
	}
	return nil
}

func tsEventsClient(t *testing.T, tr *tsEventTransport, store MCPEventStore) *MCPClient {
	t.Helper()
	return tsConnect(t, tr, MCPClientConfig{ExperimentalEvents: &MCPEventsConfig{Store: store, ValidateArguments: tsEventsValidate}})
}

func tsSubOpts() SubscribeEventOptions { return subOpts }

// tsHookStore lets a test observe or interrupt store updates.
type tsHookStore struct {
	*memEventStore
	onUpdate func(patch MCPEventSubscriptionPatch)
}

func (s *tsHookStore) Update(ctx context.Context, key string, p MCPEventSubscriptionPatch) error {
	if s.onUpdate != nil {
		s.onUpdate(p)
	}
	return s.memEventStore.Update(ctx, key, p)
}

func (s *memEventStore) first() MCPEventSubscription {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, v := range s.records {
		return v
	}
	return MCPEventSubscription{}
}

func (s *memEventStore) size() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.records)
}

func tsCursorPtr(v interface{}) *string {
	if s, ok := v.(string); ok {
		return &s
	}
	return nil
}

// TS: packages/mcp/src/tool/mcp-events.test.ts :: MCP client events > normalizes subscribe and refresh response cursor %j without leaving pending state
func TestTSMCPEventsNormalizeResponseCursor(t *testing.T) {
	for _, tc := range []struct {
		name   string
		cursor interface{}
	}{
		{"undefined", tsNoCursor},
		{"null", nil},
		{`"cursor_from_server"`, "cursor_from_server"},
	} {
		// TS: packages/mcp/src/tool/mcp-events.test.ts :: MCP client events > normalizes subscribe and refresh response cursor undefined without leaving pending state
		// TS: packages/mcp/src/tool/mcp-events.test.ts :: MCP client events > normalizes subscribe and refresh response cursor null without leaving pending state
		// TS: packages/mcp/src/tool/mcp-events.test.ts :: MCP client events > normalizes subscribe and refresh response cursor "cursor_from_server" without leaving pending state
		t.Run("normalizes subscribe and refresh response cursor "+tc.name+" without leaving pending state", func(t *testing.T) {
			tr, store := newTSEventTransport(), newMemEventStore()
			tr.subscribeCursor = tc.cursor
			client := tsEventsClient(t, tr, store)
			ev := client.ExperimentalEvents()
			res, err := ev.Subscribe(t.Context(), tsSubOpts())
			if err != nil {
				t.Fatal(err)
			}
			want := tsCursorPtr(tc.cursor)
			if !reflect.DeepEqual(res.Cursor, want) {
				t.Fatalf("cursor = %v, want %v", res.Cursor, want)
			}
			stored, _ := store.GetByID(t.Context(), res.ID)
			if stored == nil || stored.Status != MCPEventStatusActive || !reflect.DeepEqual(stored.Cursor, want) {
				t.Fatalf("stored = %#v", stored)
			}
			_ = store.Update(t.Context(), stored.Key, MCPEventSubscriptionPatch{Cursor: NullableOf("cursor_from_delivery")})
			renewed, err := ev.Refresh(t.Context(), MCPEventSubscriptionRef{ID: res.ID})
			if err != nil {
				t.Fatal(err)
			}
			if got := tr.lastParams(t)["cursor"]; got != "cursor_from_delivery" {
				t.Fatalf("refresh sent cursor %v, want cursor_from_delivery", got)
			}
			if !reflect.DeepEqual(renewed.Cursor, want) {
				t.Fatalf("renewed cursor = %v, want %v", renewed.Cursor, want)
			}
			after := store.get(stored.Key)
			if after.Status != MCPEventStatusActive || !reflect.DeepEqual(after.Cursor, want) {
				t.Fatalf("after refresh = %#v", after)
			}
		})
	}
}

// TS: packages/mcp/src/tool/mcp-events.test.ts :: MCP client events > sends filter arguments without validating inputSchema by default
func TestTSMCPEventsSendFilterArgumentsWithoutValidation(t *testing.T) {
	tr := newTSEventTransport()
	client := tsConnect(t, tr, MCPClientConfig{ExperimentalEvents: &MCPEventsConfig{Store: newMemEventStore()}})
	o := tsSubOpts()
	o.Arguments = map[string]interface{}{}
	if _, err := client.ExperimentalEvents().Subscribe(t.Context(), o); err != nil {
		t.Fatal(err)
	}
	var sub *MCPMessage
	for _, r := range tr.eventRequests() {
		if r.Method == "events/subscribe" {
			sub = r
		}
	}
	var p map[string]interface{}
	_ = json.Unmarshal(sub.Params, &p)
	if !reflect.DeepEqual(p["arguments"], map[string]interface{}{}) {
		t.Fatalf("arguments = %#v, want {}", p["arguments"])
	}
}

// TS: packages/mcp/src/tool/mcp-events.test.ts :: MCP client events > lists events through existing modern MCP discovery and metadata
func TestTSMCPEventsListThroughModernDiscovery(t *testing.T) {
	tr := newTSEventTransport()
	client := tsEventsClient(t, tr, newMemEventStore())
	res, err := client.ExperimentalEvents().List(t.Context(), ListEventsOptions{})
	if err != nil || len(res.Events) != 1 || res.Events[0].Name != "comment.created" {
		t.Fatalf("List = %#v, %v", res, err)
	}
	reqs := tr.eventRequests()
	if reqs[0].Method != "server/discover" || reqs[1].Method != "events/list" {
		t.Fatalf("requests = %s, %s", reqs[0].Method, reqs[1].Method)
	}
	var p struct {
		Meta map[string]interface{} `json:"_meta"`
	}
	_ = json.Unmarshal(reqs[1].Params, &p)
	if p.Meta["io.modelcontextprotocol/protocolVersion"] != "2026-07-28" {
		t.Fatalf("_meta = %v", p.Meta)
	}
}

// TS: packages/mcp/src/tool/mcp-events.test.ts :: MCP client events > persists delivery.secret before subscribing and handles signed verification immediately
func TestTSMCPEventsPersistSecretBeforeSubscribingAndVerify(t *testing.T) {
	tr, store := newTSEventTransport(), newMemEventStore()
	client := tsEventsClient(t, tr, store)
	webhook, err := ExperimentalCreateMCPEventWebhook(MCPEventWebhookOptions{
		Store: store,
		OnEvent: func(context.Context, MCPEventWebhookEventArgs) error {
			return errors.New("Verification must not call onEvent")
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	verified := 0
	tr.beforeSubscribe = func(msg *MCPMessage) error {
		var p struct {
			Delivery struct{ URL, Secret string } `json:"delivery"`
		}
		_ = json.Unmarshal(msg.Params, &p)
		u, err := url.Parse(p.Delivery.URL)
		if err != nil {
			return err
		}
		stored := store.get(u.Query().Get(MCPEventCallbackKey))
		if stored == nil || stored.Status != MCPEventStatusPending || stored.Delivery.Secret != p.Delivery.Secret {
			return fmt.Errorf("pending record not persisted before subscribe: %#v", stored)
		}
		raw, err := base64.StdEncoding.DecodeString(p.Delivery.Secret[len("whsec_"):])
		if err != nil || len(raw) != 32 {
			return fmt.Errorf("secret is %d bytes, %v", len(raw), err)
		}
		if u.Query().Get("tenant") != "one" {
			return fmt.Errorf("callback query lost: %s", p.Delivery.URL)
		}
		rec := httptest.NewRecorder()
		webhook.ServeHTTP(rec, signedEventRequest(stored, map[string]string{"type": "verification", "challenge": "challenge_123"}, "msg_verification_1"))
		if rec.Code != 200 || strings.TrimSpace(rec.Body.String()) != `{"challenge":"challenge_123"}` {
			return fmt.Errorf("verification = %d %s", rec.Code, rec.Body.String())
		}
		verified++
		return nil
	}
	res, err := client.ExperimentalEvents().Subscribe(t.Context(), tsSubOpts())
	if err != nil || verified != 1 || res.ID != "sub_1" {
		t.Fatalf("Subscribe = %#v, %v (verified %d)", res, err, verified)
	}
	if s, _ := store.GetByID(t.Context(), res.ID); s == nil || s.Status != MCPEventStatusActive {
		t.Fatalf("stored = %#v", s)
	}
	raw, _ := json.Marshal(res)
	if strings.Contains(string(raw), "secret") {
		t.Fatalf("result exposes the secret: %s", raw)
	}
}

// TS: packages/mcp/src/tool/mcp-events.test.ts :: MCP client events > refreshes from persisted state after closing and recreating the client, preserving identity and secret
func TestTSMCPEventsRefreshFromPersistedStateAfterRecreate(t *testing.T) {
	tr, store := newTSEventTransport(), newMemEventStore()
	client := tsEventsClient(t, tr, store)
	o := tsSubOpts()
	o.TTLMs = NullableOf[int64](60000)
	maxAge := int64(5000)
	o.MaxAgeMs = &maxAge
	res, err := client.ExperimentalEvents().Subscribe(t.Context(), o)
	if err != nil {
		t.Fatal(err)
	}
	before, _ := store.GetByID(t.Context(), res.ID)
	_ = store.Update(t.Context(), before.Key, MCPEventSubscriptionPatch{Cursor: NullableOf("cursor_from_delivery")})
	_ = client.Close()

	tr2 := newTSEventTransport()
	restored := tsEventsClient(t, tr2, store)
	if _, err := restored.ExperimentalEvents().Refresh(t.Context(), MCPEventSubscriptionRef{ID: res.ID}); err != nil {
		t.Fatal(err)
	}
	reqs := tr2.eventRequests()
	last := reqs[len(reqs)-1]
	if last.Method != "events/subscribe" {
		t.Fatalf("method = %s", last.Method)
	}
	p := tr2.lastParams(t)
	wantDelivery := map[string]interface{}{"mode": "webhook", "url": before.Delivery.URL, "secret": before.Delivery.Secret}
	if p["name"] != before.Name || !reflect.DeepEqual(p["arguments"], map[string]interface{}{"document_id": "doc_1"}) ||
		!reflect.DeepEqual(p["delivery"], wantDelivery) || p["cursor"] != "cursor_from_delivery" ||
		p["ttlMs"] != float64(60000) || p["maxAgeMs"] != float64(5000) {
		t.Fatalf("params = %#v", p)
	}
}

// TS: packages/mcp/src/tool/mcp-events.test.ts :: MCP client events > unsubscribes using the protocol identity and removes persisted state only after success
func TestTSMCPEventsUnsubscribeUsesProtocolIdentity(t *testing.T) {
	tr, store := newTSEventTransport(), newMemEventStore()
	client := tsEventsClient(t, tr, store)
	ev := client.ExperimentalEvents()
	res, err := ev.Subscribe(t.Context(), tsSubOpts())
	if err != nil {
		t.Fatal(err)
	}
	stored, _ := store.GetByID(t.Context(), res.ID)
	if err := ev.Unsubscribe(t.Context(), MCPEventSubscriptionRef{ID: res.ID}); err != nil {
		t.Fatal(err)
	}
	reqs := tr.eventRequests()
	if reqs[len(reqs)-1].Method != "events/unsubscribe" {
		t.Fatalf("method = %s", reqs[len(reqs)-1].Method)
	}
	p := tr.lastParams(t)
	if p["name"] != stored.Name || !reflect.DeepEqual(p["delivery"], map[string]interface{}{"mode": "webhook", "url": stored.Delivery.URL}) ||
		!reflect.DeepEqual(p["arguments"], map[string]interface{}{"document_id": "doc_1"}) {
		t.Fatalf("params = %#v", p)
	}
	if _, has := p["id"]; has {
		t.Fatal("unsubscribe params carry an id")
	}
	if store.get(stored.Key) != nil {
		t.Fatal("persisted state not removed")
	}
}

// TS: packages/mcp/src/tool/mcp-events.test.ts :: MCP client events > recovers an uncertain non-expiring subscription by key with %s after recreating the client
func TestTSMCPEventsRecoverUncertainSubscriptionByKey(t *testing.T) {
	for _, action := range []string{"refresh", "unsubscribe"} {
		// TS: packages/mcp/src/tool/mcp-events.test.ts :: MCP client events > recovers an uncertain non-expiring subscription by key with refresh after recreating the client
		// TS: packages/mcp/src/tool/mcp-events.test.ts :: MCP client events > recovers an uncertain non-expiring subscription by key with unsubscribe after recreating the client
		t.Run("recovers an uncertain non-expiring subscription by key with "+action+" after recreating the client", func(t *testing.T) {
			tr, store := newTSEventTransport(), newMemEventStore()
			client := tsEventsClient(t, tr, store)
			var mu sync.Mutex
			remote := map[string]bool{}
			urlOf := func(msg *MCPMessage) string {
				var p struct{ Delivery struct{ URL string } }
				_ = json.Unmarshal(msg.Params, &p)
				return p.Delivery.URL
			}
			tr.beforeSubscribe = func(msg *MCPMessage) error {
				mu.Lock()
				remote[urlOf(msg)] = true
				mu.Unlock()
				return errors.New("Subscribe response lost")
			}
			o := tsSubOpts()
			o.TTLMs = NullableNull[int64]()
			if _, err := client.ExperimentalEvents().Subscribe(t.Context(), o); err == nil || !strings.Contains(err.Error(), "Subscribe response lost") {
				t.Fatalf("err = %v", err)
			}
			pending := store.first()
			if pending.Status != MCPEventStatusPending || !pending.TTLMs.Set || pending.TTLMs.Value != nil || pending.ID != "" {
				t.Fatalf("pending = %#v", pending)
			}
			original := tr.eventRequests()
			originalParams := original[len(original)-1].Params
			_ = client.Close()

			tr2 := newTSEventTransport()
			restored := tsEventsClient(t, tr2, store)
			tr2.beforeSubscribe = func(msg *MCPMessage) error {
				mu.Lock()
				remote[urlOf(msg)] = true
				mu.Unlock()
				return nil
			}
			inner := tr2.hook
			tr2.hook = func(msg *MCPMessage, m *tsMockTransport) (bool, error) {
				if msg.Method == "events/unsubscribe" {
					mu.Lock()
					delete(remote, urlOf(msg))
					mu.Unlock()
				}
				return inner(msg, m)
			}
			ref := MCPEventSubscriptionRef{Key: pending.Key}
			if action == "refresh" {
				res, err := restored.ExperimentalEvents().Refresh(t.Context(), ref)
				if err != nil {
					t.Fatal(err)
				}
				reqs := tr2.eventRequests()
				tsAssertJSON(t, json.RawMessage(reqs[len(reqs)-1].Params), string(originalParams))
				if len(remote) != 1 || store.size() != 1 {
					t.Fatalf("remote = %d, records = %d", len(remote), store.size())
				}
				s := store.get(pending.Key)
				if s.ID != res.ID || s.Status != MCPEventStatusActive || s.RefreshBefore != nil || !reflect.DeepEqual(s.Delivery, pending.Delivery) {
					t.Fatalf("stored = %#v", s)
				}
				return
			}
			if err := restored.ExperimentalEvents().Unsubscribe(t.Context(), ref); err != nil {
				t.Fatal(err)
			}
			reqs := tr2.eventRequests()
			if reqs[len(reqs)-1].Method != "events/unsubscribe" {
				t.Fatalf("last method = %s", reqs[len(reqs)-1].Method)
			}
			p := tr2.lastParams(t)
			if p["name"] != pending.Name || !reflect.DeepEqual(p["delivery"], map[string]interface{}{"mode": "webhook", "url": pending.Delivery.URL}) ||
				!reflect.DeepEqual(p["arguments"], map[string]interface{}{"document_id": "doc_1"}) {
				t.Fatalf("params = %#v", p)
			}
			if store.get(pending.Key) != nil || len(remote) != 0 {
				t.Fatalf("stored = %v, remote = %d", store.get(pending.Key), len(remote))
			}
		})
	}
}

// TS: packages/mcp/src/tool/mcp-events.test.ts :: MCP client events > rejects an unknown key before sending %s
func TestTSMCPEventsRejectUnknownKeyBeforeSending(t *testing.T) {
	for _, method := range []string{"refresh", "unsubscribe"} {
		// TS: packages/mcp/src/tool/mcp-events.test.ts :: MCP client events > rejects an unknown key before sending refresh
		// TS: packages/mcp/src/tool/mcp-events.test.ts :: MCP client events > rejects an unknown key before sending unsubscribe
		t.Run("rejects an unknown key before sending "+method, func(t *testing.T) {
			tr := newTSEventTransport()
			client := tsEventsClient(t, tr, newMemEventStore())
			ref := MCPEventSubscriptionRef{Key: "missing"}
			var err error
			if method == "refresh" {
				_, err = client.ExperimentalEvents().Refresh(t.Context(), ref)
			} else {
				err = client.ExperimentalEvents().Unsubscribe(t.Context(), ref)
			}
			if err == nil || !strings.Contains(err.Error(), "Unknown MCP event subscription: missing") {
				t.Fatalf("err = %v", err)
			}
			if n := len(tr.eventRequests()); n != 1 {
				t.Fatalf("%d requests sent, want only the discovery", n)
			}
		})
	}
}

// TS: packages/mcp/src/tool/mcp-events.test.ts :: MCP client events > returns 503 during renewal %s and accepts delivery after the new expiration is persisted
func TestTSMCPEventsReturn503DuringRenewal(t *testing.T) {
	for _, phase := range []string{"request", "persistence"} {
		// TS: packages/mcp/src/tool/mcp-events.test.ts :: MCP client events > returns 503 during renewal request and accepts delivery after the new expiration is persisted
		// TS: packages/mcp/src/tool/mcp-events.test.ts :: MCP client events > returns 503 during renewal persistence and accepts delivery after the new expiration is persisted
		t.Run("returns 503 during renewal "+phase+" and accepts delivery after the new expiration is persisted", func(t *testing.T) {
			tr := newTSEventTransport()
			mem := newMemEventStore()
			store := &tsHookStore{memEventStore: mem}
			client := tsEventsClient(t, tr, store)
			ev := client.ExperimentalEvents()
			res, err := ev.Subscribe(t.Context(), tsSubOpts())
			if err != nil {
				t.Fatal(err)
			}
			stored, _ := store.GetByID(t.Context(), res.ID)
			expired := time.Now().Add(-time.Second).UTC().Format(time.RFC3339)
			_ = store.Update(t.Context(), stored.Key, MCPEventSubscriptionPatch{RefreshBefore: NullableOf(expired)})
			events := 0
			webhook, _ := ExperimentalCreateMCPEventWebhook(MCPEventWebhookOptions{
				Store:   store,
				OnEvent: func(context.Context, MCPEventWebhookEventArgs) error { events++; return nil },
			})
			event := map[string]interface{}{
				"eventId": "evt_1", "name": stored.Name, "timestamp": time.Now().UTC().Format(time.RFC3339),
				"data": map[string]interface{}{"text": "Delivered during renewal"}, "cursor": "cursor_2",
			}
			serve := func() int {
				rec := httptest.NewRecorder()
				webhook.ServeHTTP(rec, signedEventRequest(stored, event, "evt_1"))
				return rec.Code
			}
			if code := serve(); code != 410 {
				t.Fatalf("expired delivery = %d, want 410", code)
			}
			deliverDuringRenewal := func() error {
				if code := serve(); code != 503 {
					return fmt.Errorf("delivery during renewal = %d, want 503", code)
				}
				if events != 0 {
					return errors.New("OnEvent ran during renewal")
				}
				s := mem.get(stored.Key)
				if s.Status != MCPEventStatusPending || !reflect.DeepEqual(s.Cursor, stored.Cursor) {
					return fmt.Errorf("state during renewal = %#v", s)
				}
				return nil
			}
			var failure error
			if phase == "request" {
				tr.beforeSubscribe = func(*MCPMessage) error { failure = deliverDuringRenewal(); return nil }
			} else {
				store.onUpdate = func(p MCPEventSubscriptionPatch) {
					if p.Status != nil && *p.Status == MCPEventStatusActive {
						failure = deliverDuringRenewal()
					}
				}
			}
			renewed, err := ev.Refresh(t.Context(), MCPEventSubscriptionRef{ID: res.ID})
			if err != nil {
				t.Fatal(err)
			}
			if failure != nil {
				t.Fatal(failure)
			}
			s := mem.get(stored.Key)
			if s.Status != MCPEventStatusActive || !reflect.DeepEqual(s.RefreshBefore, renewed.RefreshBefore) || !reflect.DeepEqual(s.Delivery, stored.Delivery) {
				t.Fatalf("stored after renewal = %#v", s)
			}
			store.onUpdate = nil
			if code := serve(); code != 204 || events != 1 {
				t.Fatalf("delivery after renewal = %d, events = %d", code, events)
			}
			if c := mem.get(stored.Key).Cursor; c == nil || *c != "cursor_2" {
				t.Fatalf("cursor = %v", c)
			}
		})
	}
}

// TS: packages/mcp/src/tool/mcp-events.test.ts :: MCP client events > retains pending state after a failed renewal and allows %s by the saved ID
func TestTSMCPEventsRetainPendingStateAfterFailedRenewal(t *testing.T) {
	for _, action := range []string{"refresh", "unsubscribe"} {
		// TS: packages/mcp/src/tool/mcp-events.test.ts :: MCP client events > retains pending state after a failed renewal and allows refresh by the saved ID
		// TS: packages/mcp/src/tool/mcp-events.test.ts :: MCP client events > retains pending state after a failed renewal and allows unsubscribe by the saved ID
		t.Run("retains pending state after a failed renewal and allows "+action+" by the saved ID", func(t *testing.T) {
			tr, store := newTSEventTransport(), newMemEventStore()
			client := tsEventsClient(t, tr, store)
			ev := client.ExperimentalEvents()
			res, err := ev.Subscribe(t.Context(), tsSubOpts())
			if err != nil {
				t.Fatal(err)
			}
			stored, _ := store.GetByID(t.Context(), res.ID)
			tr.subscribeError = &MCPError{Code: -32015, Message: "CallbackEndpointError"}
			_, err = ev.Refresh(t.Context(), MCPEventSubscriptionRef{ID: res.ID})
			var e *MCPClientError
			if !errors.As(err, &e) || e.Code != -32015 {
				t.Fatalf("err = %v", err)
			}
			s, _ := store.GetByID(t.Context(), res.ID)
			if s == nil || s.Status != MCPEventStatusPending || !reflect.DeepEqual(s.RefreshBefore, stored.RefreshBefore) {
				t.Fatalf("stored = %#v", s)
			}
			tr.subscribeError = nil
			ref := MCPEventSubscriptionRef{ID: res.ID}
			if action == "refresh" {
				if _, err := ev.Refresh(t.Context(), ref); err != nil {
					t.Fatal(err)
				}
				if s, _ := store.GetByID(t.Context(), res.ID); s.Status != MCPEventStatusActive {
					t.Fatalf("status = %s", s.Status)
				}
				return
			}
			if err := ev.Unsubscribe(t.Context(), ref); err != nil {
				t.Fatal(err)
			}
			if store.get(stored.Key) != nil {
				t.Fatal("state not removed")
			}
		})
	}
}

// TS: packages/mcp/src/tool/mcp-events.test.ts :: MCP client events > handles verified termination after renewal fails because access was revoked
func TestTSMCPEventsTerminationAfterRenewalFailsAccessRevoked(t *testing.T) {
	tr, store := newTSEventTransport(), newMemEventStore()
	client := tsEventsClient(t, tr, store)
	ev := client.ExperimentalEvents()
	res, err := ev.Subscribe(t.Context(), tsSubOpts())
	if err != nil {
		t.Fatal(err)
	}
	stored, _ := store.GetByID(t.Context(), res.ID)
	tr.subscribeError = &MCPError{Code: -32012, Message: "Forbidden"}
	_, err = ev.Refresh(t.Context(), MCPEventSubscriptionRef{ID: res.ID})
	var e *MCPClientError
	if !errors.As(err, &e) || e.Code != -32012 || e.Message != "Forbidden" {
		t.Fatalf("err = %v", err)
	}
	if s := store.get(stored.Key); s == nil || s.ID != res.ID || s.Status != MCPEventStatusPending {
		t.Fatalf("stored = %#v", s)
	}
	var terms []MCPEventWebhookTerminatedArgs
	webhook, _ := ExperimentalCreateMCPEventWebhook(MCPEventWebhookOptions{
		Store:        store,
		OnEvent:      func(context.Context, MCPEventWebhookEventArgs) error { t.Error("OnEvent ran"); return nil },
		OnTerminated: func(_ context.Context, a MCPEventWebhookTerminatedArgs) error { terms = append(terms, a); return nil },
	})
	termination := map[string]interface{}{"type": "terminated", "error": map[string]interface{}{"code": -32012, "message": "Forbidden"}}
	rec := httptest.NewRecorder()
	webhook.ServeHTTP(rec, signedEventRequest(stored, termination, "msg_terminated_1"))
	if rec.Code != http.StatusNoContent || len(terms) != 1 {
		t.Fatalf("status = %d, terminations = %d", rec.Code, len(terms))
	}
	a := terms[0]
	if a.MessageID != "msg_terminated_1" || !reflect.DeepEqual(a.Subscription, tsWhInfo(stored)) || a.Subscription.ID != res.ID ||
		a.Termination.Type != "terminated" || a.Termination.Error.Code != -32012 || a.Termination.Error.Message != "Forbidden" {
		t.Fatalf("args = %#v", a)
	}
	if store.get(stored.Key) != nil {
		t.Fatal("subscription not removed")
	}
}

// TS: packages/mcp/src/tool/mcp-events.test.ts :: MCP client events > accepts servers that declare events under capabilities.extensions
func TestTSMCPEventsCapabilityUnderExtensions(t *testing.T) {
	tr := newTSEventTransport()
	tr.eventsCapability = map[string]interface{}{"extensions": map[string]interface{}{"io.modelcontextprotocol/events": map[string]interface{}{}}}
	client := tsEventsClient(t, tr, newMemEventStore())
	res, err := client.ExperimentalEvents().List(t.Context(), ListEventsOptions{})
	if err != nil || len(res.Events) != 1 {
		t.Fatalf("List = %#v, %v", res, err)
	}
}

// TS: packages/mcp/src/tool/mcp-events.test.ts :: MCP client events > rejects unsupported servers without sending event requests
func TestTSMCPEventsRejectUnsupportedServers(t *testing.T) {
	tr := newTSEventTransport()
	tr.eventsSupported = false
	client := tsEventsClient(t, tr, newMemEventStore())
	_, err := client.ExperimentalEvents().List(t.Context(), ListEventsOptions{})
	if err == nil || !strings.Contains(err.Error(), "Server does not support events") {
		t.Fatalf("err = %v", err)
	}
	if n := len(tr.eventRequests()); n != 1 {
		t.Fatalf("%d requests sent, want only the discovery", n)
	}
}

// TS: packages/mcp/src/tool/mcp-events.test.ts :: MCP client events > allows discovery without storage but requires storage before subscribing
func TestTSMCPEventsDiscoveryWithoutStorage(t *testing.T) {
	tr := newTSEventTransport()
	client := tsConnect(t, tr, MCPClientConfig{})
	res, err := client.ExperimentalEvents().List(t.Context(), ListEventsOptions{})
	if err != nil || len(res.Events) != 1 {
		t.Fatalf("List = %#v, %v", res, err)
	}
	if _, err := client.ExperimentalEvents().Subscribe(t.Context(), tsSubOpts()); err == nil || !strings.Contains(err.Error(), "experimental_events.store") {
		t.Fatalf("err = %v", err)
	}
}

// TS: packages/mcp/src/tool/mcp-events.test.ts :: MCP client events > awaits optional filter validation before persisting a secret or sending subscribe
func TestTSMCPEventsFilterValidationBeforePersistingOrSending(t *testing.T) {
	tr, store := newTSEventTransport(), newMemEventStore()
	client := tsEventsClient(t, tr, store)
	o := tsSubOpts()
	o.Arguments = map[string]interface{}{}
	if _, err := client.ExperimentalEvents().Subscribe(t.Context(), o); err == nil {
		t.Fatal("empty arguments accepted")
	}
	if store.size() != 0 {
		t.Fatalf("%d records persisted", store.size())
	}
	for _, r := range tr.eventRequests() {
		if r.Method == "events/subscribe" {
			t.Fatal("events/subscribe was sent")
		}
	}
}

// TS: packages/mcp/src/tool/mcp-events.test.ts :: MCP client events > follows event catalog pagination
func TestTSMCPEventsFollowCatalogPagination(t *testing.T) {
	tr := newTSEventTransport()
	client := tsEventsClient(t, tr, newMemEventStore())
	tr.listResult = map[string]interface{}{"events": []interface{}{}, "nextCursor": "page_2"}
	inner := tr.hook
	tr.hook = func(msg *MCPMessage, m *tsMockTransport) (bool, error) {
		var p map[string]interface{}
		_ = json.Unmarshal(msg.Params, &p)
		if msg.Method == "events/list" && p["cursor"] == "page_2" {
			tr.listResult = map[string]interface{}{"events": []interface{}{eventDefMap()}}
		}
		return inner(msg, m)
	}
	if _, err := client.ExperimentalEvents().Subscribe(t.Context(), tsSubOpts()); err != nil {
		t.Fatal(err)
	}
	lists := 0
	var cursors []interface{}
	for _, r := range tr.eventRequests() {
		if r.Method == "events/list" {
			lists++
			var p map[string]interface{}
			_ = json.Unmarshal(r.Params, &p)
			cursors = append(cursors, p["cursor"])
		}
	}
	if lists != 2 || cursors[0] != nil || cursors[1] != "page_2" {
		t.Fatalf("list requests = %d, cursors = %v", lists, cursors)
	}
}

// TS: packages/mcp/src/tool/mcp-events.test.ts :: MCP client events > rejects repeated pagination cursors
func TestTSMCPEventsRejectRepeatedPaginationCursors(t *testing.T) {
	tr := newTSEventTransport()
	client := tsEventsClient(t, tr, newMemEventStore())
	tr.listResult = map[string]interface{}{"events": []interface{}{}, "nextCursor": "same"}
	if _, err := client.ExperimentalEvents().Subscribe(t.Context(), tsSubOpts()); err == nil || !strings.Contains(err.Error(), "Repeated") {
		t.Fatalf("err = %v", err)
	}
}

// TS: packages/mcp/src/tool/mcp-events.test.ts :: MCP client events > rejects event types that only offer poll/push
func TestTSMCPEventsRejectPollPushOnlyEventTypes(t *testing.T) {
	tr := newTSEventTransport()
	client := tsEventsClient(t, tr, newMemEventStore())
	def := eventDefMap()
	def["delivery"] = []string{"poll"}
	tr.listResult = map[string]interface{}{"events": []interface{}{def}}
	if _, err := client.ExperimentalEvents().Subscribe(t.Context(), tsSubOpts()); err == nil || !strings.Contains(err.Error(), "does not support webhook") {
		t.Fatalf("err = %v", err)
	}
}

// TS: packages/mcp/src/tool/mcp-events.test.ts :: MCP client events > rejects callback URL %s
func TestTSMCPEventsRejectCallbackURL(t *testing.T) {
	for _, u := range []string{"http://app.example/events", "https://user:password@app.example/events", "https://app.example/events#fragment"} {
		// TS: packages/mcp/src/tool/mcp-events.test.ts :: MCP client events > rejects callback URL http://app.example/events
		// TS: packages/mcp/src/tool/mcp-events.test.ts :: MCP client events > rejects callback URL https://user:password@app.example/events
		// TS: packages/mcp/src/tool/mcp-events.test.ts :: MCP client events > rejects callback URL https://app.example/events#fragment
		t.Run("rejects callback URL "+u, func(t *testing.T) {
			tr := newTSEventTransport()
			client := tsEventsClient(t, tr, newMemEventStore())
			o := tsSubOpts()
			o.Delivery = MCPEventWebhookDelivery{Mode: "webhook", URL: u}
			if _, err := client.ExperimentalEvents().Subscribe(t.Context(), o); err == nil || !strings.Contains(err.Error(), "HTTPS") {
				t.Fatalf("err = %v", err)
			}
			for _, r := range tr.eventRequests() {
				if r.Method == "events/subscribe" {
					t.Fatal("events/subscribe was sent")
				}
			}
		})
	}
}

// TS: packages/mcp/src/tool/mcp-events.test.ts :: MCP client events > requires explicit opt-in for literal loopback HTTP and does not forward the development option
func TestTSMCPEventsLoopbackHTTPOptIn(t *testing.T) {
	tr := newTSEventTransport()
	client := tsEventsClient(t, tr, newMemEventStore())
	ev := client.ExperimentalEvents()
	o := tsSubOpts()
	o.Delivery = MCPEventWebhookDelivery{Mode: "webhook", URL: "http://127.0.0.1:3003/events"}
	if _, err := ev.Subscribe(t.Context(), o); err == nil || !strings.Contains(err.Error(), "HTTPS") {
		t.Fatalf("without opt-in: err = %v", err)
	}
	o.Delivery.AllowInsecureLocalhost = true
	if _, err := ev.Subscribe(t.Context(), o); err != nil {
		t.Fatal(err)
	}
	delivery, _ := tr.lastParams(t)["delivery"].(map[string]interface{})
	if _, has := delivery["allowInsecureLocalhost"]; has {
		t.Fatalf("development option forwarded: %v", delivery)
	}
	o.Delivery = MCPEventWebhookDelivery{Mode: "webhook", URL: "http://app.example/events", AllowInsecureLocalhost: true}
	if _, err := ev.Subscribe(t.Context(), o); err == nil || !strings.Contains(err.Error(), "HTTPS") {
		t.Fatalf("non-loopback with opt-in: err = %v", err)
	}
}

// TS: packages/mcp/src/tool/mcp-events.test.ts :: MCP client events > rejects invalid secrets and lifetime options
func TestTSMCPEventsRejectInvalidSecretsAndLifetimes(t *testing.T) {
	tr := newTSEventTransport()
	client := tsEventsClient(t, tr, newMemEventStore())
	ev := client.ExperimentalEvents()
	o := tsSubOpts()
	o.Delivery.Secret = "whsec_c2hvcnQ="
	if _, err := ev.Subscribe(t.Context(), o); err == nil || !strings.Contains(err.Error(), "24–64") {
		t.Fatalf("secret: err = %v", err)
	}
	neg := int64(-1)
	o = tsSubOpts()
	o.TTLMs = NullableOf(neg)
	if _, err := ev.Subscribe(t.Context(), o); err == nil || !strings.Contains(err.Error(), "lifetime") {
		t.Fatalf("ttlMs: err = %v", err)
	}
	o = tsSubOpts()
	o.MaxAgeMs = &neg
	if _, err := ev.Subscribe(t.Context(), o); err == nil || !strings.Contains(err.Error(), "lifetime") {
		t.Fatalf("maxAgeMs: err = %v", err)
	}
	for _, r := range tr.eventRequests() {
		if r.Method == "events/subscribe" {
			t.Fatal("events/subscribe was sent")
		}
	}
}

// TS: packages/mcp/src/tool/mcp-events.test.ts :: MCP client events > preserves error metadata and pending verification state when subscribe fails
func TestTSMCPEventsPreserveErrorMetadataAndPendingStateOnSubscribeFailure(t *testing.T) {
	tr, store := newTSEventTransport(), newMemEventStore()
	client := tsEventsClient(t, tr, store)
	tr.subscribeError = &MCPError{Code: -32015, Message: "CallbackEndpointError"}
	_, err := client.ExperimentalEvents().Subscribe(t.Context(), tsSubOpts())
	var e *MCPClientError
	if !errors.As(err, &e) || e.Code != -32015 {
		t.Fatalf("err = %v", err)
	}
	p := store.first()
	if p.Status != MCPEventStatusPending || !strings.HasPrefix(p.Delivery.Secret, "whsec_") {
		t.Fatalf("pending = %#v", p)
	}
}
