// Package schematest valida salidas JSON contra schema/v1/ en los tests.
package schematest

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/AdrianMP-02/proy/internal/report"
)

// SchemaPath devuelve la ruta del esquema versionado de un kind.
func SchemaPath(kind string) string {
	_, file, _, _ := runtime.Caller(0)
	root := filepath.Join(filepath.Dir(file), "..", "..")
	return filepath.Join(root, "schema", "v1", report.SchemaFiles[kind])
}

// Validate valida doc contra el esquema versionado de kind.
func Validate(kind string, doc []byte) error {
	raw, err := os.ReadFile(SchemaPath(kind))
	if err != nil {
		return err
	}
	sch, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		return err
	}
	c := jsonschema.NewCompiler()
	if err := c.AddResource("schema.json", sch); err != nil {
		return err
	}
	compiled, err := c.Compile("schema.json")
	if err != nil {
		return err
	}
	inst, err := jsonschema.UnmarshalJSON(bytes.NewReader(doc))
	if err != nil {
		return fmt.Errorf("JSON inválido: %w", err)
	}
	return compiled.Validate(inst)
}

// Marshal serializa v como lo hace la CLI (sangría de 2 espacios).
func Marshal(v any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}
