// Package report define el contrato JSON v1 de proy (fuente única de los
// tipos), el saneado central de secretos y la salida humana segura.
//
// Este paquete no importa nada de internal/: es el contrato.
package report

// SchemaVersion es la versión del esquema JSON ("MAJOR.MINOR", ADR-0002 §1).
const SchemaVersion = "1.1"

// Valores de Kind.
const (
	KindStatus = "status"
	KindDoctor = "doctor"
	KindConfig = "config"
)

// Tool identifica al emisor del informe.
type Tool struct {
	Name    string `json:"name" jsonschema:"enum=proy"`
	Version string `json:"version"`
}

// Envelope es el sobre común de status y doctor (ADR-0002 §2).
type Envelope struct {
	SchemaVersion string `json:"schema_version" jsonschema:"pattern=^[0-9]+\\.[0-9]+$"`
	Kind          string `json:"kind" jsonschema:"enum=status,enum=doctor"`
	GeneratedAt   string `json:"generated_at" jsonschema:"format=date-time"`
	Tool          Tool   `json:"tool"`
	Offline       bool   `json:"offline"`
}

// RepoError es un error parcial de un repo.
type RepoError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// Dirty cuenta los cambios del árbol de trabajo.
type Dirty struct {
	Staged     int `json:"staged"`
	Unstaged   int `json:"unstaged"`
	Untracked  int `json:"untracked"`
	Conflicted int `json:"conflicted"`
}

// LastCommit es el último commit (sin autor ni email).
type LastCommit struct {
	SHA         string `json:"sha"`
	CommittedAt string `json:"committed_at" jsonschema:"format=date-time"`
}

// Remote es el remoto origin parseado y sin credenciales.
type Remote struct {
	Name  string `json:"name" sanitize:"identity"`
	Host  string `json:"host"`
	Owner string `json:"owner"`
	Repo  string `json:"repo"`
}

// PR es un pull request de GitHub.
type PR struct {
	Number    int    `json:"number"`
	Title     string `json:"title"`
	URL       string `json:"url"`
	State     string `json:"state" jsonschema:"enum=open,enum=merged,enum=closed"`
	IsDraft   bool   `json:"is_draft"`
	HeadRef   string `json:"head_ref"`
	BaseRef   string `json:"base_ref"`
	StackedOn *int   `json:"stacked_on" jsonschema:"oneof_type=integer;null"`
	// Relation es null en la fase 1: distinguir autor y revisor pedido exige el
	// login del usuario de gh, que `status` no consulta (ADR-0003 T21).
	Relation       *string `json:"relation" jsonschema:"oneof_type=string;null"`
	ReviewDecision *string `json:"review_decision" jsonschema:"oneof_type=string;null"`
	Checks         string  `json:"checks" jsonschema:"enum=passing,enum=failing,enum=pending,enum=none"`
	UpdatedAt      string  `json:"updated_at" jsonschema:"format=date-time"`

	// CrossRepo (PR desde un fork) no se serializa: solo evita que un PR de un
	// fork cuente como base de una pila o como PR de la rama actual.
	CrossRepo bool `json:"-"`
	// HeadOID (headRefOid) y MergedAt solo se rellenan en los PRs fusionados
	// que consulta doctor; nunca se serializan.
	HeadOID  string `json:"-"`
	MergedAt string `json:"-"`
}

// GitHub agrupa el estado de GitHub de un repo.
type GitHub struct {
	// Status es un conjunto ABIERTO (ADR-0002 §1): los consumidores deben
	// tolerar valores desconocidos.
	Status string `json:"status" jsonschema:"example=ok,example=not_github,example=gh_missing,example=gh_unauthenticated,example=offline,example=rate_limited,example=error,example=not_checked" jsonschema_description:"Open set: consumers must tolerate unknown values and treat them as no PR data. Known: ok, not_github (no remote, other host or not a GitHub slug), gh_missing, gh_unauthenticated, offline (--offline, or GitHub unreachable), rate_limited, error, not_checked (github.enabled = false)."`
	PRs    []PR   `json:"prs"`
	// CurrentPR es el número del PR abierto (del mismo repo) cuya rama de
	// cabeza es la rama actual, o null.
	CurrentPR *int `json:"current_pr" jsonschema:"oneof_type=integer;null"`
}

// Repo es un repo en el informe status.
type Repo struct {
	Path       string      `json:"path" sanitize:"identity"`
	Name       string      `json:"name" sanitize:"identity"`
	Branch     *string     `json:"branch" jsonschema:"oneof_type=string;null"`
	Head       *string     `json:"head" jsonschema:"oneof_type=string;null"`
	Detached   bool        `json:"detached"`
	Upstream   *string     `json:"upstream" jsonschema:"oneof_type=string;null"`
	Ahead      *int        `json:"ahead" jsonschema:"oneof_type=integer;null"`
	Behind     *int        `json:"behind" jsonschema:"oneof_type=integer;null"`
	Dirty      Dirty       `json:"dirty"`
	Clean      bool        `json:"clean"`
	StashCount int         `json:"stash_count"`
	LastCommit *LastCommit `json:"last_commit"`
	Remote     *Remote     `json:"remote"`
	GitHub     GitHub      `json:"github"`
	Errors     []RepoError `json:"errors"`
}

// StatusReport es la salida de `proy status --json`.
type StatusReport struct {
	Envelope
	Repos []Repo `json:"repos"`
}

// DoctorRepo es el resumen de un repo en el informe doctor.
type DoctorRepo struct {
	Path   string      `json:"path" sanitize:"identity"`
	Name   string      `json:"name" sanitize:"identity"`
	Errors []RepoError `json:"errors"`
}

// CheckRun registra qué checks se ejecutaron, se omitieron o fallaron.
type CheckRun struct {
	Check  string  `json:"check"`
	Status string  `json:"status" jsonschema:"enum=ran,enum=skipped,enum=error"`
	Reason *string `json:"reason" jsonschema:"oneof_type=string;null"`
}

// BySeverity cuenta findings por severidad.
type BySeverity struct {
	Critical int `json:"critical"`
	High     int `json:"high"`
	Medium   int `json:"medium"`
	Low      int `json:"low"`
	Info     int `json:"info"`
}

// Summary resume los findings.
type Summary struct {
	Total      int        `json:"total"`
	BySeverity BySeverity `json:"by_severity"`
}

// Finding es un hallazgo del doctor.
type Finding struct {
	ID       string         `json:"id" jsonschema:"pattern=^[0-9a-f]{12}$"`
	Check    string         `json:"check"`
	Severity string         `json:"severity" jsonschema:"enum=critical,enum=high,enum=medium,enum=low,enum=info"`
	Repo     *string        `json:"repo" jsonschema:"oneof_type=string;null"`
	Subject  string         `json:"subject"`
	Message  string         `json:"message"`
	Evidence map[string]any `json:"evidence" jsonschema_description:"Check-specific data (open object, documented per check in ADR-0002 section 4)."`
	FixHint  *string        `json:"fix_hint" jsonschema:"oneof_type=string;null" jsonschema_description:"Suggested command, shell-safe (single-quoted POSIX); null when a value is not whitelisted. proy never runs it."`
}

// Exclusion es la regla de [[doctor.exclusions]] que excluyó un hallazgo.
type Exclusion struct {
	// Rule es el índice de la regla en el fichero, en orden de aparición, desde 1.
	Rule int `json:"rule" jsonschema:"minimum=1"`
	// Reason es texto del usuario: pasa por SanitizeAll (T14).
	Reason string `json:"reason"`
	// Until es el último día de vigencia ("YYYY-MM-DD", UTC, inclusive) o null.
	Until *string `json:"until" jsonschema:"oneof_type=string;null"`
}

// ExcludedFinding es un hallazgo que una exclusión vigente retiró de findings.
type ExcludedFinding struct {
	Finding   Finding   `json:"finding"`
	Exclusion Exclusion `json:"exclusion"`
}

// DoctorReport es la salida de `proy doctor --json`.
type DoctorReport struct {
	Envelope
	Repos     []DoctorRepo `json:"repos"`
	ChecksRun []CheckRun   `json:"checks_run"`
	Summary   Summary      `json:"summary"`
	Findings  []Finding    `json:"findings"`
	// Excluded (desde 1.1) lista los hallazgos retirados de Findings por una
	// exclusión vigente. Siempre presente ([] si no hay); no entra en el
	// required del esquema para que un documento 1.0 siga validando.
	Excluded []ExcludedFinding `json:"excluded"`
}

func newEnvelope(kind, version, generatedAt string, offline bool) Envelope {
	return Envelope{
		SchemaVersion: SchemaVersion,
		Kind:          kind,
		GeneratedAt:   generatedAt,
		Tool:          Tool{Name: "proy", Version: version},
		Offline:       offline,
	}
}

// NewStatus devuelve un informe status vacío y válido. generatedAt debe estar
// ya formateado en RFC 3339 UTC (el reloj es inyectable por el llamador).
func NewStatus(version, generatedAt string, offline bool) StatusReport {
	return StatusReport{
		Envelope: newEnvelope(KindStatus, version, generatedAt, offline),
		Repos:    []Repo{},
	}
}

// NewDoctor devuelve un informe doctor vacío y válido.
func NewDoctor(version, generatedAt string, offline bool) DoctorReport {
	return DoctorReport{
		Envelope:  newEnvelope(KindDoctor, version, generatedAt, offline),
		Repos:     []DoctorRepo{},
		ChecksRun: []CheckRun{},
		Findings:  []Finding{},
		Excluded:  []ExcludedFinding{},
	}
}
