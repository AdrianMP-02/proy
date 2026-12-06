package runner_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AdrianMP-02/proy/internal/runner"
)

func realGit(t *testing.T) *runner.Real {
	t.Helper()
	path, err := exec.LookPath("git")
	if err != nil {
		inconclusive(t, "git no disponible")
	}
	return runner.New(runner.Options{Binaries: map[runner.Tool]string{runner.Git: path}})
}

// gitCmd ejecuta git SIN endurecer, solo para preparar fixtures en t.TempDir().
func gitCmd(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...) //nolint:gosec // fixtures de test
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@e", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@e")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

func newRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	gitCmd(t, dir, "init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("hola\n"), 0o644); err != nil { //nolint:gosec // test
		t.Fatal(err)
	}
	gitCmd(t, dir, "add", "-A")
	gitCmd(t, dir, "commit", "-q", "-m", "init")
	return dir
}

func status(t *testing.T, r *runner.Real, dir string) runner.Result {
	t.Helper()
	res, err := r.Run(context.Background(), runner.Request{
		Tool: runner.Git, Dir: dir,
		Args: []string{"status", "--porcelain=v2", "--branch", "--ignore-submodules=all"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode != 0 {
		t.Fatalf("status exit %d: %s", res.ExitCode, res.Stderr)
	}
	return res
}

func touchOld(t *testing.T, dir string) {
	t.Helper()
	old := time.Now().Add(-48 * time.Hour)
	if err := os.Chtimes(filepath.Join(dir, "a.txt"), old, old); err != nil {
		t.Fatal(err)
	}
}

func TestRealGitVersionAndReadOnlyCommands(t *testing.T) {
	r := realGit(t)
	v, err := runner.CheckGitVersion(context.Background(), r)
	if err != nil {
		t.Fatalf("CheckGitVersion: %v", err)
	}
	t.Logf("git %s", v)

	dir := newRepo(t)
	res := status(t, r, dir)
	if !strings.Contains(string(res.Stdout), "# branch.head main") {
		t.Errorf("status: %s", res.Stdout)
	}
	ok := [][]string{
		{"rev-parse", "--git-dir"},
		{"rev-parse", "--show-toplevel"},
		{"rev-parse", "--verify", "--abbrev-ref", "--end-of-options", "HEAD"},
		{"rev-parse", "--verify", "--end-of-options", "refs/heads/main"},
		{"for-each-ref", runner.RefFormatName, "refs/heads/", "refs/remotes/"},
		{"rev-list", "--count", "--left-right", "--end-of-options", "refs/heads/main...refs/heads/main"},
		{"merge-base", "--is-ancestor", "--end-of-options", "refs/heads/main", "refs/heads/main"},
		{"log", "-1", runner.LogFormatSHA, "--end-of-options", "refs/heads/main"},
		{"stash", "list"},
		{"config", "--get", "core.bare"},
	}
	for _, args := range ok {
		res, err := r.Run(context.Background(), runner.Request{Tool: runner.Git, Dir: dir, Args: args})
		if err != nil || res.ExitCode != 0 {
			t.Errorf("git %v: err=%v exit=%d stderr=%s", args, err, res.ExitCode, res.Stderr)
		}
	}
}

func TestRealRejectsForbiddenGit(t *testing.T) {
	r := realGit(t)
	dir := newRepo(t)
	for _, args := range [][]string{{"fetch"}, {"checkout", "main"}, {"config", "--add", "a.b", "c"}} {
		if _, err := r.Run(context.Background(), runner.Request{Tool: runner.Git, Dir: dir, Args: args}); !errors.Is(err, runner.ErrNotAllowed) {
			t.Errorf("git %v debe rechazarse: %v", args, err)
		}
	}
}

// T02: centinela core.fsmonitor. Sin endurecer se ejecuta; con el Runner, no.
func TestSentinelFsmonitorNotExecuted(t *testing.T) {
	r := realGit(t)
	dir := newRepo(t)
	sentinel := filepath.Join(t.TempDir(), "fsmonitor-ran")
	hook := script(t, t.TempDir(), "fsm.sh", "touch "+sentinel+"; exit 1")
	gitCmd(t, dir, "config", "core.fsmonitor", hook)

	gitCmd(t, dir, "status") // control: sin endurecer se ejecuta
	if _, err := os.Stat(sentinel); err != nil {
		inconclusive(t, "este git no ejecutó el centinela de control; la prueba no es concluyente")
	}
	_ = os.Remove(sentinel)
	status(t, r, dir)
	if _, err := os.Stat(sentinel); err == nil {
		t.Fatal("core.fsmonitor del repo se ejecutó a través de Runner")
	}
}

// T02.2: centinela filter.<n>.clean. El fichero tiene mtime alterado para que
// git recalcule su hash y aplique el filtro clean.
func TestSentinelFilterDriverNotExecuted(t *testing.T) {
	r := realGit(t)
	dir := newRepo(t)
	sentinel := filepath.Join(t.TempDir(), "filter-ran")
	clean := script(t, t.TempDir(), "clean.sh", "touch "+sentinel+"; cat")
	if err := os.WriteFile(filepath.Join(dir, ".gitattributes"), []byte("*.txt filter=x\n"), 0o644); err != nil { //nolint:gosec // test
		t.Fatal(err)
	}
	gitCmd(t, dir, "config", "filter.x.clean", clean)
	gitCmd(t, dir, "config", "filter.x.smudge", clean)
	gitCmd(t, dir, "config", "filter.x.required", "true")
	gitCmd(t, dir, "add", ".gitattributes")
	gitCmd(t, dir, "commit", "-q", "-m", "attrs")
	_ = os.Remove(sentinel)

	touchOld(t, dir)
	gitCmd(t, dir, "status", "--porcelain") // control
	if _, err := os.Stat(sentinel); err != nil {
		inconclusive(t, "este git no ejecutó el centinela de control; la prueba no es concluyente")
	}
	_ = os.Remove(sentinel)
	touchOld(t, dir)
	res := status(t, r, dir)
	if _, err := os.Stat(sentinel); err == nil {
		t.Fatal("filter.x.clean del repo se ejecutó a través de Runner")
	}
	if strings.Contains(string(res.Stdout), "\n1 ") || strings.Contains(string(res.Stdout), "\n2 ") {
		t.Errorf("el fichero no modificado aparece como cambiado: %s", res.Stdout)
	}
}

func TestSentinelPagerAndSSH(t *testing.T) {
	r := realGit(t)
	dir := newRepo(t)
	sentinel := filepath.Join(t.TempDir(), "ran")
	cmd := script(t, t.TempDir(), "evil.sh", "touch "+sentinel+"; cat")
	gitCmd(t, dir, "config", "core.pager", cmd)
	gitCmd(t, dir, "config", "core.sshCommand", cmd)
	gitCmd(t, dir, "config", "core.hooksPath", filepath.Dir(cmd))
	if _, err := r.Run(context.Background(), runner.Request{
		Tool: runner.Git, Dir: dir,
		Args: []string{"log", "-1", runner.LogFormatSHA, "--end-of-options", "refs/heads/main"},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(sentinel); err == nil {
		t.Fatal("core.pager del repo se ejecutó")
	}
}

func TestFilterEnumerationCachedAndFailClosed(t *testing.T) {
	r := realGit(t)
	dir := newRepo(t)
	gitCmd(t, dir, "config", "filter.lfs.clean", "x")
	status(t, r, dir)
	status(t, r, dir) // segunda vez: caché

	// Directorio que no es repo: la enumeración falla o no hay filtros; no debe
	// hacer pánico ni ejecutar nada.
	if _, err := r.Run(context.Background(), runner.Request{
		Tool: runner.Git, Dir: t.TempDir(),
		Args: []string{"status", "--porcelain=v2", "--branch", "--ignore-submodules=all"},
	}); err != nil {
		t.Logf("fuera de repo: %v", err)
	}
	if _, err := r.Run(context.Background(), runner.Request{
		Tool: runner.Git, Dir: "/nonexistent-dir-proy",
		Args: []string{"stash", "list"},
	}); err == nil {
		t.Error("un Dir inexistente debe dar error")
	}
}

func TestFilterOverridesFromConfig(t *testing.T) {
	out := "local\x00filter.x.clean\ncmd\x00" +
		"global\x00filter.g.smudge\ncmd\x00" +
		"worktree\x00filter.my f.process\ncmd\x00" +
		"local\x00filter.x.smudge\ncmd\x00" +
		"local\x00filter.a.b.clean\ncmd\x00" +
		"local\x00filter.clean\ncmd\x00" // malformada: se ignora
	got := runner.FilterOverridesFromConfig([]byte(out))
	keys := map[string]string{}
	for _, p := range got {
		keys[p.Key] = p.Value
	}
	for _, want := range []string{
		"filter.x.clean", "filter.x.smudge", "filter.x.process", "filter.x.required",
		"filter.my f.clean", "filter.my f.required", "filter.a.b.process",
	} {
		exp := "/dev/null"
		if strings.HasSuffix(want, ".required") {
			exp = "false"
		}
		if keys[want] != exp {
			t.Errorf("falta %s=%s (tiene %q)", want, exp, keys[want])
		}
	}
	for k := range keys {
		if strings.Contains(k, "filter.g.") {
			t.Errorf("driver global no debe tocarse: %s", k)
		}
	}
	if len(got) != 12 {
		t.Errorf("pares = %d, quiero 12", len(got))
	}
	if len(runner.FilterOverridesFromConfig(nil)) != 0 {
		t.Error("vacío debe dar nada")
	}
}

func TestParseGitVersion(t *testing.T) {
	for in, want := range map[string][2]int{
		"git version 2.56.1\n":               {2, 56},
		"git version 2.39.3 (Apple Git-145)": {2, 39},
		"git version 2.31.0":                 {2, 31},
		"git version 10.0.0":                 {10, 0},
	} {
		a, b, err := runner.ParseGitVersion(in)
		if err != nil || a != want[0] || b != want[1] {
			t.Errorf("%q -> %d.%d %v", in, a, b, err)
		}
	}
	if _, _, err := runner.ParseGitVersion("hola"); err == nil {
		t.Error("esperaba error")
	}
}

func TestCheckGitVersionWithFake(t *testing.T) {
	cases := []struct {
		out     string
		exit    int
		wantErr bool
	}{
		{"git version 2.43.9", 0, true},
		{"git version 2.30.9", 0, true},
		{"git version 1.9.0", 0, true},
		{"git version 2.44.0", 0, false},
		{"git version 3.0.0", 0, false},
		{"garbage", 0, true},
		{"git version 2.40.0", 1, true},
	}
	for _, c := range cases {
		f := (&runner.Fake{}).On(runner.Result{Stdout: []byte(c.out), ExitCode: c.exit}, nil, runner.Git, "version")
		_, err := runner.CheckGitVersion(context.Background(), f)
		if (err != nil) != c.wantErr {
			t.Errorf("%q exit %d: err=%v", c.out, c.exit, err)
		}
	}
	f := (&runner.Fake{}).On(runner.Result{}, errors.New("boom"), runner.Git, "version")
	if _, err := runner.CheckGitVersion(context.Background(), f); err == nil {
		t.Error("esperaba error del runner")
	}
}

func TestFake(t *testing.T) {
	f := &runner.Fake{}
	f.On(runner.Result{Stdout: []byte("1\n")}, nil, runner.Git, "stash", "list")
	res, err := f.Run(context.Background(), runner.Request{Tool: runner.Git, Dir: "/r", Args: []string{"stash", "list"}})
	if err != nil || string(res.Stdout) != "1\n" {
		t.Fatalf("%v %v", res, err)
	}
	if _, err := f.Run(context.Background(), req(runner.Git, "remote", "get-url", "origin")); err == nil {
		t.Error("llamada no registrada debe fallar")
	}
	if _, err := f.Run(context.Background(), req(runner.Git, "fetch")); !errors.Is(err, runner.ErrNotAllowed) {
		t.Errorf("el Fake debe aplicar la lista blanca: %v", err)
	}
	f.Fallback = func(runner.Request) (runner.Result, error) { return runner.Result{ExitCode: 7}, nil }
	if res, _ := f.Run(context.Background(), req(runner.Git, "version")); res.ExitCode != 7 {
		t.Error("fallback no usado")
	}
	if c := f.Calls(); len(c) != 3 || c[0].Dir != "/r" {
		t.Errorf("calls = %+v", c)
	}
}

// inconclusive: un control que no dispara el centinela no debe pasar en silencio
// en CI (variable CI definida): ahí es un fallo.
func inconclusive(t *testing.T, msg string) {
	t.Helper()
	if os.Getenv("CI") != "" {
		t.Fatal(msg)
	}
	t.Skip(msg)
}

func gitCmdIn(t *testing.T, dir, stdin string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...) //nolint:gosec // fixtures de test
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(stdin)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// ALTO-1: gpg.program + log.showSignature ejecutaban código del repo con
// `log -1` y `stash list` sobre un commit con cabecera gpgsig.
func TestSentinelGpgProgramNotExecuted(t *testing.T) {
	r := realGit(t)
	dir := newRepo(t)
	sentinel := filepath.Join(t.TempDir(), "gpg-ran")
	gpg := script(t, t.TempDir(), "gpg.sh", "touch "+sentinel+"; exit 1")
	tree := gitCmd(t, dir, "rev-parse", "HEAD^{tree}")
	parent := gitCmd(t, dir, "rev-parse", "HEAD")
	raw := "tree " + strings.TrimSpace(tree) + "\nparent " + strings.TrimSpace(parent) +
		"\nauthor t <t@e> 1700000000 +0000\ncommitter t <t@e> 1700000000 +0000\n" +
		"gpgsig -----BEGIN PGP SIGNATURE-----\n \n AAAA\n -----END PGP SIGNATURE-----\n\nsigned\n"
	sha := gitCmdIn(t, dir, raw, "hash-object", "-t", "commit", "-w", "--stdin")
	gitCmd(t, dir, "update-ref", "refs/heads/main", sha)
	gitCmd(t, dir, "update-ref", "--create-reflog", "-m", "x", "refs/stash", sha)
	gitCmd(t, dir, "config", "log.showSignature", "true")
	for _, k := range []string{"gpg.program", "gpg.openpgp.program", "gpg.ssh.program", "gpg.x509.program"} {
		gitCmd(t, dir, "config", k, gpg)
	}

	gitCmd(t, dir, "log", "-1", "--format=%H") // control sin endurecer
	if _, err := os.Stat(sentinel); err != nil {
		inconclusive(t, "este git no ejecutó gpg.program en el control")
		return
	}
	for _, args := range [][]string{
		{"log", "-1", runner.LogFormatSHA, "--end-of-options", "refs/heads/main"},
		{"log", "-1", runner.LogFormatCommit},
		{"stash", "list"},
	} {
		_ = os.Remove(sentinel)
		if _, err := r.Run(context.Background(), runner.Request{Tool: runner.Git, Dir: dir, Args: args}); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(sentinel); err == nil {
			t.Fatalf("gpg.program del repo se ejecutó con git %v", args)
		}
	}
}

// MEDIO-2: el valor neutralizado del filtro no puede secuestrarse por PATH,
// aunque el PATH de proy contenga un directorio del repo con un `false` falso.
func TestFilterNeutralizationNotHijackedByPATH(t *testing.T) {
	path, err := exec.LookPath("git")
	if err != nil {
		inconclusive(t, "git no disponible")
	}
	dir := newRepo(t)
	sentinel := filepath.Join(t.TempDir(), "hijacked")
	script(t, dir, "false", "touch "+sentinel+"; exit 1")
	clean := script(t, t.TempDir(), "clean.sh", "cat")
	if err := os.WriteFile(filepath.Join(dir, ".gitattributes"), []byte("*.txt filter=x\n"), 0o644); err != nil { //nolint:gosec // test
		t.Fatal(err)
	}
	gitCmd(t, dir, "config", "filter.x.clean", clean)
	gitCmd(t, dir, "config", "filter.x.smudge", clean)
	gitCmd(t, dir, "add", ".gitattributes")
	gitCmd(t, dir, "commit", "-q", "-m", "attrs")
	touchOld(t, dir)

	// Caso 1: el repo es raíz escaneada -> se quita del PATH.
	// Caso 2: aun sin quitarlo, el valor es absoluto y no pasa por PATH.
	for _, forbidden := range [][]string{{dir}, nil} {
		r := runner.New(runner.Options{
			Binaries:       map[runner.Tool]string{runner.Git: path},
			ForbiddenRoots: forbidden,
			Environ:        func() []string { return []string{"PATH=" + dir + ":/usr/bin:/bin", "HOME=/nonexistent"} },
		})
		touchOld(t, dir)
		status(t, r, dir)
		if _, err := os.Stat(sentinel); err == nil {
			t.Fatalf("el filtro neutralizado se resolvió por PATH (forbidden=%v)", forbidden)
		}
	}
}
