package report

import (
	"reflect"
	"regexp"
	"strings"
	"unicode/utf8"
)

// Redacted es el marcador que sustituye a los secretos.
const Redacted = "***"

// Los patrones de token llevan longitud real y delimitador (menos falsos
// positivos en texto libre). H4 sigue cubierto porque se sanea ANTES de truncar.
var (
	reURLRest     = regexp.MustCompile(`://\S*`)
	tokenPatterns = []struct {
		re   *regexp.Regexp
		repl string
	}{
		// Cabeceras Authorization (hasta fin de línea) y esquema Bearer.
		{regexp.MustCompile(`(?i)authorization:[^\r\n]*`), "Authorization: " + Redacted},
		{regexp.MustCompile(`(?i)\bbearer[ \t]+[^\s"']*`), "Bearer " + Redacted},
		// Tokens de GitHub, GitLab y npm.
		{regexp.MustCompile(`\bgithub_pat_[A-Za-z0-9_]{22,}`), Redacted},
		{regexp.MustCompile(`\bgh[pousr]_[A-Za-z0-9]{36,}`), Redacted},
		{regexp.MustCompile(`\bglpat-[A-Za-z0-9_-]{20,}`), Redacted},
		{regexp.MustCompile(`\bnpm_[A-Za-z0-9]{36}\b`), Redacted},
	}
)

// redactUserinfo: https://user:pass@host -> https://***@host.
//
// Tras "://" la autoridad llega hasta la primera "/". Reglas, de más a menos
// estrictas (siempre se prefiere redactar de más):
//  1. Si la autoridad contiene "@", el userinfo es todo hasta la ÚLTIMA "@" de
//     la autoridad (cubre `u:p@ss@host`). Si además lleva ":" y aparece otra "@"
//     más adelante (`u:p@a/ss@host`), puede ser una contraseña con "/": se
//     redacta hasta la última "@" de todo el token (sobre-redacta, p. ej.
//     `u:p@host/@scope/x` pierde host y ruta). Sin ":", lo que sigue no se toca.
//  2. Si no la contiene pero tiene ":" y hay una "@" después, es un userinfo con
//     "/" sin codificar (`u:pa/ss@host`): se redacta hasta la última "@".
//  3. Si no hay ":" en la autoridad, la "@" posterior es parte de la ruta
//     (`registry.npmjs.org/@types/node`) y no se toca.
//
// Límites documentados: `host:8080/@types/x` se sobre-redacta (indistinguible de
// `u:pa/ss@host`) y un userinfo sin ":" que contenga "/" no se redacta.
func redactUserinfo(s string) string {
	return reURLRest.ReplaceAllStringFunc(s, func(m string) string {
		rest := m[len("://"):]
		auth, _, hasPath := strings.Cut(rest, "/")
		switch {
		case strings.Contains(auth, "@") && strings.Contains(auth, ":") && hasPath && strings.Contains(rest[len(auth):], "@"):
			return "://" + Redacted + rest[strings.LastIndex(rest, "@"):]
		case strings.Contains(auth, "@"):
			return "://" + Redacted + rest[strings.LastIndex(auth, "@"):]
		case hasPath && strings.Contains(auth, ":") && strings.Contains(rest, "@"):
			return "://" + Redacted + rest[strings.LastIndex(rest, "@"):]
		}
		return m
	})
}

// Sanitize sustituye por *** credenciales y tokens conocidos (T14). Es la
// única función de saneado de texto libre: todo texto que salga de proy pasa
// por ella.
func Sanitize(s string) string {
	s = redactUserinfo(s)
	for _, p := range tokenPatterns {
		s = p.re.ReplaceAllString(s, p.repl)
	}
	return s
}

// sanitizeIdentity es el saneado de los campos de identidad (path, name): solo
// userinfo y ShortenHome; los patrones de token no se aplican (una ruta o un
// nombre de directorio legítimo no debe alterarse).
func sanitizeIdentity(s, home string) string { return ShortenHome(redactUserinfo(s), home) }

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

// ShortenHome sustituye el directorio personal por ~ (T15), solo cuando está
// al principio de la cadena o tras un delimitador, y seguido de "/" o de un
// final/delimitador (nunca en mitad de otra ruta, p. ej. /home/u2).
func ShortenHome(s, home string) string {
	if len(home) < 2 {
		return s
	}
	home = strings.TrimRight(home, "/")
	const delims = " \t\r\n\"'`(=:,;[<{"
	var b strings.Builder
	for i := 0; i < len(s); {
		if strings.HasPrefix(s[i:], home) {
			before := i == 0 || strings.IndexByte(delims, s[i-1]) >= 0
			end := i + len(home)
			after := end == len(s) || s[end] == '/' || strings.IndexByte(delims, s[end]) >= 0
			if before && after {
				b.WriteByte('~')
				i = end
				continue
			}
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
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
	free := func(s string) string { return ShortenHome(Sanitize(s), home) }
	identity := func(s string) string { return sanitizeIdentity(s, home) }
	walk(rv.Elem(), free, identity)
}

func walk(v reflect.Value, f, id func(string) string) {
	switch v.Kind() {
	case reflect.String:
		if v.CanSet() {
			v.SetString(f(v.String()))
		}
	case reflect.Pointer:
		if !v.IsNil() {
			walk(v.Elem(), f, id)
		}
	case reflect.Interface:
		if v.IsNil() {
			return
		}
		cp := reflect.New(v.Elem().Type()).Elem()
		cp.Set(v.Elem())
		walk(cp, f, id)
		if v.CanSet() {
			v.Set(cp)
		}
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			sf := v.Type().Field(i)
			if !sf.IsExported() {
				continue
			}
			if sf.Tag.Get("sanitize") == "identity" {
				walk(v.Field(i), id, id)
			} else {
				walk(v.Field(i), f, id)
			}
		}
	case reflect.Slice, reflect.Array:
		for i := 0; i < v.Len(); i++ {
			walk(v.Index(i), f, id)
		}
	case reflect.Map:
		for _, k := range v.MapKeys() {
			cp := reflect.New(v.Type().Elem()).Elem()
			cp.Set(v.MapIndex(k))
			walk(cp, f, id)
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
