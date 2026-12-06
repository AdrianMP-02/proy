// Package status construye report.Repo por cada repo descubierto: git (hito 2)
// y los PRs abiertos con gh (hito 3), con concurrencia acotada y orden
// determinista. Un fallo de gh en un repo no tumba al resto.
package status

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"

	"github.com/AdrianMP-02/proy/internal/discover"
	"github.com/AdrianMP-02/proy/internal/ghx"
	"github.com/AdrianMP-02/proy/internal/gitx"
	"github.com/AdrianMP-02/proy/internal/report"
	"github.com/AdrianMP-02/proy/internal/runner"
)

// MaxConcurrency es el tope de repos en paralelo (T11).
const MaxConcurrency = 8

// Códigos de error por repo (además de los de discover).
const (
	CodeUnsafeFilterDriver = "unsafe_filter_driver"
	CodeDubiousOwnership   = "dubious_ownership"
	CodeTimeout            = "timeout"
	CodeOutputLimit        = "output_limit"
	CodeGitError           = "git_error"
)

// Options configura Build.
type Options struct {
	Runner runner.Runner
	// GitHubHost es el único host al que se pregunta por PRs (T22).
	GitHubHost string
	// GitHubDisabled ([github].enabled = false): no se invoca gh nunca.
	GitHubDisabled bool
	// LongLivedBranches ([github].long_lived_branches): globs de ramas que no
	// pueden ser base de una pila.
	LongLivedBranches []string
	// Offline: no se invoca gh; github.status = offline.
	Offline bool
	// Client es opcional: si se da, status reutiliza su caché (doctor comparte
	// el cliente para no repetir consultas a gh).
	Client *ghx.Client
	// Concurrency: 0 = min(GOMAXPROCS, MaxConcurrency); nunca mayor que eso.
	Concurrency int

	gh *ghx.Client
}

// Workers devuelve la concurrencia efectiva.
func (o Options) Workers() int {
	limit := min(runtime.GOMAXPROCS(0), MaxConcurrency)
	if o.Concurrency <= 0 || o.Concurrency > limit {
		return limit
	}
	return o.Concurrency
}

// Build procesa los repos y devuelve un report.Repo por cada uno, en el mismo
// orden que la entrada (discover ya los ordena por ruta). Un fallo en un repo
// se registra en sus errors; solo la cancelación del contexto devuelve error.
func Build(ctx context.Context, repos []discover.Repo, opts Options) ([]report.Repo, error) {
	out := make([]report.Repo, len(repos))
	opts.gh = opts.Client
	if opts.gh == nil {
		opts.gh = ghx.New(opts.Runner, opts.GitHubHost, opts.LongLivedBranches)
	}
	idx := make(chan int)
	var wg sync.WaitGroup
	for range min(opts.Workers(), max(len(repos), 1)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range idx {
				out[i] = one(ctx, repos[i], opts)
			}
		}()
	}
	for i := range repos {
		if ctx.Err() != nil {
			break
		}
		idx <- i
	}
	close(idx)
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// Counts devuelve cuántos repos se procesaron sin error de git y cuántos
// fallaron. Los errores de GitHub (gh_*) no cuentan: el repo se leyó bien y
// solo le faltan los PRs (ver PartialGitHub).
func Counts(repos []report.Repo) (ok, failed int) {
	for _, r := range repos {
		if len(gitErrors(r)) == 0 {
			ok++
		} else {
			failed++
		}
	}
	return ok, failed
}

// PartialGitHub indica si algún repo tiene un error de GitHub: el resultado es
// parcial (código 3) pero nunca un fallo total (ADR-0002 §5).
func PartialGitHub(repos []report.Repo) bool {
	for _, r := range repos {
		if len(r.Errors) > len(gitErrors(r)) {
			return true
		}
	}
	return false
}

func gitErrors(r report.Repo) []report.RepoError {
	var out []report.RepoError
	for _, e := range r.Errors {
		if !ghx.IsErrorCode(e.Code) {
			out = append(out, e)
		}
	}
	return out
}

func base(r discover.Repo) report.Repo {
	return report.Repo{
		Path: r.Path, Name: r.Name,
		GitHub: report.GitHub{Status: ghx.StatusNotChecked, PRs: []report.PR{}},
		Errors: []report.RepoError{},
	}
}

func one(ctx context.Context, d discover.Repo, opts Options) report.Repo {
	rep := base(d)
	if len(d.Errors) > 0 { // unsafe_gitdir / invalid_gitdir: no se ejecuta git
		rep.Errors = append(rep.Errors, d.Errors...)
		return rep
	}
	info, err := gitx.Read(ctx, opts.Runner, d.Path)
	if err != nil {
		rep.Errors = append(rep.Errors, classify(err))
		return rep
	}
	rep.Branch, rep.Detached = info.Branch, info.Detached
	rep.Upstream, rep.Ahead, rep.Behind = info.Upstream, info.Ahead, info.Behind
	rep.Dirty = report.Dirty{Staged: info.Staged, Unstaged: info.Unstaged, Untracked: info.Untracked, Conflicted: info.Conflicted}
	rep.Clean = rep.Dirty == (report.Dirty{})
	rep.StashCount = info.StashCount
	if c := info.LastCommit; c != nil {
		head := c.SHA
		rep.Head = &head
		rep.LastCommit = &report.LastCommit{SHA: c.SHA, CommittedAt: c.CommittedAt}
	}
	if rm := info.Remote; rm != nil {
		rep.Remote = &report.Remote{Name: rm.Name, Host: rm.Host, Owner: rm.Owner, Repo: rm.Repo}
	}
	rep.GitHub = github(ctx, rep.Remote, rep.Branch, opts, &rep)
	return rep
}

// github decide el estado de GitHub del repo: sin remoto o con otro host,
// not_github (sin invocar gh); con la integración desactivada, not_checked;
// con --offline, offline; en otro caso se consulta gh (con caché por owner/repo).
func github(ctx context.Context, rm *report.Remote, branch *string, opts Options, rep *report.Repo) report.GitHub {
	gh := report.GitHub{Status: ghx.StatusNotGitHub, PRs: []report.PR{}}
	switch {
	case rm == nil || !strings.EqualFold(rm.Host, opts.GitHubHost):
		return gh
	case opts.GitHubDisabled:
		gh.Status = ghx.StatusNotChecked
		return gh
	case opts.Offline:
		gh.Status = ghx.StatusOffline
		return gh
	}
	res := opts.gh.PullRequests(ctx, rm)
	gh.Status, gh.PRs = res.Status, res.PRs
	gh.CurrentPR = ghx.CurrentPR(res.PRs, branch)
	if res.Err != nil {
		rep.Errors = append(rep.Errors, *res.Err)
	}
	return gh
}

// classify convierte un error en un RepoError con mensaje FIJO: nunca copia
// stderr de git (puede traer rutas absolutas o URLs con credenciales).
func classify(err error) report.RepoError {
	var ge *gitx.GitError
	var fe *runner.FilterEnumError
	switch {
	case errors.As(err, &fe) && gitx.IsDubiousOwnership(fe.Stderr),
		errors.As(err, &ge) && ge.DubiousOwnership():
		return report.RepoError{Code: CodeDubiousOwnership, Message: "git refuses the repository: it belongs to another user (proy never adds safe.directory)"}
	case errors.Is(err, runner.ErrUnsafeFilter):
		return report.RepoError{Code: CodeUnsafeFilterDriver, Message: "the repository's filter drivers could not be neutralized; its status is not reported"}
	case errors.Is(err, runner.ErrTimeout):
		return report.RepoError{Code: CodeTimeout, Message: "git timed out"}
	case errors.Is(err, runner.ErrOutputLimit):
		return report.RepoError{Code: CodeOutputLimit, Message: "git output exceeded the size limit"}
	case errors.As(err, &ge):
		return report.RepoError{Code: CodeGitError, Message: fmt.Sprintf("git %s failed (exit %d)", ge.Op, ge.ExitCode)}
	}
	return report.RepoError{Code: CodeGitError, Message: "git failed or produced unexpected output"}
}
