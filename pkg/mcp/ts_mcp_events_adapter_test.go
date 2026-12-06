package mcp

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

// tsOps is a MCPEventOperations that records every argument it receives and
// can fail its next call (the vi.fn mocks of the TS tests).
type tsOps struct {
	sub   *ManagedSubscription
	page  *ListManagedSubscriptionsResult
	errOn map[string]error // operation -> error for the next call only

	subscribeIn []ManagedSubscribeInput
	getIDs      []string
	listIn      []ListManagedSubscriptionsInput
	unsubIDs    []string
	ctxs        []context.Context
}

type tsCtxKey struct{}

func (o *tsOps) take(op string) error {
	err := o.errOn[op]
	delete(o.errOn, op)
	return err
}

func (o *tsOps) Subscribe(ctx context.Context, in ManagedSubscribeInput) (*ManagedSubscription, error) {
	o.subscribeIn = append(o.subscribeIn, in)
	o.ctxs = append(o.ctxs, ctx)
	if err := o.take("subscribe"); err != nil {
		return nil, err
	}
	return o.sub, nil
}

func (o *tsOps) GetSubscription(ctx context.Context, id string) (*ManagedSubscription, error) {
	o.getIDs = append(o.getIDs, id)
	o.ctxs = append(o.ctxs, ctx)
	if err := o.take("getSubscription"); err != nil {
		return nil, err
	}
	return o.sub, nil
}

func (o *tsOps) ListSubscriptions(ctx context.Context, in ListManagedSubscriptionsInput) (*ListManagedSubscriptionsResult, error) {
	o.listIn = append(o.listIn, in)
	o.ctxs = append(o.ctxs, ctx)
	if err := o.take("listSubscriptions"); err != nil {
		return nil, err
	}
	return o.page, nil
}

func (o *tsOps) Unsubscribe(ctx context.Context, id string) (*ManagedSubscription, error) {
	o.unsubIDs = append(o.unsubIDs, id)
	o.ctxs = append(o.ctxs, ctx)
	if err := o.take("unsubscribe"); err != nil {
		return nil, err
	}
	stopped := *o.sub
	stopped.Status = ManagedSubscriptionStopped
	stopped.CleanupStatus = "pending"
	return &stopped, nil
}

func newTSOps() *tsOps {
	sub := &ManagedSubscription{ID: "managed_1", Name: "comment.created", Arguments: map[string]interface{}{"document_id": "doc_1"}, Status: ManagedSubscriptionPending}
	return &tsOps{
		sub:   sub,
		page:  &ListManagedSubscriptionsResult{Subscriptions: []ManagedSubscription{*sub}, NextCursor: "page_2"},
		errOn: map[string]error{},
	}
}

// TS: packages/mcp/src/tool/mcp-events-adapter-creation.test.ts :: managed MCP event adapter creation > always invokes createAdapter even if the integration also exposes lifecycle methods
func TestTSMCPEventsAdapterAlwaysInvokesCreateAdapter(t *testing.T) {
	bound := newTSOps()
	both := &tsAdapterWithOps{tsOps: newTSOps(), bound: bound}
	client := NewMCPClient(newTSMockTransport(), MCPClientConfig{ExperimentalEvents: &MCPEventsConfig{Adapter: both}})
	if err := client.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer client.Close() //nolint:errcheck
	in := ManagedSubscribeInput{Name: "comment.created", Arguments: map[string]interface{}{}, IdempotencyKey: "intent_1", TTLMs: NullableNull[int64]()}
	if _, err := client.ExperimentalManagedEvents().Subscribe(t.Context(), in); err != nil {
		t.Fatal(err)
	}
	if both.created != 1 || len(bound.subscribeIn) != 1 || len(both.subscribeIn) != 0 {
		t.Fatalf("created = %d, bound subscribes = %d, integration subscribes = %d", both.created, len(bound.subscribeIn), len(both.subscribeIn))
	}
}

// tsAdapterWithOps is an adapter that is also an operations value itself.
type tsAdapterWithOps struct {
	*tsOps
	bound   *tsOps
	created int
}

func (a *tsAdapterWithOps) CreateAdapter(MCPEventAdapterContext) (MCPEventOperations, error) {
	a.created++
	return a.bound, nil
}

// TS: packages/mcp/src/tool/mcp-events-adapter-creation.test.ts :: managed MCP event adapter creation > isolates the transport configuration from adapter metadata mutations
func TestTSMCPEventsAdapterIsolatesTransportConfig(t *testing.T) {
	// In Go MCPEventAdapterContext is passed by value, so a mutation of it can
	// never reach the transport; the test pins that, and that the transport
	// the client then uses still talks to the configured URL.
	const url = "https://example.com/mcp"
	f := &tsFetch{fn: func(*http.Request, tsFetchCall) (*http.Response, error) { return tsResp(405, "", ""), nil }}
	transport := NewHTTPTransport(HTTPTransportConfig{URL: url, InitialProtocolVersion: LatestLegacyProtocolVersion, HTTPClient: f.client()})
	adapter := &tsMutatingAdapter{ops: newTSOps()}
	client := NewMCPClient(transport, MCPClientConfig{ExperimentalEvents: &MCPEventsConfig{Adapter: adapter}})
	if !adapter.mutated {
		t.Fatal("adapter was not invoked")
	}
	if adapter.seen != (MCPEventAdapterContext{Transport: MCPEventAdapterTransport{Type: MCPEventTransportHTTP, URL: url}}) {
		t.Fatalf("adapter saw %#v", adapter.seen)
	}
	if transport.url != url {
		t.Fatalf("transport URL = %q, want %q", transport.url, url)
	}
	if err := transport.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer transport.Close() //nolint:errcheck
	for len(f.find(http.MethodGet)) == 0 {
		runtimeGosched()
	}
	if got := f.find(http.MethodGet)[0].URL; got != url {
		t.Fatalf("the transport requested %q, want the configured %q", got, url)
	}
	_ = client
}

type tsMutatingAdapter struct {
	ops     *tsOps
	mutated bool
	seen    MCPEventAdapterContext
}

func (a *tsMutatingAdapter) CreateAdapter(c MCPEventAdapterContext) (MCPEventOperations, error) {
	a.seen = c
	c.Transport.URL = "https://other.example/mcp"
	a.mutated = true
	return a.ops, nil
}

// tsURLTransport is a custom transport that happens to expose a URL field.
type tsURLTransport struct {
	*tsMockTransport
	URL string
	url string
}

// TS: packages/mcp/src/tool/mcp-events-adapter-creation.test.ts :: managed MCP event adapter creation > does not infer a URL from arbitrary custom transport properties
func TestTSMCPEventsAdapterDoesNotInferURLFromCustomTransport(t *testing.T) {
	adapter := &fakeAdapter{ops: newTSOps()}
	transport := &tsURLTransport{tsMockTransport: newTSMockTransport(), URL: "https://not-a-standard-property.example", url: "https://not-a-standard-property.example"}
	client := NewMCPClient(transport, MCPClientConfig{ExperimentalEvents: &MCPEventsConfig{Adapter: adapter}})
	if adapter.calls != 1 || !reflect.DeepEqual(adapter.ctxs[0], MCPEventAdapterContext{Transport: MCPEventAdapterTransport{Type: MCPEventTransportCustom}}) {
		t.Fatalf("adapter contexts = %#v", adapter.ctxs)
	}
	// TS then subscribes through the bound operations.
	in := ManagedSubscribeInput{Name: "comment.created", Arguments: map[string]interface{}{}, IdempotencyKey: "intent_1", TTLMs: NullableNull[int64]()}
	if err := client.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer client.Close() //nolint:errcheck
	if _, err := client.ExperimentalManagedEvents().Subscribe(t.Context(), in); err != nil {
		t.Fatal(err)
	}
	if ops := adapter.ops.(*tsOps); len(ops.subscribeIn) != 1 {
		t.Fatalf("subscribes = %d", len(ops.subscribeIn))
	}
}

// TS: packages/mcp/src/tool/mcp-events-adapter-creation.test.ts :: managed MCP event adapter creation > creates separate bound operations for each client when an adapter is reused
func TestTSMCPEventsAdapterReusedAcrossClients(t *testing.T) {
	ops := []*tsOps{newTSOps(), newTSOps()}
	adapter := &tsSequenceAdapter{ops: []MCPEventOperations{ops[0], ops[1]}}
	var clients []*MCPClient
	for _, url := range []string{"https://first.example/mcp", "https://second.example/mcp"} {
		clients = append(clients, NewMCPClient(NewHTTPTransport(HTTPTransportConfig{URL: url}), MCPClientConfig{ExperimentalEvents: &MCPEventsConfig{Adapter: adapter}}))
	}
	in := ManagedSubscribeInput{Name: "comment.created", Arguments: map[string]interface{}{}, IdempotencyKey: "intent_1", TTLMs: NullableNull[int64]()}
	in2 := in
	in2.IdempotencyKey = "intent_2"
	if _, err := clients[0].ExperimentalManagedEvents().Subscribe(t.Context(), in); err != nil {
		t.Fatal(err)
	}
	if _, err := clients[1].ExperimentalManagedEvents().Subscribe(t.Context(), in2); err != nil {
		t.Fatal(err)
	}
	want := []MCPEventAdapterContext{
		{Transport: MCPEventAdapterTransport{Type: "http", URL: "https://first.example/mcp"}},
		{Transport: MCPEventAdapterTransport{Type: "http", URL: "https://second.example/mcp"}},
	}
	if !reflect.DeepEqual(adapter.ctxs, want) {
		t.Fatalf("contexts = %#v", adapter.ctxs)
	}
	if !reflect.DeepEqual(ops[0].subscribeIn, []ManagedSubscribeInput{in}) || !reflect.DeepEqual(ops[1].subscribeIn, []ManagedSubscribeInput{in2}) {
		t.Fatalf("subscribes = %#v / %#v", ops[0].subscribeIn, ops[1].subscribeIn)
	}
}

type tsSequenceAdapter struct {
	ops  []MCPEventOperations
	ctxs []MCPEventAdapterContext
}

func (a *tsSequenceAdapter) CreateAdapter(c MCPEventAdapterContext) (MCPEventOperations, error) {
	a.ctxs = append(a.ctxs, c)
	return a.ops[len(a.ctxs)-1], nil
}

// tsManagedClient connects a client with the events adapter over the legacy events server.
func tsManagedClient(t *testing.T) (ManagedMCPEvents, *tsOps, *eventsTransport) {
	t.Helper()
	ops := newTSOps()
	tr := newEventsTransport()
	client := connectEventsClient(t, tr, &MCPEventsConfig{Adapter: &fakeAdapter{ops: ops}})
	tr.mu.Lock()
	tr.requests = nil // the handshake is not part of the case
	tr.mu.Unlock()
	return client.ExperimentalManagedEvents(), ops, tr
}

func tsNoEventsRequests(t *testing.T, tr *eventsTransport) {
	t.Helper()
	tr.mu.Lock()
	defer tr.mu.Unlock()
	if len(tr.requests) != 0 {
		t.Fatalf("%d requests reached the MCP server: %v", len(tr.requests), tr.requests[0].Method)
	}
}

// TS: packages/mcp/src/tool/mcp-events-adapter.test.ts :: managed MCP events > discovers the catalog over MCP without calling the adapter
func TestTSMCPManagedEventsDiscoverCatalogOverMCP(t *testing.T) {
	managed, ops, tr := tsManagedClient(t)
	tr.listPages["catalog_1"] = map[string]interface{}{"events": []interface{}{eventDefMap()}, "nextCursor": "catalog_2"}
	res, err := managed.List(t.Context(), ListEventsOptions{Cursor: "catalog_1"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Events) != 1 || res.Events[0].Name != "comment.created" || res.NextCursor == nil || *res.NextCursor != "catalog_2" {
		t.Fatalf("result = %#v", res)
	}
	if tr.count("events/list") != 1 || len(tr.requests) != 1 || tr.last("events/list")["cursor"] != "catalog_1" {
		t.Fatalf("requests = %d, params = %v", len(tr.requests), tr.last("events/list"))
	}
	if len(ops.subscribeIn)+len(ops.getIDs)+len(ops.listIn)+len(ops.unsubIDs) != 0 {
		t.Fatal("the adapter was called")
	}
}

// TS: packages/mcp/src/tool/mcp-events-adapter.test.ts :: managed MCP events > delegates creation with %j without a store or upstream subscribe
func TestTSMCPManagedEventsDelegateCreation(t *testing.T) {
	for _, tc := range []struct {
		name string
		ttl  Nullable[int64]
	}{
		{`{"ttlMs":null}`, NullableNull[int64]()},
		{`{"ttlMs":60000}`, NullableOf[int64](60000)},
	} {
		// TS: packages/mcp/src/tool/mcp-events-adapter.test.ts :: managed MCP events > delegates creation with {"ttlMs":null} without a store or upstream subscribe
		// TS: packages/mcp/src/tool/mcp-events-adapter.test.ts :: managed MCP events > delegates creation with {"ttlMs":60000} without a store or upstream subscribe
		t.Run("delegates creation with "+tc.name+" without a store or upstream subscribe", func(t *testing.T) {
			managed, ops, tr := tsManagedClient(t)
			in := ManagedSubscribeInput{
				Name:           "comment.created",
				Arguments:      map[string]interface{}{"document_id": "doc_1"},
				Context:        map[string]interface{}{"bindingId": "binding_1"},
				IdempotencyKey: "intent_1",
				TTLMs:          tc.ttl,
			}
			ctx := context.WithValue(t.Context(), tsCtxKey{}, "caller")
			got, err := managed.Subscribe(ctx, in)
			if err != nil || got != ops.sub {
				t.Fatalf("Subscribe = %#v, %v", got, err)
			}
			if len(ops.subscribeIn) != 1 || !reflect.DeepEqual(ops.subscribeIn[0], in) {
				t.Fatalf("adapter input = %#v, want %#v", ops.subscribeIn, in)
			}
			if ops.ctxs[0].Value(tsCtxKey{}) != "caller" {
				t.Fatal("the caller's context (Go's per-call options) did not reach the adapter")
			}
			tsNoEventsRequests(t, tr)
		})
	}
}

// TS: packages/mcp/src/tool/mcp-events-adapter.test.ts :: managed MCP events > delegates lookup, pagination and stop, preserving cleanup state and options
func TestTSMCPManagedEventsDelegateLookupPaginationAndStop(t *testing.T) {
	managed, ops, tr := tsManagedClient(t)
	ctx := context.WithValue(t.Context(), tsCtxKey{}, "options")
	got, err := managed.GetSubscription(ctx, "managed_1")
	if err != nil || got != ops.sub || !reflect.DeepEqual(ops.getIDs, []string{"managed_1"}) {
		t.Fatalf("GetSubscription = %#v, %v (ids %v)", got, err, ops.getIDs)
	}
	listing := ListManagedSubscriptionsInput{Cursor: "page_1", Limit: 10, Status: ManagedSubscriptionPending}
	page, err := managed.ListSubscriptions(ctx, listing)
	if err != nil || page != ops.page || !reflect.DeepEqual(ops.listIn, []ListManagedSubscriptionsInput{listing}) {
		t.Fatalf("ListSubscriptions = %#v, %v (in %v)", page, err, ops.listIn)
	}
	if _, err := managed.ListSubscriptions(ctx, ListManagedSubscriptionsInput{}); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(ops.listIn[len(ops.listIn)-1], ListManagedSubscriptionsInput{}) {
		t.Fatalf("last list input = %#v, want the zero input", ops.listIn[len(ops.listIn)-1])
	}
	stopped, err := managed.Unsubscribe(ctx, "managed_1")
	if err != nil || stopped.ID != "managed_1" || stopped.Status != ManagedSubscriptionStopped || stopped.CleanupStatus != "pending" {
		t.Fatalf("Unsubscribe = %#v, %v", stopped, err)
	}
	if !reflect.DeepEqual(ops.unsubIDs, []string{"managed_1"}) {
		t.Fatalf("unsubscribe ids = %v", ops.unsubIDs)
	}
	for i, c := range ops.ctxs {
		if c.Value(tsCtxKey{}) != "options" {
			t.Fatalf("call %d lost the caller's context", i)
		}
	}
	tsNoEventsRequests(t, tr)
}

// TS: packages/mcp/src/tool/mcp-events-adapter.test.ts :: managed MCP events > preserves adapter errors and the idempotency key on a create retry
func TestTSMCPManagedEventsPreserveErrorsAndIdempotencyKey(t *testing.T) {
	managed, ops, tr := tsManagedClient(t)
	consent := errors.New("Consent required")
	ops.errOn["subscribe"] = consent
	in := ManagedSubscribeInput{Name: "comment.created", Arguments: map[string]interface{}{}, TTLMs: NullableNull[int64](), IdempotencyKey: "intent_1"}
	if _, err := managed.Subscribe(t.Context(), in); err != consent {
		t.Fatalf("err = %v, want the adapter's own error", err)
	}
	got, err := managed.Subscribe(t.Context(), in)
	if err != nil || got != ops.sub {
		t.Fatalf("retry = %#v, %v", got, err)
	}
	if !reflect.DeepEqual(ops.subscribeIn, []ManagedSubscribeInput{in, in}) {
		t.Fatalf("inputs = %#v", ops.subscribeIn)
	}
	tsNoEventsRequests(t, tr)
}

// TS: packages/mcp/src/tool/mcp-events-adapter.test.ts :: managed MCP events > preserves errors from %s without falling back to MCP
func TestTSMCPManagedEventsPreserveOperationErrors(t *testing.T) {
	for _, op := range []string{"getSubscription", "listSubscriptions", "unsubscribe"} {
		// TS: packages/mcp/src/tool/mcp-events-adapter.test.ts :: managed MCP events > preserves errors from getSubscription without falling back to MCP
		// TS: packages/mcp/src/tool/mcp-events-adapter.test.ts :: managed MCP events > preserves errors from listSubscriptions without falling back to MCP
		// TS: packages/mcp/src/tool/mcp-events-adapter.test.ts :: managed MCP events > preserves errors from unsubscribe without falling back to MCP
		t.Run("preserves errors from "+op+" without falling back to MCP", func(t *testing.T) {
			managed, ops, tr := tsManagedClient(t)
			failure := errors.New("Temporarily unavailable")
			ops.errOn[op] = failure
			var err error
			switch op {
			case "getSubscription":
				_, err = managed.GetSubscription(t.Context(), "managed_1")
			case "listSubscriptions":
				_, err = managed.ListSubscriptions(t.Context(), ListManagedSubscriptionsInput{})
			default:
				_, err = managed.Unsubscribe(t.Context(), "managed_1")
			}
			if err != failure || !strings.Contains(err.Error(), "Temporarily unavailable") {
				t.Fatalf("err = %v, want the adapter's own error", err)
			}
			tsNoEventsRequests(t, tr)
		})
	}
}

// TS: packages/mcp/src/tool/mcp-events-adapter.test.ts :: managed MCP events > does not expose refresh or unsubscribe watches when the client closes
func TestTSMCPManagedEventsClientCloseDoesNotUnsubscribe(t *testing.T) {
	ops := newTSOps()
	tr := newEventsTransport()
	client := NewMCPClient(tr, MCPClientConfig{ExperimentalEvents: &MCPEventsConfig{Adapter: &fakeAdapter{ops: ops}}})
	if err := client.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	// The managed surface has no refresh operation: ManagedMCPEvents is the
	// four adapter operations plus List, so there is nothing to call.
	if err := client.Close(); err != nil {
		t.Fatal(err)
	}
	if len(ops.unsubIDs) != 0 {
		t.Fatalf("Close unsubscribed %v", ops.unsubIDs)
	}
}

// A typed nil (*tsOps)(nil) inside the MCPEventOperations interface is not a
// usable operations value; it must be rejected like nil, before the transport
// starts, instead of panicking on the first call (Go-only hazard: TS has no
// typed nil).
func TestTSMCPEventsAdapterTypedNilOperationsAreRejected(t *testing.T) {
	var typedNil *tsOps
	adapter := &fakeAdapter{ops: typedNil}
	tr := &countingConnectTransport{eventsTransport: newEventsTransport()}
	client := NewMCPClient(tr, MCPClientConfig{ExperimentalEvents: &MCPEventsConfig{Adapter: adapter}})
	err := client.Connect(t.Context())
	var mErr *MCPClientError
	if !errors.As(err, &mErr) || !strings.Contains(err.Error(), "must return an object implementing") || tr.connects != 0 {
		t.Fatalf("err = %v, connects = %d; want the operations error before the transport starts", err, tr.connects)
	}
}
