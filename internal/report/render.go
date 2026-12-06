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

func dirtyCell(p Repo) string {
	if len(p.Errors) > 0 {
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
	fmt.Fprintln(t, "REPO\tBRANCH\tUPSTREAM\tAHEAD\tBEHIND\tDIRTY\tSTASH\tNOTES")
	for _, p := range r.Repos {
		fmt.Fprintf(t, "%s\t%s\t%s\t%s\t%s\t%s\t%d\t%s\n", TerminalSafe(p.Path), branchCell(p),
			orDash(p.Upstream), countOrDash(p.Ahead), countOrDash(p.Behind), dirtyCell(p), p.StashCount, notesCell(p))
	}
	return t.Flush()
}

// RenderDoctor escribe la tabla humana de doctor.
func RenderDoctor(w io.Writer, r DoctorReport) error {
	if len(r.Findings) == 0 {
		_, err := fmt.Fprintln(w, "No findings.")
		return err
	}
	t := tw(w)
	fmt.Fprintln(t, "SEVERITY\tCHECK\tREPO\tSUBJECT\tMESSAGE")
	for _, f := range r.Findings {
		fmt.Fprintf(t, "%s\t%s\t%s\t%s\t%s\n", TerminalSafe(f.Severity), TerminalSafe(f.Check),
			orDash(f.Repo), TerminalSafe(f.Subject), TerminalSafe(f.Message))
	}
	return t.Flush()
}

func derefOr(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
