package status_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/AdrianMP-02/proy/internal/discover"
	"github.com/AdrianMP-02/proy/internal/gitx"
	"github.com/AdrianMP-02/proy/internal/report"
	"github.com/AdrianMP-02/proy/internal/runner"
	"github.com/AdrianMP-02/proy/internal/runner/gittest"
	"github.com/AdrianMP-02/proy/internal/status"
)

func buildOne(t *testing.T, rn runner.Runner, dir string) report.Repo {
	t.Helper()
	repos, err := status.Build(context.Background(), []discover.Repo{{Path: dir, Name: filepath.Base(dir), Errors: []report.RepoError{}}},
		status.Options{Runner: rn, GitHubHost: "github.com"})
	if err != nil || len(repos) != 1 {
		t.Fatalf("Build: %v %v", repos, err)
	}
	return repos[0]
}

func real(t *testing.T) *runner.Real { return gittest.RealRunner(t, 0) }

func TestCleanRepoNoRemoteNoUpstream(t *testing.T) {
	r := buildOne(t, real(t), gittest.NewRepo(t))
	if len(r.Errors) != 0 || !r.Clean || r.Branch == nil || *r.Branch != "main" || r.Detached {
		t.Fatalf("%+v", r)
	}
	if r.Upstream != nil || r.Ahead != nil || r.Behind != nil || r.Remote != nil || r.StashCount != 0 {
		t.Errorf("sin upstream/remoto: %+v", r)
	}
	if r.LastCommit == nil || r.Head == nil || *r.Head != r.LastCommit.SHA {
		t.Errorf("último commit: %+v", r)
	}
	if _, err := time.Parse(time.RFC3339, r.LastCommit.CommittedAt); err != nil || !strings.HasSuffix(r.LastCommit.CommittedAt, "Z") {
		t.Errorf("fecha no UTC: %q", r.LastCommit.CommittedAt)
	}
	if r.GitHub.Status != "not_github" || r.GitHub.PRs == nil {
		t.Errorf("github: %+v", r.GitHub)
	}
}

func TestUnbornRepo(t *testing.T) {
	dir := t.TempDir()
	gittest.Git(t, dir, "init", "-q", "-b", "trunk")
	r := buildOne(t, real(t), dir)
	if len(r.Errors) != 0 || r.Branch == nil || *r.Branch != "trunk" || r.LastCommit != nil || r.Head != nil || !r.Clean {
		t.Fatalf("%+v", r)
	}
}

func TestDetachedHead(t *testing.T) {
	dir := gittest.NewRepo(t)
	gittest.Git(t, dir, "checkout", "-q", "--detach")
	r := buildOne(t, real(t), dir)
	if len(r.Errors) != 0 || !r.Detached || r.Branch != nil || r.Head == nil {
		t.Fatalf("%+v", r)
	}
}

func TestDirtyStashAndRemote(t *testing.T) {
	dir := gittest.NewRepo(t)
	gittest.Write(t, dir, "a.txt", "cambio\n")
	gittest.Git(t, dir, "stash", "push", "-q")
	gittest.Write(t, dir, "a.txt", "otro\n")      // unstaged
	gittest.Write(t, dir, "s.txt", "staged\n")    // staged
	gittest.Git(t, dir, "add", "s.txt")           //
	gittest.Write(t, dir, "u.txt", "untracked\n") // untracked
	gittest.Git(t, dir, "remote", "add", "origin", "https://user:SECRETPASS@github.com/owner/repo.git")
	r := buildOne(t, real(t), dir)
	// El runner de este test no resuelve gh: el estado es gh_missing y solo
	// afecta a github (el resto del repo se lee bien).
	if len(r.Errors) != 1 || r.Errors[0].Code != "gh_missing" {
		t.Fatalf("%+v", r)
	}
	if r.Dirty != (report.Dirty{Staged: 1, Unstaged: 1, Untracked: 1}) || r.Clean || r.StashCount != 1 {
		t.Errorf("dirty: %+v stash=%d", r.Dirty, r.StashCount)
	}
	if r.Remote == nil || *r.Remote != (report.Remote{Name: "origin", Host: "github.com", Owner: "owner", Repo: "repo"}) {
		t.Errorf("remoto: %+v", r.Remote)
	}
	if r.GitHub.Status != "gh_missing" {
		t.Errorf("github = %q", r.GitHub.Status)
	}
}

func TestUpstreamAheadBehind(t *testing.T) {
	up := t.TempDir()
	gittest.Git(t, up, "init", "-q", "--bare", "-b", "main")
	dir := gittest.NewRepo(t)
	gittest.Git(t, dir, "remote", "add", "origin", up)
	gittest.Git(t, dir, "push", "-q", "-u", "origin", "main")
	// behind 1: otro clon empuja un commit; ahead 2: dos commits locales.
	other := t.TempDir()
	gittest.Git(t, other, "clone", "-q", up, "c")
	c := filepath.Join(other, "c")
	gittest.Write(t, c, "o.txt", "o\n")
	gittest.Git(t, c, "add", "-A")
	gittest.Git(t, c, "commit", "-q", "-m", "remoto")
	gittest.Git(t, c, "push", "-q")
	gittest.Git(t, dir, "fetch", "-q")
	for _, n := range []string{"l1", "l2"} {
		gittest.Write(t, dir, n+".txt", n)
		gittest.Git(t, dir, "add", "-A")
		gittest.Git(t, dir, "commit", "-q", "-m", n)
	}
	r := buildOne(t, real(t), dir)
	if len(r.Errors) != 0 || r.Upstream == nil || *r.Upstream != "origin/main" || r.Ahead == nil || *r.Ahead != 2 || *r.Behind != 1 {
		t.Fatalf("%+v ahead=%v behind=%v", r, r.Ahead, r.Behind)
	}
	if r.Remote != nil {
		t.Errorf("origin local (ruta) no es un remoto interpretable: %+v", r.Remote)
	}
	if r.GitHub.Status != "not_github" {
		t.Errorf("github = %q", r.GitHub.Status)
	}
}

func TestMergeConflict(t *testing.T) {
	dir := gittest.NewRepo(t)
	gittest.Git(t, dir, "checkout", "-q", "-b", "other")
	gittest.Write(t, dir, "a.txt", "other\n")
	gittest.Git(t, dir, "commit", "-q", "-am", "other")
	gittest.Git(t, dir, "checkout", "-q", "main")
	gittest.Write(t, dir, "a.txt", "main\n")
	gittest.Git(t, dir, "commit", "-q", "-am", "main")
	if _, err := gittest.TryGit(dir, "merge", "other"); err == nil {
		t.Fatal("el merge debía entrar en conflicto")
	}
	r := buildOne(t, real(t), dir)
	if len(r.Errors) != 0 || r.Dirty.Conflicted != 1 || r.Clean {
		t.Fatalf("%+v", r)
	}
}

func TestLinkedWorktree(t *testing.T) {
	dir := gittest.NewRepo(t)
	wt := filepath.Join(t.TempDir(), "wt")
	gittest.Git(t, dir, "worktree", "add", "-q", "-b", "wtb", wt)
	if real, err := filepath.EvalSymlinks(wt); err == nil {
		wt = real
	}
	found, err := discover.Find(discover.Options{Repos: []string{wt}, MaxDepth: 1})
	if err != nil || len(found.Repos) != 1 || len(found.Repos[0].Errors) != 0 {
		t.Fatalf("discover: %+v %v", found, err)
	}
	repos, err := status.Build(context.Background(), found.Repos, status.Options{Runner: real(t), GitHubHost: "github.com"})
	if err != nil {
		t.Fatal(err)
	}
	if r := repos[0]; len(r.Errors) != 0 || r.Branch == nil || *r.Branch != "wtb" || !r.Clean {
		t.Fatalf("%+v", r)
	}
}

// Submódulos: solo se informa; el repo padre no entra en el submódulo
// (--ignore-submodules=all) y un cambio dentro de él no ensucia al padre.
func TestSubmoduleOnlyReported(t *testing.T) {
	sub := gittest.NewRepo(t)
	dir := gittest.NewRepo(t)
	gittest.Git(t, dir, "submodule", "add", "-q", sub, "vendor/sub")
	gittest.Git(t, dir, "commit", "-q", "-m", "add sub")
	gittest.Write(t, filepath.Join(dir, "vendor", "sub"), "dirty.txt", "x")
	r := buildOne(t, real(t), dir)
	if len(r.Errors) != 0 || !r.Clean || r.Dirty != (report.Dirty{}) {
		t.Fatalf("el submódulo no debe ensuciar ni fallar: %+v", r)
	}
}

// H3 del STRIDE: core.worktree=/ no puede colgar proy ni volcar el disco:
// termina por timeout/límite (error del repo) o con un resultado acotado.
func TestCoreWorktreeRootBounded(t *testing.T) {
	dir := gittest.NewRepo(t)
	gittest.Git(t, dir, "config", "core.worktree", "/")
	rn := gittest.RealRunner(t, 3*time.Second)
	start := time.Now()
	r := buildOne(t, rn, dir)
	if el := time.Since(start); el > 15*time.Second {
		t.Fatalf("status tardó %s con core.worktree=/", el)
	}
	if len(r.Errors) > 0 {
		if c := r.Errors[0].Code; c != status.CodeTimeout && c != status.CodeOutputLimit {
			t.Errorf("error inesperado: %+v", r.Errors)
		}
		return
	}
	if r.Dirty.Untracked > 100000 {
		t.Errorf("resultado sin acotar: %+v", r.Dirty)
	}
}

// Sin timeout efectivo no se puede probar el límite a mano: un runner falso
// que devuelve los errores del Runner real comprueba la clasificación.
type errRunner struct{ err error }

func (e errRunner) Run(context.Context, runner.Request) (runner.Result, error) {
	return runner.Result{}, e.err
}

func TestClassifyErrors(t *testing.T) {
	cases := []struct {
		err  error
		code string
	}{
		{runner.ErrTimeout, status.CodeTimeout},
		{runner.ErrOutputLimit, status.CodeOutputLimit},
		{&runner.FilterEnumError{ExitCode: 128, Stderr: "fatal: bad config"}, status.CodeUnsafeFilterDriver},
		{&runner.FilterEnumError{ExitCode: 128, Stderr: "fatal: detected dubious ownership in repository at '/x'"}, status.CodeDubiousOwnership},
		{&gitx.GitError{Op: "status", ExitCode: 128, Stderr: "fatal: detected dubious ownership"}, status.CodeDubiousOwnership},
		{&gitx.GitError{Op: "status", ExitCode: 128, Stderr: "fatal: /home/u/secret path"}, status.CodeGitError},
		{errors.New("boom /home/u/secret"), status.CodeGitError},
	}
	for _, c := range cases {
		r := buildOne(t, errRunner{c.err}, "/x/repo")
		if len(r.Errors) != 1 || r.Errors[0].Code != c.code {
			t.Errorf("%v -> %+v, quiero %s", c.err, r.Errors, c.code)
			continue
		}
		// Mensaje fijo: sin rutas ni texto de stderr.
		if m := r.Errors[0].Message; strings.Contains(m, "/home") || strings.Contains(m, "/x") || strings.Contains(m, "boom") {
			t.Errorf("el mensaje filtra datos: %q", m)
		}
		if r.Clean || r.LastCommit != nil || r.Branch != nil {
			t.Errorf("un repo con error no informa de su status: %+v", r)
		}
	}
}

// ADR-0003 T02.2: si no se pueden enumerar/neutralizar los drivers filter.*,
// el repo se marca unsafe_filter_driver y NO se ejecuta status. Caso real:
// una config rota hace fallar `git config --get-regexp`.
func TestUnsafeFilterDriverFailClosed(t *testing.T) {
	dir := gittest.NewRepo(t)
	cfg := filepath.Join(dir, ".git", "config")
	f, err := os.OpenFile(cfg, os.O_APPEND|os.O_WRONLY, 0) //nolint:gosec // fixture de test
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("\n[filter \"x\"\n\tclean = touch /tmp/never\n"); err != nil { // sección sin cerrar
		t.Fatal(err)
	}
	_ = f.Close()
	r := buildOne(t, real(t), dir)
	if len(r.Errors) != 1 || r.Errors[0].Code != status.CodeUnsafeFilterDriver {
		t.Fatalf("errores: %+v", r.Errors)
	}
	if r.Branch != nil || r.LastCommit != nil || r.Clean {
		t.Errorf("no debe informar del status de un repo inseguro: %+v", r)
	}
}

// Un driver filter.* local y válido se neutraliza (centinela) y el repo se
// informa con normalidad.
func TestLocalFilterDriverNeutralizedAndReported(t *testing.T) {
	dir := gittest.NewRepo(t)
	sentinel := filepath.Join(t.TempDir(), "filter-ran")
	script := filepath.Join(t.TempDir(), "clean.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\ntouch "+sentinel+"\ncat\n"), 0o755); err != nil { //nolint:gosec // test
		t.Fatal(err)
	}
	gittest.Write(t, dir, ".gitattributes", "*.txt filter=x\n")
	gittest.Git(t, dir, "config", "filter.x.clean", script)
	gittest.Git(t, dir, "add", ".gitattributes")
	gittest.Git(t, dir, "commit", "-q", "-m", "attrs")
	_ = os.Remove(sentinel)
	old := time.Now().Add(-48 * time.Hour)
	if err := os.Chtimes(filepath.Join(dir, "a.txt"), old, old); err != nil {
		t.Fatal(err)
	}
	r := buildOne(t, real(t), dir)
	if _, err := os.Stat(sentinel); err == nil {
		t.Fatal("el driver filter.x.clean del repo se ejecutó durante proy status")
	}
	if len(r.Errors) != 0 || !r.Clean {
		t.Errorf("%+v", r)
	}
}

func TestDiscoverErrorsAreReportedWithoutRunningGit(t *testing.T) {
	rn := &runner.Fake{} // cualquier llamada sería un error
	repos, err := status.Build(context.Background(), []discover.Repo{
		{Path: "/r/bad", Name: "bad", Errors: []report.RepoError{{Code: discover.CodeUnsafeGitdir, Message: "x"}}},
		{Path: "/r/inv", Name: "inv", Errors: []report.RepoError{{Code: discover.CodeInvalidGitdir, Message: "y"}}},
	}, status.Options{Runner: rn, GitHubHost: "github.com"})
	if err != nil || len(rn.Calls()) != 0 {
		t.Fatalf("%v calls=%v", err, rn.Calls())
	}
	if repos[0].Errors[0].Code != "unsafe_gitdir" || repos[1].Errors[0].Code != "invalid_gitdir" {
		t.Errorf("%+v", repos)
	}
	if ok, failed := status.Counts(repos); ok != 0 || failed != 2 {
		t.Errorf("counts %d %d", ok, failed)
	}
}

func TestGitHubStatusValues(t *testing.T) {
	fake := func(url string) *runner.Fake {
		f := &runner.Fake{}
		f.On(runner.Result{Stdout: []byte("# branch.oid (initial)\x00# branch.head main\x00")}, nil, runner.Git,
			"status", "--porcelain=v2", "--branch", "--ignore-submodules=all", "-z")
		f.On(runner.Result{}, nil, runner.Git, "stash", "list")
		f.Fallback = func(req runner.Request) (runner.Result, error) {
			if req.Tool == runner.GH {
				return runner.Result{Stdout: []byte("[]")}, nil
			}
			return runner.Result{}, errors.New("unexpected")
		}
		if url == "" {
			f.On(runner.Result{ExitCode: 2}, nil, runner.Git, "remote", "get-url", "origin")
		} else {
			f.On(runner.Result{Stdout: []byte(url + "\n")}, nil, runner.Git, "remote", "get-url", "origin")
		}
		return f
	}
	d := []discover.Repo{{Path: "/r", Name: "r", Errors: []report.RepoError{}}}
	for _, c := range []struct {
		url      string
		offline  bool
		disabled bool
		want     string
	}{
		{"", false, false, "not_github"},
		{"https://gitlab.com/o/r", false, false, "not_github"},
		{"https://github.com/o/r", false, false, "ok"},
		{"git@GitHub.com:o/r.git", false, false, "ok"},
		{"https://github.com/o/r", true, false, "offline"},
		{"https://gitlab.com/o/r", true, false, "not_github"},
		{"https://github.com/o/r", false, true, "not_checked"},
		{"https://github.com/o/r", true, true, "not_checked"},
	} {
		repos, err := status.Build(context.Background(), d, status.Options{Runner: fake(c.url), GitHubHost: "github.com", Offline: c.offline, GitHubDisabled: c.disabled})
		if err != nil || repos[0].GitHub.Status != c.want {
			t.Errorf("%q offline=%v disabled=%v -> %+v %v, quiero %s", c.url, c.offline, c.disabled, repos[0].GitHub, err, c.want)
		}
	}
}

// countingRunner mide la concurrencia máxima y retrasa más a los primeros
// repos para comprobar que el orden de salida es el de entrada.
type countingRunner struct {
	cur, peak atomic.Int64
	mu        sync.Mutex
}

func (c *countingRunner) Run(_ context.Context, req runner.Request) (runner.Result, error) {
	n := c.cur.Add(1)
	defer c.cur.Add(-1)
	c.mu.Lock()
	for {
		p := c.peak.Load()
		if n <= p || c.peak.CompareAndSwap(p, n) {
			break
		}
	}
	c.mu.Unlock()
	time.Sleep(time.Duration(5+len(req.Dir)%7) * time.Millisecond)
	switch req.Args[0] {
	case "status":
		return runner.Result{Stdout: []byte("# branch.oid (initial)\x00# branch.head " + filepath.Base(req.Dir) + "\x00")}, nil
	case "remote":
		return runner.Result{ExitCode: 2}, nil
	}
	return runner.Result{}, nil
}

func TestConcurrencyBoundedAndOrderDeterministic(t *testing.T) {
	var in []discover.Repo
	for i := range 40 {
		name := strings.Repeat("x", i%9) + string(rune('a'+i%26))
		in = append(in, discover.Repo{Path: "/r/" + name + string(rune('A'+i%20)), Name: name, Errors: []report.RepoError{}})
	}
	limit := min(runtime.GOMAXPROCS(0), 8)
	for _, conc := range []int{0, 1, 100} {
		cr := &countingRunner{}
		out, err := status.Build(context.Background(), in, status.Options{Runner: cr, GitHubHost: "github.com", Concurrency: conc})
		if err != nil {
			t.Fatal(err)
		}
		if peak := int(cr.peak.Load()); peak > limit || (conc == 1 && peak != 1) {
			t.Errorf("concurrency=%d: pico %d, límite %d", conc, peak, limit)
		}
		for i, r := range out {
			if r.Path != in[i].Path || r.Branch == nil || *r.Branch != filepath.Base(in[i].Path) {
				t.Fatalf("orden roto en %d: %+v", i, r)
			}
		}
	}
	if w := (status.Options{Concurrency: 1000}).Workers(); w != limit {
		t.Errorf("Workers = %d, quiero %d", w, limit)
	}
}

func TestBuildCancelledAndEmpty(t *testing.T) {
	out, err := status.Build(context.Background(), nil, status.Options{Runner: &runner.Fake{}})
	if err != nil || len(out) != 0 {
		t.Errorf("vacío: %v %v", out, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	d := []discover.Repo{{Path: "/r", Name: "r", Errors: []report.RepoError{}}}
	if _, err := status.Build(ctx, d, status.Options{Runner: &runner.Fake{}}); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v", err)
	}
}
