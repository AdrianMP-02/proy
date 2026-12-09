package doctor

import (
	"fmt"
	"sort"
	"strings"

	"github.com/bmatcuk/doublestar/v4"

	"github.com/AdrianMP-02/proy/internal/exclrule"
	"github.com/AdrianMP-02/proy/internal/report"
)

// Exclusion es una regla vigente de [[doctor.exclusions]] (ADR-0005 §2). Es un
// tipo propio para no acoplar doctor a config; la CLI lo rellena.
type Exclusion struct {
	Index   int // posición en el fichero, base 1 (la asigna config)
	Check   string
	Repo    string // glob de ruta canónica; "" = todos
	Subject string // glob con "/" no separador; "" = cualquiera
	Reason  string
	Until   *string // "YYYY-MM-DD" (UTC, inclusive) o nil
}

// matchSubject compara un glob de subject con un subject. "/" no es separador:
// se sustituye por U+0000 en AMBOS lados, así que `*` y `**` casan también las
// barras (ADR-0005 §1). Un patrón o un subject que ya lleve U+0000 nunca casa:
// U+0000 está reservado a esta sustitución.
func matchSubject(pattern, subject string) bool {
	if strings.ContainsRune(pattern, 0) || strings.ContainsRune(subject, 0) {
		return false
	}
	neutralize := exclrule.NeutralizeSlash
	if exclrule.StrictSubject(pattern) {
		// B1: en reglas estrictas `*` no cruza tokens (U+0020), para que la versión
		// no pueda absorber el aviso y casar un lockfile con otro aviso dentro.
		neutralize = exclrule.NeutralizeSubject
	}
	ok, err := doublestar.Match(neutralize(pattern), neutralize(subject))
	return err == nil && ok
}

func (r Exclusion) matches(f report.Finding, canonicalByPath map[string]string) bool {
	if r.Check != f.Check {
		return false
	}
	if r.Repo != "" {
		if f.Repo == nil {
			return false
		}
		canon, ok := canonicalByPath[*f.Repo]
		if !ok {
			canon = *f.Repo
		}
		if m, err := doublestar.PathMatch(r.Repo, canon); err != nil || !m {
			return false
		}
	}
	return r.Subject == "" || matchSubject(r.Subject, f.Subject)
}

// strict es el control de ejecución de ADR-0005 §5.4: una regla puede excluir
// un hallazgo high/critical solo si lleva subject estricto y until.
func (r Exclusion) strict() bool {
	return r.Subject != "" && exclrule.StrictSubject(r.Subject) && r.Until != nil
}

func isHighSeverity(sev string) bool { return sev == SevHigh || sev == SevCritical }

// applyExclusions separa los hallazgos retirados por reglas vigentes de los que
// se quedan. Es pura. canonicalByPath traduce finding.Repo (ruta del repo) a su
// ruta canónica, contra la que casa `repo`.
//
//   - Todos los campos presentes de una regla deben casar (AND).
//   - Si casan varias reglas, se registra la de menor índice (para high/critical,
//     la primera ESTRICTA; ADR-0005 §5.4).
//   - Un hallazgo high/critical que casa solo con reglas no estrictas se queda en
//     kept y se emite un aviso por cada regla que casó.
//   - used marca toda regla que casó con algún hallazgo (también las rechazadas
//     por §5.4, que ya tienen su aviso), para el aviso «matched no finding».
//
// kept conserva el orden de entrada; el llamador ordena ambas listas.
func applyExclusions(findings []report.Finding, canonicalByPath map[string]string, rules []Exclusion) (kept []report.Finding, excluded []report.ExcludedFinding, used map[int]bool, warnings []string) {
	kept = []report.Finding{}
	excluded = []report.ExcludedFinding{}
	used = map[int]bool{}
	ordered := append([]Exclusion(nil), rules...)
	sort.SliceStable(ordered, func(i, j int) bool { return ordered[i].Index < ordered[j].Index })

	for _, f := range findings {
		var matched []Exclusion
		for _, r := range ordered {
			if r.matches(f, canonicalByPath) {
				matched = append(matched, r)
				used[r.Index] = true
			}
		}
		if len(matched) == 0 {
			kept = append(kept, f)
			continue
		}
		winner := &matched[0]
		if isHighSeverity(f.Severity) {
			winner = nil
			for i := range matched {
				if matched[i].strict() {
					winner = &matched[i]
					break
				}
			}
		}
		if winner == nil {
			for _, r := range matched {
				warnings = append(warnings, fmt.Sprintf("warning: exclusion #%d cannot exclude high/critical finding %s: rule lacks subject/until", r.Index, f.ID))
			}
			kept = append(kept, f)
			continue
		}
		excluded = append(excluded, report.ExcludedFinding{
			Finding:   f,
			Exclusion: report.Exclusion{Rule: winner.Index, Reason: winner.Reason, Until: winner.Until},
		})
	}
	return kept, excluded, used, warnings
}

// sortExcluded ordena los excluidos con el mismo criterio que sortFindings.
func sortExcluded(ex []report.ExcludedFinding) {
	sort.SliceStable(ex, func(i, j int) bool { return findingLess(ex[i].Finding, ex[j].Finding) })
}
