package cli_test

import (
	"bytes"
	"crypto/sha256"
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

// fixturesRoot crea, bajo una raíz temporal, repos con cambios (staged,
// unstaged, untracked), stash, conflicto de merge, HEAD separado, repo sin
// commits y un worktree enlazado.
func fixturesRoot(t *testing.T) (root string, repos []string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	mk := func(name string) string {
		dir := filepath.Join(root, name)
		if err := os.MkdirAll(dir, 0o755); err != nil { //nolint:gosec // test
			t.Fatal(err)
		}
		gittest.Git(t, dir, "init", "-q", "-b", "main")
		gittest.Write(t, dir, "a.txt", "hola\n")
		gittest.Git(t, dir, "add", "-A")
		gittest.Git(t, dir, "commit", "-q", "-m", "init")
		repos = append(repos, dir)
		return dir
	}

	dirty := mk("dirty")
	gittest.Write(t, dirty, "a.txt", "stash me\n")
	gittest.Git(t, dirty, "stash", "push", "-q")
	gittest.Write(t, dirty, "a.txt", "unstaged\n")
	gittest.Write(t, dirty, "staged.txt", "s\n")
	gittest.Git(t, dirty, "add", "staged.txt")
	gittest.Write(t, dirty, "sub/untracked.txt", "u\n")
	gittest.Git(t, dirty, "remote", "add", "origin", "https://user:SECRETPASS@github.com/o/dirty.git")

	conflict := mk("conflict")
	gittest.Git(t, conflict, "checkout", "-q", "-b", "other")
	gittest.Write(t, conflict, "a.txt", "other\n")
	gittest.Git(t, conflict, "commit", "-q", "-am", "other")
	gittest.Git(t, conflict, "checkout", "-q", "main")
	gittest.Write(t, conflict, "a.txt", "main\n")
	gittest.Git(t, conflict, "commit", "-q", "-am", "main")
	if _, err := gittest.TryGit(conflict, "merge", "other"); err == nil {
		t.Fatal("el merge debía entrar en conflicto")
	}

	detached := mk("detached")
	gittest.Git(t, detached, "checkout", "-q", "--detach")

	unborn := filepath.Join(root, "unborn")
	if err := os.MkdirAll(unborn, 0o755); err != nil { //nolint:gosec // test
		t.Fatal(err)
	}
	gittest.Git(t, unborn, "init", "-q", "-b", "main")
	repos = append(repos, unborn)

	wtMain := mk("wtmain")
	wt := filepath.Join(root, "wt")
	gittest.Git(t, wtMain, "worktree", "add", "-q", "-b", "wtb", wt)
	repos = append(repos, wt)
	return root, repos
}

func realApp(t *testing.T, stdout, stderr *bytes.Buffer) *cli.App {
	t.Helper()
	gittest.RealRunner(t, 0) // salta (o falla en CI) si no hay git
	tmp := t.TempDir()
	// gh FALSO (sin red): devuelve una lista vacía. Va por el Runner real, así
	// que también demuestra que gh no toca los repos.
	fakeGH := filepath.Join(tmp, "bin", "gh")
	if err := os.MkdirAll(filepath.Dir(fakeGH), 0o755); err != nil { //nolint:gosec // test
		t.Fatal(err)
	}
	if err := os.WriteFile(fakeGH, []byte("#!/bin/sh\necho '[]'\n"), 0o755); err != nil { //nolint:gosec // script de test
		t.Fatal(err)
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
		Home:          func() (string, error) { return tmp, nil },
		UserConfigDir: func() (string, error) { return filepath.Join(tmp, "cfg"), nil },
	}
}

// CERO ESCRITURAS (CISO, plan H2): antes y después de `proy status`, la salida
// de `git status --porcelain=v2`, el sha256 de .git/index, el tamaño y mtime de
// todo .git y el árbol de trabajo deben coincidir.
func TestStatusZeroWrites(t *testing.T) {
	root, repos := fixturesRoot(t)
	before := map[string]string{}
	for _, r := range repos {
		before[r] = gittest.Snapshot(t, r)
	}
	// Dejar pasar el tiempo para que un mtime tocado se note.
	time.Sleep(20 * time.Millisecond)

	var out1, out2, errb bytes.Buffer
	if code := realApp(t, &out1, &errb).Execute([]string{"status", "--json", "--root", root}); code != cli.ExitOK {
		t.Fatalf("exit %d\n%s\n%s", code, errb.String(), out1.String())
	}
	var human, errh bytes.Buffer
	if code := realApp(t, &human, &errh).Execute([]string{"status", "--root", root}); code != cli.ExitOK {
		t.Fatalf("exit %d\n%s", code, errh.String())
	}
	if code := realApp(t, &out2, &errb).Execute([]string{"status", "--json", "--root", root}); code != cli.ExitOK {
		t.Fatalf("exit %d", code)
	}

	for _, r := range repos {
		if after := gittest.Snapshot(t, r); after != before[r] {
			t.Errorf("proy status modificó %s\n--- antes\n%s\n--- después\n%s", filepath.Base(r), before[r], after)
		}
	}

	// Determinismo (H4): misma entrada, mismos bytes.
	if !bytes.Equal(out1.Bytes(), out2.Bytes()) {
		t.Error("dos ejecuciones dan JSON distinto")
	}
	if err := schematest.Validate(report.KindStatus, out1.Bytes()); err != nil {
		t.Fatalf("%v\n%s", err, out1.String())
	}
	if bytes.Contains(out1.Bytes(), []byte("SECRETPASS")) || bytes.Contains(human.Bytes(), []byte("SECRETPASS")) {
		t.Error("credencial del remoto en la salida")
	}

	var doc struct {
		Repos []struct {
			Path     string `json:"path"`
			Name     string `json:"name"`
			Detached bool   `json:"detached"`
			Dirty    struct{ Staged, Unstaged, Untracked, Conflicted int }
			Stash    int `json:"stash_count"`
			Errors   []struct{ Code string }
		}
	}
	if err := json.Unmarshal(out1.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	got := map[string]int{}
	for i, r := range doc.Repos {
		got[r.Name]++
		if len(r.Errors) != 0 {
			t.Errorf("%s: %+v", r.Name, r.Errors)
		}
		if i > 0 && doc.Repos[i-1].Path >= r.Path {
			t.Errorf("repos no ordenados por ruta: %s >= %s", doc.Repos[i-1].Path, r.Path)
		}
		switch r.Name {
		case "dirty":
			if r.Dirty.Staged != 1 || r.Dirty.Unstaged != 1 || r.Dirty.Untracked != 1 || r.Stash != 1 {
				t.Errorf("dirty: %+v", r)
			}
		case "conflict":
			if r.Dirty.Conflicted != 1 {
				t.Errorf("conflict: %+v", r)
			}
		case "detached":
			if !r.Detached {
				t.Errorf("detached: %+v", r)
			}
		}
	}
	if len(doc.Repos) != len(repos) {
		t.Errorf("repos informados = %d, esperados %d (%v)", len(doc.Repos), len(repos), got)
	}
}

// T16/MEDIO: los avisos de stderr no pueden llevar escapes ni saltos de línea
// aunque vengan en el nombre de un directorio con un repo inseguro.
func TestStderrWarningsAreTerminalSafe(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	evil := filepath.Join(root, "bad\x1b]52;c;ZZZZ\x07\nFAKE-LINE\x1b[31m")
	if err := os.MkdirAll(evil, 0o755); err != nil { //nolint:gosec // test
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(evil, ".git"), []byte("gitdir: /definitely/outside\n"), 0o644); err != nil { //nolint:gosec // test
		t.Fatal(err)
	}
	var out, errb bytes.Buffer
	if code := realApp(t, &out, &errb).Execute([]string{"status", "--root", root}); code != cli.ExitTotal {
		t.Fatalf("exit %d, quiero 4\n%s", code, errb.String())
	}
	got := errb.String()
	if !bytes.Contains([]byte(got), []byte("unsafe_gitdir")) {
		t.Fatalf("falta el aviso del repo: %q", got)
	}
	for _, bad := range []string{"\x1b", "\x07", "ZZZZ"} {
		if bytes.Contains([]byte(got), []byte(bad)) {
			t.Errorf("stderr contiene %q: %q", bad, got)
		}
	}
	for _, l := range bytes.Split(bytes.TrimRight([]byte(got), "\n"), []byte("\n")) {
		if !bytes.HasPrefix(l, []byte("proy: ")) {
			t.Errorf("línea inyectada en stderr: %q", l)
		}
	}
	if bytes.ContainsAny(out.Bytes(), "\x1b\x07") {
		t.Errorf("stdout humano con escapes: %q", out.String())
	}
}

// CERO ESCRITURAS ampliado (hito 5): `proy doctor` con deps.outdated y
// deps.vulnerable (npm, uv y osv-scanner falsos por el Runner real) no crea
// node_modules, .venv, cachés ni ningún fichero dentro de los repos, y npm nunca
// corre en ellos.
func TestDoctorDepsZeroWrites(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	mk := func(name string, files map[string]string) string {
		dir := filepath.Join(root, "repos", name)
		if err := os.MkdirAll(dir, 0o755); err != nil { //nolint:gosec // test
			t.Fatal(err)
		}
		gittest.Git(t, dir, "init", "-q", "-b", "main")
		for rel, body := range files {
			gittest.Write(t, dir, rel, body)
		}
		gittest.Git(t, dir, "add", "-A")
		gittest.Git(t, dir, "commit", "-q", "-m", "init")
		return dir
	}
	lock := `{"lockfileVersion":3,"packages":{"node_modules/lodash":{"version":"4.17.15"}}}`
	repos := []string{
		mk("npmrepo", map[string]string{
			"package.json": `{"dependencies":{"lodash":"^4.0.0","g":"git+https://evil.example/x.git"}}`, "package-lock.json": lock,
			".npmrc": "git=/tmp/sentinel\nscript-shell=/tmp/sentinel\n@s:registry=http://evil.example/\n",
		}),
		mk("pnpmrepo", map[string]string{"package.json": `{"dependencies":{"a":"1"}}`, "pnpm-lock.yaml": "lockfileVersion: '9.0'\n"}),
		mk("pyrepo", map[string]string{"pyproject.toml": "[project]\nname='x'\n", ".venv/pyvenv.cfg": "home = /usr/bin\n", ".venv/bin/python": "#!/bin/sh\ntouch " + filepath.Join(root, "SENTINEL") + "\n"}),
		mk("nomanifest", map[string]string{"README.md": "x"}),
	}
	if err := os.Chmod(filepath.Join(repos[2], ".venv/bin/python"), 0o755); err != nil { //nolint:gosec // test
		t.Fatal(err)
	}
	bin := filepath.Join(root, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil { //nolint:gosec // test
		t.Fatal(err)
	}
	cwdLog := filepath.Join(root, "npm-cwd.log")
	scripts := map[string]string{
		"npm":         "pwd -P >> " + cwdLog + "\ntouch node_modules-not-in-repo 2>/dev/null\necho '{\"lodash\":{\"wanted\":\"4.18.1\",\"latest\":\"4.18.1\"}}'\nexit 1",
		"uv":          "echo '[{\"name\":\"requests\",\"version\":\"2.25.0\",\"latest_version\":\"2.34.2\"}]'",
		"osv-scanner": `[ "$1" = --version ] && { echo "osv-scanner version: 2.7.1"; exit 0; }; echo '{"results":[]}'`,
		"gh":          `case "$1 $2" in "repo view") echo '{"visibility":"PUBLIC"}';; *) echo '[]';; esac`,
	}
	fakes := map[runner.Tool]string{}
	for name, body := range scripts {
		p := filepath.Join(bin, name)
		if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil { //nolint:gosec // script de test
			t.Fatal(err)
		}
		fakes[runner.Tool(name)] = p
	}

	before := map[string]string{}
	for _, r := range repos {
		before[r] = gittest.Snapshot(t, r)
	}
	time.Sleep(20 * time.Millisecond)

	var out, errb bytes.Buffer
	app := realApp(t, &out, &errb)
	app.Resolve = func(o runner.ResolveOptions) runner.Resolved {
		res := runner.Resolve(o)
		for tool, p := range fakes {
			res.Paths[tool] = p
			delete(res.Problems, tool)
		}
		return res
	}
	// Con exclusiones: aplicarlas
	// tampoco escribe nada en los repos.
	cfgPath := filepath.Join(root, "cfg.toml")
	cfgBody := "config_version = 1\n[[doctor.exclusions]]\ncheck = \"deps.outdated\"\nsubject = \"pypi:*\"\nreason = \"zero-writes\"\n"
	if err := os.WriteFile(cfgPath, []byte(cfgBody), 0o600); err != nil {
		t.Fatal(err)
	}
	if code := app.Execute([]string{"doctor", "--json", "--trust-repos", "--config", cfgPath, "--root", filepath.Join(root, "repos")}); code != cli.ExitOK {
		t.Fatalf("exit %d\n%s\n%s", code, errb.String(), out.String())
	}
	if err := schematest.Validate(report.KindDoctor, out.Bytes()); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	for _, want := range []string{`"subject": "npm:lodash"`, `"subject": "pypi:requests"`, `"check": "deps.vulnerable"`, `"excluded": [`, `"reason": "zero-writes"`} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("falta %s en la salida:\n%s", want, out.String())
		}
	}
	for _, r := range repos {
		if after := gittest.Snapshot(t, r); after != before[r] {
			t.Errorf("proy doctor modificó %s\n--- antes\n%s\n--- después\n%s", filepath.Base(r), before[r], after)
		}
		for _, bad := range []string{"node_modules", ".cache", ".npm", "uv.lock", "node_modules-not-in-repo"} {
			if _, err := os.Lstat(filepath.Join(r, bad)); err == nil {
				t.Errorf("%s: apareció %s", filepath.Base(r), bad)
			}
		}
	}
	// npm corrió una vez (un repo con package.json + package-lock.json), fuera de los repos.
	raw, err := os.ReadFile(cwdLog) //nolint:gosec // test
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Fields(string(raw))
	if len(lines) != 1 || strings.HasPrefix(lines[0], filepath.Join(root, "repos")) {
		t.Errorf("npm corrió en %v", lines)
	}
	if _, err := os.Stat(filepath.Join(root, "SENTINEL")); err == nil {
		t.Error("el python del .venv se ejecutó")
	}
}

// treeSnapshot describe un árbol (ruta, modo, tamaño, mtime y sha256 de cada
// fichero) para comprobar que un comando no escribe nada.
func treeSnapshot(t *testing.T, root string) string {
	t.Helper()
	var b strings.Builder
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		fi, err := os.Lstat(p)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		sum := ""
		if fi.Mode().IsRegular() {
			raw, err := os.ReadFile(p) //nolint:gosec // test
			if err != nil {
				return err
			}
			sum = fmt.Sprintf("%x", sha256.Sum256(raw))
		}
		fmt.Fprintf(&b, "%s %v %d %d %s\n", rel, fi.Mode(), fi.Size(), fi.ModTime().UnixNano(), sum)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// CERO ESCRITURAS (A1): `proy init` imprime la plantilla y no crea ni modifica
// nada en el HOME, en el directorio de configuración ni en el cwd.
func TestInitZeroWrites(t *testing.T) {
	h, _ := strictHarness(t)
	top := filepath.Dir(h.cwd) // contiene home, cwd y cfg
	// Un fichero previo de configuración: tampoco se toca.
	h.writeConfig(t, "config_version = 1\n")
	before := treeSnapshot(t, top)
	time.Sleep(20 * time.Millisecond)

	if code := h.run("init"); code != cli.ExitOK {
		t.Fatalf("exit %d: %s", code, h.stderr)
	}
	// Con XDG_CONFIG_HOME apuntando a un directorio inexistente tampoco crea nada.
	h.env["XDG_CONFIG_HOME"] = filepath.Join(top, "no-existe")
	if code := h.run("init"); code != cli.ExitOK {
		t.Fatalf("exit %d con XDG inexistente: %s", code, h.stderr)
	}
	if after := treeSnapshot(t, top); after != before {
		t.Errorf("proy init modificó el árbol\n--- antes\n%s\n--- después\n%s", before, after)
	}
	if !strings.HasPrefix(h.stdout.String(), "# proy starter configuration") {
		t.Errorf("stdout: %q", h.stdout.String())
	}
}
