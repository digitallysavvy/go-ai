package libfx

import (
	"context"
	"github.com/digitallysavvy/go-ai/pkg/harness/internal/testwait"
	"runtime"
	"sync"
	"testing"
	"time"
)

// Round 118 harness: refresh joiners x how the owner's RefreshLock ends
// (Goexit, returns nil without refreshing, an error) x number of joiners. A
// joined request never gets (nil, nil) and never waits for good.
func TestR118harnessRefreshJoinersAfterOwnerEnds(t *testing.T) {
	for _, how := range []string{"goexit", "nil-without-refresh", "error"} {
		for _, joiners := range []int{1, 3} {
			t.Run(how, func(t *testing.T) {
				n := &authNetwork{rotated: jwt(map[string]any{"https://api.openai.com/auth": map[string]any{"chatgpt_account_id": "account"}})}
				store := &hostStore{creds: Credentials{AccessToken: "old", RefreshToken: "r", AccountID: "account", ExpiresAt: authNow.UnixMilli()}}
				auth := store.auth()
				release, entered := make(chan struct{}), make(chan struct{})
				var enteredOnce sync.Once
				auth.RefreshLock = func(context.Context, CredentialRequest, func(context.Context) error) error {
					enteredOnce.Do(func() { close(entered) })
					testwait.Recv(t, release)
					switch how {
					case "goexit":
						runtime.Goexit()
					case "error":
						return context.DeadlineExceeded
					}
					return nil
				}
				z := newTestAuthorizer(t, auth, n)
				var joinedMu sync.Mutex
				joinedN := 0
				joinedAll := make(chan struct{})
				testHookJoinedRefresh = func() {
					joinedMu.Lock()
					joinedN++
					if joinedN == joiners {
						close(joinedAll)
					}
					joinedMu.Unlock()
				}
				defer func() { testHookJoinedRefresh = nil }()
				cur := &Credentials{AccessToken: "old", RefreshToken: "r", AccountID: "account", ExpiresAt: authNow.UnixMilli()}
				type out struct {
					c   *Credentials
					err error
				}
				run := func() chan out {
					ch := make(chan out, 1)
					go func() {
						var o out
						defer func() { _ = recover(); ch <- o }()
						o.c, o.err = z.refresh(context.Background(), codexSubscription, cur, cur, "s")
					}()
					return ch
				}
				first := run()
				testwait.Recv(t, entered)
				var chans []chan out
				for i := 0; i < joiners; i++ {
					chans = append(chans, run())
				}
				select {
				case <-joinedAll:
				case <-time.After(20 * time.Second):
					t.Fatal("the joiners did not join the running refresh")
				}
				close(release)
				select {
				case <-first:
				case <-time.After(20 * time.Second):
					t.Fatal("HANG: the owner never ended")
				}
				for _, ch := range chans {
					select {
					case o := <-ch:
						if o.err == nil {
							t.Fatalf("%s: a joined request got credentials %+v / no error after the owner's refresh ended without a result", how, o.c)
						}
					case <-time.After(20 * time.Second):
						t.Fatal("HANG: a joined request never ended")
					}
				}
			})
		}
	}
}
