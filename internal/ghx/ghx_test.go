package ghx_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/AdrianMP-02/proy/internal/ghx"
	"github.com/AdrianMP-02/proy/internal/report"
	"github.com/AdrianMP-02/proy/internal/runner"
)

func rm(owner, repo string) *report.Remote {
	return &report.Remote{Name: "origin", Host: "github.com", Owner: owner, Repo: repo}
}

// ghFake responde a `gh pr list` con la salida dada y cuenta las llamadas.
type ghFake struct {
	runner.Fake
	mu    sync.Mutex
	n     int
	reqs  []runner.Request
	res   runner.Result
	err   error
	perRq func(runner.Request) (runner.Result, error)
}

func newFake(res runner.Result, err error) *ghFake {
	f := &ghFake{res: res, err: err}
	f.Fallback = func(req runner.Request) (runner.Result, error) {
		f.mu.Lock()
		f.n++
		f.reqs = append(f.reqs, req)
		f.mu.Unlock()
		if f.perRq != nil {
			return f.perRq(req)
		}
		return f.res, f.err
	}
	return f
}

func out(s string) runner.Result { return runner.Result{Stdout: []byte(s)} }

func pr(n int, head, base string) string {
	return fmt.Sprintf(`{"number":%d,"title":"t%d","url":"https://github.com/o/r/pull/%d","state":"OPEN","isDraft":false,`+
		`"headRefName":%q,"baseRefName":%q,"isCrossRepository":false,"reviewDecision":"","statusCheckRollup":[],"updatedAt":"2026-12-05T09:00:00Z"}`,
		n, n, n, head, base)
}

func list(prs ...string) string { return "[" + strings.Join(prs, ",") + "]" }

func TestListInvocationIsTheFixedOne(t *testing.T) {
	f := newFake(out("[]"), nil)
	res := ghx.New(f, "github.com").PullRequests(context.Background(), rm("o", "r"))
	if res.Status != "ok" || res.Err != nil || len(res.PRs) != 0 || res.PRs == nil {
		t.Fatalf("%+v", res)
	}
	if len(f.reqs) != 1 {
		t.Fatalf("llamadas: %d", len(f.reqs))
	}
	got := strings.Join(f.reqs[0].Args, " ")
	want := "pr list -R github.com/o/r --state open --json number,title,url,state,isDraft,headRefName,baseRefName,isCrossRepository,reviewDecision,statusCheckRollup,updatedAt --limit 200"
	if f.reqs[0].Tool != runner.GH || got != want || f.reqs[0].Dir != "" {
		t.Errorf("invocación: %s %q dir=%q", f.reqs[0].Tool, got, f.reqs[0].Dir)
	}
}

func TestStackOfThreeAndRoots(t *testing.T) {
	f := newFake(out(list(pr(43, "c", "b"), pr(41, "a", "main"), pr(42, "b", "a"), pr(50, "solo", "main"))), nil)
	res := ghx.New(f, "github.com").PullRequests(context.Background(), rm("o", "r"))
	if res.Status != "ok" || len(res.PRs) != 4 {
		t.Fatalf("%+v", res)
	}
	want := map[int]int{43: 42, 42: 41} // 41 y 50 no están apilados
	for _, p := range res.PRs {
		w, stacked := want[p.Number]
		if stacked != (p.StackedOn != nil) || (stacked && *p.StackedOn != w) {
			t.Errorf("PR %d stacked_on=%v quiero %v", p.Number, p.StackedOn, w)
		}
	}
	for i := 1; i < len(res.PRs); i++ {
		if res.PRs[i-1].Number >= res.PRs[i].Number {
			t.Errorf("prs no ordenados por number: %v", res.PRs)
		}
	}
}

func TestCycleDoesNotHang(t *testing.T) {
	// A (head a, base b) y B (head b, base a): se apilan mutuamente; y un PR
	// con base = su propia rama de cabeza no se apila sobre sí mismo.
	f := newFake(out(list(pr(1, "a", "b"), pr(2, "b", "a"), pr(3, "z", "z"))), nil)
	res := ghx.New(f, "github.com").PullRequests(context.Background(), rm("o", "r"))
	if res.Status != "ok" {
		t.Fatalf("%+v", res)
	}
	by := map[int]*int{}
	for _, p := range res.PRs {
		by[p.Number] = p.StackedOn
	}
	if by[1] == nil || *by[1] != 2 || by[2] == nil || *by[2] != 1 || by[3] != nil {
		t.Errorf("%v %v %v", by[1], by[2], by[3])
	}
	if n, cyc := report.StackInfo(res.PRs); !cyc || n < 1 {
		t.Errorf("StackInfo = %d %v", n, cyc)
	}
}

func TestSharedHeadPicksLowestNumberAndForkCannotBeBase(t *testing.T) {
	fork := `{"number":5,"title":"f","url":"","state":"OPEN","isDraft":false,"headRefName":"feat","baseRefName":"main","isCrossRepository":true,"reviewDecision":"","statusCheckRollup":[],"updatedAt":"2026-12-05T09:00:00Z"}`
	f := newFake(out(list(pr(9, "feat", "main"), pr(7, "feat", "develop"), fork, pr(10, "x", "feat"))), nil)
	res := ghx.New(f, "github.com").PullRequests(context.Background(), rm("o", "r"))
	for _, p := range res.PRs {
		if p.Number == 10 && (p.StackedOn == nil || *p.StackedOn != 7) {
			t.Errorf("el PR 10 debe apilarse sobre el 7 (menor número, no el del fork): %v", p.StackedOn)
		}
	}
	// El PR 5 es de un fork: su rama «feat» no es la rama base de nadie (si lo
	// fuera, el menor número sería 5 y no 7).
	cur := ghx.CurrentPR(res.PRs, strPtr("feat"))
	if cur == nil || *cur != 7 {
		t.Errorf("CurrentPR = %v", cur)
	}
	if ghx.CurrentPR(res.PRs, nil) != nil || ghx.CurrentPR(res.PRs, strPtr("nada")) != nil {
		t.Error("CurrentPR debe ser nil sin rama o sin PR")
	}
}

func strPtr(s string) *string { return &s }

func TestFieldMapping(t *testing.T) {
	doc := `[
	 {"number":1,"title":"a","url":"https://github.com/O/R/pull/1","state":"OPEN","isDraft":true,"headRefName":"h","baseRefName":"main","isCrossRepository":false,"reviewDecision":"CHANGES_REQUESTED",
	  "statusCheckRollup":[{"__typename":"CheckRun","status":"COMPLETED","conclusion":"SUCCESS"},{"__typename":"CheckRun","status":"COMPLETED","conclusion":"FAILURE"}],"updatedAt":"2026-12-05T11:00:00+02:00"},
	 {"number":2,"title":"b","url":"https://evil.example/x","state":"OPEN","isDraft":false,"headRefName":"h2","baseRefName":"main","isCrossRepository":false,"reviewDecision":"APPROVED",
	  "statusCheckRollup":[{"__typename":"CheckRun","status":"IN_PROGRESS","conclusion":""}],"updatedAt":"2026-12-05T09:00:00Z"},
	 {"number":3,"title":"c","url":"","state":"OPEN","isDraft":false,"headRefName":"h3","baseRefName":"main","isCrossRepository":false,"reviewDecision":"REVIEW_REQUIRED",
	  "statusCheckRollup":[{"__typename":"StatusContext","state":"SUCCESS"},{"__typename":"CheckRun","status":"COMPLETED","conclusion":"SKIPPED"}],"updatedAt":"2026-12-05T09:00:00Z"},
	 {"number":4,"title":"d","url":"","state":"OPEN","isDraft":false,"headRefName":"h4","baseRefName":"main","isCrossRepository":false,"reviewDecision":"ALGO_NUEVO",
	  "statusCheckRollup":[{"__typename":"StatusContext","state":"ERROR"}],"updatedAt":"2026-12-05T09:00:00Z"},
	 {"number":6,"title":"e","url":"","state":"OPEN","isDraft":false,"headRefName":"h6","baseRefName":"main","isCrossRepository":false,"reviewDecision":"",
	  "statusCheckRollup":[{"__typename":"StatusContext","state":"PENDING"}],"updatedAt":"2026-12-05T09:00:00Z"}
	]`
	res := ghx.New(newFake(out(doc), nil), "github.com").PullRequests(context.Background(), rm("o", "r"))
	if res.Status != "ok" || len(res.PRs) != 5 {
		t.Fatalf("%+v", res)
	}
	p := res.PRs
	if p[0].Checks != "failing" || !p[0].IsDraft || *p[0].ReviewDecision != "changes_requested" || p[0].UpdatedAt != "2026-12-05T09:00:00Z" || p[0].State != "open" {
		t.Errorf("p1 %+v", p[0])
	}
	if p[0].URL != "https://github.com/O/R/pull/1" { // coincide sin distinguir mayúsculas
		t.Errorf("url %q", p[0].URL)
	}
	if p[1].Checks != "pending" || *p[1].ReviewDecision != "approved" || p[1].URL != "https://github.com/o/r/pull/2" {
		t.Errorf("p2 %+v", p[1])
	}
	if p[2].Checks != "passing" || *p[2].ReviewDecision != "review_required" || p[2].URL != "https://github.com/o/r/pull/3" {
		t.Errorf("p3 %+v", p[2])
	}
	if p[3].Checks != "failing" || p[3].ReviewDecision != nil || p[3].Relation != nil {
		t.Errorf("p4 %+v", p[3])
	}
	if p[4].Checks != "pending" {
		t.Errorf("p6 %+v", p[4])
	}
	if res2 := ghx.New(newFake(out(list(pr(1, "a", "b"))), nil), "github.com").PullRequests(context.Background(), rm("o", "r")); res2.PRs[0].Checks != "none" {
		t.Errorf("sin checks: %+v", res2.PRs[0])
	}
}

func TestUntrustedTextIsSanitized(t *testing.T) {
	title := "ev\\u001b]52;c;QUJD\\u0007il \\u202eexe.txt\\u2066 x\\u001b[31mred"
	doc := fmt.Sprintf(`[{"number":1,"title":"%s","url":"","state":"OPEN","isDraft":false,"headRefName":"fe\u001b[2Jat\u202e","baseRefName":"ma\u0007in","isCrossRepository":false,"reviewDecision":"","statusCheckRollup":[],"updatedAt":"2026-12-05T09:00:00Z"}]`, title)
	res := ghx.New(newFake(out(doc), nil), "github.com").PullRequests(context.Background(), rm("o", "r"))
	if res.Status != "ok" || len(res.PRs) != 1 {
		t.Fatalf("%+v", res)
	}
	p := res.PRs[0]
	for _, s := range []string{p.Title, p.HeadRef, p.BaseRef} {
		if report.TerminalSafe(s) != s || strings.ContainsAny(s, "\x1b\x07\u202e\u2066") {
			t.Errorf("texto sin sanear: %q", s)
		}
	}
	if p.Title != "evil exe.txt xred" || p.HeadRef != "feat" || p.BaseRef != "main" {
		t.Errorf("%q %q %q", p.Title, p.HeadRef, p.BaseRef)
	}
}

func TestLongTitleTruncated(t *testing.T) {
	doc := fmt.Sprintf(`[{"number":1,"title":%q,"url":"","state":"OPEN","isDraft":false,"headRefName":"a","baseRefName":"b","isCrossRepository":false,"reviewDecision":"","statusCheckRollup":[],"updatedAt":"2026-12-05T09:00:00Z"}]`, strings.Repeat("é", 5000))
	res := ghx.New(newFake(out(doc), nil), "github.com").PullRequests(context.Background(), rm("o", "r"))
	if n := len([]rune(res.PRs[0].Title)); n != 257 {
		t.Errorf("título de %d runas", n)
	}
}

func TestMalformedOutputs(t *testing.T) {
	good := pr(1, "a", "b")
	cases := map[string]string{
		"no json":        "<html>nope</html>",
		"vacío":          "",
		"objeto":         `{"number":1}`,
		"truncado":       `[{"number":1,"title":"x"`,
		"datos tras":     "[]" + "garbage",
		"dos arrays":     "[][]",
		"número cero":    strings.Replace(list(good), `"number":1`, `"number":0`, 1),
		"duplicado":      list(good, good),
		"estado raro":    strings.Replace(list(good), `"OPEN"`, `"WAT"`, 1),
		"fecha rota":     strings.Replace(list(good), `2026-12-05T09:00:00Z`, `ayer`, 1),
		"rama vacía":     strings.Replace(list(good), `"headRefName":"a"`, `"headRefName":""`, 1),
		"tipo erróneo":   strings.Replace(list(good), `"number":1`, `"number":"uno"`, 1),
		"demasiados PRs": "[" + strings.Repeat(good+",", ghx.PRLimit) + good + "]",
	}
	for name, doc := range cases {
		res := ghx.New(newFake(out(doc), nil), "github.com").PullRequests(context.Background(), rm("o", "r"))
		if res.Status != "error" || res.Err == nil || res.Err.Code != ghx.CodeMalformed || len(res.PRs) != 0 || res.PRs == nil {
			t.Errorf("%s: %+v", name, res)
		}
		if res.Err != nil && strings.Contains(res.Err.Message, "html") {
			t.Errorf("%s: el mensaje copia la salida de gh: %q", name, res.Err.Message)
		}
	}
}

func TestLimitReachedIsFlagged(t *testing.T) {
	var prs []string
	for i := 1; i <= ghx.PRLimit; i++ {
		prs = append(prs, pr(i, fmt.Sprintf("b%d", i), "main"))
	}
	res := ghx.New(newFake(out(list(prs...)), nil), "github.com").PullRequests(context.Background(), rm("o", "r"))
	if res.Status != "ok" || len(res.PRs) != ghx.PRLimit || res.Err == nil || !strings.Contains(res.Err.Message, "limit") {
		t.Errorf("%s %d %+v", res.Status, len(res.PRs), res.Err)
	}
}

func TestFailureClassification(t *testing.T) {
	fail := func(code int, stderr string) runner.Result {
		return runner.Result{ExitCode: code, Stderr: []byte(stderr)}
	}
	cases := []struct {
		name         string
		res          runner.Result
		err          error
		status, code string
	}{
		{"sin sesión (exit 4)", fail(4, "To get started with GitHub CLI, please run:  gh auth login\n"), nil, "gh_unauthenticated", ghx.CodeUnauthenticated},
		{"token malo", fail(1, "HTTP 401: Bad credentials (https://api.github.com/graphql)\n"), nil, "gh_unauthenticated", ghx.CodeUnauthenticated},
		{"rate limit", fail(1, "HTTP 403: API rate limit exceeded for user ID 1.\n"), nil, "rate_limited", ghx.CodeRateLimited},
		{"rate limit secundario", fail(1, "GraphQL: You have exceeded a secondary rate limit"), nil, "rate_limited", ghx.CodeRateLimited},
		{"sin red", fail(1, "error connecting to api.github.com\ncheck your internet connection"), nil, "offline", ghx.CodeNetwork},
		{"dns", fail(1, "Get \"https://api.github.com\": dial tcp: lookup api.github.com: no such host"), nil, "offline", ghx.CodeNetwork},
		{"repo inexistente", fail(1, "GraphQL: Could not resolve to a Repository with the name 'o/r'. (repository)"), nil, "error", ghx.CodeError},
		{"otro", fail(1, "boom ghp_abcdefghijklmnopqrstuvwxyz0123456789 /home/u/x"), nil, "error", ghx.CodeError},
		{"sin gh", runner.Result{}, fmt.Errorf("%w: gh", runner.ErrToolMissing), "gh_missing", ghx.CodeMissing},
		{"timeout", runner.Result{}, fmt.Errorf("%w after 1s", runner.ErrTimeout), "error", ghx.CodeTimeout},
		{"salida enorme", runner.Result{}, runner.ErrOutputLimit, "error", ghx.CodeOutputLimit},
		{"no arranca", runner.Result{}, errors.New("fork/exec /home/u/secret: boom"), "error", ghx.CodeError},
	}
	for _, c := range cases {
		res := ghx.New(newFake(c.res, c.err), "github.com").PullRequests(context.Background(), rm("o", "r"))
		if res.Status != c.status || res.Err == nil || res.Err.Code != c.code || len(res.PRs) != 0 || res.PRs == nil {
			t.Errorf("%s: %+v err=%+v", c.name, res, res.Err)
			continue
		}
		if !ghx.IsErrorCode(res.Err.Code) {
			t.Errorf("%s: código sin prefijo gh_", c.name)
		}
		if strings.Contains(res.Err.Message, "ghp_") || strings.Contains(res.Err.Message, "/home/") || strings.Contains(res.Err.Message, "api.github.com") {
			t.Errorf("%s: el mensaje copia stderr: %q", c.name, res.Err.Message)
		}
	}
}

func TestNotGitHubNeverCallsGH(t *testing.T) {
	f := newFake(out("[]"), nil)
	c := ghx.New(f, "github.com")
	for _, r := range []*report.Remote{
		nil,
		{Name: "origin", Host: "evil.example", Owner: "o", Repo: "r"},
		{Name: "origin", Host: "github.com.evil.example", Owner: "o", Repo: "r"},
		{Name: "origin", Host: "gitlab.com", Owner: "grp/sub", Repo: "r"},
		{Name: "origin", Host: "github.com", Owner: "grp/sub", Repo: "r"}, // no es un slug de GitHub
		{Name: "origin", Host: "github.com", Owner: "-o", Repo: "r"},
		{Name: "origin", Host: "github.com", Owner: "o", Repo: "r r"},
	} {
		res := c.PullRequests(context.Background(), r)
		if res.Status != "not_github" || res.Err != nil || res.PRs == nil {
			t.Errorf("%+v -> %+v", r, res)
		}
	}
	if len(f.reqs) != 0 {
		t.Errorf("gh invocado: %v", f.reqs)
	}
}

func TestConfiguredHostIsAllowed(t *testing.T) {
	f := newFake(out("[]"), nil)
	c := ghx.New(f, "GHE.example.com")
	res := c.PullRequests(context.Background(), &report.Remote{Name: "origin", Host: "ghe.example.com", Owner: "o", Repo: "r"})
	if res.Status != "ok" || strings.Join(f.reqs[0].Args[2:4], " ") != "-R ghe.example.com/o/r" {
		t.Errorf("%+v %v", res, f.reqs)
	}
	if res := c.PullRequests(context.Background(), rm("o", "r")); res.Status != "not_github" {
		t.Errorf("github.com no es el host configurado: %+v", res)
	}
}

func TestCacheAndDedupAcrossPathsAndConcurrency(t *testing.T) {
	f := newFake(out(list(pr(1, "a", "main"))), nil)
	c := ghx.New(f, "github.com")
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := rm("Owner", "Repo")
			if i%2 == 1 {
				r = rm("owner", "repo") // GitHub no distingue mayúsculas
			}
			res := c.PullRequests(context.Background(), r)
			if res.Status != "ok" || len(res.PRs) != 1 {
				t.Errorf("%+v", res)
			}
			res.PRs[0].Title = "mutado" // cada llamador recibe su copia
		}()
	}
	wg.Wait()
	if len(f.reqs) != 1 || c.Calls() != 1 {
		t.Errorf("gh invocado %d veces (%d en caché)", len(f.reqs), c.Calls())
	}
	if res := c.PullRequests(context.Background(), rm("owner", "repo")); res.PRs[0].Title != "t1" {
		t.Errorf("la caché compartió memoria: %q", res.PRs[0].Title)
	}
	// Otro repo: otra consulta.
	c.PullRequests(context.Background(), rm("owner", "other"))
	if len(f.reqs) != 2 {
		t.Errorf("llamadas: %d", len(f.reqs))
	}
}

func TestFailureIsCachedToo(t *testing.T) {
	f := newFake(runner.Result{ExitCode: 4, Stderr: []byte("gh auth login")}, nil)
	c := ghx.New(f, "github.com")
	for range 3 {
		if res := c.PullRequests(context.Background(), rm("o", "r")); res.Status != "gh_unauthenticated" {
			t.Fatalf("%+v", res)
		}
	}
	if len(f.reqs) != 1 {
		t.Errorf("reintentos: %d", len(f.reqs))
	}
}

func TestRealRunnerRejectsNothingWeSend(t *testing.T) {
	// Los argumentos de ghx pasan la lista blanca de Runner (T21).
	req := runner.Request{Tool: runner.GH, Args: []string{
		"pr", "list", "-R", "github.com/o/r", "--state", "open",
		"--json", "number,title,url,state,isDraft,headRefName,baseRefName,isCrossRepository,reviewDecision,statusCheckRollup,updatedAt", "--limit", "200",
	}}
	if err := runner.Validate(req); err != nil {
		t.Fatal(err)
	}
}
