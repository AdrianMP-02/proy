package ghx_test

import (
	"context"
	"strings"
	"testing"

	"github.com/AdrianMP-02/proy/internal/ghx"
	"github.com/AdrianMP-02/proy/internal/report"
	"github.com/AdrianMP-02/proy/internal/runner"
)

func TestRepoVisibility(t *testing.T) {
	for name, tc := range map[string]struct {
		res    runner.Result
		err    error
		status string
		value  string
		code   string
	}{
		"public":     {out(`{"visibility":"PUBLIC"}`), nil, "ok", "public", ""},
		"private":    {out(`{"visibility":"PRIVATE"}`), nil, "ok", "private", ""},
		"internal":   {out(`{"visibility":"INTERNAL"}`), nil, "ok", "internal", ""},
		"unexpected": {out(`{"visibility":"SECRET"}`), nil, "error", "", ghx.CodeMalformed},
		"garbage":    {out(`<html>`), nil, "error", "", ghx.CodeMalformed},
		"trailing":   {out(`{"visibility":"PUBLIC"} {}`), nil, "error", "", ghx.CodeMalformed},
		"empty":      {out(``), nil, "error", "", ghx.CodeMalformed},
		"unauth":     {runner.Result{ExitCode: 4, Stderr: []byte("gh auth login")}, nil, ghx.StatusGHUnauthenticated, "", ghx.CodeUnauthenticated},
		"404":        {runner.Result{ExitCode: 1, Stderr: []byte("HTTP 404")}, nil, "error", "", ghx.CodeError},
		"network":    {runner.Result{ExitCode: 1, Stderr: []byte("error connecting to api.github.com")}, nil, ghx.StatusOffline, "", ghx.CodeNetwork},
		"missing":    {runner.Result{}, runner.ErrToolMissing, ghx.StatusGHMissing, "", ghx.CodeMissing},
		"timeout":    {runner.Result{}, runner.ErrTimeout, "error", "", ghx.CodeTimeout},
		"output":     {runner.Result{}, runner.ErrOutputLimit, "error", "", ghx.CodeOutputLimit},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFake(tc.res, tc.err)
			v := ghx.New(f, "github.com", nil).RepoVisibility(context.Background(), rm("o", "r"))
			if v.Status != tc.status || v.Value != tc.value {
				t.Fatalf("%+v", v)
			}
			if (tc.code == "") != (v.Err == nil) || (v.Err != nil && v.Err.Code != tc.code) {
				t.Errorf("err: %+v", v.Err)
			}
			if got := strings.Join(f.reqs[0].Args, " "); got != "repo view -R github.com/o/r --json visibility" {
				t.Errorf("invocación: %s", got)
			}
		})
	}
}

func TestRepoVisibilityCachedAndNotGitHub(t *testing.T) {
	f := newFake(out(`{"visibility":"PUBLIC"}`), nil)
	c := ghx.New(f, "github.com", nil)
	for range 3 {
		c.RepoVisibility(context.Background(), rm("O", "R"))
		c.RepoVisibility(context.Background(), rm("o", "r"))
	}
	if len(f.reqs) != 1 { // una llamada por owner/repo (clave en minúsculas)
		t.Errorf("llamadas: %d", len(f.reqs))
	}
	// Sin remoto, otro host o slug inválido: not_github y gh no se invoca (T22).
	f2 := newFake(out(`{"visibility":"PUBLIC"}`), nil)
	c2 := ghx.New(f2, "github.com", nil)
	for _, r := range []*report.Remote{nil, {Host: "gitlab.com", Owner: "o", Repo: "r"}, {Host: "github.com", Owner: "o/sub", Repo: "r"}, {Host: "github.com", Owner: "o", Repo: ".."}} {
		if v := c2.RepoVisibility(context.Background(), r); v.Status != ghx.StatusNotGitHub || v.Value != "" {
			t.Errorf("%+v -> %+v", r, v)
		}
	}
	if len(f2.reqs) != 0 {
		t.Errorf("gh no debe invocarse: %d", len(f2.reqs))
	}
}
