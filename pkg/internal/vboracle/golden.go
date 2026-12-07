package vboracle

import (
	"bufio"
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"sort"
)

// WriteGolden runs every call over n plain generated values (no sharing, seed
// fixed) and writes one line per (entry, value): the encoded output and the
// error text. Two trees that agree write identical files.
func WriteGolden(path string, n int, calls map[string]func(v any) (any, error)) error {
	return WriteGoldenMode(path, n, false, calls)
}

// WriteGoldenMode is WriteGolden with sharing on or off.
func WriteGoldenMode(path string, n int, share bool, calls map[string]func(v any) (any, error)) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	w := bufio.NewWriter(f)
	defer func() { _ = w.Flush() }()
	names := make([]string, 0, len(calls))
	for k := range calls {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, name := range names {
		rng := rand.New(rand.NewSource(99))
		for i := 0; i < n; i++ {
			g := &Generator{R: rng, Share: share, Nodes: 3 + rng.Intn(120)}
			v := g.Value()
			out, cerr := calls[name](v)
			var text string
			switch o := out.(type) {
			case []byte:
				text = string(o)
			case string:
				text = o
			default:
				if b, merr := json.Marshal(out); merr == nil {
					text = string(b)
				} else {
					text = fmt.Sprintf("unmarshalable %T", out)
				}
			}
			_, _ = fmt.Fprintf(w, "%s\t%d\t%q\t%v\n", name, i, text, cerr)
		}
	}
	return nil
}
