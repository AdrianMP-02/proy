package doctor_test

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"

	"github.com/AdrianMP-02/proy/internal/discover"
	"github.com/AdrianMP-02/proy/internal/doctor"
	"github.com/AdrianMP-02/proy/internal/ghx"
	"github.com/AdrianMP-02/proy/internal/report"
	"github.com/AdrianMP-02/proy/internal/runner"
	"github.com/AdrianMP-02/proy/internal/runner/gittest"
	"github.com/AdrianMP-02/proy/internal/status"
)

// pr describe un PR del gh falso.
type pr struct {
	Number  int
	Head    string
	Base    string
	HeadOID string // solo fusionados (headRefOid)
	Merged  string // mergedAt; vacío = abierto
	Cross   bool
}

// fakeGH es un gh falso: responde a las tres formas permitidas.
type fakeGH struct {
	mu  sync.Mutex
	PRs []pr
	API string // respuesta de `gh api -i user`
	// Vis es la respuesta de `gh repo view --json visibility` (p. ej. PUBLIC); "" = error de red.
	Vis   string
	Fail  func(req runner.Request) *runner.Result
	calls []string
}

func (f *fakeGH) Calls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
}

func (f *fakeGH) run(req runner.Request) (runner.Result, error) {
	f.mu.Lock()
	f.calls = append(f.calls, strings.Join(req.Args, " "))
	f.mu.Unlock()
	if f.Fail != nil {
		if r := f.Fail(req); r != nil {
			return *r, nil
		}
	}
	if req.Args[0] == "api" {
		return runner.Result{Stdout: []byte(f.API)}, nil
	}
	if req.Args[0] == "repo" {
		if f.Vis == "" {
			return runner.Result{ExitCode: 1, Stderr: []byte("error connecting to api.github.com")}, nil
		}
		return runner.Result{Stdout: []byte(`{"visibility":"` + f.Vis + `"}`)}, nil
	}
	state := ""
	for i, a := range req.Args {
		if a == "--state" {
			state = req.Args[i+1]
		}
	}
	var items []map[string]any
	for _, p := range f.PRs {
		if (state == "merged") != (p.Merged != "") {
			continue
		}
		st := "OPEN"
		if p.Merged != "" {
			st = "MERGED"
		}
		it := map[string]any{
			"number": p.Number, "title": "t", "url": "", "state": st, "isDraft": false,
			"headRefName": p.Head, "baseRefName": p.Base, "isCrossRepository": p.Cross,
			"reviewDecision": "", "statusCheckRollup": []any{}, "updatedAt": "2026-12-05T09:00:00Z",
		}
		if p.Merged != "" {
			it["mergedAt"], it["headRefOid"] = p.Merged, p.HeadOID
		}
		items = append(items, it)
	}
	b, _ := json.Marshal(items)
	if items == nil {
		b = []byte("[]")
	}
	return runner.Result{Stdout: b}, nil
}

// hybrid usa git real (con la lista blanca del Runner) y el gh falso.
type hybrid struct {
	git runner.Runner
	gh  *fakeGH
	// gitHook permite fallar llamadas de git concretas.
	gitHook func(runner.Request) *runner.Result
	// tools atiende npm, uv y osv-scanner (tras validar con la lista blanca real).
	tools func(runner.Request) (runner.Result, error)
}

func (h *hybrid) Run(ctx context.Context, req runner.Request) (runner.Result, error) {
	if req.Tool == runner.GH {
		if err := runner.Validate(req); err != nil {
			return runner.Result{}, err
		}
		return h.gh.run(req)
	}
	if req.Tool == runner.NPM || req.Tool == runner.UV || req.Tool == runner.OSV {
		if err := runner.Validate(req); err != nil {
			return runner.Result{}, err
		}
		if h.tools == nil {
			return runner.Result{}, runner.ErrToolMissing
		}
		return h.tools(req)
	}
	if h.gitHook != nil {
		if r := h.gitHook(req); r != nil {
			return *r, nil
		}
	}
	return h.git.Run(ctx, req)
}

func newRunner(t *testing.T, gh *fakeGH) *hybrid {
	t.Helper()
	return &hybrid{git: gittest.RealRunner(t, 0), gh: gh}
}

const originURL = "https://github.com/o/r.git"

// newRepo crea un repo con origin github, main con upstream y origin/HEAD.
func newRepo(t *testing.T) string {
	t.Helper()
	dir := gittest.NewRepo(t)
	gittest.Git(t, dir, "remote", "add", "origin", originURL)
	gittest.Git(t, dir, "update-ref", "refs/remotes/origin/main", "HEAD")
	gittest.Git(t, dir, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	gittest.Git(t, dir, "branch", "--set-upstream-to=origin/main", "main")
	return dir
}

// branchWithCommit crea la rama b desde main con un commit propio y vuelve a main.
func branchWithCommit(t *testing.T, dir, b string) string {
	t.Helper()
	gittest.Git(t, dir, "checkout", "-q", "-b", b, "main")
	gittest.Write(t, dir, b+".txt", b+"\n")
	gittest.Git(t, dir, "add", "-A")
	gittest.Git(t, dir, "commit", "-q", "-m", b)
	oid := strings.TrimSpace(gittest.Git(t, dir, "rev-parse", "HEAD"))
	gittest.Git(t, dir, "checkout", "-q", "main")
	return oid
}

func revParse(t *testing.T, dir, rev string) string {
	t.Helper()
	return strings.TrimSpace(gittest.Git(t, dir, "rev-parse", rev))
}

// runDoctor ejecuta status y doctor como lo hace la CLI.
func runDoctor(t *testing.T, rn runner.Runner, opts doctor.Options, dirs ...string) (doctor.Result, []report.Repo) {
	t.Helper()
	var found []discover.Repo
	for _, d := range dirs {
		found = append(found, discover.Repo{Path: d, Name: d[strings.LastIndex(d, "/")+1:], Errors: []report.RepoError{}})
	}
	return runDoctorRepos(t, rn, opts, found)
}

func runDoctorRepos(t *testing.T, rn runner.Runner, opts doctor.Options, found []discover.Repo) (doctor.Result, []report.Repo) {
	t.Helper()
	gh := ghx.New(rn, "github.com", defaultLongLived)
	repos, err := status.Build(context.Background(), found, status.Options{
		Runner: rn, GitHubHost: "github.com", LongLivedBranches: defaultLongLived, Offline: opts.Offline,
		GitHubDisabled: opts.GitHubDisabled, Client: gh,
	})
	if err != nil {
		t.Fatal(err)
	}
	opts.Runner, opts.GH, opts.LongLivedBranches = rn, gh, defaultLongLived
	if opts.Checks == nil {
		opts.Checks = allChecks
	}
	res, err := doctor.Run(context.Background(), repos, opts)
	if err != nil {
		t.Fatal(err)
	}
	return res, repos
}

var (
	defaultLongLived = []string{"main", "master", "develop", "dev", "staging", "release/*", "hotfix/*"}
	allChecks        = []string{doctor.CheckBroadScopes, doctor.CheckOrphan, doctor.CheckMergedAlive, doctor.CheckOutdated, doctor.CheckVulnerable}
)

// findings devuelve los subjects de los findings de un check, ordenados como salen.
func subjects(res doctor.Result, check string) []string {
	var out []string
	for _, f := range res.Findings {
		if f.Check == check {
			out = append(out, f.Subject)
		}
	}
	return out
}

func find(t *testing.T, res doctor.Result, check, subject string) report.Finding {
	t.Helper()
	for _, f := range res.Findings {
		if f.Check == check && f.Subject == subject {
			return f
		}
	}
	t.Fatalf("no hay finding %s/%s en %s", check, subject, dump(res))
	return report.Finding{}
}

func dump(res doctor.Result) string {
	b, _ := json.MarshalIndent(res, "", " ")
	return string(b)
}

func checkRun(t *testing.T, res doctor.Result, id string) report.CheckRun {
	t.Helper()
	for _, c := range res.ChecksRun {
		if c.Check == id {
			return c
		}
	}
	t.Fatalf("checks_run sin %s: %s", id, dump(res))
	return report.CheckRun{}
}

func reasonOf(c report.CheckRun) string {
	if c.Reason == nil {
		return ""
	}
	return *c.Reason
}

func evidenceBool(f report.Finding, k string) bool { b, _ := f.Evidence[k].(bool); return b }
