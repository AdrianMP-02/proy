package runner

import (
	"fmt"
	"path/filepath"
	"strings"
)

// ConfigPair es una pareja clave/valor de config de git inyectada por entorno.
type ConfigPair struct{ Key, Value string }

// hardenedGitConfig es la config de ADR-0003 T02.1. Prevalece sobre cualquier
// fichero de config del repo (GIT_CONFIG_COUNT es ámbito «command»).
func hardenedGitConfig() []ConfigPair {
	return []ConfigPair{
		{"core.fsmonitor", "false"},
		{"core.hooksPath", "/dev/null"},
		{"core.pager", "cat"},
		{"core.sshCommand", "false"},
		{"protocol.ext.allow", "never"},
		{"diff.external", ""},
		{"status.submoduleSummary", "false"},
		// Firma: log y stash list invocan gpg si log.showSignature=true y el
		// commit lleva gpgsig; los programas del repo ejecutarían código.
		{"log.showSignature", "false"},
		{"gpg.program", "/dev/null"},
		{"gpg.openpgp.program", "/dev/null"},
		{"gpg.ssh.program", "/dev/null"},
		{"gpg.x509.program", "/dev/null"},
		// Otros ejecutores de programas por config, neutralizados por defensa en profundidad.
		{"credential.helper", ""},
		{"core.alternateRefsCommand", ""},
		{"core.editor", "false"},
		{"sequence.editor", "false"},
		{"core.askPass", ""},
	}
}

// Variables heredadas por lista blanca (T04).
var (
	baseEnv = []string{
		"HOME", "LANG", "LC_ALL", "TMPDIR",
		"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "http_proxy", "https_proxy", "no_proxy",
		"NO_COLOR", "SSL_CERT_FILE", "SSL_CERT_DIR",
	}
	ghEnv = []string{
		// GH_HOST y GH_REPO NO se heredan nunca (el host va en -R, o en
		// --hostname en llamadas sin -R): un entorno hostil no redirige gh.
		"GH_TOKEN", "GH_ENTERPRISE_TOKEN", "GH_CONFIG_DIR",
		"XDG_CONFIG_HOME", "DBUS_SESSION_BUS_ADDRESS",
	}
)

// CleanPath elimina de un PATH las entradas vacías, ".", relativas y las que
// caen dentro de las raíces o repos escaneados (T09, MEDIO-2): un binario
// plantado en un repo no puede ganar la búsqueda de ningún hijo.
func CleanPath(path string, forbidden []string) string {
	var keep []string
	for _, e := range filepath.SplitList(path) {
		if e == "" || e == "." || !filepath.IsAbs(e) || insideAny(e, forbidden) {
			continue
		}
		keep = append(keep, e)
	}
	if len(keep) == 0 {
		return "/usr/bin:/bin"
	}
	return strings.Join(keep, string(filepath.ListSeparator))
}

// insideAny indica si p (o su destino real) está dentro de alguna raíz.
func insideAny(p string, roots []string) bool {
	cands := []string{filepath.Clean(p)}
	if real, err := filepath.EvalSymlinks(p); err == nil {
		cands = append(cands, real)
	}
	for _, root := range roots {
		rs := []string{filepath.Clean(root)}
		if real, err := filepath.EvalSymlinks(root); err == nil {
			rs = append(rs, real)
		}
		for _, r := range rs {
			for _, c := range cands {
				if within(c, r) {
					return true
				}
			}
		}
	}
	return false
}

func lookupEnv(environ []string, key string) (string, bool) {
	prefix := key + "="
	for i := len(environ) - 1; i >= 0; i-- {
		if strings.HasPrefix(environ[i], prefix) {
			return environ[i][len(prefix):], true
		}
	}
	return "", false
}

// BuildEnv es el ÚNICO constructor del entorno de los hijos (STRIDE H5): lo
// usan todas las ejecuciones, incluida la comprobación de versión de git y la
// enumeración de drivers filter.*. No hereda nada que no esté en la lista
// blanca. extraGit son claves de config de git adicionales (drivers filter.*).
func BuildEnv(tool Tool, environ []string, extraGit []ConfigPair, forbiddenRoots []string) []string {
	var env []string
	path, _ := lookupEnv(environ, "PATH")
	env = append(env, "PATH="+CleanPath(path, forbiddenRoots))
	copyVars := func(names []string) {
		for _, n := range names {
			if v, ok := lookupEnv(environ, n); ok {
				env = append(env, n+"="+v)
			}
		}
	}
	copyVars(baseEnv)

	switch tool {
	case Git, GH:
		pairs := append(hardenedGitConfig(), extraGit...)
		env = append(env, fmt.Sprintf("GIT_CONFIG_COUNT=%d", len(pairs)))
		for i, p := range pairs {
			env = append(env, fmt.Sprintf("GIT_CONFIG_KEY_%d=%s", i, p.Key), fmt.Sprintf("GIT_CONFIG_VALUE_%d=%s", i, p.Value))
		}
		env = append(env, "GIT_CONFIG_NOSYSTEM=1", "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0",
			// Un clon parcial (remote.X.promisor) haría un lazy fetch al leer un objeto
			// ausente: red hacia una URL del repo y packs nuevos en .git. Requiere git >= 2.44.
			"GIT_NO_LAZY_FETCH=1")
		if tool == GH {
			copyVars(ghEnv)
			env = append(env, "GH_PROMPT_DISABLED=1", "GH_PAGER=cat", "GH_NO_UPDATE_NOTIFIER=1")
		}
	case NPM:
		// NPM_CONFIG_USERCONFIG/GLOBALCONFIG los fija exec con DOS ficheros vacíos
		// distintos: npm >= 11 rechaza que ambos sean /dev/null ("double-loading config").
		env = append(env, "NPM_CONFIG_UPDATE_NOTIFIER=false", "NPM_CONFIG_FUND=false", "NPM_CONFIG_AUDIT=false")
	}
	return env
}
