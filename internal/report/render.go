package report

import (
	"fmt"
	"io"
	"strings"
	"text/tabwriter"
)

func tw(w io.Writer) *tabwriter.Writer { return tabwriter.NewWriter(w, 0, 4, 2, ' ', 0) }

func orDash(s *string) string {
	if s == nil {
		return "-"
	}
	return TerminalSafe(*s)
}

func countOrDash(n *int) string {
	if n == nil {
		return "-"
	}
	return fmt.Sprint(*n)
}

func branchCell(p Repo) string {
	switch {
	case p.Branch != nil:
		return TerminalSafe(*p.Branch)
	case p.Detached:
		return "(detached " + TerminalSafe(derefOr(p.Head)) + ")"
	}
	return "-"
}

// StackInfo devuelve la longitud de la cadena de pila más larga (un PR suelto
// cuenta 1) y si hay algún ciclo. Sigue stacked_on con un conjunto de visitados
// y un tope de len(prs) pasos: un ciclo (A sobre B y B sobre A) o un dato
// incoherente no pueden colgarlo.
func StackInfo(prs []PR) (longest int, cycle bool) {
	byNumber := make(map[int]*PR, len(prs))
	for i := range prs {
		byNumber[prs[i].Number] = &prs[i]
	}
	for i := range prs {
		seen := map[int]bool{}
		n := 0
		for p := &prs[i]; p != nil && n <= len(prs); {
			if seen[p.Number] {
				cycle = true
				break
			}
			seen[p.Number] = true
			n++
			if p.StackedOn == nil {
				break
			}
			p = byNumber[*p.StackedOn]
		}
		longest = max(longest, n)
	}
	return longest, cycle
}

// prsCell: número de PRs abiertos con marca de pila ("3 stack:3", "2 cycle"),
// o la causa si no hay datos de PRs.
func prsCell(p Repo) string {
	switch p.GitHub.Status {
	case "ok":
		n := len(p.GitHub.PRs)
		longest, cycle := StackInfo(p.GitHub.PRs)
		switch {
		case cycle:
			return fmt.Sprintf("%d cycle", n)
		case longest >= 2:
			return fmt.Sprintf("%d stack:%d", n, longest)
		}
		return fmt.Sprint(n)
	case "offline", "rate_limited", "error":
		return p.GitHub.Status
	case "gh_missing":
		return "no-gh"
	case "gh_unauthenticated":
		return "no-auth"
	}
	return "-" // not_github, not_checked y valores desconocidos: sin datos
}

// baseCell: rama base del PR de la rama actual (y su número), o "-".
func baseCell(p Repo) string {
	if p.GitHub.CurrentPR == nil {
		return "-"
	}
	for _, pr := range p.GitHub.PRs {
		if pr.Number == *p.GitHub.CurrentPR {
			return fmt.Sprintf("#%d>%s", pr.Number, TerminalSafe(pr.BaseRef))
		}
	}
	return "-"
}

// hasGitError: algún error que no sea de GitHub (código gh_*): esos no
// invalidan los datos de git del repo.
func hasGitError(p Repo) bool {
	for _, e := range p.Errors {
		if !strings.HasPrefix(e.Code, "gh_") {
			return true
		}
	}
	return false
}

func dirtyCell(p Repo) string {
	if hasGitError(p) {
		return "-"
	}
	if p.Clean {
		return "clean"
	}
	return fmt.Sprintf("+%d ~%d ?%d !%d", p.Dirty.Staged, p.Dirty.Unstaged, p.Dirty.Untracked, p.Dirty.Conflicted)
}

func notesCell(p Repo) string {
	var codes []string
	for _, e := range p.Errors {
		codes = append(codes, TerminalSafe(e.Code))
	}
	return strings.Join(codes, ",")
}

// RenderStatus escribe la tabla humana de status (tabwriter, sin colores: no
// hace falta mirar NO_COLOR porque la fase 1 no emite ninguno). DIRTY resume
// staged(+) unstaged(~) untracked(?) y conflictos(!). Todo texto de terceros
// pasa por TerminalSafe.
func RenderStatus(w io.Writer, r StatusReport) error {
	if len(r.Repos) == 0 {
		_, err := fmt.Fprintln(w, "No repositories reported.")
		return err
	}
	t := tw(w)
	fmt.Fprintln(t, "REPO\tBRANCH\tUPSTREAM\tAHEAD\tBEHIND\tDIRTY\tSTASH\tPRS\tBASE\tNOTES")
	for _, p := range r.Repos {
		fmt.Fprintf(t, "%s\t%s\t%s\t%s\t%s\t%s\t%d\t%s\t%s\t%s\n", TerminalSafe(p.Path), branchCell(p),
			orDash(p.Upstream), countOrDash(p.Ahead), countOrDash(p.Behind), dirtyCell(p), p.StashCount,
			prsCell(p), baseCell(p), notesCell(p))
	}
	return t.Flush()
}

// RenderOptions son las opciones de la salida humana de doctor.
type RenderOptions struct {
	// ShowExcluded lista todos los excluidos (--show-excluded). Los de severidad
	// high o critical se listan siempre (ADR-0005 §4).
	ShowExcluded bool
}

// RenderDoctor escribe la tabla humana de doctor sin desplegar los excluidos
// de severidad baja.
func RenderDoctor(w io.Writer, r DoctorReport) error {
	return RenderDoctorOptions(w, r, RenderOptions{})
}

func isHigh(sev string) bool { return sev == "high" || sev == "critical" }

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// excludedSummary es la línea de resumen de los excluidos (siempre visible).
func excludedSummary(ex []ExcludedFinding, showAll bool) string {
	var crit, high int
	for _, e := range ex {
		switch e.Finding.Severity {
		case "critical":
			crit++
		case "high":
			high++
		}
	}
	var parts []string
	if crit > 0 {
		parts = append(parts, fmt.Sprintf("%d critical", crit))
	}
	if high > 0 {
		parts = append(parts, fmt.Sprintf("%d high", high))
	}
	line := fmt.Sprintf("%d %s excluded by configuration", len(ex), plural(len(ex), "finding", "findings"))
	if len(parts) > 0 {
		line += " (" + strings.Join(parts, ", ") + ")"
	}
	if showAll {
		return line + "."
	}
	return line + ". Use --show-excluded to list them."
}

// RenderDoctorOptions escribe la tabla humana de doctor. FIX es el fix_hint
// (texto que proy nunca ejecuta) o "-"; todo pasa por TerminalSafe, incluido
// el reason de las exclusiones (viene del fichero de configuración).
func RenderDoctorOptions(w io.Writer, r DoctorReport, o RenderOptions) error {
	switch {
	case len(r.Findings) == 0 && len(r.Excluded) == 0:
		_, err := fmt.Fprintln(w, "No findings.")
		return err
	case len(r.Findings) == 0:
		fmt.Fprintf(w, "No findings (%d excluded by configuration).\n", len(r.Excluded))
	default:
		t := tw(w)
		fmt.Fprintln(t, "SEVERITY\tCHECK\tREPO\tSUBJECT\tMESSAGE\tFIX")
		for _, f := range r.Findings {
			fmt.Fprintf(t, "%s\t%s\t%s\t%s\t%s\t%s\n", TerminalSafe(f.Severity), TerminalSafe(f.Check),
				orDash(f.Repo), TerminalSafe(f.Subject), TerminalSafe(f.Message), orDash(f.FixHint))
		}
		if err := t.Flush(); err != nil {
			return err
		}
	}
	if len(r.Excluded) == 0 {
		return nil
	}
	var shown []ExcludedFinding
	hidden := false
	for _, e := range r.Excluded {
		if o.ShowExcluded || isHigh(e.Finding.Severity) {
			shown = append(shown, e)
		} else {
			hidden = true
		}
	}
	if len(shown) > 0 {
		t := tw(w)
		fmt.Fprintln(t, "EXCLUDED")
		fmt.Fprintln(t, "SEVERITY\tCHECK\tREPO\tSUBJECT\tRULE\tREASON\tUNTIL")
		for _, e := range shown {
			f := e.Finding
			fmt.Fprintf(t, "%s\t%s\t%s\t%s\t%d\t%s\t%s\n", TerminalSafe(f.Severity), TerminalSafe(f.Check),
				orDash(f.Repo), TerminalSafe(f.Subject), e.Exclusion.Rule, TerminalSafe(e.Exclusion.Reason), orDash(e.Exclusion.Until))
		}
		if err := t.Flush(); err != nil {
			return err
		}
	}
	_, err := fmt.Fprintln(w, excludedSummary(r.Excluded, !hidden))
	return err
}

func derefOr(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
