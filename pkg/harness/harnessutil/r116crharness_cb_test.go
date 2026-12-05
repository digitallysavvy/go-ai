package harnessutil

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/internal/cbcell"
)

func r116cbCatch(fn func() string) (out string) {
	defer func() {
		if r := recover(); r != nil {
			out = fmt.Sprint("recovered in the caller: ", r)
		}
	}()
	return fn()
}

var r116cbTable = cbcell.Table{
	"RefreshOAuthAccessTokenOptions": {Zero: RefreshOAuthAccessTokenOptions{}, Run: func(_ *testing.T, plug func(interface{})) string {
		return r116cbCatch(func() string {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(`{"access_token":"access","expires_in":60}`))
			}))
			defer srv.Close()
			o := RefreshOAuthAccessTokenOptions{TokenURL: srv.URL, ClientID: "c", RefreshToken: "r"}
			plug(&o)
			_, err := RefreshOAuthAccessToken(context.Background(), o)
			return fmt.Sprint("returned, err=", err)
		})
	}},
	"WriteSkillsOptions": {Zero: WriteSkillsOptions{}, Run: func(_ *testing.T, plug func(interface{})) string {
		// one run per message function: an invalid name reaches the name
		// message, an invalid file path the path message
		var out string
		for _, skill := range []harness.Skill{
			{Name: "bad name!", Description: "d", Content: "c"},
			{Name: "ok", Description: "d", Content: "c", Files: []harness.SkillFile{{Path: "../escape", Content: "x"}}},
		} {
			out += r116cbCatch(func() string {
				o := WriteSkillsOptions{Sandbox: newMemSandbox(), HomePath: "/home/user", SkillsDir: ".agents/skills", Skills: []harness.Skill{skill}}
				plug(&o)
				_, err := WriteSkills(context.Background(), o)
				return fmt.Sprint("returned, err=", err, "; ")
			})
		}
		return out
	}},
}

func TestR116crharnessCallbackCellChild(t *testing.T) { cbcell.Child(t, r116cbTable) }

func TestR116crharnessCallbackCells(t *testing.T) {
	cbcell.Parent(t, r116cbTable, "TestR116crharnessCallbackCellChild")
}

func TestR116crharnessCallbackLint(t *testing.T) {
	cbcell.Lint(t, ".", r116cbTable, map[string]string{})
}
