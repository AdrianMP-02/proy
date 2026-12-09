package exclrule_test

import (
	"strings"
	"testing"

	"github.com/AdrianMP-02/proy/internal/exclrule"
)

func TestStrictSubject(t *testing.T) {
	cases := []struct {
		pattern string
		want    bool
	}{
		{"lodash@* GHSA-35jh-r3h4-6jhm **", true},
		{"lodash@4.17.20 GHSA-35jh-r3h4-6jhm", true},
		{"lodash@* GHSA-35jh-r3h4-6jhm \\[frontend/package-lock.json\\]", true},
		{"@types/node@* CVE-2024-12345 **", true},
		{"@scope/name@1.2.* GHSA-35jh-r3h4-6jhm **", true},
		{"django@* PYSEC-2024-12 *", true},
		{"foo@* OSV-2024-123 *", true},
		{"golang.org/x/net@* GO-2024-2687 *", true},
		{"tokio@* RUSTSEC-2024-0001 *", true},
		// Rechazados.
		{"*@* * *", false},
		{"lo*@* GHSA-x *", false},
		{"**@**", false},
		{"lodash@* GHSA-35jh-r3h4-* **", false},
		{"lodash@*", false},
		{"lodash GHSA-35jh-r3h4-6jhm **", false},
		{"@types/no*de@* CVE-2024-12345 **", false},
		{"@types/node CVE-2024-12345 **", false},
		{"@@1.0 CVE-2024-12345 **", false},
		{"@ CVE-2024-12345 **", false},
		{"@1.0 CVE-2024-12345 **", false},
		{"lodash@* CVE-2024-123 **", false},        // CVE con menos de 4 dígitos finales
		{"lodash@* GHSA-35jh-r3h4-6jhl **", false}, // 'l' fuera del alfabeto GHSA
		{"lodash@* FOO-2024-1234 **", false},       // prefijo desconocido
		{"lodash@* CVE-2024-12345x **", false},     // no casa completo
		{"lo{a,b}sh@* CVE-2024-12345 **", false},   // llave en el paquete
		{"lo\\dash@* CVE-2024-12345 **", false},    // escape en el paquete
		{"lo[a]dash@* CVE-2024-12345 **", false},   // clase en el paquete
		{"lo?ash@* CVE-2024-12345 **", false},      // ? en el paquete
		{"@sc*/name@* CVE-2024-12345 **", false},   // comodín en el ámbito
		{"", false},
		{" CVE-2024-12345", false},
	}
	for _, tc := range cases {
		if got := exclrule.StrictSubject(tc.pattern); got != tc.want {
			t.Errorf("StrictSubject(%q) = %v, quiero %v", tc.pattern, got, tc.want)
		}
	}
}

func TestLists(t *testing.T) {
	if !exclrule.IsHighSeverityCheck("deps.vulnerable") || exclrule.IsHighSeverityCheck("deps.outdated") {
		t.Error("HighSeverityChecks")
	}
	if !exclrule.RequiresUntil("gh.auth.broad_scopes") || !exclrule.RequiresUntil("deps.vulnerable") || exclrule.RequiresUntil("deps.outdated") {
		t.Error("UntilRequiredChecks")
	}
	if exclrule.MaxUntilDays != 366 {
		t.Error("MaxUntilDays")
	}
}

func TestNeutralizeSlash(t *testing.T) {
	if got := exclrule.NeutralizeSlash("a/b/c"); got != "a\x00b\x00c" {
		t.Errorf("%q", got)
	}
	if strings.Contains(exclrule.NeutralizeSlash("//"), "/") {
		t.Error("quedan barras")
	}
}

func TestValidSubjectPattern(t *testing.T) {
	for p, want := range map[string]bool{
		"lodash@* GHSA-x **":     true,
		"npm:@types/*":           true,
		"[":                      false, // clase sin cerrar
		"a\x00b":                 false, // U+0000 ya presente
		"":                       false,
		strings.Repeat("a", 256): false,
		strings.Repeat("a", 255): true,
		"a\nb":                   false,
	} {
		if got := exclrule.ValidSubjectPattern(p); got != want {
			t.Errorf("ValidSubjectPattern(%q) = %v", p, got)
		}
	}
}
