package cli_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AdrianMP-02/proy/internal/cli"
	"github.com/AdrianMP-02/proy/internal/report"
	"github.com/AdrianMP-02/proy/internal/runner/gittest"
	"github.com/AdrianMP-02/proy/internal/schematest"
)

// writeCfg escribe un fichero de configuración con exclusiones y devuelve su ruta.
func (e *docEnv) writeCfg(body string) string {
	e.t.Helper()
	p := filepath.Join(e.tmp, "excl.toml")
	if err := os.WriteFile(p, []byte("config_version = 1\n"+body), 0o600); err != nil {
		e.t.Fatal(err)
	}
	return p
}

type run struct {
	code           int
	stdout, stderr string
}

func (e *docEnv) runApp(mut func(*cli.App), args ...string) run {
	e.t.Helper()
	var out, errb bytes.Buffer
	app := e.app(&out, &errb, false)
	if mut != nil {
		mut(app)
	}
	code := app.Execute(append([]string{"doctor", "--root", e.root}, args...))
	return run{code, out.String(), errb.String()}
}

func decode(t *testing.T, s string) report.DoctorReport {
	t.Helper()
	if err := schematest.Validate(report.KindDoctor, []byte(s)); err != nil {
		t.Fatalf("%v\n%s", err, s)
	}
	var d report.DoctorReport
	if err := json.Unmarshal([]byte(s), &d); err != nil {
		t.Fatal(err)
	}
	return d
}

// El índice de regla es base 1 en los cuatro sitios (ADR-0005 §1): Exclusion.Index,
// JSON rule, #K de stderr y columna RULE. La 2 caduca, la 3 excluye y la 1 no casa.
func TestExclusionIndexIsOneBasedEverywhere(t *testing.T) {
	env := newDocEnv(t, findLow)
	cfg := env.writeCfg(`
[[doctor.exclusions]]
check = "git.branch.orphan"
subject = "nada"
reason = "no casa con nada"

[[doctor.exclusions]]
check = "git.branch.merged_pr_alive"
subject = "feature"
reason = "caducada"
until = 2026-12-05

[[doctor.exclusions]]
check = "git.branch.merged_pr_alive"
subject = "feature"
reason = "rama aceptada"
until = 2027-01-01
`)
	r := env.runApp(nil, "--config", cfg, "--json")
	if r.code != cli.ExitOK {
		t.Fatalf("exit %d\n%s", r.code, r.stderr)
	}
	d := decode(t, r.stdout)
	if len(d.Findings) != 0 || len(d.Excluded) != 1 || d.Summary.Total != 0 {
		t.Fatalf("findings=%d excluded=%d total=%d", len(d.Findings), len(d.Excluded), d.Summary.Total)
	}
	if ex := d.Excluded[0]; ex.Exclusion.Rule != 3 || ex.Exclusion.Reason != "rama aceptada" || ex.Exclusion.Until == nil || *ex.Exclusion.Until != "2027-01-01" || ex.Finding.Subject != "feature" {
		t.Errorf("%+v", ex)
	}
	// La regla 2 caducó (hoy es 2026-12-06 UTC) y casaría: el hallazgo lo excluye la 3.
	for _, want := range []string{
		"exclusion #2 (git.branch.merged_pr_alive) expired on 2026-12-05; its findings are reported again",
		"notice: exclusion #1 (git.branch.orphan) matched no finding",
	} {
		if !strings.Contains(r.stderr, want) {
			t.Errorf("stderr sin %q:\n%s", want, r.stderr)
		}
	}
	if strings.Contains(r.stderr, "exclusion #3") || strings.Contains(r.stderr, "exclusion #0") {
		t.Errorf("stderr:\n%s", r.stderr)
	}
	// Tabla: --show-excluded muestra RULE = 3.
	h := env.runApp(nil, "--config", cfg, "--show-excluded")
	if h.code != cli.ExitOK || !strings.Contains(h.stdout, "No findings (1 excluded by configuration).") {
		t.Fatalf("exit %d\n%s", h.code, h.stdout)
	}
	var found bool
	for _, line := range strings.Split(h.stdout, "\n") {
		f := strings.Fields(line)
		if len(f) >= 7 && f[0] == "low" && f[4] == "3" && f[5] == "rama" {
			found = true
		}
	}
	if !found {
		t.Errorf("columna RULE != 3:\n%s", h.stdout)
	}
	if !strings.Contains(h.stdout, "SEVERITY  CHECK") || !strings.Contains(h.stdout, "RULE") || !strings.Contains(h.stdout, "REASON") || !strings.Contains(h.stdout, "UNTIL") {
		t.Errorf("tabla EXCLUDED:\n%s", h.stdout)
	}
}

func TestExclusionRuleNumberIsFilePosition(t *testing.T) {
	// doctor.Exclusion.Index del excluido vale 3: lo fija la conversión de config a doctor.
	env := newDocEnv(t, findLow)
	cfg := env.writeCfg(`
[[doctor.exclusions]]
check = "deps.outdated"
reason = "r1"
[[doctor.exclusions]]
check = "git.branch.orphan"
reason = "r2"
[[doctor.exclusions]]
check = "git.branch.merged_pr_alive"
reason = "r3"
`)
	d := decode(t, env.runApp(nil, "--config", cfg, "--json").stdout)
	if len(d.Excluded) != 1 || d.Excluded[0].Exclusion.Rule != 3 {
		t.Fatalf("%+v", d.Excluded)
	}
}

func TestExclusionExpiryBoundaryUTC(t *testing.T) {
	cfgBody := `
[[doctor.exclusions]]
check = "git.branch.merged_pr_alive"
reason = "hasta el día 6"
until = 2026-12-06
`
	for name, tc := range map[string]struct {
		now     time.Time
		expired bool
	}{
		"23:59:59Z del día until: vigente": {time.Date(2026, 12, 6, 23, 59, 59, 0, time.UTC), false},
		"00:00:00Z del día siguiente":      {time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC), true},
		// 23:30 en UTC-5 ya es día 7 en UTC: manda UTC, no la hora local.
		"zona horaria local no cuenta": {time.Date(2026, 12, 6, 23, 30, 0, 0, time.FixedZone("x", -5*3600)), true},
	} {
		t.Run(name, func(t *testing.T) {
			env := newDocEnv(t, findLow)
			cfg := env.writeCfg(cfgBody)
			r := env.runApp(func(a *cli.App) { a.Now = func() time.Time { return tc.now } }, "--config", cfg, "--json", "--fail-on", "low")
			d := decode(t, r.stdout)
			if tc.expired {
				if r.code != cli.ExitFindings || len(d.Findings) != 1 || len(d.Excluded) != 0 || !strings.Contains(r.stderr, "exclusion #1 (git.branch.merged_pr_alive) expired on 2026-12-06") {
					t.Errorf("exit %d findings=%d excluded=%d\n%s", r.code, len(d.Findings), len(d.Excluded), r.stderr)
				}
			} else if r.code != cli.ExitOK || len(d.Findings) != 0 || len(d.Excluded) != 1 || strings.Contains(r.stderr, "expired") {
				t.Errorf("exit %d findings=%d excluded=%d\n%s", r.code, len(d.Findings), len(d.Excluded), r.stderr)
			}
		})
	}
}

func TestExcludedDoesNotTriggerFailOn(t *testing.T) {
	env := newDocEnv(t, findMedium)
	cfg := env.writeCfg("[[doctor.exclusions]]\ncheck = \"git.branch.merged_pr_alive\"\nreason = \"aceptado\"\n")
	if r := env.runApp(nil, "--config", cfg, "--json", "--fail-on", "medium"); r.code != cli.ExitOK {
		t.Fatalf("exit %d: %s", r.code, r.stderr)
	}
	// Con --no-exclusions (flag y env) vuelve el código 1 y excluded es [].
	for name, args := range map[string][]string{"flag": {"--no-exclusions"}, "flag false+env": nil} {
		t.Run(name, func(t *testing.T) {
			r := env.runApp(func(a *cli.App) {
				if args == nil {
					a.Getenv = func(k string) string {
						if k == "PROY_NO_EXCLUSIONS" {
							return "true"
						}
						return ""
					}
				}
			}, append([]string{"--config", cfg, "--json", "--fail-on", "medium"}, args...)...)
			d := decode(t, r.stdout)
			if r.code != cli.ExitFindings || len(d.Findings) != 1 || len(d.Excluded) != 0 {
				t.Errorf("exit %d findings=%d excluded=%d", r.code, len(d.Findings), len(d.Excluded))
			}
		})
	}
	// Una variable no booleana es error de uso.
	r := env.runApp(func(a *cli.App) {
		a.Getenv = func(k string) string { return map[string]string{"PROY_SHOW_EXCLUDED": "quizás"}[k] }
	}, "--config", cfg)
	if r.code != cli.ExitUsage || !strings.Contains(r.stderr, "PROY_SHOW_EXCLUDED must be a boolean") {
		t.Errorf("exit %d: %s", r.code, r.stderr)
	}
	r = env.runApp(func(a *cli.App) {
		a.Getenv = func(k string) string { return map[string]string{"PROY_NO_EXCLUSIONS": "x"}[k] }
	}, "--config", cfg)
	if r.code != cli.ExitUsage {
		t.Errorf("exit %d", r.code)
	}
	// El flag gana al entorno.
	r = env.runApp(func(a *cli.App) {
		a.Getenv = func(k string) string { return map[string]string{"PROY_NO_EXCLUSIONS": "true"}[k] }
	}, "--config", cfg, "--no-exclusions=false", "--json")
	if d := decode(t, r.stdout); len(d.Excluded) != 1 {
		t.Errorf("el flag explícito debe ganar al entorno: %+v", d.Excluded)
	}
}

func TestShowExcludedEnv(t *testing.T) {
	env := newDocEnv(t, findLow)
	cfg := env.writeCfg("[[doctor.exclusions]]\ncheck = \"git.branch.merged_pr_alive\"\nreason = \"aceptado\"\n")
	r := env.runApp(nil, "--config", cfg)
	if !strings.Contains(r.stdout, "1 finding excluded by configuration. Use --show-excluded to list them.") || strings.Contains(r.stdout, "EXCLUDED") {
		t.Errorf("sin flag:\n%s", r.stdout)
	}
	r = env.runApp(func(a *cli.App) {
		a.Getenv = func(k string) string { return map[string]string{"PROY_SHOW_EXCLUDED": "1"}[k] }
	}, "--config", cfg)
	if !strings.Contains(r.stdout, "EXCLUDED") || !strings.Contains(r.stdout, "aceptado") {
		t.Errorf("con PROY_SHOW_EXCLUDED:\n%s", r.stdout)
	}
}

// reason pasa por T14 (token redactado) y T16 (sin escapes de terminal).
func TestExclusionReasonIsSanitized(t *testing.T) {
	env := newDocEnv(t, findLow)
	token := "gh" + "p_" + strings.Repeat("A", 36)
	cfg := env.writeCfg("[[doctor.exclusions]]\ncheck = \"git.branch.merged_pr_alive\"\nreason = \"pegué " + token + " por error\"\n")
	for _, args := range [][]string{{"--json"}, {"--show-excluded"}} {
		r := env.runApp(nil, append([]string{"--config", cfg}, args...)...)
		if strings.Contains(r.stdout, token) || strings.Contains(r.stderr, token) || !strings.Contains(r.stdout, "***") {
			t.Errorf("%v: token sin redactar:\n%s\n%s", args, r.stdout, r.stderr)
		}
	}
}

func TestInvalidExclusionIsUsageError(t *testing.T) {
	env := newDocEnv(t, findLow)
	cfg := env.writeCfg("[[doctor.exclusions]]\ncheck = \"deps.outdated\"\nreason = \"r\"\nuntil = \"2027-01-09\"\n")
	r := env.runApp(nil, "--config", cfg, "--json")
	if r.code != cli.ExitUsage || r.stdout != "" || !strings.Contains(r.stderr, "doctor.exclusions[1].until") {
		t.Errorf("exit %d\n%s%s", r.code, r.stdout, r.stderr)
	}
	// status ignora las reglas pero la configuración se valida igual.
	var out, errb bytes.Buffer
	if code := env.app(&out, &errb, false).Execute([]string{"status", "--root", env.root, "--config", cfg}); code != cli.ExitUsage {
		t.Errorf("status: exit %d", code)
	}
}

func TestStatusIgnoresExclusions(t *testing.T) {
	env := newDocEnv(t, findLow)
	cfg := env.writeCfg("[[doctor.exclusions]]\ncheck = \"deps.outdated\"\nreason = \"r\"\n")
	var out, errb bytes.Buffer
	if code := env.app(&out, &errb, false).Execute([]string{"status", "--root", env.root, "--config", cfg, "--json"}); code != cli.ExitOK {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	if err := schematest.Validate(report.KindStatus, out.Bytes()); err != nil {
		t.Fatal(err)
	}
}

// Cero escrituras con una configuración con exclusiones (ADR-0005 §5.5).
func TestDoctorWithExclusionsZeroWrites(t *testing.T) {
	root, repos := fixturesRoot(t)
	env := newDocEnv(t, findLow)
	all := append(append([]string{}, repos...), env.repo)
	before := map[string]string{}
	for _, r := range all {
		before[r] = gittest.Snapshot(t, r)
	}
	env.app(&bytes.Buffer{}, &bytes.Buffer{}, false) // crea el gh falso (parte del montaje, no de proy)
	cfg := env.writeCfg(`
[[doctor.exclusions]]
check = "git.branch.merged_pr_alive"
reason = "aceptado"
until = 2027-01-01
[[doctor.exclusions]]
check = "git.branch.orphan"
repo = "` + root + `/**"
reason = "fixtures"
`)
	treeBefore := listTree(t, env.tmp, root)
	time.Sleep(20 * time.Millisecond)
	var o1, e1 bytes.Buffer
	if code := realApp(t, &o1, &e1).Execute([]string{"doctor", "--json", "--config", cfg, "--root", root}); code != cli.ExitOK {
		t.Fatalf("exit %d\n%s", code, e1.String())
	}
	if r := env.runApp(nil, "--config", cfg, "--show-excluded"); r.code != cli.ExitOK {
		t.Fatalf("exit %d\n%s", r.code, r.stderr)
	}
	for _, r := range all {
		if after := gittest.Snapshot(t, r); after != before[r] {
			t.Errorf("proy doctor con exclusiones modificó %s\n--- antes\n%s\n--- después\n%s", filepath.Base(r), before[r], after)
		}
	}
	if after := listTree(t, env.tmp, root); after != treeBefore {
		t.Errorf("aparecieron o desaparecieron ficheros:\n%s\n---\n%s", treeBefore, after)
	}
}

func listTree(t *testing.T, dirs ...string) string {
	t.Helper()
	var b strings.Builder
	for _, d := range dirs {
		_ = filepath.Walk(d, func(p string, fi os.FileInfo, err error) error {
			if err == nil && !strings.Contains(p, "/.git/") {
				b.WriteString(p + "\n")
			}
			return nil
		})
	}
	return b.String()
}
