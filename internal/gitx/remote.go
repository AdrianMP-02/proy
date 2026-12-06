package gitx

import (
	"net/url"
	"strings"

	"github.com/AdrianMP-02/proy/internal/report"
)

// ParseRemote reduce la URL de un remoto a host/owner/repo (T14): el userinfo,
// el puerto, la consulta y el fragmento nunca salen de aquí. Devuelve nil si la
// URL no tiene host y al menos owner/repo (p. ej. una ruta local).
func ParseRemote(name, raw string) *Remote {
	raw = strings.TrimSpace(raw)
	var host, path string
	if strings.Contains(raw, "://") {
		u, err := url.Parse(raw)
		if err != nil || u.Hostname() == "" {
			return nil
		}
		host, path = u.Hostname(), u.Path
	} else {
		// scp-like: [user@]host:owner/repo.git (sin "/" antes de ":").
		colon := strings.Index(raw, ":")
		if colon <= 0 || strings.Contains(raw[:colon], "/") {
			return nil
		}
		host, path = raw[:colon], raw[colon+1:]
		if at := strings.LastIndex(host, "@"); at >= 0 {
			host = host[at+1:]
		}
		host = strings.Trim(host, "[]")
	}
	path = strings.TrimSuffix(strings.Trim(path, "/"), ".git")
	i := strings.LastIndex(path, "/")
	// Un "@" o ":" residual delata un userinfo mal formado (p. ej. u:p@host:o/r):
	// no se interpreta, así que nada de él puede llegar al informe.
	if host == "" || i <= 0 || i == len(path)-1 || strings.ContainsAny(host+path, "@:") {
		return nil
	}
	rm := &Remote{Name: name, Host: strings.ToLower(host), Owner: path[:i], Repo: path[i+1:]}
	if !safeComponents(rm) {
		return nil
	}
	return rm
}

// safeComponents rechaza componentes con caracteres de control, bidi o
// invisibles (los que TerminalSafe elimina), "." y "..", y "/" en repo.
// Se comprueba tras decodificar %XX, que es lo que el consumidor podría
// llegar a ver. Owner admite "/" (subgrupos), pero ningún segmento puede ser
// "." o "..".
func safeComponents(rm *Remote) bool {
	for _, v := range []string{rm.Host, rm.Owner, rm.Repo} {
		dec, err := url.PathUnescape(v)
		if err != nil || dec != v && !safeText(dec) || !safeText(v) {
			return false
		}
		for _, seg := range strings.Split(dec, "/") {
			if seg == "." || seg == ".." || seg == "" {
				return false
			}
		}
	}
	return !strings.Contains(rm.Repo, "/")
}

func safeText(s string) bool { return report.TerminalSafe(s) == s }
