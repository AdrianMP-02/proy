package config_test

import (
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/AdrianMP-02/proy/internal/config"
)

// loadText carga un config.toml con el parser real (DisallowUnknownFields).
func loadText(t *testing.T, text string) *config.Config {
	t.Helper()
	opts, dir := setup(t, "")
	return loadTextWith(t, opts, dir, text)
}

func loadTextWith(t *testing.T, opts config.Options, dir, text string) *config.Config {
	t.Helper()
	p := filepath.Join(dir, "template.toml")
	if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	opts.Flags.ConfigPath = p
	cfg, err := config.Load(opts)
	if err != nil {
		t.Fatalf("la plantilla no carga: %v", err)
	}
	return cfg
}

// A1: la plantilla se acepta tal cual y equivale a la configuración por defecto.
func TestTemplateLoadsAsDefaults(t *testing.T) {
	opts, dir := setup(t, "")
	got := loadTextWith(t, opts, dir, config.Template)
	want := loadTextWith(t, opts, dir, "config_version = 1\n")
	got.Path, want.Path = "", ""
	got.Origins, want.Origins = nil, nil
	got.PathSource, want.PathSource = "", ""
	if !reflect.DeepEqual(got, want) {
		t.Errorf("la plantilla no equivale a los valores por defecto:\n%+v\n%+v", got, want)
	}
}

// A1: con las líneas de ejemplo descomentadas también carga sin claves
// desconocidas (la plantilla no documenta claves que no existen).
func TestTemplateUncommentedLoads(t *testing.T) {
	uncommented := regexp.MustCompile(`(?m)^#([a-z\[])`).ReplaceAllString(config.Template, "$1")
	if uncommented == config.Template {
		t.Fatal("la plantilla no tiene líneas de ejemplo comentadas")
	}
	cfg := loadText(t, uncommented)
	if len(cfg.Doctor.Exclusions) != 1 || len(cfg.Scan.Roots) != 1 {
		t.Errorf("las líneas descomentadas no se aplicaron: %+v", cfg)
	}
}

// tomlKeys devuelve las claves hoja con tag toml de t.
func tomlKeys(t reflect.Type) []string {
	var out []string
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		tag := f.Tag.Get("toml")
		if tag == "" || tag == "-" {
			continue
		}
		if f.Type.Kind() == reflect.Struct {
			out = append(out, tomlKeys(f.Type)...)
			continue
		}
		out = append(out, tag)
	}
	return out
}

// Toda clave del esquema de configuración aparece en la plantilla.
func TestTemplateMentionsEveryKey(t *testing.T) {
	for _, k := range tomlKeys(reflect.TypeOf(config.Config{})) {
		if k == "exclusions" {
			if !strings.Contains(config.Template, "[[doctor.exclusions]]") {
				t.Error("la plantilla no muestra [[doctor.exclusions]]")
			}
			continue
		}
		if !regexp.MustCompile(`(?m)^#?` + regexp.QuoteMeta(k) + ` = `).MatchString(config.Template) {
			t.Errorf("la plantilla no documenta la clave %q", k)
		}
	}
}

// ADR-0006 §1.1: explica dónde guardarla con la regla de Load y sin citar
// os.UserConfigDir; sin rutas absolutas ni datos del usuario.
func TestTemplateSavePathAndNoPersonalData(t *testing.T) {
	for _, want := range []string{"XDG_CONFIG_HOME", "~/.config/proy/config.toml"} {
		if !strings.Contains(config.Template, want) {
			t.Errorf("la plantilla no menciona %q", want)
		}
	}
	if strings.Contains(config.Template, "UserConfigDir") {
		t.Error("la plantilla no debe citar os.UserConfigDir")
	}
	if abs := regexp.MustCompile(`(^|[\s"'=\[])/[A-Za-z]`).FindString(config.Template); abs != "" {
		t.Errorf("ruta absoluta en la plantilla: %q", abs)
	}
	if home, err := os.UserHomeDir(); err == nil && len(home) > 1 && strings.Contains(config.Template, home) {
		t.Error("la plantilla contiene el directorio personal")
	}
	for _, tok := range []string{"ghp_", "github_pat_", "npm_", "AKIA", "Bearer "} {
		if strings.Contains(config.Template, tok) {
			t.Errorf("posible secreto en la plantilla: %q", tok)
		}
	}
}
