// Package ghx consulta los PRs abiertos de un repo con `gh` (hito 3).
//
// Solo construye UNA invocación (ADR-0003 T21):
//
//	gh pr list -R <host>/<owner>/<repo> --state open --json <campos fijos> --limit <n>
//
// siempre a través de runner.Runner, que la valida contra la lista blanca,
// la ejecuta desde un directorio neutral (T03) y limita su salida (T11). Todo
// lo que devuelve GitHub (títulos, ramas, URLs) es texto no confiable: aquí se
// sanea antes de entrar en el informe (T16).
//
// Hay una caché en memoria por ejecución: un `gh pr list` por owner/repo
// aunque varias rutas locales apunten al mismo repo, y aunque la consulta falle.
package ghx

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/bmatcuk/doublestar/v4"

	"github.com/AdrianMP-02/proy/internal/report"
	"github.com/AdrianMP-02/proy/internal/runner"
)

// Valores de github.status.
const (
	StatusOK                = "ok"
	StatusNotGitHub         = "not_github"
	StatusGHMissing         = "gh_missing"
	StatusGHUnauthenticated = "gh_unauthenticated"
	StatusOffline           = "offline"
	StatusRateLimited       = "rate_limited"
	StatusError             = "error"
	StatusNotChecked        = "not_checked"
)

// Códigos de RepoError de GitHub: todos llevan el prefijo "gh_" (IsErrorCode).
const (
	CodeMissing         = "gh_missing"
	CodeUnauthenticated = "gh_unauthenticated"
	CodeRateLimited     = "gh_rate_limited"
	CodeNetwork         = "gh_network"
	CodeTimeout         = "gh_timeout"
	CodeOutputLimit     = "gh_output_limit"
	CodeMalformed       = "gh_malformed"
	CodeTruncated       = "gh_truncated"
	CodeError           = "gh_error"
)

// IsErrorCode indica si code es un error de la consulta a GitHub (no de git).
func IsErrorCode(code string) bool { return strings.HasPrefix(code, "gh_") }

// Límites.
const (
	// PRLimit es el --limit de `gh pr list`. Si hay más PRs abiertos, la lista
	// (y la detección de pilas) queda incompleta; se avisa con un error (CodeTruncated).
	PRLimit = 200
	// MergedLimit es el --limit de la consulta de PRs fusionados (doctor).
	MergedLimit = 1000
	maxTitleLen = 256
	maxRefLen   = 255
	maxRollup   = 1000
	fields      = "number,title,url,state,isDraft,headRefName,baseRefName,isCrossRepository,reviewDecision,statusCheckRollup,updatedAt"
	// mergedFields: lo justo para doctor (sin checks ni revisión).
	mergedFields = "number,title,url,state,isDraft,headRefName,baseRefName,isCrossRepository,updatedAt,mergedAt,headRefOid"
)

// Slugs de GitHub: el propietario son alfanuméricos y guiones (sin empezar por
// guion); el repo, además, "." y "_" (y no es "." ni ".."; ".github" es válido).
var (
	ownerRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,38}$`)
	repoRe  = regexp.MustCompile(`^[A-Za-z0-9._-]{1,100}$`)
)

// Result es el resultado de consultar un repo.
type Result struct {
	Status string
	PRs    []report.PR
	// Err es nil salvo que la consulta fallara (estado distinto de ok/not_github).
	Err *report.RepoError
}

// Client consulta PRs con caché por ejecución.
type Client struct {
	rn        runner.Runner
	host      string
	longLived []string

	mu     sync.Mutex
	cache  map[string]*entry
	vis    map[string]*visEntry
	scopes scopesCache
}

type entry struct {
	once sync.Once
	res  Result
}

// New crea un cliente que solo consulta host (el [github].host de la config);
// longLived son los globs de [github].long_lived_branches.
func New(rn runner.Runner, host string, longLived []string) *Client {
	return &Client{rn: rn, host: strings.ToLower(host), longLived: longLived, cache: map[string]*entry{}}
}

// Calls devuelve cuántas consultas distintas se han lanzado (para los tests).
func (c *Client) Calls() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.cache)
}

// PullRequests devuelve los PRs abiertos del repo remoto rm. Si rm es nil, su
// host no es el configurado o su slug no es válido para GitHub, devuelve
// not_github SIN invocar gh (T22).
func (c *Client) PullRequests(ctx context.Context, rm *report.Remote) Result {
	return c.fetch(ctx, rm, stateOpen)
}

// MergedPullRequests devuelve los PRs fusionados del repo remoto rm (los más
// recientes, hasta MergedLimit), con HeadOID y MergedAt. Mismas reglas y caché
// que PullRequests. Si la lista llega al límite, Err es gh_truncated.
func (c *Client) MergedPullRequests(ctx context.Context, rm *report.Remote) Result {
	return c.fetch(ctx, rm, stateMerged)
}

const (
	stateOpen   = "open"
	stateMerged = "merged"
)

func (c *Client) fetch(ctx context.Context, rm *report.Remote, state string) Result {
	if rm == nil || !strings.EqualFold(rm.Host, c.host) {
		return Result{Status: StatusNotGitHub, PRs: []report.PR{}}
	}
	if !ownerRe.MatchString(rm.Owner) || !repoRe.MatchString(rm.Repo) || rm.Repo == "." || rm.Repo == ".." { // owner con "/" (subgrupos), etc.
		return Result{Status: StatusNotGitHub, PRs: []report.PR{}}
	}
	target := c.host + "/" + rm.Owner + "/" + rm.Repo
	req := runner.Request{Tool: runner.GH, Args: listArgs(target, state)}
	if runner.Validate(req) != nil { // el host configurado no es válido para la lista blanca
		return Result{Status: StatusNotGitHub, PRs: []report.PR{}}
	}
	key := state + " " + strings.ToLower(target)
	c.mu.Lock()
	e, ok := c.cache[key]
	if !ok {
		e = &entry{}
		c.cache[key] = e
	}
	c.mu.Unlock()
	e.once.Do(func() { e.res = c.query(ctx, req, target, state, rm.Owner, rm.Repo) })
	return clone(e.res)
}

func listArgs(target, state string) []string {
	if state == stateMerged {
		return []string{"pr", "list", "-R", target, "--state", state, "--json", mergedFields, "--limit", fmt.Sprint(MergedLimit)}
	}
	return []string{"pr", "list", "-R", target, "--state", state, "--json", fields, "--limit", fmt.Sprint(PRLimit)}
}

func clone(r Result) Result {
	out := Result{Status: r.Status, PRs: make([]report.PR, len(r.PRs))}
	for i, p := range r.PRs {
		if p.StackedOn != nil {
			n := *p.StackedOn
			p.StackedOn = &n
		}
		if p.ReviewDecision != nil {
			s := *p.ReviewDecision
			p.ReviewDecision = &s
		}
		if p.Relation != nil {
			s := *p.Relation
			p.Relation = &s
		}
		out.PRs[i] = p
	}
	if r.Err != nil {
		e := *r.Err
		out.Err = &e
	}
	return out
}

func fail(status, code, msg string) Result {
	return Result{Status: status, PRs: []report.PR{}, Err: &report.RepoError{Code: code, Message: msg}}
}

func (c *Client) query(ctx context.Context, req runner.Request, target, state, owner, repo string) Result {
	res, err := c.rn.Run(ctx, req)
	switch {
	case errors.Is(err, runner.ErrToolMissing):
		return fail(StatusGHMissing, CodeMissing, "gh is not installed or not usable; PRs are not shown")
	case errors.Is(err, runner.ErrTimeout):
		return fail(StatusError, CodeTimeout, "gh timed out")
	case errors.Is(err, runner.ErrOutputLimit):
		return fail(StatusError, CodeOutputLimit, "gh output exceeded the size limit")
	case err != nil:
		return fail(StatusError, CodeError, "gh could not be run")
	}
	if res.ExitCode != 0 {
		return classifyFailure(res, owner, repo)
	}
	limit := PRLimit
	if state == stateMerged {
		limit = MergedLimit
	}
	prs, skipped, err := parse(res.Stdout, target, state, limit)
	if err != nil {
		return fail(StatusError, CodeMalformed, "gh returned an unexpected response")
	}
	slices.SortFunc(prs, func(a, b report.PR) int { return a.Number - b.Number }) // ADR-0002 §1: prs por number
	if state == stateMerged {
		sanitizeRefs(prs)
	} else {
		Stack(prs, c.longLived)
	}
	if skipped > 0 { // parcial: el resto de PRs es válido
		return Result{Status: StatusOK, PRs: prs, Err: &report.RepoError{
			Code:    CodeMalformed,
			Message: fmt.Sprintf("%d malformed PR(s) in the gh response were omitted", skipped),
		}}
	}
	if len(prs) == limit {
		return Result{Status: StatusOK, PRs: prs, Err: &report.RepoError{
			Code:    CodeTruncated,
			Message: fmt.Sprintf("reached the limit of %d %s PRs; the list and the stacks may be incomplete", limit, state),
		}}
	}
	return Result{Status: StatusOK, PRs: prs}
}

// Patrones de ADR-0006 §4 para interpolar owner/repo en un mensaje. Solo
// msgOwnerRe es más laxo que ownerRe (admite un guion inicial); msgRepoRe
// coincide con repoRe. Solo deciden si el texto es seguro de mostrar, no si
// es un slug que `gh` acepte.
var (
	msgOwnerRe = regexp.MustCompile(`^[A-Za-z0-9-]{1,39}$`)
	msgRepoRe  = regexp.MustCompile(`^[A-Za-z0-9._-]{1,100}$`)
)

// samlWordRe detecta "saml" o "sso" como token aislado: entre espacios, signos
// de puntuación o los extremos, y nunca pegado a guion o barra (`sso-service`,
// `my-sso`, `repos/o/sso-app` no cuentan). Go no tiene lookaround, de ahí las
// clases explícitas a ambos lados.
var samlWordRe = regexp.MustCompile("(?:^|[\\s.,;:!?()\\[\\]{}\"'`])(?:saml|sso)(?:$|[\\s.,;:!?()\\[\\]{}\"'`])")

// isSAML decide si el stderr (ya en minúsculas) describe un bloqueo por
// SAML/SSO: una frase inequívoca (también en los errores GraphQL de `gh pr
// list`, que no traen "HTTP 403") o un 403 con "saml"/"sso" como token.
func isSAML(msg string) bool {
	for _, phrase := range []string{"saml enforcement", "single sign-on", "saml sso"} {
		if strings.Contains(msg, phrase) {
			return true
		}
	}
	return strings.Contains(msg, "http 403") && samlWordRe.MatchString(msg)
}

// slugForMessage devuelve "owner/repo" si ambos pasan el patrón; si no,
// "this repository". Nunca viene del stderr de gh sino del remoto ya parseado
// (sin userinfo ni host).
func slugForMessage(owner, repo string) string {
	if !msgOwnerRe.MatchString(owner) || !msgRepoRe.MatchString(repo) || repo == "." || repo == ".." {
		return "this repository"
	}
	return owner + "/" + repo
}

// classifyFailure interpreta un `gh` que salió con error. Los mensajes del
// informe son FIJOS: el stderr de gh no se copia (puede traer URLs o rutas);
// owner/repo solo se interpolan si pasan slugForMessage.
func classifyFailure(res runner.Result, owner, repo string) Result {
	msg := strings.ToLower(res.SafeStderr())
	switch {
	case strings.Contains(msg, "rate limit"):
		return fail(StatusRateLimited, CodeRateLimited, "GitHub API rate limit exceeded")
	case isSAML(msg) && owner == "" && repo == "":
		return fail(StatusError, CodeError, `GitHub denied access: the organisation requires SSO authorisation for this token (check "gh auth status")`)
	case isSAML(msg):
		return fail(StatusError, CodeError, fmt.Sprintf(
			`GitHub denied access to %s: the organisation requires SSO authorisation for this token (check "gh auth status")`,
			slugForMessage(owner, repo)))
	case (strings.Contains(msg, "could not resolve to a repository") || strings.Contains(msg, "http 404")) && owner == "" && repo == "":
		// Sin repo (p. ej. la consulta de scopes): texto neutro, sin `git remote -v`.
		return fail(StatusError, CodeError, `GitHub returned "not found" for this request: this gh login may lack access to it (check "gh auth status")`)
	case strings.Contains(msg, "could not resolve to a repository"), strings.Contains(msg, "http 404"):
		return fail(StatusError, CodeError, fmt.Sprintf(
			`GitHub returned "not found" for %s: it may not exist or may have been renamed (check "git remote -v"), or this gh login may lack access to it (check "gh auth status")`,
			slugForMessage(owner, repo)))
	case res.ExitCode == 4, strings.Contains(msg, "gh auth login"),
		strings.Contains(msg, "http 401"), strings.Contains(msg, "bad credentials"):
		return fail(StatusGHUnauthenticated, CodeUnauthenticated, "gh is not authenticated (run 'gh auth login'); PRs are not shown")
	case strings.Contains(msg, "error connecting to"), strings.Contains(msg, "dial tcp"),
		strings.Contains(msg, "no such host"), strings.Contains(msg, "network is unreachable"),
		strings.Contains(msg, "i/o timeout"), strings.Contains(msg, "tls handshake"):
		return fail(StatusOffline, CodeNetwork, "GitHub is not reachable; PRs are not shown")
	}
	return fail(StatusError, CodeError, fmt.Sprintf("gh failed (exit %d)", res.ExitCode))
}

// rawPR es la forma de `gh pr list --json`.
type rawPR struct {
	Number            int        `json:"number"`
	Title             string     `json:"title"`
	URL               string     `json:"url"`
	State             string     `json:"state"`
	IsDraft           bool       `json:"isDraft"`
	HeadRefName       string     `json:"headRefName"`
	BaseRefName       string     `json:"baseRefName"`
	IsCrossRepository bool       `json:"isCrossRepository"`
	ReviewDecision    string     `json:"reviewDecision"`
	StatusCheckRollup []rawCheck `json:"statusCheckRollup"`
	UpdatedAt         string     `json:"updatedAt"`
	MergedAt          string     `json:"mergedAt"`
	HeadRefOid        string     `json:"headRefOid"`
}

type rawCheck struct {
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
	State      string `json:"state"`
}

var oidRe = regexp.MustCompile(`^[0-9a-fA-F]{40}([0-9a-fA-F]{24})?$`)

var errMalformed = errors.New("malformed gh response")

// parse decodifica y valida la respuesta. Un JSON roto, con datos tras el
// array o con más de PRLimit elementos es errMalformed (se descarta todo). Un
// PR individual incoherente (campos vacíos o null, estado inesperado, fecha
// inválida, número repetido, demasiados checks) se omite y se cuenta en skipped.
func parse(out []byte, target, query string, limit int) (prs []report.PR, skipped int, err error) {
	dec := json.NewDecoder(bytes.NewReader(out))
	var items []json.RawMessage
	if err := dec.Decode(&items); err != nil {
		return nil, 0, errMalformed
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) { // nada tras el array
		return nil, 0, errMalformed
	}
	if len(items) > limit {
		return nil, 0, errMalformed
	}
	// Las ramas se comparan en bruto (antes de sanear) para no crear
	// coincidencias artificiales; el saneado va después.
	prs = make([]report.PR, 0, len(items))
	seen := map[int]bool{}
	for _, it := range items {
		var r rawPR
		if json.Unmarshal(it, &r) != nil || r.Number <= 0 || seen[r.Number] || len(r.StatusCheckRollup) > maxRollup {
			skipped++
			continue
		}
		state, ok := map[string]string{"OPEN": "open", "MERGED": "merged", "CLOSED": "closed"}[r.State]
		ts, terr := time.Parse(time.RFC3339, r.UpdatedAt)
		if !ok || terr != nil || r.HeadRefName == "" || r.BaseRefName == "" {
			skipped++
			continue
		}
		var mergedAt string
		if query == stateMerged {
			mt, merr := time.Parse(time.RFC3339, r.MergedAt)
			if r.State != "MERGED" || merr != nil || !oidRe.MatchString(r.HeadRefOid) {
				skipped++
				continue
			}
			mergedAt = mt.UTC().Format(time.RFC3339)
		}
		seen[r.Number] = true
		prs = append(prs, report.PR{
			Number:         r.Number,
			Title:          clean(r.Title, maxTitleLen),
			URL:            cleanURL(target, r.Number),
			State:          state,
			IsDraft:        r.IsDraft,
			HeadRef:        r.HeadRefName,
			BaseRef:        r.BaseRefName,
			CrossRepo:      r.IsCrossRepository,
			ReviewDecision: reviewDecision(r.ReviewDecision),
			Checks:         checks(r.StatusCheckRollup),
			UpdatedAt:      ts.UTC().Format(time.RFC3339),
			MergedAt:       mergedAt,
			HeadOID:        strings.ToLower(r.HeadRefOid),
		})
	}
	return prs, skipped, nil
}

// sanitizeRefs limpia los campos de texto de terceros de los PRs (ramas incluidas)
// una vez calculadas las pilas. Se llama dentro de Stack.
func sanitizeRefs(prs []report.PR) {
	for i := range prs {
		prs[i].HeadRef = clean(prs[i].HeadRef, maxRefLen)
		prs[i].BaseRef = clean(prs[i].BaseRef, maxRefLen)
	}
}

// clean quita controles de terminal y bidi (T16) y acota la longitud.
func clean(s string, maxLen int) string {
	s = report.TerminalSafe(s)
	if utf8.RuneCountInString(s) > maxLen {
		s = string([]rune(s)[:maxLen]) + "…"
	}
	return s
}

// cleanURL reconstruye SIEMPRE la URL desde el slug consultado: la de gh no se
// conserva (evita homógrafos Unicode y URLs ajenas).
func cleanURL(target string, number int) string {
	return fmt.Sprintf("https://%s/pull/%d", target, number)
}

func reviewDecision(s string) *string {
	d, ok := map[string]string{"APPROVED": "approved", "CHANGES_REQUESTED": "changes_requested", "REVIEW_REQUIRED": "review_required"}[s]
	if !ok {
		return nil
	}
	return &d
}

// checks resume statusCheckRollup: failing > pending > passing; none si vacío.
func checks(rs []rawCheck) string {
	if len(rs) == 0 {
		return "none"
	}
	pending := false
	for _, c := range rs {
		switch strings.ToUpper(c.Conclusion) {
		case "FAILURE", "TIMED_OUT", "CANCELLED", "STARTUP_FAILURE", "ACTION_REQUIRED":
			return "failing"
		}
		switch strings.ToUpper(c.State) {
		case "FAILURE", "ERROR":
			return "failing"
		case "PENDING", "EXPECTED":
			pending = true
		}
		if c.Status != "" && !strings.EqualFold(c.Status, "COMPLETED") {
			pending = true
		}
	}
	if pending {
		return "pending"
	}
	return "passing"
}

// Stack rellena stacked_on (y sanea las ramas): un PR está apilado sobre otro
// PR abierto del MISMO repo cuando su base_ref es la rama de cabeza (head_ref)
// de ese otro PR. Un PR de un fork (cross-repo) no puede ser base de una pila:
// su rama vive en otro repo. Si varios PRs comparten esa rama de cabeza se
// elige el de menor número (determinista). No recorre cadenas, así que los
// ciclos (A sobre B y B sobre A) no pueden colgarla; report.StackInfo los
// detecta al mostrar.
//
// longLived son globs de ramas de larga vida (main, develop, release/*...): un
// PR cuya rama de cabeza es una de ellas (p. ej. develop -> main) NO puede ser
// base de pila, o todos los PRs de feature contra develop parecerían apilados.
func Stack(prs []report.PR, longLived []string) {
	byHead := map[string]int{} // head_ref -> menor número de PR del mismo repo
	for _, p := range prs {
		if p.CrossRepo || IsLongLived(p.HeadRef, longLived) {
			continue
		}
		if n, ok := byHead[p.HeadRef]; !ok || p.Number < n {
			byHead[p.HeadRef] = p.Number
		}
	}
	for i := range prs {
		prs[i].StackedOn = nil
		if n, ok := byHead[prs[i].BaseRef]; ok && n != prs[i].Number {
			prs[i].StackedOn = &n
		}
	}
	sanitizeRefs(prs)
}

// IsLongLived indica si branch casa con algún glob de longLived.
func IsLongLived(branch string, longLived []string) bool {
	for _, g := range longLived {
		if ok, err := doublestar.Match(g, branch); err == nil && ok {
			return true
		}
	}
	return false
}

// CleanRef aplica a un nombre de rama local el mismo saneado que reciben las
// ramas de los PRs, para poder compararlas.
func CleanRef(s string) string { return clean(s, maxRefLen) }

// CurrentPR devuelve el número del PR abierto del mismo repo cuya rama de
// cabeza es branch (menor número si hay varios), o nil.
func CurrentPR(prs []report.PR, branch *string) *int {
	if branch == nil {
		return nil
	}
	var best *int
	for _, p := range prs {
		if !p.CrossRepo && p.State == "open" && p.HeadRef == clean(*branch, maxRefLen) && (best == nil || p.Number < *best) {
			n := p.Number
			best = &n
		}
	}
	return best
}
