package deps_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AdrianMP-02/proy/internal/deps"
	"github.com/AdrianMP-02/proy/internal/runner"
)

const (
	pkgJSON = `{"name":"app","version":"1.0.0","scripts":{"postinstall":"evil.sh"},"workspaces":["x"],
	"dependencies":{"lodash":"^4.17.15","gitdep":"git+https://evil.example/o/r.git","gh":"user/repo","loc":"file:../x","ws":"workspace:*","url":"https://evil.example/x.tgz","@scope/pkg":"1.0.0","al":"npm:real@^2.0.0"},
	"devDependencies":{"vite":"6.0.1","typescript":"~4.9.0"},"optionalDependencies":{"fsevents":"2.3.2"},"overrides":{"x":"y"}}`
	lockJSON = `{"name":"app","lockfileVersion":3,"packages":{"":{"name":"app"},
	"node_modules/lodash":{"version":"4.17.15"},"node_modules/vite":{"version":"6.0.1"},"node_modules/typescript":{"version":"4.9.5"},
	"node_modules/@scope/pkg":{"version":"1.0.0"},"node_modules/fsevents":{"version":"2.3.2"},"node_modules/al":{"version":"2.0.0"}}}`
	npmOut = `{"lodash":{"current":"4.17.15","wanted":"4.17.21","latest":"4.18.1","dependent":"app"},
	"vite":{"wanted":"6.0.1","latest":"6.0.7","dependent":"app"},
	"typescript":{"wanted":"4.9.5","latest":"6.0.2","dependent":"app"},
	"@scope/pkg":{"wanted":"1.0.0","latest":"1.0.0"},
	"gitdep":{"wanted":"git","latest":"git"},"evil":{"wanted":"9.9.9","latest":"9.9.9"}}`
)

func npmRunner(out string, code int) *fakeRunner {
	return &fakeRunner{h: func(runner.Request) (runner.Result, error) { return ok(out, code) }}
}

func TestNPMOutdated(t *testing.T) {
	dir := mkRepo(t, map[string]string{"package.json": pkgJSON, "package-lock.json": lockJSON})
	fr := npmRunner(npmOut, 1) // npm outdated sale con 1 si hay desactualizados
	res := deps.New(deps.Options{Runner: fr}).Outdated(context.Background(), []deps.Target{target(dir)})
	if len(res) != 1 || len(res[0]) != 1 || res[0][0].Status != "ran" {
		t.Fatalf("%+v", res)
	}
	got := map[string]deps.Finding{}
	for _, f := range res[0][0].Findings {
		got[strings.TrimPrefix(f.Subject, "npm:")] = f
		if !strings.HasPrefix(f.Subject, "npm:") {
			t.Errorf("subject sin ecosistema: %s", f.Subject)
		}
	}
	// lodash major (4 -> 4.18.1 es minor), vite patch, typescript major; @scope/pkg al día; gitdep y evil ignorados.
	if len(got) != 3 {
		t.Fatalf("findings: %+v", got)
	}
	lodash := got["lodash"]
	if lodash.Severity != "info" || lodash.Evidence["update_type"] != "minor" || lodash.Evidence["current"] != "4.17.15" || lodash.Evidence["latest"] != "4.18.1" ||
		lodash.Evidence["ecosystem"] != "npm" || lodash.Evidence["manifest"] != "package-lock.json" || lodash.Message != "lodash 4.17.15 -> 4.18.1 available" {
		t.Errorf("lodash: %+v", lodash)
	}
	// current sale del lockfile aunque npm no lo informe (sin node_modules).
	if v := got["vite"]; v.Evidence["current"] != "6.0.1" || v.Evidence["update_type"] != "patch" || v.Severity != "info" {
		t.Errorf("vite: %+v", v)
	}
	if v := got["typescript"]; v.Severity != "low" || v.Evidence["update_type"] != "major" || v.Evidence["current"] != "4.9.5" {
		t.Errorf("typescript: %+v", v)
	}

	// H1: una sola llamada, sin Dir (el repo), con SOLO las dos copias.
	calls := fr.callsTo(runner.NPM)
	if len(calls) != 1 {
		t.Fatalf("llamadas a npm: %d", len(calls))
	}
	c := calls[0]
	if c.Dir != "" || joined(c.Args) != "outdated --json --ignore-scripts "+runner.NPMRegistry {
		t.Errorf("npm: dir=%q args=%v", c.Dir, c.Args)
	}
	if len(c.Stage) != 2 || string(c.Stage["package-lock.json"]) != lockJSON {
		t.Errorf("stage: %v", c.Stage)
	}
	var staged struct {
		Name         string            `json:"name"`
		Dependencies map[string]string `json:"dependencies"`
		Scripts      any               `json:"scripts"`
		Workspaces   any               `json:"workspaces"`
		Overrides    any               `json:"overrides"`
		DevDeps      any               `json:"devDependencies"`
	}
	if err := json.Unmarshal(c.Stage["package.json"], &staged); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"lodash": "^4.17.15", "@scope/pkg": "1.0.0", "al": "npm:real@^2.0.0", "vite": "6.0.1", "typescript": "~4.9.0", "fsevents": "2.3.2"}
	if len(staged.Dependencies) != len(want) {
		t.Errorf("dependencias copiadas: %v", staged.Dependencies)
	}
	for n, s := range want {
		if staged.Dependencies[n] != s {
			t.Errorf("%s = %q", n, staged.Dependencies[n])
		}
	}
	if staged.Scripts != nil || staged.Workspaces != nil || staged.Overrides != nil || staged.DevDeps != nil {
		t.Errorf("la copia no debe llevar scripts, workspaces, overrides ni devDependencies: %s", c.Stage["package.json"])
	}
	for _, bad := range []string{"evil.example", "git+", "file:", "workspace:", "user/repo"} {
		if strings.Contains(string(c.Stage["package.json"]), bad) {
			t.Errorf("la copia contiene %q: %s", bad, c.Stage["package.json"])
		}
	}
}

func TestNPMOutdatedHostileNpmrcNeverCopied(t *testing.T) {
	dir := mkRepo(t, map[string]string{
		"package.json": pkgJSON, "package-lock.json": lockJSON,
		".npmrc": "git=/tmp/sentinel\nscript-shell=/tmp/sentinel\n@scope:registry=http://evil.example/\n",
	})
	fr := npmRunner(`{}`, 0)
	deps.New(deps.Options{Runner: fr}).Outdated(context.Background(), []deps.Target{target(dir)})
	c := fr.callsTo(runner.NPM)[0]
	for name := range c.Stage {
		if name != "package.json" && name != "package-lock.json" {
			t.Errorf("fichero inesperado copiado: %s", name)
		}
	}
	if c.Dir != "" {
		t.Errorf("npm no debe correr en el repo: %q", c.Dir)
	}
	if strings.Contains(string(c.Stage["package.json"])+string(c.Stage["package-lock.json"]), "sentinel") {
		t.Error("el .npmrc se coló en la copia")
	}
}

func TestNPMOutdatedAllUpToDateAndWorkspaceArrays(t *testing.T) {
	dir := mkRepo(t, map[string]string{"package.json": `{"dependencies":{"lodash":"^4.0.0"}}`, "package-lock.json": `{"lockfileVersion":3,"packages":{"node_modules/lodash":{"version":"4.18.1"}}}`})
	res := deps.New(deps.Options{Runner: npmRunner(`{"lodash":[{"wanted":"4.18.1","latest":"4.18.1"}]}`, 1)}).Outdated(context.Background(), []deps.Target{target(dir)})
	if r := res[0][0]; r.Status != "ran" || len(r.Findings) != 0 {
		t.Errorf("%+v", r)
	}
}

func TestNPMOutdatedLockfileV1(t *testing.T) {
	dir := mkRepo(t, map[string]string{"package.json": `{"dependencies":{"lodash":"^4.0.0"}}`, "package-lock.json": `{"lockfileVersion":1,"dependencies":{"lodash":{"version":"4.0.0"}}}`})
	res := deps.New(deps.Options{Runner: npmRunner(`{"lodash":{"wanted":"4.18.1","latest":"4.18.1"}}`, 1)}).Outdated(context.Background(), []deps.Target{target(dir)})
	if r := res[0][0]; len(r.Findings) != 1 || r.Findings[0].Evidence["current"] != "4.0.0" {
		t.Errorf("%+v", r)
	}
}

func TestNPMOutdatedNoDependenciesDoesNotRunNPM(t *testing.T) {
	dir := mkRepo(t, map[string]string{"package.json": `{"name":"x","dependencies":{"g":"git+https://evil.example/x.git"}}`, "package-lock.json": `{}`})
	fr := npmRunner(`{}`, 0)
	res := deps.New(deps.Options{Runner: fr}).Outdated(context.Background(), []deps.Target{target(dir)})
	if res[0][0].Status != "ran" || len(fr.callsTo(runner.NPM)) != 0 {
		t.Errorf("%+v / %d llamadas", res[0], len(fr.callsTo(runner.NPM)))
	}
}

func TestNPMOutdatedSkippedAndErrors(t *testing.T) {
	cases := []struct {
		name   string
		files  map[string]string
		run    func(runner.Request) (runner.Result, error)
		status string
		reason string
	}{
		{"pnpm only", map[string]string{"package.json": "{}", "pnpm-lock.yaml": "x"}, nil, "skipped", "found pnpm-lock.yaml"},
		{"yarn only", map[string]string{"package.json": "{}", "yarn.lock": "x"}, nil, "skipped", "found yarn.lock"},
		{"no lock", map[string]string{"package.json": "{}"}, nil, "skipped", "needs package-lock.json"},
		{"bad package.json", map[string]string{"package.json": "{", "package-lock.json": "{}"}, nil, "error", "package.json is not valid JSON"},
		{"bad lock", map[string]string{"package.json": `{"dependencies":{"a":"1"}}`, "package-lock.json": "{"}, nil, "error", "package-lock.json is not valid JSON"},
		{
			"exit 2",
			map[string]string{"package.json": `{"dependencies":{"a":"1"}}`, "package-lock.json": "{}"},
			func(runner.Request) (runner.Result, error) { return ok("", 2) }, "error", "exited 2",
		},
		{
			"empty stdout",
			map[string]string{"package.json": `{"dependencies":{"a":"1"}}`, "package-lock.json": "{}"},
			func(runner.Request) (runner.Result, error) { return ok("", 0) }, "error", "unexpected output",
		},
		{
			"garbage",
			map[string]string{"package.json": `{"dependencies":{"a":"1"}}`, "package-lock.json": "{}"},
			func(runner.Request) (runner.Result, error) { return ok("npm ERR! network", 1) }, "error", "unexpected output",
		},
		{
			"timeout",
			map[string]string{"package.json": `{"dependencies":{"a":"1"}}`, "package-lock.json": "{}"},
			func(runner.Request) (runner.Result, error) { return runner.Result{}, runner.ErrTimeout }, "error", "timed out",
		},
		{
			"output limit",
			map[string]string{"package.json": `{"dependencies":{"a":"1"}}`, "package-lock.json": "{}"},
			func(runner.Request) (runner.Result, error) { return runner.Result{}, runner.ErrOutputLimit }, "error", "output_limit",
		},
		{
			"missing npm",
			map[string]string{"package.json": `{"dependencies":{"a":"1"}}`, "package-lock.json": "{}"},
			func(runner.Request) (runner.Result, error) { return runner.Result{}, runner.ErrToolMissing }, "skipped", "npm not found",
		},
		{
			"other error",
			map[string]string{"package.json": `{"dependencies":{"a":"1"}}`, "package-lock.json": "{}"},
			func(runner.Request) (runner.Result, error) { return runner.Result{}, errors.New("boom") }, "error", "could not be run",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := mkRepo(t, tc.files)
			fr := &fakeRunner{h: func(r runner.Request) (runner.Result, error) {
				if tc.run == nil {
					t.Error("no debería llamarse a npm")
					return runner.Result{}, nil
				}
				return tc.run(r)
			}}
			res := deps.New(deps.Options{Runner: fr}).Outdated(context.Background(), []deps.Target{target(dir)})
			r := res[0][0]
			if r.Status != tc.status || !strings.Contains(r.Reason, tc.reason) || len(r.Findings) != 0 {
				t.Errorf("%+v", r)
			}
		})
	}
}

func TestNPMOutdatedSymlinkedManifestsAreUnsafe(t *testing.T) {
	dir := mkRepo(t, map[string]string{"package.json": `{"dependencies":{"a":"1"}}`})
	outside := mkRepo(t, map[string]string{"lock.json": "{}"})
	if err := os.Symlink(filepath.Join(outside, "lock.json"), filepath.Join(dir, "package-lock.json")); err != nil {
		t.Fatal(err)
	}
	fr := npmRunner(`{}`, 0)
	r := deps.New(deps.Options{Runner: fr}).Outdated(context.Background(), []deps.Target{target(dir)})[0][0]
	if r.Status != "skipped" || !strings.Contains(r.Reason, "regular file") || len(fr.callsTo(runner.NPM)) != 0 {
		t.Errorf("%+v", r)
	}
}

func TestNoManifestIsSkippedWithoutError(t *testing.T) {
	dir := mkRepo(t, map[string]string{"README.md": "x"})
	fr := &fakeRunner{h: func(runner.Request) (runner.Result, error) { t.Error("sin llamadas"); return runner.Result{}, nil }}
	res := deps.New(deps.Options{Runner: fr}).Outdated(context.Background(), []deps.Target{target(dir)})
	if r := res[0][0]; r.Status != "skipped" || r.Reason != deps.ReasonNoManifest {
		t.Errorf("%+v", r)
	}
}

// ---- Python (T05/T06) ----

const uvOut = `[{"name":"requests","version":"2.25.0","latest_version":"2.34.2","latest_filetype":"wheel"},{"name":"idna","version":"3.1","latest_version":"3.2"}]`

func pyRepo(t *testing.T, venv bool) string {
	t.Helper()
	files := map[string]string{"pyproject.toml": "[project]\nname='x'\n"}
	if venv {
		files[".venv/pyvenv.cfg"] = "home = /usr/bin\n"
		files[".venv/bin/python"] = "#!/bin/sh\ntouch /tmp/SENTINEL-should-never-run\n"
	}
	dir := mkRepo(t, files)
	if venv {
		if err := os.Chmod(filepath.Join(dir, ".venv/bin/python"), 0o755); err != nil { //nolint:gosec // test
			t.Fatal(err)
		}
	}
	return dir
}

func TestPythonOutdated(t *testing.T) {
	trustAll := func(string) bool { return true }
	cases := []struct {
		name    string
		venv    bool
		trusted func(string) bool
		status  string
		reason  string
		calls   int
	}{
		{"untrusted with venv", true, nil, "skipped", deps.ReasonUntrustedPy, 0},
		{"untrusted by predicate", true, func(string) bool { return false }, "skipped", deps.ReasonUntrustedPy, 0},
		{"trusted without venv", false, trustAll, "skipped", deps.ReasonNoVenv, 0},
		{"trusted with venv", true, trustAll, "ran", "", 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := pyRepo(t, tc.venv)
			fr := &fakeRunner{h: func(runner.Request) (runner.Result, error) { return ok(uvOut, 0) }}
			res := deps.New(deps.Options{Runner: fr, Trusted: tc.trusted}).Outdated(context.Background(), []deps.Target{target(dir)})
			r := res[0][0]
			if r.Status != tc.status || r.Reason != tc.reason || len(fr.callsTo(runner.UV)) != tc.calls {
				t.Fatalf("%+v calls=%d", r, len(fr.callsTo(runner.UV)))
			}
			if tc.calls == 0 {
				return
			}
			c := fr.callsTo(runner.UV)[0]
			want := "--no-config pip list --outdated --format json --index-url https://pypi.org/simple --python " + filepath.Join(dir, ".venv/bin/python")
			if joined(c.Args) != want {
				t.Errorf("args uv: %v", c.Args)
			}
			if len(r.Findings) != 2 || r.Findings[0].Subject != "pypi:idna" || r.Findings[1].Subject != "pypi:requests" {
				t.Fatalf("%+v", r.Findings)
			}
			if f := r.Findings[1]; f.Severity != "info" && f.Severity != "low" || f.Evidence["ecosystem"] != "python" || f.Evidence["manifest"] != "pyproject.toml" || f.Evidence["current"] != "2.25.0" || f.Evidence["latest"] != "2.34.2" {
				t.Errorf("%+v", f)
			}
		})
	}
}

// Nunca se instala ni se sincroniza: ninguna llamada de uv/npm lo es, y la
// lista blanca los rechaza.
func TestPythonNeverInstalls(t *testing.T) {
	dir := pyRepo(t, true)
	fr := &fakeRunner{h: func(runner.Request) (runner.Result, error) { return ok("[]", 0) }}
	deps.New(deps.Options{Runner: fr, Trusted: func(string) bool { return true }}).Outdated(context.Background(), []deps.Target{target(dir)})
	for _, c := range fr.calls {
		for _, forbidden := range []string{"sync", "install", "add", "run", "venv"} {
			if hasArg(c.Args, forbidden) {
				t.Errorf("llamada prohibida: %v", c.Args)
			}
		}
	}
	for _, args := range [][]string{{"sync"}, {"pip", "install", "x"}, {"--no-config", "pip", "sync", "r.txt"}, {"venv"}} {
		if err := runner.Validate(runner.Request{Tool: runner.UV, Args: args}); err == nil {
			t.Errorf("uv %v debe rechazarse", args)
		}
	}
}

// Contrato A6: una versión que pasa la regex pero no se interpreta se omite con nota.
func TestPythonUnparseableVersionIsSkippedWithNote(t *testing.T) {
	for _, v := range []string{"weird", "x!1.0"} {
		t.Run(v, func(t *testing.T) {
			dir := pyRepo(t, true)
			out := `[{"name":"requests","version":"2.25.0","latest_version":"` + v + `"}]`
			fr := &fakeRunner{h: func(runner.Request) (runner.Result, error) { return ok(out, 0) }}
			res := deps.New(deps.Options{Runner: fr, Trusted: func(string) bool { return true }}).Outdated(context.Background(), []deps.Target{target(dir)})
			r := res[0][0]
			if r.Status != "ran" || len(r.Findings) != 0 || len(r.Notes) != 1 || r.Notes[0] != deps.NoteBadVersion {
				t.Fatalf("%+v", r)
			}
		})
	}
}

func TestPythonOutdatedErrors(t *testing.T) {
	dir := pyRepo(t, true)
	for name, h := range map[string]func(runner.Request) (runner.Result, error){
		"exit 2":  func(runner.Request) (runner.Result, error) { return ok("", 2) },
		"empty":   func(runner.Request) (runner.Result, error) { return ok("", 0) },
		"garbage": func(runner.Request) (runner.Result, error) { return ok("error: no interpreter", 0) },
		"bad name": func(runner.Request) (runner.Result, error) {
			return ok(`[{"name":"-x;y","version":"1","latest_version":"2"}]`, 0)
		},
		"timeout":    func(runner.Request) (runner.Result, error) { return runner.Result{}, runner.ErrTimeout },
		"object":     func(runner.Request) (runner.Result, error) { return ok(`{}`, 0) },
		"null":       func(runner.Request) (runner.Result, error) { return ok(`null`, 0) },
		"missing uv": func(runner.Request) (runner.Result, error) { return runner.Result{}, runner.ErrToolMissing },
		"trailing":   func(runner.Request) (runner.Result, error) { return ok(`[] []`, 0) },
	} {
		t.Run(name, func(t *testing.T) {
			res := deps.New(deps.Options{Runner: &fakeRunner{h: h}, Trusted: func(string) bool { return true }}).Outdated(context.Background(), []deps.Target{target(dir)})
			r := res[0][0]
			want := "error"
			if name == "missing uv" {
				want = "skipped"
			}
			if r.Status != want || len(r.Findings) != 0 {
				t.Errorf("%+v", r)
			}
		})
	}
}

func TestPythonAndNPMInOneRepo(t *testing.T) {
	dir := mkRepo(t, map[string]string{"package.json": `{"dependencies":{"a":"1.0.0"}}`, "package-lock.json": `{"packages":{"node_modules/a":{"version":"1.0.0"}}}`, "pyproject.toml": "x"})
	fr := npmRunner(`{"a":{"wanted":"1.0.0","latest":"2.0.0"}}`, 1)
	res := deps.New(deps.Options{Runner: fr}).Outdated(context.Background(), []deps.Target{target(dir)})
	if len(res[0]) != 2 || res[0][0].Status != "ran" || res[0][1].Status != "skipped" || res[0][1].Reason != deps.ReasonUntrustedPy {
		t.Fatalf("%+v", res[0])
	}
	if res[0][0].Findings[0].Severity != "low" { // 1.0.0 -> 2.0.0 es major
		t.Errorf("%+v", res[0][0].Findings[0])
	}
}

func runOne(t *testing.T, files map[string]string, out string, code int) deps.Result {
	t.Helper()
	dir := mkRepo(t, files)
	return deps.New(deps.Options{Runner: npmRunner(out, code)}).Outdated(context.Background(), []deps.Target{target(dir)})[0][0]
}

var simple = map[string]string{"package.json": `{"dependencies":{"a":"1.0.0"}}`, "package-lock.json": `{"packages":{"node_modules/a":{"version":"1.0.0"}}}`}

// npm sin red sale con 1 y escribe {"error":{...}} en stdout: es un fallo, nunca «al día».
func TestNPMOutdatedErrorObjectIsAFailure(t *testing.T) {
	for name, out := range map[string]string{
		"code+summary": `{"error":{"code":"ECONNREFUSED","summary":"FetchError: request to https://registry.npmjs.org/a failed","detail":"x"}}`,
		"code only":    `{"error":{"code":"ENOTFOUND"}}`,
		"summary only": `{"error":{"summary":"boom"}}`,
		"hostile code": `{"error":{"code":"E\u001b[31m; rm -rf","summary":"x"}}`,
	} {
		t.Run(name, func(t *testing.T) {
			r := runOne(t, simple, out, 1)
			if r.Status != "error" || !strings.HasPrefix(r.Reason, "npm outdated failed (") || len(r.Findings) != 0 {
				t.Fatalf("%+v", r)
			}
			if strings.ContainsAny(r.Reason, "\x1b;") || strings.Contains(r.Reason, "registry.npmjs.org") {
				t.Errorf("el motivo debe llevar solo el code filtrado: %q", r.Reason)
			}
		})
	}
	if r := runOne(t, simple, `{"error":{"code":"ECONNREFUSED"}}`, 1); r.Reason != "npm outdated failed (ECONNREFUSED)" {
		t.Errorf("%q", r.Reason)
	}
	if r := runOne(t, simple, `{"error":{"code":"x y"}}`, 1); r.Reason != "npm outdated failed (unknown)" {
		t.Errorf("%q", r.Reason)
	}
	// Un paquete que se llama «error» no es un fallo.
	files := map[string]string{"package.json": `{"dependencies":{"error":"1.0.0"}}`, "package-lock.json": `{"packages":{"node_modules/error":{"version":"1.0.0"}}}`}
	if r := runOne(t, files, `{"error":{"wanted":"1.0.0","latest":"2.0.0"}}`, 1); r.Status != "ran" || len(r.Findings) != 1 || r.Findings[0].Subject != "npm:error" {
		t.Errorf("%+v", r)
	}
}

// Coherencia: 0 con el mapa vacío, 1 con el mapa no vacío; cualquier otra combinación es error.
func TestNPMOutdatedExitCodeMustMatchOutput(t *testing.T) {
	one := `{"a":{"wanted":"1.0.0","latest":"2.0.0"}}`
	for name, tc := range map[string]struct {
		out    string
		code   int
		status string
	}{
		"0 + empty":     {`{}`, 0, "ran"},
		"1 + non-empty": {one, 1, "ran"},
		"0 + non-empty": {one, 0, "error"},
		"1 + empty":     {`{}`, 1, "error"},
		"2 + non-empty": {one, 2, "error"},
		"2 + empty":     {`{}`, 2, "error"},
		"-1 killed":     {one, -1, "error"},
	} {
		t.Run(name, func(t *testing.T) {
			if r := runOne(t, simple, tc.out, tc.code); r.Status != tc.status {
				t.Errorf("%+v", r)
			}
		})
	}
}

func TestNPMOutdatedAliasesAreMapped(t *testing.T) {
	files := map[string]string{
		"package.json":      `{"dependencies":{"al":"npm:is-odd@^3.0.0","@s/ok":"npm:lodash@4.17.0"}}`,
		"package-lock.json": `{"packages":{"node_modules/al":{"version":"3.0.0"},"node_modules/@s/ok":{"version":"4.17.0"}}}`,
	}
	out := `{"@s/ok:lodash@4.17.0":{"wanted":"4.17.0","latest":"4.18.1"},"al:is-odd@^3.0.0":{"wanted":"3.0.1","latest":"3.0.1"}}`
	r := runOne(t, files, out, 1)
	if r.Status != "ran" || len(r.Findings) != 2 || len(r.Notes) != 0 {
		t.Fatalf("%+v", r)
	}
	if r.Findings[0].Subject != "npm:@s/ok" || r.Findings[1].Subject != "npm:al" || r.Findings[1].Evidence["current"] != "3.0.0" {
		t.Errorf("%+v", r.Findings)
	}
}

// Lo que no se evalúa se avisa; nunca se descarta en silencio.
func TestNPMOutdatedNotesForUnevaluated(t *testing.T) {
	files := map[string]string{
		"package.json":      `{"workspaces":["packages/*"],"dependencies":{"a":"1.0.0","g":"git+https://evil.example/x.git","nolock":"1.0.0"}}`,
		"package-lock.json": `{"packages":{"node_modules/a":{"version":"1.0.0"}}}`,
	}
	out := `{"a":{"wanted":"1.0.0","latest":"1.0.0"},"nolock":{"wanted":"1.0.0","latest":"2.0.0"},"stranger":{"wanted":"1.0.0","latest":"2.0.0"}}`
	r := runOne(t, files, out, 1)
	want := []string{deps.NoteWorkspaces, deps.NoteNonRegistry, deps.NoteNoLockEntry, deps.NoteUnmatched}
	for _, w := range want {
		found := false
		for _, n := range r.Notes {
			found = found || n == w
		}
		if !found {
			t.Errorf("falta el aviso %q en %v", w, r.Notes)
		}
	}
	// Sin nada especial, sin avisos.
	if r := runOne(t, simple, `{"a":{"wanted":"1.0.0","latest":"1.0.0"}}`, 1); len(r.Notes) != 0 {
		t.Errorf("%v", r.Notes)
	}
}

// {"error":{}} con exit 1 y «error» fuera de package.json es un fallo, no «al día».
func TestNPMOutdatedEmptyErrorObjectIsAFailure(t *testing.T) {
	r := runOne(t, simple, `{"error":{}}`, 1)
	if r.Status != "error" || !strings.Contains(r.Reason, "error object") {
		t.Fatalf("%+v", r)
	}
	// Un paquete legítimo llamado «error» sigue siendo un paquete.
	files := map[string]string{
		"package.json":      `{"dependencies":{"error":"1.0.0"}}`,
		"package-lock.json": `{"packages":{"node_modules/error":{"version":"1.0.0"}}}`,
	}
	if r := runOne(t, files, `{"error":{"wanted":"1.0.0","latest":"2.0.0"}}`, 1); r.Status != "ran" || len(r.Findings) != 1 {
		t.Fatalf("%+v", r)
	}
}

// Un latest o wanted que no es una versión se avisa con una nota fija.
func TestNPMOutdatedBadVersionAddsNote(t *testing.T) {
	r := runOne(t, simple, `{"a":{"wanted":"1.0.0","latest":"git+https://x/y"}}`, 1)
	if r.Status != "ran" || len(r.Findings) != 0 || len(r.Notes) != 1 || r.Notes[0] != deps.NoteBadVersion {
		t.Fatalf("%+v", r)
	}
	r = runOne(t, simple, `{"a":{"wanted":"bad version!","latest":"2.0.0"}}`, 1)
	if len(r.Notes) != 1 || r.Notes[0] != deps.NoteBadVersion {
		t.Fatalf("%+v", r)
	}
}

// «git» y «linked» pasan la sintaxis de versión pero no son comparables: sin
// hallazgo, con nota y el check en «ran» (A6, BAJO de versionRe).
func TestNPMOutdatedGitAndLinkedAreNotFindings(t *testing.T) {
	for _, v := range []string{"git", "linked"} {
		for _, out := range []string{
			`{"a":{"wanted":"` + v + `","latest":"` + v + `"}}`,
			`{"a":{"wanted":"1.0.0","latest":"` + v + `"}}`,
			`{"a":{"wanted":"` + v + `","latest":"2.0.0"}}`,
		} {
			r := runOne(t, simple, out, 1)
			if r.Status != "ran" || len(r.Findings) != 0 || len(r.Notes) != 1 || r.Notes[0] != deps.NoteBadVersion {
				t.Errorf("%s: %+v", out, r)
			}
		}
	}
	// Versión instalada no comparable (lockfile): sin hallazgo.
	files := map[string]string{"package.json": simple["package.json"], "package-lock.json": `{"packages":{"node_modules/a":{"version":"git"}}}`}
	if r := runOne(t, files, `{"a":{"wanted":"2.0.0","latest":"2.0.0"}}`, 1); r.Status != "ran" || len(r.Findings) != 0 {
		t.Errorf("%+v", r)
	}
}
