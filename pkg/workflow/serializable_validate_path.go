package workflow

import (
	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
)

// ajvPath is an instance path ("data/items/0") as a chain of segments linked
// to their parent. The walk makes a child per data edge and an ajvIssue per
// violation without formatting any text: a path of d segments costs one node,
// not d bytes, so data nested n levels deep that fails at every level builds
// O(n) nodes and issues instead of O(n^2) bytes of path text. Text is built
// (String) only for the issues the output keeps (ajvBoundIssues).
//
// The root node (no parent) holds the whole root text ("data"); every other
// node holds one segment without its leading "/". A path is never changed
// after it is built.
type ajvPath struct {
	parent *ajvPath
	seg    string
	n      int // length of the whole text
}

// ajvRootPath is the path whose text is root.
func ajvRootPath(root string) *ajvPath { return &ajvPath{seg: root, n: len(root)} }

// child is the path p + "/" + seg.
func (p *ajvPath) child(seg string) *ajvPath {
	return &ajvPath{parent: p, seg: seg, n: p.n + 1 + len(seg)}
}

// len is the length of the text String returns (0 for a nil path).
func (p *ajvPath) len() int {
	if p == nil {
		return 0
	}
	return p.n
}

// String builds the text of the path.
func (p *ajvPath) String() string {
	if p == nil {
		return ""
	}
	buf := make([]byte, p.n)
	i := p.n
	for q := p; q != nil; q = q.parent {
		if q.parent == nil {
			copy(buf, q.seg)
			break
		}
		i -= len(q.seg)
		copy(buf[i:], q.seg)
		i--
		buf[i] = '/'
	}
	return string(buf)
}

// tail returns the last k bytes of the text (all of it when it is shorter).
func (p *ajvPath) tail(k int) string {
	if p.len() <= k {
		return p.String()
	}
	buf := make([]byte, k)
	i := k
	for q := p; q != nil && i > 0; q = q.parent {
		if q.parent == nil {
			s := q.seg
			if len(s) > i {
				s = s[len(s)-i:]
			}
			i -= len(s)
			copy(buf[i:], s)
			break
		}
		if len(q.seg) >= i {
			copy(buf, q.seg[len(q.seg)-i:])
			i = 0
			break
		}
		i -= len(q.seg)
		copy(buf[i:], q.seg)
		i--
		buf[i] = '/'
	}
	return string(buf[i:])
}

// ajvPathEqual reports whether a and b are built from equal nodes (the same
// root text and the same segments). Paths of one container's children share
// their parent node, so the walk up ends at the first shared node. Equal
// text built from different structure (a root text holding a "/") compares
// unequal, which the memo treats as a miss.
func ajvPathEqual(a, b *ajvPath) bool {
	for a != b {
		if a == nil || b == nil || a.n != b.n || a.seg != b.seg || (a.parent == nil) != (b.parent == nil) {
			return false
		}
		a, b = a.parent, b.parent
	}
	return true
}

// ajvIssue is one violation: the text of its path followed by msg. The text
// is not built until String.
type ajvIssue struct {
	path *ajvPath
	msg  string
}

// ajvf is the issue whose text is fmt.Sprintf(format, path, args...): format
// must begin with "%s", which stands for the path and is left out of msg.
func ajvf(path *ajvPath, format string, args ...interface{}) ajvIssue {
	all := make([]interface{}, 0, len(args)+1)
	all = append(all, "")
	all = append(all, args...)
	return ajvIssue{path, cycleguard.Sprintf(format, all...)}
}

// len is the length of the text String returns.
func (i ajvIssue) len() int { return i.path.len() + len(i.msg) }

// String builds the text of the issue.
func (i ajvIssue) String() string { return i.path.String() + i.msg }

// ajvEmptyPath is the path of the evaluated-items and evaluated-properties
// walks, whose issues are only counted ("" in the text of an issue nobody
// reads). It is never changed.
var ajvEmptyPath = ajvRootPath("")
