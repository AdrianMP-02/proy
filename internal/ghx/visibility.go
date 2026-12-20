package ghx

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"

	"github.com/AdrianMP-02/proy/internal/report"
	"github.com/AdrianMP-02/proy/internal/runner"
)

// Valores de Visibility.Value.
const (
	VisPublic   = "public"
	VisPrivate  = "private"
	VisInternal = "internal"
)

// Visibility es el resultado de `gh repo view -R … --json visibility`
// (ADR-0003 §C.1). Value está vacío si no se pudo determinar: el llamador debe
// tratar eso como privado.
type Visibility struct {
	Status string
	Value  string
	Err    *report.RepoError
}

type visEntry struct {
	once sync.Once
	res  Visibility
}

// RepoVisibility consulta la visibilidad del repo remoto rm (una llamada por
// owner/repo y ejecución). Con rm nil, otro host o un slug no válido para GitHub
// devuelve not_github sin invocar gh (T22).
func (c *Client) RepoVisibility(ctx context.Context, rm *report.Remote) Visibility {
	if rm == nil || !strings.EqualFold(rm.Host, c.host) {
		return Visibility{Status: StatusNotGitHub}
	}
	if !ownerRe.MatchString(rm.Owner) || !repoRe.MatchString(rm.Repo) || rm.Repo == "." || rm.Repo == ".." {
		return Visibility{Status: StatusNotGitHub}
	}
	target := c.host + "/" + rm.Owner + "/" + rm.Repo
	req := runner.Request{Tool: runner.GH, Args: []string{"repo", "view", "-R", target, "--json", "visibility"}}
	if runner.Validate(req) != nil {
		return Visibility{Status: StatusNotGitHub}
	}
	key := strings.ToLower(target)
	c.mu.Lock()
	if c.vis == nil {
		c.vis = map[string]*visEntry{}
	}
	e, ok := c.vis[key]
	if !ok {
		e = &visEntry{}
		c.vis[key] = e
	}
	c.mu.Unlock()
	e.once.Do(func() { e.res = c.queryVisibility(ctx, req, rm.Owner, rm.Repo) })
	r := e.res
	if r.Err != nil {
		er := *r.Err
		r.Err = &er
	}
	return r
}

func (c *Client) queryVisibility(ctx context.Context, req runner.Request, owner, repo string) Visibility {
	res, err := c.rn.Run(ctx, req)
	switch {
	case errors.Is(err, runner.ErrToolMissing):
		return failVis(fail(StatusGHMissing, CodeMissing, "gh is not installed or not usable"))
	case errors.Is(err, runner.ErrTimeout):
		return failVis(fail(StatusError, CodeTimeout, "gh timed out"))
	case errors.Is(err, runner.ErrOutputLimit):
		return failVis(fail(StatusError, CodeOutputLimit, "gh output exceeded the size limit"))
	case err != nil:
		return failVis(fail(StatusError, CodeError, "gh could not be run"))
	}
	if res.ExitCode != 0 {
		return failVis(classifyFailure(res, owner, repo))
	}
	var raw struct {
		Visibility string `json:"visibility"`
	}
	dec := json.NewDecoder(bytes.NewReader(res.Stdout))
	if err := dec.Decode(&raw); err != nil || dec.More() {
		return failVis(fail(StatusError, CodeMalformed, "gh returned an unexpected response"))
	}
	switch v := strings.ToLower(raw.Visibility); v {
	case VisPublic, VisPrivate, VisInternal:
		return Visibility{Status: StatusOK, Value: v}
	}
	return failVis(fail(StatusError, CodeMalformed, "gh returned an unexpected visibility"))
}

func failVis(r Result) Visibility { return Visibility{Status: r.Status, Err: r.Err} }
