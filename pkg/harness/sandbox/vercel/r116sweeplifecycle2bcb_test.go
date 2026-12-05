package vercel

import (
	"context"
	"encoding/base64"
	"fmt"
	"os"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/cbcell"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

func r116vcCatch(fn func() string) (out string) {
	defer func() {
		if r := recover(); r != nil {
			out = fmt.Sprint("recovered in the caller: ", r)
		}
	}()
	return fn()
}

var r116vcTable = cbcell.Table{
	"Template": {Zero: Template{}, Run: func(_ *testing.T, plug func(interface{})) string {
		return r116vcCatch(func() string {
			f := newFakeServer()
			defer f.Close()
			f.snapshotOnStop = true
			tpl := &Template{Identity: "recipe-one", Prepare: func(context.Context, providerutils.SandboxSession) error { return nil }}
			plug(tpl)
			_, err := CreateNetworkSandboxSession(context.Background(), CreateSessionOptions{
				Credentials: testCreds(), BaseURL: f.URL(), Runtime: "node24", SandboxID: "live", Template: tpl,
			})
			return fmt.Sprint("returned, err=", err)
		})
	}},
	"OIDCRefresh": {Zero: OIDCRefresh{}, Run: func(_ *testing.T, plug func(interface{})) string {
		return r116vcCatch(func() string {
			// an expired token in the environment makes the refresh ask for the access token
			payload := base64.RawURLEncoding.EncodeToString([]byte(`{"exp":1,"owner_id":"team_x","project_id":"prj_x"}`))
			_ = os.Setenv("VERCEL_OIDC_TOKEN", "eyJhbGciOiJub25lIn0."+payload+".x")
			defer func() { _ = os.Unsetenv("VERCEL_OIDC_TOKEN") }()
			o := &OIDCRefresh{}
			plug(o)
			_, err := resolveCredentialsWithRefresh(context.Background(), Credentials{}, o)
			return fmt.Sprint("returned, err=", err)
		})
	}},
}

func TestR116Sweep2bVercelCallbackCellChild(t *testing.T) { cbcell.Child(t, r116vcTable) }

func TestR116Sweep2bVercelCallbackCells(t *testing.T) {
	cbcell.Parent(t, r116vcTable, "TestR116Sweep2bVercelCallbackCellChild")
}

func TestR116Sweep2bVercelCallbackLint(t *testing.T) {
	cbcell.Lint(t, ".", r116vcTable, map[string]string{})
}
