package cli_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AdrianMP-02/proy/internal/cli"
	"github.com/AdrianMP-02/proy/internal/report"
	"github.com/AdrianMP-02/proy/internal/schematest"
)

type shownSetting struct {
	Key          string  `json:"key"`
	Value        any     `json:"value"`
	Origin       string  `json:"origin"`
	OriginDetail *string `json:"origin_detail"`
}

type shownConfig struct {
	Kind       string `json:"kind"`
	ConfigFile struct {
		Path   *string `json:"path"`
		Source string  `json:"source"`
	} `json:"config_file"`
	Settings   []shownSetting `json:"settings"`
	Exclusions []struct {
		Rule    int     `json:"rule"`
		Check   string  `json:"check"`
		Repo    *string `json:"repo"`
		Subject *string `json:"subject"`
		Until   *string `json:"until"`
		Reason  string  `json:"reason"`
		Expired bool    `json:"expired"`
	} `json:"exclusions"`
}

func (c shownConfig) get(t *testing.T, key string) shownSetting {
	t.Helper()
	for _, s := range c.Settings {
		if s.Key == key {
			return s
		}
	}
	t.Fatalf("falta la clave %q", key)
	return shownSetting{}
}

// showJSON ejecuta `config show --json` con el harness estricto (sin procesos).
func showJSON(t *testing.T, h *harness, args ...string) shownConfig {
	t.Helper()
	if code := h.run(append([]string{"config", "show", "--json"}, args...)...); code != cli.ExitOK {
		t.Fatalf("exit %d: %s", code, h.stderr)
	}
	if err := schematest.Validate(report.KindConfig, h.stdout.Bytes()); err != nil {
		t.Fatalf("no valida contra config.schema.json: %v\n%s", err, h.stdout)
	}
	var doc shownConfig
	if err := json.Unmarshal(h.stdout.Bytes(), &doc); err != nil {
		t.Fatalf("stdout no es solo JSON: %v", err)
	}
	if doc.Kind != "config" {
		t.Errorf("kind = %q", doc.Kind)
	}
	return doc
}

func TestConfigShowOriginDefault(t *testing.T) {
	h, fake := strictHarness(t)
	doc := showJSON(t, h)
	if doc.ConfigFile.Source != "none" || doc.ConfigFile.Path != nil {
		t.Errorf("config_file = %+v", doc.ConfigFile)
	}
	for _, s := range doc.Settings {
		if s.Origin != "default" || s.OriginDetail != nil {
			t.Errorf("%s: origen %q detalle %v, quiero default", s.Key, s.Origin, s.OriginDetail)
		}
	}
	if s := doc.get(t, "scan.max_depth"); s.Value != float64(3) {
		t.Errorf("scan.max_depth = %v", s.Value)
	}
	if s := doc.get(t, "scan.roots"); len(s.Value.([]any)) != 1 || s.Value.([]any)[0] != h.cwd {
		t.Errorf("sin configuración se escanea el cwd: %v", s.Value)
	}
	if h.stderr.Len() != 0 {
		t.Errorf("stderr: %q", h.stderr)
	}
	if len(fake.Calls()) != 0 {
		t.Errorf("procesos: %v", fake.Calls())
	}
	var keys []string
	for _, s := range doc.Settings {
		keys = append(keys, s.Key)
	}
	for i := 1; i < len(keys); i++ {
		if keys[i-1] >= keys[i] {
			t.Errorf("settings no ordenados por clave: %v", keys)
			break
		}
	}
}

func TestConfigShowOriginFile(t *testing.T) {
	h, _ := strictHarness(t)
	h.writeConfig(t, "config_version = 1\n[doctor]\nfail_on = \"high\"\n[scan]\nmax_depth = 3\n")
	doc := showJSON(t, h)
	path := filepath.Join(filepath.Dir(h.cwd), "cfg", "proy", "config.toml")
	if doc.ConfigFile.Source != "default_path" || doc.ConfigFile.Path == nil || *doc.ConfigFile.Path != path {
		t.Errorf("config_file = %+v", doc.ConfigFile)
	}
	if s := doc.get(t, "doctor.fail_on"); s.Origin != "file" || s.Value != "high" || s.OriginDetail == nil || *s.OriginDetail != path {
		t.Errorf("doctor.fail_on = %+v", s)
	}
	// Presente en el fichero aunque coincida con el valor por defecto.
	if s := doc.get(t, "scan.max_depth"); s.Origin != "file" {
		t.Errorf("scan.max_depth = %+v", s)
	}
	if s := doc.get(t, "offline"); s.Origin != "default" {
		t.Errorf("offline = %+v", s)
	}
}

func TestConfigShowOriginEnv(t *testing.T) {
	h, _ := strictHarness(t)
	h.env["PROY_OFFLINE"], h.env["PROY_FAIL_ON"], h.env["PROY_TRUST_REPOS"] = "1", "low", "true"
	h.env["PROY_ROOT"] = h.cwd
	doc := showJSON(t, h)
	for key, name := range map[string]string{"offline": "PROY_OFFLINE", "doctor.fail_on": "PROY_FAIL_ON", "trust_repos": "PROY_TRUST_REPOS", "scan.roots": "PROY_ROOT"} {
		if s := doc.get(t, key); s.Origin != "env" || s.OriginDetail == nil || *s.OriginDetail != name {
			t.Errorf("%s = %+v", key, s)
		}
	}
	if doc.get(t, "offline").Value != true {
		t.Error("offline debe ser true")
	}
}

func TestConfigShowOriginFlag(t *testing.T) {
	h, _ := strictHarness(t)
	doc := showJSON(t, h, "--offline", "--trust-repos", "--root", h.cwd, "--repo", h.cwd)
	for key, name := range map[string]string{"offline": "--offline", "trust_repos": "--trust-repos", "scan.roots": "--root", "scan.repos": "--repo"} {
		if s := doc.get(t, key); s.Origin != "flag" || s.OriginDetail == nil || *s.OriginDetail != name {
			t.Errorf("%s = %+v", key, s)
		}
	}
}

func TestConfigShowPrecedence(t *testing.T) {
	// env frente a fichero.
	h, _ := strictHarness(t)
	h.writeConfig(t, "config_version = 1\noffline = false\n")
	h.env["PROY_OFFLINE"] = "1"
	doc := showJSON(t, h)
	if s := doc.get(t, "offline"); s.Origin != "env" || s.Value != true {
		t.Errorf("env frente a fichero: %+v", s)
	}
	// flag frente a env (y fichero).
	h, _ = strictHarness(t)
	h.writeConfig(t, "config_version = 1\noffline = true\n")
	h.env["PROY_OFFLINE"] = "1"
	doc = showJSON(t, h, "--offline=false")
	if s := doc.get(t, "offline"); s.Origin != "flag" || s.Value != false {
		t.Errorf("flag frente a env: %+v", s)
	}
}

// --fail-on no existe en config show, y doctor.fail_on nunca tiene origen flag.
func TestConfigShowFailOnNeverFlag(t *testing.T) {
	h, _ := strictHarness(t)
	if code := h.run("config", "show", "--fail-on", "high"); code != cli.ExitUsage {
		t.Fatalf("exit %d", code)
	}
	if h.stdout.Len() != 0 {
		t.Errorf("stdout: %q", h.stdout)
	}
	h, _ = strictHarness(t)
	h.env["PROY_SHOW_EXCLUDED"], h.env["PROY_NO_EXCLUSIONS"], h.env["PROY_NO_COMPACT"] = "1", "1", "1"
	if code := h.run("config", "show", "--json"); code != cli.ExitOK {
		t.Fatal(code)
	}
	for _, bad := range []string{"SHOW_EXCLUDED", "NO_EXCLUSIONS", "NO_COMPACT", "show_excluded", "no_compact"} {
		if strings.Contains(h.stdout.String(), bad) {
			t.Errorf("config show no debe listar %s", bad)
		}
	}
	if code := h.run("config", "show", "foo"); code != cli.ExitUsage {
		t.Errorf("argumento posicional: exit %d", code)
	}
}

func TestConfigShowHumanOutput(t *testing.T) {
	h, _ := strictHarness(t)
	h.env["PROY_OFFLINE"] = "1"
	if code := h.run("config", "show", "--root", filepath.Join(h.home, "code")); code != cli.ExitOK {
		t.Fatalf("exit %d: %s", code, h.stderr)
	}
	out := h.stdout.String()
	if !strings.HasPrefix(out, "config file: none\n") {
		t.Errorf("primera línea: %q", out)
	}
	for _, want := range []string{
		`offline`, `= true`, `(env PROY_OFFLINE)`,
		`scan.roots`, `= ["~/code"]`, `(flag --root)`,
		`doctor.fail_on`, `= "none"`, `(default)`,
		`trust_repos`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("falta %q en:\n%s", want, out)
		}
	}
	if strings.Contains(out, h.home) {
		t.Errorf("el HOME debe salir como ~: %s", out)
	}
	if strings.Contains(out, "repos (") {
		t.Errorf("config show no lista repos en esta fase:\n%s", out)
	}
	// Sin raíces ni repos de ningún sitio, el primer renglón lo dice.
	h, _ = strictHarness(t)
	h.run("config", "show")
	if !strings.HasPrefix(h.stdout.String(), "config file: none (scanning the current directory)\n") {
		t.Errorf("primera línea: %q", h.stdout.String())
	}
	// Con fichero por defecto y con --config.
	h, _ = strictHarness(t)
	h.writeConfig(t, "config_version = 1\n")
	h.run("config", "show")
	if !strings.HasPrefix(h.stdout.String(), "config file: "+filepath.Join(filepath.Dir(h.cwd), "cfg", "proy", "config.toml")+" (default path)\n") {
		t.Errorf("primera línea: %q", h.stdout.String())
	}
	for _, via := range []string{"flag", "env"} {
		h, _ = strictHarness(t)
		p := filepath.Join(h.home, "mine.toml")
		if err := os.WriteFile(p, []byte("config_version = 1\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		args, want := []string{"config", "show"}, "config file: ~/mine.toml (env PROY_CONFIG)\n"
		if via == "flag" {
			args, want = append(args, "--config", p), "config file: ~/mine.toml (flag --config)\n"
		} else {
			h.env["PROY_CONFIG"] = p
		}
		h.run(args...)
		if !strings.HasPrefix(h.stdout.String(), want) {
			t.Errorf("%s: primera línea: %q", via, h.stdout.String())
		}
	}
}

func TestConfigShowExclusions(t *testing.T) {
	h, _ := strictHarness(t)
	h.writeConfig(t, `config_version = 1
[[doctor.exclusions]]
check = "gh.auth.broad_scopes"
until = 2027-06-01
reason = "accepted"
[[doctor.exclusions]]
check = "deps.outdated"
repo = "~/projects/admin"
subject = "npm:typescript"
until = 2026-12-01
reason = "old"
`)
	doc := showJSON(t, h)
	if len(doc.Exclusions) != 2 {
		t.Fatalf("exclusions = %+v", doc.Exclusions)
	}
	e1, e2 := doc.Exclusions[0], doc.Exclusions[1]
	if e1.Rule != 1 || e1.Repo != nil || e1.Subject != nil || e1.Until == nil || *e1.Until != "2027-06-01" || e1.Expired {
		t.Errorf("regla 1: %+v", e1)
	}
	if e2.Rule != 2 || e2.Repo == nil || *e2.Repo != "~/projects/admin" || e2.Subject == nil || !e2.Expired {
		t.Errorf("regla 2 (caducada, ruta con ~): %+v", e2)
	}
	h2, _ := strictHarness(t)
	h2.writeConfig(t, "config_version = 1\n[[doctor.exclusions]]\ncheck = \"gh.auth.broad_scopes\"\nuntil = 2027-06-01\nreason = \"accepted\"\n")
	h2.run("config", "show")
	out := h2.stdout.String()
	for _, want := range []string{"exclusions (1):", "#1", "gh.auth.broad_scopes", "2027-06-01", "active", "accepted"} {
		if !strings.Contains(out, want) {
			t.Errorf("falta %q en:\n%s", want, out)
		}
	}
}

// Condición A2 del CISO: ni nombres ni valores de variables que no son PROY_*.
func TestConfigShowDoesNotLeakEnvironment(t *testing.T) {
	secrets := map[string]string{
		"GH_TOKEN":              "ghp_ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789",
		"NPM_TOKEN":             "npm_ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789",
		"AWS_SECRET_ACCESS_KEY": "wJalrXUtnFEMI/K7MDENG/bPxRfiCYZZZZZZZZZZ",
	}
	for _, json := range []bool{false, true} {
		h, fake := strictHarness(t)
		for k, v := range secrets {
			h.env[k] = v
			t.Setenv(k, v)
		}
		h.env["PROY_OFFLINE"] = "1"
		args := []string{"config", "show"}
		if json {
			args = append(args, "--json")
		}
		if code := h.run(args...); code != cli.ExitOK {
			t.Fatalf("exit %d: %s", code, h.stderr)
		}
		all := h.stdout.String() + h.stderr.String()
		for k, v := range secrets {
			if strings.Contains(all, k) || strings.Contains(all, v) || strings.Contains(all, "TOKEN") || strings.Contains(all, "SECRET") {
				t.Errorf("json=%v: la salida menciona %s o su valor:\n%s", json, k, all)
			}
		}
		if len(fake.Calls()) != 0 {
			t.Errorf("procesos: %v", fake.Calls())
		}
	}
}

// PROY_CONFIG con forma de URL con userinfo: la ruta se redacta.
func TestConfigShowRedactsUserinfoInConfigPath(t *testing.T) {
	h, _ := strictHarness(t)
	// <dir>/x:/u:SECRET@example.com/c.toml: la ruta contiene «://u:SECRET@».
	dir := filepath.Join(h.home, "x:", "u:SECRET@example.com")
	if err := os.MkdirAll(dir, 0o755); err != nil { //nolint:gosec // test
		t.Fatal(err)
	}
	p := filepath.Join(dir, "c.toml")
	if err := os.WriteFile(p, []byte("config_version = 1\noffline = true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Se pasa con «//» para formar «x://u:SECRET@…» (el SO lo normaliza).
	value := strings.Replace(p, "x:/", "x://", 1)
	if !strings.Contains(value, "://u:SECRET@") {
		t.Fatalf("fixture: %s", value)
	}
	for _, json := range []bool{false, true} {
		h2, _ := strictHarness(t)
		h2.home, h2.env["PROY_CONFIG"] = h.home, value
		h2.app.Home = func() (string, error) { return h.home, nil }
		args := []string{"config", "show"}
		if json {
			args = append(args, "--json")
		}
		if code := h2.run(args...); code != cli.ExitOK {
			t.Fatalf("json=%v exit %d: %s", json, code, h2.stderr)
		}
		out := h2.stdout.String() + h2.stderr.String()
		if strings.Contains(out, "SECRET") || strings.Contains(out, "u:SECRET") {
			t.Errorf("json=%v: userinfo sin redactar:\n%s", json, out)
		}
		if !strings.Contains(out, "***") {
			t.Errorf("json=%v: se esperaba ***:\n%s", json, out)
		}
	}
}

// Un token pegado en reason se redacta en ambas salidas.
func TestConfigShowRedactsTokenInReason(t *testing.T) {
	const tok = "ghp_ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	for _, json := range []bool{false, true} {
		h, _ := strictHarness(t)
		h.writeConfig(t, "config_version = 1\n[[doctor.exclusions]]\ncheck = \"gh.auth.broad_scopes\"\nuntil = 2027-06-01\nreason = \"temporal "+tok+" ok\"\n")
		args := []string{"config", "show"}
		if json {
			args = append(args, "--json")
		}
		if code := h.run(args...); code != cli.ExitOK {
			t.Fatalf("exit %d: %s", code, h.stderr)
		}
		out := h.stdout.String()
		if strings.Contains(out, tok) || strings.Contains(out, "ABCDEFGH") {
			t.Errorf("json=%v: token sin redactar:\n%s", json, out)
		}
		if !strings.Contains(out, "temporal *** ok") {
			t.Errorf("json=%v: se esperaba «temporal *** ok»:\n%s", json, out)
		}
	}
}

// Configuración inválida: mismo error y código 2 que status; sin salida parcial
// y sin reproducir el contenido del fichero.
func TestConfigShowInvalidConfig(t *testing.T) {
	const tok = "ghp_ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	cases := map[string]string{
		"clave desconocida":  "config_version = 1\ntoken = \"" + tok + "\"\n",
		"tipo inválido":      "config_version = 1\n[scan]\nroots = \"" + tok + "\"\n",
		"sintaxis":           "config_version = 1\n[scan\nroots = [\"" + tok + "\"]\n",
		"valor no admitido":  "config_version = 1\n[doctor]\nfail_on = \"" + tok + "\"\n",
		"versión de fichero": "config_version = 9\n",
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			h, fake := strictHarness(t)
			h.writeConfig(t, body)
			code := h.run("config", "show")
			hs, _ := strictHarness(t)
			hs.writeConfig(t, body)
			if want := hs.run("status"); code != cli.ExitUsage || want != cli.ExitUsage {
				t.Fatalf("config show %d, status %d; quiero 2 y 2", code, want)
			}
			if h.stdout.Len() != 0 {
				t.Errorf("salida parcial: %q", h.stdout)
			}
			if got, want := h.stderr.String(), hs.stderr.String(); got != want {
				t.Errorf("el error difiere del de status:\n%q\n%q", got, want)
			}
			if strings.Contains(h.stderr.String(), tok) || strings.Contains(h.stderr.String(), "ABCDEFGH") {
				t.Errorf("el error reproduce el contenido: %q", h.stderr)
			}
			if len(fake.Calls()) != 0 {
				t.Errorf("procesos: %v", fake.Calls())
			}
		})
	}
	h, _ := strictHarness(t)
	h.env["PROY_OFFLINE"] = "quizás"
	if code := h.run("config", "show"); code != cli.ExitUsage || h.stdout.Len() != 0 {
		t.Errorf("PROY_OFFLINE inválido: %d %q", code, h.stdout)
	}
}

// config show no escribe nada y no lanza procesos (ADR-0006 §1.3).
func TestConfigShowZeroWrites(t *testing.T) {
	h, fake := strictHarness(t)
	h.writeConfig(t, "config_version = 1\n[doctor]\nfail_on = \"low\"\n")
	top := filepath.Dir(h.cwd)
	before := treeSnapshot(t, top)
	for _, args := range [][]string{{"config", "show"}, {"config", "show", "--json"}, {"config", "show", "--offline", "--root", h.cwd}} {
		h.stdout.Reset()
		if code := h.run(args...); code != cli.ExitOK {
			t.Fatalf("%v: exit %d: %s", args, code, h.stderr)
		}
	}
	if after := treeSnapshot(t, top); after != before {
		t.Errorf("config show modificó el árbol\n--- antes\n%s\n--- después\n%s", before, after)
	}
	if len(fake.Calls()) != 0 {
		t.Errorf("procesos: %v", fake.Calls())
	}
}

// Golden de `config show --json`: se valida contra config.schema.json en
// internal/report (TestConfigGoldenValidates). UPDATE_GOLDEN=1 lo regenera.
func TestConfigShowGolden(t *testing.T) {
	h, _ := strictHarness(t)
	// La ruta de configuración bajo HOME sale como ~/.config/proy/config.toml.
	h.app.UserConfigDir = func() (string, error) { return filepath.Join(h.home, ".config"), nil }
	cfgDir := filepath.Join(h.home, ".config", "proy")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil { //nolint:gosec // test
		t.Fatal(err)
	}
	body := `config_version = 1
[doctor]
fail_on = "high"
[[doctor.exclusions]]
check = "gh.auth.broad_scopes"
until = 2027-06-01
reason = "accepted"
[[doctor.exclusions]]
check = "deps.outdated"
repo = "~/projects/admin"
subject = "npm:typescript"
until = 2026-12-01
reason = "TS7 postponed"
`
	if err := os.WriteFile(filepath.Join(cfgDir, "config.toml"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	h.env["PROY_OFFLINE"] = "1"
	if code := h.run("config", "show", "--json", "--root", filepath.Join(h.home, "code")); code != cli.ExitOK {
		t.Fatalf("exit %d: %s", code, h.stderr)
	}
	golden := filepath.Join("..", "report", "testdata", "config.golden.json")
	if os.Getenv("UPDATE_GOLDEN") != "" {
		if err := os.WriteFile(golden, h.stdout.Bytes(), 0o644); err != nil { //nolint:gosec // golden
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden) //nolint:gosec // test
	if err != nil {
		t.Fatal(err)
	}
	if string(want) != h.stdout.String() {
		t.Errorf("el JSON difiere del golden (UPDATE_GOLDEN=1 para regenerar)\n--- golden\n%s\n--- actual\n%s", want, h.stdout.String())
	}
}

// T14/T16: un valor con ESC o \r (p. ej. PROY_ROOT) no llega en crudo a ninguna salida.
func TestConfigShowNeutralisesControlCharacters(t *testing.T) {
	for _, json := range []bool{false, true} {
		h, _ := strictHarness(t)
		h.env["PROY_ROOT"] = "/srv/a\x1b]52;c;ZZZZ\x07b\rc"
		args := []string{"config", "show"}
		if json {
			args = append(args, "--json")
		}
		if code := h.run(args...); code != cli.ExitOK {
			t.Fatalf("exit %d: %s", code, h.stderr)
		}
		if strings.ContainsAny(h.stdout.String()+h.stderr.String(), "\x1b\x07\r") {
			t.Errorf("json=%v: caracteres de control en crudo: %q", json, h.stdout.String())
		}
	}
}

// `config` a secas muestra la ayuda (código 0); un subcomando desconocido es un
// error de uso (código 2) sin salida por stdout.
func TestConfigUnknownSubcommand(t *testing.T) {
	for _, args := range [][]string{{"config", "foo"}, {"config", "shwo"}, {"config", "show", "extra"}} {
		h := newHarness(t, goodGit)
		if code := h.run(args...); code != cli.ExitUsage {
			t.Errorf("%v: exit %d, quiero 2", args, code)
		}
		if h.stdout.Len() != 0 {
			t.Errorf("%v: stdout no vacío: %q", args, h.stdout)
		}
		if !strings.Contains(h.stderr.String(), "unknown command") {
			t.Errorf("%v: stderr sin «unknown command»: %q", args, h.stderr)
		}
	}
}

func TestConfigBareShowsHelp(t *testing.T) {
	h := newHarness(t, goodGit)
	if code := h.run("config"); code != cli.ExitOK {
		t.Fatalf("exit %d: %s", code, h.stderr)
	}
	if !strings.Contains(h.stdout.String(), "show") {
		t.Errorf("la ayuda debe listar show: %q", h.stdout)
	}
}
