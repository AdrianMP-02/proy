package report

import (
	"fmt"
	"io"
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

// RenderStatus escribe la tabla humana de status (tabwriter, sin colores).
// Todo texto de terceros pasa por TerminalSafe.
func RenderStatus(w io.Writer, r StatusReport) error {
	if len(r.Repos) == 0 {
		_, err := fmt.Fprintln(w, "No repositories reported.")
		return err
	}
	t := tw(w)
	fmt.Fprintln(t, "REPO\tBRANCH\tUPSTREAM\tAHEAD\tBEHIND\tDIRTY\tSTASH")
	for _, p := range r.Repos {
		dirty := p.Dirty.Staged + p.Dirty.Unstaged + p.Dirty.Untracked + p.Dirty.Conflicted
		fmt.Fprintf(t, "%s\t%s\t%s\t%s\t%s\t%d\t%d\n", TerminalSafe(p.Path), orDash(p.Branch),
			orDash(p.Upstream), countOrDash(p.Ahead), countOrDash(p.Behind), dirty, p.StashCount)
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
