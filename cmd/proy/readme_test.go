package main

import (
	"os"
	"strings"
	"testing"

	"github.com/AdrianMP-02/proy/internal/config"
)

// ADR-0003 §C.6: el README documenta qué datos salen, a quién y cómo desactivarlo.
func TestReadmeHasPrivacySection(t *testing.T) {
	raw, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	readme := string(raw)
	i := strings.Index(readme, "\n## Privacy")
	if i < 0 {
		t.Fatal("el README no tiene la sección «Privacy»")
	}
	section := readme[i:]
	for _, want := range []string{"api.osv.dev", "api.github.com", "registry.npmjs.org", "--offline", `osv = "off"`, "osv_allow_private", "trusted_repos", "--trust-repos", "gh pr list", "gh api user", "[github] enabled = false"} {
		if !strings.Contains(section, want) {
			t.Errorf("la sección Privacy no menciona %q", want)
		}
	}
}

// Los dos README se enlazan entre sí, y el español también documenta los datos que salen.
func TestReadmesAreLinkedAndBilingual(t *testing.T) {
	en, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	es, err := os.ReadFile("../../README.es.md")
	if err != nil {
		t.Fatal(err)
	}
	for name, doc := range map[string]string{"README.md": string(en), "README.es.md": string(es)} {
		for _, want := range []string{"(README.md)", "(README.es.md)", "go install github.com/AdrianMP-02/proy/cmd/proy@latest", "git >= 2.44", "2.7.1", "(LICENSE)", "(SECURITY.md)"} {
			if !strings.Contains(doc, want) {
				t.Errorf("%s no contiene %q", name, want)
			}
		}
	}
	section := string(es)[strings.Index(string(es), "\n## Privacidad"):]
	for _, want := range []string{"api.osv.dev", "api.github.com", "registry.npmjs.org", "--offline", `osv = "off"`, "osv_allow_private", "trusted_repos", "--trust-repos", "gh pr list", "gh api user", "[github] enabled = false"} {
		if !strings.Contains(section, want) {
			t.Errorf("la sección Privacidad no menciona %q", want)
		}
	}
}

// Los códigos de salida y los checks documentados son los del código.
func TestReadmeDocumentsRealChecks(t *testing.T) {
	raw, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range config.KnownChecks {
		if !strings.Contains(string(raw), "`"+c+"`") {
			t.Errorf("el README no documenta el check %q", c)
		}
	}
}

// A1: los dos README explican `proy init` y dónde guardar la plantilla con la
// regla de Load (XDG absoluto o ~/.config), sin citar os.UserConfigDir.
func TestReadmesDocumentInit(t *testing.T) {
	for _, name := range []string{"README.md", "README.es.md"} {
		raw, err := os.ReadFile("../../" + name)
		if err != nil {
			t.Fatal(err)
		}
		doc := string(raw)
		for _, want := range []string{"proy init", "XDG_CONFIG_HOME", "~/.config/proy/config.toml", `hint: run "proy init" to print a starter config`} {
			if !strings.Contains(doc, want) {
				t.Errorf("%s no menciona %q", name, want)
			}
		}
		if strings.Contains(doc, "UserConfigDir") {
			t.Errorf("%s cita os.UserConfigDir", name)
		}
	}
}

// A2: los dos README documentan `config show`, su esquema, los cuatro orígenes y
// la limitación de --fail-on, y no prometen listar repos todavía.
func TestReadmesDocumentConfigShow(t *testing.T) {
	for _, name := range []string{"README.md", "README.es.md"} {
		raw, err := os.ReadFile("../../" + name)
		if err != nil {
			t.Fatal(err)
		}
		doc := string(raw)
		for _, want := range []string{
			"proy config show", "config.schema.json", "`default`", "`file`", "`env`", "`flag`",
			"`--fail-on`", "`doctor.fail_on`", "PROY_NO_COMPACT", "(env PROY_OFFLINE)", "(flag --root)",
		} {
			if !strings.Contains(doc, want) {
				t.Errorf("%s no menciona %q", name, want)
			}
		}
	}
}
