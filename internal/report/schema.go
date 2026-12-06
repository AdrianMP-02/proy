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
	pinKind(generic, kind)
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
