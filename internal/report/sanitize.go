package report

import (
	"reflect"
	"regexp"
	"strings"
	"unicode/utf8"
)

// Redacted es el marcador que sustituye a los secretos.
const Redacted = "***"

// Los patrones NO exigen longitud mínima (STRIDE H4): un token cortado por un
// truncado previo seguiría casando. Además Sanitize se aplica antes de truncar.
var secretPatterns = []struct {
	re   *regexp.Regexp
	repl string
}{
	// userinfo en URL: https://user:pass@host -> https://***@host
	{regexp.MustCompile(`://[^/@\s]+@`), "://" + Redacted + "@"},
	// Cabeceras Authorization (hasta fin de línea) y esquema Bearer.
	{regexp.MustCompile(`(?i)authorization:[^\r\n]*`), "Authorization: " + Redacted},
	{regexp.MustCompile(`(?i)\bbearer[ \t]+[^\s"']*`), "Bearer " + Redacted},
	// Tokens de GitHub, GitLab y npm.
	{regexp.MustCompile(`github_pat_[A-Za-z0-9_]*`), Redacted},
	{regexp.MustCompile(`gh[pousr]_[A-Za-z0-9_]*`), Redacted},
	{regexp.MustCompile(`glpat-[A-Za-z0-9_-]*`), Redacted},
	{regexp.MustCompile(`npm_[A-Za-z0-9]*`), Redacted},
}

// Sanitize sustituye por *** credenciales y tokens conocidos (T14). Es la
// única función de saneado: todo texto que salga de proy pasa por ella.
func Sanitize(s string) string {
	for _, p := range secretPatterns {
		s = p.re.ReplaceAllString(s, p.repl)
	}
	return s
}

// SanitizeTruncate sanea y DESPUÉS trunca a max bytes (sin partir runas).
func SanitizeTruncate(s string, max int) string {
	s = Sanitize(s)
	if max <= 0 || len(s) <= max {
		return s
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}

// ShortenHome sustituye el directorio personal por ~ (T15).
func ShortenHome(s, home string) string {
	if len(home) < 2 {
		return s
	}
	home = strings.TrimRight(home, "/")
	if s == home {
		return "~"
	}
	return strings.ReplaceAll(s, home+"/", "~/")
}

// SanitizeAll recorre genéricamente (reflexión) todos los strings de v, que
// debe ser un puntero: structs, slices, mapas, punteros e interfaces. Aplica
// Sanitize y, si home no está vacío, ShortenHome. Es el último paso antes de
// serializar a JSON o texto.
func SanitizeAll(v any, home string) {
	rv := reflect.ValueOf(v)
	if rv.Kind() != reflect.Pointer || rv.IsNil() {
		return
	}
	walk(rv.Elem(), func(s string) string { return ShortenHome(Sanitize(s), home) })
}

func walk(v reflect.Value, f func(string) string) {
	switch v.Kind() {
	case reflect.String:
		if v.CanSet() {
			v.SetString(f(v.String()))
		}
	case reflect.Pointer:
		if !v.IsNil() {
			walk(v.Elem(), f)
		}
	case reflect.Interface:
		if v.IsNil() {
			return
		}
		cp := reflect.New(v.Elem().Type()).Elem()
		cp.Set(v.Elem())
		walk(cp, f)
		if v.CanSet() {
			v.Set(cp)
		}
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			if v.Type().Field(i).IsExported() {
				walk(v.Field(i), f)
			}
		}
	case reflect.Slice, reflect.Array:
		for i := 0; i < v.Len(); i++ {
			walk(v.Index(i), f)
		}
	case reflect.Map:
		for _, k := range v.MapKeys() {
			cp := reflect.New(v.Type().Elem()).Elem()
			cp.Set(v.MapIndex(k))
			walk(cp, f)
			nk := k
			if k.Kind() == reflect.String {
				nk = reflect.New(k.Type()).Elem()
				nk.SetString(f(k.String()))
			}
			if nk.Interface() != k.Interface() {
				v.SetMapIndex(k, reflect.Value{})
			}
			v.SetMapIndex(nk, cp)
		}
	default:
	}
}
