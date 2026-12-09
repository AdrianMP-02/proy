package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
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

type harness struct {
	app    *cli.App
	stdout *bytes.Buffer
	stderr *bytes.Buffer
	home   string
	cwd    string
	env    map[string]string
}

func newHarness(t *testing.T, gitVersion string) *harness {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	h := &harness{stdout: &bytes.Buffer{}, stderr: &bytes.Buffer{}, home: filepath.Join(dir, "home"), cwd: filepath.Join(dir, "cwd"), env: map[string]string{}}
	for _, d := range []string{h.home, h.cwd, filepath.Join(dir, "cfg")} {
		if err := os.MkdirAll(d, 0o755); err != nil { //nolint:gosec // test
			t.Fatal(err)
		}
	}
	fake := (&runner.Fake{}).On(runner.Result{Stdout: []byte(gitVersion)}, nil, runner.Git, "version")
	h.app = &cli.App{
		Stdout: h.stdout, Stderr: h.stderr,
		Getenv:        func(k string) string { return h.env[k] },
		Now:           func() time.Time { return time.Date(2026, 12, 6, 10, 15, 0, 0, time.UTC) },
		Home:          func() (string, error) { return h.home, nil },
		Cwd:           func() (string, error) { return h.cwd, nil },
		UserConfigDir: func() (string, error) { return filepath.Join(dir, "cfg"), nil },
		Resolve: func(runner.ResolveOptions) runner.Resolved {
			return runner.Resolved{Paths: map[runner.Tool]string{runner.Git: "/usr/bin/git"}, Problems: map[runner.Tool]error{}}
		},
		NewRunner: func(runner.Resolved, time.Duration, []string) runner.Runner { return fake },
	}
	return h
}

func (h *harness) writeConfig(t *testing.T, toml string) {
	t.Helper()
	cfgDir := filepath.Join(filepath.Dir(h.cwd), "cfg", "proy")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil { //nolint:gosec // test
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfgDir, "config.toml"), []byte(toml), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (h *harness) run(args ...string) int { return h.app.Execute(args) }

const goodGit = "git version 2.56.1\n"

func TestStatusJSONValidAgainstSchema(t *testing.T) {
	h := newHarness(t, goodGit)
	if code := h.run("status", "--json", "--root", h.cwd); code != cli.ExitOK {
		t.Fatalf("exit %d: %s", code, h.stderr)
	}
	if err := schematest.Validate(report.KindStatus, h.stdout.Bytes()); err != nil {
		t.Fatalf("%v\n%s", err, h.stdout)
	}
	var doc map[string]any
	if err := json.Unmarshal(h.stdout.Bytes(), &doc); err != nil {
		t.Fatalf("stdout no es solo JSON: %v", err)
	}
	if doc["schema_version"] != report.SchemaVersion || doc["kind"] != "status" || doc["generated_at"] != "2026-12-06T10:15:00Z" {
		t.Errorf("%v", doc)
	}
	if strings.Contains(h.stdout.String(), "warning") {
		t.Error("mensajes humanos en stdout")
	}
}

func TestDoctorJSONValidAndOffline(t *testing.T) {
	h := newHarness(t, goodGit)
	if code := h.run("doctor", "--json", "--offline", "--fail-on", "high", "--root", h.cwd); code != cli.ExitOK {
		t.Fatalf("exit %d: %s", code, h.stderr)
	}
	if err := schematest.Validate(report.KindDoctor, h.stdout.Bytes()); err != nil {
		t.Fatalf("%v\n%s", err, h.stdout)
	}
	if !strings.Contains(h.stdout.String(), `"offline": true`) {
		t.Errorf("offline: %s", h.stdout)
	}
}

func TestHumanOutput(t *testing.T) {
	h := newHarness(t, goodGit)
	if code := h.run("status", "--root", h.cwd); code != 0 || !strings.Contains(h.stdout.String(), "No repositories") {
		t.Fatalf("%d %q", code, h.stdout)
	}
	h = newHarness(t, goodGit)
	if code := h.run("doctor", "--offline", "--root", h.cwd); code != 0 || !strings.Contains(h.stdout.String(), "No findings") {
		t.Fatalf("%d %q", code, h.stdout)
	}
}

func TestDefaultRootWarnsOnStderr(t *testing.T) {
	h := newHarness(t, goodGit)
	if code := h.run("status", "--json"); code != 0 {
		t.Fatal(code)
	}
	if !strings.Contains(h.stderr.String(), "scanning the current directory") {
		t.Errorf("stderr: %q", h.stderr)
	}
}

func TestTrustReposWarns(t *testing.T) {
	h := newHarness(t, goodGit)
	h.run("status", "--trust-repos", "--root", h.cwd)
	if !strings.Contains(h.stderr.String(), "--trust-repos") {
		t.Errorf("stderr: %q", h.stderr)
	}
}

func TestRootIsRepeatableAndFileAndEnvPrecedence(t *testing.T) {
	h := newHarness(t, goodGit)
	h.writeConfig(t, "[scan]\nroots = [\"/file/root\"]\n")
	h.env["PROY_ROOT"] = "/env/root"
	// Con dos --root: se usan solo ellos; no existen -> avisos, código 0.
	code := h.run("status", "--json", "--root", "/flag/a", "--root", "/flag/b")
	if code != 0 {
		t.Fatalf("%d %s", code, h.stderr)
	}
	w := h.stderr.String()
	if !strings.Contains(w, `"a"`) || !strings.Contains(w, `"b"`) {
		t.Errorf("avisos de raíces: %q", w)
	}
	if strings.Count(w, "skipped") != 2 {
		t.Errorf("deben usarse solo las dos --root: %q", w)
	}
}

func TestUnknownConfigKeyExit2(t *testing.T) {
	h := newHarness(t, goodGit)
	h.writeConfig(t, "bogus = 1\n")
	if code := h.run("status", "--json"); code != cli.ExitUsage {
		t.Fatalf("exit %d", code)
	}
	if h.stdout.Len() != 0 || !strings.Contains(h.stderr.String(), "unknown key") {
		t.Errorf("stdout=%q stderr=%q", h.stdout, h.stderr)
	}
}

func TestTokenKeyRejectedWithoutLeak(t *testing.T) {
	h := newHarness(t, goodGit)
	h.writeConfig(t, "token = \"ghp_TOPSECRET123\"\n")
	if code := h.run("doctor", "--json"); code != cli.ExitUsage {
		t.Fatalf("exit %d", code)
	}
	if strings.Contains(h.stderr.String(), "TOPSECRET") || h.stdout.Len() != 0 {
		t.Errorf("fuga: %q %q", h.stderr, h.stdout)
	}
}

func TestUsageErrors(t *testing.T) {
	for _, args := range [][]string{
		{"--bogus"},
		{"status", "--bogus"},
		{"nope"},
		{"status", "extra"},
		{"doctor", "--fail-on", "extreme"},
		{"status", "--config", "/no/existe.toml"},
		{"status", "--json", "--fail-on", "low"},
	} {
		h := newHarness(t, goodGit)
		if code := h.run(args...); code != cli.ExitUsage {
			t.Errorf("%v: exit %d, quiero 2 (stderr %q)", args, code, h.stderr)
		}
	}
}

func TestOldGitExit2(t *testing.T) {
	h := newHarness(t, "git version 2.43.0\n")
	if code := h.run("status", "--root", h.cwd); code != cli.ExitUsage || !strings.Contains(h.stderr.String(), "2.44") {
		t.Fatalf("%d %q", code, h.stderr)
	}
}

func TestGitMissingOrUnsafeExit2(t *testing.T) {
	h := newHarness(t, goodGit)
	h.app.Resolve = func(runner.ResolveOptions) runner.Resolved {
		return runner.Resolved{Paths: map[runner.Tool]string{}, Problems: map[runner.Tool]error{runner.Git: runner.ErrUnsafeBinary}}
	}
	if code := h.run("status", "--root", h.cwd); code != cli.ExitUsage {
		t.Fatalf("%d", code)
	}
}

func TestResolveGetsScannedRootsAsForbidden(t *testing.T) {
	h := newHarness(t, goodGit)
	var got []string
	inner := h.app.Resolve
	h.app.Resolve = func(o runner.ResolveOptions) runner.Resolved { got = o.ForbiddenRoots; return inner(o) }
	h.run("status", "--root", "/r1", "--repo", "/r2")
	if len(got) != 2 || got[0] != "/r1" || got[1] != "/r2" {
		t.Errorf("ForbiddenRoots = %v", got)
	}
}

func TestTooManyReposExit2(t *testing.T) {
	h := newHarness(t, goodGit)
	for i := 0; i < 501; i++ {
		if err := os.MkdirAll(filepath.Join(h.cwd, "r"+strings.Repeat("x", i%7), "n"+string(rune('a'+i%26))+strings.Repeat("y", i/26), ".git"), 0o755); err != nil { //nolint:gosec // test
			t.Fatal(err)
		}
	}
	if code := h.run("status", "--root", h.cwd); code != cli.ExitUsage || !strings.Contains(h.stderr.String(), "500") {
		t.Fatalf("%d %q", code, h.stderr)
	}
}

func TestStdoutWriteFailure(t *testing.T) {
	h := newHarness(t, goodGit)
	h.app.Stdout = failWriter{}
	if code := h.run("status", "--json", "--root", h.cwd); code != cli.ExitTotal {
		t.Fatalf("%d", code)
	}
	if code := h.run("doctor", "--root", h.cwd); code != cli.ExitTotal {
		t.Fatalf("%d", code)
	}
}

type failWriter struct{}

func (failWriter) Write([]byte) (int, error) { return 0, os.ErrClosed }

func TestCombinePriority(t *testing.T) {
	cases := []struct {
		in   []int
		want int
	}{
		{nil, 0}, {[]int{0}, 0}, {[]int{1, 0}, 1}, {[]int{3, 1}, 3}, {[]int{4, 3}, 4}, {[]int{2, 4, 3, 1}, 2}, {[]int{1, 4}, 4},
	}
	for _, c := range cases {
		if got := cli.Combine(c.in...); got != c.want {
			t.Errorf("Combine(%v) = %d, quiero %d", c.in, got, c.want)
		}
	}
}

func TestVersionAndMain(t *testing.T) {
	if cli.Version() == "" {
		t.Error("versión vacía")
	}
	var out, errb bytes.Buffer
	if code := cli.Main([]string{"--version"}, &out, &errb); code != 0 || !strings.Contains(out.String(), "proy version") {
		t.Fatalf("%d %q %q", code, out.String(), errb.String())
	}
	out.Reset()
	if code := cli.Main([]string{"--help"}, &out, &errb); code != 0 || !strings.Contains(out.String(), "--root") {
		t.Fatalf("%d %q", code, out.String())
	}
}

func TestMainWithRealRunnerAndRoot(t *testing.T) {
	// Solo se omite si git no está instalado; cualquier otro fallo es real.
	if res := runner.Resolve(runner.ResolveOptions{Tools: []runner.Tool{runner.Git}}); errors.Is(res.Problems[runner.Git], runner.ErrToolMissing) {
		gittest.Inconclusive(t, "git no está instalado")
	}
	root := t.TempDir()
	var out, errb bytes.Buffer
	code := cli.Main([]string{"status", "--json", "--root", root}, &out, &errb)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	if err := schematest.Validate(report.KindStatus, out.Bytes()); err != nil {
		t.Fatal(err)
	}
}

type ctxRunner struct{}

func (ctxRunner) Run(ctx context.Context, _ runner.Request) (runner.Result, error) {
	return runner.Result{}, ctx.Err()
}

// BAJO-1: una cancelación (SIGINT/SIGTERM/SIGHUP) sale con 130, no como error de uso.
func TestCancellationExits130(t *testing.T) {
	h := newHarness(t, goodGit)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	h.app.Ctx = ctx
	h.app.NewRunner = func(runner.Resolved, time.Duration, []string) runner.Runner { return ctxRunner{} }
	if code := h.run("status", "--root", h.cwd); code != cli.ExitInterrupted {
		t.Fatalf("exit %d, quiero 130", code)
	}
	if !strings.Contains(h.stderr.String(), "interrupted") {
		t.Errorf("stderr: %q", h.stderr)
	}
}

// BAJO-3: el aviso de «sin configuración» solo sale si no se cargó ningún fichero.
func TestDefaultRootMessageDependsOnLoadedFile(t *testing.T) {
	h := newHarness(t, goodGit)
	h.writeConfig(t, "config_version = 1\n")
	if code := h.run("status", "--json"); code != 0 {
		t.Fatal(code)
	}
	if strings.Contains(h.stderr.String(), "no configuration found") || !strings.Contains(h.stderr.String(), "no roots or repos configured") {
		t.Errorf("stderr: %q", h.stderr)
	}
}

// BAJO-2: los avisos pasan por Sanitize.
func TestWarningsAreSanitized(t *testing.T) {
	h := newHarness(t, goodGit)
	secret := "ghp_" + strings.Repeat("Ab1", 12)
	h.writeConfig(t, "[scan]\nroots = [\"/no/existe/"+secret+"\"]\n")
	if code := h.run("status", "--json"); code != 0 {
		t.Fatalf("%d %s", code, h.stderr)
	}
	if !strings.Contains(h.stderr.String(), "skipped") || strings.Contains(h.stderr.String(), "Ab1Ab1") {
		t.Errorf("aviso sin sanear: %q", h.stderr)
	}
}
