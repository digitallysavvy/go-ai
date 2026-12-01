// Package testseam holds test-only hooks that the repository's cross-package
// test harnesses need and that a provider package's own unexported test
// fields cannot serve (pkg/providers tests are another package). It is
// internal, so no caller outside this module can set a hook; every hook is nil
// in production and read with one atomic load.
package testseam

import (
	"net"
	"sync/atomic"
)

var vertexLiveOrigin atomic.Pointer[func(baseURL string) string]

// SetVertexLiveOrigin makes the Google Vertex Live transcription WebSocket
// dial the origin f returns for the provider's Config.BaseURL instead of
// wss://{location}-aiplatform.googleapis.com (f returns "" to keep the real
// origin). It returns a function that restores the previous hook. Tests only:
// the WebSocket conformance matrix uses it to point the Vertex cells at a
// local server.
func SetVertexLiveOrigin(f func(baseURL string) string) (restore func()) {
	var p *func(string) string
	if f != nil {
		p = &f
	}
	prev := vertexLiveOrigin.Swap(p)
	return func() { vertexLiveOrigin.Store(prev) }
}

// VertexLiveOrigin is the origin the hook returns for baseURL, or "" when no
// hook is set.
func VertexLiveOrigin(baseURL string) string {
	if f := vertexLiveOrigin.Load(); f != nil {
		return (*f)(baseURL)
	}
	return ""
}

var dialConnHook atomic.Pointer[func(net.Conn) net.Conn]

// SetDialConnHook makes every later pkg/providerutils/websocket Dial wrap its
// connection with hook (nil clears it) and returns the function that restores
// the previous hook. It lets a provider test watch the socket Write calls of a
// stream it cannot reach the connection of. Tests only.
func SetDialConnHook(hook func(net.Conn) net.Conn) (restore func()) {
	var next *func(net.Conn) net.Conn
	if hook != nil {
		next = &hook
	}
	prev := dialConnHook.Swap(next)
	return func() { dialConnHook.Store(prev) }
}

// DialConnHook is the hook set by SetDialConnHook, or nil.
func DialConnHook() func(net.Conn) net.Conn {
	if f := dialConnHook.Load(); f != nil {
		return *f
	}
	return nil
}
