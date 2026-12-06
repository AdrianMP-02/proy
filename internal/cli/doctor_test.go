package cli_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AdrianMP-02/proy/internal/cli"
	"github.com/AdrianMP-02/proy/internal/report"
	"github.com/AdrianMP-02/proy/internal/runner"
	"github.com/AdrianMP-02/proy/internal/runner/gittest"
	"github.com/AdrianMP-02/proy/internal/schematest"
)

// docEnv es un entorno de doctor con git real y un gh FALSO (script) que sirve
// ficheros JSON; así se ejerce también la lista blanca del Runner real.
type docEnv struct {
	t      *testing.T
	root   string
	repo   string
	tmp    string
	ghData string
}

// scenario: qué hallazgos hay.
const (
	findNone   = "none"   // sin hallazgos
	findLow    = "low"    // merged_pr_alive low
	findMedium = "medium" // merged_pr_alive medium (commits tras el merge)
)

func newDocEnv(t *testing.T, scenario string) *docEnv {
	t.Helper()
	gittest.RealRunner(t, 0)
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	e := &docEnv{t: t, tmp: tmp, root: filepath.Join(tmp, "repos"), repo: filepath.Join(tmp, "repos", "r"), ghData: filepath.Join(tmp, "ghdata")}
	for _, d := range []string{e.repo, e.ghData} {
		if err := os.MkdirAll(d, 0o755); err != nil { //nolint:gosec // test
			t.Fatal(err)
		}
	}
	gittest.Git(t, e.repo, "init", "-q", "-b", "main")
	gittest.Write(t, e.repo, "a.txt", "a\n")
	gittest.Git(t, e.repo, "add", "-A")
	gittest.Git(t, e.repo, "commit", "-q", "-m", "init")
	gittest.Git(t, e.repo, "remote", "add", "origin", "https://github.com/o/r.git")
	gittest.Git(t, e.repo, "update-ref", "refs/remotes/origin/main", "HEAD")
	gittest.Git(t, e.repo, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	gittest.Git(t, e.repo, "branch", "--set-upstream-to=origin/main", "main")

	merged := "[]"
	if scenario != findNone {
		gittest.Git(t, e.repo, "checkout", "-q", "-b", "feature")
		gittest.Write(t, e.repo, "f.txt", "f\n")
		gittest.Git(t, e.repo, "add", "-A")
		gittest.Git(t, e.repo, "commit", "-q", "-m", "feature")
		oid := strings.TrimSpace(gittest.Git(t, e.repo, "rev-parse", "HEAD"))
		gittest.Git(t, e.repo, "checkout", "-q", "main")
		gittest.Git(t, e.repo, "merge", "-q", "--no-ff", "-m", "merge", "feature")
		if scenario == findMedium {
			gittest.Git(t, e.repo, "checkout", "-q", "feature")
			gittest.Write(t, e.repo, "later.txt", "later\n")
			gittest.Git(t, e.repo, "add", "-A")
			gittest.Git(t, e.repo, "commit", "-q", "-m", "later")
			gittest.Git(t, e.repo, "checkout", "-q", "main")
		}
		merged = fmt.Sprintf(`[{"number":7,"title":"t","url":"","state":"MERGED","isDraft":false,"headRefName":"feature","baseRefName":"main",`+
			`"isCrossRepository":false,"updatedAt":"2026-12-05T09:00:00Z","mergedAt":"2026-12-05T09:00:00Z","headRefOid":%q}]`, oid)
	}
	e.write("merged.json", merged)
	e.write("open.json", "[]")
	e.write("api.txt", "HTTP/2.0 200 OK\r\nX-Oauth-Scopes: repo, read:org\r\n\r\n{\"login\":\"u\"}")
	return e
}

func (e *docEnv) write(name, content string) {
	e.t.Helper()
	if err := os.WriteFile(filepath.Join(e.ghData, name), []byte(content), 0o600); err != nil {
		e.t.Fatal(err)
	}
}

// app construye la CLI con el gh falso (api -> api.txt; --state merged/open -> JSON).
func (e *docEnv) app(stdout, stderr *bytes.Buffer, ghFailAPI bool) *cli.App {
	e.t.Helper()
	script := "#!/bin/sh\ncase \"$*\" in\n" +
		"\"api -i user\") " + map[bool]string{true: "echo 'gh auth login' >&2; exit 4", false: "cat '" + filepath.Join(e.ghData, "api.txt") + "'"}[ghFailAPI] + " ;;\n" +
		"*\"--state merged\"*) cat '" + filepath.Join(e.ghData, "merged.json") + "' ;;\n" +
		"*\"--state open\"*) cat '" + filepath.Join(e.ghData, "open.json") + "' ;;\n" +
		"*) echo \"unexpected: $*\" >&2; exit 9 ;;\nesac\n"
	fakeGH := filepath.Join(e.tmp, "bin", "gh")
	if err := os.MkdirAll(filepath.Dir(fakeGH), 0o755); err != nil { //nolint:gosec // test
		e.t.Fatal(err)
	}
	if err := os.WriteFile(fakeGH, []byte(script), 0o755); err != nil { //nolint:gosec // script de test
		e.t.Fatal(err)
	}
	return &cli.App{
		Stdout: stdout, Stderr: stderr,
		Resolve: func(o runner.ResolveOptions) runner.Resolved {
			res := runner.Resolve(o)
			res.Paths[runner.GH] = fakeGH
			delete(res.Problems, runner.GH)
			return res
		},
		Getenv:        func(k string) string { return os.Getenv(k) },
		Now:           func() time.Time { return time.Date(2026, 12, 6, 10, 15, 0, 0, time.UTC) },
		Home:          func() (string, error) { return e.tmp, nil },
		UserConfigDir: func() (string, error) { return filepath.Join(e.tmp, "cfg"), nil },
	}
}

func (e *docEnv) doctor(args ...string) (code int, stdout, stderr string) {
	e.t.Helper()
	var out, errb bytes.Buffer
	code = e.app(&out, &errb, false).Execute(append([]string{"doctor", "--root", e.root}, args...))
	return code, out.String(), errb.String()
}

// Todas las combinaciones de --fail-on con la severidad máxima presente.
func TestDoctorFailOnMatrix(t *testing.T) {
	type sc struct {
		name, scenario string
		max            string // severidad máxima ("" = sin hallazgos)
	}
	scenarios := []sc{{"sin hallazgos", findNone, ""}, {"low", findLow, "low"}, {"medium", findMedium, "medium"}}
	rank := map[string]int{"info": 1, "low": 2, "medium": 3, "high": 4, "critical": 5}
	for _, s := range scenarios {
		env := newDocEnv(t, s.scenario)
		for _, failOn := range []string{"", "none", "info", "low", "medium", "high", "critical"} {
			for _, apiFails := range []bool{false, true} {
				name := fmt.Sprintf("%s/fail-on=%s/gh-api-falla=%v", s.name, failOn, apiFails)
				t.Run(name, func(t *testing.T) {
					env.t = t
					args := []string{"--json"}
					if failOn != "" {
						args = append(args, "--fail-on", failOn)
					}
					var out, errb bytes.Buffer
					code := env.app(&out, &errb, apiFails).Execute(append([]string{"doctor", "--root", env.root}, args...))
					want := cli.ExitOK
					if r, ok := rank[failOn]; ok && s.max != "" && rank[s.max] >= r {
						want = cli.ExitFindings
					}
					if apiFails { // el check broad_scopes terminó en error: parcial (3) gana a 1
						want = cli.Combine(want, cli.ExitPartial)
					}
					if code != want {
						t.Fatalf("exit %d, quiero %d\n%s\n%s", code, want, errb.String(), out.String())
					}
					// El JSON se emite igualmente y valida (H1).
					if err := schematest.Validate(report.KindDoctor, out.Bytes()); err != nil {
						t.Fatalf("%v\n%s", err, out.String())
					}
				})
			}
		}
	}
}

func TestDoctorFailOnInvalidIsUsageError(t *testing.T) {
	env := newDocEnv(t, findLow)
	if code, _, _ := env.doctor("--fail-on", "urgent"); code != cli.ExitUsage {
		t.Errorf("exit %d, quiero 2", code)
	}
	// Con un error de uso (2) y hallazgos, gana 2: la validación va antes de ejecutar.
	if got := cli.Combine(cli.ExitFindings, cli.ExitUsage, cli.ExitPartial, cli.ExitTotal); got != cli.ExitUsage {
		t.Errorf("Combine = %d", got)
	}
}

// Un repo ilegible (4 si es el único) o parcial (3) se combina con 1.
func TestDoctorFailOnCombinesWithPartialAndTotal(t *testing.T) {
	env := newDocEnv(t, findLow)
	bad := filepath.Join(env.root, "bad")
	if err := os.MkdirAll(bad, 0o755); err != nil { //nolint:gosec // test
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bad, ".git"), []byte("gitdir: /definitely/outside\n"), 0o644); err != nil { //nolint:gosec // test
		t.Fatal(err)
	}
	// Un repo bueno con hallazgos y otro roto: 3 (parcial) gana a 1.
	if code, out, errb := env.doctor("--json", "--fail-on", "low"); code != cli.ExitPartial {
		t.Fatalf("exit %d, quiero 3\n%s\n%s", code, errb, out)
	}
	// Solo el repo roto: 4.
	var out, errb bytes.Buffer
	if code := env.app(&out, &errb, false).Execute([]string{"doctor", "--json", "--fail-on", "low", "--root", bad}); code != cli.ExitTotal {
		t.Fatalf("exit %d, quiero 4\n%s", code, errb.String())
	}
}

// Salida real de doctor: hallazgos, fix_hint, sin rutas canónicas ni respuesta de gh.
func TestDoctorJSONContent(t *testing.T) {
	env := newDocEnv(t, findMedium)
	code, out, errb := env.doctor("--json")
	if code != cli.ExitOK {
		t.Fatalf("exit %d\n%s", code, errb)
	}
	if err := schematest.Validate(report.KindDoctor, []byte(out)); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	var doc report.DoctorReport
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Findings) != 1 || doc.Findings[0].Check != "git.branch.merged_pr_alive" || doc.Findings[0].Severity != "medium" || doc.Findings[0].FixHint != nil {
		t.Errorf("%+v", doc.Findings)
	}
	if doc.Summary.Total != 1 || doc.Summary.BySeverity.Medium != 1 {
		t.Errorf("%+v", doc.Summary)
	}
	if strings.Contains(out, env.tmp) || strings.Contains(out, `"login"`) {
		t.Errorf("la salida filtra rutas o la respuesta de gh:\n%s", out)
	}
	// Tabla humana.
	_, human, _ := env.doctor()
	if !strings.Contains(human, "FIX") || !strings.Contains(human, "merged_pr_alive") || strings.Contains(human, "\x1b") {
		t.Errorf("%s", human)
	}
	// Caso low: fix_hint seguro.
	env = newDocEnv(t, findLow)
	_, human, _ = env.doctor()
	if !strings.Contains(human, "git branch -d -- 'feature'") {
		t.Errorf("falta el fix_hint:\n%s", human)
	}
}

// El id no cambia entre ejecuciones ni entre la ruta por symlink y la real.
func TestDoctorIDStableAcrossSymlinkRoot(t *testing.T) {
	env := newDocEnv(t, findLow)
	ids := func(args ...string) string {
		t.Helper()
		code, out, errb := env.doctor(append([]string{"--json"}, args...)...)
		if code != cli.ExitOK {
			t.Fatalf("exit %d: %s", code, errb)
		}
		var doc report.DoctorReport
		if err := json.Unmarshal([]byte(out), &doc); err != nil {
			t.Fatal(err)
		}
		var b strings.Builder
		for _, f := range doc.Findings {
			b.WriteString(f.ID + ";")
		}
		return b.String()
	}
	real1, real2 := ids(), ids()
	if real1 == "" || real1 != real2 {
		t.Fatalf("ids entre ejecuciones: %q %q", real1, real2)
	}
	link := filepath.Join(env.tmp, "link")
	if err := os.Symlink(env.repo, link); err != nil {
		t.Fatal(err)
	}
	var out, errb bytes.Buffer
	if code := env.app(&out, &errb, false).Execute([]string{"doctor", "--json", "--root", filepath.Join(env.tmp, "empty"), "--repo", link}); code != cli.ExitOK {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	var doc report.DoctorReport
	if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Findings) != 1 || doc.Findings[0].ID+";" != real1 {
		t.Errorf("id por symlink %v distinto del real %q", doc.Findings, real1)
	}
}

// --offline: sin llamadas a gh, checks skipped.
func TestDoctorOffline(t *testing.T) {
	env := newDocEnv(t, findLow)
	code, out, errb := env.doctor("--json", "--offline", "--fail-on", "info")
	if code != cli.ExitOK {
		t.Fatalf("exit %d\n%s", code, errb)
	}
	var doc report.DoctorReport
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Findings) != 0 || !doc.Offline {
		t.Errorf("%+v", doc)
	}
	for _, c := range doc.ChecksRun {
		if c.Status != "skipped" {
			t.Errorf("%+v", c)
		}
	}
	if r := doc.ChecksRun[0]; r.Check != "gh.auth.broad_scopes" || r.Reason == nil || *r.Reason != "--offline" {
		t.Errorf("%+v", r)
	}
}

// CERO ESCRITURAS también con doctor: nada de .git, índice ni árbol cambia.
func TestDoctorZeroWrites(t *testing.T) {
	root, repos := fixturesRoot(t)
	env := newDocEnv(t, findLow)
	all := append(append([]string{}, repos...), env.repo)
	before := map[string]string{}
	for _, r := range all {
		before[r] = gittest.Snapshot(t, r)
	}
	time.Sleep(20 * time.Millisecond)
	var o1, e1, o2, e2 bytes.Buffer
	if code := realApp(t, &o1, &e1).Execute([]string{"doctor", "--json", "--root", root}); code != cli.ExitOK {
		t.Fatalf("exit %d\n%s", code, e1.String())
	}
	if code := env.app(&o2, &e2, false).Execute([]string{"doctor", "--root", env.root}); code != cli.ExitOK {
		t.Fatalf("exit %d\n%s", code, e2.String())
	}
	for _, r := range all {
		if after := gittest.Snapshot(t, r); after != before[r] {
			t.Errorf("proy doctor modificó %s\n--- antes\n%s\n--- después\n%s", filepath.Base(r), before[r], after)
		}
	}
	if err := schematest.Validate(report.KindDoctor, o1.Bytes()); err != nil {
		t.Fatalf("%v\n%s", err, o1.String())
	}
}

// Clon parcial: ni status ni doctor (con un headRefOid ausente) pueden hacer
// lazy fetch: .git queda idéntico y el promisor no recibe ningún acceso.
func TestPartialCloneStatusAndDoctorZeroWrites(t *testing.T) {
	env := newDocEnv(t, findLow)
	env.write("merged.json", strings.Replace(mustRead(t, filepath.Join(env.ghData, "merged.json")), `"headRefOid":"`, `"headRefOid":"ab`, 1))
	sentinel := filepath.Join(env.tmp, "PROMISOR-ACCESSED")
	gittest.Git(t, env.repo, "remote", "add", "lazy", "file:///nonexistent/promisor")
	for k, v := range map[string]string{
		"remote.lazy.promisor": "true", "remote.lazy.partialclonefilter": "blob:none",
		"core.repositoryformatversion": "1", "extensions.partialclone": "lazy",
		"remote.lazy.uploadpack": "touch '" + sentinel + "'; exit 1 #",
	} {
		gittest.Git(t, env.repo, "config", k, v)
	}
	before := gittest.Snapshot(t, env.repo)
	time.Sleep(20 * time.Millisecond)
	for _, cmd := range []string{"status", "doctor"} {
		var out, errb bytes.Buffer
		if code := env.app(&out, &errb, false).Execute([]string{cmd, "--json", "--root", env.root}); code != cli.ExitOK && code != cli.ExitPartial {
			t.Fatalf("%s: exit %d\n%s", cmd, code, errb.String())
		}
	}
	if _, err := os.Stat(sentinel); err == nil {
		t.Fatal("se accedió al remoto promisor")
	}
	if after := gittest.Snapshot(t, env.repo); after != before {
		t.Errorf(".git cambió\n--- antes\n%s\n--- después\n%s", before, after)
	}
}

func mustRead(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p) //nolint:gosec // test
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
