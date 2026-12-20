// Package config carga y valida la configuración de proy (ADR-0002 §6).
//
// Precedencia: flags > variables PROY_* > fichero TOML > valores por defecto.
// Las claves desconocidas son un error de configuración (código de salida 2):
// así nadie pega un `token = ...` creyendo que se usa.
package config

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/bmatcuk/doublestar/v4"
	"github.com/pelletier/go-toml/v2"

	"github.com/AdrianMP-02/proy/internal/pathglob"
	"github.com/AdrianMP-02/proy/internal/report"
)

// ErrInvalid envuelve todo error de configuración o de uso (código 2).
var ErrInvalid = errors.New("invalid configuration")

// Límites y valores admitidos.
const (
	CurrentVersion   = 1
	maxConfigBytes   = 1 << 20
	maxDepthLimit    = 32
	maxTimeoutSecond = 3600
)

// KnownChecks son los checks del doctor de la fase 1 (ADR-0002 §4).
var KnownChecks = []string{
	"git.branch.orphan", "git.branch.merged_pr_alive", "deps.outdated", "deps.vulnerable", "gh.auth.broad_scopes",
}

// Valores enumerados.
var (
	osvModes  = []string{"auto", "online", "offline", "off"}
	failLevel = []string{"none", "info", "low", "medium", "high", "critical"}
	hostRe    = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]*[A-Za-z0-9])?$`)
	secretKey = regexp.MustCompile(`(?i)token|password|passwd|secret|credential|api_?key`)
)

// Scan es la sección [scan].
type Scan struct {
	Roots          []string `toml:"roots"`
	MaxDepth       int      `toml:"max_depth"`
	FollowSymlinks bool     `toml:"follow_symlinks"`
	Exclude        []string `toml:"exclude"`
	Repos          []string `toml:"repos"`
	Ignore         []string `toml:"ignore"`
}

// GitHub es la sección [github].
type GitHub struct {
	Enabled bool   `toml:"enabled"`
	Host    string `toml:"host"`
	// LongLivedBranches son globs de ramas de larga vida: un PR cuya rama de
	// cabeza casa con alguno no puede ser base de una pila.
	LongLivedBranches []string `toml:"long_lived_branches"`
}

// Deps es la sección [deps] (ADR-0003 T05/T06 y §C). Aún sin uso en el hito 1.
type Deps struct {
	TrustedRepos    []string `toml:"trusted_repos"`
	OSV             string   `toml:"osv"`
	OSVAllowPrivate []string `toml:"osv_allow_private"`
}

// Doctor es la sección [doctor].
type Doctor struct {
	Checks         []string `toml:"checks"`
	FailOn         string   `toml:"fail_on"`
	TimeoutSeconds int      `toml:"timeout_seconds"`

	// RawExclusions recibe [[doctor.exclusions]] tal como viene del fichero;
	// normalize lo valida y lo convierte en Exclusions. No lo uses.
	RawExclusions []rawExclusion `toml:"exclusions"`
	// Exclusions son las reglas validadas, en orden de aparición (Index base 1).
	Exclusions []Exclusion `toml:"-"`
}

// Config es la configuración efectiva.
type Config struct {
	ConfigVersion int    `toml:"config_version"`
	Scan          Scan   `toml:"scan"`
	GitHub        GitHub `toml:"github"`
	Deps          Deps   `toml:"deps"`
	Doctor        Doctor `toml:"doctor"`
	// Offline (`offline = true` en el fichero, PROY_OFFLINE, --offline): no se
	// invoca gh ni nada que use la red. Es una clave de primer nivel.
	Offline bool `toml:"offline"`

	// Valores de ejecución (no vienen del fichero).
	TrustRepos  bool   `toml:"-"`
	DefaultRoot bool   `toml:"-"` // se usó el directorio actual por falta de configuración
	Path        string `toml:"-"` // fichero cargado ("" si no hubo)

	// PathSource dice cómo se eligió Path (PathDefault, PathFlag, PathEnv) o
	// PathNone si no se cargó ningún fichero.
	PathSource string `toml:"-"`
	// Origins da el origen del valor efectivo de cada clave de Settings, indexado
	// por la clave TOML con puntos ("offline", "scan.roots"...).
	Origins map[string]Origin `toml:"-"`
}

// Defaults devuelve los valores por defecto.
func Defaults() Config {
	return Config{
		ConfigVersion: CurrentVersion,
		Scan: Scan{
			Roots:    []string{},
			MaxDepth: 3,
			Exclude:  []string{"**/node_modules", "**/.venv", "**/vendor", "**/target", "**/.cache"},
			Repos:    []string{},
			Ignore:   []string{},
		},
		GitHub: GitHub{Enabled: true, Host: "github.com", LongLivedBranches: []string{"main", "master", "develop", "dev", "staging", "release/*", "hotfix/*"}},
		Deps:   Deps{TrustedRepos: []string{}, OSV: "auto", OSVAllowPrivate: []string{}},
		Doctor: Doctor{Checks: append([]string(nil), KnownChecks...), FailOn: "none", TimeoutSeconds: 60},
	}
}

// Flags son los valores de línea de comandos. Los campos *Set indican que el
// flag se pasó explícitamente (aunque sea vacío).
type Flags struct {
	ConfigPath string
	Roots      []string
	Repos      []string
	Offline    *bool
	TrustRepos *bool
	FailOn     *string
}

// Options son las dependencias de Load, inyectables para los tests.
type Options struct {
	Flags Flags
	// Getenv por defecto os.Getenv.
	Getenv func(string) string
	// UserConfigDir: por defecto $XDG_CONFIG_HOME o ~/.config.
	UserConfigDir func() (string, error)
	// Cwd por defecto os.Getwd.
	Cwd func() (string, error)
	// Home por defecto os.UserHomeDir (para expandir ~).
	Home func() (string, error)
	// Now por defecto time.Now; solo se usa para el horizonte de `until` de las
	// exclusiones (ADR-0005 §5.2), en UTC.
	Now func() time.Time
}

func invalid(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, report.Sanitize(fmt.Sprintf(format, a...)))
}

// Load construye la configuración efectiva.
func Load(opts Options) (*Config, error) {
	if opts.Getenv == nil {
		opts.Getenv = os.Getenv
	}
	if opts.Cwd == nil {
		opts.Cwd = os.Getwd
	}
	if opts.Home == nil {
		opts.Home = os.UserHomeDir
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	cfg := Defaults()
	cfg.Origins = defaultOrigins()
	cfg.PathSource = PathNone

	// 1. Fichero.
	path, explicit := opts.Flags.ConfigPath, opts.Flags.ConfigPath != ""
	source := PathFlag
	if !explicit {
		source = PathEnv
		if p := opts.Getenv("PROY_CONFIG"); p != "" {
			path, explicit = p, true
		}
	}
	if !explicit {
		source = PathDefault
	}
	home, _ := opts.Home()
	if opts.UserConfigDir == nil {
		// ADR-0002: en todos los unix (linux y darwin) $XDG_CONFIG_HOME y, si no
		// está definido, ~/.config. No se usa os.UserConfigDir (en darwin
		// devuelve ~/Library/Application Support).
		opts.UserConfigDir = func() (string, error) {
			if x := opts.Getenv("XDG_CONFIG_HOME"); filepath.IsAbs(x) {
				return x, nil
			}
			if home == "" {
				return "", errors.New("no home directory")
			}
			return filepath.Join(home, ".config"), nil
		}
	}
	if explicit {
		path = expandHome(path, home)
	} else if dir, err := opts.UserConfigDir(); err == nil && dir != "" {
		path = filepath.Join(dir, "proy", "config.toml")
	}
	if path != "" {
		if err := loadFile(path, &cfg, explicit); err != nil {
			return nil, err
		}
		if cfg.Path != "" {
			cfg.PathSource = source
		}
	}

	// 2. Variables de entorno.
	if err := applyEnv(&cfg, opts.Getenv); err != nil {
		return nil, err
	}

	// 3. Flags.
	f := opts.Flags
	flagged := func(key, flag string) { cfg.Origins[key] = Origin{Kind: OriginFlag, Detail: flag} }
	if f.Roots != nil {
		cfg.Scan.Roots = f.Roots
		flagged("scan.roots", "--root")
	}
	if f.Repos != nil {
		cfg.Scan.Repos = f.Repos
		flagged("scan.repos", "--repo")
	}
	if f.Offline != nil {
		cfg.Offline = *f.Offline
		flagged("offline", "--offline")
	}
	if f.TrustRepos != nil {
		cfg.TrustRepos = *f.TrustRepos
		flagged("trust_repos", "--trust-repos")
	}
	if f.FailOn != nil {
		cfg.Doctor.FailOn = *f.FailOn
		flagged("doctor.fail_on", "--fail-on")
	}

	if err := cfg.normalize(home, opts.Cwd, opts.Now()); err != nil {
		return nil, err
	}
	return &cfg, nil
}

func loadFile(path string, cfg *Config, mustExist bool) error {
	fh, err := os.Open(path) //nolint:gosec // la ruta la elige el usuario (flag, env o ruta por defecto)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) && !mustExist {
			return nil
		}
		return invalid("cannot open config file: %v", pathError(err))
	}
	defer func() { _ = fh.Close() }()
	data, err := io.ReadAll(io.LimitReader(fh, maxConfigBytes+1))
	if err != nil {
		return invalid("cannot read config file: %v", pathError(err))
	}
	if len(data) > maxConfigBytes {
		return invalid("config file larger than %d bytes", maxConfigBytes)
	}
	dec := toml.NewDecoder(strings.NewReader(string(data)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(cfg); err != nil {
		return describeDecodeError(err)
	}
	// Los mismos bytes, ya validados, a un mapa genérico: solo para saber qué
	// claves trae el fichero (origen file). Nunca se imprime.
	var raw map[string]any
	if err := toml.Unmarshal(data, &raw); err != nil {
		return describeDecodeError(err)
	}
	cfg.markFileKeys(raw, path)
	cfg.Path = path
	return nil
}

func pathError(err error) error {
	var pe *os.PathError
	if errors.As(err, &pe) {
		return pe.Err // sin la ruta
	}
	return err
}

// describeDecodeError nunca reproduce el contenido del fichero (podría llevar
// un secreto pegado): solo claves y posiciones.
func describeDecodeError(err error) error {
	var strict *toml.StrictMissingError
	if errors.As(err, &strict) {
		var parts []string
		for _, de := range strict.Errors {
			row, _ := de.Position()
			key := strings.Join(de.Key(), ".")
			msg := fmt.Sprintf("unknown key %q (line %d)", key, row)
			if secretKey.MatchString(key) {
				msg += ": credentials are never read from the config file"
			}
			parts = append(parts, msg)
		}
		return invalid("%s", strings.Join(parts, "; "))
	}
	var de *toml.DecodeError
	if errors.As(err, &de) {
		row, col := de.Position()
		return invalid("config file syntax error at line %d, column %d", row, col)
	}
	return invalid("config file: %v", err)
}

// applyEnv aplica las variables PROY_* que proy reconoce (y solo esas) y anota
// su origen. PROY_CONFIG se resuelve en Load; PROY_SHOW_EXCLUDED,
// PROY_NO_EXCLUSIONS y PROY_NO_COMPACT no son claves de configuración.
func applyEnv(cfg *Config, getenv func(string) string) error {
	fromEnv := func(key, name string) { cfg.Origins[key] = Origin{Kind: OriginEnv, Detail: name} }
	if v := getenv("PROY_ROOT"); v != "" {
		cfg.Scan.Roots = filepath.SplitList(v)
		fromEnv("scan.roots", "PROY_ROOT")
	}
	if v := getenv("PROY_REPO"); v != "" {
		cfg.Scan.Repos = filepath.SplitList(v)
		fromEnv("scan.repos", "PROY_REPO")
	}
	for _, b := range []struct {
		name, key string
		dst       *bool
	}{{"PROY_OFFLINE", "offline", &cfg.Offline}, {"PROY_TRUST_REPOS", "trust_repos", &cfg.TrustRepos}} {
		if v := getenv(b.name); v != "" {
			p, err := strconv.ParseBool(v)
			if err != nil {
				return invalid("%s must be a boolean", b.name)
			}
			*b.dst = p
			fromEnv(b.key, b.name)
		}
	}
	if v := getenv("PROY_FAIL_ON"); v != "" {
		cfg.Doctor.FailOn = v
		fromEnv("doctor.fail_on", "PROY_FAIL_ON")
	}
	return nil
}

func expandHome(p, home string) string {
	if home == "" {
		return p
	}
	switch {
	case p == "~":
		return home
	case strings.HasPrefix(p, "~/"):
		return filepath.Join(home, p[2:])
	}
	return p
}

func oneOf(v string, set []string) bool {
	for _, s := range set {
		if v == s {
			return true
		}
	}
	return false
}

func (c *Config) normalize(home string, cwd func() (string, error), now time.Time) error {
	if c.ConfigVersion != CurrentVersion {
		return invalid("config_version must be %d (got %d)", CurrentVersion, c.ConfigVersion)
	}
	if c.Scan.MaxDepth < 0 || c.Scan.MaxDepth > maxDepthLimit {
		return invalid("scan.max_depth must be between 0 and %d", maxDepthLimit)
	}
	if c.Scan.FollowSymlinks {
		return invalid("scan.follow_symlinks = true is not supported in phase 1 (symlinks are never followed)")
	}
	if !hostRe.MatchString(c.GitHub.Host) {
		return invalid("github.host must be a plain host name")
	}
	if len(c.GitHub.LongLivedBranches) > 100 {
		return invalid("github.long_lived_branches takes at most 100 patterns")
	}
	for _, g := range c.GitHub.LongLivedBranches {
		if g == "" || len(g) > 255 || hasControl(g) || !doublestar.ValidatePattern(g) {
			return invalid("github.long_lived_branches: invalid pattern %q", g)
		}
	}
	if !oneOf(c.Deps.OSV, osvModes) {
		return invalid("deps.osv must be one of %s", strings.Join(osvModes, ", "))
	}
	if !oneOf(c.Doctor.FailOn, failLevel) {
		return invalid("fail_on must be one of %s", strings.Join(failLevel, ", "))
	}
	if c.Doctor.TimeoutSeconds < 1 || c.Doctor.TimeoutSeconds > maxTimeoutSecond {
		return invalid("doctor.timeout_seconds must be between 1 and %d", maxTimeoutSecond)
	}
	for _, ch := range c.Doctor.Checks {
		if !oneOf(ch, KnownChecks) {
			return invalid("unknown check %q in doctor.checks", ch)
		}
	}

	wd, err := cwd()
	if err != nil {
		return invalid("cannot determine the current directory")
	}
	abs := func(list []string) ([]string, error) {
		out := make([]string, 0, len(list))
		for _, p := range list {
			if p == "" {
				return nil, invalid("empty path in configuration")
			}
			p = expandHome(p, home)
			if !filepath.IsAbs(p) {
				p = filepath.Join(wd, p)
			}
			out = append(out, filepath.Clean(p))
		}
		return out, nil
	}
	if c.Scan.Roots, err = abs(c.Scan.Roots); err != nil {
		return err
	}
	if c.Scan.Repos, err = abs(c.Scan.Repos); err != nil {
		return err
	}
	// Globs: se expande ~ y se validan; los relativos se dejan como están
	// (exclude) o se anclan al cwd (rutas de repos).
	globs := func(name string, list []string, anchor bool) ([]string, error) {
		out := make([]string, 0, len(list))
		for _, g := range list {
			g = expandHome(g, home)
			if anchor && !filepath.IsAbs(g) && !strings.HasPrefix(g, "**") {
				g = filepath.Join(wd, g)
			}
			if !doublestar.ValidatePattern(g) {
				return nil, invalid("invalid glob %q in %s", g, name)
			}
			out = append(out, pathglob.Canonical(g))
		}
		return out, nil
	}
	if c.Scan.Exclude, err = globs("scan.exclude", c.Scan.Exclude, false); err != nil {
		return err
	}
	if c.Scan.Ignore, err = globs("scan.ignore", c.Scan.Ignore, true); err != nil {
		return err
	}
	if c.Deps.TrustedRepos, err = globs("deps.trusted_repos", c.Deps.TrustedRepos, true); err != nil {
		return err
	}
	if c.Deps.OSVAllowPrivate, err = globs("deps.osv_allow_private", c.Deps.OSVAllowPrivate, true); err != nil {
		return err
	}

	if err := c.normalizeExclusions(now, func(g string) (string, error) {
		out, err := globs("doctor.exclusions", []string{g}, true)
		if err != nil {
			return "", err
		}
		return out[0], nil
	}); err != nil {
		return err
	}

	if len(c.Scan.Roots) == 0 && len(c.Scan.Repos) == 0 {
		c.Scan.Roots = []string{filepath.Clean(wd)}
		c.DefaultRoot = true
	}
	return nil
}

// MatchAny indica si la ruta canónica path casa con algún patrón.
func MatchAny(patterns []string, path string) bool {
	for _, p := range patterns {
		if ok, _ := doublestar.PathMatch(p, path); ok {
			return true
		}
	}
	return false
}

// IsTrusted indica si un repo es de confianza para ejecutar herramientas
// dentro de él (ADR-0003 T05/T06): --trust-repos o trusted_repos.
func (c *Config) IsTrusted(repo string) bool {
	return c.TrustRepos || MatchAny(c.Deps.TrustedRepos, pathglob.Canonical(repo))
}

// OSVAllowedPrivate indica si osv_allow_private cubre el repo (ADR-0003 §C).
func (c *Config) OSVAllowedPrivate(repo string) bool {
	return MatchAny(c.Deps.OSVAllowPrivate, pathglob.Canonical(repo))
}

func hasControl(s string) bool {
	return strings.IndexFunc(s, func(r rune) bool { return r < ' ' || r == 0x7f }) >= 0
}
