package telemetry

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// Telemetry redaction reads every error through the bounded walk
// (pkg/internal/errwalk): an error from caller code whose Unwrap chain is
// cyclic must neither hang nor crash it, a credential anywhere within the
// bound is still redacted, and a walk cut short fails closed (the whole error
// is replaced by the placeholder text).

type ewSelf struct{ msg string }

func (e *ewSelf) Error() string { return e.msg }
func (e *ewSelf) Unwrap() error { return e }

type ewNode struct {
	msg  string
	next error
}

func (e *ewNode) Error() string { return e.msg }
func (e *ewNode) Unwrap() error { return e.next }

type ewJoin struct {
	msg      string
	children []error
}

func (e *ewJoin) Error() string   { return e.msg }
func (e *ewJoin) Unwrap() []error { return e.children }

func ewRedact(t *testing.T, err error) error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- redactCredentials(TelemetryErrorEvent{Error: err}).Error }()
	select {
	case got := <-done:
		return got
	case <-time.After(3 * time.Second):
		t.Fatal("redaction did not return")
		return nil
	}
}

func ewWrap(err error, times int) error {
	for i := 0; i < times; i++ {
		err = fmt.Errorf("level %d: %w", i, err)
	}
	return err
}

func TestErrorWalkRedactCyclicErrorsFailClosed(t *testing.T) {
	shapes := map[string]func() error{
		"self cycle": func() error { return &ewSelf{msg: "boom https://x.example/a.png?sig=SECRETVALUE"} },
		"two-node cycle": func() error {
			a := &ewNode{msg: "a https://x.example/a.png?sig=SECRETVALUE"}
			a.next = &ewNode{msg: "b", next: a}
			return a
		},
		"joined tree with a cycle": func() error {
			j := &ewJoin{msg: "joined https://x.example/a.png?sig=SECRETVALUE"}
			j.children = []error{j, errors.New("leaf")}
			return j
		},
		"wide joined cycle": func() error {
			j := &ewJoin{msg: "wide https://x.example/a.png?sig=SECRETVALUE"}
			for i := 0; i < 8; i++ {
				j.children = append(j.children, j)
			}
			return j
		},
	}
	for name, mk := range shapes {
		t.Run(name, func(t *testing.T) {
			got := ewRedact(t, mk())
			if got == nil || got.Error() != filteredErrorText {
				t.Errorf("redacted error = %v, want the placeholder %q", got, filteredErrorText)
			}
			if got != nil && strings.Contains(got.Error(), "SECRETVALUE") {
				t.Error("the credential was emitted")
			}
		})
	}
}

// A download error found before the cycle is still redacted as a download error.
func TestErrorWalkRedactDownloadBeforeCycle(t *testing.T) {
	download := &providererrors.DownloadError{URL: "https://x.example/a.png?sig=SECRETVALUE", StatusCode: 403, StatusText: "Forbidden"}
	j := &ewJoin{msg: "joined"}
	j.children = []error{download, j}
	got := ewRedact(t, j)
	var d *providererrors.DownloadError
	if !errors.As(got, &d) || d.URL != "[redacted]" || got.Error() != "Failed to download a file." {
		t.Errorf("got %v", got)
	}
}

// Within the bound (sixty levels) a download error is found and redacted
// exactly as before; past the bound the walk is cut short and fails closed.
func TestErrorWalkRedactBoundedDepth(t *testing.T) {
	download := &providererrors.DownloadError{URL: "https://x.example/a.png?sig=SECRETVALUE", StatusCode: 403, StatusText: "Forbidden"}
	for _, tc := range []struct {
		name  string
		depth int
		want  string
	}{
		{"wrapped once", 1, "Failed to download a file."},
		{"wrapped 10 deep", 10, "Failed to download a file."},
		{"wrapped 60 deep", 60, "Failed to download a file."},
		{"wrapped 200 deep, past the bound", 200, filteredErrorText},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := ewRedact(t, ewWrap(download, tc.depth))
			if got == nil || got.Error() != tc.want {
				t.Errorf("redacted error = %v, want %q", got, tc.want)
			}
			if got != nil && strings.Contains(got.Error(), "SECRETVALUE") {
				t.Error("the credential was emitted")
			}
		})
	}
}

// Differential on ordinary input: errors without a download error or a
// provider error with headers are left as they are; a provider error header is
// redacted at any depth within the bound.
func TestErrorWalkRedactOrdinaryErrorsUnchanged(t *testing.T) {
	plain := ewWrap(errors.New("plain failure"), 5)
	if got := ewRedact(t, plain); got != plain {
		t.Errorf("ordinary error changed: %v", got)
	}
	joined := errors.Join(errors.New("a"), fmt.Errorf("b: %w", errors.New("c")))
	if got := ewRedact(t, joined); got != joined {
		t.Errorf("joined error changed: %v", got)
	}
	pe := &providererrors.ProviderError{Message: "failed", StatusCode: 401, ResponseHeaders: map[string]string{"Authorization": "Bearer FAKE-header-value"}}
	for _, depth := range []int{0, 1, 5, 40} {
		got := ewRedact(t, ewWrap(pe, depth))
		var cp *providererrors.ProviderError
		if !errors.As(got, &cp) {
			t.Fatalf("depth %d: not a provider error: %v", depth, got)
		}
		if strings.Contains(fmt.Sprint(cp.ResponseHeaders), "FAKE-header-value") {
			t.Errorf("depth %d: the header value was kept: %v", depth, cp.ResponseHeaders)
		}
	}
}

func TestErrorWalkInferenceErrorTypeCyclic(t *testing.T) {
	a := &ewNode{msg: "a"}
	a.next = &ewNode{msg: "b", next: a}
	j := &ewJoin{msg: "joined"}
	j.children = []error{j}
	for name, err := range map[string]error{"self": &ewSelf{msg: "x"}, "two-node": a, "joined": j} {
		done := make(chan string, 1)
		go func() { done <- inferenceErrorType(err) }()
		select {
		case got := <-done:
			if got != "Error" {
				t.Errorf("%s: error.type = %q", name, got)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("%s: inferenceErrorType did not return", name)
		}
	}
	if got := inferenceErrorType(fmt.Errorf("w: %w", &providererrors.ProviderError{Message: "m"})); got != "AI_APICallError" {
		t.Errorf("error.type = %q", got)
	}
}
