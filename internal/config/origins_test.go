package config_test

import (
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"

	"github.com/AdrianMP-02/proy/internal/config"
)

func origin(t *testing.T, cfg *config.Config, key string) config.Origin {
	t.Helper()
	o, ok := cfg.Origins[key]
	if !ok {
		t.Fatalf("sin origen para %q (Origins=%v)", key, cfg.Origins)
	}
	return o
}

func TestOriginDefault(t *testing.T) {
	opts, _ := setup(t, "")
	cfg, err := config.Load(opts)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range config.SettingKeys() {
		if o := origin(t, cfg, k); o.Kind != config.OriginDefault || o.Detail != "" {
			t.Errorf("%s: origen %+v, quiero default", k, o)
		}
	}
	if cfg.PathSource != config.PathNone || cfg.Path != "" {
		t.Errorf("sin fichero: source %q path %q", cfg.PathSource, cfg.Path)
	}
}

func TestOriginFile(t *testing.T) {
	opts, dir := setup(t, "config_version = 1\noffline = false\n[scan]\nmax_depth = 3\n[doctor]\nfail_on = \"high\"\n")
	cfg, err := config.Load(opts)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "cfg", "proy", "config.toml")
	for _, k := range []string{"config_version", "offline", "scan.max_depth", "doctor.fail_on"} {
		if o := origin(t, cfg, k); o.Kind != config.OriginFile || o.Detail != path {
			t.Errorf("%s: %+v, quiero file %s (un valor igual al de por defecto también es file)", k, o, path)
		}
	}
	if o := origin(t, cfg, "scan.roots"); o.Kind != config.OriginDefault {
		t.Errorf("scan.roots: %+v", o)
	}
	if cfg.PathSource != config.PathDefault || cfg.Path != path {
		t.Errorf("source %q path %q", cfg.PathSource, cfg.Path)
	}
}

func TestOriginEnv(t *testing.T) {
	opts, dir := setup(t, "")
	opts.Getenv = env{"PROY_OFFLINE": "1", "PROY_TRUST_REPOS": "true", "PROY_FAIL_ON": "low", "PROY_ROOT": dir, "PROY_REPO": dir}.get
	cfg, err := config.Load(opts)
	if err != nil {
		t.Fatal(err)
	}
	for k, name := range map[string]string{
		"offline": "PROY_OFFLINE", "trust_repos": "PROY_TRUST_REPOS", "doctor.fail_on": "PROY_FAIL_ON",
		"scan.roots": "PROY_ROOT", "scan.repos": "PROY_REPO",
	} {
		if o := origin(t, cfg, k); o.Kind != config.OriginEnv || o.Detail != name {
			t.Errorf("%s: %+v, quiero env %s", k, o, name)
		}
	}
}

func TestOriginFlag(t *testing.T) {
	opts, dir := setup(t, "")
	yes, level := true, "medium"
	opts.Flags = config.Flags{Roots: []string{dir}, Repos: []string{dir}, Offline: &yes, TrustRepos: &yes, FailOn: &level}
	cfg, err := config.Load(opts)
	if err != nil {
		t.Fatal(err)
	}
	for k, name := range map[string]string{
		"offline": "--offline", "trust_repos": "--trust-repos", "doctor.fail_on": "--fail-on",
		"scan.roots": "--root", "scan.repos": "--repo",
	} {
		if o := origin(t, cfg, k); o.Kind != config.OriginFlag || o.Detail != name {
			t.Errorf("%s: %+v, quiero flag %s", k, o, name)
		}
	}
}

// Precedencia por pares en conflicto: flag > env > fichero > default.
func TestOriginPrecedence(t *testing.T) {
	file := "config_version = 1\noffline = true\n[scan]\nroots = [\"/srv/file\"]\n[doctor]\nfail_on = \"low\"\n"
	opts, _ := setup(t, file)
	cfg, err := config.Load(opts)
	if err != nil {
		t.Fatal(err)
	}
	if o := origin(t, cfg, "offline"); o.Kind != config.OriginFile || !cfg.Offline {
		t.Errorf("fichero solo: %+v", o)
	}

	// env frente a fichero.
	opts, _ = setup(t, file)
	opts.Getenv = env{"PROY_OFFLINE": "false", "PROY_FAIL_ON": "high", "PROY_ROOT": "/srv/env"}.get
	cfg, err = config.Load(opts)
	if err != nil {
		t.Fatal(err)
	}
	if o := origin(t, cfg, "offline"); o.Kind != config.OriginEnv || cfg.Offline {
		t.Errorf("env frente a fichero (offline): %+v offline=%v", o, cfg.Offline)
	}
	if o := origin(t, cfg, "doctor.fail_on"); o.Kind != config.OriginEnv || cfg.Doctor.FailOn != "high" {
		t.Errorf("env frente a fichero (fail_on): %+v", o)
	}
	if o := origin(t, cfg, "scan.roots"); o.Kind != config.OriginEnv || cfg.Scan.Roots[0] != "/srv/env" {
		t.Errorf("env frente a fichero (roots): %+v %v", o, cfg.Scan.Roots)
	}

	// flag frente a env (y fichero).
	opts, _ = setup(t, file)
	opts.Getenv = env{"PROY_OFFLINE": "false", "PROY_ROOT": "/srv/env"}.get
	yes := true
	opts.Flags = config.Flags{Offline: &yes, Roots: []string{"/srv/flag"}}
	cfg, err = config.Load(opts)
	if err != nil {
		t.Fatal(err)
	}
	if o := origin(t, cfg, "offline"); o.Kind != config.OriginFlag || !cfg.Offline {
		t.Errorf("flag frente a env (offline): %+v", o)
	}
	if o := origin(t, cfg, "scan.roots"); o.Kind != config.OriginFlag || cfg.Scan.Roots[0] != "/srv/flag" {
		t.Errorf("flag frente a env (roots): %+v", o)
	}
	// Lo que nadie toca sigue viniendo del fichero.
	if o := origin(t, cfg, "doctor.fail_on"); o.Kind != config.OriginFile {
		t.Errorf("fail_on: %+v", o)
	}
}

func TestPathSources(t *testing.T) {
	opts, dir := setup(t, "")
	p := filepath.Join(dir, "x.toml")
	if err := os.WriteFile(p, []byte("config_version = 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	o := opts
	o.Flags.ConfigPath = p
	cfg, err := config.Load(o)
	if err != nil || cfg.PathSource != config.PathFlag || cfg.Path != p {
		t.Fatalf("flag: %v %+v", err, cfg)
	}
	o = opts
	o.Getenv = env{"PROY_CONFIG": p}.get
	cfg, err = config.Load(o)
	if err != nil || cfg.PathSource != config.PathEnv || cfg.Path != p {
		t.Fatalf("env: %v %+v", err, cfg)
	}
	if o := origin(t, cfg, "config_version"); o.Kind != config.OriginFile || o.Detail != p {
		t.Errorf("config_version: %+v", o)
	}
}

// Los orígenes salen de las claves del fichero, pero el fichero inválido sigue
// dando el mismo error sin reproducir su contenido (condición A2 del CISO).
func TestInvalidFileDoesNotLeakContent(t *testing.T) {
	opts, _ := setup(t, "config_version = 1\ntoken = \"ghp_0123456789abcdefghijklmnopqrstuvwxyz\"\n")
	_, err := config.Load(opts)
	if err == nil {
		t.Fatal("clave desconocida debe fallar")
	}
	if got := err.Error(); containsAny(got, "ghp_", "0123456789") {
		t.Errorf("el error reproduce el valor: %q", got)
	}
	opts, _ = setup(t, "config_version = 1\n[scan]\nroots = \"ghp_0123456789abcdefghijklmnopqrstuvwxyz\"\n")
	if _, err = config.Load(opts); err == nil || containsAny(err.Error(), "ghp_", "0123456789") {
		t.Errorf("tipo inválido: %v", err)
	}
}

func containsAny(s string, subs ...string) bool {
	for _, x := range subs {
		for i := 0; i+len(x) <= len(s); i++ {
			if s[i:i+len(x)] == x {
				return true
			}
		}
	}
	return false
}

// SettingKeys cubre exactamente las claves de Config (más trust_repos, que solo
// viene de env, flag o default) salvo [[doctor.exclusions]], que va aparte.
func TestSettingKeysCoverConfig(t *testing.T) {
	var want []string
	var walk func(rt reflect.Type, prefix string)
	walk = func(rt reflect.Type, prefix string) {
		for i := 0; i < rt.NumField(); i++ {
			f := rt.Field(i)
			tag := f.Tag.Get("toml")
			if tag == "" || tag == "-" || tag == "exclusions" {
				continue
			}
			if f.Type.Kind() == reflect.Struct {
				walk(f.Type, prefix+tag+".")
				continue
			}
			want = append(want, prefix+tag)
		}
	}
	walk(reflect.TypeOf(config.Config{}), "")
	want = append(want, "trust_repos")
	sort.Strings(want)
	if got := config.SettingKeys(); !reflect.DeepEqual(got, want) {
		t.Errorf("SettingKeys = %v\nquiero      %v", got, want)
	}
}

func TestSettingsAreSortedNormalizedAndNeverNil(t *testing.T) {
	opts, dir := setup(t, "config_version = 1\n[scan]\nroots = [\"~/code\", \"rel\"]\n[deps]\nosv = \"off\"\n")
	cfg, err := config.Load(opts)
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(dir, "home")
	got := map[string]any{}
	var keys []string
	for _, s := range cfg.Settings() {
		keys = append(keys, s.Key)
		got[s.Key] = s.Value
	}
	if !sort.StringsAreSorted(keys) || !reflect.DeepEqual(keys, config.SettingKeys()) {
		t.Errorf("claves no ordenadas o distintas de SettingKeys: %v", keys)
	}
	if want := []string{filepath.Join(home, "code"), filepath.Join(dir, "cwd", "rel")}; !reflect.DeepEqual(got["scan.roots"], want) {
		t.Errorf("scan.roots = %v, quiero %v (valor normalizado)", got["scan.roots"], want)
	}
	if got["deps.osv"] != "off" || got["scan.max_depth"] != 3 || got["offline"] != false || got["trust_repos"] != false || got["config_version"] != 1 {
		t.Errorf("valores: %v", got)
	}
	for _, k := range []string{"scan.repos", "scan.ignore", "deps.trusted_repos", "deps.osv_allow_private"} {
		if v, ok := got[k].([]string); !ok || v == nil {
			t.Errorf("%s debe ser []string no nil: %#v", k, got[k])
		}
	}
	// Settings devuelve copias: modificarlas no toca la configuración.
	got["scan.exclude"].([]string)[0] = "tocado"
	if cfg.Scan.Exclude[0] == "tocado" {
		t.Error("Settings devuelve el slice interno")
	}
}
