package doctor_test

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/AdrianMP-02/proy/internal/discover"
	"github.com/AdrianMP-02/proy/internal/doctor"
	"github.com/AdrianMP-02/proy/internal/report"
	"github.com/AdrianMP-02/proy/internal/runner"
	"github.com/AdrianMP-02/proy/internal/runner/gittest"
)

// Requisito duro: 0 falsos positivos en pilas. La base de un PR abierto no es
// huérfana aunque no tenga upstream ni PR propio, y las ramas de larga vida tampoco.
func TestOrphanStackHasNoFalsePositives(t *testing.T) {
	dir := newRepo(t)
	for _, b := range []string{"a", "b", "c", "base-only", "feat-z", "develop", "release/1.0", "hotfix/x", "dev"} {
		branchWithCommit(t, dir, b)
	}
	gh := &fakeGH{PRs: []pr{
		{Number: 1, Head: "a", Base: "main"},
		{Number: 2, Head: "b", Base: "a"},
		{Number: 3, Head: "c", Base: "b"},
		{Number: 4, Head: "feat-z", Base: "base-only"}, // base-only no tiene upstream ni PR propio
	}}
	res, _ := runDoctor(t, newRunner(t, gh), doctor.Options{}, dir)
	if got := subjects(res, doctor.CheckOrphan); len(got) != 0 {
		t.Fatalf("falsos positivos en una pila: %v\n%s", got, dump(res))
	}
	if c := checkRun(t, res, doctor.CheckOrphan); c.Status != "ran" || c.Reason != nil {
		t.Errorf("checks_run = %+v", c)
	}
}

func TestOrphanRules(t *testing.T) {
	dir := newRepo(t)
	for _, b := range []string{"lonely", "lonely2", "gone", "pushed", "merged-pr", "has-pr", "stack-base", "stack-head"} {
		branchWithCommit(t, dir, b)
	}
	// lonely: apunta al tip de main (ya integrada).
	gittest.Git(t, dir, "branch", "integrated", "main")
	// pushed: con upstream vivo.
	gittest.Git(t, dir, "update-ref", "refs/remotes/origin/pushed", "pushed")
	gittest.Git(t, dir, "branch", "--set-upstream-to=origin/pushed", "pushed")
	// gone: upstream configurado pero la rama remota ya no existe.
	gittest.Git(t, dir, "update-ref", "refs/remotes/origin/gone", "gone")
	gittest.Git(t, dir, "branch", "--set-upstream-to=origin/gone", "gone")
	gittest.Git(t, dir, "update-ref", "-d", "refs/remotes/origin/gone")

	gh := &fakeGH{PRs: []pr{
		{Number: 10, Head: "has-pr", Base: "main"},
		{Number: 11, Head: "stack-head", Base: "stack-base"},
		{Number: 12, Head: "merged-pr", Base: "main", Merged: "2026-12-01T12:00:00Z", HeadOID: revParse(t, dir, "merged-pr")},
	}}
	res, _ := runDoctor(t, newRunner(t, gh), doctor.Options{}, dir)
	want := []string{"gone", "integrated", "lonely", "lonely2"}
	got := subjects(res, doctor.CheckOrphan)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("huérfanas = %v, quiero %v\n%s", got, want, dump(res))
	}
	if f := find(t, res, doctor.CheckOrphan, "gone"); f.Evidence["reason"] != "upstream_gone" || evidenceBool(f, "merged_into_default") || f.Severity != "low" || f.FixHint != nil {
		t.Errorf("gone: %+v", f)
	}
	if f := find(t, res, doctor.CheckOrphan, "lonely"); f.Evidence["reason"] != "no_upstream" || evidenceBool(f, "merged_into_default") {
		t.Errorf("lonely: %+v", f)
	}
	if f := find(t, res, doctor.CheckOrphan, "integrated"); !evidenceBool(f, "merged_into_default") {
		t.Errorf("integrated debería estar fusionada en la rama por defecto: %+v", f)
	}
	// La rama por defecto nunca es huérfana.
	for _, s := range got {
		if s == "main" {
			t.Error("main marcada como huérfana")
		}
	}
}

// Sin origin/HEAD se usa main o master como rama por defecto.
func TestOrphanDefaultBranchWithoutOriginHEAD(t *testing.T) {
	dir := gittest.NewRepo(t)
	gittest.Git(t, dir, "remote", "add", "origin", originURL)
	gittest.Git(t, dir, "branch", "lonely", "main")
	res, _ := runDoctor(t, newRunner(t, &fakeGH{}), doctor.Options{}, dir)
	if got := subjects(res, doctor.CheckOrphan); !reflect.DeepEqual(got, []string{"lonely"}) {
		t.Fatalf("%v", got)
	}
	if f := find(t, res, doctor.CheckOrphan, "lonely"); !evidenceBool(f, "merged_into_default") {
		t.Errorf("merged_into_default debería usar main: %+v", f)
	}
}

type mergeMode struct {
	name  string
	merge func(t *testing.T, dir string)
}

// Índices de mergeModes con nombre, para no usar números mágicos.
const (
	mergeCommitMode = iota
	squashMode
)

var mergeModes = []mergeMode{
	{"merge-commit", func(t *testing.T, dir string) {
		gittest.Git(t, dir, "merge", "-q", "--no-ff", "-m", "merge", "feature")
	}},
	{"squash", func(t *testing.T, dir string) {
		gittest.Git(t, dir, "merge", "-q", "--squash", "feature")
		gittest.Git(t, dir, "commit", "-q", "-m", "squash")
	}},
	{"rebase", func(t *testing.T, dir string) { gittest.Git(t, dir, "cherry-pick", "feature") }},
}

// merged_pr_alive con merge commit, squash y rebase, con y sin commits
// posteriores al merge, con y sin la rama remota de base (git fetch).
func TestMergedPRAliveAllMergeModes(t *testing.T) {
	for _, m := range mergeModes {
		for _, ahead := range []bool{false, true} {
			for _, fetched := range []bool{true, false} {
				name := m.name + map[bool]string{true: "/ahead", false: "/clean"}[ahead] + map[bool]string{true: "/fetched", false: "/local-base"}[fetched]
				t.Run(name, func(t *testing.T) {
					dir := newRepo(t)
					head := branchWithCommit(t, dir, "feature")
					m.merge(t, dir)
					if fetched {
						gittest.Git(t, dir, "update-ref", "refs/remotes/origin/main", "main")
					}
					if ahead {
						gittest.Git(t, dir, "checkout", "-q", "feature")
						gittest.Write(t, dir, "later.txt", "later\n")
						gittest.Git(t, dir, "add", "-A")
						gittest.Git(t, dir, "commit", "-q", "-m", "after merge")
						gittest.Git(t, dir, "checkout", "-q", "main")
					}
					gh := &fakeGH{PRs: []pr{{Number: 38, Head: "feature", Base: "main", Merged: "2026-12-01T12:00:00Z", HeadOID: head}}}
					res, _ := runDoctor(t, newRunner(t, gh), doctor.Options{}, dir)
					f := find(t, res, doctor.CheckMergedAlive, "feature")
					if evidenceBool(f, "local_ahead_of_merge") != ahead || f.Evidence["pr_number"] != 38 || f.Evidence["merged_at"] != "2026-12-01T12:00:00Z" {
						t.Fatalf("evidence: %+v", f.Evidence)
					}
					if ahead {
						if f.Severity != "medium" || f.FixHint != nil {
							t.Errorf("con commits tras el merge: severity %s hint %v", f.Severity, f.FixHint)
						}
					} else {
						if f.Severity != "low" || f.FixHint == nil || *f.FixHint != "git branch -d -- 'feature'" {
							t.Errorf("sin commits tras el merge: severity %s hint %v", f.Severity, f.FixHint)
						}
					}
					// Con PR fusionado, la rama no es huérfana.
					if got := subjects(res, doctor.CheckOrphan); len(got) != 0 {
						t.Errorf("huérfanas: %v", got)
					}
				})
			}
		}
	}
}

// Si headRefOid no existe en el repo local (squash) y el tip no está en la
// base, no se puede demostrar que no haya trabajo: medium y sin fix_hint.
func TestMergedPRAliveUnknownHeadOIDIsSafe(t *testing.T) {
	dir := newRepo(t)
	branchWithCommit(t, dir, "feature")
	mergeModes[squashMode].merge(t, dir)
	gh := &fakeGH{PRs: []pr{{Number: 5, Head: "feature", Base: "main", Merged: "2026-12-01T12:00:00Z", HeadOID: strings.Repeat("ab", 20)}}}
	res, _ := runDoctor(t, newRunner(t, gh), doctor.Options{}, dir)
	if f := find(t, res, doctor.CheckMergedAlive, "feature"); f.Severity != "medium" || f.FixHint != nil {
		t.Errorf("%+v", f)
	}
}

func TestMergedPRAliveExclusions(t *testing.T) {
	dir := newRepo(t)
	oids := map[string]string{}
	for _, b := range []string{"base-of-open", "reused", "forked", "develop", "plain"} {
		oids[b] = branchWithCommit(t, dir, b)
	}
	const at = "2026-12-01T12:00:00Z"
	gh := &fakeGH{PRs: []pr{
		{Number: 1, Head: "base-of-open", Base: "main", Merged: at, HeadOID: oids["base-of-open"]},
		{Number: 2, Head: "feature-x", Base: "base-of-open"}, // la rama es base de un PR abierto
		{Number: 3, Head: "reused", Base: "main", Merged: at, HeadOID: oids["reused"]},
		{Number: 4, Head: "reused", Base: "main"}, // nombre reutilizado: PR abierto con la misma cabeza
		{Number: 5, Head: "forked", Base: "main", Merged: at, HeadOID: oids["forked"], Cross: true},
		{Number: 6, Head: "develop", Base: "main", Merged: at, HeadOID: oids["develop"]}, // develop -> main
		{Number: 7, Head: "main", Base: "x", Merged: at, HeadOID: oids["plain"], Cross: true},
		{Number: 8, Head: "plain", Base: "main", Merged: "2026-11-01T12:00:00Z", HeadOID: oids["plain"]},
		{Number: 9, Head: "plain", Base: "main", Merged: at, HeadOID: oids["plain"]}, // el más reciente gana
	}}
	res, _ := runDoctor(t, newRunner(t, gh), doctor.Options{}, dir)
	got := subjects(res, doctor.CheckMergedAlive)
	if !reflect.DeepEqual(got, []string{"plain"}) {
		t.Fatalf("merged_pr_alive = %v\n%s", got, dump(res))
	}
	if f := find(t, res, doctor.CheckMergedAlive, "plain"); f.Evidence["pr_number"] != 9 {
		t.Errorf("PR elegido: %v", f.Evidence["pr_number"])
	}
}

// Nombres de rama hostiles: nada se ejecuta; fix_hint null salvo nombres válidos.
func TestHostileBranchNamesNeverExecute(t *testing.T) {
	dir := newRepo(t)
	head := branchWithCommit(t, dir, "ok/branch")
	gittest.Git(t, dir, "merge", "-q", "--no-ff", "-m", "merge", "ok/branch") // git branch -d solo borra ramas integradas
	hostile := []string{"x$(touch${IFS}PWNED)", "-x", "a'b", `a"b`, "semi;touch;PWNED", "bt`touch,PWNED`", "--force"}
	var prs []pr
	prs = append(prs, pr{Number: 1, Head: "ok/branch", Base: "main", Merged: "2026-12-01T12:00:00Z", HeadOID: head})
	for i, name := range hostile {
		gittest.Git(t, dir, "update-ref", "refs/heads/"+name, head)
		prs = append(prs, pr{Number: 2 + i, Head: name, Base: "main", Merged: "2026-12-01T12:00:00Z", HeadOID: head})
	}
	res, _ := runDoctor(t, newRunner(t, &fakeGH{PRs: prs}), doctor.Options{}, dir)
	if got := len(subjects(res, doctor.CheckMergedAlive)); got != len(hostile)+1 {
		t.Fatalf("%d findings\n%s", got, dump(res))
	}
	for _, f := range res.Findings {
		if f.Check != doctor.CheckMergedAlive {
			continue
		}
		if f.Subject == "ok/branch" {
			if f.FixHint == nil || *f.FixHint != "git branch -d -- 'ok/branch'" {
				t.Errorf("hint válido: %v", f.FixHint)
			}
			gittest.Sh(t, dir, *f.FixHint) // la pista válida es ejecutable y segura
			continue
		}
		if f.FixHint != nil {
			t.Errorf("rama hostil %q con fix_hint %q", f.Subject, *f.FixHint)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "PWNED")); err == nil {
		t.Fatal("se ejecutó un comando inesperado")
	}
}

// Los PRs se piden con las dos formas permitidas, una vez por owner/repo.
func TestGHQueriesAreWhitelistedAndCached(t *testing.T) {
	a, b := newRepo(t), newRepo(t) // mismo origin
	gh := &fakeGH{}
	res, _ := runDoctor(t, newRunner(t, gh), doctor.Options{}, a, b)
	if c := checkRun(t, res, doctor.CheckOrphan); c.Status != "ran" {
		t.Fatal(dump(res))
	}
	var open, merged int
	for _, c := range gh.Calls() {
		switch {
		case strings.HasPrefix(c, "pr list -R github.com/o/r --state open"):
			open++
		case strings.HasPrefix(c, "pr list -R github.com/o/r --state merged") && strings.Contains(c, "headRefOid") && strings.Contains(c, "mergedAt"):
			merged++
		case strings.HasPrefix(c, "api "):
		default:
			t.Errorf("llamada inesperada: %s", c)
		}
	}
	if open != 1 || merged != 1 {
		t.Errorf("open=%d merged=%d, quiero 1 y 1: %v", open, merged, gh.Calls())
	}
}

func TestBranchChecksSkippedReasons(t *testing.T) {
	cases := []struct {
		name   string
		repo   func(t *testing.T) string
		opts   doctor.Options
		fail   func(runner.Request) *runner.Result
		reason string
	}{
		{"offline", newRepo, doctor.Options{Offline: true}, nil, "offline"},
		{"disabled", newRepo, doctor.Options{GitHubDisabled: true}, nil, "disabled"},
		{"no remote", func(t *testing.T) string { return gittest.NewRepo(t) }, doctor.Options{}, nil, "no GitHub remote"},
		{"unauthenticated", newRepo, doctor.Options{}, func(runner.Request) *runner.Result {
			return &runner.Result{ExitCode: 4, Stderr: []byte("To get started with GitHub CLI, please run:  gh auth login")}
		}, "unavailable"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := tc.repo(t)
			gittest.Git(t, dir, "branch", "lonely", "main")
			res, _ := runDoctor(t, newRunner(t, &fakeGH{Fail: tc.fail}), tc.opts, dir)
			for _, id := range []string{doctor.CheckOrphan, doctor.CheckMergedAlive} {
				c := checkRun(t, res, id)
				if c.Status != "skipped" || !strings.Contains(reasonOf(c), tc.reason) {
					t.Errorf("%s: %+v (%s)", id, c, reasonOf(c))
				}
			}
			if len(res.Findings) != 0 {
				t.Errorf("sin datos de PRs no debe haber findings (podrían ser falsos positivos): %s", dump(res))
			}
		})
	}
}

// Si falla la consulta de PRs fusionados, orphan y merged_pr_alive se omiten y
// el error gh_* queda en el repo (código de salida 3).
func TestMergedQueryFailureSkipsAndReports(t *testing.T) {
	dir := newRepo(t)
	gittest.Git(t, dir, "branch", "lonely", "main")
	gh := &fakeGH{Fail: func(req runner.Request) *runner.Result {
		if req.Args[0] == "pr" && strings.Contains(strings.Join(req.Args, " "), "--state merged") {
			return &runner.Result{ExitCode: 1, Stderr: []byte("API rate limit exceeded")}
		}
		return nil
	}}
	res, _ := runDoctor(t, newRunner(t, gh), doctor.Options{}, dir)
	if c := checkRun(t, res, doctor.CheckOrphan); c.Status != "skipped" {
		t.Errorf("%+v", c)
	}
	if len(res.Findings) != 0 || len(res.Repos[0].Errors) != 1 || res.Repos[0].Errors[0].Code != "gh_rate_limited" {
		t.Errorf("%s", dump(res))
	}
}

// Una lista de fusionados truncada (límite) sigue sirviendo para merged_pr_alive
// (solo puede perder hallazgos) pero no para orphan (podría ocultar el PR de una rama).
func TestTruncatedMergedListSkipsOrphanOnly(t *testing.T) {
	dir := newRepo(t)
	head := branchWithCommit(t, dir, "feature")
	gittest.Git(t, dir, "branch", "lonely", "main")
	prs := []pr{{Number: 1, Head: "feature", Base: "main", Merged: "2026-12-01T12:00:00Z", HeadOID: head}}
	for i := 2; i <= 1000; i++ {
		prs = append(prs, pr{Number: i, Head: "other", Base: "main", Merged: "2026-12-01T12:00:00Z", HeadOID: head})
	}
	res, _ := runDoctor(t, newRunner(t, &fakeGH{PRs: prs}), doctor.Options{}, dir)
	if c := checkRun(t, res, doctor.CheckOrphan); c.Status != "skipped" || !strings.Contains(reasonOf(c), "gh_truncated") {
		t.Errorf("orphan: %+v %s", c, reasonOf(c))
	}
	if c := checkRun(t, res, doctor.CheckMergedAlive); c.Status != "ran" {
		t.Errorf("merged_pr_alive: %+v", c)
	}
	if got := subjects(res, doctor.CheckMergedAlive); !reflect.DeepEqual(got, []string{"feature"}) {
		t.Errorf("%v", got)
	}
	if e := res.Repos[0].Errors; len(e) != 1 || e[0].Code != "gh_truncated" {
		t.Errorf("errores: %+v", e)
	}
}

// Un fallo de git al listar ramas deja el check en error (código 3), sin detalle.
func TestGitFailureIsCheckError(t *testing.T) {
	dir := newRepo(t)
	rn := newRunner(t, &fakeGH{})
	rn.gitHook = func(req runner.Request) *runner.Result {
		if req.Args[0] == "for-each-ref" {
			return &runner.Result{ExitCode: 128, Stderr: []byte("fatal: " + dir)}
		}
		return nil
	}
	res, _ := runDoctor(t, rn, doctor.Options{}, dir)
	c := checkRun(t, res, doctor.CheckOrphan)
	if c.Status != "error" || strings.Contains(reasonOf(c), dir) || !res.HasCheckError() {
		t.Errorf("%+v", c)
	}
}

func TestRepoWithGitErrorIsSkipped(t *testing.T) {
	bad := discover.Repo{Path: "/nonexistent/bad", Name: "bad", Errors: []report.RepoError{{Code: "unsafe_gitdir", Message: "x"}}}
	res, _ := runDoctorRepos(t, newRunner(t, &fakeGH{}), doctor.Options{}, []discover.Repo{bad})
	c := checkRun(t, res, doctor.CheckOrphan)
	if c.Status != "skipped" || !strings.Contains(reasonOf(c), "could not be read") {
		t.Errorf("%+v", c)
	}
	if len(res.Repos[0].Errors) != 1 || res.Repos[0].Errors[0].Code != "unsafe_gitdir" {
		t.Errorf("%+v", res.Repos[0])
	}
}

func TestNoReposCountsAsRan(t *testing.T) {
	res, _ := runDoctorRepos(t, newRunner(t, &fakeGH{}), doctor.Options{Offline: true}, nil)
	if c := checkRun(t, res, doctor.CheckOrphan); c.Status != "ran" {
		t.Errorf("%+v", c)
	}
}

// Lista ABIERTA truncada: no se puede descartar una pila ni la cabeza de un PR
// abierto, así que se omite el repo en orphan Y en merged_pr_alive.
func TestTruncatedOpenListSkipsBothChecks(t *testing.T) {
	dir := newRepo(t)
	head := branchWithCommit(t, dir, "feature")
	branchWithCommit(t, dir, "base-only")
	gittest.Git(t, dir, "branch", "lonely", "main")
	prs := []pr{
		{Number: 1, Head: "feature", Base: "main", Merged: "2026-12-01T12:00:00Z", HeadOID: head},
		{Number: 2, Head: "stacked", Base: "base-only"}, // pila: base-only es base de un PR abierto
	}
	for i := 3; i <= 201; i++ { // PR 1 está fusionado: 200 abiertos = PRLimit
		prs = append(prs, pr{Number: i, Head: "o" + strings.Repeat("x", i%7) + string(rune('a'+i%26)), Base: "main"})
	}
	// Cabezas únicas para no depender de la deduplicación.
	for i := range prs[2:] {
		prs[i+2].Head = "open-" + strings.Repeat("z", 1) + string(rune('a'+(i/26)%26)) + string(rune('a'+i%26))
	}
	res, repos := runDoctor(t, newRunner(t, &fakeGH{PRs: prs}), doctor.Options{}, dir)
	if !hasCode(repos[0].Errors, "gh_truncated") {
		t.Fatalf("la lista abierta debía truncarse: %+v", repos[0].Errors)
	}
	for _, id := range []string{doctor.CheckOrphan, doctor.CheckMergedAlive} {
		c := checkRun(t, res, id)
		if c.Status != "skipped" || !strings.Contains(reasonOf(c), "pull request list incomplete (gh_truncated)") {
			t.Errorf("%s: %+v (%s)", id, c, reasonOf(c))
		}
	}
	if len(res.Findings) != 0 {
		t.Errorf("sin lista completa no hay findings: %s", dump(res))
	}
}

func hasCode(errs []report.RepoError, code string) bool {
	for _, e := range errs {
		if e.Code == code {
			return true
		}
	}
	return false
}

// Los PRs de fork no cuentan como cabeza (ni abierta ni fusionada) de una rama
// local, pero su base sí vive en este repo.
func TestCrossRepoPRsDoNotHideBranches(t *testing.T) {
	dir := newRepo(t)
	head := branchWithCommit(t, dir, "feature")
	for _, b := range []string{"fork-open", "fork-merged", "base-of-fork-pr"} {
		branchWithCommit(t, dir, b)
	}
	res, _ := runDoctor(t, newRunner(t, &fakeGH{PRs: []pr{
		{Number: 1, Head: "fork-open", Base: "main", Cross: true},
		{Number: 2, Head: "fork-merged", Base: "main", Cross: true, Merged: "2026-12-01T12:00:00Z", HeadOID: head},
		{Number: 3, Head: "from-fork", Base: "base-of-fork-pr", Cross: true},
	}}), doctor.Options{}, dir)
	want := []string{"feature", "fork-merged", "fork-open"} // base-of-fork-pr sí queda a salvo
	got := subjects(res, doctor.CheckOrphan)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("huérfanas = %v, quiero %v\n%s", got, want, dump(res))
	}
	if got := subjects(res, doctor.CheckMergedAlive); len(got) != 0 {
		t.Errorf("un PR de fork fusionado no es de esta rama local: %v", got)
	}
}

// ALTO de seguridad: en un clon parcial, un headRefOid ausente NO puede disparar
// un lazy fetch (red hacia una URL del repo y packs nuevos en .git).
func TestPartialCloneMissingHeadOIDDoesNotFetch(t *testing.T) {
	dir := newRepo(t)
	branchWithCommit(t, dir, "feature")
	mergeModes[squashMode].merge(t, dir)
	sentinel := filepath.Join(t.TempDir(), "PROMISOR-ACCESSED")
	setPartialClone(t, dir, sentinel)

	// Control: sin GIT_NO_LAZY_FETCH, git sí intentaría el acceso al promisor; así
	// el test demuestra que detecta el problema. Se hace sobre una copia.
	ctl := t.TempDir()
	gittest.Sh(t, ctl, "cp -a '"+dir+"/.' .")
	_, _ = gittest.TryGit(ctl, "merge-base", "--is-ancestor", strings.Repeat("ab", 20), "main")
	if _, err := os.Stat(sentinel); err != nil {
		gittest.Inconclusive(t, "el git del sistema no hace lazy fetch en el control: el test no sería concluyente")
	}
	if err := os.Remove(sentinel); err != nil {
		t.Fatal(err)
	}

	before := gittest.Snapshot(t, dir)
	packs := packList(t, dir)
	gh := &fakeGH{PRs: []pr{{Number: 5, Head: "feature", Base: "main", Merged: "2026-12-01T12:00:00Z", HeadOID: strings.Repeat("ab", 20)}}}
	res, _ := runDoctor(t, newRunner(t, gh), doctor.Options{}, dir)
	if f := find(t, res, doctor.CheckMergedAlive, "feature"); f.Severity != "medium" || f.FixHint != nil {
		t.Errorf("%+v", f)
	}
	if _, err := os.Stat(sentinel); err == nil {
		t.Fatal("se accedió al remoto promisor (lazy fetch)")
	}
	if after := gittest.Snapshot(t, dir); after != before {
		t.Errorf(".git cambió\n--- antes\n%s\n--- después\n%s", before, after)
	}
	if got := packList(t, dir); got != packs {
		t.Errorf("objects/pack cambió: %q -> %q", packs, got)
	}
}

func packList(t *testing.T, dir string) string {
	t.Helper()
	return gittest.Sh(t, dir, "ls -la --time-style=full-iso .git/objects/pack | sort")
}

// setPartialClone convierte dir en un clon parcial cuyo promisor ejecutaría un
// programa que crea sentinel (si git llegara a contactarlo).
func setPartialClone(t *testing.T, dir, sentinel string) {
	t.Helper()
	// El promisor es otro remoto: origin sigue siendo el de GitHub.
	gittest.Git(t, dir, "remote", "add", "lazy", "file:///nonexistent/promisor")
	gittest.Git(t, dir, "config", "remote.lazy.promisor", "true")
	gittest.Git(t, dir, "config", "remote.lazy.partialclonefilter", "blob:none")
	gittest.Git(t, dir, "config", "core.repositoryformatversion", "1")
	gittest.Git(t, dir, "config", "extensions.partialclone", "lazy")
	gittest.Git(t, dir, "config", "remote.lazy.uploadpack", "touch '"+sentinel+"'; exit 1 #")
}
