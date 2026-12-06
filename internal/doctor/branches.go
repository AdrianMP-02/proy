package doctor

import (
	"context"
	"fmt"
	"strings"

	"github.com/AdrianMP-02/proy/internal/ghx"
	"github.com/AdrianMP-02/proy/internal/gitx"
	"github.com/AdrianMP-02/proy/internal/report"
)

func findHead(refs gitx.Refs, name string) *gitx.Branch {
	for i := range refs.Heads {
		if refs.Heads[i].Name == name {
			return &refs.Heads[i]
		}
	}
	return nil
}

// prData decide si los PRs del repo son utilizables. needComplete exige que las
// listas de PRs abiertos y fusionados estén completas (orphan: una lista
// truncada podría esconder el PR de una rama o la base de una pila). Devuelve
// el motivo por el que no se puede comprobar el repo, o "".
func prData(ctx context.Context, r *RepoEnv, needComplete bool) string {
	repo := r.Repo
	if !eligibleForGit(repo) {
		return "repository could not be read"
	}
	switch repo.GitHub.Status {
	case ghx.StatusOK:
	case ghx.StatusNotGitHub:
		return "no GitHub remote: pull requests cannot be checked"
	case ghx.StatusNotChecked:
		return "GitHub integration disabled"
	case ghx.StatusOffline:
		return "GitHub not queried (offline)"
	default:
		return "pull request data unavailable (github.status " + report.TerminalSafe(repo.GitHub.Status) + ")"
	}
	d := r.Data(ctx)
	if d.err != nil {
		return "" // lo gestiona el check como error de git
	}
	if d.merged.Status != ghx.StatusOK {
		return "merged pull request data unavailable (" + d.merged.Status + ")"
	}
	// Una lista ABIERTA incompleta (gh_truncated, gh_malformed parcial...) puede
	// esconder la base de una pila o la cabeza de un PR abierto: siempre se omite
	// el repo, en orphan y en merged_pr_alive.
	for _, e := range repo.Errors {
		if ghx.IsErrorCode(e.Code) {
			return "pull request list incomplete (" + e.Code + ")"
		}
	}
	// La lista FUSIONADA incompleta solo puede hacer perder hallazgos a
	// merged_pr_alive, pero en orphan podría ocultar el PR de una rama.
	if needComplete && d.merged.Err != nil {
		return "merged pull request list incomplete (" + d.merged.Err.Code + ")"
	}
	return ""
}

// branchSkipped: ramas que ningún check de ramas examina: la rama por defecto
// (según origin/HEAD, o main/master) y las de larga vida ([github].long_lived_branches).
func branchSkipped(env *Env, d *repoData, name string) bool {
	return name == d.def || ghx.IsLongLived(name, env.LongLived)
}

// prIndex resume los PRs de un repo para decidir sobre una rama.
type prIndex struct {
	open      []report.PR
	merged    []report.PR
	openBases map[string]bool // base_ref de PRs abiertos
	openHeads map[string]bool
	anyHeads  map[string]bool // head_ref de PRs en cualquier estado consultado
}

func indexPRs(r *RepoEnv, d *repoData) prIndex {
	ix := prIndex{open: r.Repo.GitHub.PRs, merged: d.merged.PRs, openBases: map[string]bool{}, openHeads: map[string]bool{}, anyHeads: map[string]bool{}}
	for _, p := range ix.open {
		ix.openBases[p.BaseRef] = true // la base vive en este repo aunque el PR venga de un fork
		if p.CrossRepo {
			continue // la cabeza de un PR de fork es una rama de otro repo
		}
		ix.openHeads[p.HeadRef] = true
		ix.anyHeads[p.HeadRef] = true
	}
	for _, p := range ix.merged {
		if !p.CrossRepo {
			ix.anyHeads[p.HeadRef] = true
		}
	}
	return ix
}

// lastMerged devuelve el PR fusionado más reciente (mergedAt, luego número) del
// mismo repo cuya rama de cabeza es head. Un PR de un fork no cuenta: su rama
// vive en otro repo.
func (ix prIndex) lastMerged(head string) *report.PR {
	var best *report.PR
	for i := range ix.merged {
		p := &ix.merged[i]
		if p.CrossRepo || p.HeadRef != head {
			continue
		}
		if best == nil || p.MergedAt > best.MergedAt || (p.MergedAt == best.MergedAt && p.Number > best.Number) {
			best = p
		}
	}
	return best
}

func gitFail(a *aggregate, err error) {
	a.fail("git failed or produced unexpected output")
	_ = err // el detalle (rutas, stderr) no entra en el informe
}

// ---- git.branch.orphan ----

type orphanCheck struct{}

func (orphanCheck) ID() string { return CheckOrphan }

// Run aplica la regla de ADR-0002 §4: rama local sin upstream (o con upstream
// [gone]), sin PR en ningún estado consultado (abierto o fusionado) y que no es
// base_ref de ningún PR abierto. Excluye la rama por defecto y las de larga
// vida. Sin datos completos de PRs el repo se omite: sin ellos no se puede
// descartar una pila, y el requisito es cero falsos positivos.
//
// Límite: gh solo se consulta con --state open|merged (ADR-0003 T21), así que
// un PR cerrado sin fusionar no cuenta como PR asociado.
func (orphanCheck) Run(ctx context.Context, env *Env) Outcome {
	var agg aggregate
	for _, r := range env.Repos {
		if reason := prData(ctx, r, true); reason != "" {
			agg.skip(reason)
			continue
		}
		d := r.Data(ctx)
		if d.err != nil {
			gitFail(&agg, d.err)
			continue
		}
		ix := indexPRs(r, d)
		repo := r.Repo.Path
		failed := false
		var found []report.Finding
		for _, b := range d.refs.Heads {
			if branchSkipped(env, d, b.Name) || (b.Upstream != "" && !b.Gone) {
				continue
			}
			clean := ghx.CleanRef(b.Name)
			if ix.anyHeads[clean] || ix.openBases[clean] {
				continue
			}
			reason := "no_upstream"
			msg := fmt.Sprintf("Local branch '%s' has no upstream and no pull request", b.Name)
			if b.Gone {
				reason = "upstream_gone"
				msg = fmt.Sprintf("Local branch '%s' has a deleted upstream and no pull request", b.Name)
			}
			merged := false
			if oid := defaultOID(d); oid != "" {
				var err error
				if merged, err = gitx.IsAncestor(ctx, env.Runner, r.Repo.Path, b.OID, oid); err != nil {
					gitFail(&agg, err)
					failed = true
					break
				}
			}
			rp := repo
			found = append(found, newFinding(CheckOrphan, r.Canonical, &rp, b.Name, SevLow, msg,
				map[string]any{"reason": reason, "merged_into_default": merged}, nil))
		}
		if failed {
			continue
		}
		agg.ran++
		agg.findings = append(agg.findings, found...)
	}
	return agg.outcome()
}

func defaultOID(d *repoData) string {
	if d.def == "" {
		return ""
	}
	if oid, ok := d.refs.Remotes["origin/"+d.def]; ok {
		return oid
	}
	if b := findHead(d.refs, d.def); b != nil {
		return b.OID
	}
	return ""
}

// ---- git.branch.merged_pr_alive ----

type mergedAliveCheck struct{}

func (mergedAliveCheck) ID() string { return CheckMergedAlive }

// Run: rama local cuyo nombre es head_ref de un PR fusionado del mismo repo y
// que no es base_ref de un PR abierto (ni cabeza de uno: la rama se reutiliza).
// Funciona con merge commit, squash y rebase. Si la rama local tiene commits
// que el PR fusionado no incluía, sube a medium y no hay fix_hint.
func (mergedAliveCheck) Run(ctx context.Context, env *Env) Outcome {
	var agg aggregate
	for _, r := range env.Repos {
		if reason := prData(ctx, r, false); reason != "" {
			agg.skip(reason)
			continue
		}
		d := r.Data(ctx)
		if d.err != nil {
			gitFail(&agg, d.err)
			continue
		}
		ix := indexPRs(r, d)
		var found []report.Finding
		failed := false
		for _, b := range d.refs.Heads {
			clean := ghx.CleanRef(b.Name)
			if branchSkipped(env, d, b.Name) || ix.openBases[clean] || ix.openHeads[clean] {
				continue
			}
			pr := ix.lastMerged(clean)
			if pr == nil {
				continue
			}
			ahead, err := localAhead(ctx, env, r, d, b, pr)
			if err != nil {
				gitFail(&agg, err)
				failed = true
				break
			}
			sev, hint := SevLow, BranchDeleteHint(b.Name)
			msg := fmt.Sprintf("PR #%d was merged but local branch '%s' still exists", pr.Number, b.Name)
			if ahead {
				sev, hint = SevMedium, nil // no sugerir borrar trabajo
				msg = fmt.Sprintf("PR #%d was merged but local branch '%s' still exists and has commits after the merge", pr.Number, b.Name)
			}
			rp := r.Repo.Path
			found = append(found, newFinding(CheckMergedAlive, r.Canonical, &rp, b.Name, sev, msg,
				map[string]any{"pr_number": pr.Number, "merged_at": pr.MergedAt, "local_ahead_of_merge": ahead}, hint))
		}
		if failed {
			continue
		}
		agg.ran++
		agg.findings = append(agg.findings, found...)
	}
	return agg.outcome()
}

// localAhead decide si la rama local tiene commits que el PR fusionado no
// incluía: su tip no es el head del PR (squash y rebase: headRefOid), ni su
// ancestro (merge commit y ramas avanzadas), ni ancestro de la base. Si git no
// puede decidirlo (p. ej. el objeto headRefOid no existe en local), se asume
// que hay trabajo: es la respuesta segura (medium, sin fix_hint).
func localAhead(ctx context.Context, env *Env, r *RepoEnv, d *repoData, b gitx.Branch, pr *report.PR) (bool, error) {
	if b.OID == pr.HeadOID {
		return false, nil
	}
	targets := []string{pr.HeadOID}
	if oid, ok := d.refs.Remotes["origin/"+pr.BaseRef]; ok {
		targets = append(targets, oid)
	}
	if bb := findHead(d.refs, pr.BaseRef); bb != nil {
		targets = append(targets, bb.OID)
	}
	for _, t := range targets {
		anc, err := gitx.IsAncestor(ctx, env.Runner, r.Repo.Path, b.OID, strings.ToLower(t))
		if err != nil {
			return false, err
		}
		if anc {
			return false, nil
		}
	}
	return true, nil
}
