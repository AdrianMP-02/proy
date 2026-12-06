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

// RenderDoctor escribe la tabla humana de doctor. FIX es el fix_hint (texto que
// proy nunca ejecuta) o "-"; todo pasa por TerminalSafe.
func RenderDoctor(w io.Writer, r DoctorReport) error {
	if len(r.Findings) == 0 {
		_, err := fmt.Fprintln(w, "No findings.")
		return err
	}
	t := tw(w)
	fmt.Fprintln(t, "SEVERITY\tCHECK\tREPO\tSUBJECT\tMESSAGE\tFIX")
	for _, f := range r.Findings {
		fmt.Fprintf(t, "%s\t%s\t%s\t%s\t%s\t%s\n", TerminalSafe(f.Severity), TerminalSafe(f.Check),
			orDash(f.Repo), TerminalSafe(f.Subject), TerminalSafe(f.Message), orDash(f.FixHint))
	}
	return t.Flush()
}

func derefOr(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
