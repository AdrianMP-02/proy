package report

import (
	"bytes"
	"encoding/json"
	"fmt"

	"github.com/invopop/jsonschema"
)

// SchemaBaseID es el prefijo de $id de los esquemas publicados.
const SchemaBaseID = "https://github.com/AdrianMP-02/proy/schema/v1/"

// SchemaFiles son los nombres de fichero de los esquemas de schema/v1/.
var SchemaFiles = map[string]string{
	KindStatus: "status.schema.json",
	KindDoctor: "doctor.schema.json",
	KindConfig: "config.schema.json",
}

// GenerateSchema genera el JSON Schema (draft 2020-12) de un kind, con
// formato estable (sangría de 2 espacios y salto de línea final).
func GenerateSchema(kind string) ([]byte, error) {
	var v any
	var title string
	switch kind {
	case KindStatus:
		v, title = &StatusReport{}, "proy status (schema v1)"
	case KindDoctor:
		v, title = &DoctorReport{}, "proy doctor (schema v1)"
	case KindConfig:
		v, title = &ConfigReport{}, "proy config show (schema v1)"
	default:
		return nil, fmt.Errorf("kind desconocido: %q", kind)
	}
	r := &jsonschema.Reflector{
		ExpandedStruct: true,
	}
	s := r.Reflect(v)
	s.ID = jsonschema.ID(SchemaBaseID + SchemaFiles[kind])
	s.Title = title

	raw, err := json.Marshal(s)
	if err != nil {
		return nil, err
	}
	var generic any
	if err := json.Unmarshal(raw, &generic); err != nil {
		return nil, err
	}
	nullablePointers(generic)
	optionalSince11Props(generic)
	pinKind(generic, kind)
	if kind == KindConfig {
		configValueSchema(generic)
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetIndent("", "  ")
	if err := enc.Encode(generic); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// nullableObjects lista los campos puntero a struct (definición, propiedad):
// invopop los emite como $ref simple, así que se envuelven en oneOf con null
// para cumplir "si un dato no aplica, el campo es null" (ADR-0002 §1).
var nullableObjects = [][2]string{{"Repo", "remote"}, {"Repo", "last_commit"}}

func nullablePointers(doc any) {
	root, _ := doc.(map[string]any)
	defs, _ := root["$defs"].(map[string]any)
	for _, n := range nullableObjects {
		def, _ := defs[n[0]].(map[string]any)
		props, _ := def["properties"].(map[string]any)
		ref, ok := props[n[1]]
		if !ok {
			continue
		}
		props[n[1]] = map[string]any{"oneOf": []any{ref, map[string]any{"type": "null"}}}
	}
}

// pinKind fija "kind" a una constante en el esquema de cada informe.
func pinKind(doc any, kind string) {
	root, _ := doc.(map[string]any)
	props, _ := root["properties"].(map[string]any)
	if _, ok := props["kind"]; ok {
		props["kind"] = map[string]any{"type": "string", "const": kind}
	}
}

// optionalSince11 son las propiedades de la raíz añadidas en 1.1: se declaran
// en properties pero no entran en required, para que un documento 1.0 siga
// validando contra el esquema 1.1 (ADR-0005 §3). invopop marca como requerido
// todo campo sin omitempty, así que se sacan aquí.
var optionalSince11 = map[string]bool{"excluded": true}

func optionalSince11Props(doc any) {
	root, _ := doc.(map[string]any)
	req, _ := root["required"].([]any)
	kept := make([]any, 0, len(req))
	for _, r := range req {
		if s, _ := r.(string); !optionalSince11[s] {
			kept = append(kept, r)
		}
	}
	if len(req) > 0 {
		root["required"] = kept
	}
}

// configValueSchema declara settings[].value como oneOf de boolean, integer,
// string y array de string (ADR-0006 §1.2, M4 del CTO): invopop emitiría un
// esquema vacío para un campo any.
func configValueSchema(doc any) {
	root, _ := doc.(map[string]any)
	defs, _ := root["$defs"].(map[string]any)
	def, _ := defs["ConfigSetting"].(map[string]any)
	props, _ := def["properties"].(map[string]any)
	if _, ok := props["value"]; !ok {
		return
	}
	props["value"] = map[string]any{
		"oneOf": []any{
			map[string]any{"type": "boolean"},
			map[string]any{"type": "integer"},
			map[string]any{"type": "string"},
			map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
		},
		"description": "Effective value after normalisation (paths under $HOME as ~/...): boolean, integer, string or array of string.",
	}
}
