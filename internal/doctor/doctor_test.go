package doctor_test

import (
	"bytes"
	"context"
	"flag"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/AdrianMP-02/proy/internal/doctor"
	"github.com/AdrianMP-02/proy/internal/report"
	"github.com/AdrianMP-02/proy/internal/runner"
	"github.com/AdrianMP-02/proy/internal/runner/gittest"
	"github.com/AdrianMP-02/proy/internal/schematest"
)

var update = flag.Bool("update", false, "reescribe los golden")

// ---- gh.auth.broad_scopes ----

func apiResponse(scopesHeader string) string {
	// El cuerpo lleva un token FALSO construido en ejecución: nunca debe salir.
	body := `{"login":"someone","note":"` + "gh" + "p_" + strings.Repeat("A", 36) + `"}`
	h := "HTTP/2.0 200 OK\r\nContent-Type: application/json\r\n"
	if scopesHeader != "-" {
		h += "X-Oauth-Scopes: " + scopesHeader + "\r\n"
	}
	return h + "X-Accepted-Oauth-Scopes: \r\n\r\n" + body
}

func TestBroadScopes(t *testing.T) {
	fakeToken := "gh" + "p_" + strings.Repeat("A", 36)
	cases := []struct {
		name       string
		header     string
		wantStatus string
		wantExcess []string
		reason     string
	}{
		{"wide", "repo, delete_repo, admin:org, write:packages, read:org", "ran", []string{"admin:org", "delete_repo", "write:packages"}, ""},
		{"minimal", "repo, read:org", "ran", nil, ""},
		{"empty header", "", "ran", nil, ""},
		{"workflow and gist", "gist, workflow, repo", "ran", []string{"gist", "workflow"}, ""},
		{"no header (fine-grained)", "-", "skipped", nil, doctor.NoScopesHeaderReason},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := newRepo(t)
			gh := &fakeGH{API: apiResponse(tc.header)}
			res, _ := runDoctor(t, newRunner(t, gh), doctor.Options{Checks: []string{doctor.CheckBroadScopes}}, dir)
			c := checkRun(t, res, doctor.CheckBroadScopes)
			if c.Status != tc.wantStatus || reasonOf(c) != tc.reason {
				t.Fatalf("%+v (%s)", c, reasonOf(c))
			}
			if tc.wantExcess == nil {
				if len(res.Findings) != 0 {
					t.Fatalf("no debería haber findings: %s", dump(res))
				}
				return
			}
			f := res.Findings[0]
			if f.Severity != "medium" || f.Repo != nil || f.FixHint != nil || f.Check != doctor.CheckBroadScopes {
				t.Errorf("%+v", f)
			}
			if got, _ := f.Evidence["scopes_excess"].([]string); !reflect.DeepEqual(got, tc.wantExcess) {
				t.Errorf("scopes_excess = %v, quiero %v", f.Evidence["scopes_excess"], tc.wantExcess)
			}
			if b, _ := schematest.Marshal(res); strings.Contains(string(b), fakeToken) || strings.Contains(string(b), "someone") {
				t.Errorf("la respuesta de gh (token o cuerpo) no debe salir: %s", b)
			}
			// Una sola llamada a gh api, con la forma permitida.
			var api int
			for _, call := range gh.Calls() {
				if strings.HasPrefix(call, "api") {
					api++
					if call != "api -i user" {
						t.Errorf("forma de gh api: %q", call)
					}
				}
			}
			if api != 1 {
				t.Errorf("llamadas a gh api = %d", api)
			}
		})
	}
}

func TestBroadScopesSkippedOfflineAndDisabled(t *testing.T) {
	for name, o := range map[string]doctor.Options{
		"offline": {Offline: true}, "disabled": {GitHubDisabled: true},
	} {
		t.Run(name, func(t *testing.T) {
			gh := &fakeGH{API: apiResponse("delete_repo")}
			o.Checks = []string{doctor.CheckBroadScopes}
			res, _ := runDoctor(t, newRunner(t, gh), o, newRepo(t))
			c := checkRun(t, res, doctor.CheckBroadScopes)
			if c.Status != "skipped" || len(res.Findings) != 0 {
				t.Errorf("%+v", c)
			}
			for _, call := range gh.Calls() {
				if strings.HasPrefix(call, "api") {
					t.Errorf("no debe llamar a gh api: %q", call)
				}
			}
		})
	}
	// --offline deja el motivo literal.
	res, _ := runDoctor(t, newRunner(t, &fakeGH{}), doctor.Options{Offline: true, Checks: []string{doctor.CheckBroadScopes}})
	if r := reasonOf(checkRun(t, res, doctor.CheckBroadScopes)); r != "--offline" {
		t.Errorf("reason = %q", r)
	}
}

func TestBroadScopesGHProblems(t *testing.T) {
	missing := newRunner(t, &fakeGH{})
	res, _ := runDoctor(t, &errRunner{inner: missing, err: runner.ErrToolMissing}, doctor.Options{Checks: []string{doctor.CheckBroadScopes}})
	if c := checkRun(t, res, doctor.CheckBroadScopes); c.Status != "skipped" || !strings.Contains(reasonOf(c), "gh not found") {
		t.Errorf("gh ausente: %+v", c)
	}
	unauth := &fakeGH{Fail: func(runner.Request) *runner.Result {
		return &runner.Result{ExitCode: 4, Stderr: []byte("gh auth login")}
	}}
	res, _ = runDoctor(t, newRunner(t, unauth), doctor.Options{Checks: []string{doctor.CheckBroadScopes}})
	if c := checkRun(t, res, doctor.CheckBroadScopes); c.Status != "error" || !res.HasCheckError() {
		t.Errorf("sin sesión: %+v", c)
	}
}

// errRunner devuelve err en toda llamada a gh.
type errRunner struct {
	inner runner.Runner
	err   error
}

func (e *errRunner) Run(ctx context.Context, req runner.Request) (runner.Result, error) {
	if req.Tool == runner.GH {
		return runner.Result{}, e.err
	}
	return e.inner.Run(ctx, req)
}

func TestExcessScopes(t *testing.T) {
	got := doctor.ExcessScopes([]string{"repo", "read:org", "delete_repo", "delete_repo", "admin:public_key", "workflow"})
	if !reflect.DeepEqual(got, []string{"admin:public_key", "delete_repo", "workflow"}) {
		t.Errorf("%v", got)
	}
}

// ---- id estable ----

var idRe = regexp.MustCompile(`^[0-9a-f]{12}$`)

func TestFindingID(t *testing.T) {
	a := doctor.FindingID("git.branch.orphan", "/canon/api", "feat/x")
	if !idRe.MatchString(a) || a != doctor.FindingID("git.branch.orphan", "/canon/api", "feat/x") {
		t.Fatalf("id %q", a)
	}
	for name, other := range map[string]string{
		"check":    doctor.FindingID("git.branch.merged_pr_alive", "/canon/api", "feat/x"),
		"ruta":     doctor.FindingID("git.branch.orphan", "/canon/web", "feat/x"),
		"subject":  doctor.FindingID("git.branch.orphan", "/canon/api", "feat/y"),
		"frontera": doctor.FindingID("git.branch.orphan", "/canon/ap", "ifeat/x"),
	} {
		if other == a {
			t.Errorf("el id no depende de %s", name)
		}
	}
}

// El id es el mismo entre ejecuciones y entre la ruta por symlink y la real, y
// la ruta canónica no se emite nunca.
func TestFindingIDStableAcrossRunsAndSymlinks(t *testing.T) {
	dir := newRepo(t)
	gittest.Git(t, dir, "branch", "lonely", "main")
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	rn := newRunner(t, &fakeGH{})
	r1, _ := runDoctor(t, rn, doctor.Options{}, dir)
	r2, _ := runDoctor(t, rn, doctor.Options{}, dir)
	r3, _ := runDoctor(t, rn, doctor.Options{}, link)
	id := func(r doctor.Result) string { return find(t, r, doctor.CheckOrphan, "lonely").ID }
	if id(r1) != id(r2) || id(r1) != id(r3) {
		t.Fatalf("ids: %s %s %s", id(r1), id(r2), id(r3))
	}
	want := doctor.FindingID(doctor.CheckOrphan, dir, "lonely")
	if id(r1) != want {
		t.Errorf("id = %s, quiero %s (ruta canónica)", id(r1), want)
	}
	b, _ := schematest.Marshal(r1)
	if strings.Contains(string(b), want+dir) || strings.Contains(string(b), "canonical") {
		t.Error("se emitió la ruta canónica")
	}
	if !reflect.DeepEqual(r1.Findings, r2.Findings) {
		t.Error("dos ejecuciones dan distintos findings")
	}
}

// ---- orden, selección y resumen ----

func TestChecksRunOrderSelectionAndSummary(t *testing.T) {
	dir := newRepo(t)
	head := branchWithCommit(t, dir, "feature")
	gittest.Git(t, dir, "branch", "lonely", "main")
	gh := &fakeGH{
		API: apiResponse("repo, delete_repo"),
		PRs: []pr{{Number: 1, Head: "feature", Base: "main", Merged: "2026-12-01T12:00:00Z", HeadOID: head}},
	}
	res, _ := runDoctor(t, newRunner(t, gh), doctor.Options{}, dir)
	var order []string
	for _, c := range res.ChecksRun {
		order = append(order, c.Check+":"+c.Status)
	}
	want := []string{"gh.auth.broad_scopes:ran", "git.branch.orphan:ran", "git.branch.merged_pr_alive:ran", "deps.outdated:skipped", "deps.vulnerable:skipped"}
	if !reflect.DeepEqual(order, want) {
		t.Fatalf("checks_run = %v", order)
	}
	if r := reasonOf(checkRun(t, res, doctor.CheckOutdated)); r != "no supported manifest (npm or python)" {
		t.Errorf("deps: %q", r)
	}
	// medium (scopes) primero, luego low ordenados por check y subject.
	var got []string
	for _, f := range res.Findings {
		got = append(got, f.Severity+" "+f.Check+" "+f.Subject)
	}
	wantF := []string{"medium gh.auth.broad_scopes scopes", "low git.branch.merged_pr_alive feature", "low git.branch.orphan lonely"}
	if !reflect.DeepEqual(got, wantF) {
		t.Fatalf("findings = %v", got)
	}
	if res.Summary.Total != 3 || res.Summary.BySeverity.Medium != 1 || res.Summary.BySeverity.Low != 2 || res.Summary.BySeverity.High != 0 {
		t.Errorf("%+v", res.Summary)
	}

	// Selección: solo los checks pedidos.
	res, _ = runDoctor(t, newRunner(t, gh), doctor.Options{Checks: []string{doctor.CheckOrphan}}, dir)
	if len(res.ChecksRun) != 1 || res.ChecksRun[0].Check != doctor.CheckOrphan || len(res.Findings) != 1 {
		t.Errorf("%s", dump(res))
	}
	// Sin checks, nada.
	res, _ = runDoctor(t, newRunner(t, gh), doctor.Options{Checks: []string{}}, dir)
	if len(res.ChecksRun) != 0 || len(res.Findings) != 0 {
		t.Errorf("%s", dump(res))
	}
}

func TestAtLeast(t *testing.T) {
	sevs := []string{"info", "low", "medium", "high", "critical"}
	for i, s := range sevs {
		for j, th := range sevs {
			if got := doctor.AtLeast(s, th); got != (i >= j) {
				t.Errorf("AtLeast(%s, %s) = %v", s, th, got)
			}
		}
		if doctor.AtLeast(s, "none") || doctor.AtLeast(s, "") || doctor.AtLeast(s, "bogus") {
			t.Errorf("%s no debe alcanzar none/desconocido", s)
		}
	}
}

func TestRunCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := doctor.Run(ctx, nil, doctor.Options{Checks: []string{doctor.CheckOrphan}}); err == nil {
		t.Error("esperaba error por contexto cancelado")
	}
}

// ---- golden ----

func goldenReport() report.DoctorReport {
	str := func(s string) *string { return &s }
	r := report.NewDoctor("0.1.0", "2026-12-06T10:16:00Z", false)
	r.Repos = []report.DoctorRepo{{Path: "~/code/api", Name: "api", Errors: []report.RepoError{}}, {Path: "~/code/web", Name: "web", Errors: []report.RepoError{}}}
	r.ChecksRun = []report.CheckRun{
		{Check: doctor.CheckBroadScopes, Status: "ran"},
		{Check: doctor.CheckOrphan, Status: "ran"},
		{Check: doctor.CheckMergedAlive, Status: "ran"},
		{Check: doctor.CheckOutdated, Status: "ran", Reason: str("skipped in 1 case(s): untrusted repo: python outdated requires trusted_repos or --trust-repos")},
		{Check: doctor.CheckVulnerable, Status: "ran", Reason: str("osv-scanner 2.7.1; skipped in 1 case(s): private or unknown visibility; enable with osv_allow_private")},
	}
	api, web := "~/code/api", "~/code/web"
	hint := doctor.BranchDeleteHint("feat/auth-0")
	r.Findings = []report.Finding{
		{
			ID: doctor.FindingID(doctor.CheckBroadScopes, "", "scopes"), Check: doctor.CheckBroadScopes, Severity: "medium", Subject: "scopes",
			Message: "gh token has broader scopes than needed: delete_repo", Evidence: map[string]any{"scopes_excess": []string{"delete_repo"}},
		},
		{
			ID: doctor.FindingID(doctor.CheckMergedAlive, "/canon/api", "feat/auth-1"), Check: doctor.CheckMergedAlive, Severity: "medium", Repo: &api, Subject: "feat/auth-1",
			Message:  "PR #39 was merged but local branch 'feat/auth-1' still exists and has commits after the merge",
			Evidence: map[string]any{"pr_number": 39, "merged_at": "2026-12-02T12:00:00Z", "local_ahead_of_merge": true},
		},
		{
			ID: doctor.FindingID(doctor.CheckMergedAlive, "/canon/api", "feat/auth-0"), Check: doctor.CheckMergedAlive, Severity: "low", Repo: &api, Subject: "feat/auth-0",
			Message:  "PR #38 was merged but local branch 'feat/auth-0' still exists",
			Evidence: map[string]any{"pr_number": 38, "merged_at": "2026-12-01T12:00:00Z", "local_ahead_of_merge": false}, FixHint: hint,
		},
		{
			ID: doctor.FindingID(doctor.CheckVulnerable, "/canon/web", "lodash@4.17.15 GHSA-35jh-r3h4-6jhm [package-lock.json]"), Check: doctor.CheckVulnerable, Severity: "high", Repo: &web, Subject: "lodash@4.17.15 GHSA-35jh-r3h4-6jhm [package-lock.json]",
			Message: "lodash 4.17.15 is affected by GHSA-35jh-r3h4-6jhm",
			Evidence: map[string]any{
				"ecosystem": "npm", "manifest": "package-lock.json", "package": "lodash", "version": "4.17.15",
				"advisory_ids": []string{"GHSA-35jh-r3h4-6jhm"}, "fixed_in": []string{"4.17.21"},
			},
		},
		{
			ID: doctor.FindingID(doctor.CheckOrphan, "/canon/web", "spike/old-router"), Check: doctor.CheckOrphan, Severity: "low", Repo: &web, Subject: "spike/old-router",
			Message:  "Local branch 'spike/old-router' has no upstream and no pull request",
			Evidence: map[string]any{"reason": "no_upstream", "merged_into_default": false},
		},
	}
	r.Findings = append(r.Findings, report.Finding{
		ID: doctor.FindingID(doctor.CheckOutdated, "/canon/web", "npm:vite"), Check: doctor.CheckOutdated, Severity: "info", Repo: &web, Subject: "npm:vite",
		Message:  "vite 6.0.1 -> 6.0.7 available",
		Evidence: map[string]any{"ecosystem": "npm", "manifest": "package-lock.json", "current": "6.0.1", "wanted": "6.0.7", "latest": "6.0.7", "update_type": "patch"},
	})
	// Excluido por la regla 2 (ADR-0005): no cuenta en summary ni en findings.
	until := "2027-01-09"
	r.Excluded = []report.ExcludedFinding{{
		Finding: report.Finding{
			ID: doctor.FindingID(doctor.CheckOutdated, "/canon/web", "npm:typescript"), Check: doctor.CheckOutdated, Severity: "low", Repo: &web, Subject: "npm:typescript",
			Message:  "typescript 6.0.3 -> 7.0.0 available",
			Evidence: map[string]any{"ecosystem": "npm", "manifest": "package-lock.json", "current": "6.0.3", "wanted": "6.0.3", "latest": "7.0.0", "update_type": "major"},
		},
		Exclusion: report.Exclusion{Rule: 2, Reason: "TS7 aplazado (ADR-0004)", Until: &until},
	}}
	r.Summary = report.Summary{Total: 6, BySeverity: report.BySeverity{High: 1, Medium: 2, Low: 2, Info: 1}}
	return r
}

func compareGolden(t *testing.T, name string, got []byte) {
	t.Helper()
	path := filepath.Join("testdata", name)
	if *update {
		if err := os.MkdirAll("testdata", 0o755); err != nil { //nolint:gosec // test
			t.Fatal(err)
		}
		if err := os.WriteFile(path, got, 0o644); err != nil { //nolint:gosec // test
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path) //nolint:gosec // test
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("%s difiere del golden (go test ./internal/doctor -update)\n--- got\n%s", name, got)
	}
}

func TestGoldenDoctorJSONAndTable(t *testing.T) {
	r := goldenReport()
	report.SanitizeAll(&r, "")
	js, err := schematest.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	if err := schematest.Validate(report.KindDoctor, js); err != nil {
		t.Fatalf("el golden no valida contra schema/v1: %v", err)
	}
	compareGolden(t, "doctor.golden.json", js)
	var tbl bytes.Buffer
	if err := report.RenderDoctor(&tbl, r); err != nil {
		t.Fatal(err)
	}
	compareGolden(t, "doctor.golden.txt", tbl.Bytes())
}
