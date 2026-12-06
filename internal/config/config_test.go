package config_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AdrianMP-02/proy/internal/config"
)

type env map[string]string

func (e env) get(k string) string { return e[k] }

func setup(t *testing.T, toml string) (config.Options, string) {
	t.Helper()
	dir := t.TempDir()
	home := filepath.Join(dir, "home")
	cwd := filepath.Join(dir, "cwd")
	for _, d := range []string{home, cwd, filepath.Join(dir, "cfg", "proy")} {
		if err := os.MkdirAll(d, 0o755); err != nil { //nolint:gosec // test
			t.Fatal(err)
		}
	}
	if toml != "" {
		if err := os.WriteFile(filepath.Join(dir, "cfg", "proy", "config.toml"), []byte(toml), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return config.Options{
		Getenv:        env{}.get,
		UserConfigDir: func() (string, error) { return filepath.Join(dir, "cfg"), nil },
		Cwd:           func() (string, error) { return cwd, nil },
		Home:          func() (string, error) { return home, nil },
	}, dir
}

func TestDefaultsWithoutConfigUseCwd(t *testing.T) {
	opts, dir := setup(t, "")
	cfg, err := config.Load(opts)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.DefaultRoot || len(cfg.Scan.Roots) != 1 || cfg.Scan.Roots[0] != filepath.Join(dir, "cwd") || cfg.Scan.MaxDepth != 3 {
		t.Errorf("%+v", cfg.Scan)
	}
	if !cfg.GitHub.Enabled || cfg.GitHub.Host != "github.com" || cfg.Deps.OSV != "auto" || cfg.Doctor.FailOn != "none" ||
		cfg.Doctor.TimeoutSeconds != 60 || len(cfg.Doctor.Checks) != 5 || cfg.Path != "" {
		t.Errorf("defaults: %+v", cfg)
	}
}

const full = `
config_version = 1
[scan]
roots = ["~/Proyectos", "rel/dir"]
max_depth = 2
exclude = ["**/node_modules"]
repos = ["~/dotfiles"]
ignore = ["~/Proyectos/archivados/**"]
[github]
enabled = false
host = "ghe.example.com"
[deps]
trusted_repos = ["~/Proyectos/api"]
osv = "offline"
osv_allow_private = ["~/Proyectos/priv/*"]
[doctor]
checks = ["git.branch.orphan"]
fail_on = "medium"
timeout_seconds = 30
`

func TestLoadFullFile(t *testing.T) {
	opts, dir := setup(t, full)
	cfg, err := config.Load(opts)
	if err != nil {
		t.Fatal(err)
	}
	home, cwd := filepath.Join(dir, "home"), filepath.Join(dir, "cwd")
	if cfg.DefaultRoot || cfg.Scan.Roots[0] != filepath.Join(home, "Proyectos") || cfg.Scan.Roots[1] != filepath.Join(cwd, "rel", "dir") {
		t.Errorf("roots: %v", cfg.Scan.Roots)
	}
	if cfg.Scan.MaxDepth != 2 || cfg.Scan.Repos[0] != filepath.Join(home, "dotfiles") || cfg.GitHub.Enabled || cfg.GitHub.Host != "ghe.example.com" {
		t.Errorf("%+v", cfg)
	}
	if cfg.Deps.OSV != "offline" || cfg.Doctor.FailOn != "medium" || cfg.Doctor.TimeoutSeconds != 30 || len(cfg.Doctor.Checks) != 1 {
		t.Errorf("%+v", cfg)
	}
	if cfg.Path == "" || cfg.Scan.Exclude[0] != "**/node_modules" {
		t.Errorf("%+v", cfg)
	}
	if !cfg.IsTrusted(filepath.Join(home, "Proyectos", "api")) || cfg.IsTrusted(filepath.Join(home, "Proyectos", "otro")) {
		t.Error("IsTrusted")
	}
	if !cfg.OSVAllowedPrivate(filepath.Join(home, "Proyectos", "priv", "x")) || cfg.OSVAllowedPrivate(filepath.Join(home, "Proyectos", "pub")) {
		t.Error("OSVAllowedPrivate")
	}
}

func TestDepsSectionAcceptedEvenIfUnused(t *testing.T) {
	opts, _ := setup(t, "[deps]\ntrusted_repos = []\nosv = \"auto\"\nosv_allow_private = []\n")
	if _, err := config.Load(opts); err != nil {
		t.Fatal(err)
	}
}

func TestUnknownKeyIsRejected(t *testing.T) {
	for _, c := range []struct{ toml, want string }{
		{"bogus = 1\n", `unknown key "bogus"`},
		{"[scan]\nrootz = []\n", `scan.rootz`},
		{"[nope]\nx = 1\n", `nope`},
		{"token = \"ghp_SUPERSECRET\"\n", "credentials"},
		{"[github]\ntoken = \"SUPERSECRET\"\n", "credentials"},
		{"[deps]\napi_key = \"SUPERSECRET\"\n", "credentials"},
	} {
		opts, _ := setup(t, c.toml)
		_, err := config.Load(opts)
		if !errors.Is(err, config.ErrInvalid) || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%q: %v", c.toml, err)
			continue
		}
		if strings.Contains(err.Error(), "SUPERSECRET") {
			t.Errorf("el error filtra el valor: %v", err)
		}
	}
}

func TestInvalidValues(t *testing.T) {
	for _, toml := range []string{
		"config_version = 2\n",
		"config_version = 0\n",
		"[scan]\nmax_depth = -1\n",
		"[scan]\nmax_depth = 99\n",
		"[scan]\nfollow_symlinks = true\n",
		"[scan]\nroots = [\"\"]\n",
		"[scan]\nexclude = [\"[\"]\n",
		"[github]\nhost = \"evil.com/x\"\n",
		"[github]\nhost = \"\"\n",
		"[deps]\nosv = \"maybe\"\n",
		"[deps]\ntrusted_repos = [\"[\"]\n",
		"[doctor]\nfail_on = \"extreme\"\n",
		"[doctor]\ntimeout_seconds = 0\n",
		"[doctor]\nchecks = [\"git.bogus\"]\n",
		"[scan\n",
		"max_depth = \"x\"\n",
	} {
		opts, _ := setup(t, toml)
		if _, err := config.Load(opts); !errors.Is(err, config.ErrInvalid) {
			t.Errorf("%q debería ser inválido: %v", toml, err)
		}
	}
}

func TestSyntaxErrorDoesNotLeakContent(t *testing.T) {
	opts, _ := setup(t, "x = \"ghp_SUPERSECRET\n")
	_, err := config.Load(opts)
	if err == nil || strings.Contains(err.Error(), "SUPERSECRET") {
		t.Fatalf("%v", err)
	}
}

func TestPrecedenceFlagsEnvFileDefaults(t *testing.T) {
	opts, dir := setup(t, "[scan]\nroots = [\"/from/file\"]\nmax_depth = 5\n[doctor]\nfail_on = \"low\"\n")
	// fichero > defaults
	cfg, err := config.Load(opts)
	if err != nil || cfg.Scan.Roots[0] != "/from/file" || cfg.Scan.MaxDepth != 5 || cfg.Doctor.FailOn != "low" {
		t.Fatalf("%v %+v", err, cfg)
	}
	// env > fichero
	opts.Getenv = env{
		"PROY_ROOT": "/env/a" + string(os.PathListSeparator) + "/env/b", "PROY_REPO": "/env/r",
		"PROY_FAIL_ON": "high", "PROY_OFFLINE": "true", "PROY_TRUST_REPOS": "1",
	}.get
	cfg, err = config.Load(opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Scan.Roots) != 2 || cfg.Scan.Roots[0] != "/env/a" || cfg.Scan.Repos[0] != "/env/r" ||
		cfg.Doctor.FailOn != "high" || !cfg.Offline || !cfg.TrustRepos || cfg.Scan.MaxDepth != 5 {
		t.Errorf("env: %+v", cfg)
	}
	// flags > env (sustituyen, no suman)
	no, high := false, "critical"
	opts.Flags = config.Flags{Roots: []string{"flagroot"}, Repos: []string{}, Offline: &no, TrustRepos: &no, FailOn: &high}
	cfg, err = config.Load(opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Scan.Roots) != 1 || cfg.Scan.Roots[0] != filepath.Join(dir, "cwd", "flagroot") || len(cfg.Scan.Repos) != 0 ||
		cfg.Doctor.FailOn != "critical" || cfg.Offline || cfg.TrustRepos {
		t.Errorf("flags: %+v", cfg)
	}
}

func TestMultipleRootsFlagKeepsAll(t *testing.T) {
	opts, _ := setup(t, "")
	opts.Flags.Roots = []string{"/a", "/b", "/a/../c"}
	cfg, err := config.Load(opts)
	if err != nil || len(cfg.Scan.Roots) != 3 || cfg.Scan.Roots[2] != "/c" || cfg.DefaultRoot {
		t.Fatalf("%v %v", err, cfg)
	}
}

func TestInvalidEnv(t *testing.T) {
	opts, _ := setup(t, "")
	opts.Getenv = env{"PROY_OFFLINE": "quizás"}.get
	if _, err := config.Load(opts); !errors.Is(err, config.ErrInvalid) {
		t.Fatal(err)
	}
	opts.Getenv = env{"PROY_FAIL_ON": "extreme"}.get
	if _, err := config.Load(opts); !errors.Is(err, config.ErrInvalid) {
		t.Fatal(err)
	}
}

func TestExplicitConfigPath(t *testing.T) {
	opts, dir := setup(t, "")
	custom := filepath.Join(dir, "custom.toml")
	if err := os.WriteFile(custom, []byte("[scan]\nmax_depth = 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	opts.Flags.ConfigPath = custom
	cfg, err := config.Load(opts)
	if err != nil || cfg.Scan.MaxDepth != 1 || cfg.Path != custom {
		t.Fatalf("%v %+v", err, cfg)
	}
	// vía PROY_CONFIG con ~
	opts.Flags.ConfigPath = ""
	if err := os.WriteFile(filepath.Join(dir, "home", "c.toml"), []byte("[scan]\nmax_depth = 4\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	opts.Getenv = env{"PROY_CONFIG": "~/c.toml"}.get
	cfg, err = config.Load(opts)
	if err != nil || cfg.Scan.MaxDepth != 4 {
		t.Fatalf("%v", err)
	}
	// explícito inexistente: error (y no revela la ruta del sistema de ficheros)
	opts.Flags.ConfigPath = filepath.Join(dir, "missing.toml")
	if _, err := config.Load(opts); !errors.Is(err, config.ErrInvalid) {
		t.Fatalf("esperaba error: %v", err)
	}
	// directorio en lugar de fichero
	opts.Flags.ConfigPath = dir
	if _, err := config.Load(opts); !errors.Is(err, config.ErrInvalid) {
		t.Fatalf("esperaba error: %v", err)
	}
}

func TestOversizedConfig(t *testing.T) {
	opts, _ := setup(t, "# "+strings.Repeat("x", 2<<20)+"\n")
	if _, err := config.Load(opts); !errors.Is(err, config.ErrInvalid) {
		t.Fatalf("esperaba error: %v", err)
	}
}

func TestCwdAndHomeFailures(t *testing.T) {
	opts, _ := setup(t, "")
	opts.Cwd = func() (string, error) { return "", errors.New("x") }
	if _, err := config.Load(opts); !errors.Is(err, config.ErrInvalid) {
		t.Fatal(err)
	}
	opts, _ = setup(t, "")
	opts.Home = func() (string, error) { return "", errors.New("x") }
	opts.UserConfigDir = func() (string, error) { return "", errors.New("x") }
	if _, err := config.Load(opts); err != nil {
		t.Fatalf("sin home ni config dir debe usar defaults: %v", err)
	}
}

func TestDefaultsAreIndependent(t *testing.T) {
	a := config.Defaults()
	a.Doctor.Checks[0] = "mutado"
	if config.KnownChecks[0] == "mutado" || config.Defaults().Doctor.Checks[0] == "mutado" {
		t.Error("Defaults comparte memoria")
	}
}

// MEDIO-1: los globs absolutos se canonicalizan, así que casan contra rutas
// canónicas aunque la configuración los escriba a través de un symlink.
func TestGlobsThroughSymlinkMatchCanonicalPaths(t *testing.T) {
	opts, dir := setup(t, "")
	real, err := filepath.EvalSymlinks(filepath.Join(dir, "home"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(real, "Proyectos", "api"), 0o755); err != nil { //nolint:gosec // test
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	toml := "[deps]\ntrusted_repos = [\"" + link + "/Proyectos/api\"]\nosv_allow_private = [\"" + link + "/Proyectos/priv/*\"]\n" +
		"[scan]\nignore = [\"" + link + "/Proyectos/arch/**\"]\nexclude = [\"" + link + "/Proyectos/skip\"]\n"
	cfgFile := filepath.Join(dir, "sym.toml")
	if err := os.WriteFile(cfgFile, []byte(toml), 0o600); err != nil {
		t.Fatal(err)
	}
	opts.Flags.ConfigPath = cfgFile
	cfg, err := config.Load(opts)
	if err != nil {
		t.Fatal(err)
	}
	canon := filepath.Join(real, "Proyectos")
	if !cfg.IsTrusted(filepath.Join(canon, "api")) {
		t.Errorf("trusted_repos no casa con la ruta canónica: %v", cfg.Deps.TrustedRepos)
	}
	if !cfg.OSVAllowedPrivate(filepath.Join(canon, "priv", "x")) {
		t.Errorf("osv_allow_private no casa: %v", cfg.Deps.OSVAllowPrivate)
	}
	if !config.MatchAny(cfg.Scan.Ignore, filepath.Join(canon, "arch", "old")) || cfg.Scan.Exclude[0] != filepath.Join(canon, "skip") {
		t.Errorf("ignore/exclude: %v %v", cfg.Scan.Ignore, cfg.Scan.Exclude)
	}
}

// IsTrusted y OSVAllowedPrivate canonicalizan también la ruta del repo: sirve
// igual con un repo dado por un symlink que con el glob escrito por la real.
func TestIsTrustedCanonicalizesRepoPath(t *testing.T) {
	opts, dir := setup(t, "")
	real, err := filepath.EvalSymlinks(filepath.Join(dir, "home"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(real, "api"), 0o755); err != nil { //nolint:gosec // test
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	cfgFile := filepath.Join(dir, "c.toml")
	toml := "[deps]\ntrusted_repos = [\"" + real + "/api\"]\nosv_allow_private = [\"" + real + "/p*\"]\n"
	if err := os.WriteFile(cfgFile, []byte(toml), 0o600); err != nil {
		t.Fatal(err)
	}
	opts.Flags.ConfigPath = cfgFile
	cfg, err := config.Load(opts)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.IsTrusted(filepath.Join(link, "api")) || !cfg.IsTrusted(filepath.Join(real, "api")) || cfg.IsTrusted(filepath.Join(link, "otro")) {
		t.Error("IsTrusted con repo vía symlink")
	}
	if !cfg.OSVAllowedPrivate(filepath.Join(link, "priv")) || cfg.OSVAllowedPrivate(filepath.Join(link, "x")) {
		t.Error("OSVAllowedPrivate con repo vía symlink")
	}
}

// ADR-0002: en todos los unix, $XDG_CONFIG_HOME y si no ~/.config.
func TestDefaultConfigDirIsXDGOrDotConfig(t *testing.T) {
	opts, dir := setup(t, "")
	opts.UserConfigDir = nil
	home := filepath.Join(dir, "home")
	write := func(base string) {
		if err := os.MkdirAll(filepath.Join(base, "proy"), 0o755); err != nil { //nolint:gosec // test
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(base, "proy", "config.toml"), []byte("[scan]\nmax_depth = 7\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(home, ".config"))
	cfg, err := config.Load(opts)
	if err != nil || cfg.Scan.MaxDepth != 7 {
		t.Fatalf("~/.config no se cargó: %v", err)
	}
	// Con XDG definido manda XDG (aquí sin fichero: defaults).
	opts.Getenv = env{"XDG_CONFIG_HOME": filepath.Join(dir, "xdg")}.get
	cfg, err = config.Load(opts)
	if err != nil || cfg.Scan.MaxDepth != 3 {
		t.Fatalf("XDG debe tener prioridad: %v", err)
	}
	write(filepath.Join(dir, "xdg"))
	cfg, err = config.Load(opts)
	if err != nil || cfg.Scan.MaxDepth != 7 || cfg.Path != filepath.Join(dir, "xdg", "proy", "config.toml") {
		t.Fatalf("XDG no se cargó: %v %+v", err, cfg)
	}
}

// `offline = true` del fichero: PROY_OFFLINE y --offline lo sustituyen.
func TestOfflineFromFileAndPrecedence(t *testing.T) {
	opts, _ := setup(t, "config_version = 1\noffline = true\n[scan]\nroots = [\"/r\"]\n")
	cfg, err := config.Load(opts)
	if err != nil || !cfg.Offline {
		t.Fatalf("fichero: %v %+v", err, cfg)
	}
	opts.Getenv = env{"PROY_OFFLINE": "false"}.get
	if cfg, err = config.Load(opts); err != nil || cfg.Offline {
		t.Fatalf("env debe ganar al fichero: %v %+v", err, cfg)
	}
	yes := true
	opts.Flags.Offline = &yes
	if cfg, err = config.Load(opts); err != nil || !cfg.Offline {
		t.Fatalf("el flag gana al env: %v %+v", err, cfg)
	}
	opts2, _ := setup(t, "")
	if cfg, err = config.Load(opts2); err != nil || cfg.Offline {
		t.Fatalf("por defecto no es offline: %v %+v", err, cfg)
	}
	opts3, _ := setup(t, "offline = \"si\"\n")
	if _, err = config.Load(opts3); err == nil {
		t.Fatal("offline no booleano debe ser error de configuración")
	}
}

func TestLongLivedBranches(t *testing.T) {
	opts, _ := setup(t, "")
	cfg, err := config.Load(opts)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"main", "master", "develop", "dev", "staging", "release/*", "hotfix/*"}
	if strings.Join(cfg.GitHub.LongLivedBranches, ",") != strings.Join(want, ",") {
		t.Errorf("por defecto: %v", cfg.GitHub.LongLivedBranches)
	}
	opts, _ = setup(t, "[github]\nlong_lived_branches = [\"trunk\", \"rel-*\"]\n")
	if cfg, err = config.Load(opts); err != nil || len(cfg.GitHub.LongLivedBranches) != 2 || cfg.GitHub.LongLivedBranches[0] != "trunk" {
		t.Fatalf("%v %+v", err, cfg.GitHub)
	}
	for _, bad := range []string{`[""]`, `["[bad"]`, `["a\u0007b"]`, `["` + strings.Repeat("x", 300) + `"]`} {
		opts, _ = setup(t, "[github]\nlong_lived_branches = "+bad+"\n")
		if _, err := config.Load(opts); err == nil || !errors.Is(err, config.ErrInvalid) {
			t.Errorf("%q debe ser inválido: %v", bad, err)
		}
	}
	opts, _ = setup(t, "[github]\nlong_lived = [\"x\"]\n")
	if _, err := config.Load(opts); err == nil {
		t.Error("clave desconocida debe dar error")
	}
}
