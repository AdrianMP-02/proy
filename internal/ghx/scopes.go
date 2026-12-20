package ghx

import (
	"bytes"
	"context"
	"errors"
	"regexp"
	"strings"
	"sync"

	"github.com/AdrianMP-02/proy/internal/report"
	"github.com/AdrianMP-02/proy/internal/runner"
)

// maxScopes acota la lista de scopes que se acepta de la cabecera.
const maxScopes = 100

var scopeRe = regexp.MustCompile(`^[A-Za-z0-9:_.-]{1,64}$`)

// ScopesResult es el resultado de `gh api -i user`. Solo se lee la cabecera
// X-OAuth-Scopes (nombres de scope): ni el cuerpo ni el token se examinan, y
// la respuesta completa no se registra (ADR-0003 T14, T19).
type ScopesResult struct {
	// Status es StatusOK si gh respondió; si no, el estado de classifyFailure.
	Status string
	// HasHeader indica que la respuesta traía X-OAuth-Scopes. Los tokens de
	// grano fino no la envían: los scopes no son verificables (T19).
	HasHeader bool
	Scopes    []string
	Err       *report.RepoError
}

type scopesCache struct {
	once sync.Once
	res  ScopesResult
}

// AuthScopes ejecuta la única forma permitida, `gh api -i user` (T21), con
// --hostname si el host configurado no es github.com (nunca GH_HOST). Hay una
// sola llamada por ejecución.
func (c *Client) AuthScopes(ctx context.Context) ScopesResult {
	c.scopes.once.Do(func() { c.scopes.res = c.queryScopes(ctx) })
	r := c.scopes.res
	r.Scopes = append([]string(nil), r.Scopes...)
	return r
}

func (c *Client) queryScopes(ctx context.Context) ScopesResult {
	args := []string{"api", "-i", "user"}
	if c.host != "github.com" {
		args = []string{"api", "--hostname", c.host, "-i", "user"}
	}
	req := runner.Request{Tool: runner.GH, Args: args}
	if runner.Validate(req) != nil {
		return failScopes(fail(StatusError, CodeError, "the configured GitHub host is not valid for gh"))
	}
	res, err := c.rn.Run(ctx, req)
	switch {
	case errors.Is(err, runner.ErrToolMissing):
		return failScopes(fail(StatusGHMissing, CodeMissing, "gh is not installed or not usable"))
	case errors.Is(err, runner.ErrTimeout):
		return failScopes(fail(StatusError, CodeTimeout, "gh timed out"))
	case errors.Is(err, runner.ErrOutputLimit):
		return failScopes(fail(StatusError, CodeOutputLimit, "gh output exceeded the size limit"))
	case err != nil:
		return failScopes(fail(StatusError, CodeError, "gh could not be run"))
	}
	if res.ExitCode != 0 {
		return failScopes(classifyFailure(res, "", ""))
	}
	scopes, ok := ParseScopes(res.Stdout)
	return ScopesResult{Status: StatusOK, HasHeader: ok, Scopes: scopes}
}

func failScopes(r Result) ScopesResult { return ScopesResult{Status: r.Status, Err: r.Err} }

// ParseScopes extrae los nombres de X-OAuth-Scopes de la parte de cabeceras de
// `gh api -i`. ok es false si la cabecera no aparece. Nombres con caracteres
// inesperados se descartan; el cuerpo (tras la línea en blanco) no se lee.
func ParseScopes(out []byte) (scopes []string, ok bool) {
	head := out
	for _, sep := range []string{"\r\n\r\n", "\n\n"} {
		if i := bytes.Index(out, []byte(sep)); i >= 0 && i < len(head) {
			head = out[:i]
		}
	}
	scopes = []string{}
	for _, line := range strings.Split(string(head), "\n") {
		name, val, found := strings.Cut(strings.TrimRight(line, "\r"), ":")
		if !found || !strings.EqualFold(strings.TrimSpace(name), "x-oauth-scopes") {
			continue
		}
		ok = true
		for _, s := range strings.Split(val, ",") {
			if s = strings.TrimSpace(s); scopeRe.MatchString(s) && len(scopes) < maxScopes {
				scopes = append(scopes, s)
			}
		}
	}
	return scopes, ok
}
