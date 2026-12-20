package cli

import (
	"io"

	"github.com/spf13/cobra"

	"github.com/AdrianMP-02/proy/internal/config"
)

// HintInit es la pista que doctor y status añaden en stderr cuando no hay
// configuración (ADR-0006 §1.1). Una sola línea fija y SIN ruta: la ruta
// correcta depende del entorno ($XDG_CONFIG_HOME absoluto o ~/.config).
const HintInit = `hint: run "proy init" to print a starter config`

// initRejectedFlags son los flags globales que `proy init` no acepta: no lee ni
// escribe configuración, no escanea y su salida es TOML, no JSON.
var initRejectedFlags = []string{"json", "config", "root", "repo", "offline", "trust-repos"}

// newInitCmd construye `proy init`: imprime la plantilla de config.toml a stdout
// y NO escribe nada (ni fichero, ni proceso, ni red). No hay --write en la 0.2.
func (a *App) newInitCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "init",
		Short: "Print a starter config.toml to stdout (writes nothing)",
		Long: "init prints a commented config.toml template to stdout and exits. It never creates or modifies a file, " +
			"starts a process or uses the network; redirect the output yourself, for example " +
			"`proy init > ~/.config/proy/config.toml` (see the README for where the file is read from). " +
			"It takes no arguments and none of --json, --config, --root, --repo, --offline or --trust-repos.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			for _, f := range initRejectedFlags {
				if cmd.Flags().Changed(f) {
					return usageErr("init does not accept --%s", f)
				}
			}
			if _, err := io.WriteString(a.Stdout, config.Template); err != nil {
				return &exitError{code: ExitTotal, msg: "cannot write output: " + err.Error()}
			}
			return nil
		},
	}
}
