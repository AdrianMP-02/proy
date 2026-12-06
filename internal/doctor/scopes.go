package doctor

import (
	"context"
	"sort"
	"strings"

	"github.com/AdrianMP-02/proy/internal/ghx"
	"github.com/AdrianMP-02/proy/internal/report"
)

// NoScopesHeaderReason es el motivo exacto de ADR-0002 §4 / ADR-0003 T19.
const NoScopesHeaderReason = "token without X-OAuth-Scopes header (fine-grained token?); scopes not verifiable"

// minimalScopes son los scopes aceptables (ADR-0001 control 1: `repo` y
// `read:org` mínimos, más el resto de scopes de solo lectura). Cualquier otro,
// p. ej. delete_repo, admin:*, write:*, workflow o gist, es excesivo.
var minimalScopes = map[string]bool{
	"repo": true, "public_repo": true, "repo:status": true, "read:org": true, "read:user": true, "user:email": true,
	"read:project": true, "read:packages": true, "read:discussion": true, "read:gpg_key": true,
	"read:public_key": true, "read:repo_hook": true,
}

// ExcessScopes devuelve, ordenados y sin repetir, los scopes fuera de la lista mínima.
func ExcessScopes(scopes []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, s := range scopes {
		if !minimalScopes[s] && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	sort.Strings(out)
	return out
}

type scopesCheck struct{}

func (scopesCheck) ID() string { return CheckBroadScopes }

// Run hace UNA llamada a `gh api -i user` y solo mira los nombres de X-OAuth-Scopes.
func (scopesCheck) Run(ctx context.Context, env *Env) Outcome {
	switch {
	case env.GitHubDisabled:
		return Outcome{Status: StatusSkipped, Reason: "GitHub integration disabled"}
	case env.Offline:
		return Outcome{Status: StatusSkipped, Reason: "--offline"}
	}
	res := env.GH.AuthScopes(ctx)
	switch {
	case res.Status == ghx.StatusGHMissing:
		return Outcome{Status: StatusSkipped, Reason: "gh not found or not usable"}
	case res.Err != nil:
		return Outcome{Status: StatusError, Reason: res.Err.Message}
	case !res.HasHeader:
		return Outcome{Status: StatusSkipped, Reason: NoScopesHeaderReason}
	}
	excess := ExcessScopes(res.Scopes)
	if len(excess) == 0 {
		return Outcome{Status: StatusRan}
	}
	f := newFinding(CheckBroadScopes, "", nil, "scopes", SevMedium,
		"gh token has broader scopes than needed: "+strings.Join(excess, ", "),
		map[string]any{"scopes_excess": excess}, nil)
	return Outcome{Status: StatusRan, Findings: []report.Finding{f}}
}
