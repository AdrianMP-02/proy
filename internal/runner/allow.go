package runner

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

func deny(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrNotAllowed, fmt.Sprintf(format, a...))
}

// Validate comprueba req contra la lista blanca de su binario. Es la única
// puerta de entrada: Real.Run y Fake.Run la llaman antes de hacer nada.
func Validate(req Request) error {
	for _, a := range req.Args {
		if strings.ContainsRune(a, 0) {
			return deny("NUL in argument")
		}
	}
	if req.Stage != nil && req.Tool != NPM && req.Tool != OSV {
		return deny("%s takes no staged files", req.Tool)
	}
	switch req.Tool {
	case Git:
		return validateGit(req.Args)
	case GH:
		return validateGH(req.Args)
	case NPM:
		return validateNPM(req)
	case UV:
		return validateUV(req.Args)
	case OSV:
		return validateOSV(req)
	default:
		return deny("unknown tool %q", req.Tool)
	}
}

const endOfOptions = "--end-of-options"

// Formatos EXACTOS permitidos para log y for-each-ref. Cualquier otro (en
// particular los %G*, que invocan gpg) se rechaza.
const (
	LogFormatSHA    = "--format=%H"
	LogFormatCommit = "--format=%H%x1f%cI"
	LogFormatShort  = "--format=%h%x1f%cI"
	RefFormatName   = "--format=%(refname)"
	RefFormatBranch = "--format=%(refname)%1f%(objectname)%1f%(upstream)%1f%(upstream:track)"
)

var (
	logFormats = map[string]bool{LogFormatSHA: true, LogFormatCommit: true, LogFormatShort: true}
	refFormats = map[string]bool{RefFormatName: true, RefFormatBranch: true}
)

var (
	// Ref permitida en rev-list/log/merge-base/rev-parse: refs completas, HEAD
	// o SHA, y rangos a..b / a...b entre ellas (T12).
	refPart   = regexp.MustCompile(`^(?:HEAD|[0-9a-f]{7,64}|refs/(?:heads|remotes|tags)/[\p{L}\p{N}._/@+=,#-]+)$`)
	safeToken = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
)

func isRefArg(s string) bool {
	if len(s) == 0 || len(s) > 512 || s[0] == '-' {
		return false
	}
	parts := []string{s}
	if strings.Contains(s, "...") {
		parts = strings.Split(s, "...")
	} else if strings.Contains(s, "..") {
		parts = strings.Split(s, "..")
	}
	if len(parts) > 2 {
		return false
	}
	for _, p := range parts {
		if !refPart.MatchString(p) || strings.Contains(p, "..") {
			return false
		}
	}
	return true
}

func hasSpaceOrControl(s string) bool {
	return strings.IndexFunc(s, func(r rune) bool { return r <= ' ' || r == 0x7f }) >= 0
}

// parsed separa flags (antes de --end-of-options) y posicionales.
type parsed struct {
	flags       []string
	positionals []string
	sawMarker   bool
	posBefore   bool // posicional antes del marcador
}

func parseArgs(args []string, allowed func(string) bool) (parsed, error) {
	var p parsed
	for _, a := range args {
		switch {
		case p.sawMarker:
			p.positionals = append(p.positionals, a)
		case a == endOfOptions:
			if !allowed(a) {
				return p, deny("%s not allowed here", a)
			}
			p.sawMarker = true
		case strings.HasPrefix(a, "-"):
			if !allowed(a) {
				return p, deny("flag %q not allowed", a)
			}
			p.flags = append(p.flags, a)
		default:
			p.positionals = append(p.positionals, a)
			p.posBefore = true
		}
	}
	return p, nil
}

func (p parsed) has(flag string) bool {
	for _, f := range p.flags {
		if f == flag {
			return true
		}
	}
	return false
}

func (p parsed) hasPrefix(prefix string) bool {
	for _, f := range p.flags {
		if strings.HasPrefix(f, prefix) {
			return true
		}
	}
	return false
}

func setAllowed(names ...string) func(string) bool {
	m := make(map[string]bool, len(names))
	for _, n := range names {
		m[n] = true
	}
	return func(a string) bool { return m[a] }
}

// requireRefs exige marcador y refs seguras en los posicionales (T12).
func requireRefs(p parsed, min, max int) error {
	if p.posBefore {
		return deny("positional arguments must follow %s", endOfOptions)
	}
	if len(p.positionals) < min || len(p.positionals) > max {
		return deny("expected %d-%d refs, got %d", min, max, len(p.positionals))
	}
	if len(p.positionals) > 0 && !p.sawMarker {
		return deny("%s required before refs", endOfOptions)
	}
	for _, a := range p.positionals {
		if !isRefArg(a) {
			return deny("unsafe ref argument %q", a)
		}
	}
	return nil
}

func validateGit(args []string) error {
	if len(args) == 0 {
		return deny("git: empty command")
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "version":
		if len(rest) != 0 {
			return deny("git version takes no arguments")
		}
	case "stash":
		if len(rest) != 1 || rest[0] != "list" {
			return deny("only 'git stash list' is allowed")
		}
	case "remote":
		if len(rest) != 2 || rest[0] != "get-url" || !safeToken.MatchString(rest[1]) || rest[1][0] == '-' {
			return deny("only 'git remote get-url <name>' is allowed")
		}
	case "status":
		p, err := parseArgs(rest, setAllowed("--porcelain=v2", "--branch", "--ignore-submodules=all", "-z"))
		if err != nil {
			return err
		}
		if len(p.positionals) != 0 || !p.has("--porcelain=v2") || !p.has("--branch") || !p.has("--ignore-submodules=all") {
			return deny("status requires exactly --porcelain=v2 --branch --ignore-submodules=all")
		}
	case "for-each-ref":
		p, err := parseArgs(rest, func(a string) bool { return refFormats[a] })
		if err != nil {
			return err
		}
		if len(p.flags) != 1 || len(p.positionals) == 0 {
			return deny("for-each-ref requires one allowed --format= and ref patterns")
		}
		for _, a := range p.positionals {
			if a != "refs/heads/" && a != "refs/remotes/" {
				return deny("for-each-ref pattern %q not allowed", a)
			}
		}
	case "rev-list":
		p, err := parseArgs(rest, setAllowed("--count", "--left-right", endOfOptions))
		if err != nil {
			return err
		}
		if !p.has("--count") {
			return deny("rev-list requires --count")
		}
		return requireRefs(p, 1, 1)
	case "rev-parse":
		p, err := parseArgs(rest, setAllowed("--abbrev-ref", "--verify", "--git-dir", "--show-toplevel", "--quiet", endOfOptions))
		if err != nil {
			return err
		}
		// rev-parse solo consume --end-of-options junto a --verify.
		if len(p.positionals) > 0 && !p.has("--verify") {
			return deny("rev-parse refs require --verify")
		}
		return requireRefs(p, 0, 1)
	case "merge-base":
		p, err := parseArgs(rest, setAllowed("--is-ancestor", endOfOptions))
		if err != nil {
			return err
		}
		if !p.has("--is-ancestor") {
			return deny("merge-base requires --is-ancestor")
		}
		return requireRefs(p, 2, 2)
	case "log":
		p, err := parseArgs(rest, func(a string) bool { return a == "-1" || a == endOfOptions || logFormats[a] })
		if err != nil {
			return err
		}
		if !p.has("-1") || !p.hasPrefix("--format=") || len(p.flags) != 2 {
			return deny("log requires -1 and --format=")
		}
		return requireRefs(p, 0, 1)
	case "config":
		p, err := parseArgs(rest, setAllowed("--get", "--get-regexp", "--show-scope", "-z"))
		if err != nil {
			return err
		}
		if p.has("--get") == p.has("--get-regexp") {
			return deny("config requires exactly one of --get or --get-regexp (read-only)")
		}
		if len(p.positionals) != 1 || hasSpaceOrControl(p.positionals[0]) {
			return deny("config takes exactly one key or pattern")
		}
	default:
		return deny("git subcommand %q", sub)
	}
	return nil
}

var (
	ghHost   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]*$`)
	ghTarget = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]*/[A-Za-z0-9._-]+/[A-Za-z0-9._-]+$`)
	// Campos fijos permitidos de `gh pr list --json`.
	ghPRFields = map[string]bool{
		"number": true, "title": true, "url": true, "state": true, "isDraft": true,
		"headRefName": true, "baseRefName": true, "reviewDecision": true,
		"statusCheckRollup": true, "updatedAt": true, "mergedAt": true,
		"author": true, "reviewRequests": true, "isCrossRepository": true, "headRefOid": true,
	}
	ghForbidden = map[string]bool{
		"-X": true, "--method": true, "-f": true, "-F": true, "--field": true,
		"--raw-field": true, "--input": true,
	}
)

func validateGH(args []string) error {
	for _, a := range args {
		name, _, _ := strings.Cut(a, "=")
		if ghForbidden[name] || (strings.HasPrefix(a, "-X") && len(a) > 2) {
			return deny("gh argument %q is forbidden", a)
		}
	}
	if len(args) == 3 && args[0] == "api" && args[1] == "-i" && args[2] == "user" {
		return nil
	}
	// Host distinto de github.com: --hostname (nunca GH_HOST, que se descarta).
	if len(args) == 5 && args[0] == "api" && args[1] == "--hostname" && ghHost.MatchString(args[2]) && args[3] == "-i" && args[4] == "user" {
		return nil
	}
	if len(args) < 2 {
		return deny("gh: only pr list, repo view and api [--hostname <host>] -i user are allowed")
	}
	kind := args[0] + " " + args[1]
	if kind != "pr list" && kind != "repo view" {
		return deny("gh %q is not allowed", kind)
	}
	vals := map[string]string{}
	rest := args[2:]
	if len(rest)%2 != 0 {
		return deny("gh: flags must come as '<flag> <value>'")
	}
	for i := 0; i < len(rest); i += 2 {
		f, v := rest[i], rest[i+1]
		switch f {
		case "-R", "--state", "--json", "--limit":
		default:
			return deny("gh flag %q not allowed", f)
		}
		if _, dup := vals[f]; dup {
			return deny("gh flag %q repeated", f)
		}
		vals[f] = v
	}
	target := vals["-R"]
	if !ghTarget.MatchString(target) || strings.Contains(target, "/../") || strings.HasSuffix(target, "/..") || strings.HasSuffix(target, "/.") {
		return deny("gh -R must be <host>/<owner>/<repo>")
	}
	if kind == "repo view" {
		if len(vals) != 2 || vals["--json"] != "visibility" {
			return deny("gh repo view only allows -R and --json visibility")
		}
		return nil
	}
	if len(vals) != 4 {
		return deny("gh pr list requires -R, --state, --json and --limit")
	}
	if s := vals["--state"]; s != "open" && s != "merged" {
		return deny("gh pr list --state must be open or merged")
	}
	if n, err := strconv.Atoi(vals["--limit"]); err != nil || n < 1 || n > 1000 {
		return deny("gh pr list --limit must be 1-1000")
	}
	for _, f := range strings.Split(vals["--json"], ",") {
		if !ghPRFields[f] {
			return deny("gh pr list --json field %q not allowed", f)
		}
	}
	return nil
}

// NPMRegistry es el único registro permitido para npm (ADR-0003 T04).
const NPMRegistry = "--registry=https://registry.npmjs.org/"

// Ficheros que se copian al directorio temporal de npm (ADR-0003 H1) y tope de
// su tamaño total.
const (
	NPMStagePackage = "package.json"
	NPMStageLock    = "package-lock.json"
	MaxNPMStage     = 32 << 20
)

// validateNPM solo admite `npm --version` y, exactamente,
// `npm outdated --json --ignore-scripts --registry=https://registry.npmjs.org/`
// con package.json y package-lock.json en Stage. Nada de install, ci, run, exec,
// --script-shell, --userconfig, --globalconfig, --git, --prefix, --cache, etc.
func validateNPM(req Request) error {
	args := req.Args
	if len(args) == 1 && args[0] == "--version" {
		if req.Stage != nil || req.Dir != "" {
			return deny("npm --version takes no staged files or directory")
		}
		return nil
	}
	if len(args) == 0 || args[0] != "outdated" {
		return deny("npm: only 'outdated' and '--version' are allowed")
	}
	rest := args[1:]
	if len(rest) != 3 {
		return deny("npm outdated requires exactly --json --ignore-scripts %s", NPMRegistry)
	}
	seen := map[string]bool{}
	for _, a := range rest {
		if a != "--json" && a != "--ignore-scripts" && a != NPMRegistry {
			return deny("npm outdated: argument %q not allowed", a)
		}
		seen[a] = true
	}
	if len(seen) != 3 {
		return deny("npm outdated requires exactly --json --ignore-scripts %s", NPMRegistry)
	}
	// H1: npm nunca corre en el repo; solo en una copia de package.json y del lockfile.
	if req.Dir != "" {
		return deny("npm outdated runs in a private temporary directory, not in %q", req.Dir)
	}
	if len(req.Stage) != 2 || req.Stage[NPMStagePackage] == nil || req.Stage[NPMStageLock] == nil {
		return deny("npm outdated requires exactly %s and %s as staged files", NPMStagePackage, NPMStageLock)
	}
	if len(req.Stage[NPMStagePackage])+len(req.Stage[NPMStageLock]) > MaxNPMStage {
		return deny("npm staged files exceed %d bytes", MaxNPMStage)
	}
	return nil
}

func absSafePath(p string) bool {
	return filepath.IsAbs(p) && !strings.HasPrefix(p, "-") && !hasControl(p) && filepath.Clean(p) == p
}

func hasControl(s string) bool {
	return strings.IndexFunc(s, func(r rune) bool { return r < ' ' || r == 0x7f }) >= 0
}

// UVPythonSuffix es el intérprete que uv puede consultar: el del .venv del repo.
const UVPythonSuffix = "/.venv/bin/python"

func validateUV(args []string) error {
	if len(args) == 1 && args[0] == "--version" {
		return nil
	}
	want := []string{"--no-config", "pip", "list", "--outdated", "--format", "json", "--index-url", "https://pypi.org/simple", "--python"}
	if len(args) != len(want)+1 {
		return deny("uv: only 'pip list --outdated' with fixed flags is allowed")
	}
	for i, w := range want {
		if args[i] != w {
			return deny("uv: unexpected argument %q", args[i])
		}
	}
	py := args[len(want)]
	if !absSafePath(py) || !strings.HasSuffix(py, UVPythonSuffix) {
		return deny("uv --python must be an absolute <repo>%s", UVPythonSuffix)
	}
	return nil
}

// OSVEmptyConfig es el marcador del --config vacío propio (ADR-0003 §C.3): el
// Runner lo sustituye por un fichero vacío creado en su directorio neutral, de
// modo que el osv-scanner.toml del repo no se aplica (T24).
const OSVEmptyConfig = "@proy-empty-osv-config@"

// OSVLockfiles son los únicos ficheros que se pasan a osv-scanner con -L
// (nombre exacto; la ruta es absoluta y está en la raíz del repo). Se leen,
// no se ejecuta ninguna herramienta del ecosistema. Maven (pom.xml) y Cargo.lock
// quedan para la 1.1: no son lockfiles de la fase 1 (pom.xml se resuelve contra
// registros remotos).
var OSVLockfiles = []string{
	"package-lock.json", "pnpm-lock.yaml", "yarn.lock",
	"uv.lock", "poetry.lock", "Pipfile.lock",
	"gradle.lockfile", "pubspec.lock",
}

// OSVStageDir es el prefijo de los -L: el Runner copia cada lockfile (Request.Stage)
// a un directorio temporal propio y lo sustituye por su ruta real. Así osv-scanner
// nunca abre una ruta del repo y no hay carrera con un symlink cambiado a posteriori.
const (
	OSVStageDir     = "@proy-osv-lockfiles@"
	MaxOSVStageFile = 32 << 20
	// MaxOSVStageTotal es el tope de la suma de todas las copias de lockfiles.
	MaxOSVStageTotal = 32 << 20
)

func safeArg(args []string, i int) string {
	if i < len(args) {
		return args[i]
	}
	return ""
}

// Opciones de osv-scanner (verificadas contra v2.7.1).
const (
	OSVFlagOfflineVulns = "--offline-vulnerabilities"
	OSVFlagDownloadDBs  = "--download-offline-databases"
)

// validateOSV admite `osv-scanner --version` y, exactamente:
//
//	osv-scanner scan source --format json --no-resolve --config <vacío propio>
//	  [--offline-vulnerabilities --download-offline-databases] (-L <abs lockfile>)+
//
// Sin escaneo recursivo (-r), sin --experimental*/--x-*, sin directorios, sin
// --insecure, sin --data-source ni registros alternativos (ADR-0003 §C).
func validateOSV(req Request) error {
	args := req.Args
	if len(args) == 1 && args[0] == "--version" {
		if req.Stage != nil {
			return deny("osv-scanner --version takes no staged files")
		}
		return nil
	}
	if len(args) < 2 || args[0] != "scan" || args[1] != "source" {
		return deny("osv-scanner: only 'scan source' is allowed")
	}
	var lockfiles, config, format, noResolve, offVulns, dlDBs int
	lockOK := map[string]bool{}
	for _, n := range OSVLockfiles {
		lockOK[n] = true
	}
	seenLock := map[string]bool{}
	for i := 2; i < len(args); i++ {
		switch a := args[i]; a {
		case "--no-resolve":
			noResolve++
		case OSVFlagOfflineVulns:
			offVulns++
		case OSVFlagDownloadDBs:
			dlDBs++
		case "--format":
			i++
			if i >= len(args) || args[i] != "json" {
				return deny("osv-scanner: only --format json")
			}
			format++
		case "--config":
			i++
			if i >= len(args) || args[i] != OSVEmptyConfig {
				return deny("osv-scanner: --config must be the empty configuration owned by proy")
			}
			config++
		case "-L":
			i++
			// El lockfile se copia a un temporal del Runner: nunca se pasa la ruta del repo.
			name, ok := strings.CutPrefix(safeArg(args, i), OSVStageDir+"/")
			if !ok || !lockOK[name] {
				return deny("osv-scanner: -L must be %s/<known lockfile name>", OSVStageDir)
			}
			if _, staged := req.Stage[name]; !staged {
				return deny("osv-scanner: lockfile %q is not staged", name)
			}
			if seenLock[args[i]] {
				return deny("osv-scanner: lockfile %q repeated", args[i])
			}
			seenLock[args[i]] = true
			lockfiles++
		default:
			return deny("osv-scanner argument %q not allowed", a)
		}
	}
	if len(req.Stage) != lockfiles {
		return deny("osv-scanner: staged files must be exactly the -L lockfiles")
	}
	total := 0
	for _, b := range req.Stage {
		if len(b) > MaxOSVStageFile {
			return deny("osv-scanner: lockfile exceeds %d bytes", MaxOSVStageFile)
		}
		total += len(b)
	}
	if total > MaxOSVStageTotal {
		return deny("osv-scanner: staged lockfiles exceed %d bytes in total", MaxOSVStageTotal)
	}
	if lockfiles == 0 || config != 1 || format != 1 || noResolve != 1 || offVulns > 1 || dlDBs > 1 || offVulns != dlDBs {
		return deny("osv-scanner requires explicit lockfiles (-L), exactly one --format json, --no-resolve and --config, and the offline flags together")
	}
	return nil
}
