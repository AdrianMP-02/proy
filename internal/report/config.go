package report

import (
	"fmt"
	"io"
	"strconv"
	"strings"
)

// ConfigFile dice qué fichero de configuración se cargó y cómo se eligió.
type ConfigFile struct {
	// Path es la ruta (~/…) o null si no se cargó ningún fichero.
	Path *string `json:"path" jsonschema:"oneof_type=string;null"`
	// Source es un string SIN enum, para poder añadir fuentes sin romper el
	// contrato. Valores documentados: default_path (ruta por defecto), flag
	// (--config), env (PROY_CONFIG) y none (sin fichero).
	Source string `json:"source" jsonschema_description:"How the config file was chosen. Open set: consumers must tolerate unknown values. Documented values: default_path (default location), flag (--config), env (PROY_CONFIG), none (no file)."`
}

// ConfigSetting es el valor efectivo de una clave de configuración y su origen.
type ConfigSetting struct {
	// Key es la clave TOML con puntos, p. ej. "doctor.fail_on".
	Key string `json:"key"`
	// Value es el valor tras normalizar (rutas bajo $HOME como ~/…): boolean,
	// integer, string o array de string. El esquema lo declara con oneOf.
	Value any `json:"value"`
	// Origin es un string SIN enum, para poder añadir orígenes sin romper el
	// contrato. Valores documentados: default, file, env, flag.
	Origin string `json:"origin" jsonschema_description:"Where the effective value comes from. Open set: consumers must tolerate unknown values. Documented values: default, file, env, flag."`
	// OriginDetail es la ruta del fichero (file), la variable PROY_* (env) o el
	// flag (flag); null para default.
	OriginDetail *string `json:"origin_detail" jsonschema:"oneof_type=string;null"`
}

// ConfigExclusion es una regla de [[doctor.exclusions]] normalizada, con su
// estado a la fecha UTC de la ejecución.
type ConfigExclusion struct {
	// Rule es el índice de la regla en el fichero, en orden de aparición, desde 1.
	Rule    int     `json:"rule" jsonschema:"minimum=1"`
	Check   string  `json:"check"`
	Repo    *string `json:"repo" jsonschema:"oneof_type=string;null"`
	Subject *string `json:"subject" jsonschema:"oneof_type=string;null"`
	// Until es el último día de vigencia ("YYYY-MM-DD", UTC, inclusive) o null.
	Until  *string `json:"until" jsonschema:"oneof_type=string;null"`
	Reason string  `json:"reason"`
	// Expired es true si Until ya pasó (la regla ya no excluye nada).
	Expired bool `json:"expired"`
}

// ConfigReport es la salida de `proy config show --json`: documento propio
// (kind "config"), sin el sobre de status/doctor (no lleva offline: el valor
// efectivo ya sale como un ajuste más en settings).
type ConfigReport struct {
	SchemaVersion string            `json:"schema_version" jsonschema:"pattern=^[0-9]+\\.[0-9]+$"`
	Kind          string            `json:"kind"`
	GeneratedAt   string            `json:"generated_at" jsonschema:"format=date-time"`
	Tool          Tool              `json:"tool"`
	ConfigFile    ConfigFile        `json:"config_file"`
	Settings      []ConfigSetting   `json:"settings"`
	Exclusions    []ConfigExclusion `json:"exclusions"`
}

// NewConfig devuelve un informe config vacío y válido.
func NewConfig(version, generatedAt string) ConfigReport {
	return ConfigReport{
		SchemaVersion: SchemaVersion,
		Kind:          KindConfig,
		GeneratedAt:   generatedAt,
		Tool:          Tool{Name: "proy", Version: version},
		ConfigFile:    ConfigFile{Source: "none"},
		Settings:      []ConfigSetting{},
		Exclusions:    []ConfigExclusion{},
	}
}

// configValueText escribe un valor como TOML (cadenas entre comillas).
func configValueText(v any) string {
	switch x := v.(type) {
	case string:
		return strconv.Quote(x)
	case []string:
		parts := make([]string, len(x))
		for i, s := range x {
			parts[i] = strconv.Quote(s)
		}
		return "[" + strings.Join(parts, ", ") + "]"
	}
	return fmt.Sprint(v)
}

// originText es la anotación de la salida humana: (default), (file),
// (env PROY_OFFLINE), (flag --root). Para file no repite la ruta: ya sale en la
// primera línea.
func originText(s ConfigSetting) string {
	if s.OriginDetail == nil || s.Origin == "file" {
		return "(" + s.Origin + ")"
	}
	return "(" + s.Origin + " " + *s.OriginDetail + ")"
}

func configFileText(r ConfigReport) string {
	path := "none"
	if r.ConfigFile.Path != nil {
		path = *r.ConfigFile.Path
	}
	switch r.ConfigFile.Source {
	case "default_path":
		return path + " (default path)"
	case "flag":
		return path + " (flag --config)"
	case "env":
		return path + " (env PROY_CONFIG)"
	}
	// Sin fichero: solo se escanea el directorio actual si ni las raíces ni los
	// repos vienen de ningún sitio.
	for _, s := range r.Settings {
		if (s.Key == "scan.roots" || s.Key == "scan.repos") && s.Origin != "default" {
			return "none"
		}
	}
	return "none (scanning the current directory)"
}

// RenderConfig escribe la salida humana de `proy config show`. Todo texto pasa
// por TerminalSafe (T16); el llamador ya ha pasado el informe por SanitizeAll.
func RenderConfig(w io.Writer, r ConfigReport) error {
	if _, err := fmt.Fprintf(w, "config file: %s\n", TerminalSafe(configFileText(r))); err != nil {
		return err
	}
	t := tw(w)
	for _, s := range r.Settings {
		fmt.Fprintf(t, "%s\t= %s\t%s\n", TerminalSafe(s.Key), TerminalSafe(configValueText(s.Value)), TerminalSafe(originText(s)))
	}
	if err := t.Flush(); err != nil {
		return err
	}
	if len(r.Exclusions) == 0 {
		return nil
	}
	fmt.Fprintf(w, "\nexclusions (%d):\n", len(r.Exclusions))
	t = tw(w)
	fmt.Fprintln(t, "  RULE\tCHECK\tREPO\tSUBJECT\tUNTIL\tSTATE\tREASON")
	for _, e := range r.Exclusions {
		state := "active"
		if e.Expired {
			state = "expired"
		}
		fmt.Fprintf(t, "  #%d\t%s\t%s\t%s\t%s\t%s\t%s\n", e.Rule, TerminalSafe(e.Check), orDash(e.Repo), orDash(e.Subject),
			orDash(e.Until), state, TerminalSafe(e.Reason))
	}
	return t.Flush()
}
