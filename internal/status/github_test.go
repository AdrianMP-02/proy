package status_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/AdrianMP-02/proy/internal/discover"
	"github.com/AdrianMP-02/proy/internal/report"
	"github.com/AdrianMP-02/proy/internal/runner"
	"github.com/AdrianMP-02/proy/internal/status"
)

// ghRepos devuelve un runner falso en el que cada ruta es un repo cuyo origin
// es url y cuya rama actual es branch; gh responde con ghOut/ghRes.
func ghRepos(url, branch string, gh func(runner.Request) (runner.Result, error)) (*runner.Fake, *atomic.Int64) {
	var calls atomic.Int64
	f := &runner.Fake{}
	f.Fallback = func(req runner.Request) (runner.Result, error) {
		switch {
		case req.Tool == runner.GH:
			calls.Add(1)
			return gh(req)
		case req.Tool == runner.Git && req.Args[0] == "status":
			return runner.Result{Stdout: []byte("# branch.oid (initial)\x00# branch.head " + branch + "\x00")}, nil
		case req.Tool == runner.Git && req.Args[0] == "stash":
			return runner.Result{}, nil
		case req.Tool == runner.Git && req.Args[0] == "remote":
			return runner.Result{Stdout: []byte(url + "\n")}, nil
		case req.Tool == runner.Git && req.Args[0] == "config":
			return runner.Result{ExitCode: 1}, nil
		}
		return runner.Result{}, errors.New("unexpected: " + strings.Join(req.Args, " "))
	}
	return f, &calls
}

func prJSON(n int, head, base string) string {
	return fmt.Sprintf(`{"number":%d,"title":"t","url":"","state":"OPEN","isDraft":false,"headRefName":%q,"baseRefName":%q,`+
		`"isCrossRepository":false,"reviewDecision":"","statusCheckRollup":[],"updatedAt":"2026-12-05T09:00:00Z"}`, n, head, base)
}

func dirs(names ...string) []discover.Repo {
	var out []discover.Repo
	for _, n := range names {
		out = append(out, discover.Repo{Path: "/r/" + n, Name: n, Errors: []report.RepoError{}})
	}
	return out
}

func TestStackAndCurrentPRFlowIntoRepo(t *testing.T) {
	doc := "[" + strings.Join([]string{prJSON(41, "a", "main"), prJSON(42, "b", "a"), prJSON(43, "c", "b")}, ",") + "]"
	rn, calls := ghRepos("https://github.com/o/r.git", "c", func(runner.Request) (runner.Result, error) {
		return runner.Result{Stdout: []byte(doc)}, nil
	})
	repos, err := status.Build(context.Background(), dirs("one"), status.Options{Runner: rn, GitHubHost: "github.com"})
	if err != nil {
		t.Fatal(err)
	}
	r := repos[0]
	if calls.Load() != 1 || r.GitHub.Status != "ok" || len(r.GitHub.PRs) != 3 || len(r.Errors) != 0 {
		t.Fatalf("%d %+v", calls.Load(), r)
	}
	if r.GitHub.CurrentPR == nil || *r.GitHub.CurrentPR != 43 {
		t.Errorf("current_pr = %v", r.GitHub.CurrentPR)
	}
	if n, cyc := report.StackInfo(r.GitHub.PRs); n != 3 || cyc {
		t.Errorf("pila %d ciclo %v", n, cyc)
	}
}

func TestTwoPathsSameRepoOneGHCall(t *testing.T) {
	rn, calls := ghRepos("git@github.com:Owner/Repo.git", "main", func(runner.Request) (runner.Result, error) {
		return runner.Result{Stdout: []byte("[" + prJSON(1, "x", "main") + "]")}, nil
	})
	repos, err := status.Build(context.Background(), dirs("a", "b", "c"), status.Options{Runner: rn, GitHubHost: "github.com"})
	if err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 1 {
		t.Errorf("gh se invocó %d veces", calls.Load())
	}
	for _, r := range repos {
		if r.GitHub.Status != "ok" || len(r.GitHub.PRs) != 1 {
			t.Errorf("%s: %+v", r.Name, r.GitHub)
		}
	}
}

func TestOfflineAndDisabledNeverCallGH(t *testing.T) {
	for name, o := range map[string]status.Options{
		"offline":  {Offline: true},
		"disabled": {GitHubDisabled: true},
		"foreign":  {},
	} {
		url := "https://github.com/o/r"
		if name == "foreign" {
			url = "https://evil.example/o/r"
		}
		rn, calls := ghRepos(url, "main", func(runner.Request) (runner.Result, error) {
			return runner.Result{}, errors.New("no debe llamarse")
		})
		o.Runner, o.GitHubHost = rn, "github.com"
		repos, err := status.Build(context.Background(), dirs("a"), o)
		if err != nil || calls.Load() != 0 || len(repos[0].Errors) != 0 {
			t.Errorf("%s: calls=%d %+v %v", name, calls.Load(), repos[0], err)
		}
	}
}

func TestGHFailureDoesNotSinkTheRest(t *testing.T) {
	rn, _ := ghRepos("https://github.com/o/r", "main", func(runner.Request) (runner.Result, error) {
		return runner.Result{ExitCode: 4, Stderr: []byte("gh auth login")}, nil
	})
	repos, err := status.Build(context.Background(), dirs("a", "b"), status.Options{Runner: rn, GitHubHost: "github.com"})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range repos {
		if r.GitHub.Status != "gh_unauthenticated" || len(r.Errors) != 1 || r.Errors[0].Code != "gh_unauthenticated" || r.Branch == nil {
			t.Errorf("%+v", r)
		}
	}
	// Son errores de GitHub, no de git: el repo cuenta como leído, el resultado es parcial.
	if ok, failed := status.Counts(repos); ok != 2 || failed != 0 {
		t.Errorf("counts %d %d", ok, failed)
	}
	if !status.PartialGitHub(repos) {
		t.Error("PartialGitHub debería ser true")
	}
	if status.PartialGitHub([]report.Repo{{Errors: []report.RepoError{}}}) {
		t.Error("sin errores no es parcial")
	}
}
