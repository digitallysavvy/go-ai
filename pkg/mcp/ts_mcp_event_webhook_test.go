package mcp

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"
)

var (
	tsWhGap  = map[string]interface{}{"type": "gap", "cursor": "cursor_fresh"}
	tsWhTerm = map[string]interface{}{"type": "terminated", "error": map[string]interface{}{
		"code": -32012, "message": "Forbidden", "data": map[string]interface{}{"reason": "Access revoked"},
	}}
)

func tsWhControls() []map[string]interface{} { return []map[string]interface{}{tsWhGap, tsWhTerm} }

func tsWhInfo(sub *MCPEventSubscription) MCPEventSubscriptionInfo {
	return MCPEventSubscriptionInfo{
		ID: sub.ID, Name: sub.Name, Arguments: sub.Arguments,
		Delivery:      MCPEventDeliveryInfo{Mode: "webhook", URL: sub.Delivery.URL},
		RefreshBefore: sub.RefreshBefore,
	}
}

// tsWhStored fails unless the stored subscription equals want.
func tsWhStored(t *testing.T, h *webhookHarness, want MCPEventSubscription) {
	t.Helper()
	got := h.store.get(want.Key)
	if got == nil || !reflect.DeepEqual(*got, want) {
		t.Fatalf("stored = %#v\nwant     %#v", got, want)
	}
}

func tsWhCursor(t *testing.T, h *webhookHarness) string {
	t.Helper()
	s := h.store.get("local_1")
	if s == nil || s.Cursor == nil {
		t.Fatalf("stored = %#v", s)
	}
	return *s.Cursor
}

func tsWhPatch(t *testing.T, h *webhookHarness, p MCPEventSubscriptionPatch) {
	t.Helper()
	if err := h.store.Update(context.Background(), "local_1", p); err != nil {
		t.Fatal(err)
	}
}

func tsWhPending() MCPEventSubscriptionPatch {
	s := MCPEventStatusPending
	return MCPEventSubscriptionPatch{Status: &s}
}

func tsWhExpired() MCPEventSubscriptionPatch {
	return MCPEventSubscriptionPatch{RefreshBefore: NullableOf(mcpEventNow().Add(-time.Second).Format(time.RFC3339))}
}

// TS: packages/mcp/src/tool/mcp-event-webhook.test.ts :: MCP event webhook receiver > verifies exact body bytes and forwards validated data without exposing the secret
func TestTSMCPEventWebhookVerifiesBodyBytesAndForwardsData(t *testing.T) {
	h := newWebhookHarness(t)
	var got []MCPEventWebhookEventArgs
	handler, err := ExperimentalCreateMCPEventWebhook(MCPEventWebhookOptions{
		Store: h.store,
		ValidatePayload: func(_ context.Context, def MCPEventDefinition, data map[string]interface{}) error {
			if def.Name != "comment.created" {
				return fmt.Errorf("validator got definition %q", def.Name)
			}
			if _, ok := data["text"].(string); !ok || len(data) != 1 {
				return errors.New("payload is not exactly {text: string}")
			}
			return nil
		},
		OnEvent: func(_ context.Context, a MCPEventWebhookEventArgs) error {
			got = append(got, a)
			return nil
		},
		OnGap:        func(context.Context, MCPEventWebhookGapArgs) error { t.Error("OnGap called"); return nil },
		OnTerminated: func(context.Context, MCPEventWebhookTerminatedArgs) error { t.Error("OnTerminated called"); return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.MarshalIndent(testEvent, "", "  ")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, signedEventRequestBody(h.sub, body, "evt_1", fmt.Sprint(mcpEventNow().Unix()), h.sub.Delivery.Secret))
	if rec.Code != 204 || len(got) != 1 {
		t.Fatalf("status = %d, events = %d", rec.Code, len(got))
	}
	if !reflect.DeepEqual(got[0].Subscription, tsWhInfo(h.sub)) {
		t.Fatalf("subscription = %#v", got[0].Subscription)
	}
	ev := got[0].Event
	if ev.EventID != "evt_1" || ev.Name != "comment.created" || ev.Timestamp != "2026-10-05T12:00:00Z" ||
		ev.Cursor == nil || *ev.Cursor != "cursor_2" || !reflect.DeepEqual(ev.Data, map[string]interface{}{"text": "Please review ✨"}) {
		t.Fatalf("event = %#v", ev)
	}
	if tsWhCursor(t, h) != "cursor_2" {
		t.Fatal("cursor not advanced")
	}
}

// TS: packages/mcp/src/tool/mcp-event-webhook.test.ts :: MCP event webhook receiver > automatically echoes signed verification while the subscription is pending
func TestTSMCPEventWebhookEchoesSignedVerificationWhilePending(t *testing.T) {
	h := newWebhookHarness(t)
	h.sub.Status = MCPEventStatusPending
	h.sub.ID = ""
	_ = h.store.Set(context.Background(), *h.sub)
	req := signedEventRequest(h.sub, map[string]interface{}{"type": "verification", "challenge": "single_use_nonce"}, "msg_verification_1")
	rec := httptest.NewRecorder()
	h.handler.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("status = %d", rec.Code)
	}
	tsAssertJSON(t, json.RawMessage(rec.Body.Bytes()), `{"challenge":"single_use_nonce"}`)
	if h.events+len(h.gaps)+len(h.terms) != 0 {
		t.Fatal("a callback ran")
	}
	s := h.store.get("local_1")
	if s.Status != MCPEventStatusPending || *s.Cursor != "cursor_1" {
		t.Fatalf("stored = %#v", s)
	}
}

// TS: packages/mcp/src/tool/mcp-event-webhook.test.ts :: MCP event webhook receiver > passes event data through when no payload validator is supplied
func TestTSMCPEventWebhookWithoutPayloadValidator(t *testing.T) {
	h := newWebhookHarness(t)
	var got []MCPEventWebhookEventArgs
	handler, err := ExperimentalCreateMCPEventWebhook(MCPEventWebhookOptions{
		Store: h.store,
		OnEvent: func(_ context.Context, a MCPEventWebhookEventArgs) error {
			got = append(got, a)
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	delivered := map[string]interface{}{}
	for k, v := range testEvent {
		delivered[k] = v
	}
	delivered["data"] = map[string]interface{}{"different": true}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, signedEventRequest(h.sub, delivered, "evt_1"))
	if rec.Code != 204 || len(got) != 1 {
		t.Fatalf("status = %d, got = %#v", rec.Code, got)
	}
	// The whole forwarded event equals the delivered one.
	ev := got[0].Event
	if ev.EventID != "evt_1" || ev.Name != "comment.created" || ev.Timestamp != "2026-10-05T12:00:00Z" ||
		ev.Cursor == nil || *ev.Cursor != "cursor_2" || !reflect.DeepEqual(ev.Data, map[string]interface{}{"different": true}) {
		t.Fatalf("event = %#v", ev)
	}
	if tsWhCursor(t, h) != "cursor_2" {
		t.Fatal("cursor not advanced")
	}
}

// TS: packages/mcp/src/tool/mcp-event-webhook.test.ts :: MCP event webhook receiver > does not echo an unsigned verification challenge
func TestTSMCPEventWebhookDoesNotEchoUnsignedVerification(t *testing.T) {
	h := newWebhookHarness(t)
	req := signedEventRequest(h.sub, map[string]interface{}{"type": "verification", "challenge": "nonce"}, "evt_1")
	req.Header.Del("webhook-signature")
	if code := h.do(req); code != 401 || h.events != 0 {
		t.Fatalf("status = %d, events = %d", code, h.events)
	}
}

// TS: packages/mcp/src/tool/mcp-event-webhook.test.ts :: MCP event webhook receiver > returns a retryable status for events received before activation
func TestTSMCPEventWebhookRetryableBeforeActivation(t *testing.T) {
	h := newWebhookHarness(t)
	tsWhPatch(t, h, tsWhPending())
	if code := h.do(signedEventRequest(h.sub, testEvent, "evt_1")); code != 503 || h.events != 0 {
		t.Fatalf("status = %d, events = %d", code, h.events)
	}
}

// TS: packages/mcp/src/tool/mcp-event-webhook.test.ts :: MCP event webhook receiver > rejects a tampered body and does not advance the cursor
func TestTSMCPEventWebhookRejectsTamperedBody(t *testing.T) {
	h := newWebhookHarness(t)
	signed := signedEventRequest(h.sub, testEvent, "evt_1")
	tampered := httptest.NewRequest(http.MethodPost, signed.URL.String(), strings.NewReader(`{"eventId":"evt_1","name":"comment.created","timestamp":"2026-10-05T12:00:00Z","data":{"text":"tampered"},"cursor":"cursor_2"}`))
	tampered.Header = signed.Header
	if code := h.do(tampered); code != 401 || h.events != 0 {
		t.Fatalf("status = %d, events = %d", code, h.events)
	}
	if tsWhCursor(t, h) != "cursor_1" {
		t.Fatal("cursor advanced")
	}
}

// TS: packages/mcp/src/tool/mcp-event-webhook.test.ts :: MCP event webhook receiver > accepts signing timestamps %s seconds from now at the tolerance boundary
func TestTSMCPEventWebhookAcceptsTimestampsAtToleranceBoundary(t *testing.T) {
	for _, seconds := range []int64{-300, 300} {
		// TS: packages/mcp/src/tool/mcp-event-webhook.test.ts :: MCP event webhook receiver > accepts signing timestamps -300 seconds from now at the tolerance boundary
		// TS: packages/mcp/src/tool/mcp-event-webhook.test.ts :: MCP event webhook receiver > accepts signing timestamps 300 seconds from now at the tolerance boundary
		t.Run("accepts signing timestamps "+fmt.Sprint(seconds)+" seconds from now at the tolerance boundary", func(t *testing.T) {
			h := newWebhookHarness(t)
			body, _ := json.Marshal(testEvent)
			req := signedEventRequestBody(h.sub, body, "evt_1", fmt.Sprint(mcpEventNow().Unix()+seconds), h.sub.Delivery.Secret)
			if code := h.do(req); code != 204 || h.events != 1 {
				t.Fatalf("status = %d, events = %d", code, h.events)
			}
		})
	}
}

// TS: packages/mcp/src/tool/mcp-event-webhook.test.ts :: MCP event webhook receiver > rejects signing timestamps %s seconds from now
func TestTSMCPEventWebhookRejectsTimestampsOutsideTolerance(t *testing.T) {
	for _, seconds := range []int64{-301, 301} {
		// TS: packages/mcp/src/tool/mcp-event-webhook.test.ts :: MCP event webhook receiver > rejects signing timestamps -301 seconds from now
		// TS: packages/mcp/src/tool/mcp-event-webhook.test.ts :: MCP event webhook receiver > rejects signing timestamps 301 seconds from now
		t.Run("rejects signing timestamps "+fmt.Sprint(seconds)+" seconds from now", func(t *testing.T) {
			h := newWebhookHarness(t)
			body, _ := json.Marshal(testEvent)
			req := signedEventRequestBody(h.sub, body, "evt_1", fmt.Sprint(mcpEventNow().Unix()+seconds), h.sub.Delivery.Secret)
			if code := h.do(req); code != 401 || h.events != 0 {
				t.Fatalf("status = %d, events = %d", code, h.events)
			}
			if tsWhCursor(t, h) != "cursor_1" {
				t.Fatal("cursor advanced")
			}
		})
	}
}

// TS: packages/mcp/src/tool/mcp-event-webhook.test.ts :: MCP event webhook receiver > requires the %s header
func TestTSMCPEventWebhookRequiresHeaders(t *testing.T) {
	for _, header := range []string{"webhook-id", "webhook-timestamp", "webhook-signature", "X-MCP-Subscription-Id"} {
		// TS: packages/mcp/src/tool/mcp-event-webhook.test.ts :: MCP event webhook receiver > requires the webhook-id header
		// TS: packages/mcp/src/tool/mcp-event-webhook.test.ts :: MCP event webhook receiver > requires the webhook-timestamp header
		// TS: packages/mcp/src/tool/mcp-event-webhook.test.ts :: MCP event webhook receiver > requires the webhook-signature header
		// TS: packages/mcp/src/tool/mcp-event-webhook.test.ts :: MCP event webhook receiver > requires the X-MCP-Subscription-Id header
		t.Run("requires the "+header+" header", func(t *testing.T) {
			h := newWebhookHarness(t)
			req := signedEventRequest(h.sub, testEvent, "evt_1")
			req.Header.Del(header)
			if code := h.do(req); code != 401 {
				t.Fatalf("status = %d", code)
			}
		})
	}
}

// TS: packages/mcp/src/tool/mcp-event-webhook.test.ts :: MCP event webhook receiver > accepts a valid rotation signature alongside an invalid signature
func TestTSMCPEventWebhookAcceptsRotationSignature(t *testing.T) {
	h := newWebhookHarness(t)
	req := signedEventRequest(h.sub, testEvent, "evt_1")
	req.Header.Set("webhook-signature", "v1,malformed v2,unknown "+req.Header.Get("webhook-signature"))
	if code := h.do(req); code != 204 {
		t.Fatalf("status = %d", code)
	}
}

// TS: packages/mcp/src/tool/mcp-event-webhook.test.ts :: MCP event webhook receiver > rejects a signature made with another secret
func TestTSMCPEventWebhookRejectsOtherSecret(t *testing.T) {
	h := newWebhookHarness(t)
	other := "whsec_" + base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{2}, 32))
	body, _ := json.Marshal(testEvent)
	req := signedEventRequestBody(h.sub, body, "evt_1", fmt.Sprint(mcpEventNow().Unix()), other)
	if code := h.do(req); code != 401 {
		t.Fatalf("status = %d", code)
	}
}

// TS: packages/mcp/src/tool/mcp-event-webhook.test.ts :: MCP event webhook receiver > rejects an unknown routing key or a substituted subscription header
func TestTSMCPEventWebhookRejectsUnknownRoutingKeyOrSubstitutedHeader(t *testing.T) {
	h := newWebhookHarness(t)
	req := signedEventRequest(h.sub, testEvent, "evt_1")
	req.Header.Set("X-MCP-Subscription-Id", "sub_other")
	if code := h.do(req); code != 401 {
		t.Fatalf("substituted header: status = %d", code)
	}
	body, _ := json.Marshal(testEvent)
	unknown := httptest.NewRequest(http.MethodPost, "https://app.example/events?mcp_event_subscription=missing", bytes.NewReader(body))
	unknown.Header = req.Header
	if code := h.do(unknown); code != 401 {
		t.Fatalf("unknown key: status = %d", code)
	}
}

// TS: packages/mcp/src/tool/mcp-event-webhook.test.ts :: MCP event webhook receiver > rejects invalid event envelopes or payloads
func TestTSMCPEventWebhookRejectsInvalidEnvelopesOrPayloads(t *testing.T) {
	mod := func(k string, v interface{}) map[string]interface{} {
		m := map[string]interface{}{}
		for key, val := range testEvent {
			m[key] = val
		}
		m[k] = v
		return m
	}
	for i, invalid := range []map[string]interface{}{
		mod("name", "other.event"),
		mod("timestamp", "invalid"),
		mod("data", map[string]interface{}{"text": 42}),
		mod("data", map[string]interface{}{"text": "comment", "unexpected": true}),
	} {
		// TS: packages/mcp/src/tool/mcp-event-webhook.test.ts :: MCP event webhook receiver > rejects invalid event envelopes or payloads
		t.Run(fmt.Sprintf("rejects invalid event envelopes or payloads #%d", i+1), func(t *testing.T) {
			h := newWebhookHarness(t)
			if code := h.do(signedEventRequest(h.sub, invalid, "evt_1")); code != 400 || h.events != 0 {
				t.Fatalf("status = %d, events = %d", code, h.events)
			}
			if tsWhCursor(t, h) != "cursor_1" {
				t.Fatal("cursor advanced")
			}
		})
	}
}

// TS: packages/mcp/src/tool/mcp-event-webhook.test.ts :: MCP event webhook receiver > handles signed $type controls separately from events
func TestTSMCPEventWebhookHandlesSignedControls(t *testing.T) {
	for _, control := range tsWhControls() {
		typ := control["type"].(string)
		// TS: packages/mcp/src/tool/mcp-event-webhook.test.ts :: MCP event webhook receiver > handles signed gap controls separately from events
		// TS: packages/mcp/src/tool/mcp-event-webhook.test.ts :: MCP event webhook receiver > handles signed terminated controls separately from events
		t.Run("handles signed "+typ+" controls separately from events", func(t *testing.T) {
			h := newWebhookHarness(t)
			id := "msg_" + typ + "_1"
			if code := h.do(signedEventRequest(h.sub, control, id)); code != 204 {
				t.Fatalf("status = %d", code)
			}
			if h.events != 0 {
				t.Fatal("OnEvent ran for a control")
			}
			if typ == "gap" {
				if len(h.gaps) != 1 || len(h.terms) != 0 {
					t.Fatalf("gaps = %d, terms = %d", len(h.gaps), len(h.terms))
				}
				g := h.gaps[0]
				if g.MessageID != id || !reflect.DeepEqual(g.Subscription, tsWhInfo(h.sub)) ||
					g.Gap.Type != "gap" || g.Gap.Cursor != "cursor_fresh" || !g.Gap.Truncated {
					t.Fatalf("gap args = %#v", g)
				}
				s := h.store.get("local_1")
				if *s.Cursor != "cursor_fresh" || !s.Truncated || s.Status != MCPEventStatusActive {
					t.Fatalf("stored = %#v", s)
				}
				if code := h.do(signedEventRequest(h.sub, testEvent, "evt_1")); code != 204 {
					t.Fatalf("event after gap: status = %d", code)
				}
				return
			}
			if len(h.terms) != 1 || len(h.gaps) != 0 {
				t.Fatalf("gaps = %d, terms = %d", len(h.gaps), len(h.terms))
			}
			a := h.terms[0]
			if a.MessageID != id || !reflect.DeepEqual(a.Subscription, tsWhInfo(h.sub)) ||
				a.Termination.Type != "terminated" || a.Termination.Error.Code != -32012 ||
				a.Termination.Error.Message != "Forbidden" ||
				!reflect.DeepEqual(a.Termination.Error.Data, map[string]interface{}{"reason": "Access revoked"}) {
				t.Fatalf("termination args = %#v", a)
			}
			if h.store.get("local_1") != nil {
				t.Fatal("subscription not removed")
			}
		})
	}
}

// TS: packages/mcp/src/tool/mcp-event-webhook.test.ts :: MCP event webhook receiver > returns 503 and preserves state when $type control handling fails
func TestTSMCPEventWebhookControlCallbackFailure(t *testing.T) {
	for _, control := range tsWhControls() {
		typ := control["type"].(string)
		// TS: packages/mcp/src/tool/mcp-event-webhook.test.ts :: MCP event webhook receiver > returns 503 and preserves state when gap control handling fails
		// TS: packages/mcp/src/tool/mcp-event-webhook.test.ts :: MCP event webhook receiver > returns 503 and preserves state when terminated control handling fails
		t.Run("returns 503 and preserves state when "+typ+" control handling fails", func(t *testing.T) {
			h := newWebhookHarness(t)
			before := *h.store.get("local_1")
			h.failCb = errors.New("Queue unavailable")
			if code := h.do(signedEventRequest(h.sub, control, "m1")); code != 503 {
				t.Fatalf("status = %d", code)
			}
			tsWhStored(t, h, before)
			if h.errs != 1 || h.events != 0 {
				t.Fatalf("errs = %d, events = %d", h.errs, h.events)
			}
			h.failCb = nil
			if code := h.do(signedEventRequest(h.sub, control, "m1")); code != 204 {
				t.Fatalf("retry status = %d", code)
			}
		})
	}
}

// TS: packages/mcp/src/tool/mcp-event-webhook.test.ts :: MCP event webhook receiver > returns 503 if saving $type control state fails
func TestTSMCPEventWebhookControlStorageFailure(t *testing.T) {
	for _, control := range tsWhControls() {
		typ := control["type"].(string)
		// TS: packages/mcp/src/tool/mcp-event-webhook.test.ts :: MCP event webhook receiver > returns 503 if saving gap control state fails
		// TS: packages/mcp/src/tool/mcp-event-webhook.test.ts :: MCP event webhook receiver > returns 503 if saving terminated control state fails
		t.Run("returns 503 if saving "+typ+" control state fails", func(t *testing.T) {
			h := newWebhookHarness(t)
			before := *h.store.get("local_1")
			h.store.failUpd = errors.New("Database unavailable")
			h.store.failDel = errors.New("Database unavailable")
			if code := h.do(signedEventRequest(h.sub, control, "m1")); code != 503 {
				t.Fatalf("status = %d", code)
			}
			tsWhStored(t, h, before)
			if h.errs != 1 {
				t.Fatalf("errs = %d", h.errs)
			}
			h.store.failUpd, h.store.failDel = nil, nil
			if code := h.do(signedEventRequest(h.sub, control, "m1")); code != 204 {
				t.Fatalf("retry status = %d", code)
			}
		})
	}
}

// TS: packages/mcp/src/tool/mcp-event-webhook.test.ts :: MCP event webhook receiver > updates $type control state when no lifecycle callbacks are configured
func TestTSMCPEventWebhookControlStateWithoutLifecycleCallbacks(t *testing.T) {
	for _, control := range tsWhControls() {
		typ := control["type"].(string)
		// TS: packages/mcp/src/tool/mcp-event-webhook.test.ts :: MCP event webhook receiver > updates gap control state when no lifecycle callbacks are configured
		// TS: packages/mcp/src/tool/mcp-event-webhook.test.ts :: MCP event webhook receiver > updates terminated control state when no lifecycle callbacks are configured
		t.Run("updates "+typ+" control state when no lifecycle callbacks are configured", func(t *testing.T) {
			h := newWebhookHarness(t)
			events := 0
			handler, err := ExperimentalCreateMCPEventWebhook(MCPEventWebhookOptions{
				Store:   h.store,
				OnEvent: func(context.Context, MCPEventWebhookEventArgs) error { events++; return nil },
			})
			if err != nil {
				t.Fatal(err)
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, signedEventRequest(h.sub, control, "m1"))
			if rec.Code != 204 || events != 0 {
				t.Fatalf("status = %d, events = %d", rec.Code, events)
			}
			s := h.store.get("local_1")
			if typ == "gap" {
				if s == nil || *s.Cursor != "cursor_fresh" || !s.Truncated {
					t.Fatalf("stored = %#v", s)
				}
			} else if s != nil {
				t.Fatalf("stored = %#v, want removed", s)
			}
		})
	}
}

// TS: packages/mcp/src/tool/mcp-event-webhook.test.ts :: MCP event webhook receiver > allows configuring only %s and still handles both control types
func TestTSMCPEventWebhookOnlyOneLifecycleCallback(t *testing.T) {
	for _, name := range []string{"onGap", "onTerminated"} {
		// TS: packages/mcp/src/tool/mcp-event-webhook.test.ts :: MCP event webhook receiver > allows configuring only onGap and still handles both control types
		// TS: packages/mcp/src/tool/mcp-event-webhook.test.ts :: MCP event webhook receiver > allows configuring only onTerminated and still handles both control types
		t.Run("allows configuring only "+name+" and still handles both control types", func(t *testing.T) {
			h := newWebhookHarness(t)
			var gaps []MCPEventWebhookGapArgs
			var terms []MCPEventWebhookTerminatedArgs
			opts := MCPEventWebhookOptions{
				Store:   h.store,
				OnEvent: func(context.Context, MCPEventWebhookEventArgs) error { t.Error("OnEvent called"); return nil },
			}
			if name == "onGap" {
				opts.OnGap = func(_ context.Context, a MCPEventWebhookGapArgs) error { gaps = append(gaps, a); return nil }
			} else {
				opts.OnTerminated = func(_ context.Context, a MCPEventWebhookTerminatedArgs) error { terms = append(terms, a); return nil }
			}
			handler, err := ExperimentalCreateMCPEventWebhook(opts)
			if err != nil {
				t.Fatal(err)
			}
			for _, control := range tsWhControls() {
				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, signedEventRequest(h.sub, control, "m_"+control["type"].(string)))
				if rec.Code != 204 {
					t.Fatalf("%v: status = %d", control["type"], rec.Code)
				}
			}
			if name == "onGap" {
				if len(gaps) != 1 || gaps[0].Gap.Cursor != "cursor_fresh" || !gaps[0].Gap.Truncated {
					t.Fatalf("gaps = %#v", gaps)
				}
			} else if len(terms) != 1 || terms[0].Termination.Error.Code != -32012 {
				t.Fatalf("terms = %#v", terms)
			}
			if h.store.get("local_1") != nil {
				t.Fatal("subscription not removed by the termination")
			}
		})
	}
}

// TS: packages/mcp/src/tool/mcp-event-webhook.test.ts :: MCP event webhook receiver > handles $type controls even when the local expiration has passed
func TestTSMCPEventWebhookControlsAfterLocalExpiration(t *testing.T) {
	for _, control := range tsWhControls() {
		typ := control["type"].(string)
		// TS: packages/mcp/src/tool/mcp-event-webhook.test.ts :: MCP event webhook receiver > handles gap controls even when the local expiration has passed
		// TS: packages/mcp/src/tool/mcp-event-webhook.test.ts :: MCP event webhook receiver > handles terminated controls even when the local expiration has passed
		t.Run("handles "+typ+" controls even when the local expiration has passed", func(t *testing.T) {
			h := newWebhookHarness(t)
			tsWhPatch(t, h, tsWhExpired())
			if code := h.do(signedEventRequest(h.sub, control, "m1")); code != 204 {
				t.Fatalf("status = %d", code)
			}
			if got := map[string]int{"gap": len(h.gaps), "terminated": len(h.terms)}[typ]; got != 1 || h.events != 0 {
				t.Fatalf("callback count = %d, events = %d", got, h.events)
			}
		})
	}
}

// TS: packages/mcp/src/tool/mcp-event-webhook.test.ts :: MCP event webhook receiver > returns 503 for $type controls while subscription activation is pending
func TestTSMCPEventWebhookControlsWhileActivationPending(t *testing.T) {
	for _, control := range tsWhControls() {
		typ := control["type"].(string)
		// TS: packages/mcp/src/tool/mcp-event-webhook.test.ts :: MCP event webhook receiver > returns 503 for gap controls while subscription activation is pending
		// TS: packages/mcp/src/tool/mcp-event-webhook.test.ts :: MCP event webhook receiver > returns 503 for terminated controls while subscription activation is pending
		t.Run("returns 503 for "+typ+" controls while subscription activation is pending", func(t *testing.T) {
			h := newWebhookHarness(t)
			pending := MCPEventStatusPending
			tsWhPatch(t, h, MCPEventSubscriptionPatch{Status: &pending, ID: NullableNull[string]()})
			if code := h.do(signedEventRequest(h.sub, control, "m1")); code != 503 {
				t.Fatalf("status = %d", code)
			}
			if len(h.gaps)+len(h.terms) != 0 {
				t.Fatal("a lifecycle callback ran")
			}
			s := h.store.get("local_1")
			if s.Status != MCPEventStatusPending || *s.Cursor != "cursor_1" || s.Truncated {
				t.Fatalf("stored = %#v", s)
			}
		})
	}
}

// TS: packages/mcp/src/tool/mcp-event-webhook.test.ts :: MCP event webhook receiver > returns 503 for gap controls while renewal is pending
func TestTSMCPEventWebhookGapWhileRenewalPending(t *testing.T) {
	h := newWebhookHarness(t)
	tsWhPatch(t, h, tsWhPending())
	if code := h.do(signedEventRequest(h.sub, tsWhGap, "m1")); code != 503 {
		t.Fatalf("status = %d", code)
	}
	if len(h.gaps)+len(h.terms) != 0 {
		t.Fatal("a lifecycle callback ran")
	}
	s := h.store.get("local_1")
	if s.ID != "sub_1" || s.Status != MCPEventStatusPending || *s.Cursor != "cursor_1" || s.Truncated {
		t.Fatalf("stored = %#v", s)
	}
}

// TS: packages/mcp/src/tool/mcp-event-webhook.test.ts :: MCP event webhook receiver > returns 503 and preserves a pending renewal when termination %s fails
func TestTSMCPEventWebhookTerminationFailsDuringRenewal(t *testing.T) {
	for _, failure := range []string{"callback", "storage"} {
		// TS: packages/mcp/src/tool/mcp-event-webhook.test.ts :: MCP event webhook receiver > returns 503 and preserves a pending renewal when termination callback fails
		// TS: packages/mcp/src/tool/mcp-event-webhook.test.ts :: MCP event webhook receiver > returns 503 and preserves a pending renewal when termination storage fails
		t.Run("returns 503 and preserves a pending renewal when termination "+failure+" fails", func(t *testing.T) {
			h := newWebhookHarness(t)
			tsWhPatch(t, h, tsWhPending())
			pending := *h.store.get("local_1")
			if failure == "callback" {
				h.failCb = errors.New("Queue unavailable")
			} else {
				h.store.failDel = errors.New("Database unavailable")
			}
			if code := h.do(signedEventRequest(h.sub, tsWhTerm, "m1")); code != 503 {
				t.Fatalf("status = %d", code)
			}
			tsWhStored(t, h, pending)
			if h.errs != 1 || h.events != 0 || len(h.gaps) != 0 {
				t.Fatalf("errs = %d, events = %d, gaps = %d", h.errs, h.events, len(h.gaps))
			}
			h.failCb, h.store.failDel = nil, nil
			if code := h.do(signedEventRequest(h.sub, tsWhTerm, "m1")); code != 204 {
				t.Fatalf("retry status = %d", code)
			}
			if h.store.get("local_1") != nil {
				t.Fatal("subscription not removed")
			}
		})
	}
}

// TS: packages/mcp/src/tool/mcp-event-webhook.test.ts :: MCP event webhook receiver > rejects %s termination while renewal is pending
func TestTSMCPEventWebhookRejectsInvalidTerminationDuringRenewal(t *testing.T) {
	for _, invalid := range []string{"unsigned", "wrong signature", "wrong subscription", "malformed"} {
		// TS: packages/mcp/src/tool/mcp-event-webhook.test.ts :: MCP event webhook receiver > rejects unsigned termination while renewal is pending
		// TS: packages/mcp/src/tool/mcp-event-webhook.test.ts :: MCP event webhook receiver > rejects wrong signature termination while renewal is pending
		// TS: packages/mcp/src/tool/mcp-event-webhook.test.ts :: MCP event webhook receiver > rejects wrong subscription termination while renewal is pending
		// TS: packages/mcp/src/tool/mcp-event-webhook.test.ts :: MCP event webhook receiver > rejects malformed termination while renewal is pending
		t.Run("rejects "+invalid+" termination while renewal is pending", func(t *testing.T) {
			h := newWebhookHarness(t)
			tsWhPatch(t, h, tsWhPending())
			pending := *h.store.get("local_1")
			var body interface{} = tsWhTerm
			if invalid == "malformed" {
				body = map[string]interface{}{"type": "terminated"}
			}
			req := signedEventRequest(h.sub, body, "m1")
			switch invalid {
			case "unsigned":
				req.Header.Del("webhook-signature")
			case "wrong signature":
				req.Header.Set("webhook-signature", "v1,invalid")
			case "wrong subscription":
				req.Header.Set("X-MCP-Subscription-Id", "sub_other")
			}
			want := 401
			if invalid == "malformed" {
				want = 400
			}
			if code := h.do(req); code != want {
				t.Fatalf("status = %d, want %d", code, want)
			}
			if len(h.terms) != 0 {
				t.Fatal("OnTerminated ran")
			}
			tsWhStored(t, h, pending)
		})
	}
}

// TS: packages/mcp/src/tool/mcp-event-webhook.test.ts :: MCP event webhook receiver > rejects unsigned $type controls without notifying or changing state
func TestTSMCPEventWebhookRejectsUnsignedControls(t *testing.T) {
	for _, control := range tsWhControls() {
		typ := control["type"].(string)
		// TS: packages/mcp/src/tool/mcp-event-webhook.test.ts :: MCP event webhook receiver > rejects unsigned gap controls without notifying or changing state
		// TS: packages/mcp/src/tool/mcp-event-webhook.test.ts :: MCP event webhook receiver > rejects unsigned terminated controls without notifying or changing state
		t.Run("rejects unsigned "+typ+" controls without notifying or changing state", func(t *testing.T) {
			h := newWebhookHarness(t)
			before := *h.store.get("local_1")
			req := signedEventRequest(h.sub, control, "m1")
			req.Header.Del("webhook-signature")
			if code := h.do(req); code != 401 {
				t.Fatalf("status = %d", code)
			}
			if len(h.gaps)+len(h.terms)+h.events != 0 {
				t.Fatal("a callback ran")
			}
			tsWhStored(t, h, before)
		})
	}
}

// TS: packages/mcp/src/tool/mcp-event-webhook.test.ts :: MCP event webhook receiver > rejects invalid control envelopes without notifying or changing state: %j
func TestTSMCPEventWebhookRejectsInvalidControlEnvelopes(t *testing.T) {
	for _, control := range []map[string]interface{}{
		{"type": "unknown", "cursor": "cursor_3"},
		{"type": "gap"},
		{"type": "gap", "cursor": 42},
		{"type": "terminated"},
		{"type": "terminated", "error": map[string]interface{}{"code": "invalid", "message": "Forbidden"}},
	} {
		raw, _ := json.Marshal(control)
		// TS: packages/mcp/src/tool/mcp-event-webhook.test.ts :: MCP event webhook receiver > rejects invalid control envelopes without notifying or changing state: {"type":"unknown","cursor":"cursor_3"}
		// TS: packages/mcp/src/tool/mcp-event-webhook.test.ts :: MCP event webhook receiver > rejects invalid control envelopes without notifying or changing state: {"type":"gap"}
		// TS: packages/mcp/src/tool/mcp-event-webhook.test.ts :: MCP event webhook receiver > rejects invalid control envelopes without notifying or changing state: {"type":"gap","cursor":42}
		// TS: packages/mcp/src/tool/mcp-event-webhook.test.ts :: MCP event webhook receiver > rejects invalid control envelopes without notifying or changing state: {"type":"terminated"}
		// TS: packages/mcp/src/tool/mcp-event-webhook.test.ts :: MCP event webhook receiver > rejects invalid control envelopes without notifying or changing state: {"type":"terminated","error":{"code":"invalid","message":"Forbidden"}}
		t.Run("rejects invalid control envelopes without notifying or changing state: "+string(raw), func(t *testing.T) {
			h := newWebhookHarness(t)
			before := *h.store.get("local_1")
			if code := h.do(signedEventRequest(h.sub, control, "m1")); code != 400 {
				t.Fatalf("status = %d", code)
			}
			if len(h.gaps)+len(h.terms)+h.events != 0 {
				t.Fatal("a callback ran")
			}
			tsWhStored(t, h, before)
		})
	}
}

// TS: packages/mcp/src/tool/mcp-event-webhook.test.ts :: MCP event webhook receiver > rejects signed invalid JSON
func TestTSMCPEventWebhookRejectsSignedInvalidJSON(t *testing.T) {
	h := newWebhookHarness(t)
	req := signedEventRequestBody(h.sub, []byte("{ invalid"), "evt_1", fmt.Sprint(mcpEventNow().Unix()), h.sub.Delivery.Secret)
	if code := h.do(req); code != 400 {
		t.Fatalf("status = %d", code)
	}
}

// TS: packages/mcp/src/tool/mcp-event-webhook.test.ts :: MCP event webhook receiver > returns 503 on application failure and saves no cursor
func TestTSMCPEventWebhookApplicationFailure(t *testing.T) {
	h := newWebhookHarness(t)
	h.failCb = errors.New("Queue unavailable")
	if code := h.do(signedEventRequest(h.sub, testEvent, "evt_1")); code != 503 {
		t.Fatalf("status = %d", code)
	}
	if tsWhCursor(t, h) != "cursor_1" || h.errs != 1 {
		t.Fatalf("cursor = %s, errs = %d", tsWhCursor(t, h), h.errs)
	}
	h.failCb = nil
	if code := h.do(signedEventRequest(h.sub, testEvent, "evt_1")); code != 204 {
		t.Fatalf("retry status = %d", code)
	}
}

// tsFailingGetStore fails every Get, like the TS test replacing store.get.
type tsFailingGetStore struct{ *memEventStore }

func (tsFailingGetStore) Get(context.Context, string) (*MCPEventSubscription, error) {
	return nil, errors.New("Database unavailable")
}

// TS: packages/mcp/src/tool/mcp-event-webhook.test.ts :: MCP event webhook receiver > returns 503 on storage failure
func TestTSMCPEventWebhookStorageFailure(t *testing.T) {
	h := newWebhookHarness(t)
	events := 0
	handler, err := ExperimentalCreateMCPEventWebhook(MCPEventWebhookOptions{
		Store:   tsFailingGetStore{h.store},
		OnEvent: func(context.Context, MCPEventWebhookEventArgs) error { events++; return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, signedEventRequest(h.sub, testEvent, "evt_1"))
	if rec.Code != 503 || events != 0 {
		t.Fatalf("status = %d, events = %d", rec.Code, events)
	}
}

// TS: packages/mcp/src/tool/mcp-event-webhook.test.ts :: MCP event webhook receiver > returns 410 for expired subscriptions
func TestTSMCPEventWebhookExpiredSubscription(t *testing.T) {
	h := newWebhookHarness(t)
	tsWhPatch(t, h, tsWhExpired())
	if code := h.do(signedEventRequest(h.sub, testEvent, "evt_1")); code != 410 || h.events != 0 {
		t.Fatalf("status = %d, events = %d", code, h.events)
	}
}

// TS: packages/mcp/src/tool/mcp-event-webhook.test.ts :: MCP event webhook receiver > accepts a subscription with no expiration
func TestTSMCPEventWebhookNoExpiration(t *testing.T) {
	h := newWebhookHarness(t)
	tsWhPatch(t, h, MCPEventSubscriptionPatch{RefreshBefore: NullableNull[string]()})
	if code := h.do(signedEventRequest(h.sub, testEvent, "evt_1")); code != 204 {
		t.Fatalf("status = %d", code)
	}
}

// TS: packages/mcp/src/tool/mcp-event-webhook.test.ts :: MCP event webhook receiver > rejects oversized bodies even without Content-Length
func TestTSMCPEventWebhookOversizedBodyWithoutContentLength(t *testing.T) {
	h := newWebhookHarness(t)
	big := bytes.Repeat([]byte(" "), 256*1024+1)
	req := signedEventRequestBody(h.sub, big, "evt_1", fmt.Sprint(mcpEventNow().Unix()), h.sub.Delivery.Secret)
	req.ContentLength = -1
	if code := h.do(req); code != 413 || h.events != 0 {
		t.Fatalf("status = %d, events = %d", code, h.events)
	}
}

// tsReadTracker reports whether the request body was read.
type tsReadTracker struct {
	r    *bytes.Reader
	read bool
}

func (b *tsReadTracker) Read(p []byte) (int, error) { b.read = true; return b.r.Read(p) }

// TS: packages/mcp/src/tool/mcp-event-webhook.test.ts :: MCP event webhook receiver > rejects oversized Content-Length before reading the body
func TestTSMCPEventWebhookOversizedContentLengthBeforeReading(t *testing.T) {
	h := newWebhookHarness(t)
	body, _ := json.Marshal(testEvent)
	tracker := &tsReadTracker{r: bytes.NewReader(body)}
	req := signedEventRequest(h.sub, testEvent, "evt_1")
	req.Body = http.NoBody
	req = req.Clone(context.Background())
	req.Body = readCloser{tracker}
	req.ContentLength = 256*1024 + 1
	if code := h.do(req); code != 413 {
		t.Fatalf("status = %d", code)
	}
	if tracker.read {
		t.Fatal("the body was read before the Content-Length check")
	}
}

type readCloser struct{ *tsReadTracker }

func (readCloser) Close() error { return nil }

// TS: packages/mcp/src/tool/mcp-event-webhook.test.ts :: MCP event webhook receiver > requires POST and JSON content
func TestTSMCPEventWebhookRequiresPOSTAndJSON(t *testing.T) {
	h := newWebhookHarness(t)
	rec := httptest.NewRecorder()
	h.handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, h.sub.Delivery.URL, nil))
	if rec.Code != 405 || rec.Header().Get("Allow") != "POST" {
		t.Fatalf("status = %d, Allow = %q", rec.Code, rec.Header().Get("Allow"))
	}
	req := signedEventRequest(h.sub, testEvent, "evt_1")
	req.Header.Set("content-type", "text/plain")
	if code := h.do(req); code != 415 {
		t.Fatalf("status = %d", code)
	}
}
