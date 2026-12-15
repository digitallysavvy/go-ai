// Package api is the exported surface: what a caller passes in.
package api

import (
	"io"
	"net/http"
)

type Options struct {
	Hook      func()
	OnChunk   func(string)
	Closer    io.Closer
	Writer    io.Writer
	Name      fmtStringer
	Transport http.RoundTripper
	RWC       io.ReadWriteCloser
}

type fmtStringer interface{ String() string }

// Config holds a func the SDK may also set itself.
type Config struct {
	Transport func() string
}
