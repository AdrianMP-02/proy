package config

import _ "embed" // go:embed

// Template es la plantilla de config.toml que imprime `proy init` (ADR-0006
// §1.1). Está comentada: solo config_version está activa. Se incrusta en el
// binario; proy nunca la escribe en disco.
//
//go:embed template.toml
var Template string
