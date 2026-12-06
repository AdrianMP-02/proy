package doctor

import (
	"context"
	"fmt"
	"strings"

	"github.com/AdrianMP-02/proy/internal/deps"
	"github.com/AdrianMP-02/proy/internal/ghx"
	"github.com/AdrianMP-02/proy/internal/gitx"
	"github.com/AdrianMP-02/proy/internal/report"
)

// DepsOptions configura deps.outdated y deps.vulnerable ([deps], ADR-0002).
type DepsOptions struct {
	// Trusted indica si el repo es de confianza (trusted_repos o --trust-repos).
	Trusted func(repo string) bool
	// OSV es auto | online | offline | off ("" = auto).
	OSV string
	// OSVAllowPrivate indica si osv_allow_private cubre el repo.
	OSVAllowPrivate func(repo string) bool
}

// visibility resuelve la visibilidad de un repo para osv-scanner (ADR-0003
// §C.1): sin ningún remoto, público si gh lo confirma; todo lo demás (privado,
// otro host, sin gh, error) se trata como privado.
func (e *Env) visibility(ctx context.Context, t deps.Target) deps.Visibility {
	var re *RepoEnv
	for _, r := range e.Repos {
		if r.Repo.Path == t.Path {
			re = r
			break
		}
	}
	if re == nil {
		return deps.VisUnknown
	}
	if re.Repo.Remote == nil {
		if has, err := gitx.HasRemote(ctx, e.Runner, re.Repo.Path); err == nil && !has {
			return deps.VisNoRemote
		}
		return deps.VisUnknown
	}
	if e.GitHubDisabled || e.Offline {
		return deps.VisUnknown
	}
	v := e.GH.RepoVisibility(ctx, re.Repo.Remote)
	if v.Status == ghx.StatusOK && v.Value == ghx.VisPublic {
		return deps.VisPublic
	}
	return deps.VisUnknown
}

func (e *Env) depsEngine() *deps.Engine {
	if e.deps == nil {
		e.deps = deps.New(deps.Options{
			Runner: e.Runner, Trusted: e.Deps.Trusted, OSV: e.Deps.OSV, OSVAllowPrivate: e.Deps.OSVAllowPrivate,
			Visibility: e.visibility,
		})
	}
	return e.deps
}

// targets separa los repos que se pueden comprobar de los que no se pudieron
// leer con git (unsafe_gitdir, dubious_ownership...: nada se ejecuta ni se lee
// de ellos).
func (e *Env) targets() (ts []deps.Target, idx []int) {
	for i, r := range e.Repos {
		if eligibleForGit(r.Repo) {
			ts = append(ts, deps.Target{Path: r.Repo.Path, Canonical: r.Canonical, Remote: r.Repo.Remote})
			idx = append(idx, i)
		}
	}
	return ts, idx
}

// depsAggregate resume resultados por (repo, ecosistema). Es como aggregate, pero
// con una redacción que no cuenta «repos».
type depsAggregate struct {
	ran, skipped, errored   int
	skipReasons, errReasons []string
	findings                []report.Finding
	note                    string   // se antepone al motivo de un check que se ejecutó
	notes                   []string // avisos de lo no evaluado en repos que sí se comprobaron
}

func (a *depsAggregate) add(check string, r *RepoEnv, res deps.Result) {
	switch res.Status {
	case deps.StatusRan:
		a.ran++
		for _, n := range res.Notes {
			a.notes = appendUnique(a.notes, n)
		}
		for _, f := range res.Findings {
			repo := r.Repo.Path
			a.findings = append(a.findings, newFinding(check, r.Canonical, &repo, f.Subject, f.Severity, f.Message, f.Evidence, nil))
		}
	case deps.StatusError:
		a.errored++
		a.errReasons = appendUnique(a.errReasons, res.Reason)
	default:
		a.skipped++
		a.skipReasons = appendUnique(a.skipReasons, res.Reason)
	}
}

func (a *depsAggregate) outcome() Outcome {
	out := Outcome{Findings: a.findings}
	switch {
	case a.errored > 0:
		out.Status = StatusError
		out.Reason = fmt.Sprintf("failed in %d case(s): %s", a.errored, strings.Join(a.errReasons, "; "))
	case a.ran == 0 && a.skipped > 0:
		out.Status = StatusSkipped
		out.Reason = strings.Join(a.skipReasons, "; ")
	default:
		out.Status = StatusRan
		var parts []string
		if a.note != "" {
			parts = append(parts, a.note)
		}
		parts = append(parts, a.notes...)
		if a.skipped > 0 {
			parts = append(parts, fmt.Sprintf("skipped in %d case(s): %s", a.skipped, strings.Join(a.skipReasons, "; ")))
		}
		out.Reason = strings.Join(parts, "; ")
	}
	return out
}

// ---- deps.outdated ----

type outdatedCheck struct{}

func (outdatedCheck) ID() string { return CheckOutdated }

func (outdatedCheck) Run(ctx context.Context, env *Env) Outcome {
	if env.Offline { // npm y uv consultan los registros
		return Outcome{Status: StatusSkipped, Reason: "--offline"}
	}
	var agg depsAggregate
	ts, idx := env.targets()
	results := env.depsEngine().Outdated(ctx, ts)
	for k, i := range idx {
		for _, res := range results[k] {
			agg.add(CheckOutdated, env.Repos[i], res)
		}
	}
	env.markUnreadable(&agg, idx)
	return agg.outcome()
}

// markUnreadable cuenta como omitidos los repos que no se pudieron leer.
func (e *Env) markUnreadable(agg *depsAggregate, idx []int) {
	read := map[int]bool{}
	for _, i := range idx {
		read[i] = true
	}
	for i := range e.Repos {
		if !read[i] {
			agg.skipped++
			agg.skipReasons = appendUnique(agg.skipReasons, deps.ReasonUnreadable)
		}
	}
}

// ---- deps.vulnerable ----

type vulnerableCheck struct{}

func (vulnerableCheck) ID() string { return CheckVulnerable }

func (vulnerableCheck) Run(ctx context.Context, env *Env) Outcome {
	if env.Offline { // §C.2: --offline desactiva siempre las consultas en línea
		return Outcome{Status: StatusSkipped, Reason: "--offline"}
	}
	var agg depsAggregate
	ts, idx := env.targets()
	results, version := env.depsEngine().Vulnerable(ctx, ts)
	for k, i := range idx {
		agg.add(CheckVulnerable, env.Repos[i], results[k])
	}
	env.markUnreadable(&agg, idx)
	if version != "" {
		agg.note = "osv-scanner " + version // checks_run registra la versión de la herramienta (§C.4)
	}
	return agg.outcome()
}
