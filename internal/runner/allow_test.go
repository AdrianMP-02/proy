package runner_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/AdrianMP-02/proy/internal/runner"
)

func req(tool runner.Tool, args ...string) runner.Request {
	return runner.Request{Tool: tool, Args: args}
}

func TestValidateAllowed(t *testing.T) {
	ok := []runner.Request{
		req(runner.Git, "version"),
		req(runner.Git, "status", "--porcelain=v2", "--branch", "--ignore-submodules=all"),
		req(runner.Git, "status", "-z", "--porcelain=v2", "--branch", "--ignore-submodules=all"),
		req(runner.Git, "for-each-ref", runner.RefFormatName, "refs/heads/", "refs/remotes/"),
		req(runner.Git, "rev-list", "--count", "--left-right", "--end-of-options", "refs/heads/a...refs/remotes/origin/a"),
		req(runner.Git, "rev-list", "--count", "--end-of-options", "HEAD..refs/heads/ñ"),
		req(runner.Git, "rev-parse", "--git-dir"),
		req(runner.Git, "rev-parse", "--show-toplevel"),
		req(runner.Git, "rev-parse", "--verify", "--abbrev-ref", "--end-of-options", "HEAD"),
		req(runner.Git, "merge-base", "--is-ancestor", "--end-of-options", "refs/heads/a", "refs/heads/main"),
		req(runner.Git, "log", "-1", runner.LogFormatSHA, "--end-of-options", "refs/heads/a"),
		req(runner.Git, "log", "-1", runner.LogFormatCommit),
		req(runner.Git, "for-each-ref", runner.RefFormatBranch, "refs/heads/"),
		req(runner.Git, "log", "-1", runner.LogFormatSHA),
		req(runner.Git, "stash", "list"),
		req(runner.Git, "config", "--get", "core.bare"),
		req(runner.Git, "config", "--show-scope", "--get-regexp", "-z", `^filter\..*\.(clean|smudge|process)$`),
		req(runner.Git, "remote", "get-url", "origin"),
		req(runner.GH, "pr", "list", "-R", "github.com/o/r", "--state", "open", "--json", "number,title,isDraft", "--limit", "100"),
		req(runner.GH, "pr", "list", "-R", "github.com/o/r", "--state", "merged", "--json", "number", "--limit", "5"),
		req(runner.GH, "repo", "view", "-R", "github.com/o/r", "--json", "visibility"),
		req(runner.GH, "api", "-i", "user"),
		req(runner.GH, "api", "--hostname", "ghe.example.com", "-i", "user"),
		req(runner.GH, "pr", "list", "-R", "github.com/o/r", "--state", "merged", "--json", "number,headRefOid,mergedAt", "--limit", "1000"),
		req(runner.NPM, "--version"),
		npmOutdated(),
		req(runner.UV, "--version"),
		req(runner.UV, uvArgs("/r/.venv/bin/python")...),
		req(runner.OSV, "--version"),
		osvReq(osvArgs("package-lock.json")),
		osvReq(osvArgs("package-lock.json", "uv.lock", "pnpm-lock.yaml", "yarn.lock", "gradle.lockfile", "pubspec.lock")),
		osvReq(append(osvArgs("uv.lock"), runner.OSVFlagOfflineVulns, runner.OSVFlagDownloadDBs)),
	}
	for _, r := range ok {
		if err := runner.Validate(r); err != nil {
			t.Errorf("debería permitirse %v: %v", r.Args, err)
		}
	}
}

func TestValidateDenied(t *testing.T) {
	bad := []runner.Request{
		{Tool: "curl", Args: []string{"x"}},
		req(runner.Git),
		req(runner.Git, "fetch"),
		req(runner.Git, "fetch", "--all"),
		req(runner.Git, "pull"),
		req(runner.Git, "push"),
		req(runner.Git, "checkout", "main"),
		req(runner.Git, "switch", "main"),
		req(runner.Git, "reset", "--hard"),
		req(runner.Git, "gc"),
		req(runner.Git, "branch", "-D", "x"),
		req(runner.Git, "-c", "core.pager=evil", "status"),
		req(runner.Git, "--exec-path=/x", "status"),
		req(runner.Git, "config", "--add", "a.b", "c"),
		req(runner.Git, "config", "a.b", "c"),
		req(runner.Git, "config", "--get", "--get-regexp", "x"),
		req(runner.Git, "config", "--unset", "a.b"),
		req(runner.Git, "config", "--get", "a b"),
		req(runner.Git, "config", "--get"),
		req(runner.Git, "config", "--get", "-x"),
		req(runner.Git, "status"),
		req(runner.Git, "status", "--porcelain=v2", "--branch"),
		req(runner.Git, "status", "--porcelain=v2", "--branch", "--ignore-submodules=all", "--untracked-files=all"),
		req(runner.Git, "status", "--porcelain=v2", "--branch", "--ignore-submodules=all", "x"),
		req(runner.Git, "version", "--build-options"),
		req(runner.Git, "stash", "drop"),
		req(runner.Git, "stash", "list", "-p"),
		req(runner.Git, "remote", "add", "x", "y"),
		req(runner.Git, "remote", "get-url", "-x"),
		req(runner.Git, "remote", "get-url", "a;b"),
		req(runner.Git, "for-each-ref", "refs/heads/"),
		req(runner.Git, "log", "-1", "--format=%G?"),
		req(runner.Git, "log", "-1", "--format=%H%GS"),
		req(runner.Git, "log", "-1", "--format=%H", "--format=%H"),
		req(runner.Git, "log", "-1", "--show-signature"),
		req(runner.Git, "for-each-ref", "--format=%(contents:signature)", "refs/heads/"),
		req(runner.Git, "for-each-ref", "--format=x", "refs/tags/"),
		req(runner.Git, "for-each-ref", "--format=x", "--sort=-x", "refs/heads/"),
		req(runner.Git, "rev-list", "--count", "refs/heads/a"),                           // sin --end-of-options
		req(runner.Git, "rev-list", "--count", "refs/heads/a", "--end-of-options"),       // posicional antes del marcador
		req(runner.Git, "rev-list", "--end-of-options", "refs/heads/a"),                  // sin --count
		req(runner.Git, "rev-list", "--count", "--end-of-options", "-x"),                 // empieza por -
		req(runner.Git, "rev-list", "--count", "--end-of-options", "refs/heads/$(id)"),   // metacarácter
		req(runner.Git, "rev-list", "--count", "--end-of-options", "main"),               // no es ref completa
		req(runner.Git, "rev-list", "--count", "--end-of-options", "a...b...c"),          // rango triple
		req(runner.Git, "rev-list", "--count", "--end-of-options", "refs/heads/a..b..c"), // idem
		req(runner.Git, "rev-list", "--count", "--end-of-options"),                       // sin refs
		req(runner.Git, "rev-parse", "--end-of-options", "refs/heads/a"),                 // sin --verify
		req(runner.Git, "rev-parse", "--short", "HEAD"),
		req(runner.Git, "merge-base", "--end-of-options", "refs/heads/a", "refs/heads/b"),
		req(runner.Git, "merge-base", "--is-ancestor", "--end-of-options", "refs/heads/a"),
		req(runner.Git, "log", runner.LogFormatSHA, "--end-of-options", "refs/heads/a"),
		req(runner.Git, "log", "-1", runner.LogFormatSHA, "--end-of-options", "refs/heads/a", "refs/heads/b"),
		req(runner.Git, "log", "-1", "-p", "--end-of-options", "refs/heads/a"),
		req(runner.GH),
		req(runner.GH, "pr"),
		req(runner.GH, "pr", "list"),
		req(runner.GH, "pr", "create"),
		req(runner.GH, "pr", "merge", "1"),
		req(runner.GH, "auth", "token"),
		req(runner.GH, "api", "user"),
		req(runner.GH, "api", "-i", "user", "-X", "DELETE"),
		req(runner.GH, "api", "-i", "user", "--method=POST"),
		req(runner.GH, "api", "-i", "repos/o/r", "-f", "a=b"),
		req(runner.GH, "api", "-i", "user", "--input", "x"),
		req(runner.GH, "api", "-i", "user", "-F", "a=b"),
		req(runner.GH, "api", "-i", "user", "--field", "a=b"),
		req(runner.GH, "api", "-i", "user", "--raw-field=a=b"),
		req(runner.GH, "api", "-iXPOST", "user"),
		req(runner.GH, "api", "--hostname", "-evil", "-i", "user"),
		req(runner.GH, "api", "--hostname", "a b", "-i", "user"),
		req(runner.GH, "api", "--hostname", "ghe.example.com", "-i", "user", "-X", "DELETE"),
		req(runner.GH, "api", "--hostname", "ghe.example.com", "-i", "repos/o/r"),
		req(runner.GH, "pr", "list", "-R", "github.com/o/r", "--state", "open", "--json", "number", "--limit", "5", "-X", "POST"),
		req(runner.GH, "pr", "list", "-R", "o/r", "--state", "open", "--json", "number", "--limit", "5"),
		req(runner.GH, "pr", "list", "-R", "github.com/o/r", "--state", "closed", "--json", "number", "--limit", "5"),
		req(runner.GH, "pr", "list", "-R", "github.com/o/r", "--state", "open", "--json", "body", "--limit", "5"),
		req(runner.GH, "pr", "list", "-R", "github.com/o/r", "--state", "open", "--json", "number", "--limit", "0"),
		req(runner.GH, "pr", "list", "-R", "github.com/o/r", "--state", "open", "--json", "number", "--limit", "x"),
		req(runner.GH, "pr", "list", "-R", "github.com/o/r", "--state", "open", "--json", "number"),
		req(runner.GH, "pr", "list", "-R", "github.com/o/r", "-R", "github.com/o/r", "--state", "open", "--json", "number", "--limit", "5"),
		req(runner.GH, "pr", "list", "-R", "github.com/o/r", "--state", "open", "--json", "number", "--limit", "5", "--web", "x"),
		req(runner.GH, "pr", "list", "-R", "github.com/o/..", "--state", "open", "--json", "number", "--limit", "5"),
		req(runner.GH, "pr", "list", "-R", "-evil.com/o/r", "--state", "open", "--json", "number", "--limit", "5"),
		req(runner.GH, "pr", "list", "-R", "github.com/o/r", "--state", "open", "--json", "number", "--limit"),
		req(runner.GH, "repo", "view", "-R", "github.com/o/r", "--json", "url"),
		req(runner.GH, "repo", "view", "-R", "github.com/o/r"),
		req(runner.GH, "repo", "delete", "-R", "github.com/o/r", "--json", "visibility"),
		req(runner.NPM, "install"),
		req(runner.NPM, "ci"),
		req(runner.NPM, "run", "build"),
		req(runner.NPM, "exec", "--", "evil"),
		req(runner.NPM, "x", "evil"),
		req(runner.NPM, "outdated"),
		npmOutdatedWith(func(r *runner.Request) { r.Args[2] = "--registry=https://evil/" }),
		npmOutdatedWith(func(r *runner.Request) { r.Args = r.Args[:3] }), // sin --registry
		npmOutdatedWith(func(r *runner.Request) { r.Args = append(r.Args, "foo") }),
		npmOutdatedWith(func(r *runner.Request) { r.Args = append(r.Args, "--userconfig=x") }),
		npmOutdatedWith(func(r *runner.Request) { r.Args = append(r.Args, "--globalconfig=/x") }),
		npmOutdatedWith(func(r *runner.Request) { r.Args = append(r.Args, "--script-shell=/x") }),
		npmOutdatedWith(func(r *runner.Request) { r.Args = append(r.Args, "--git=/x") }),
		npmOutdatedWith(func(r *runner.Request) { r.Args = append(r.Args, "--prefix=/x") }),
		npmOutdatedWith(func(r *runner.Request) { r.Args = append(r.Args, "--offline") }),
		npmOutdatedWith(func(r *runner.Request) { r.Args[3] = "--json" }), // repetido, falta --ignore-scripts
		npmOutdatedWith(func(r *runner.Request) { r.Dir = "/some/repo" }),
		npmOutdatedWith(func(r *runner.Request) { r.Stage = nil }),
		npmOutdatedWith(func(r *runner.Request) { delete(r.Stage, "package-lock.json") }),
		npmOutdatedWith(func(r *runner.Request) { r.Stage[".npmrc"] = []byte("git=/x") }),
		npmOutdatedWith(func(r *runner.Request) { r.Stage = map[string][]byte{"package.json": {}, ".npmrc": {}} }),
		{Tool: runner.NPM, Args: []string{"--version"}, Dir: "/some/repo"},
		{Tool: runner.UV, Args: uvArgs("/r/.venv/bin/python"), Stage: map[string][]byte{"x": nil}},
		req(runner.NPM),
		req(runner.UV, "pip", "install", "x"),
		req(runner.UV, "sync"),
		req(runner.UV, "run", "x"),
		req(runner.UV, "add", "x"),
		req(runner.UV, "--no-config", "pip", "sync", "r.txt"),
		req(runner.UV, "--no-config", "pip", "list", "--outdated", "--format", "json", "--index-url", "https://evil/simple", "--python", "/r/.venv/bin/python"),
		req(runner.UV, "--no-config", "pip", "list", "--outdated", "--format", "json", "--index-url", "https://pypi.org/simple", "--python", "rel/.venv/bin/python"),
		req(runner.UV, "--no-config", "pip", "list", "--outdated", "--format", "json", "--index-url", "https://pypi.org/simple", "--python", "/r/.venv"),
		req(runner.UV, "--no-config", "pip", "list", "--outdated", "--format", "json", "--index-url", "https://pypi.org/simple", "--python", "/usr/bin/python3"),
		req(runner.UV, "--no-config", "pip", "list", "--outdated", "--format", "json", "--index-url", "https://pypi.org/simple", "--python", "-x"),
		req(runner.UV, append(uvArgs("/r/.venv/bin/python"), "--extra-index-url", "https://evil")...),
		req(runner.UV, "pip", "list", "--outdated", "--format", "json", "--index-url", "https://pypi.org/simple", "--python", "/r/.venv/bin/python"), // sin --no-config
		req(runner.UV, "--no-config", "pip"),
		req(runner.OSV, "scan", "source", "-r", "/r"),
		req(runner.OSV, "scan", "-L", "/r/package-lock.json"),
		req(runner.OSV, "source", "-L", "/r/package-lock.json"),
		req(runner.OSV, "--format", "json", "--no-resolve", "--config", runner.OSVEmptyConfig, "-L", "/r/uv.lock"), // sin scan source
		req(runner.OSV, "scan", "source", "--format", "json", "--no-resolve", "--config", runner.OSVEmptyConfig),
		req(runner.OSV, "scan", "source", "--format", "json", "--no-resolve", "-L", "/r/uv.lock"),
		req(runner.OSV, "scan", "source", "--no-resolve", "--config", runner.OSVEmptyConfig, "-L", "/r/uv.lock"),
		req(runner.OSV, "scan", "source", "--format", "json", "--config", runner.OSVEmptyConfig, "-L", "/r/uv.lock"),
		req(runner.OSV, "scan", "source", "--format", "table", "--no-resolve", "--config", runner.OSVEmptyConfig, "-L", "/r/uv.lock"),
		req(runner.OSV, "scan", "source", "--format", "json", "--no-resolve", "--config", "/repo/osv-scanner.toml", "-L", "/r/uv.lock"),
		req(runner.OSV, "scan", "source", "--format", "json", "--no-resolve", "--config", "/tmp/e.toml", "-L", "/r/uv.lock"),
		osvReq(append(osvArgs("uv.lock"), "--config", runner.OSVEmptyConfig)),
		req(runner.OSV, "scan", "source", "--format", "json", "--no-resolve", "--config", runner.OSVEmptyConfig, "-L", "rel/uv.lock"),
		req(runner.OSV, "scan", "source", "--format", "json", "--no-resolve", "--config", runner.OSVEmptyConfig, "-L", "/r/../etc/uv.lock"),
		req(runner.OSV, "scan", "source", "--format", "json", "--no-resolve", "--config", runner.OSVEmptyConfig, "-L"),
		osvReq(osvArgs("Cargo.lock")),
		osvReq(osvArgs("go.mod")),
		osvReq(osvArgs("pom.xml")),
		osvReq(osvArgs("package.json")),
		osvReq(osvArgs("../etc/passwd")),
		osvReq(osvArgs("uv.lock", "uv.lock")),
		osvReq(append(osvArgs("uv.lock"), "--lockfile", "/r/yarn.lock")),
		osvReq(append(osvArgs("uv.lock"), "--experimental-all-packages")),
		osvReq(append(osvArgs("uv.lock"), "--x-plugins", "x")),
		osvReq(append(osvArgs("uv.lock"), "--x-exclude", "x")),
		osvReq(append(osvArgs("uv.lock"), "--insecure")),
		osvReq(append(osvArgs("uv.lock"), "--data-source", "native")),
		osvReq(append(osvArgs("uv.lock"), "--maven-registry", "http://evil")),
		osvReq(append(osvArgs("uv.lock"), "-r")),
		osvReq(append(osvArgs("uv.lock"), "--call-analysis", "go")),
		osvReq(append(osvArgs("uv.lock"), "--offline")),
		osvReq(append(osvArgs("uv.lock"), runner.OSVFlagOfflineVulns)),
		osvReq(append(osvArgs("uv.lock"), runner.OSVFlagDownloadDBs)),
		osvReq(append(osvArgs("uv.lock"), "/r")),
		osvReq(osvArgs("a\nlock")),
		osvReq(append(osvArgs("uv.lock")[:7], "-L", "/r/uv.lock")), // ruta del repo, no copia
		{Tool: runner.OSV, Args: osvArgs("uv.lock"), Stage: map[string][]byte{"uv.lock": {}, "yarn.lock": {}}},
		{Tool: runner.OSV, Args: osvArgs("uv.lock")},
		{Tool: runner.OSV, Args: []string{"--version"}, Stage: map[string][]byte{"uv.lock": {}}},
		req(runner.Git, "version\x00"),
	}
	for _, r := range bad {
		err := runner.Validate(r)
		if err == nil {
			t.Errorf("debería rechazarse: %s %q", r.Tool, r.Args)
			continue
		}
		if !errors.Is(err, runner.ErrNotAllowed) {
			t.Errorf("error sin ErrNotAllowed para %q: %v", r.Args, err)
		}
	}
}

func TestValidateErrorsAreInformative(t *testing.T) {
	err := runner.Validate(req(runner.Git, "fetch"))
	if err == nil || !strings.Contains(err.Error(), "fetch") {
		t.Fatalf("error poco informativo: %v", err)
	}
}

// npmOutdated es la única invocación de npm permitida.
func npmOutdated() runner.Request {
	return runner.Request{
		Tool: runner.NPM,
		Args: []string{"outdated", "--json", "--ignore-scripts", runner.NPMRegistry},
		Stage: map[string][]byte{
			runner.NPMStagePackage: []byte("{}"),
			runner.NPMStageLock:    []byte("{}"),
		},
	}
}

func npmOutdatedWith(mod func(*runner.Request)) runner.Request {
	r := npmOutdated()
	mod(&r)
	return r
}

func uvArgs(python string) []string {
	return []string{"--no-config", "pip", "list", "--outdated", "--format", "json", "--index-url", "https://pypi.org/simple", "--python", python}
}

func osvArgs(lockfiles ...string) []string {
	a := []string{"scan", "source", "--format", "json", "--no-resolve", "--config", runner.OSVEmptyConfig}
	for _, l := range lockfiles {
		a = append(a, "-L", runner.OSVStageDir+"/"+l)
	}
	return a
}

// osvReq arma una petición con una copia por cada -L que lleve el marcador.
func osvReq(args []string) runner.Request {
	r := runner.Request{Tool: runner.OSV, Args: args, Stage: map[string][]byte{}}
	for i, a := range args {
		if a == "-L" && i+1 < len(args) {
			if name, ok := strings.CutPrefix(args[i+1], runner.OSVStageDir+"/"); ok {
				r.Stage[name] = []byte("{}")
			}
		}
	}
	return r
}

// El tope de las copias de lockfiles de osv es por fichero Y en total.
func TestValidateOSVTotalStageCap(t *testing.T) {
	big := func(n int) []byte { return make([]byte, n) }
	mk := func(a, b int) runner.Request {
		r := osvReq(osvArgs("uv.lock", "yarn.lock"))
		r.Stage["uv.lock"], r.Stage["yarn.lock"] = big(a), big(b)
		return r
	}
	if err := runner.Validate(mk(runner.MaxOSVStageTotal/2, runner.MaxOSVStageTotal/2)); err != nil {
		t.Errorf("justo en el tope total debería admitirse: %v", err)
	}
	err := runner.Validate(mk(runner.MaxOSVStageTotal/2, runner.MaxOSVStageTotal/2+1))
	if err == nil || !errors.Is(err, runner.ErrNotAllowed) || !strings.Contains(err.Error(), "in total") {
		t.Errorf("la suma por encima del tope total debería rechazarse: %v", err)
	}
	if err := runner.Validate(mk(runner.MaxOSVStageFile+1, 0)); err == nil {
		t.Error("un fichero por encima del tope por fichero debería rechazarse")
	}
}
