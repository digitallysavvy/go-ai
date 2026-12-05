package schema

import (
	"reflect"
	"strings"
	"testing"
)

type r111coreNode struct {
	V    int           `json:"v" validate:"gte=0"`
	Next *r111coreNode `json:"next,omitempty"`
}

// A linked list longer than cycleguard.MaxDepth is finite: it validates as it
// did at v0.5.2. Only a value that contains itself is "a reference to itself".
func TestR111coreStructValidateLongChainIsNotACycle(t *testing.T) {
	v := NewStructSchema(reflect.TypeOf(r111coreNode{}))
	var head *r111coreNode
	for i := 0; i < 30000; i++ {
		head = &r111coreNode{V: i, Next: head}
	}
	if err := v.Validate(head); err != nil {
		t.Fatalf("chain of 30000 nodes: %v", err)
	}
	head.V = -1
	if err := v.Validate(head); err == nil || strings.Contains(err.Error(), "reference to itself") {
		t.Fatalf("a failing tag on a long chain must report the tag: %v", err)
	}
	loop := &r111coreNode{V: 1}
	loop.Next = &r111coreNode{V: 2, Next: loop}
	if err := v.Validate(loop); err == nil || !strings.Contains(err.Error(), "reference to itself") {
		t.Fatalf("a cycle: %v", err)
	}
}
