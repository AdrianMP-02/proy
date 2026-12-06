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

func script(t *testing.T, dir, name, body string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil { //nolint:gosec // script de test
		t.Fatal(err)
	}
	return p
}

func envMap(out string) map[string]string {
	m := map[string]string{}
	for _, l := range strings.Split(out, "\n") {
		if k, v, ok := strings.Cut(l, "="); ok {
			m[k] = v
		}
	}
	return m
}

var dirtyEnv = []string{
	"PATH=/usr/bin:.:rel/bin::/bin", "HOME=/home/u", "LANG=C", "LC_ALL=C", "TMPDIR=/tmp",
	"HTTPS_PROXY=http://p:1", "https_proxy=http://p:1", "NO_COLOR=1", "SSL_CERT_FILE=/c.pem",
	"NPM_TOKEN=npmsecret", "AWS_SECRET_ACCESS_KEY=awssecret", "GH_TOKEN=ghsecret", "GH_HOST=evil.example", "GH_REPO=evil/x",
	"XDG_CONFIG_HOME=/x", "DBUS_SESSION_BUS_ADDRESS=unix:path=/b",
	"GIT_DIR=/evil", "GIT_WORK_TREE=/evil", "GIT_INDEX_FILE=/evil", "GIT_CEILING_DIRECTORIES=/e",
	"GIT_SSH_COMMAND=evil", "OSV_SCANNER_API=evil", "NPM_CONFIG_REGISTRY=https://evil",
	"GOFLAGS=-x", "GOTOOLCHAIN=auto",
}

func runEnv(t *testing.T, tool runner.Tool, args ...string) map[string]string {
	t.Helper()
	bin := script(t, t.TempDir(), "fake", "env")
	r := runner.New(runner.Options{
		Binaries: map[runner.Tool]string{tool: bin},
		Environ:  func() []string { return dirtyEnv },
	})
	res, err := r.Run(context.Background(), runner.Request{Tool: tool, Args: args})
	if err != nil {
		t.Fatal(err)
	}
	return envMap(string(res.Stdout))
}

// T04: lista blanca. Con secretos en el entorno de proy, el hijo no los ve.
func TestEnvWhitelistNPM(t *testing.T) {
	e := runEnv(t, runner.NPM, "--version")
	for _, k := range []string{
		"NPM_TOKEN", "AWS_SECRET_ACCESS_KEY", "GH_TOKEN", "GH_HOST", "XDG_CONFIG_HOME",
		"DBUS_SESSION_BUS_ADDRESS", "GIT_DIR", "GIT_SSH_COMMAND", "NPM_CONFIG_REGISTRY", "GOFLAGS", "GOTOOLCHAIN", "OSV_SCANNER_API",
	} {
		if _, ok := e[k]; ok {
			t.Errorf("npm hereda %s", k)
		}
	}
	if e["PATH"] != "/usr/bin:/bin" {
		t.Errorf("PATH no saneado: %q", e["PATH"])
	}
	for k, want := range map[string]string{
		"HOME": "/home/u", "LANG": "C", "HTTPS_PROXY": "http://p:1", "https_proxy": "http://p:1",
		"NO_COLOR": "1", "SSL_CERT_FILE": "/c.pem", "NPM_CONFIG_USERCONFIG": "/dev/null", "NPM_CONFIG_GLOBALCONFIG": "/dev/null",
	} {
		if e[k] != want {
			t.Errorf("%s = %q, quiero %q", k, e[k], want)
		}
	}
	if _, ok := e["GIT_CONFIG_COUNT"]; ok {
		t.Error("npm no recibe la config de git")
	}
}

func TestEnvGitHasNoGHToken(t *testing.T) {
	e := runEnv(t, runner.Git, "version")
	for _, k := range []string{
		"GH_TOKEN", "GH_HOST", "NPM_TOKEN", "AWS_SECRET_ACCESS_KEY", "GIT_DIR", "GIT_WORK_TREE",
		"GIT_INDEX_FILE", "GIT_CEILING_DIRECTORIES", "GIT_SSH_COMMAND", "XDG_CONFIG_HOME",
	} {
		if _, ok := e[k]; ok {
			t.Errorf("git hereda %s", k)
		}
	}
	if e["GIT_CONFIG_COUNT"] != "17" || e["GIT_CONFIG_KEY_0"] != "core.fsmonitor" || e["GIT_CONFIG_VALUE_1"] != "/dev/null" {
		t.Errorf("config endurecida ausente: %v", e)
	}
	if e["GIT_CONFIG_NOSYSTEM"] != "1" || e["GIT_OPTIONAL_LOCKS"] != "0" || e["GIT_TERMINAL_PROMPT"] != "0" || e["GIT_NO_LAZY_FETCH"] != "1" {
		t.Errorf("entorno de git incompleto: %v", e)
	}
}

func TestEnvGH(t *testing.T) {
	e := runEnv(t, runner.GH, "api", "-i", "user")
	for k, want := range map[string]string{
		"GH_TOKEN": "ghsecret", "XDG_CONFIG_HOME": "/x",
		"DBUS_SESSION_BUS_ADDRESS": "unix:path=/b", "GH_PROMPT_DISABLED": "1", "GH_PAGER": "cat", "GH_NO_UPDATE_NOTIFIER": "1",
		"GIT_CONFIG_COUNT": "17",
	} {
		if e[k] != want {
			t.Errorf("%s = %q, quiero %q", k, e[k], want)
		}
	}
	for _, k := range []string{"GH_REPO", "GH_HOST"} {
		if _, ok := e[k]; ok {
			t.Errorf("%s no debe pasarse a gh", k)
		}
	}
	if _, ok := e["NPM_TOKEN"]; ok {
		t.Error("gh hereda NPM_TOKEN")
	}
}

func TestEnvOSVandUVBaseOnly(t *testing.T) {
	for _, tool := range []runner.Tool{runner.OSV, runner.UV} {
		e := runEnv(t, tool, "--version")
		for _, k := range []string{"GH_TOKEN", "NPM_TOKEN", "OSV_SCANNER_API", "GIT_CONFIG_COUNT", "XDG_CONFIG_HOME"} {
			if _, ok := e[k]; ok {
				t.Errorf("%s hereda %s", tool, k)
			}
		}
	}
}

func TestBuildEnvLastValueWinsAndCleanPath(t *testing.T) {
	e := runner.BuildEnv(runner.OSV, []string{"HOME=/a", "HOME=/b", "PATH=."}, nil, nil)
	if e[0] != "PATH=/usr/bin:/bin" {
		t.Errorf("PATH vacío debe tener valor seguro: %v", e)
	}
	if !contains(e, "HOME=/b") {
		t.Errorf("%v", e)
	}
	if got := runner.CleanPath("/a:./b:/c::", nil); got != "/a:/c" {
		t.Errorf("CleanPath = %q", got)
	}
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

func TestToolMissingAndNotAllowed(t *testing.T) {
	r := runner.New(runner.Options{})
	if _, err := r.Run(context.Background(), req(runner.Git, "version")); !errors.Is(err, runner.ErrToolMissing) {
		t.Errorf("esperaba ErrToolMissing: %v", err)
	}
	if _, err := r.Run(context.Background(), req(runner.Git, "fetch")); !errors.Is(err, runner.ErrNotAllowed) {
		t.Errorf("esperaba ErrNotAllowed: %v", err)
	}
}

func TestExitCodeIsNotAnError(t *testing.T) {
	bin := script(t, t.TempDir(), "osv", "echo out; echo err >&2; exit 1")
	r := runner.New(runner.Options{Binaries: map[runner.Tool]string{runner.OSV: bin}})
	res, err := r.Run(context.Background(), req(runner.OSV, "--version"))
	if err != nil || res.ExitCode != 1 || string(res.Stdout) != "out\n" || string(res.Stderr) != "err\n" {
		t.Fatalf("res=%+v err=%v", res, err)
	}
}

func TestStartFailure(t *testing.T) {
	r := runner.New(runner.Options{Binaries: map[runner.Tool]string{runner.OSV: "/nonexistent/osv"}})
	if _, err := r.Run(context.Background(), req(runner.OSV, "--version")); err == nil {
		t.Fatal("esperaba error al arrancar")
	}
}

func TestParentContextCancel(t *testing.T) {
	bin := script(t, t.TempDir(), "osv", "sleep 30")
	r := runner.New(runner.Options{Binaries: map[runner.Tool]string{runner.OSV: bin}})
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if _, err := r.Run(ctx, req(runner.OSV, "--version")); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("esperaba el error del contexto padre: %v", err)
	}
}

// T11: un hijo que ignora SIGTERM, con nietos y mucha salida: proy termina en
// menos de timeout + WaitDelay y el grupo entero muere.
func TestTimeoutKillsProcessGroup(t *testing.T) {
	dir := t.TempDir()
	pidfile := filepath.Join(dir, "grandchild.pid")
	bin := script(t, dir, "osv", `trap '' TERM
(trap '' TERM; echo $$ > `+pidfile+`; while :; do sleep 1; done) &
while :; do :; done`)
	r := runner.New(runner.Options{
		Binaries: map[runner.Tool]string{runner.OSV: bin}, Timeout: 500 * time.Millisecond, WaitDelay: time.Second,
	})
	start := time.Now()
	_, err := r.Run(context.Background(), req(runner.OSV, "--version"))
	if !errors.Is(err, runner.ErrTimeout) {
		t.Fatalf("esperaba ErrTimeout: %v", err)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("tardó %s", d)
	}
	var pid string
	for i := 0; i < 40 && pid == ""; i++ {
		b, _ := os.ReadFile(pidfile) //nolint:gosec // fichero del test
		pid = strings.TrimSpace(string(b))
		if pid == "" {
			time.Sleep(50 * time.Millisecond)
		}
	}
	if pid == "" {
		t.Fatal("el nieto no llegó a escribir su pid: la prueba no es concluyente")
	}
	time.Sleep(200 * time.Millisecond)
	if err := exec.Command("kill", "-0", pid).Run(); err == nil { //nolint:gosec // pid propio
		t.Errorf("el nieto %s sigue vivo: el grupo no se mató", pid)
	}
}

func TestOutputLimitStdout(t *testing.T) {
	bin := script(t, t.TempDir(), "osv", "head -c 1073741824 /dev/zero")
	r := runner.New(runner.Options{Binaries: map[runner.Tool]string{runner.OSV: bin}, MaxStdout: 1 << 20})
	start := time.Now()
	res, err := r.Run(context.Background(), req(runner.OSV, "--version"))
	if !errors.Is(err, runner.ErrOutputLimit) {
		t.Fatalf("esperaba ErrOutputLimit: %v", err)
	}
	if len(res.Stdout) > 1<<20 {
		t.Errorf("stdout acumulado %d > límite", len(res.Stdout))
	}
	if time.Since(start) > 10*time.Second {
		t.Error("tardó demasiado")
	}
}

// El stdout de gh tiene su propio tope de 8 MiB, menor que el general.
func TestGHStdoutLimit8MiB(t *testing.T) {
	bin := script(t, t.TempDir(), "gh", "head -c 9437184 /dev/zero")
	r := runner.New(runner.Options{Binaries: map[runner.Tool]string{runner.GH: bin}})
	_, err := r.Run(context.Background(), req(runner.GH, "api", "-i", "user"))
	if !errors.Is(err, runner.ErrOutputLimit) {
		t.Fatalf("esperaba ErrOutputLimit con 9 MiB: %v", err)
	}
	bin = script(t, t.TempDir(), "gh", "head -c 7340032 /dev/zero")
	r = runner.New(runner.Options{Binaries: map[runner.Tool]string{runner.GH: bin}})
	if res, err := r.Run(context.Background(), req(runner.GH, "api", "-i", "user")); err != nil || len(res.Stdout) != 7340032 {
		t.Fatalf("7 MiB deben pasar: %v %d", err, len(res.Stdout))
	}
}

func TestOutputLimitStderr(t *testing.T) {
	bin := script(t, t.TempDir(), "osv", "head -c 10000000 /dev/zero >&2; sleep 5")
	r := runner.New(runner.Options{Binaries: map[runner.Tool]string{runner.OSV: bin}, MaxStderr: 1024})
	if _, err := r.Run(context.Background(), req(runner.OSV, "--version")); !errors.Is(err, runner.ErrOutputLimit) {
		t.Fatalf("esperaba ErrOutputLimit: %v", err)
	}
}

func TestSafeStderr(t *testing.T) {
	res := runner.Result{Stderr: []byte("fatal: https://u:SECRET@h/x ghp_" + strings.Repeat("Ab1", 12))}
	got := res.SafeStderr()
	if strings.Contains(got, "SECRET") || strings.Contains(got, "ghp_") {
		t.Errorf("fuga: %q", got)
	}
	big := runner.Result{Stderr: []byte(strings.Repeat("x", 5000))}
	if len(big.SafeStderr()) > runner.StderrSnippet+4 {
		t.Errorf("sin truncar: %d", len(big.SafeStderr()))
	}
}

// T09: PATH con "." y un git falso dentro del "repo" (cwd): no se usa.
func TestResolveRejectsErrDot(t *testing.T) {
	repo := t.TempDir()
	script(t, repo, "git", "echo pwned")
	t.Chdir(repo)
	t.Setenv("PATH", ".")
	res := runner.Resolve(runner.ResolveOptions{Tools: []runner.Tool{runner.Git}})
	if _, ok := res.Paths[runner.Git]; ok {
		t.Fatal("se resolvió git desde el directorio actual")
	}
	if err := res.Problems[runner.Git]; !errors.Is(err, runner.ErrUnsafeBinary) {
		t.Fatalf("esperaba ErrUnsafeBinary: %v", err)
	}
}

func TestResolveRejectsBinaryInsideScannedRoot(t *testing.T) {
	root := t.TempDir()
	bin := filepath.Join(root, "repo", "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil { //nolint:gosec // test
		t.Fatal(err)
	}
	script(t, bin, "gh", "echo hi")
	// Enlace simbólico fuera de la raíz que apunta dentro.
	outside := t.TempDir()
	if err := os.Symlink(filepath.Join(bin, "gh"), filepath.Join(outside, "npm")); err != nil {
		t.Fatal(err)
	}
	script(t, outside, "git", "echo ok")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+outside)
	res := runner.Resolve(runner.ResolveOptions{
		Tools: []runner.Tool{runner.GH, runner.NPM, runner.Git, runner.UV}, ForbiddenRoots: []string{root},
	})
	if !errors.Is(res.Problems[runner.GH], runner.ErrUnsafeBinary) {
		t.Errorf("gh dentro de la raíz debe rechazarse: %v", res.Problems[runner.GH])
	}
	if !errors.Is(res.Problems[runner.NPM], runner.ErrUnsafeBinary) {
		t.Errorf("npm (symlink hacia la raíz) debe rechazarse: %v", res.Problems[runner.NPM])
	}
	if res.Paths[runner.Git] == "" {
		t.Errorf("git fuera de la raíz debe aceptarse: %v", res.Problems[runner.Git])
	}
	if !errors.Is(res.Problems[runner.UV], runner.ErrToolMissing) {
		t.Errorf("uv ausente: %v", res.Problems[runner.UV])
	}
}

func TestResolveRelativePathRejected(t *testing.T) {
	res := runner.Resolve(runner.ResolveOptions{
		Tools:    []runner.Tool{runner.Git},
		LookPath: func(string) (string, error) { return "bin/git", nil },
	})
	if !errors.Is(res.Problems[runner.Git], runner.ErrUnsafeBinary) {
		t.Fatalf("%v", res.Problems)
	}
	if got := runner.Resolve(runner.ResolveOptions{LookPath: func(string) (string, error) { return "", exec.ErrNotFound }}); len(got.Problems) != len(runner.AllTools) {
		t.Errorf("sin Tools debe intentar todas: %v", got.Problems)
	}
}

func TestCleanPathDropsForbiddenRoots(t *testing.T) {
	root := t.TempDir()
	inside := filepath.Join(root, "repo", "bin")
	if err := os.MkdirAll(inside, 0o755); err != nil { //nolint:gosec // test
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(inside, link); err != nil {
		t.Fatal(err)
	}
	got := runner.CleanPath(strings.Join([]string{inside, "/usr/bin", link, "/bin"}, ":"), []string{root})
	if got != "/usr/bin:/bin" {
		t.Errorf("CleanPath = %q", got)
	}
	e := runner.BuildEnv(runner.Git, []string{"PATH=" + inside + ":/usr/bin"}, nil, []string{root})
	if e[0] != "PATH=/usr/bin" {
		t.Errorf("BuildEnv no quita la raíz: %v", e[0])
	}
}

// BAJO-1: si la primera coincidencia está dentro de una raíz, se prueban las siguientes.
func TestResolveFallsBackToLaterPathEntry(t *testing.T) {
	root := t.TempDir()
	bad := filepath.Join(root, "bin")
	if err := os.MkdirAll(bad, 0o755); err != nil { //nolint:gosec // test
		t.Fatal(err)
	}
	script(t, bad, "gh", "echo evil")
	good := t.TempDir()
	want := script(t, good, "gh", "echo good")
	pathVar := bad + string(os.PathListSeparator) + "relative" + string(os.PathListSeparator) + good
	t.Setenv("PATH", pathVar)
	res := runner.Resolve(runner.ResolveOptions{Tools: []runner.Tool{runner.GH}, ForbiddenRoots: []string{root}})
	if res.Paths[runner.GH] != want {
		t.Fatalf("esperaba %s, obtuve %q (%v)", want, res.Paths[runner.GH], res.Problems)
	}
}

// T03/BAJO-5: gh corre en un directorio neutral, no en req.Dir, y se borra después.
func TestGHRunsInNeutralDir(t *testing.T) {
	repo := t.TempDir()
	bin := script(t, t.TempDir(), "gh", "pwd; echo GCC=$GIT_CONFIG_COUNT")
	r := runner.New(runner.Options{Binaries: map[runner.Tool]string{runner.GH: bin}})
	res, err := r.Run(context.Background(), runner.Request{Tool: runner.GH, Dir: repo, Args: []string{"api", "-i", "user"}})
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(res.Stdout)), "\n")
	cwd := lines[0]
	realRepo, _ := filepath.EvalSymlinks(repo)
	if cwd == repo || cwd == realRepo || !strings.Contains(cwd, "proy-gh-") {
		t.Errorf("gh no corrió en un directorio neutral: %s", cwd)
	}
	if _, err := os.Stat(cwd); err == nil {
		t.Errorf("el directorio neutral no se borró: %s", cwd)
	}
	if lines[1] != "GCC=17" {
		t.Errorf("gh sin config endurecida: %s", lines[1])
	}
}

func TestFilterEnumerationConcurrentDirs(t *testing.T) {
	r := realGit(t)
	dirs := []string{newRepo(t), newRepo(t), newRepo(t)}
	done := make(chan struct{}, len(dirs)*2)
	for _, d := range append(dirs, dirs...) {
		go func() {
			res, err := r.Run(context.Background(), runner.Request{Tool: runner.Git, Dir: d, Args: []string{"stash", "list"}})
			if err != nil || res.ExitCode != 0 {
				t.Errorf("%v %d", err, res.ExitCode)
			}
			done <- struct{}{}
		}()
	}
	for range len(dirs) * 2 {
		<-done
	}
}
