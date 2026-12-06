package cli

import (
	"encoding/json"
	"io"
)

// writeJSON escribe v como JSON con sangría de 2 espacios y orden de campos
// fijo (el de los structs). Es lo ÚNICO que va a stdout con --json.
func writeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}
