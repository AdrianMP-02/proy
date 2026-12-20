package config

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/pelletier/go-toml/v2"

	"github.com/AdrianMP-02/proy/internal/exclrule"
)

// Límites de [[doctor.exclusions]] (ADR-0005 §1).
const (
	maxExclusions   = 200
	maxGlobLen      = 255
	maxReasonRunes  = 200
	exclusionsTable = "doctor.exclusions"
)

// rawExclusion es una regla tal como la decodifica TOML. Los campos opcionales
// son punteros para distinguir «ausente» de «vacío» (una cadena vacía es error).
// Until se decodifica a any: *toml.LocalDate implementa TextUnmarshaler y
// aceptaría en silencio una cadena entre comillas (ADR-0005 §1).
type rawExclusion struct {
	Check   string  `toml:"check"`
	Repo    *string `toml:"repo"`
	Subject *string `toml:"subject"`
	Reason  string  `toml:"reason"`
	Until   any     `toml:"until"`
}

// Exclusion es una regla de [[doctor.exclusions]] ya validada.
type Exclusion struct {
	// Index es la posición de la regla en el fichero, en orden de aparición,
	// empezando en 1. Es el número que ven JSON, stderr y la tabla EXCLUDED.
	Index int
	Check string
	// Repo es un glob de ruta ya canonicalizado ("" = todos los repos).
	Repo string
	// Subject es un glob con "/" no separador ("" = cualquier subject).
	Subject string
	Reason  string
	// Until es el último día de vigencia, inclusive y en UTC (nil = sin caducidad).
	Until *toml.LocalDate
}

// UntilTime devuelve Until como instante UTC a las 00:00:00 (la regla es
// vigente mientras la fecha UTC de hoy no la supere). ok es false si Until es nil.
func (e Exclusion) UntilTime() (t time.Time, ok bool) {
	if e.Until == nil {
		return time.Time{}, false
	}
	return e.Until.AsTime(time.UTC), true
}

// UntilString devuelve Until como "YYYY-MM-DD" o nil.
func (e Exclusion) UntilString() *string {
	if e.Until == nil {
		return nil
	}
	s := e.Until.String()
	return &s
}

func isGlobalCheck(check string) bool { return strings.HasPrefix(check, "gh.auth.") }

func (c *Config) normalizeExclusions(now time.Time, repoGlob func(string) (string, error)) error {
	raw := c.Doctor.RawExclusions
	c.Doctor.Exclusions = nil
	if len(raw) > maxExclusions {
		return invalid("%s takes at most %d rules", exclusionsTable, maxExclusions)
	}
	n := now.UTC()
	today := time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, time.UTC)
	horizon := today.AddDate(0, 0, exclrule.MaxUntilDays)

	out := make([]Exclusion, 0, len(raw))
	for i, r := range raw {
		k := i + 1
		fail := func(key, format string, a ...any) error {
			return invalid("%s[%d].%s: %s", exclusionsTable, k, key, fmt.Sprintf(format, a...))
		}
		e := Exclusion{Index: k, Check: r.Check}
		if !oneOf(r.Check, KnownChecks) {
			return fail("check", "must be exactly one of the known checks (no wildcards)")
		}

		reason := strings.TrimSpace(r.Reason)
		if rn := utf8.RuneCountInString(reason); rn < 1 || rn > maxReasonRunes || hasControl(reason) {
			return fail("reason", "required: 1 to %d characters, no control characters", maxReasonRunes)
		}
		e.Reason = reason

		if r.Repo != nil {
			g := *r.Repo
			if g == "" || utf8.RuneCountInString(g) > maxGlobLen || hasControl(g) {
				return fail("repo", "must be 1 to %d characters without control characters; omit the key to match every repository", maxGlobLen)
			}
			if isGlobalCheck(r.Check) {
				return fail("repo", "%s is a global check (no repository): the rule would never match", r.Check)
			}
			canon, err := repoGlob(g)
			if err != nil {
				return fail("repo", "invalid glob")
			}
			e.Repo = canon
		}
		if r.Subject != nil {
			if !exclrule.ValidSubjectPattern(*r.Subject) {
				return fail("subject", "must be a valid glob of 1 to %d characters without control characters; omit the key to match any subject", maxGlobLen)
			}
			e.Subject = *r.Subject
		}

		if r.Until != nil {
			d, ok := r.Until.(toml.LocalDate)
			if !ok {
				return fail("until", "must be a TOML local date such as 2027-01-09 (no quotes, no time, no offset)")
			}
			if t := d.AsTime(time.UTC); t.Year() != d.Year || int(t.Month()) != d.Month || t.Day() != d.Day {
				return fail("until", "not a real calendar date")
			}
			e.Until = &d
		}

		if exclrule.IsHighSeverityCheck(r.Check) {
			if e.Repo == "" {
				return fail("repo", "required for %s (a vulnerability cannot be accepted for every repository)", r.Check)
			}
			if !exclrule.RepoRawClean(*r.Repo) {
				return fail("repo", "for %s the path must not contain empty, \".\" or \"..\" components (nor a trailing slash)", r.Check)
			}
			if !exclrule.RepoGlobAnchored(*r.Repo) || !exclrule.RepoGlobAnchored(e.Repo) {
				return fail("repo", "too broad for %s: it matches every path; give at least one literal path component", r.Check)
			}
			if !exclrule.RepoAbsolutePrefix(*r.Repo) || exclrule.RepoLiteralDepth(e.Repo) < 2 {
				return fail("repo", "must start with an absolute prefix of at least two directories (\"/\" or \"~/\", then two literal components such as /home/u) for %s", r.Check)
			}
			if e.Subject == "" {
				return fail("subject", "required for %s", r.Check)
			}
			if !exclrule.StrictSubject(e.Subject) {
				return invalid("exclusion #%d: subject must contain a literal advisory id (%s[%d].subject)", k, exclusionsTable, k)
			}
		}
		if exclrule.RequiresUntil(r.Check) {
			if e.Until == nil {
				return fail("until", "required for %s", r.Check)
			}
			if e.Until.AsTime(time.UTC).After(horizon) {
				return fail("until", "at most %d days after today (UTC) for %s", exclrule.MaxUntilDays, r.Check)
			}
		}
		out = append(out, e)
	}
	c.Doctor.Exclusions = out
	return nil
}
