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
	res := ghx.New(f, "github.com", nil).PullRequests(context.Background(), rm("o", "r"))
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
	res := ghx.New(f, "github.com", nil).PullRequests(context.Background(), rm("o", "r"))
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
	res := ghx.New(f, "github.com", nil).PullRequests(context.Background(), rm("o", "r"))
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
	res := ghx.New(f, "github.com", nil).PullRequests(context.Background(), rm("o", "r"))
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
	res := ghx.New(newFake(out(doc), nil), "github.com", nil).PullRequests(context.Background(), rm("o", "r"))
	if res.Status != "ok" || len(res.PRs) != 5 {
		t.Fatalf("%+v", res)
	}
	p := res.PRs
	if p[0].Checks != "failing" || !p[0].IsDraft || *p[0].ReviewDecision != "changes_requested" || p[0].UpdatedAt != "2026-12-05T09:00:00Z" || p[0].State != "open" {
		t.Errorf("p1 %+v", p[0])
	}
	if p[0].URL != "https://github.com/o/r/pull/1" { // siempre reconstruida, nunca la de gh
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
	if res2 := ghx.New(newFake(out(list(pr(1, "a", "b"))), nil), "github.com", nil).PullRequests(context.Background(), rm("o", "r")); res2.PRs[0].Checks != "none" {
		t.Errorf("sin checks: %+v", res2.PRs[0])
	}
}

func TestUntrustedTextIsSanitized(t *testing.T) {
	title := "ev\\u001b]52;c;QUJD\\u0007il \\u202eexe.txt\\u2066 x\\u001b[31mred"
	doc := fmt.Sprintf(`[{"number":1,"title":"%s","url":"","state":"OPEN","isDraft":false,"headRefName":"fe\u001b[2Jat\u202e","baseRefName":"ma\u0007in","isCrossRepository":false,"reviewDecision":"","statusCheckRollup":[],"updatedAt":"2026-12-05T09:00:00Z"}]`, title)
	res := ghx.New(newFake(out(doc), nil), "github.com", nil).PullRequests(context.Background(), rm("o", "r"))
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
	res := ghx.New(newFake(out(doc), nil), "github.com", nil).PullRequests(context.Background(), rm("o", "r"))
	if n := len([]rune(res.PRs[0].Title)); n != 257 {
		t.Errorf("título de %d runas", n)
	}
}

func TestMalformedOutputs(t *testing.T) {
	good := pr(1, "a", "b")
	// Respuesta rota entera: se descarta todo.
	whole := map[string]string{
		"no json":        "<html>nope</html>",
		"vacío":          "",
		"objeto":         `{"number":1}`,
		"truncado":       `[{"number":1,"title":"x"`,
		"datos tras":     "[]" + "garbage",
		"dos arrays":     "[][]",
		"demasiados PRs": "[" + strings.Repeat(good+",", ghx.PRLimit) + good + "]",
	}
	for name, doc := range whole {
		res := ghx.New(newFake(out(doc), nil), "github.com", nil).PullRequests(context.Background(), rm("o", "r"))
		if res.Status != "error" || res.Err == nil || res.Err.Code != ghx.CodeMalformed || len(res.PRs) != 0 || res.PRs == nil {
			t.Errorf("%s: %+v", name, res)
		}
		if res.Err != nil && strings.Contains(res.Err.Message, "html") {
			t.Errorf("%s: el mensaje copia la salida de gh: %q", name, res.Err.Message)
		}
	}
	// Un PR malformado se omite: el estado sigue ok y hay error parcial gh_malformed.
	bad := map[string]string{
		"número cero":  strings.Replace(pr(2, "a", "b"), `"number":2`, `"number":0`, 1),
		"duplicado":    good,
		"estado raro":  strings.Replace(pr(2, "a", "b"), `"OPEN"`, `"WAT"`, 1),
		"fecha rota":   strings.Replace(pr(2, "a", "b"), `2026-12-05T09:00:00Z`, `ayer`, 1),
		"rama vacía":   strings.Replace(pr(2, "a", "b"), `"headRefName":"a"`, `"headRefName":""`, 1),
		"rama null":    strings.Replace(pr(2, "a", "b"), `"baseRefName":"b"`, `"baseRefName":null`, 1),
		"tipo erróneo": strings.Replace(pr(2, "a", "b"), `"number":2`, `"number":"dos"`, 1),
		"no es objeto": `"texto"`,
		"muchos checks": strings.Replace(pr(2, "a", "b"), `"statusCheckRollup":[]`,
			`"statusCheckRollup":[`+strings.TrimSuffix(strings.Repeat(`{"status":"COMPLETED","conclusion":"SUCCESS"},`, 1001), ",")+`]`, 1),
	}
	for name, badPR := range bad {
		res := ghx.New(newFake(out(list(good, badPR, pr(3, "c", "main"))), nil), "github.com", nil).PullRequests(context.Background(), rm("o", "r"))
		if res.Status != "ok" || len(res.PRs) != 2 || res.PRs[0].Number != 1 || res.PRs[1].Number != 3 {
			t.Errorf("%s: %+v", name, res)
			continue
		}
		if res.Err == nil || res.Err.Code != ghx.CodeMalformed || !strings.Contains(res.Err.Message, "1 malformed PR(s)") {
			t.Errorf("%s: err=%+v", name, res.Err)
		}
	}
}

func TestLongLivedBranchesAreNotStackBases(t *testing.T) {
	long := []string{"main", "develop", "release/*"}
	// gitflow: develop->main (1), feature->develop (2), feature2->release/1.0 (4), release/1.0->main (3).
	flow := list(pr(1, "develop", "main"), pr(2, "feature", "develop"), pr(3, "release/1.0", "main"), pr(4, "feature2", "release/1.0"))
	res := ghx.New(newFake(out(flow), nil), "github.com", long).PullRequests(context.Background(), rm("o", "r"))
	for _, p := range res.PRs {
		if p.StackedOn != nil {
			t.Errorf("PR %d no debe estar apilado: %d", p.Number, *p.StackedOn)
		}
	}
	// Sin la lista, sí lo estarían (comportamiento anterior).
	res = ghx.New(newFake(out(flow), nil), "github.com", nil).PullRequests(context.Background(), rm("o", "r"))
	if res.PRs[1].StackedOn == nil || *res.PRs[1].StackedOn != 1 {
		t.Errorf("sin lista el PR 2 se apila sobre el 1: %v", res.PRs[1].StackedOn)
	}
	// Pila real: feat-a -> main, feat-b -> feat-a.
	res = ghx.New(newFake(out(list(pr(10, "feat-a", "main"), pr(11, "feat-b", "feat-a"))), nil), "github.com", long).PullRequests(context.Background(), rm("o", "r"))
	if res.PRs[0].StackedOn != nil || res.PRs[1].StackedOn == nil || *res.PRs[1].StackedOn != 10 {
		t.Errorf("pila real: %+v", res.PRs)
	}
	if !ghx.IsLongLived("hotfix/x", []string{"hotfix/*"}) || ghx.IsLongLived("feat/x", []string{"main", "hotfix/*"}) || ghx.IsLongLived("x", []string{"[bad"}) {
		t.Error("IsLongLived")
	}
}

func TestLimitReachedIsFlagged(t *testing.T) {
	var prs []string
	for i := 1; i <= ghx.PRLimit; i++ {
		prs = append(prs, pr(i, fmt.Sprintf("b%d", i), "main"))
	}
	res := ghx.New(newFake(out(list(prs...)), nil), "github.com", nil).PullRequests(context.Background(), rm("o", "r"))
	if res.Status != "ok" || len(res.PRs) != ghx.PRLimit || res.Err == nil || res.Err.Code != ghx.CodeTruncated || !strings.Contains(res.Err.Message, "limit") {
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
		{"otro", fail(1, "boom ghp"+"_"+strings.Repeat("abcdefghi", 4)+" /home/u/x"), nil, "error", ghx.CodeError},
		{"repo llamado gh_token", fail(1, "GraphQL: Could not resolve to a Repository with the name 'o/gh_token'. (repository)"), nil, "error", ghx.CodeError},
		{"404 con gh_token", fail(1, "HTTP 404: Not Found (https://api.github.com/repos/o/gh_token)"), nil, "error", ghx.CodeError},
		{"sin gh", runner.Result{}, fmt.Errorf("%w: gh", runner.ErrToolMissing), "gh_missing", ghx.CodeMissing},
		{"timeout", runner.Result{}, fmt.Errorf("%w after 1s", runner.ErrTimeout), "error", ghx.CodeTimeout},
		{"salida enorme", runner.Result{}, runner.ErrOutputLimit, "error", ghx.CodeOutputLimit},
		{"no arranca", runner.Result{}, errors.New("fork/exec /home/u/secret: boom"), "error", ghx.CodeError},
	}
	for _, c := range cases {
		res := ghx.New(newFake(c.res, c.err), "github.com", nil).PullRequests(context.Background(), rm("o", "r"))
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
	c := ghx.New(f, "github.com", nil)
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
	c := ghx.New(f, "GHE.example.com", nil)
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
	c := ghx.New(f, "github.com", nil)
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
	c := ghx.New(f, "github.com", nil)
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

const notFoundMsg = `GitHub returned "not found" for %s: it may not exist or may have been renamed (check "git remote -v"), or this gh login may lack access to it (check "gh auth status")`

func TestNotFoundMessageIsActionable(t *testing.T) {
	stderrs := map[string]string{
		"http 404":     "HTTP 404: Not Found (https://api.github.com/repos/x/y)",
		"graphql 404":  "GraphQL: Could not resolve to a Repository with the name 'x/y'. (repository)",
		"con ghp":      "HTTP 404: Not Found ghp" + "_" + strings.Repeat("abcdefghi", 4),
		"minusculas":   "http 404",
		"sin contexto": "Could not resolve to a Repository",
	}
	for name, stderr := range stderrs {
		res := ghx.New(newFake(runner.Result{ExitCode: 1, Stderr: []byte(stderr)}, nil), "github.com", nil).
			PullRequests(context.Background(), rm("o", "r"))
		if res.Status != ghx.StatusError || res.Err == nil || res.Err.Code != ghx.CodeError {
			t.Errorf("%s: estado o código cambiados: %+v err=%+v", name, res, res.Err)
			continue
		}
		if want := fmt.Sprintf(notFoundMsg, "o/r"); res.Err.Message != want {
			t.Errorf("%s: mensaje\n got: %q\nwant: %q", name, res.Err.Message, want)
		}
	}
}

func TestClassifySlugValidation(t *testing.T) {
	cases := []struct {
		owner, repo, want string
	}{
		{"o", "r", "o/r"},
		{"My-Org", "my.repo_1-x", "My-Org/my.repo_1-x"},
		{"o/x", "r", "this repository"},
		{"o", "r/x", "this repository"},
		{"u:SECRET@o", "r", "this repository"},
		{"o", "r\x1b[31m", "this repository"},
		{"o", "r\n", "this repository"},
		{"", "r", "this repository"},
		{"o", "", "this repository"},
		{"o", ".", "this repository"},
		{"o", "..", "this repository"},
		{strings.Repeat("a", 40), "r", "this repository"},
		{"o", strings.Repeat("r", 101), "this repository"},
	}
	for _, c := range cases {
		res := ghx.ClassifyFailure(runner.Result{ExitCode: 1, Stderr: []byte("HTTP 404")}, c.owner, c.repo)
		if want := fmt.Sprintf(notFoundMsg, c.want); res.Err == nil || res.Err.Message != want {
			t.Errorf("%q/%q: got %+v want %q", c.owner, c.repo, res.Err, want)
		}
	}
}

func TestFailureBranchOrderKeepsCauses(t *testing.T) {
	cases := []struct {
		name, stderr string
		exit         int
		status, code string
	}{
		{"rate limit con 403 y 404", "HTTP 403: API rate limit exceeded; HTTP 404", 1, ghx.StatusRateLimited, ghx.CodeRateLimited},
		{"401", "HTTP 401: Bad credentials", 1, ghx.StatusGHUnauthenticated, ghx.CodeUnauthenticated},
		{"red", "dial tcp: lookup api.github.com: no such host", 1, ghx.StatusOffline, ghx.CodeNetwork},
	}
	for _, c := range cases {
		res := ghx.ClassifyFailure(runner.Result{ExitCode: c.exit, Stderr: []byte(c.stderr)}, "o", "r")
		if res.Status != c.status || res.Err == nil || res.Err.Code != c.code {
			t.Errorf("%s: %+v err=%+v", c.name, res, res.Err)
		}
		if res.Err != nil && strings.Contains(res.Err.Message, "not found") {
			t.Errorf("%s: cae en not found: %q", c.name, res.Err.Message)
		}
	}
}

func TestGeneric403KeepsGhFailed(t *testing.T) {
	res := ghx.ClassifyFailure(runner.Result{ExitCode: 1, Stderr: []byte("HTTP 403: Forbidden (https://api.github.com/x)")}, "o", "r")
	if res.Status != ghx.StatusError || res.Err == nil || res.Err.Code != ghx.CodeError || res.Err.Message != "gh failed (exit 1)" {
		t.Errorf("403 genérico cambió: %+v err=%+v", res, res.Err)
	}
}

const ssoMsg = `GitHub denied access to %s: the organisation requires SSO authorisation for this token (check "gh auth status")`

func TestSAMLForbiddenGivesSSOMessage(t *testing.T) {
	token := "ghp" + "_" + strings.Repeat("abcdefghi", 4)
	cases := map[string]string{
		"saml":                   "HTTP 403: Resource protected by organization SAML enforcement. You must grant your OAuth token access to this organization.",
		"sso":                    "HTTP 403: Forbidden. Authorize this token for SSO at https://github.com/orgs/o/sso " + token,
		"saml y texto de 404":    "HTTP 403: SAML enforcement; Could not resolve to a Repository; HTTP 404",
		"saml con repo en texto": "HTTP 403: SAML enforcement for repos/o/r (HTTP 404 Not Found)",
	}
	for name, stderr := range cases {
		res := ghx.ClassifyFailure(runner.Result{ExitCode: 1, Stderr: []byte(stderr)}, "o", "r")
		if res.Status != ghx.StatusError || res.Err == nil || res.Err.Code != ghx.CodeError {
			t.Errorf("%s: estado o código: %+v err=%+v", name, res, res.Err)
			continue
		}
		if want := fmt.Sprintf(ssoMsg, "o/r"); res.Err.Message != want {
			t.Errorf("%s:\n got %q\nwant %q", name, res.Err.Message, want)
		}
	}
	res := ghx.ClassifyFailure(runner.Result{ExitCode: 1, Stderr: []byte("HTTP 403: SAML")}, "o/x", "r")
	if want := fmt.Sprintf(ssoMsg, "this repository"); res.Err.Message != want {
		t.Errorf("slug inválido: %q", res.Err.Message)
	}
}

func TestSAMLRateLimitStillWins(t *testing.T) {
	res := ghx.ClassifyFailure(runner.Result{ExitCode: 1, Stderr: []byte("HTTP 403: API rate limit exceeded; SAML SSO")}, "o", "r")
	if res.Status != ghx.StatusRateLimited || res.Err.Code != ghx.CodeRateLimited {
		t.Errorf("rate limit debe ir antes: %+v", res.Err)
	}
}

func TestSAMLWithoutHTTP403GivesSSOMessage(t *testing.T) {
	// `gh pr list` usa GraphQL: el error no trae "HTTP 403".
	cases := map[string]string{
		"graphql saml":             "GraphQL: Resource protected by organization SAML enforcement. You must grant your OAuth token access to this organization. (repository)",
		"single sign-on":           "GraphQL: Authorize this token with single sign-on first",
		"saml sso":                 "error: saml sso required",
		"saml y could not resolve": "GraphQL: SAML enforcement; Could not resolve to a Repository with the name 'o/r'.",
		"rest 403 con saml":        "gh: Resource protected by organization SAML enforcement. (HTTP 403)",
		"403 con sso aislado":      "gh: forbidden, SSO required (HTTP 403)",
	}
	for name, stderr := range cases {
		res := ghx.ClassifyFailure(runner.Result{ExitCode: 1, Stderr: []byte(stderr)}, "o", "r")
		if res.Err == nil || res.Err.Code != ghx.CodeError || res.Err.Message != fmt.Sprintf(ssoMsg, "o/r") {
			t.Errorf("%s: %+v", name, res.Err)
		}
	}
}

func TestSAMLFalsePositivesAreNotSSO(t *testing.T) {
	for _, stderr := range []string{
		"HTTP 403: Forbidden (https://api.github.com/repos/o/sso-service)",
		"HTTP 403: Forbidden my-sso",
		"HTTP 403: Forbidden saml-tools",
		"HTTP 403: Forbidden (https://api.github.com/repos/o/sso-app)",
		"HTTP 403: Forbidden repos/o/sso-app",
		"HTTP 403: Forbidden repos/o/sso",
		"HTTP 403: assorted failures",
		"GraphQL: something with sso-service",
	} {
		res := ghx.ClassifyFailure(runner.Result{ExitCode: 1, Stderr: []byte(stderr)}, "o", "r")
		if res.Err == nil || res.Err.Message != "gh failed (exit 1)" {
			t.Errorf("%q: falso positivo: %+v", stderr, res.Err)
		}
	}
}

func TestSAMLRateLimitWinsWithoutHTTP403(t *testing.T) {
	res := ghx.ClassifyFailure(runner.Result{ExitCode: 1, Stderr: []byte("GraphQL: API rate limit exceeded; SAML enforcement")}, "o", "r")
	if res.Status != ghx.StatusRateLimited {
		t.Errorf("%+v", res.Err)
	}
}

func TestSAMLWordsAreNotSubstrings(t *testing.T) {
	// "sso" dentro de otra palabra (p. ej. "assorted") no es SSO.
	res := ghx.ClassifyFailure(runner.Result{ExitCode: 1, Stderr: []byte("HTTP 403: assorted failures")}, "o", "r")
	if res.Err.Message != "gh failed (exit 1)" {
		t.Errorf("403 genérico cambió: %q", res.Err.Message)
	}
}
