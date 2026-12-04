// Package wsguard keeps a caller's panicking audio or text source from ending
// the process: the WebSocket provider streams call the source's Next on their
// own pump goroutines, where nothing above can recover a panic. A panic
// becomes the error Next returns, which fails the stream like any source
// error (round 116, lifecycle sweep).
package wsguard

import (
	"context"
	"errors"
	"sync"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// audio and text forward Cancel to the caller's source once: a stream may
// cancel on its error path and again on its way out.
type audio struct {
	provider.AudioStream
	once *sync.Once
}

// Next calls the source, turning a panic into an error.
func (a audio) Next(ctx context.Context) (b []byte, err error) {
	defer func() {
		if r := recover(); r != nil {
			b, err = nil, errors.New("audio source panicked: "+cycleguard.PanicText(r))
		}
	}()
	return a.AudioStream.Next(ctx)
}

// Cancel calls the source's Cancel (the first call only), dropping a panic.
func (a audio) Cancel(reason error) {
	a.once.Do(func() {
		defer func() { _ = recover() }()
		a.AudioStream.Cancel(reason)
	})
}

// Audio wraps src (nil stays nil).
func Audio(src provider.AudioStream) provider.AudioStream {
	if src == nil {
		return nil
	}
	return audio{src, new(sync.Once)}
}

type text struct {
	provider.SpeechTextStream
	once *sync.Once
}

// Next calls the source, turning a panic into an error.
func (a text) Next(ctx context.Context) (p *provider.SpeechStreamTextPart, err error) {
	defer func() {
		if r := recover(); r != nil {
			p, err = nil, errors.New("text source panicked: "+cycleguard.PanicText(r))
		}
	}()
	return a.SpeechTextStream.Next(ctx)
}

// Cancel calls the source's Cancel (the first call only), dropping a panic.
func (a text) Cancel(reason error) {
	a.once.Do(func() {
		defer func() { _ = recover() }()
		a.SpeechTextStream.Cancel(reason)
	})
}

// Text wraps src (nil stays nil).
func Text(src provider.SpeechTextStream) provider.SpeechTextStream {
	if src == nil {
		return nil
	}
	return text{src, new(sync.Once)}
}

// CancelAudio cancels src when there is one (a stream may run with no audio
// source); safe to call more than once.
func CancelAudio(src provider.AudioStream) {
	if src != nil {
		src.Cancel(nil)
	}
}

// CancelText is CancelAudio for a text source.
func CancelText(src provider.SpeechTextStream) {
	if src != nil {
		src.Cancel(nil)
	}
}
