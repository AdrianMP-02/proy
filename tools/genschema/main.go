// Command genschema regenera schema/v1/*.json desde los tipos de
// internal/report. Uso: go run ./tools/genschema [directorio]
package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/AdrianMP-02/proy/internal/report"
)

func main() {
	dir := "schema/v1"
	if len(os.Args) > 1 {
		dir = os.Args[1]
	}
	for kind, name := range report.SchemaFiles {
		b, err := report.GenerateSchema(kind)
		if err != nil {
			fmt.Fprintln(os.Stderr, "genschema:", err)
			os.Exit(1)
		}
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o644); err != nil { //nolint:gosec // esquema público
			fmt.Fprintln(os.Stderr, "genschema:", err)
			os.Exit(1)
		}
		fmt.Println("escrito", filepath.Join(dir, name))
	}
}
