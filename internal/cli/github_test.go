package cli_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/AdrianMP-02/proy/internal/cli"
	"github.com/AdrianMP-02/proy/internal/runner"
	"github.com/AdrianMP-02/proy/internal/runner/gittest"
)

// T04/CISO H3: GH_TOKEN llega solo a gh. Con el Runner real, un envoltorio de
// git registra su entorno y un gh falso registra el suyo; el token no aparece
// en el de git, ni en stdout/stderr, ni en los logs.
func TestGHTokenReachesOnlyGH(t *testing.T) {
	token := "ghp" + "_" + strings.Repeat("TOKEN", 7) + "123456" // construido en ejecución: sin literal que case con gitleaks
	realGit := runner.Resolve(runner.ResolveOptions{Tools: []runner.Tool{runner.Git}}).Paths[runner.Git]
	if realGit == "" {
		gittest.Inconclusive(t, "git no disponible")
	}
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(tmp, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil { //nolint:gosec // test
		t.Fatal(err)
	}
	write := func(name, body string) string {
		p := filepath.Join(bin, name)
		if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body), 0o755); err != nil { //nolint:gosec // script de test
			t.Fatal(err)
		}
		return p
	}
	gitLog, ghLog := filepath.Join(tmp, "git.env"), filepath.Join(tmp, "gh.env")
	wrapGit := write("git", "env >> '"+gitLog+"'\nexec '"+realGit+"' \"$@\"\n")
	fakeGH := write("gh", "env >> '"+ghLog+"'\npwd >> '"+ghLog+"'\necho \"ARGS $*\" >> '"+ghLog+"'\necho '[]'\n")

	root := filepath.Join(tmp, "repos")
	repo := filepath.Join(root, "r")
	if err := os.MkdirAll(repo, 0o755); err != nil { //nolint:gosec // test
		t.Fatal(err)
	}
	gittest.Git(t, repo, "init", "-q", "-b", "main")
	gittest.Git(t, repo, "commit", "-q", "--allow-empty", "-m", "init")
	gittest.Git(t, repo, "remote", "add", "origin", "https://github.com/o/r.git")

	var stdout, stderr bytes.Buffer
	app := &cli.App{
		Stdout: &stdout, Stderr: &stderr,
		Now:  func() time.Time { return time.Date(2026, 12, 6, 10, 15, 0, 0, time.UTC) },
		Home: func() (string, error) { return tmp, nil },
		Resolve: func(runner.ResolveOptions) runner.Resolved {
			return runner.Resolved{Paths: map[runner.Tool]string{runner.Git: wrapGit, runner.GH: fakeGH}, Problems: map[runner.Tool]error{}}
		},
		NewRunner: func(res runner.Resolved, timeout time.Duration, forbidden []string) runner.Runner {
			return runner.New(runner.Options{
				Binaries: res.Paths, Timeout: timeout, ForbiddenRoots: forbidden,
				Environ: func() []string {
					return []string{"PATH=/usr/bin:/bin", "HOME=" + tmp, "GH_TOKEN=" + token, "GITHUB_TOKEN=" + token + "x", "NPM_TOKEN=npmsecret", "GH_HOST=evil.example", "GH_REPO=evil/x"}
				},
			})
		},
	}
	if code := app.Execute([]string{"status", "--json", "--root", root}); code != cli.ExitOK {
		t.Fatalf("exit %d\n%s", code, stderr.String())
	}
	read := func(p string) string {
		b, err := os.ReadFile(p) //nolint:gosec // test
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	gitEnv, ghEnv := read(gitLog), read(ghLog)
	if gitEnv == "" || strings.Contains(gitEnv, "GH_TOKEN") || strings.Contains(gitEnv, token) || strings.Contains(gitEnv, "NPM_TOKEN") || strings.Contains(gitEnv, "GITHUB_TOKEN") {
		t.Errorf("el entorno de git filtra secretos:\n%s", gitEnv)
	}
	if !strings.Contains(ghEnv, "GH_TOKEN="+token) {
		t.Errorf("gh debe recibir GH_TOKEN:\n%s", ghEnv)
	}
	if strings.Contains(ghEnv, "NPM_TOKEN") || strings.Contains(ghEnv, "GITHUB_TOKEN") {
		t.Errorf("gh recibe secretos ajenos:\n%s", ghEnv)
	}
	for _, k := range []string{"GH_HOST", "GH_REPO", "evil.example", "evil/x"} {
		if strings.Contains(ghEnv, k+"=") || (strings.HasPrefix(k, "evil") && strings.Contains(ghEnv, k)) {
			t.Errorf("gh recibió %s del entorno:\n%s", k, ghEnv)
		}
		if strings.Contains(gitEnv, k+"=") {
			t.Errorf("git recibió %s", k)
		}
	}
	wantArgs := "ARGS pr list -R github.com/o/r --state open --json number,title,url,state,isDraft,headRefName,baseRefName,isCrossRepository,reviewDecision,statusCheckRollup,updatedAt --limit 200"
	if strings.Count(ghEnv, "ARGS ") != 1 || !strings.Contains(ghEnv, wantArgs+"\n") {
		t.Errorf("argumentos de gh inesperados:\n%s", ghEnv)
	}
	// gh corrió en un directorio neutral, no en el repo.
	if !strings.Contains(ghEnv, "proy-gh-") || strings.Contains(ghEnv, "\n"+repo+"\n") {
		t.Errorf("gh no corrió en un directorio neutral:\n%s", ghEnv)
	}
	for name, out := range map[string]string{"stdout": stdout.String(), "stderr": stderr.String()} {
		if strings.Contains(out, token) || strings.Contains(out, "TOKENTOKEN") {
			t.Errorf("el token aparece en %s", name)
		}
	}
	if !strings.Contains(stdout.String(), `"status": "ok"`) {
		t.Errorf("sin PRs: %s", stdout.String())
	}
}

func TestUnsafeGHBinaryWarns(t *testing.T) {
	h := newHarness(t, goodGit)
	h.app.Resolve = func(runner.ResolveOptions) runner.Resolved {
		return runner.Resolved{
			Paths:    map[runner.Tool]string{runner.Git: "/usr/bin/git"},
			Problems: map[runner.Tool]error{runner.GH: runner.ErrUnsafeBinary, runner.NPM: runner.ErrToolMissing},
		}
	}
	if code := h.run("status", "--root", h.cwd); code != cli.ExitOK {
		t.Fatalf("exit %d", code)
	}
	if !strings.Contains(h.stderr.String(), "gh is not used") {
		t.Errorf("stderr: %q", h.stderr)
	}
	// gh ausente (no inseguro) o --offline: sin aviso extra.
	h = newHarness(t, goodGit)
	h.app.Resolve = func(runner.ResolveOptions) runner.Resolved {
		return runner.Resolved{Paths: map[runner.Tool]string{runner.Git: "/usr/bin/git"}, Problems: map[runner.Tool]error{runner.GH: runner.ErrToolMissing}}
	}
	h.run("status", "--root", h.cwd)
	if strings.Contains(h.stderr.String(), "gh is not used") {
		t.Errorf("stderr: %q", h.stderr)
	}
}

// A4 / ADR-0006 §4: ante un 404 el mensaje nombra owner/repo del remoto ya
// parseado; el userinfo del remoto y el stderr de gh (con un token) no salen
// en NINGUNA salida, ni en tabla ni en --json, ni por stdout ni por stderr.
func TestGHNotFoundMessageLeaksNothing(t *testing.T) {
	realGit := runner.Resolve(runner.ResolveOptions{Tools: []runner.Tool{runner.Git}}).Paths[runner.Git]
	if realGit == "" {
		gittest.Inconclusive(t, "git no disponible")
	}
	token := "ghp" + "_" + strings.Repeat("TOKEN", 7) + "123456"
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(tmp, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil { //nolint:gosec // test
		t.Fatal(err)
	}
	fakeGH := filepath.Join(bin, "gh")
	script := "#!/bin/sh\necho 'HTTP 404: Not Found (https://u:SECRET@api.github.com/repos/o/r) " + token + "' >&2\nexit 1\n"
	if err := os.WriteFile(fakeGH, []byte(script), 0o755); err != nil { //nolint:gosec // script de test
		t.Fatal(err)
	}
	root := filepath.Join(tmp, "repos")
	repo := filepath.Join(root, "r")
	if err := os.MkdirAll(repo, 0o755); err != nil { //nolint:gosec // test
		t.Fatal(err)
	}
	gittest.Git(t, repo, "init", "-q", "-b", "main")
	gittest.Git(t, repo, "commit", "-q", "--allow-empty", "-m", "init")
	gittest.Git(t, repo, "remote", "add", "origin", "https://u:SECRET@github.com/o/r")

	for _, args := range [][]string{
		{"status", "--root", root},
		{"status", "--json", "--root", root},
		{"doctor", "--root", root},
		{"doctor", "--json", "--root", root},
	} {
		var stdout, stderr bytes.Buffer
		app := &cli.App{
			Stdout: &stdout, Stderr: &stderr,
			Now:  func() time.Time { return time.Date(2026, 12, 6, 10, 15, 0, 0, time.UTC) },
			Home: func() (string, error) { return tmp, nil },
			Resolve: func(runner.ResolveOptions) runner.Resolved {
				return runner.Resolved{Paths: map[runner.Tool]string{runner.Git: realGit, runner.GH: fakeGH}, Problems: map[runner.Tool]error{}}
			},
			NewRunner: func(res runner.Resolved, timeout time.Duration, forbidden []string) runner.Runner {
				return runner.New(runner.Options{
					Binaries: res.Paths, Timeout: timeout, ForbiddenRoots: forbidden,
					Environ: func() []string { return []string{"PATH=/usr/bin:/bin", "HOME=" + tmp} },
				})
			},
		}
		code := app.Execute(args)
		all := stdout.String() + "\n" + stderr.String()
		// status y doctor terminan igual: parcial (3) y con el mensaje nuevo. En
		// doctor sale por el error de los PR fusionados (doctor.go) y no por la
		// visibilidad, que descarta el error a VisUnknown (deps.go).
		if code != cli.ExitPartial {
			t.Errorf("%v: exit %d, want %d\n%s", args, code, cli.ExitPartial, all)
		}
		const wantMsg = `GitHub returned "not found" for o/r`
		if !strings.Contains(stderr.String(), wantMsg) { // el aviso humano va por stderr en los cuatro casos
			t.Errorf("%v: falta el mensaje nuevo en stderr:\n%s", args, stderr.String())
		}
		if slices.Contains(args, "--json") {
			var doc struct {
				Repos []struct {
					Errors []struct{ Code, Message string }
				}
				ChecksRun []struct{ Check, Status, Reason string } `json:"checks_run"`
			}
			if err := json.Unmarshal(stdout.Bytes(), &doc); err != nil || len(doc.Repos) != 1 || len(doc.Repos[0].Errors) != 1 {
				t.Fatalf("%v: JSON inesperado (%v):\n%s", args, err, stdout.String())
			}
			if e := doc.Repos[0].Errors[0]; e.Code != "gh_error" || !strings.HasPrefix(e.Message, wantMsg) {
				t.Errorf("%v: errors[0] = %+v", args, e)
			}
			if args[0] == "doctor" { // la consulta de scopes no tiene repo: texto neutro
				found := false
				for _, c := range doc.ChecksRun {
					if c.Check == "gh.auth.broad_scopes" {
						found = true
						if c.Status != "error" || strings.Contains(c.Reason, "this repository") || strings.Contains(c.Reason, "git remote") {
							t.Errorf("%v: scopes: %+v", args, c)
						}
					}
				}
				if !found {
					t.Errorf("%v: falta gh.auth.broad_scopes", args)
				}
			}
		}
		for _, bad := range []string{"SECRET", "u:", token, "TOKENTOKEN"} {
			if strings.Contains(all, bad) {
				t.Errorf("%v: la salida contiene %q:\n%s", args, bad, all)
			}
		}
	}
}
