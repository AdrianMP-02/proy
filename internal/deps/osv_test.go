package deps_test

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AdrianMP-02/proy/internal/deps"
	"github.com/AdrianMP-02/proy/internal/runner"
)

const osvVersionOut = "osv-scanner version: 2.7.1\nosv-scanner-scalibr version: 0.5.3\ncommit: abc\nbuilt at: now\n"

const osvVulnOut = `{"results":[{"source":{"path":"%s/package-lock.json","type":"lockfile"},"packages":[
 {"package":{"name":"lodash","version":"4.17.15","ecosystem":"npm"},
  "groups":[{"ids":["GHSA-35jh-r3h4-6jhm"],"aliases":["CVE-2021-23337"],"max_severity":"7.2"},{"ids":["GHSA-xxxx-yyyy-zzzz"],"max_severity":""},{"ids":["GHSA-crit"],"max_severity":"9.8"}],
  "vulnerabilities":[
   {"id":"GHSA-35jh-r3h4-6jhm","database_specific":{"severity":"HIGH"},"affected":[{"package":{"name":"lodash","ecosystem":"npm"},"ranges":[{"events":[{"introduced":"0"},{"fixed":"4.17.21"}]}]}]},
   {"id":"GHSA-xxxx-yyyy-zzzz","database_specific":{"severity":"LOW"},"affected":[]},
   {"id":"GHSA-crit","database_specific":{},"affected":[{"package":{"name":"lodash","ecosystem":"npm"},"ranges":[{"events":[{"fixed":"4.18.0"},{"fixed":"4.17.21"}]}]},{"package":{"name":"other"},"ranges":[{"events":[{"fixed":"9.9.9"}]}]}]}]}]}],
 "experimental_config":{}}`

// osvRunner simula osv-scanner. scan atiende `scan source`.
func osvRunner(scan func(runner.Request) (runner.Result, error)) *fakeRunner {
	return &fakeRunner{h: func(r runner.Request) (runner.Result, error) {
		if r.Tool == runner.OSV && len(r.Args) == 1 && r.Args[0] == "--version" {
			return ok(osvVersionOut, 0)
		}
		if r.Tool == runner.OSV {
			return scan(r)
		}
		return runner.Result{}, fmt.Errorf("unexpected %s", r.Tool)
	}}
}

func vuln(dir string) func(runner.Request) (runner.Result, error) {
	return func(runner.Request) (runner.Result, error) { return ok(fmt.Sprintf(osvVulnOut, dir), 1) }
}

func public(context.Context, deps.Target) deps.Visibility  { return deps.VisPublic }
func private(context.Context, deps.Target) deps.Visibility { return deps.VisPrivate }

func vulnerable(t *testing.T, fr *fakeRunner, opts deps.Options, dir string) (deps.Result, string) {
	t.Helper()
	opts.Runner = fr
	res, ver := deps.New(opts).Vulnerable(context.Background(), []deps.Target{target(dir)})
	return res[0], ver
}

func lockRepo(t *testing.T, extra map[string]string) string {
	t.Helper()
	files := map[string]string{"package.json": "{}", "package-lock.json": "{}"}
	for k, v := range extra {
		files[k] = v
	}
	return mkRepo(t, files)
}

func TestOSVVulnerable(t *testing.T) {
	dir := lockRepo(t, nil)
	fr := osvRunner(vuln(dir))
	r, ver := vulnerable(t, fr, deps.Options{Visibility: public}, dir)
	if r.Status != "ran" || ver != "2.7.1" || len(r.Findings) != 3 {
		t.Fatalf("%+v %s", r, ver)
	}
	by := map[string]deps.Finding{}
	for _, f := range r.Findings {
		by[f.Subject] = f
	}
	high := by["lodash@4.17.15 GHSA-35jh-r3h4-6jhm [package-lock.json]"]
	if high.Severity != "high" || fmt.Sprint(high.Evidence["fixed_in"]) != "[4.17.21]" || fmt.Sprint(high.Evidence["advisory_ids"]) != "[GHSA-35jh-r3h4-6jhm]" ||
		high.Evidence["ecosystem"] != "npm" || high.Evidence["manifest"] != "package-lock.json" || high.Evidence["package"] != "lodash" || high.Evidence["version"] != "4.17.15" {
		t.Errorf("high: %+v", high)
	}
	if f := by["lodash@4.17.15 GHSA-crit [package-lock.json]"]; f.Severity != "critical" || fmt.Sprint(f.Evidence["fixed_in"]) != "[4.17.21 4.18.0]" {
		t.Errorf("critical: %+v", f)
	}
	// sin max_severity: la etiqueta de la fuente (LOW), y si no hay, medium.
	if f := by["lodash@4.17.15 GHSA-xxxx-yyyy-zzzz [package-lock.json]"]; f.Severity != "low" || fmt.Sprint(f.Evidence["fixed_in"]) != "[]" {
		t.Errorf("low: %+v", f)
	}

	// Invocación exacta (§C.3): lockfile explícito, --config vacío propio, sin -r, sin experimentales, sin Dir.
	calls := fr.scanCalls(runner.OSV)
	if len(calls) != 1 {
		t.Fatalf("%d llamadas", len(calls))
	}
	want := "scan source --format json --no-resolve --config " + runner.OSVEmptyConfig + " -L " + runner.OSVStageDir + "/package-lock.json"
	if len(calls[0].Stage) != 1 || string(calls[0].Stage["package-lock.json"]) != "{}" {
		t.Errorf("el lockfile debe ir como copia: %v", calls[0].Stage)
	}
	if joined(calls[0].Args) != want {
		t.Errorf("args:\n%s\nquiero:\n%s", joined(calls[0].Args), want)
	}
	for _, a := range calls[0].Args {
		if strings.HasPrefix(a, "--experimental") || strings.HasPrefix(a, "--x-") || a == "-r" || a == "--recursive" || a == dir {
			t.Errorf("argumento prohibido %q", a)
		}
	}
}

func TestOSVCleanAndSeverityDefault(t *testing.T) {
	dir := lockRepo(t, nil)
	r, ver := vulnerable(t, osvRunner(func(runner.Request) (runner.Result, error) { return ok(`{"results":[],"experimental_config":{}}`, 0) }), deps.Options{Visibility: public}, dir)
	if r.Status != "ran" || len(r.Findings) != 0 || ver != "2.7.1" {
		t.Errorf("%+v", r)
	}
	// Sin severidad en ninguna fuente: medium.
	out := fmt.Sprintf(`{"results":[{"source":{"path":"%s/package-lock.json"},"packages":[{"package":{"name":"a","version":"1.0.0","ecosystem":"npm"},"groups":[{"ids":["OSV-1"]}],"vulnerabilities":[{"id":"OSV-1"}]}]}]}`, dir)
	r, _ = vulnerable(t, osvRunner(func(runner.Request) (runner.Result, error) { return ok(out, 1) }), deps.Options{Visibility: public}, dir)
	if len(r.Findings) != 1 || r.Findings[0].Severity != "medium" {
		t.Errorf("%+v", r)
	}
}

// §C.5: un error, un timeout o una salida vacía NUNCA son «sin vulnerabilidades».
func TestOSVNeverReportsCleanOnFailure(t *testing.T) {
	dir := lockRepo(t, nil)
	other := fmt.Sprintf(`{"results":[{"source":{"path":"%s/yarn.lock"},"packages":[]}]}`, dir)
	cases := map[string]struct {
		h      func(runner.Request) (runner.Result, error)
		status string
		reason string
	}{
		"exit 127 (error)":        {func(runner.Request) (runner.Result, error) { return ok("", 127) }, "error", "failed (exit 127)"},
		"exit 128 (no packages)":  {func(runner.Request) (runner.Result, error) { return ok("", 128) }, "error", "exit 128"},
		"exit 2":                  {func(runner.Request) (runner.Result, error) { return ok(`{"results":[]}`, 2) }, "error", "exit 2"},
		"empty output, exit 0":    {func(runner.Request) (runner.Result, error) { return ok("", 0) }, "error", "unexpected output"},
		"whitespace, exit 0":      {func(runner.Request) (runner.Result, error) { return ok("  \n", 0) }, "error", "unexpected output"},
		"garbage, exit 0":         {func(runner.Request) (runner.Result, error) { return ok("Scanned 1 file", 0) }, "error", "unexpected output"},
		"null results, exit 0":    {func(runner.Request) (runner.Result, error) { return ok(`{"results":null}`, 0) }, "error", "unexpected output"},
		"no results key, exit 0":  {func(runner.Request) (runner.Result, error) { return ok(`{}`, 0) }, "error", "unexpected output"},
		"empty output, exit 1":    {func(runner.Request) (runner.Result, error) { return ok("", 1) }, "error", "unexpected output"},
		"exit 1 without vulns":    {func(runner.Request) (runner.Result, error) { return ok(`{"results":[]}`, 1) }, "error", "without reporting"},
		"exit 0 with vulns":       {func(runner.Request) (runner.Result, error) { return ok(fmt.Sprintf(osvVulnOut, dir), 0) }, "error", "exit code 0"},
		"timeout":                 {func(runner.Request) (runner.Result, error) { return runner.Result{}, runner.ErrTimeout }, "error", "timed out"},
		"output limit":            {func(runner.Request) (runner.Result, error) { return runner.Result{}, runner.ErrOutputLimit }, "error", "output_limit"},
		"killed":                  {func(runner.Request) (runner.Result, error) { return runner.Result{ExitCode: -1}, nil }, "error", "exit -1"},
		"run error":               {func(runner.Request) (runner.Result, error) { return runner.Result{}, errors.New("boom") }, "error", "could not be run"},
		"result for unknown file": {func(runner.Request) (runner.Result, error) { return ok(other, 0) }, "error", "unexpected output"},
		"bad package name": {func(runner.Request) (runner.Result, error) {
			return ok(strings.Replace(fmt.Sprintf(osvVulnOut, dir), `"lodash","version"`, `"lo dash;rm","version"`, 1), 1)
		}, "error", "unexpected output"},
		"trailing data": {func(runner.Request) (runner.Result, error) { return ok(`{"results":[]} {"results":[]}`, 0) }, "error", "unexpected output"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			r, _ := vulnerable(t, osvRunner(tc.h), deps.Options{Visibility: public}, dir)
			if r.Status != tc.status || !strings.Contains(r.Reason, tc.reason) || len(r.Findings) != 0 {
				t.Errorf("%+v", r)
			}
		})
	}
}

func TestOSVNotInstalledOrOld(t *testing.T) {
	dir := lockRepo(t, nil)
	missing := &fakeRunner{h: func(runner.Request) (runner.Result, error) { return runner.Result{}, runner.ErrToolMissing }}
	r, ver := vulnerable(t, missing, deps.Options{Visibility: public}, dir)
	if r.Status != "skipped" || !strings.Contains(r.Reason, "osv-scanner not found in PATH") || !strings.Contains(r.Reason, "install") || ver != "" {
		t.Errorf("%+v", r)
	}
	for name, out := range map[string]string{
		"old":   "osv-scanner version: 2.3.5\n",
		"v1":    "osv-scanner version: 1.9.2\n",
		"junk":  "hello",
		"empty": "",
	} {
		t.Run(name, func(t *testing.T) {
			fr := &fakeRunner{h: func(runner.Request) (runner.Result, error) { return ok(out, 0) }}
			r, _ := vulnerable(t, fr, deps.Options{Visibility: public}, dir)
			if r.Status != "skipped" || len(fr.scanCalls(runner.OSV)) != 0 {
				t.Errorf("%+v", r)
			}
			if name == "old" && !strings.Contains(r.Reason, "older than the minimum 2.7.1") {
				t.Errorf("%s", r.Reason)
			}
		})
	}
	failing := &fakeRunner{h: func(runner.Request) (runner.Result, error) { return ok("", 3) }}
	if r, _ := vulnerable(t, failing, deps.Options{Visibility: public}, dir); r.Status != "skipped" {
		t.Errorf("%+v", r)
	}
}

func TestOSVModesAndVisibility(t *testing.T) {
	dir := lockRepo(t, nil)
	clean := func(runner.Request) (runner.Result, error) { return ok(`{"results":[]}`, 0) }
	allow := func(string) bool { return true }
	cases := []struct {
		name      string
		opts      deps.Options
		status    string
		reason    string
		scans     int
		visCalled bool
		offline   bool
	}{
		{"auto public", deps.Options{Visibility: public}, "ran", "", 1, true, false},
		{"auto no remote", deps.Options{Visibility: func(context.Context, deps.Target) deps.Visibility { return deps.VisNoRemote }}, "ran", "", 1, true, false},
		{"auto private", deps.Options{Visibility: private}, "skipped", deps.ReasonPrivateOSV, 0, true, false},
		{"auto unknown", deps.Options{Visibility: func(context.Context, deps.Target) deps.Visibility { return deps.VisUnknown }}, "skipped", deps.ReasonPrivateOSV, 0, true, false},
		{"auto without visibility function", deps.Options{}, "skipped", deps.ReasonPrivateOSV, 0, false, false},
		{"auto private allowed", deps.Options{Visibility: private, OSVAllowPrivate: allow}, "ran", "", 1, false, false},
		{"auto private not allowed", deps.Options{Visibility: private, OSVAllowPrivate: func(string) bool { return false }}, "skipped", deps.ReasonPrivateOSV, 0, true, false},
		{"online private still needs allow", deps.Options{OSV: "online", Visibility: private}, "skipped", deps.ReasonPrivateOSV, 0, true, false},
		{"online unknown still needs allow", deps.Options{OSV: "online"}, "skipped", deps.ReasonPrivateOSV, 0, false, false},
		{"online public", deps.Options{OSV: "online", Visibility: public}, "ran", "", 1, true, false},
		{"online private allowed", deps.Options{OSV: "online", Visibility: private, OSVAllowPrivate: allow}, "ran", "", 1, false, false},
		{"offline mode", deps.Options{OSV: "offline", Visibility: private}, "ran", "", 1, false, true},
		{"off", deps.Options{OSV: "off", Visibility: public}, "skipped", deps.ReasonOSVOff, 0, false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			called := false
			vis := tc.opts.Visibility
			if vis != nil {
				tc.opts.Visibility = func(ctx context.Context, tg deps.Target) deps.Visibility { called = true; return vis(ctx, tg) }
			}
			fr := osvRunner(clean)
			r, _ := vulnerable(t, fr, tc.opts, dir)
			if r.Status != tc.status || r.Reason != tc.reason || len(fr.scanCalls(runner.OSV)) != tc.scans || called != tc.visCalled {
				t.Fatalf("%+v scans=%d visCalled=%v", r, len(fr.scanCalls(runner.OSV)), called)
			}
			if tc.scans == 1 {
				a := fr.scanCalls(runner.OSV)[0].Args
				if hasArg(a, runner.OSVFlagOfflineVulns) != tc.offline || hasArg(a, runner.OSVFlagDownloadDBs) != tc.offline {
					t.Errorf("offline flags: %v", a)
				}
			}
		})
	}
}

// Un osv-scanner.toml del repo que intenta suprimir avisos no se aplica: se
// pasa SIEMPRE el --config vacío propio y el repo nunca es argumento ni Dir.
func TestOSVRepoConfigCannotSuppress(t *testing.T) {
	dir := lockRepo(t, map[string]string{"osv-scanner.toml": "[[IgnoredVulns]]\nid = \"GHSA-35jh-r3h4-6jhm\"\nignoreUntil = 2999-01-01T00:00:00Z\n"})
	fr := osvRunner(vuln(dir))
	r, _ := vulnerable(t, fr, deps.Options{Visibility: public}, dir)
	if len(r.Findings) != 3 {
		t.Fatalf("el aviso debe seguir apareciendo: %+v", r)
	}
	c := fr.scanCalls(runner.OSV)[0]
	if c.Dir != "" || !hasArg(c.Args, runner.OSVEmptyConfig) || strings.Contains(joined(c.Args), "osv-scanner.toml") {
		t.Errorf("%+v", c)
	}
}

func TestOSVLockfilesOfEveryEcosystemAndNoRecursion(t *testing.T) {
	dir := mkRepo(t, map[string]string{
		"package-lock.json": "{}", "pnpm-lock.yaml": "x", "yarn.lock": "x", "uv.lock": "x", "poetry.lock": "x",
		"gradle.lockfile": "x", "pubspec.lock": "x", "pom.xml": "x", "Cargo.lock": "x", "go.mod": "x", "package.json": "{}",
		"sub/package-lock.json": "{}", "requirements.txt": "x",
	})
	fr := osvRunner(func(runner.Request) (runner.Result, error) { return ok(`{"results":[]}`, 0) })
	vulnerable(t, fr, deps.Options{Visibility: public}, dir)
	a := fr.scanCalls(runner.OSV)[0].Args
	var got []string
	for i, x := range a {
		if x == "-L" {
			got = append(got, filepath.Base(a[i+1]))
			if filepath.Dir(a[i+1]) != runner.OSVStageDir {
				t.Errorf("el lockfile debe ser una copia, no la ruta del repo: %s", a[i+1])
			}
		}
	}
	if c := fr.scanCalls(runner.OSV)[0]; len(c.Stage) != 7 || strings.Contains(joined(c.Args), dir) {
		t.Errorf("stage=%d args=%v", len(c.Stage), c.Args)
	}
	want := "package-lock.json pnpm-lock.yaml yarn.lock uv.lock poetry.lock gradle.lockfile pubspec.lock"
	if strings.Join(got, " ") != want {
		t.Errorf("lockfiles: %v", got)
	}
}

func TestOSVNoLockfileIsSkippedWithReason(t *testing.T) {
	cases := map[string]struct {
		files  map[string]string
		reason string
	}{
		"pyproject without lockfile": {map[string]string{"pyproject.toml": "[project]"}, "pyproject.toml has no lockfile"},
		"npm without lockfile":       {map[string]string{"package.json": "{}"}, "npm: no lockfile"},
		"nothing":                    {map[string]string{"README.md": "x"}, "no supported lockfile"},
		"only unsupported":           {map[string]string{"pom.xml": "x", "Cargo.lock": "x"}, "no supported lockfile"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			dir := mkRepo(t, tc.files)
			fr := osvRunner(func(runner.Request) (runner.Result, error) { t.Error("sin escaneo"); return runner.Result{}, nil })
			r, _ := vulnerable(t, fr, deps.Options{Visibility: public}, dir)
			if r.Status != "skipped" || !strings.Contains(r.Reason, tc.reason) || len(fr.callsTo(runner.OSV)) != 0 {
				t.Errorf("%+v", r)
			}
		})
	}
}

func TestOSVSymlinkedLockfileIsNotPassed(t *testing.T) {
	dir := mkRepo(t, map[string]string{"package.json": "{}"})
	outside := mkRepo(t, map[string]string{"x.json": "{}"})
	if err := osSymlink(filepath.Join(outside, "x.json"), filepath.Join(dir, "package-lock.json")); err != nil {
		t.Fatal(err)
	}
	fr := osvRunner(func(runner.Request) (runner.Result, error) { t.Error("sin escaneo"); return runner.Result{}, nil })
	r, _ := vulnerable(t, fr, deps.Options{Visibility: public}, dir)
	if r.Status != "skipped" || !strings.Contains(r.Reason, "regular file") {
		t.Errorf("%+v", r)
	}
}

func TestOSVDuplicateAdvisoryInTwoLockfiles(t *testing.T) {
	dir := mkRepo(t, map[string]string{"package-lock.json": "{}", "yarn.lock": "x"})
	pkg := func(file string) string {
		return fmt.Sprintf(`{"source":{"path":"%s/%s"},"packages":[{"package":{"name":"a","version":"1.0.0","ecosystem":"npm"},"groups":[{"ids":["GHSA-1"],"max_severity":"5"}],"vulnerabilities":[{"id":"GHSA-1"}]}]}`, dir, file)
	}
	out := `{"results":[` + pkg("package-lock.json") + `,` + pkg("yarn.lock") + `]}`
	r, _ := vulnerable(t, osvRunner(func(runner.Request) (runner.Result, error) { return ok(out, 1) }), deps.Options{Visibility: public}, dir)
	if len(r.Findings) != 2 || r.Findings[0].Subject != "a@1.0.0 GHSA-1 [package-lock.json]" || r.Findings[1].Subject != "a@1.0.0 GHSA-1 [yarn.lock]" {
		t.Errorf("%+v", r.Findings)
	}
}

// El id del hallazgo es estable: id canónico (el primer GHSA-, si no el menor),
// manifest siempre en el subject, y un mismo (paquete, versión, aviso) dos veces
// en un lockfile es un solo hallazgo. Sin puntuación manda la etiqueta máxima.
func TestOSVStableSubjectDedupeAndMaxLabel(t *testing.T) {
	dir := lockRepo(t, nil)
	out := fmt.Sprintf(`{"results":[{"source":{"path":"%s/package-lock.json"},"packages":[{"package":{"name":"a","version":"1.0.0","ecosystem":"npm"},
	"groups":[{"ids":["OSV-2024-9","GHSA-zzzz","GHSA-aaaa","CVE-1"]},{"ids":["GHSA-aaaa","CVE-1","OSV-2024-9","GHSA-zzzz"]},{"ids":["OSV-5","OSV-1"]}],
	"vulnerabilities":[{"id":"GHSA-zzzz","database_specific":{"severity":"LOW"}},{"id":"GHSA-aaaa","database_specific":{"severity":"CRITICAL"}},{"id":"CVE-1"},{"id":"OSV-2024-9","database_specific":{"severity":"MODERATE"}},
	{"id":"OSV-5","database_specific":{"severity":"MODERATE"}},{"id":"OSV-1","database_specific":{"severity":"LOW"}}]}]}]}`, dir)
	r, _ := vulnerable(t, osvRunner(func(runner.Request) (runner.Result, error) { return ok(out, 1) }), deps.Options{Visibility: public}, dir)
	if len(r.Findings) != 2 {
		t.Fatalf("%+v", r.Findings)
	}
	by := map[string]deps.Finding{}
	for _, f := range r.Findings {
		by[f.Subject] = f
	}
	g := by["a@1.0.0 GHSA-aaaa [package-lock.json]"]
	if g.Severity != "critical" || fmt.Sprint(g.Evidence["advisory_ids"]) != "[CVE-1 GHSA-aaaa GHSA-zzzz OSV-2024-9]" {
		t.Errorf("grupo GHSA: %+v", g)
	}
	if o := by["a@1.0.0 OSV-1 [package-lock.json]"]; o.Severity != "medium" { // máxima de {LOW, MODERATE}
		t.Errorf("grupo OSV: %+v", o)
	}
}

func TestVersionOnceAcrossRepos(t *testing.T) {
	a, b := lockRepo(t, nil), lockRepo(t, nil)
	fr := osvRunner(func(runner.Request) (runner.Result, error) { return ok(`{"results":[]}`, 0) })
	res, _ := deps.New(deps.Options{Runner: fr, Visibility: public}).Vulnerable(context.Background(), []deps.Target{target(a), target(b)})
	if res[0].Status != "ran" || res[1].Status != "ran" {
		t.Fatalf("%+v", res)
	}
	versions := 0
	for _, c := range fr.callsTo(runner.OSV) {
		if len(c.Args) == 1 {
			versions++
		}
	}
	if versions != 1 || len(fr.scanCalls(runner.OSV)) != 2 {
		t.Errorf("versiones=%d escaneos=%d", versions, len(fr.scanCalls(runner.OSV)))
	}
}

// Los lockfiles se leen con el presupuesto restante del tope total: dos de 20 MiB
// superan los 32 MiB y osv-scanner no llega a ejecutarse.
func TestOSVTotalLockfileBudget(t *testing.T) {
	big := strings.Repeat("a", 20<<20)
	dir := mkRepo(t, map[string]string{"package-lock.json": big, "uv.lock": big})
	scans := 0
	fr := osvRunner(func(runner.Request) (runner.Result, error) { scans++; return ok(`{"results":[]}`, 0) })
	res, _ := vulnerable(t, fr, deps.Options{Visibility: public}, dir)
	if res.Status != "error" || !strings.Contains(res.Reason, "total size limit") || scans != 0 {
		t.Fatalf("%+v scans=%d", res, scans)
	}
}
