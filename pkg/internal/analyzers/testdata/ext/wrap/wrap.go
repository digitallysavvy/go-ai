// Package wrap is a stand-in for a third-party type that holds an interface
// value (like *x/net/websocket.Conn holding a net.Conn).
package wrap

import "io"

type Conn struct{ rwc io.ReadWriteCloser }

func New(rwc io.ReadWriteCloser) *Conn { return &Conn{rwc: rwc} }

func (c *Conn) Close() error { return c.rwc.Close() }

func (c *Conn) ID() int { return 1 }
