package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

const codexVideoWebhookURL = "https://example.com/webhook"

func codexVideoWebhookPayload() *provider.VideoOperationWebhook {
	return &provider.VideoOperationWebhook{Headers: map[string]string{}, Body: json.RawMessage("{}")}
}

func TestTSPortCodexMediaVideoWebhookFlow(t *testing.T) {
	for _, tc := range []struct {
		name, operation string
		poll            *VideoPollOptions
	}{
		// TS: packages/ai/src/generate-video/generate-video.test.ts :: experimental_generateVideo > doStart/doStatus flow > should use webhook flow when webhook is provided
		{"Webhook", "op-webhook", nil},
		// TS: packages/ai/src/generate-video/generate-video.test.ts :: experimental_generateVideo > doStart/doStatus flow > should use webhook over poll when both are provided
		{"WebhookAndPoll", "op-both", &VideoPollOptions{IntervalMs: intPtrT(10)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				model := codexVideoAsync(tc.operation)
				start := model.startFn
				var url string
				var notification <-chan time.Time
				delivered := make(chan struct{})
				calls := 0
				model.startFn = func(ctx context.Context, opts *provider.VideoModelV3StartOptions) (*provider.VideoModelV3OperationStartResult, error) {
					url = opts.WebhookURL
					notification = time.After(10 * time.Millisecond)
					return start(ctx, opts)
				}
				model.statusFn = func(_ context.Context, opts *provider.VideoModelV3StatusOptions) (*provider.VideoModelV3OperationStatusResult, error) {
					calls++
					select {
					case <-delivered:
					default:
						return nil, errors.New("status called before webhook delivery")
					}
					if string(opts.Operation) != fmt.Sprintf("%q", tc.operation) {
						return nil, fmt.Errorf("wrong operation: %s", opts.Operation)
					}
					return codexVideoCompleted(), nil
				}
				result, err := codexGenerateVideo(t, GenerateVideoOptions{
					Model: model, Poll: tc.poll,
					Webhook: func(context.Context) (string, provider.VideoWebhookReceived, error) {
						return codexVideoWebhookURL, func(ctx context.Context) (*provider.VideoOperationWebhook, error) {
							select {
							case <-notification:
								close(delivered)
								return codexVideoWebhookPayload(), nil
							case <-ctx.Done():
								return nil, ctx.Err()
							}
						}, nil
					},
				})
				if err != nil || url != codexVideoWebhookURL || calls != 1 || len(result.Videos) != 1 {
					t.Fatalf("result = %#v, webhook URL = %q, status calls = %d, error = %v", result, url, calls, err)
				}
			})
		})
	}
}

// TS: packages/ai/src/generate-video/generate-video.test.ts :: experimental_generateVideo > doStart/doStatus flow > webhook receiver rejection > should observe rejection $timing while preserving start precedence (startFails: $startFails)
func TestTSPortCodexMediaVideoWebhookStartPrecedence(t *testing.T) {
	for _, atHandoff := range []bool{false, true} {
		for _, startFails := range []bool{false, true} {
			t.Run(fmt.Sprintf("handoff=%t/startFails=%t", atHandoff, startFails), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					rejected := make(chan error, 1)
					entered, release := make(chan struct{}), make(chan struct{})
					webhookError, startError := errors.New("webhook delivery failed"), errors.New("start failed")
					model := codexVideoAsync("op-webhook")
					start := model.startFn
					model.startFn = func(ctx context.Context, opts *provider.VideoModelV3StartOptions) (*provider.VideoModelV3OperationStartResult, error) {
						close(entered)
						select {
						case <-release:
						case <-ctx.Done():
							return nil, ctx.Err()
						}
						if startFails {
							return nil, startError
						}
						return start(ctx, opts)
					}
					var statusCalls atomic.Int32
					model.statusFn = func(context.Context, *provider.VideoModelV3StatusOptions) (*provider.VideoModelV3OperationStatusResult, error) {
						statusCalls.Add(1)
						return nil, errors.New("doStatus should not be called")
					}
					outcome := make(chan error, 1)
					opts := GenerateVideoOptions{
						Model: model, Prompt: VideoPrompt{Text: codexStartVideoPrompt}, MaxRetries: new(int),
						Webhook: func(context.Context) (string, provider.VideoWebhookReceived, error) {
							if atHandoff {
								rejected <- webhookError
							}
							return codexVideoWebhookURL, func(ctx context.Context) (*provider.VideoOperationWebhook, error) {
								select {
								case err := <-rejected:
									return nil, err
								case <-ctx.Done():
									return nil, ctx.Err()
								}
							}, nil
						},
					}
					ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
					defer cancel()
					go func() {
						_, err := GenerateVideo(ctx, opts)
						outcome <- err
					}()
					select {
					case <-entered:
					case <-ctx.Done():
						t.Fatal("start was not called")
					}
					if !atHandoff {
						rejected <- webhookError
					}
					synctest.Wait()
					select {
					case err := <-outcome:
						t.Fatalf("settled before start completed: %v", err)
					default:
					}
					close(release)
					want := webhookError
					if startFails {
						want = startError
					}
					select {
					case err := <-outcome:
						if err != want || statusCalls.Load() != 0 {
							t.Fatalf("error = %v, want %v, status calls = %d", err, want, statusCalls.Load())
						}
					case <-ctx.Done():
						t.Fatal("video generation did not settle")
					}
				})
			})
		}
	}
}

// TS: packages/ai/src/generate-video/generate-video.test.ts :: experimental_generateVideo > doStart/doStatus flow > should use a custom delay for the webhook timeout
func TestTSPortCodexMediaVideoWebhookCustomDelay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		observed := make(chan time.Duration, 1)
		cancellable := make(chan bool, 1)
		delay := func(ctx context.Context, d time.Duration) error {
			cancellable <- ctx.Done() != nil
			observed <- d
			<-ctx.Done()
			return ctx.Err()
		}
		_, err := codexGenerateVideo(t, GenerateVideoOptions{
			Model: codexVideoAsync("op-custom-delay"), Poll: &VideoPollOptions{Delay: delay},
			Webhook: func(context.Context) (string, provider.VideoWebhookReceived, error) {
				return codexVideoWebhookURL, func(context.Context) (*provider.VideoOperationWebhook, error) {
					return codexVideoWebhookPayload(), nil
				}, nil
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		select {
		case d := <-observed:
			if d != 600000*time.Millisecond || !<-cancellable {
				t.Fatalf("delay = %v, want 600000ms and a cancellable context", d)
			}
		default:
			t.Fatal("custom delay was not called")
		}
	})
}

func TestTSPortCodexMediaVideoWebhookFailure(t *testing.T) {
	for _, tc := range []struct {
		name, operation string
		cancelled       bool
	}{
		// TS: packages/ai/src/generate-video/generate-video.test.ts :: experimental_generateVideo > doStart/doStatus flow > should timeout when webhook notification is not received
		{"Timeout", "op-webhook-timeout", false},
		// TS: packages/ai/src/generate-video/generate-video.test.ts :: experimental_generateVideo > doStart/doStatus flow > should abort while waiting for webhook notification
		{"Abort", "op-webhook-abort", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				model := codexVideoAsync(tc.operation)
				model.statusFn = func(context.Context, *provider.VideoModelV3StatusOptions) (*provider.VideoModelV3OperationStatusResult, error) {
					return nil, errors.New("doStatus should not be called")
				}
				ctx, cancel := context.WithTimeout(t.Context(), time.Second)
				defer cancel()
				var poll *VideoPollOptions
				if tc.cancelled {
					cancel()
				} else {
					poll = &VideoPollOptions{TimeoutMs: intPtrT(20)}
				}
				_, err := GenerateVideo(ctx, GenerateVideoOptions{
					Model: model, Prompt: VideoPrompt{Text: codexStartVideoPrompt}, Poll: poll,
					Webhook: func(context.Context) (string, provider.VideoWebhookReceived, error) {
						return codexVideoWebhookURL, func(ctx context.Context) (*provider.VideoOperationWebhook, error) {
							<-ctx.Done()
							return nil, ctx.Err()
						}, nil
					},
				})
				if tc.cancelled {
					if !errors.Is(err, context.Canceled) {
						t.Fatalf("error = %v, want caller cancellation", err)
					}
				} else if err == nil || err.Error() != "Video generation timed out after 20ms." {
					t.Fatalf("error = %v, want 20ms webhook timeout", err)
				}
			})
		})
	}
}

// TS: packages/ai/src/generate-video/generate-video.test.ts :: experimental_generateVideo > doStart/doStatus flow > should fall back to polling when model has no handleWebhookOption
func TestTSPortCodexMediaVideoWebhookFallback(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		delegate := codexVideoAsync("op-fallback")
		statusCalls, factoryCalled := 0, false
		delegate.statusFn = func(context.Context, *provider.VideoModelV3StatusOptions) (*provider.VideoModelV3OperationStatusResult, error) {
			statusCalls++
			return codexVideoCompleted(), nil
		}
		result, err := codexGenerateVideo(t, GenerateVideoOptions{
			Model: codexPollingVideoModel{delegate}, Poll: &VideoPollOptions{IntervalMs: intPtrT(10)},
			Webhook: func(context.Context) (string, provider.VideoWebhookReceived, error) {
				factoryCalled = true
				return codexVideoWebhookURL, nil, errors.New("webhook factory should not be called")
			},
		})
		wantWarning := types.Warning{Type: "unsupported", Feature: "webhook", Details: "This model does not support webhooks. Falling back to polling."}
		if err != nil || factoryCalled || statusCalls < 1 || len(result.Videos) != 1 || !slices.Contains(result.Warnings, wantWarning) {
			t.Fatalf("result = %#v, factory called = %v, status calls = %d, error = %v", result, factoryCalled, statusCalls, err)
		}
	})
}
