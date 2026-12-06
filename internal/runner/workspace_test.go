package runner_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AdrianMP-02/proy/internal/runner"
)

// H1: npm corre en un directorio temporal con SOLO package.json y
// package-lock.json, sin .npmrc, con dos ficheros de config vacíos y distintos,
// y nunca en el repo.
func TestNPMRunsInPrivateStagedDirectory(t *testing.T) {
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, ".npmrc"), []byte("git=/evil\nscript-shell=/evil\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	bin := script(t, t.TempDir(), "npm", `pwd -P
ls -A
echo "USERCONFIG=$NPM_CONFIG_USERCONFIG"
echo "GLOBALCONFIG=$NPM_CONFIG_GLOBALCONFIG"
echo "CACHE=$NPM_CONFIG_CACHE"
[ -s "$NPM_CONFIG_USERCONFIG" ] && echo user-not-empty
[ -s "$NPM_CONFIG_GLOBALCONFIG" ] && echo global-not-empty
stat -c %a . 2>/dev/null || stat -f %Lp .
cat package.json`)
	r := runner.New(runner.Options{
		Binaries: map[runner.Tool]string{runner.NPM: bin}, ForbiddenRoots: []string{repo},
		Environ: func() []string { return dirtyEnv },
	})
	req := npmOutdated()
	req.Stage[runner.NPMStagePackage] = []byte(`{"name":"x"}`)
	res, err := r.Run(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	out := string(res.Stdout)
	lines := strings.Split(out, "\n")
	cwd := lines[0]
	if strings.HasPrefix(cwd, repo) {
		t.Errorf("npm corrió en el repo: %s", cwd)
	}
	if lines[1] != "package-lock.json" || lines[2] != "package.json" || strings.HasPrefix(lines[3], ".") {
		t.Errorf("el directorio de npm debe tener solo package.json y package-lock.json:\n%s", out)
	}
	if strings.Contains(out, "user-not-empty") || strings.Contains(out, "global-not-empty") {
		t.Error("las configs de usuario y global deben estar vacías")
	}
	var user, global string
	for _, l := range lines {
		if v, ok := strings.CutPrefix(l, "USERCONFIG="); ok {
			user = v
		}
		if v, ok := strings.CutPrefix(l, "GLOBALCONFIG="); ok {
			global = v
		}
	}
	if user == "" || global == "" || user == global || user == "/dev/null" || global == "/dev/null" {
		t.Errorf("npm >= 11 exige dos configs distintas: %q %q", user, global)
	}
	if strings.HasPrefix(user, filepath.Dir(cwd)+"/proj") || filepath.Dir(user) == cwd {
		t.Errorf("las configs no deben estar dentro del proyecto: %s", user)
	}
	if !strings.Contains(out, "CACHE=/tmp/proy-npm-") && !strings.Contains(out, "/cache\n") {
		t.Errorf("la caché de npm debe ser temporal:\n%s", out)
	}
	if !strings.Contains(out, "700\n") {
		t.Errorf("el directorio debe ser 0700:\n%s", out)
	}
	if !strings.Contains(out, `{"name":"x"}`) {
		t.Errorf("package.json no copiado:\n%s", out)
	}
	if _, err := os.Stat(filepath.Dir(cwd)); !os.IsNotExist(err) {
		t.Errorf("el directorio temporal debe borrarse: %v", err)
	}
	if _, err := os.Stat(filepath.Join(repo, ".npmrc")); err != nil {
		t.Errorf("el repo no se toca: %v", err)
	}
}

// Si TMPDIR cae dentro de una raíz escaneada, npm no corre (falla cerrado).
func TestPrivateTempInsideRootFailsClosed(t *testing.T) {
	root := t.TempDir()
	t.Setenv("TMPDIR", root)
	marker := filepath.Join(t.TempDir(), "ran")
	bin := script(t, t.TempDir(), "npm", "echo x > "+marker)
	r := runner.New(runner.Options{Binaries: map[runner.Tool]string{runner.NPM: bin}, ForbiddenRoots: []string{root}})
	if _, err := r.Run(context.Background(), npmOutdated()); err == nil {
		t.Fatal("npm no debe correr con el temporal dentro de una raíz")
	}
	if _, err := os.Stat(marker); err == nil {
		t.Error("npm se ejecutó")
	}
	if left, _ := filepath.Glob(filepath.Join(root, "proy-*")); len(left) != 0 {
		t.Errorf("quedan directorios temporales: %v", left)
	}
}

// osv-scanner y uv corren en un directorio neutral; osv recibe un --config
// vacío propio (no el osv-scanner.toml del repo) y nunca el marcador.
func TestOSVNeutralDirAndEmptyConfig(t *testing.T) {
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "osv-scanner.toml"), []byte("[[IgnoredVulns]]\nid=\"GHSA-x\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	bin := script(t, t.TempDir(), "osv", `pwd -P
for a in "$@"; do echo "ARG=$a"; done
while [ $# -gt 0 ]; do [ "$1" = --config ] && { [ -f "$2" ] && [ ! -s "$2" ] && echo config-empty; }; [ "$1" = -L ] && cat "$2"; shift; done`)
	r := runner.New(runner.Options{Binaries: map[runner.Tool]string{runner.OSV: bin}, ForbiddenRoots: []string{repo}})
	res, err := r.Run(context.Background(), runner.Request{Tool: runner.OSV, Dir: repo, Args: osvArgs("uv.lock"), Stage: map[string][]byte{"uv.lock": []byte("lock-content")}})
	if err != nil {
		t.Fatal(err)
	}
	out := string(res.Stdout)
	if strings.HasPrefix(out, repo) || !strings.Contains(out, "config-empty") || strings.Contains(out, runner.OSVEmptyConfig) || strings.Contains(out, "osv-scanner.toml") {
		t.Errorf("osv: %s", out)
	}
	if !strings.Contains(out, "ARG=-L\nARG=/") || strings.Contains(out, repo) || strings.Contains(out, runner.OSVStageDir) || !strings.Contains(out, "lock-content") {
		t.Errorf("el lockfile debe ser una copia temporal, no la ruta del repo: %s", out)
	}
}

func TestUVRunsInNeutralDir(t *testing.T) {
	repo := t.TempDir()
	bin := script(t, t.TempDir(), "uv", "pwd -P; echo \"CACHE=$UV_CACHE_DIR\"")
	r := runner.New(runner.Options{Binaries: map[runner.Tool]string{runner.UV: bin}, ForbiddenRoots: []string{repo}})
	res, err := r.Run(context.Background(), runner.Request{Tool: runner.UV, Dir: repo, Args: uvArgs(filepath.Join(repo, ".venv/bin/python"))})
	if err != nil {
		t.Fatal(err)
	}
	if strings.HasPrefix(string(res.Stdout), repo) || !strings.Contains(string(res.Stdout), "CACHE=/") || strings.Contains(string(res.Stdout), "CACHE="+repo) {
		t.Errorf("uv corrió en el repo o sin caché temporal: %s", res.Stdout)
	}
}
