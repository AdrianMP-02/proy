package doctor_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/AdrianMP-02/proy/internal/doctor"
	"github.com/AdrianMP-02/proy/internal/runner"
	"github.com/AdrianMP-02/proy/internal/runner/gittest"
)

const (
	osvVersion = "osv-scanner version: 2.7.1\nosv-scanner-scalibr version: 0.5.3\n"
	npmOut     = `{"vite":{"wanted":"6.0.1","latest":"6.0.7"},"left-pad":{"wanted":"1.0.0","latest":"2.0.0"}}`
	lockfile   = `{"lockfileVersion":3,"packages":{"node_modules/vite":{"version":"6.0.1"},"node_modules/left-pad":{"version":"1.0.0"}}}`
	manifest   = `{"dependencies":{"vite":"6.0.1"},"devDependencies":{"left-pad":"1.0.0"}}`
)

func osvOut(dir string) string {
	return fmt.Sprintf(`{"results":[{"source":{"path":"%s/package-lock.json"},"packages":[{"package":{"name":"vite","version":"6.0.1","ecosystem":"npm"},
	"groups":[{"ids":["GHSA-aaaa"],"max_severity":"8.0"}],"vulnerabilities":[{"id":"GHSA-aaaa","affected":[{"package":{"name":"vite"},"ranges":[{"events":[{"fixed":"6.0.9"}]}]}]}]}]}]}`, dir)
}

// toolsFor simula npm, uv y osv-scanner. scanned cuenta las ejecuciones de osv.
func toolsFor(dir string, scanned *int) func(runner.Request) (runner.Result, error) {
	return func(req runner.Request) (runner.Result, error) {
		switch req.Tool {
		case runner.NPM:
			return runner.Result{Stdout: []byte(npmOut), ExitCode: 1}, nil
		case runner.OSV:
			if len(req.Args) == 1 {
				return runner.Result{Stdout: []byte(osvVersion)}, nil
			}
			*scanned++
			return runner.Result{Stdout: []byte(osvOut(dir)), ExitCode: 1}, nil
		}
		return runner.Result{Stdout: []byte("[]")}, nil
	}
}

func depsRepo(t *testing.T) string {
	t.Helper()
	dir := newRepo(t)
	gittest.Write(t, dir, "package.json", manifest)
	gittest.Write(t, dir, "package-lock.json", lockfile)
	return dir
}

func depsDoctor(t *testing.T, gh *fakeGH, tools func(runner.Request) (runner.Result, error), o doctor.Options, dirs ...string) doctor.Result {
	t.Helper()
	rn := newRunner(t, gh)
	rn.tools = tools
	o.Checks = []string{doctor.CheckOutdated, doctor.CheckVulnerable}
	res, _ := runDoctor(t, rn, o, dirs...)
	return res
}

func TestDepsEndToEnd(t *testing.T) {
	dir := depsRepo(t)
	scanned := 0
	gh := &fakeGH{Vis: "PUBLIC"}
	res := depsDoctor(t, gh, toolsFor(dir, &scanned), doctor.Options{}, dir)

	out, vul := checkRun(t, res, doctor.CheckOutdated), checkRun(t, res, doctor.CheckVulnerable)
	if out.Status != "ran" || reasonOf(out) != "" {
		t.Errorf("outdated: %+v (%s)", out, reasonOf(out))
	}
	if vul.Status != "ran" || reasonOf(vul) != "osv-scanner 2.7.1" {
		t.Errorf("vulnerable: %+v (%s)", vul, reasonOf(vul))
	}
	if scanned != 1 {
		t.Errorf("osv ejecutado %d veces", scanned)
	}
	left := find(t, res, doctor.CheckOutdated, "npm:left-pad")
	if left.Severity != "low" || left.Evidence["current"] != "1.0.0" || left.Repo == nil || *left.Repo != dir || left.FixHint != nil {
		t.Errorf("%+v", left)
	}
	if left.ID != doctor.FindingID(doctor.CheckOutdated, dir, "npm:left-pad") {
		t.Errorf("id %s", left.ID)
	}
	v := find(t, res, doctor.CheckVulnerable, "vite@6.0.1 GHSA-aaaa [package-lock.json]")
	if v.Severity != "high" || fmt.Sprint(v.Evidence["fixed_in"]) != "[6.0.9]" {
		t.Errorf("%+v", v)
	}
	// Orden: severidad descendente (high, low, info).
	var sev []string
	for _, f := range res.Findings {
		sev = append(sev, f.Severity)
	}
	if strings.Join(sev, ",") != "high,low,info" {
		t.Errorf("orden: %v", sev)
	}
	// La visibilidad se consultó UNA vez, con la forma permitida.
	var views int
	for _, c := range gh.Calls() {
		if strings.HasPrefix(c, "repo view") {
			views++
			if c != "repo view -R github.com/o/r --json visibility" {
				t.Errorf("gh: %q", c)
			}
		}
	}
	if views != 1 {
		t.Errorf("repo view: %d", views)
	}
}

func TestDepsPrivateRepoNeedsAllow(t *testing.T) {
	dir := depsRepo(t)
	for name, tc := range map[string]struct {
		gh      *fakeGH
		allow   func(string) bool
		osv     string
		status  string
		scanned int
	}{
		"private":       {&fakeGH{Vis: "PRIVATE"}, nil, "", "skipped", 0},
		"internal":      {&fakeGH{Vis: "INTERNAL"}, nil, "", "skipped", 0},
		"gh fails":      {&fakeGH{}, nil, "", "skipped", 0},
		"private+allow": {&fakeGH{Vis: "PRIVATE"}, func(string) bool { return true }, "", "ran", 1},
		"online":        {&fakeGH{Vis: "PRIVATE"}, nil, "online", "skipped", 0},
		"online+allow":  {&fakeGH{Vis: "PRIVATE"}, func(string) bool { return true }, "online", "ran", 1},
		"online public": {&fakeGH{Vis: "PUBLIC"}, nil, "online", "ran", 1},
		"offline mode":  {&fakeGH{Vis: "PRIVATE"}, nil, "offline", "ran", 1},
		"off":           {&fakeGH{Vis: "PUBLIC"}, nil, "off", "skipped", 0},
	} {
		t.Run(name, func(t *testing.T) {
			scanned := 0
			res := depsDoctor(t, tc.gh, toolsFor(dir, &scanned), doctor.Options{Deps: doctor.DepsOptions{OSV: tc.osv, OSVAllowPrivate: tc.allow}}, dir)
			c := checkRun(t, res, doctor.CheckVulnerable)
			if c.Status != tc.status || scanned != tc.scanned {
				t.Fatalf("%+v (%s) scanned=%d", c, reasonOf(c), scanned)
			}
			if tc.status == "skipped" && tc.osv != "off" && reasonOf(c) != "private or unknown visibility; enable with osv_allow_private" {
				t.Errorf("reason: %s", reasonOf(c))
			}
			if tc.status == "skipped" && len(subjects(res, doctor.CheckVulnerable)) != 0 {
				t.Error("un repo omitido no da hallazgos")
			}
		})
	}
}

func TestDepsOfflineSkipsEverything(t *testing.T) {
	dir := depsRepo(t)
	scanned := 0
	called := 0
	tools := func(r runner.Request) (runner.Result, error) { called++; return toolsFor(dir, &scanned)(r) }
	gh := &fakeGH{Vis: "PUBLIC"}
	res := depsDoctor(t, gh, tools, doctor.Options{Offline: true}, dir)
	for _, id := range []string{doctor.CheckOutdated, doctor.CheckVulnerable} {
		if c := checkRun(t, res, id); c.Status != "skipped" || reasonOf(c) != "--offline" {
			t.Errorf("%s: %+v (%s)", id, c, reasonOf(c))
		}
	}
	if called != 0 || len(res.Findings) != 0 {
		t.Errorf("--offline no debe ejecutar herramientas: %d llamadas", called)
	}
	for _, c := range gh.Calls() {
		if strings.HasPrefix(c, "repo view") {
			t.Errorf("--offline no debe consultar gh: %q", c)
		}
	}
}

func TestDepsRemotesWithoutGitHub(t *testing.T) {
	scanned := 0
	// Sin ningún remoto: público a efectos de osv (auto).
	noRemote := gittest.NewRepo(t)
	gittest.Write(t, noRemote, "package-lock.json", lockfile)
	res := depsDoctor(t, &fakeGH{}, toolsFor(noRemote, &scanned), doctor.Options{}, noRemote)
	if c := checkRun(t, res, doctor.CheckVulnerable); c.Status != "ran" || scanned != 1 {
		t.Errorf("sin remoto: %+v (%s) scanned=%d", c, reasonOf(c), scanned)
	}
	// Remoto en otro host: not_github, tratado como privado (sin llamar a gh).
	for name, url := range map[string]string{"gitlab": "https://gitlab.com/o/r.git", "local path": "/srv/git/r.git"} {
		t.Run(name, func(t *testing.T) {
			scanned := 0
			dir := gittest.NewRepo(t)
			gittest.Git(t, dir, "remote", "add", "origin", url)
			gittest.Write(t, dir, "package-lock.json", lockfile)
			gh := &fakeGH{Vis: "PUBLIC"}
			res := depsDoctor(t, gh, toolsFor(dir, &scanned), doctor.Options{}, dir)
			if c := checkRun(t, res, doctor.CheckVulnerable); c.Status != "skipped" || scanned != 0 {
				t.Errorf("%+v (%s)", c, reasonOf(c))
			}
			for _, c := range gh.Calls() {
				if strings.HasPrefix(c, "repo view") {
					t.Errorf("gh no debe consultarse: %q", c)
				}
			}
		})
	}
	// Solo un remoto que no es origin: hay remoto, así que no es «sin remoto».
	t.Run("upstream only", func(t *testing.T) {
		scanned := 0
		dir := gittest.NewRepo(t)
		gittest.Git(t, dir, "remote", "add", "upstream", "https://github.com/o/r.git")
		gittest.Write(t, dir, "package-lock.json", lockfile)
		res := depsDoctor(t, &fakeGH{Vis: "PUBLIC"}, toolsFor(dir, &scanned), doctor.Options{}, dir)
		if c := checkRun(t, res, doctor.CheckVulnerable); c.Status != "skipped" || scanned != 0 {
			t.Errorf("%+v (%s)", c, reasonOf(c))
		}
	})
	// GitHub desactivado: un remoto no se puede resolver, privado.
	t.Run("github disabled", func(t *testing.T) {
		scanned := 0
		dir := depsRepo(t)
		res := depsDoctor(t, &fakeGH{Vis: "PUBLIC"}, toolsFor(dir, &scanned), doctor.Options{GitHubDisabled: true}, dir)
		if c := checkRun(t, res, doctor.CheckVulnerable); c.Status != "skipped" || scanned != 0 {
			t.Errorf("%+v (%s)", c, reasonOf(c))
		}
	})
}

func TestDepsOSVMissingAndErrors(t *testing.T) {
	dir := depsRepo(t)
	// Sin osv-scanner: skipped con la pista; outdated sigue funcionando.
	rn := newRunner(t, &fakeGH{Vis: "PUBLIC"})
	rn.tools = func(req runner.Request) (runner.Result, error) {
		if req.Tool == runner.OSV {
			return runner.Result{}, runner.ErrToolMissing
		}
		return runner.Result{Stdout: []byte(npmOut), ExitCode: 1}, nil
	}
	res, _ := runDoctor(t, rn, doctor.Options{Checks: []string{doctor.CheckOutdated, doctor.CheckVulnerable}}, dir)
	c := checkRun(t, res, doctor.CheckVulnerable)
	if c.Status != "skipped" || !strings.Contains(reasonOf(c), "osv-scanner not found in PATH") || res.HasCheckError() {
		t.Errorf("%+v (%s)", c, reasonOf(c))
	}
	if checkRun(t, res, doctor.CheckOutdated).Status != "ran" {
		t.Error("outdated debe funcionar sin osv-scanner")
	}

	// Un fallo de osv-scanner es error (código de salida 3), nunca «limpio».
	rn.tools = func(req runner.Request) (runner.Result, error) {
		if req.Tool == runner.OSV && len(req.Args) > 1 {
			return runner.Result{ExitCode: 127, Stderr: []byte("network down")}, nil
		}
		return toolsFor(dir, new(int))(req)
	}
	res, _ = runDoctor(t, rn, doctor.Options{Checks: []string{doctor.CheckVulnerable}}, dir)
	if c := checkRun(t, res, doctor.CheckVulnerable); c.Status != "error" || !res.HasCheckError() || len(res.Findings) != 0 {
		t.Errorf("%+v (%s)", c, reasonOf(c))
	}
}

func TestDepsReposWithoutManifestAreOmitted(t *testing.T) {
	with := depsRepo(t)
	without := newRepo(t)
	scanned := 0
	res := depsDoctor(t, &fakeGH{Vis: "PUBLIC"}, toolsFor(with, &scanned), doctor.Options{}, with, without)
	for id, want := range map[string]string{
		doctor.CheckOutdated:   "skipped in 1 case(s): no supported manifest (npm or python)",
		doctor.CheckVulnerable: "osv-scanner 2.7.1; skipped in 1 case(s): no supported lockfile",
	} {
		if c := checkRun(t, res, id); c.Status != "ran" || reasonOf(c) != want {
			t.Errorf("%s: %+v (%s)", id, c, reasonOf(c))
		}
	}
	// Todos sin manifiesto: skipped, no error.
	res = depsDoctor(t, &fakeGH{Vis: "PUBLIC"}, toolsFor(with, &scanned), doctor.Options{}, without)
	if c := checkRun(t, res, doctor.CheckOutdated); c.Status != "skipped" || res.HasCheckError() {
		t.Errorf("%+v", c)
	}
}

func TestDepsPythonTrustAndMissingVenv(t *testing.T) {
	dir := newRepo(t)
	gittest.Write(t, dir, "pyproject.toml", "[project]\nname='x'\n")
	uvCalls := 0
	tools := func(req runner.Request) (runner.Result, error) {
		if req.Tool == runner.UV {
			uvCalls++
		}
		return runner.Result{Stdout: []byte(`[{"name":"requests","version":"2.25.0","latest_version":"3.0.0"}]`)}, nil
	}
	// Sin confianza: skipped con el motivo.
	res := depsDoctor(t, &fakeGH{Vis: "PUBLIC"}, tools, doctor.Options{}, dir)
	if c := checkRun(t, res, doctor.CheckOutdated); c.Status != "skipped" || reasonOf(c) != "untrusted repo: python outdated requires trusted_repos or --trust-repos" || uvCalls != 0 {
		t.Errorf("%+v (%s)", c, reasonOf(c))
	}
	// De confianza pero sin .venv: skipped, uv no corre.
	trust := doctor.DepsOptions{Trusted: func(string) bool { return true }}
	res = depsDoctor(t, &fakeGH{Vis: "PUBLIC"}, tools, doctor.Options{Deps: trust}, dir)
	if c := checkRun(t, res, doctor.CheckOutdated); c.Status != "skipped" || !strings.Contains(reasonOf(c), ".venv") || uvCalls != 0 {
		t.Errorf("%+v (%s)", c, reasonOf(c))
	}
	// pyproject sin lockfile: vulnerable skipped con su motivo.
	if c := checkRun(t, res, doctor.CheckVulnerable); c.Status != "skipped" || !strings.Contains(reasonOf(c), "pyproject.toml has no lockfile") {
		t.Errorf("%+v (%s)", c, reasonOf(c))
	}
	// De confianza y con .venv: uv corre.
	gittest.Write(t, dir, ".venv/pyvenv.cfg", "home = /usr/bin\n")
	gittest.Write(t, dir, ".venv/bin/python", "#!/bin/sh\n")
	res = depsDoctor(t, &fakeGH{Vis: "PUBLIC"}, tools, doctor.Options{Deps: trust}, dir)
	if c := checkRun(t, res, doctor.CheckOutdated); c.Status != "ran" || uvCalls != 1 {
		t.Errorf("%+v (%s) uv=%d", c, reasonOf(c), uvCalls)
	}
	if f := find(t, res, doctor.CheckOutdated, "pypi:requests"); f.Severity != "low" || f.Evidence["ecosystem"] != "python" {
		t.Errorf("%+v", f)
	}
}
