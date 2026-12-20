package config

import (
	"sort"
)

// Orígenes de un valor efectivo (ADR-0006 §1.2). El conjunto es abierto para
// quien lo consume: se pueden añadir orígenes sin romper el contrato.
const (
	OriginDefault = "default"
	OriginFile    = "file"
	OriginEnv     = "env"
	OriginFlag    = "flag"
)

// Cómo se eligió el fichero de configuración (Config.PathSource).
const (
	PathNone    = "none"         // ningún fichero cargado
	PathDefault = "default_path" // $XDG_CONFIG_HOME/proy/config.toml o ~/.config/proy/config.toml
	PathFlag    = "flag"         // --config
	PathEnv     = "env"          // PROY_CONFIG
)

// Origin dice de dónde viene el valor efectivo de una clave. Detail es la ruta
// del fichero (file), el nombre de la variable PROY_* (env) o del flag (flag);
// vacío para default.
type Origin struct {
	Kind   string
	Detail string
}

// Setting es el valor efectivo de una clave, tras normalize (rutas absolutas,
// globs canónicos).
type Setting struct {
	Key   string
	Value any
}

// settingDefs enumera TODAS las claves que `config show` muestra, con su valor
// en la Config normalizada. trust_repos no es clave del fichero. Las exclusiones
// no son un ajuste: se listan aparte.
var settingDefs = []struct {
	key string
	get func(*Config) any
}{
	{"config_version", func(c *Config) any { return c.ConfigVersion }},
	{"offline", func(c *Config) any { return c.Offline }},
	{"trust_repos", func(c *Config) any { return c.TrustRepos }},
	{"scan.roots", func(c *Config) any { return clone(c.Scan.Roots) }},
	{"scan.max_depth", func(c *Config) any { return c.Scan.MaxDepth }},
	{"scan.follow_symlinks", func(c *Config) any { return c.Scan.FollowSymlinks }},
	{"scan.exclude", func(c *Config) any { return clone(c.Scan.Exclude) }},
	{"scan.repos", func(c *Config) any { return clone(c.Scan.Repos) }},
	{"scan.ignore", func(c *Config) any { return clone(c.Scan.Ignore) }},
	{"github.enabled", func(c *Config) any { return c.GitHub.Enabled }},
	{"github.host", func(c *Config) any { return c.GitHub.Host }},
	{"github.long_lived_branches", func(c *Config) any { return clone(c.GitHub.LongLivedBranches) }},
	{"deps.trusted_repos", func(c *Config) any { return clone(c.Deps.TrustedRepos) }},
	{"deps.osv", func(c *Config) any { return c.Deps.OSV }},
	{"deps.osv_allow_private", func(c *Config) any { return clone(c.Deps.OSVAllowPrivate) }},
	{"doctor.checks", func(c *Config) any { return clone(c.Doctor.Checks) }},
	{"doctor.fail_on", func(c *Config) any { return c.Doctor.FailOn }},
	{"doctor.timeout_seconds", func(c *Config) any { return c.Doctor.TimeoutSeconds }},
}

func init() {
	sort.Slice(settingDefs, func(i, j int) bool { return settingDefs[i].key < settingDefs[j].key })
}

// clone copia una lista y nunca devuelve nil (en JSON, [] y no null).
func clone(s []string) []string { return append([]string{}, s...) }

// SettingKeys devuelve las claves de Settings, ordenadas.
func SettingKeys() []string {
	out := make([]string, len(settingDefs))
	for i, d := range settingDefs {
		out[i] = d.key
	}
	return out
}

// Settings devuelve el valor efectivo de cada clave, ordenado por clave. Los
// valores salen de la Config ya normalizada (nunca del mapa crudo del fichero)
// y las listas son copias.
func (c *Config) Settings() []Setting {
	out := make([]Setting, len(settingDefs))
	for i, d := range settingDefs {
		out[i] = Setting{Key: d.key, Value: d.get(c)}
	}
	return out
}

func defaultOrigins() map[string]Origin {
	m := make(map[string]Origin, len(settingDefs))
	for _, d := range settingDefs {
		m[d.key] = Origin{Kind: OriginDefault}
	}
	return m
}

// markFileKeys marca con origen file las claves de Settings presentes en el
// fichero. raw es el documento decodificado a un mapa genérico: SOLO se usa para
// saber qué claves existen y nunca se imprime (condición A2 del CISO).
func (c *Config) markFileKeys(raw map[string]any, path string) {
	known := make(map[string]struct{})
	for _, k := range SettingKeys() {
		known[k] = struct{}{}
	}
	var walk func(m map[string]any, prefix string)
	walk = func(m map[string]any, prefix string) {
		for k, v := range m {
			if sub, ok := v.(map[string]any); ok {
				walk(sub, prefix+k+".")
				continue
			}
			key := prefix + k
			if _, ok := known[key]; ok {
				c.Origins[key] = Origin{Kind: OriginFile, Detail: path}
			}
		}
	}
	walk(raw, "")
}
