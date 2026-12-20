package config_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pelletier/go-toml/v2"

	"github.com/AdrianMP-02/proy/internal/config"
)

var fixedNow = func() time.Time { return time.Date(2026, 12, 9, 15, 30, 0, 0, time.UTC) }

func loadExcl(t *testing.T, body string) (*config.Config, error) {
	t.Helper()
	opts, _ := setup(t, "config_version = 1\n"+body)
	opts.Now = fixedNow
	return config.Load(opts)
}

const rule = "[[doctor.exclusions]]\n"

func TestExclusionsValid(t *testing.T) {
	cfg, err := loadExcl(t, `
[doctor]
fail_on = "medium"
`+rule+`check = "gh.auth.broad_scopes"
reason = "  Token personal  "
until = 2027-06-01
`+rule+`check = "deps.outdated"
repo = "~/Proyectos/multi-tenant-saas-admin"
subject = "npm:typescript"
reason = "TS7 aplazado (ADR-0004)"
until = 2027-01-09
`+rule+`check = "deps.vulnerable"
repo = "/srv/api"
subject = "lodash@* GHSA-35jh-r3h4-6jhm **"
reason = "No explotable"
until = 2027-02-01
`+rule+`check = "git.branch.orphan"
reason = "r"
`)
	if err != nil {
		t.Fatal(err)
	}
	ex := cfg.Doctor.Exclusions
	if len(ex) != 4 {
		t.Fatalf("reglas = %d", len(ex))
	}
	for i, e := range ex {
		if e.Index != i+1 {
			t.Errorf("Index[%d] = %d, quiero base 1", i, e.Index)
		}
	}
	if ex[0].Reason != "Token personal" || ex[0].Repo != "" || ex[0].Subject != "" || *ex[0].UntilString() != "2027-06-01" {
		t.Errorf("%+v", ex[0])
	}
	if !strings.HasSuffix(ex[1].Repo, "/home/Proyectos/multi-tenant-saas-admin") || ex[1].Subject != "npm:typescript" {
		t.Errorf("repo no expandido: %+v", ex[1])
	}
	if ex[2].Repo != "/srv/api" || ex[3].Until != nil || ex[3].UntilString() != nil {
		t.Errorf("%+v %+v", ex[2], ex[3])
	}
	if d, ok := ex[1].UntilTime(); !ok || !d.Equal(time.Date(2027, 1, 9, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("UntilTime = %v %v", d, ok)
	}
	if _, ok := ex[3].UntilTime(); ok {
		t.Error("UntilTime sin until")
	}
}

func TestNoExclusionsByDefault(t *testing.T) {
	cfg, err := loadExcl(t, "")
	if err != nil || len(cfg.Doctor.Exclusions) != 0 {
		t.Fatalf("%v %+v", err, cfg.Doctor.Exclusions)
	}
}

func TestExclusionsInvalid(t *testing.T) {
	// 367 días desde 2026-12-09 es 2027-12-11; 366 es 2027-12-10.
	cases := []struct {
		name, body, want string
	}{
		{"unknown key", `check = "deps.outdated"` + "\nreason = \"r\"\nseverity = \"low\"", "unknown key"},
		{"unknown check", `check = "nope"` + "\nreason = \"r\"", "doctor.exclusions[1].check"},
		{"check glob", `check = "deps.*"` + "\nreason = \"r\"", "doctor.exclusions[1].check"},
		{"no check", `reason = "r"`, "doctor.exclusions[1].check"},
		{"repo on global check", "check = \"gh.auth.broad_scopes\"\nrepo = \"/x\"\nreason = \"r\"\nuntil = 2027-01-01", "doctor.exclusions[1].repo"},
		{"empty repo", "check = \"deps.outdated\"\nrepo = \"\"\nreason = \"r\"", "doctor.exclusions[1].repo"},
		{"empty subject", "check = \"deps.outdated\"\nsubject = \"\"\nreason = \"r\"", "doctor.exclusions[1].subject"},
		{"bad subject glob", "check = \"deps.outdated\"\nsubject = \"[\"\nreason = \"r\"", "doctor.exclusions[1].subject"},
		{"subject with U+0000", "check = \"deps.outdated\"\nsubject = \"a\\u0000b\"\nreason = \"r\"", "doctor.exclusions[1].subject"},
		{"subject with control", "check = \"deps.outdated\"\nsubject = \"a\\nb\"\nreason = \"r\"", "doctor.exclusions[1].subject"},
		{"long subject", "check = \"deps.outdated\"\nsubject = \"" + strings.Repeat("a", 256) + "\"\nreason = \"r\"", "doctor.exclusions[1].subject"},
		{"bad repo glob", "check = \"deps.outdated\"\nrepo = \"/a/[\"\nreason = \"r\"", "doctor.exclusions[1].repo"},
		{"no reason", `check = "deps.outdated"`, "doctor.exclusions[1].reason"},
		{"blank reason", "check = \"deps.outdated\"\nreason = \"   \"", "doctor.exclusions[1].reason"},
		{"long reason", "check = \"deps.outdated\"\nreason = \"" + strings.Repeat("x", 201) + "\"", "doctor.exclusions[1].reason"},
		{"control in reason", "check = \"deps.outdated\"\nreason = \"a\\u001bb\"", "doctor.exclusions[1].reason"},
		// until: solo fecha local TOML.
		{"until string", "check = \"deps.outdated\"\nreason = \"r\"\nuntil = \"2027-01-09\"", "doctor.exclusions[1].until"},
		{"until local datetime", "check = \"deps.outdated\"\nreason = \"r\"\nuntil = 2027-01-09T10:00:00", "doctor.exclusions[1].until"},
		{"until local time", "check = \"deps.outdated\"\nreason = \"r\"\nuntil = 10:00:00", "doctor.exclusions[1].until"},
		{"until offset datetime", "check = \"deps.outdated\"\nreason = \"r\"\nuntil = 2027-01-09T10:00:00Z", "doctor.exclusions[1].until"},
		{"until integer", "check = \"deps.outdated\"\nreason = \"r\"\nuntil = 20270109", "doctor.exclusions[1].until"},
		// HighSeverityChecks.
		{"vuln without repo", "check = \"deps.vulnerable\"\nsubject = \"lodash@* GHSA-35jh-r3h4-6jhm\"\nreason = \"r\"\nuntil = 2027-02-01", "doctor.exclusions[1].repo"},
		{"vuln without subject", "check = \"deps.vulnerable\"\nrepo = \"/srv/a\"\nreason = \"r\"\nuntil = 2027-02-01", "doctor.exclusions[1].subject"},
		{"vuln without until", "check = \"deps.vulnerable\"\nrepo = \"/srv/a\"\nsubject = \"lodash@* GHSA-35jh-r3h4-6jhm\"\nreason = \"r\"", "doctor.exclusions[1].until"},
		{"vuln until 367 days", "check = \"deps.vulnerable\"\nrepo = \"/srv/a\"\nsubject = \"lodash@* GHSA-35jh-r3h4-6jhm\"\nreason = \"r\"\nuntil = 2027-12-11", "doctor.exclusions[1].until"},
		{"vuln wildcard pkg+advisory", "check = \"deps.vulnerable\"\nrepo = \"/srv/a\"\nsubject = \"*@* * *\"\nreason = \"r\"\nuntil = 2027-02-01", "exclusion #1: subject must contain a literal advisory id"},
		{"vuln wildcard pkg", "check = \"deps.vulnerable\"\nrepo = \"/srv/a\"\nsubject = \"lo*@* GHSA-x *\"\nreason = \"r\"\nuntil = 2027-02-01", "literal advisory id"},
		{"vuln one token", "check = \"deps.vulnerable\"\nrepo = \"/srv/a\"\nsubject = \"**@**\"\nreason = \"r\"\nuntil = 2027-02-01", "literal advisory id"},
		{"vuln wildcard advisory", "check = \"deps.vulnerable\"\nrepo = \"/srv/a\"\nsubject = \"lodash@* GHSA-35jh-r3h4-* **\"\nreason = \"r\"\nuntil = 2027-02-01", "literal advisory id"},
		// A1: llaves/corchetes a caballo entre tokens.
		{"vuln brace bypass", "check = \"deps.vulnerable\"\nrepo = \"/srv/a\"\nsubject = \"lodash@{*, GHSA-35jh-r3h4-6jhm ,x}*\"\nreason = \"r\"\nuntil = 2027-02-01", "literal advisory id"},
		{"vuln class bypass", "check = \"deps.vulnerable\"\nrepo = \"/srv/a\"\nsubject = \"lodash@[^ GHSA-35jh-r3h4-6jhm ]*\"\nreason = \"r\"\nuntil = 2027-02-01", "literal advisory id"},
		{"vuln trailing brace bypass", "check = \"deps.vulnerable\"\nrepo = \"/srv/a\"\nsubject = \"lodash@*{ GHSA-35jh-r3h4-6jhm,}\"\nreason = \"r\"\nuntil = 2027-02-01", "literal advisory id"},
		// M1: repo demasiado amplio.
		{"vuln repo star", "check = \"deps.vulnerable\"\nrepo = \"*\"\nsubject = \"lodash@* GHSA-35jh-r3h4-6jhm **\"\nreason = \"r\"\nuntil = 2027-02-01", "doctor.exclusions[1].repo"},
		{"vuln repo doublestar", "check = \"deps.vulnerable\"\nrepo = \"**\"\nsubject = \"lodash@* GHSA-35jh-r3h4-6jhm **\"\nreason = \"r\"\nuntil = 2027-02-01", "doctor.exclusions[1].repo"},
		{"vuln repo root doublestar", "check = \"deps.vulnerable\"\nrepo = \"/**\"\nsubject = \"lodash@* GHSA-35jh-r3h4-6jhm **\"\nreason = \"r\"\nuntil = 2027-02-01", "doctor.exclusions[1].repo"},
		{"vuln repo any", "check = \"deps.vulnerable\"\nrepo = \"**/*\"\nsubject = \"lodash@* GHSA-35jh-r3h4-6jhm **\"\nreason = \"r\"\nuntil = 2027-02-01", "doctor.exclusions[1].repo"},
		// Defensa en profundidad: componentes .././vacíos y anclaje sobre el glob canónico.
		{"vuln repo dotdot root", "check = \"deps.vulnerable\"\nrepo = \"/x/../**\"\nsubject = \"lodash@* GHSA-35jh-r3h4-6jhm **\"\nreason = \"r\"\nuntil = 2027-02-01", "doctor.exclusions[1].repo"},
		{"vuln repo dotdot a", "check = \"deps.vulnerable\"\nrepo = \"/a/../**\"\nsubject = \"lodash@* GHSA-35jh-r3h4-6jhm **\"\nreason = \"r\"\nuntil = 2027-02-01", "doctor.exclusions[1].repo"},
		{"vuln repo dot dotdot", "check = \"deps.vulnerable\"\nrepo = \"/srv/./../**\"\nsubject = \"lodash@* GHSA-35jh-r3h4-6jhm **\"\nreason = \"r\"\nuntil = 2027-02-01", "doctor.exclusions[1].repo"},
		{"vuln repo dotdot many rel", "check = \"deps.vulnerable\"\nrepo = \"x/../../../../../../../../**\"\nsubject = \"lodash@* GHSA-35jh-r3h4-6jhm **\"\nreason = \"r\"\nuntil = 2027-02-01", "doctor.exclusions[1].repo"},
		{"vuln repo dotdot many home", "check = \"deps.vulnerable\"\nrepo = \"~/x/../../../../../../../**\"\nsubject = \"lodash@* GHSA-35jh-r3h4-6jhm **\"\nreason = \"r\"\nuntil = 2027-02-01", "doctor.exclusions[1].repo"},
		{"vuln repo dotdot star", "check = \"deps.vulnerable\"\nrepo = \"x/../../*\"\nsubject = \"lodash@* GHSA-35jh-r3h4-6jhm **\"\nreason = \"r\"\nuntil = 2027-02-01", "doctor.exclusions[1].repo"},
		{"vuln repo dotdot 2", "check = \"deps.vulnerable\"\nrepo = \"x/../../**\"\nsubject = \"lodash@* GHSA-35jh-r3h4-6jhm **\"\nreason = \"r\"\nuntil = 2027-02-01", "doctor.exclusions[1].repo"},
		{"vuln repo dotdot 4", "check = \"deps.vulnerable\"\nrepo = \"x/../../../../**\"\nsubject = \"lodash@* GHSA-35jh-r3h4-6jhm **\"\nreason = \"r\"\nuntil = 2027-02-01", "doctor.exclusions[1].repo"},
		{"vuln repo empty component", "check = \"deps.vulnerable\"\nrepo = \"/a//b\"\nsubject = \"lodash@* GHSA-35jh-r3h4-6jhm **\"\nreason = \"r\"\nuntil = 2027-02-01", "doctor.exclusions[1].repo"},
		{"vuln repo trailing slash", "check = \"deps.vulnerable\"\nrepo = \"/a/b/\"\nsubject = \"lodash@* GHSA-35jh-r3h4-6jhm **\"\nreason = \"r\"\nuntil = 2027-02-01", "doctor.exclusions[1].repo"},
		{"vuln repo dot component", "check = \"deps.vulnerable\"\nrepo = \"/a/./b\"\nsubject = \"lodash@* GHSA-35jh-r3h4-6jhm **\"\nreason = \"r\"\nuntil = 2027-02-01", "doctor.exclusions[1].repo"},
		// UntilRequiredChecks.
		{"scopes without until", "check = \"gh.auth.broad_scopes\"\nreason = \"r\"", "doctor.exclusions[1].until"},
		{"scopes until 367 days", "check = \"gh.auth.broad_scopes\"\nreason = \"r\"\nuntil = 2027-12-11", "doctor.exclusions[1].until"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := loadExcl(t, rule+tc.body+"\n")
			if !errors.Is(err, config.ErrInvalid) {
				t.Fatalf("esperaba ErrInvalid, obtuve %v", err)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error %q no contiene %q", err, tc.want)
			}
		})
	}
}

func TestExclusionsErrorNumbersTheFailingRule(t *testing.T) {
	_, err := loadExcl(t, rule+"check = \"deps.outdated\"\nreason = \"ok\"\n"+rule+"check = \"deps.outdated\"\nreason = \"r\"\nuntil = \"2027-01-09\"\n")
	if err == nil || !strings.Contains(err.Error(), "doctor.exclusions[2].until") {
		t.Fatalf("%v", err)
	}
}

func TestExclusionsHorizonBoundary(t *testing.T) {
	base := rule + "check = \"gh.auth.broad_scopes\"\nreason = \"r\"\nuntil = "
	if _, err := loadExcl(t, base+"2027-12-10\n"); err != nil { // hoy + 366 días: válido
		t.Errorf("366 días: %v", err)
	}
	if _, err := loadExcl(t, base+"2027-12-11\n"); err == nil {
		t.Error("367 días debe fallar")
	}
	// Una fecha pasada no es error de configuración (la regla simplemente caducó).
	if _, err := loadExcl(t, base+"2020-01-01\n"); err != nil {
		t.Errorf("fecha pasada: %v", err)
	}
}

func TestExclusionsUnparsableDate(t *testing.T) {
	// El parser ya rechaza fechas imposibles; el error nunca reproduce el fichero.
	_, err := loadExcl(t, rule+"check = \"deps.outdated\"\nreason = \"SECRETO-pegado\"\nuntil = 2027-02-31\n")
	if !errors.Is(err, config.ErrInvalid) {
		t.Fatalf("%v", err)
	}
	if strings.Contains(err.Error(), "SECRETO") {
		t.Errorf("el error reproduce el contenido: %v", err)
	}
}

func TestExclusionsMax(t *testing.T) {
	one := rule + "check = \"deps.outdated\"\nreason = \"r\"\n"
	if _, err := loadExcl(t, strings.Repeat(one, 200)); err != nil {
		t.Fatalf("200 reglas: %v", err)
	}
	if _, err := loadExcl(t, strings.Repeat(one, 201)); err == nil {
		t.Fatal("201 reglas deben fallar")
	}
}

func TestExclusionsOnlyFromFile(t *testing.T) {
	opts, _ := setup(t, "config_version = 1\n"+rule+"check = \"deps.outdated\"\nreason = \"r\"\n")
	opts.Getenv = env{"PROY_EXCLUSIONS": "x", "PROY_EXCLUDE": "y"}.get
	cfg, err := config.Load(opts)
	if err != nil || len(cfg.Doctor.Exclusions) != 1 {
		t.Fatalf("%v", err)
	}
}

// Fija el tipo concreto que go-toml produce para un `any` (no está documentado).
func TestTomlDecodesLocalDateIntoAnyAsLocalDate(t *testing.T) {
	var v struct{ U any }
	if err := toml.Unmarshal([]byte("U = 2027-01-09"), &v); err != nil {
		t.Fatal(err)
	}
	if _, ok := v.U.(toml.LocalDate); !ok {
		t.Fatalf("tipo = %T; normalize espera toml.LocalDate", v.U)
	}
}

func TestOptionsNowDefaultsToTimeNow(t *testing.T) {
	opts, _ := setup(t, "config_version = 1\n"+rule+"check = \"gh.auth.broad_scopes\"\nreason = \"r\"\nuntil = "+
		time.Now().UTC().AddDate(0, 0, 30).Format("2006-01-02")+"\n")
	if _, err := config.Load(opts); err != nil {
		t.Fatal(err)
	}
}

func TestExclusionsHardenedStillValid(t *testing.T) {
	for _, subj := range []string{
		`lodash@* GHSA-35jh-r3h4-6jhm **`,
		`@scope/name@1.0.0 GHSA-35jh-r3h4-6jhm [package-lock.json]`,
		`lodash@4.17.20 GHSA-35jh-r3h4-6jhm \\[frontend/package-lock.json\\]`,
	} {
		_, err := loadExcl(t, rule+"check = \"deps.vulnerable\"\nrepo = \"/srv/a/**\"\nsubject = '"+subj+"'\nreason = \"r\"\nuntil = 2027-02-01\n")
		if err != nil {
			t.Errorf("%s: %v", subj, err)
		}
	}
}

func TestExclusionsGlobLengthCountsRunes(t *testing.T) {
	_, err := loadExcl(t, rule+"check = \"deps.outdated\"\nsubject = \""+strings.Repeat("é", 255)+"\"\nreason = \"r\"\n")
	if err != nil {
		t.Errorf("255 runas deben valer: %v", err)
	}
}

func TestExclusionsAnchoredRepoStillValid(t *testing.T) {
	for _, repo := range []string{"/srv/u/**", "/srv/u/proy", "/srv/u", "~/Proyectos/api", "/srv/repos/*"} {
		_, err := loadExcl(t, rule+"check = \"deps.vulnerable\"\nrepo = '"+repo+"'\nsubject = 'lodash@* GHSA-35jh-r3h4-6jhm **'\nreason = \"r\"\nuntil = 2027-02-01\n")
		if err != nil {
			t.Errorf("%s: %v", repo, err)
		}
	}
}

func TestExclusionsTrailingSlashCanonicalIsStable(t *testing.T) {
	cfg, err := loadExcl(t, rule+"check = \"deps.outdated\"\nrepo = \"/no/existe/b/\"\nreason = \"r\"\n")
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.Doctor.Exclusions[0].Repo; got != "/no/existe/b" {
		t.Errorf("repo = %q", got)
	}
}

const vulnRule = rule + "check = \"deps.vulnerable\"\nsubject = 'lodash@* GHSA-35jh-r3h4-6jhm **'\nreason = \"r\"\nuntil = 2027-02-01\n"

// A6: el repo de una regla de HighSeverityChecks exige prefijo absoluto de al menos dos directorios literales.
// Cada caso fija el mensaje esperado: A6 rechaza por prefijo/profundidad; antes lo hacen
// RepoRawClean (componentes vacíos, «.», «..», barra final) y RepoGlobAnchored (sin literal).
// Se usa /srv y no /home: en macOS /home es un enlace (a /System/Volumes/Data/home) y la
// profundidad se mide sobre el glob canónico, así que /home/*/x contaría más directorios literales.
func TestExclusionsHighSeverityRepoAnchoring(t *testing.T) {
	const (
		depth = "must start with an absolute prefix of at least two directories"
		clean = "must not contain empty"
		broad = "too broad"
	)
	for _, tc := range []struct{ repo, msg string }{
		{"/srv/*/x", depth},
		{"/srv/**", depth},
		{"/*/u/proy", depth},
		{"/**/proy", depth},
		{"/a", depth},
		{"/a/*", depth},
		{"proy/**", depth},
		{"api/**", depth},
		{`/srv/u\*/x`, depth},
		{"./api", clean},
		{"//", clean},
		{"/./", clean},
		{"~/", clean},
		{"~/*", broad},
	} {
		_, err := loadExcl(t, vulnRule+"repo = '"+tc.repo+"'\n")
		if !errors.Is(err, config.ErrInvalid) {
			t.Errorf("%s: esperaba ErrInvalid (código 2), obtuve %v", tc.repo, err)
			continue
		}
		if !strings.Contains(err.Error(), "doctor.exclusions[1].repo") || !strings.Contains(err.Error(), tc.msg) {
			t.Errorf("%s: esperaba %q, obtuve %v", tc.repo, tc.msg, err)
		}
	}
	for _, repo := range []string{"/srv/u", "/srv/u/**", "~/Proyectos/api", "/srv/repos/*"} {
		if _, err := loadExcl(t, vulnRule+"repo = '"+repo+"'\n"); err != nil {
			t.Errorf("%s: %v", repo, err)
		}
	}
}

// P4 del CISO: la profundidad se mide sobre el glob canónico. Un symlink cambia
// lo que significa el glob escrito, así que la regla se rechaza (código 2).
func TestExclusionsHighSeverityRepoThroughSymlinkIsRejected(t *testing.T) {
	// Depende de que /usr exista como directorio real (no un enlace) en la máquina.
	if fi, err := os.Lstat("/usr"); err != nil || !fi.IsDir() {
		t.Skip("/usr no es un directorio real en este sistema")
	}
	for _, tc := range []struct{ target, want string }{
		{"/", "too broad"},                   // ~/enlace/** es /**
		{"/usr", "at least two directories"}, // ~/enlace/** es /usr/** (profundidad 1)
	} {
		opts, dir := setup(t, "")
		if err := os.Symlink(tc.target, filepath.Join(dir, "home", "enlace")); err != nil {
			t.Skip("symlinks no disponibles:", err)
		}
		body := "config_version = 1\n" + vulnRule + "repo = '~/enlace/**'\n"
		if err := os.WriteFile(filepath.Join(dir, "cfg", "proy", "config.toml"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		opts.Now = fixedNow
		_, err := config.Load(opts)
		if !errors.Is(err, config.ErrInvalid) || !strings.Contains(err.Error(), "doctor.exclusions[1].repo") || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: esperaba ErrInvalid con %q, obtuve %v", tc.target, tc.want, err)
		}
	}
}

// El anclaje solo afecta a HighSeverityChecks: el resto de checks conserva repo relativo y poco profundo.
func TestExclusionsLowSeverityRepoNotDepthChecked(t *testing.T) {
	for _, repo := range []string{"/a", "api/**", "/srv/*/x"} {
		if _, err := loadExcl(t, rule+"check = \"deps.outdated\"\nrepo = '"+repo+"'\nreason = \"r\"\n"); err != nil {
			t.Errorf("%s: %v", repo, err)
		}
	}
}
