// Package pathglob canonicaliza el prefijo literal de los globs de ruta, para
// que casen contra rutas canónicas (con symlinks resueltos) aunque la
// configuración las escriba a través de un symlink.
package pathglob

import (
	"path/filepath"
	"strings"
)

const meta = "*?[{\\"

// Canonical resuelve con EvalSymlinks el prefijo literal (sin metacaracteres)
// de un glob absoluto y conserva el resto. Si el prefijo no existe, resuelve
// su ancestro existente más largo. Los globs relativos se devuelven intactos.
func Canonical(pattern string) string {
	if !filepath.IsAbs(pattern) {
		return pattern
	}
	parts := strings.Split(pattern, string(filepath.Separator))
	lit := 0 // número de componentes literales (parts[0] es "" por la barra inicial)
	for lit < len(parts) && !strings.ContainsAny(parts[lit], meta) {
		lit++
	}
	prefix := strings.Join(parts[:lit], string(filepath.Separator))
	if prefix != "" {
		prefix = filepath.Clean(prefix) // sin barra final: evita duplicar el último componente
	}
	rest := parts[lit:]
	if prefix == "" {
		prefix = string(filepath.Separator)
	}
	// Ancestro existente más largo del prefijo.
	base, tail := prefix, ""
	for {
		if real, err := filepath.EvalSymlinks(base); err == nil {
			base = real
			break
		}
		parent := filepath.Dir(base)
		if parent == base {
			return pattern
		}
		tail = filepath.Join(filepath.Base(base), tail)
		base = parent
	}
	out := filepath.Join(base, tail)
	if len(rest) > 0 {
		out = strings.TrimRight(out, string(filepath.Separator)) + string(filepath.Separator) + strings.Join(rest, string(filepath.Separator))
	}
	return out
}
