package cli

import (
	"time"

	"github.com/spf13/cobra"

	"github.com/AdrianMP-02/proy/internal/config"
	"github.com/AdrianMP-02/proy/internal/report"
)

// newConfigCmd construye `proy config` con su único hijo, `show`.
func (a *App) newConfigCmd(g *globalFlags) *cobra.Command {
	cfg := &cobra.Command{
		Use:   "config",
		Short: "Inspect the configuration",
		Args:  cobra.NoArgs,
		// Sin RunE cobra imprimiría la ayuda con código 0 también ante un
		// subcomando desconocido; así `config foo` es un error de uso (2).
		RunE: func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	cfg.AddCommand(&cobra.Command{
		Use:   "show",
		Short: "Show the effective configuration and where each value comes from",
		Long: "show prints the effective value of every setting and its origin: default, file, env (a PROY_* variable) " +
			"or flag. Precedence: flags > PROY_* variables > config file > defaults. It is read-only: it starts no " +
			"process, uses no network and writes nothing, and credentials or other environment variables never " +
			"appear in its output.\n\n" +
			"A --fail-on passed to doctor overrides doctor.fail_on for that run only: config show cannot know it, " +
			"so doctor.fail_on never shows the origin flag here. PROY_SHOW_EXCLUDED, PROY_NO_EXCLUSIONS and " +
			"PROY_NO_COMPACT are presentation options of doctor, not settings, and are not listed.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return a.configShow(cmd, g) },
	})
	return cfg
}

// configShow resuelve la configuración exactamente como status y doctor (mismo
// error y código 2 si es inválida, sin salida parcial), pero sin tocar nada
// más: no llama a Resolve (T09), ni a CheckGitVersion, ni lanza procesos.
func (a *App) configShow(cmd *cobra.Command, g *globalFlags) error {
	cfg, err := a.loadConfig(cmd, g)
	if err != nil {
		return usageErr("%v", err)
	}
	now := a.Now().UTC()
	r := report.NewConfig(Version(), now.Format(time.RFC3339))

	r.ConfigFile.Source = cfg.PathSource
	if cfg.Path != "" {
		p := cfg.Path
		r.ConfigFile.Path = &p
	}
	for _, s := range cfg.Settings() {
		o := cfg.Origins[s.Key]
		cs := report.ConfigSetting{Key: s.Key, Value: s.Value, Origin: o.Kind}
		if o.Detail != "" {
			d := o.Detail
			cs.OriginDetail = &d
		}
		r.Settings = append(r.Settings, cs)
	}
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	for _, e := range cfg.Doctor.Exclusions {
		r.Exclusions = append(r.Exclusions, configExclusion(e, today))
	}

	home, _ := a.Home() // como status y doctor: sin HOME no se abrevia nada, no es un error
	report.SanitizeAll(&r, home)
	if g.json {
		if err := writeJSON(a.Stdout, r); err != nil {
			return &exitError{code: ExitTotal, msg: "cannot write output: " + err.Error()}
		}
		return nil
	}
	if err := report.RenderConfig(a.Stdout, r); err != nil {
		return &exitError{code: ExitTotal, msg: "cannot write output: " + err.Error()}
	}
	return nil
}

// configExclusion convierte una regla normalizada; caduca al terminar el día
// `until` en UTC (ADR-0005 §1), igual que splitExclusions.
func configExclusion(e config.Exclusion, today time.Time) report.ConfigExclusion {
	ce := report.ConfigExclusion{Rule: e.Index, Check: e.Check, Reason: e.Reason, Until: e.UntilString()}
	if e.Repo != "" {
		ce.Repo = &e.Repo
	}
	if e.Subject != "" {
		ce.Subject = &e.Subject
	}
	if until, ok := e.UntilTime(); ok && until.Before(today) {
		ce.Expired = true
	}
	return ce
}
