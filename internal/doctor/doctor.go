// Package doctor ejecuta los checks de `proy doctor` (ADR-0002 §4) y construye
// checks_run, summary y findings en orden determinista.
//
// Todo es de solo lectura: git y gh se invocan a través de runner.Runner (lista
// blanca) y los fix_hint son texto que proy NUNCA ejecuta (ADR-0003 T13).
package doctor

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/AdrianMP-02/proy/internal/deps"
	"github.com/AdrianMP-02/proy/internal/ghx"
	"github.com/AdrianMP-02/proy/internal/gitx"
	"github.com/AdrianMP-02/proy/internal/report"
	"github.com/AdrianMP-02/proy/internal/runner"
)

// Identificadores de check (ADR-0002 §4).
const (
	CheckBroadScopes = "gh.auth.broad_scopes"
	CheckOrphan      = "git.branch.orphan"
	CheckMergedAlive = "git.branch.merged_pr_alive"
	CheckOutdated    = "deps.outdated"
	CheckVulnerable  = "deps.vulnerable"
)

// Estados de checks_run[].status.
const (
	StatusRan     = "ran"
	StatusSkipped = "skipped"
	StatusError   = "error"
)

// Severidades, de menor a mayor.
const (
	SevInfo     = "info"
	SevLow      = "low"
	SevMedium   = "medium"
	SevHigh     = "high"
	SevCritical = "critical"
)

var severityRank = map[string]int{SevInfo: 1, SevLow: 2, SevMedium: 3, SevHigh: 4, SevCritical: 5}

// AtLeast indica si sev alcanza el umbral de --fail-on. "none" (o un umbral
// desconocido) no se alcanza nunca.
func AtLeast(sev, threshold string) bool {
	t, ok := severityRank[threshold]
	return ok && severityRank[sev] >= t
}

// Orden de ejecución y de checks_run (el de ADR-0002 §4: los globales primero).
var checkOrder = []string{CheckBroadScopes, CheckOrphan, CheckMergedAlive, CheckOutdated, CheckVulnerable}

// Outcome es el resultado de un check sobre todos los repos.
type Outcome struct {
	Status   string
	Reason   string // vacío = null
	Findings []report.Finding
}

// Check es un check del doctor.
type Check interface {
	ID() string
	Run(ctx context.Context, env *Env) Outcome
}

// Env es lo que ven los checks.
type Env struct {
	Repos          []*RepoEnv
	Runner         runner.Runner
	GH             *ghx.Client
	Offline        bool
	GitHubDisabled bool
	LongLived      []string
	Deps           DepsOptions
	deps           *deps.Engine
}

// RepoEnv es un repo del informe status más sus datos de git/gh, cargados una
// sola vez y compartidos por los checks de ramas.
type RepoEnv struct {
	Repo report.Repo
	// Canonical es la ruta canónica (symlinks resueltos); solo entra en el id.
	Canonical string

	once   sync.Once
	data   repoData
	loaded bool
	env    *Env
}

type repoData struct {
	refs   gitx.Refs
	def    string // rama por defecto ("" si no se conoce)
	merged ghx.Result
	err    error // fallo de git al leer las ramas
}

// Data carga (una vez) las ramas del repo y, si gh funcionó, sus PRs fusionados.
func (r *RepoEnv) Data(ctx context.Context) *repoData {
	r.once.Do(func() { r.data = r.load(ctx) })
	return &r.data
}

func (r *RepoEnv) load(ctx context.Context) repoData {
	r.loaded = true
	var d repoData
	rn, dir := r.env.Runner, r.Repo.Path
	if d.refs, d.err = gitx.ListRefs(ctx, rn, dir); d.err != nil {
		return d
	}
	if d.def, d.err = gitx.DefaultBranch(ctx, rn, dir); d.err != nil {
		return d
	}
	if d.def == "" { // sin origin/HEAD: main o master si existen
		for _, c := range []string{"main", "master"} {
			if findHead(d.refs, c) != nil {
				d.def = c
				break
			}
		}
	}
	if r.Repo.GitHub.Status == ghx.StatusOK {
		d.merged = r.env.GH.MergedPullRequests(ctx, r.Repo.Remote)
	}
	return d
}

// Options configura Run.
type Options struct {
	Runner runner.Runner
	// GH es el cliente (con caché) compartido con status.
	GH                *ghx.Client
	Offline           bool
	GitHubDisabled    bool
	LongLivedBranches []string
	// Checks son los checks activados ([doctor].checks); vacío = ninguno.
	Checks []string
	// Concurrency: repos cargados en paralelo (0 = 4).
	Concurrency int
	// Deps configura deps.outdated y deps.vulnerable.
	Deps DepsOptions
	// Exclusions son las reglas VIGENTES de [[doctor.exclusions]] (la CLI
	// descarta las caducadas); vacío = no se excluye nada (ADR-0005 §2).
	Exclusions []Exclusion
}

// Result es todo lo que doctor aporta al informe.
type Result struct {
	Repos     []report.DoctorRepo
	ChecksRun []report.CheckRun
	Summary   report.Summary
	Findings  []report.Finding
	// Excluded son los hallazgos retirados de Findings por una exclusión vigente.
	Excluded []report.ExcludedFinding
	// UsedRules son los índices (base 1) de las reglas que casaron con algún hallazgo.
	UsedRules map[int]bool
	// Warnings son avisos del control de ejecución de ADR-0005 §5.4 (ya con su
	// prefijo "warning:"); la CLI los escribe en stderr.
	Warnings []string
}

// HasCheckError indica si algún check terminó en error (código de salida 3).
func (r Result) HasCheckError() bool {
	for _, c := range r.ChecksRun {
		if c.Status == StatusError {
			return true
		}
	}
	return false
}

// Run ejecuta los checks activados sobre los repos de status. Solo la
// cancelación del contexto devuelve error.
func Run(ctx context.Context, repos []report.Repo, opts Options) (Result, error) {
	env := &Env{
		Runner: opts.Runner, GH: opts.GH, Offline: opts.Offline,
		GitHubDisabled: opts.GitHubDisabled, LongLived: opts.LongLivedBranches, Deps: opts.Deps,
	}
	res := Result{
		Repos: make([]report.DoctorRepo, len(repos)), ChecksRun: []report.CheckRun{}, Findings: []report.Finding{},
		Excluded: []report.ExcludedFinding{}, UsedRules: map[int]bool{},
	}
	for i, rp := range repos {
		canon := rp.Path
		if real, err := filepath.EvalSymlinks(rp.Path); err == nil {
			canon = real
		}
		env.Repos = append(env.Repos, &RepoEnv{Repo: rp, Canonical: canon, env: env})
		res.Repos[i] = report.DoctorRepo{Path: rp.Path, Name: rp.Name, Errors: append([]report.RepoError{}, rp.Errors...)}
	}

	enabled := map[string]bool{}
	for _, c := range opts.Checks {
		enabled[c] = true
	}
	checks := map[string]Check{
		CheckBroadScopes: scopesCheck{}, CheckOrphan: orphanCheck{}, CheckMergedAlive: mergedAliveCheck{},
		CheckOutdated: outdatedCheck{}, CheckVulnerable: vulnerableCheck{},
	}
	if enabled[CheckOrphan] || enabled[CheckMergedAlive] {
		preload(ctx, env, opts.Concurrency)
	}
	for _, id := range checkOrder {
		if !enabled[id] {
			continue
		}
		if err := ctx.Err(); err != nil {
			return Result{}, err
		}
		out := checks[id].Run(ctx, env)
		run := report.CheckRun{Check: id, Status: out.Status}
		if out.Reason != "" {
			r := out.Reason
			run.Reason = &r
		}
		res.ChecksRun = append(res.ChecksRun, run)
		res.Findings = append(res.Findings, out.Findings...)
	}
	// Errores nuevos de gh descubiertos al pedir los PRs fusionados.
	for i, re := range env.Repos {
		if re.loaded && re.data.merged.Err != nil {
			res.Repos[i].Errors = append(res.Repos[i].Errors, *re.data.merged.Err)
		}
	}
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	canonical := make(map[string]string, len(env.Repos))
	for _, re := range env.Repos {
		canonical[re.Repo.Path] = re.Canonical
	}
	res.Findings, res.Excluded, res.UsedRules, res.Warnings = applyExclusions(res.Findings, canonical, opts.Exclusions)
	sortFindings(res.Findings)
	sortExcluded(res.Excluded)
	res.Summary = summarize(res.Findings)
	return res, nil
}

// preload carga los datos de los repos con concurrencia acotada.
func preload(ctx context.Context, env *Env, workers int) {
	if workers <= 0 || workers > 8 {
		workers = 4
	}
	idx := make(chan int)
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range idx {
				if ctx.Err() == nil && eligibleForGit(env.Repos[i].Repo) {
					env.Repos[i].Data(ctx)
				}
			}
		}()
	}
	for i := range env.Repos {
		idx <- i
	}
	close(idx)
	wg.Wait()
}

// eligibleForGit: el repo se leyó bien con git (los errores gh_* no cuentan).
func eligibleForGit(r report.Repo) bool {
	for _, e := range r.Errors {
		if !ghx.IsErrorCode(e.Code) {
			return false
		}
	}
	return true
}

func summarize(fs []report.Finding) report.Summary {
	s := report.Summary{Total: len(fs)}
	for _, f := range fs {
		switch f.Severity {
		case SevCritical:
			s.BySeverity.Critical++
		case SevHigh:
			s.BySeverity.High++
		case SevMedium:
			s.BySeverity.Medium++
		case SevLow:
			s.BySeverity.Low++
		case SevInfo:
			s.BySeverity.Info++
		}
	}
	return s
}

// sortFindings: severidad descendente, luego repo (los globales primero), check
// y subject; el id desempata. Es total, así que la salida es determinista.
// El orden por repo usa la ruta ABSOLUTA (finding.Repo) tal como está antes del
// saneado de salida: SanitizeAll sustituye después $HOME por "~", y eso puede
// hacer que lo mostrado no quede en orden alfabético estricto.
func sortFindings(fs []report.Finding) {
	sort.SliceStable(fs, func(i, j int) bool { return findingLess(fs[i], fs[j]) })
}

func findingLess(a, b report.Finding) bool {
	repo := func(f report.Finding) string {
		if f.Repo == nil {
			return ""
		}
		return *f.Repo
	}
	if ra, rb := severityRank[a.Severity], severityRank[b.Severity]; ra != rb {
		return ra > rb
	}
	if ra, rb := repo(a), repo(b); ra != rb {
		return ra < rb
	}
	if a.Check != b.Check {
		return a.Check < b.Check
	}
	if a.Subject != b.Subject {
		return a.Subject < b.Subject
	}
	return a.ID < b.ID
}

// FindingID es el id estable de un hallazgo (ADR-0002 §4): sha256 truncado a 12
// hex de check + ruta canónica del repo + subject. La ruta canónica solo entra
// en el hash; nunca se emite. canonical es "" en los checks globales.
func FindingID(check, canonical, subject string) string {
	h := sha256.New()
	for _, part := range []string{check, canonical, subject} {
		fmt.Fprintf(h, "%d:%s\x00", len(part), part) // longitud + dato: sin ambigüedad entre campos
	}
	return hex.EncodeToString(h.Sum(nil))[:12]
}

func newFinding(check, canonical string, repo *string, subject, severity, message string, evidence map[string]any, hint *string) report.Finding {
	return report.Finding{
		ID: FindingID(check, canonical, subject), Check: check, Severity: severity, Repo: repo,
		Subject: report.TerminalSafe(subject), Message: report.TerminalSafe(message), Evidence: evidence, FixHint: hint,
	}
}

// aggregate resume los resultados por repo de un check en un único Outcome.
// Errores > 0: error; algún repo comprobado: ran (con la nota de los omitidos);
// todos omitidos: skipped. Sin repos, el check se considera ejecutado.
type aggregate struct {
	ran, skipped, errored int
	skipReasons           []string
	errReasons            []string
	findings              []report.Finding
}

func (a *aggregate) skip(reason string) {
	a.skipped++
	a.skipReasons = appendUnique(a.skipReasons, reason)
}

func (a *aggregate) fail(reason string) {
	a.errored++
	a.errReasons = appendUnique(a.errReasons, reason)
}

func appendUnique(list []string, s string) []string {
	for _, x := range list {
		if x == s {
			return list
		}
	}
	list = append(list, s)
	sort.Strings(list)
	return list
}

func (a *aggregate) outcome() Outcome {
	out := Outcome{Findings: a.findings}
	switch {
	case a.errored > 0:
		out.Status = StatusError
		out.Reason = fmt.Sprintf("failed in %d repo(s): %s", a.errored, strings.Join(a.errReasons, "; "))
	case a.ran == 0 && a.skipped > 0:
		out.Status = StatusSkipped
		out.Reason = strings.Join(a.skipReasons, "; ")
	default:
		out.Status = StatusRan
		if a.skipped > 0 {
			out.Reason = fmt.Sprintf("skipped in %d repo(s): %s", a.skipped, strings.Join(a.skipReasons, "; "))
		}
	}
	return out
}
