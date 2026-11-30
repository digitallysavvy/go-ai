package providers_test

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"
)

func TestWSProbe(t *testing.T) {
	if os.Getenv("WSPROBE") == "" {
		t.Skip()
	}
	for _, e := range confWSEntries {
		for _, mode := range []confWSMode{wsOK, wsNoHandshake, wsCloseEarly} {
			srv, _ := confStartWS(mode, confWSFamily{})
			ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
			m, err := confWSModel(e, srv.URL(), nil)
			if err != nil {
				fmt.Printf("%-14s %-18s %-12s MODEL ERR %v\n", e.Name, e.Kind, mode, err)
				cancel()
				srv.Close()
				continue
			}
			in := confWSInput{Audio: "quiet"}
			c := confWSInvoke(ctx, e, m, in)
			line := fmt.Sprintf("%-14s %-18s %-12s call=%v acc=%d up=%d http=%v", e.Name, e.Kind, mode, time.Since(c.started).Round(time.Millisecond), srv.accepted.Load(), srv.upgraded.Load(), srv.httpURIs)
			if c.err != nil {
				line += " callErr=" + trim(c.err.Error())
			} else {
				st := time.Now()
				p, err := c.stream.next()
				line += fmt.Sprintf(" next(%v)=%T err=%v", time.Since(st).Round(time.Millisecond), p, trimE(err))
				_ = c.stream.close()
			}
			fmt.Println(line)
			cancel()
			srv.Close()
		}
	}
}

func trim(s string) string {
	if len(s) > 110 {
		return s[:110]
	}
	return s
}
func trimE(e error) string {
	if e == nil {
		return "nil"
	}
	return trim(e.Error())
}
