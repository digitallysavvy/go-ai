package guardlaunch

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// Promoted standard methods panic if called. Only the clean-launch method is
// implemented by the capable fixture.
type ordinarySession struct{ providerutils.SandboxSession }

type capableSession struct {
	ordinarySession
	run func(context.Context, string) (providerutils.SandboxRunResult, error)
}

func (s *capableSession) RunGuardCommand(ctx context.Context, command string) (providerutils.SandboxRunResult, error) {
	return s.run(ctx, command)
}

func TestRunDispatchMatrix(t *testing.T) {
	const command = "prepared text with 'quotes'\nand a newline"
	result := providerutils.SandboxRunResult{ExitCode: 17, Stdout: "out", Stderr: "err"}
	transportErr := errors.New("transport stopped")
	wrappedErr := fmt.Errorf("adapter: %w", transportErr)
	for _, ctxCase := range []string{"live", "canceled", "expired"} {
		for _, adapterCase := range []string{"nil", "ordinary", "typed nil", "supported", "adapter unsupported", "error", "late success", "late error", "panic", "goexit"} {
			t.Run(ctxCase+"/"+adapterCase, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				switch ctxCase {
				case "canceled":
					cancel()
				case "expired":
					var stop context.CancelFunc
					ctx, stop = context.WithDeadline(ctx, time.Now().Add(-time.Second))
					defer stop()
				}
				var session providerutils.SandboxSession
				var calls int
				wantResult := providerutils.SandboxRunResult{}
				wantErr := error(ErrUnsupported)
				wantCalls := 0
				var wantFault guard.Kind
				switch adapterCase {
				case "nil":
				case "ordinary":
					session = ordinarySession{}
				case "typed nil":
					session = (*capableSession)(nil)
				default:
					wantCalls = 1
					wantResult, wantErr = result, nil
					switch adapterCase {
					case "adapter unsupported":
						wantResult, wantErr = providerutils.SandboxRunResult{}, ErrUnsupported
					case "error", "late error":
						wantErr = transportErr
					case "late success":
						wantErr = context.Canceled
					case "panic":
						wantResult, wantFault = providerutils.SandboxRunResult{}, guard.Panic
					case "goexit":
						wantResult, wantFault = providerutils.SandboxRunResult{}, guard.Goexit
					}
					session = &capableSession{run: func(actual context.Context, text string) (providerutils.SandboxRunResult, error) {
						calls++
						if actual != ctx || text != command {
							t.Error("adapter received a different context or command")
						}
						switch adapterCase {
						case "adapter unsupported":
							return providerutils.SandboxRunResult{}, ErrUnsupported
						case "error":
							return result, wrappedErr
						case "late success":
							cancel()
						case "late error":
							cancel()
							return result, wrappedErr
						case "panic":
							panic("adapter fault")
						case "goexit":
							runtime.Goexit()
						}
						return result, nil
					}}
				}
				if ctxCase != "live" {
					wantResult, wantErr, wantCalls = providerutils.SandboxRunResult{}, ctx.Err(), 0
					wantFault = 0
				}
				got, err := Run(ctx, session, command)
				if got != wantResult || calls != wantCalls {
					t.Errorf("result = %+v, calls = %d, want %+v, %d", got, calls, wantResult, wantCalls)
				}
				if wantFault != 0 {
					var fault *guard.Fault
					if !errors.As(err, &fault) || fault.Kind != wantFault {
						t.Errorf("error = %v, want fault kind %v", err, wantFault)
					}
				} else if !errors.Is(err, wantErr) {
					t.Errorf("error = %v, want %v", err, wantErr)
				}
			})
		}
	}
}
