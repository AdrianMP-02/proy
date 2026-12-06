package main

import (
	"os"
	"strings"
	"testing"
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
	for _, want := range []string{"api.osv.dev", "api.github.com", "registry.npmjs.org", "--offline", `osv = "off"`, "osv_allow_private", "trusted_repos", "--trust-repos"} {
		if !strings.Contains(section, want) {
			t.Errorf("la sección Privacy no menciona %q", want)
		}
	}
}
