package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime/debug"
	"strconv"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/AdrianMP-02/proy/internal/config"
	"github.com/AdrianMP-02/proy/internal/discover"
	"github.com/AdrianMP-02/proy/internal/doctor"
	"github.com/AdrianMP-02/proy/internal/ghx"
	"github.com/AdrianMP-02/proy/internal/report"
	"github.com/AdrianMP-02/proy/internal/runner"
	"github.com/AdrianMP-02/proy/internal/status"
)

// version se fija con -ldflags "-X .../internal/cli.version=v0.1.0"; si no,
// se usa la de `go install` (build info).
var version = "dev"

// Version devuelve la versión de proy.
func Version() string {
	if version != "dev" {
		return version
	}
	if bi, ok := debug.ReadBuildInfo(); ok && bi.Main.Version != "" && bi.Main.Version != "(devel)" {
		return bi.Main.Version
	}
	return "0.1.0-dev"
}

// App agrupa las dependencias inyectables (reloj, entorno, runner) para los tests.
type App struct {
	Stdout, Stderr io.Writer
	// Ctx es el contexto padre (por defecto Background); los tests lo cancelan.
	Ctx           context.Context
	Getenv        func(string) string
	Now           func() time.Time
	Home          func() (string, error)
	Cwd           func() (string, error)
	UserConfigDir func() (string, error)
	// NewRunner construye el Runner a partir de los binarios resueltos; los
	// tests inyectan uno falso.
	NewRunner func(res runner.Resolved, timeout time.Duration, forbiddenRoots []string) runner.Runner
	// Resolve localiza los binarios (T09); por defecto runner.Resolve.
	Resolve func(runner.ResolveOptions) runner.Resolved
}

func (a *App) defaults() {
	if a.Ctx == nil {
		a.Ctx = context.Background()
	}
	if a.Getenv == nil {
		a.Getenv = os.Getenv
	}
	if a.Now == nil {
		a.Now = time.Now
	}
	if a.Home == nil {
		a.Home = os.UserHomeDir
	}
	if a.Cwd == nil {
		a.Cwd = os.Getwd
	}
	if a.Resolve == nil {
		a.Resolve = runner.Resolve
	}
	if a.NewRunner == nil {
		a.NewRunner = func(res runner.Resolved, timeout time.Duration, forbidden []string) runner.Runner {
			return runner.New(runner.Options{Binaries: res.Paths, Timeout: timeout, ForbiddenRoots: forbidden})
		}
	}
}

// Main ejecuta proy con el entorno real y devuelve el código de salida.
func Main(args []string, stdout, stderr io.Writer) int {
	return (&App{Stdout: stdout, Stderr: stderr}).Execute(args)
}

// exitError transporta un código de salida desde un RunE.
type exitError struct {
	code int
	msg  string
}

func (e *exitError) Error() string { return e.msg }

func usageErr(format string, a ...any) error {
	return &exitError{code: ExitUsage, msg: fmt.Sprintf(format, a...)}
}

type globalFlags struct {
	configPath string
	roots      []string
	repos      []string
	offline    bool
	trustRepos bool
	json       bool
	failOn     string

	showExcluded bool
	noExclusions bool
}

// Execute ejecuta la CLI y devuelve el código de salida.
func (a *App) Execute(args []string) int {
	a.defaults()
	root := a.newRootCmd()
	root.SetArgs(args)
	root.SetOut(a.Stdout)
	root.SetErr(a.Stderr)

	ctx, stop := signal.NotifyContext(a.Ctx, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	err := root.ExecuteContext(ctx)
	if err == nil {
		return ExitOK
	}
	// Una cancelación (señal) no es un error de uso: 130 con mensaje claro.
	if ctx.Err() != nil {
		fmt.Fprintln(a.Stderr, "proy: interrupted")
		return ExitInterrupted
	}
	var ee *exitError
	if errors.As(err, &ee) {
		if ee.msg != "" {
			fmt.Fprintln(a.Stderr, safeLine("proy: "+ee.msg))
		}
		return ee.code
	}
	// Errores de cobra (flags desconocidos, subcomando inexistente...): uso.
	fmt.Fprintln(a.Stderr, safeLine("proy: "+err.Error()))
	return ExitUsage
}

func (a *App) newRootCmd() *cobra.Command {
	g := &globalFlags{}
	root := &cobra.Command{
		Use:           "proy",
		Short:         "Watch the state of your git repositories",
		Long:          "proy reports the state of your local git repositories (status) and diagnoses branches and dependencies (doctor). It never writes to your repositories. Use `proy init` to print a starter configuration.",
		SilenceUsage:  true,
		SilenceErrors: true,
		Version:       Version(),
	}
	pf := root.PersistentFlags()
	pf.StringVar(&g.configPath, "config", "", "path to the TOML config file (env PROY_CONFIG)")
	pf.StringArrayVar(&g.roots, "root", nil, "root directory to scan for repositories (repeatable; replaces the config roots)")
	pf.StringArrayVar(&g.repos, "repo", nil, "extra repository to include (repeatable; replaces the config repos)")
	pf.BoolVar(&g.offline, "offline", false, "disable every check that needs the network")
	pf.BoolVar(&g.trustRepos, "trust-repos", false, "trust every repository of this run for tools that execute inside them")
	pf.BoolVar(&g.json, "json", false, "write JSON (schema v1) to stdout")

	status := &cobra.Command{
		Use:   "status",
		Short: "Show the state of the repositories",
		Args:  cobra.NoArgs,
		RunE:  func(cmd *cobra.Command, _ []string) error { return a.run(cmd, g, report.KindStatus) },
	}
	doctor := &cobra.Command{
		Use:   "doctor",
		Short: "Diagnose branches and dependencies",
		Args:  cobra.NoArgs,
		RunE:  func(cmd *cobra.Command, _ []string) error { return a.run(cmd, g, report.KindDoctor) },
	}
	doctor.Flags().StringVar(&g.failOn, "fail-on", "", "exit 1 when a finding has at least this severity: none|info|low|medium|high|critical (env PROY_FAIL_ON)")
	doctor.Flags().BoolVar(&g.showExcluded, "show-excluded", false, "list every finding excluded by [[doctor.exclusions]] (high/critical ones are always listed) (env PROY_SHOW_EXCLUDED)")
	doctor.Flags().BoolVar(&g.noExclusions, "no-exclusions", false, "ignore every [[doctor.exclusions]] rule in this run, for audits (env PROY_NO_EXCLUSIONS)")
	root.AddCommand(status, doctor, a.newInitCmd(), a.newConfigCmd(g))
	root.SetFlagErrorFunc(func(_ *cobra.Command, err error) error { return usageErr("%v", err) })
	return root
}

// safeLine sanea (T14) y luego neutraliza secuencias de escape y saltos de
// línea (T16): nada de lo que proy imprime en stderr puede inyectar controles
// de terminal (rutas y mensajes llevan texto de terceros).
func safeLine(s string) string { return report.TerminalSafe(report.Sanitize(s)) }

// warn escribe un aviso a stderr, siempre saneado y seguro para terminal.
func (a *App) warn(format string, args ...any) {
	fmt.Fprintln(a.Stderr, safeLine("proy: "+fmt.Sprintf(format, args...)))
}

func (a *App) loadConfig(cmd *cobra.Command, g *globalFlags) (*config.Config, error) {
	fl := config.Flags{ConfigPath: g.configPath}
	ch := cmd.Flags().Changed
	if ch("root") {
		fl.Roots = g.roots
	}
	if ch("repo") {
		fl.Repos = g.repos
	}
	if ch("offline") {
		fl.Offline = &g.offline
	}
	if ch("trust-repos") {
		fl.TrustRepos = &g.trustRepos
	}
	if ch("fail-on") {
		fl.FailOn = &g.failOn
	}
	return config.Load(config.Options{
		Flags: fl, Getenv: a.Getenv, UserConfigDir: a.UserConfigDir, Cwd: a.Cwd, Home: a.Home, Now: a.Now,
	})
}

// boolOption resuelve un flag booleano de doctor: el flag gana a la variable de
// entorno; una variable que no sea booleana es un error de uso.
func (a *App) boolOption(cmd *cobra.Command, flag string, val bool, env string) (bool, error) {
	if cmd.Flags().Changed(flag) {
		return val, nil
	}
	if v := a.Getenv(env); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return false, usageErr("%s must be a boolean", env)
		}
		return b, nil
	}
	return val, nil
}

// splitExclusions separa las reglas vigentes de las caducadas con la fecha UTC
// de hoy (ADR-0005 §1: caduca al terminar el día `until` en UTC) y avisa de
// cada caducada. Las vigentes se pasan a doctor con su índice base 1.
func (a *App) splitExclusions(rules []config.Exclusion) []doctor.Exclusion {
	n := a.Now().UTC()
	today := time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, time.UTC)
	var live []doctor.Exclusion
	for _, r := range rules {
		if until, ok := r.UntilTime(); ok && until.Before(today) {
			a.warn("warning: exclusion #%d (%s) expired on %s; its findings are reported again", r.Index, r.Check, *r.UntilString())
			continue
		}
		live = append(live, doctor.Exclusion{
			Index: r.Index, Check: r.Check, Repo: r.Repo, Subject: r.Subject, Reason: r.Reason, Until: r.UntilString(),
		})
	}
	return live
}

// exclusionNotices escribe en stderr los avisos de las exclusiones aplicadas:
// los excluidos high/critical, los rechazados por el control de ejecución y las
// reglas vigentes que no casaron con nada (solo si su check terminó en ran).
func (a *App) exclusionNotices(dr doctor.Result, live []doctor.Exclusion) {
	high := 0
	for _, e := range dr.Excluded {
		if e.Finding.Severity == doctor.SevHigh || e.Finding.Severity == doctor.SevCritical {
			high++
		}
	}
	if high > 0 {
		a.warn("warning: %d high/critical finding(s) excluded by configuration", high)
	}
	for _, w := range dr.Warnings {
		a.warn("%s", w)
	}
	ran := map[string]bool{}
	for _, c := range dr.ChecksRun {
		ran[c.Check] = c.Status == doctor.StatusRan
	}
	for _, r := range live {
		if ran[r.Check] && !dr.UsedRules[r.Index] {
			a.warn("notice: exclusion #%d (%s) matched no finding", r.Index, r.Check)
		}
	}
}

// run es el cuerpo común de status y doctor: valida la configuración, el
// entorno (git >= 2.44, binarios seguros) y el descubrimiento. doctor se apoya
// en status (git y PRs abiertos) y comparte con él el cliente de gh.
func (a *App) run(cmd *cobra.Command, g *globalFlags, kind string) error {
	cfg, err := a.loadConfig(cmd, g)
	if err != nil {
		return usageErr("%v", err)
	}
	if cfg.DefaultRoot {
		if cfg.Path == "" {
			a.warn("no configuration found; scanning the current directory (depth %d)", cfg.Scan.MaxDepth)
			fmt.Fprintln(a.Stderr, HintInit)
		} else {
			a.warn("no roots or repos configured; scanning the current directory (depth %d)", cfg.Scan.MaxDepth)
		}
	}
	if cfg.TrustRepos {
		a.warn("warning: --trust-repos trusts EVERY repository of this run")
	}

	// T09: binarios resueltos una vez, fuera de toda raíz o repo escaneado.
	forbidden := append(append([]string{}, cfg.Scan.Roots...), cfg.Scan.Repos...)
	resolved := a.Resolve(runner.ResolveOptions{ForbiddenRoots: forbidden})
	if p := resolved.Problems[runner.Git]; p != nil {
		return usageErr("git is required: %v", p)
	}
	if p := resolved.Problems[runner.GH]; p != nil && cfg.GitHub.Enabled && !cfg.Offline && !errors.Is(p, runner.ErrToolMissing) {
		a.warn("warning: gh is not used: %v", p) // p. ej. gh dentro de una raíz escaneada (T09)
	}
	timeout := time.Duration(cfg.Doctor.TimeoutSeconds) * time.Second
	rn := a.NewRunner(resolved, timeout, forbidden)
	if _, err := runner.CheckGitVersion(cmd.Context(), rn); err != nil {
		return usageErr("%v", err)
	}

	found, err := discover.Find(discover.Options{
		Roots: cfg.Scan.Roots, Repos: cfg.Scan.Repos, MaxDepth: cfg.Scan.MaxDepth,
		Exclude: cfg.Scan.Exclude, Ignore: cfg.Scan.Ignore,
	})
	if err != nil {
		return usageErr("%v", err)
	}
	for _, w := range found.Warnings {
		a.warn("warning: %s", w)
	}

	now := a.Now().UTC().Format(time.RFC3339)
	home, _ := a.Home()
	var out any
	var rendered func(io.Writer) error
	var code int
	switch kind {
	case report.KindStatus:
		r := report.NewStatus(Version(), now, cfg.Offline)
		repos, err := status.Build(cmd.Context(), found.Repos, status.Options{
			Runner: rn, GitHubHost: cfg.GitHub.Host, GitHubDisabled: !cfg.GitHub.Enabled, LongLivedBranches: cfg.GitHub.LongLivedBranches, Offline: cfg.Offline,
		})
		if err != nil {
			return err // cancelación: Execute responde 130
		}
		r.Repos = repos
		code = a.statusExit(repos, home)
		report.SanitizeAll(&r, home)
		out, rendered = r, func(w io.Writer) error { return report.RenderStatus(w, r) }
	default:
		showExcluded, err := a.boolOption(cmd, "show-excluded", g.showExcluded, "PROY_SHOW_EXCLUDED")
		if err != nil {
			return err
		}
		noExclusions, err := a.boolOption(cmd, "no-exclusions", g.noExclusions, "PROY_NO_EXCLUSIONS")
		if err != nil {
			return err
		}
		var live []doctor.Exclusion
		if !noExclusions {
			live = a.splitExclusions(cfg.Doctor.Exclusions)
		}
		r := report.NewDoctor(Version(), now, cfg.Offline)
		gh := ghx.New(rn, cfg.GitHub.Host, cfg.GitHub.LongLivedBranches)
		repos, err := status.Build(cmd.Context(), found.Repos, status.Options{
			Runner: rn, GitHubHost: cfg.GitHub.Host, GitHubDisabled: !cfg.GitHub.Enabled, LongLivedBranches: cfg.GitHub.LongLivedBranches,
			Offline: cfg.Offline, Client: gh,
		})
		if err != nil {
			return err
		}
		dr, err := doctor.Run(cmd.Context(), repos, doctor.Options{
			Runner: rn, GH: gh, Offline: cfg.Offline, GitHubDisabled: !cfg.GitHub.Enabled,
			LongLivedBranches: cfg.GitHub.LongLivedBranches, Checks: cfg.Doctor.Checks,
			Deps:       doctor.DepsOptions{Trusted: cfg.IsTrusted, OSV: cfg.Deps.OSV, OSVAllowPrivate: cfg.OSVAllowedPrivate},
			Exclusions: live,
		})
		if err != nil {
			return err
		}
		r.Repos, r.ChecksRun, r.Summary, r.Findings, r.Excluded = dr.Repos, dr.ChecksRun, dr.Summary, dr.Findings, dr.Excluded
		code = a.doctorExit(dr, home, cfg.Doctor.FailOn)
		a.exclusionNotices(dr, live)
		report.SanitizeAll(&r, home)
		out, rendered = r, func(w io.Writer) error {
			return report.RenderDoctorOptions(w, r, report.RenderOptions{ShowExcluded: showExcluded})
		}
	}
	if g.json {
		if err := writeJSON(a.Stdout, out); err != nil {
			return &exitError{code: ExitTotal, msg: "cannot write output: " + err.Error()}
		}
	} else if err := rendered(a.Stdout); err != nil {
		return &exitError{code: ExitTotal, msg: "cannot write output: " + err.Error()}
	}
	if code != ExitOK {
		return &exitError{code: code}
	}
	return nil
}

// statusExit avisa por stderr de cada repo con errores y calcula el código:
// algún repo con error = 3 (parcial); ningún repo procesado = 4 (total).
func (a *App) statusExit(repos []report.Repo, home string) int {
	ok, failed := status.Counts(repos)
	for _, r := range repos {
		for _, e := range r.Errors {
			a.warn("warning: %s: %s: %s", report.ShortenHome(r.Path, home), e.Code, e.Message)
		}
	}
	switch {
	case failed == 0 && status.PartialGitHub(repos):
		return Combine(ExitOK, ExitPartial) // faltan PRs de algún repo, pero git está completo
	case failed == 0:
		return ExitOK
	case ok == 0:
		return Combine(ExitOK, ExitTotal)
	}
	return Combine(ExitOK, ExitPartial)
}

// doctorExit combina los códigos de doctor: los de status (repos con error,
// gh_*), 3 si algún check terminó en error y 1 si hay hallazgos con severidad
// >= --fail-on. Gana el de mayor prioridad (ADR-0002 §5).
func (a *App) doctorExit(dr doctor.Result, home, failOn string) int {
	repos := make([]report.Repo, len(dr.Repos))
	for i, r := range dr.Repos {
		repos[i] = report.Repo{Path: r.Path, Name: r.Name, Errors: r.Errors}
	}
	code := a.statusExit(repos, home)
	for _, c := range dr.ChecksRun {
		if c.Status == doctor.StatusError {
			a.warn("warning: check %s failed: %s", c.Check, derefStr(c.Reason))
			code = Combine(code, ExitPartial)
		}
	}
	for _, f := range dr.Findings {
		if doctor.AtLeast(f.Severity, failOn) {
			return Combine(code, ExitFindings)
		}
	}
	return code
}

func derefStr(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
