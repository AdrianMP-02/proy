// Package gitx lee el estado de un repo a través de runner.Runner: parseo de
// `git status --porcelain=v2 --branch -z`, `stash list`, último commit y
// remoto origin saneado. Solo lectura; nunca importa os/exec (ADR-0003).
package gitx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/AdrianMP-02/proy/internal/runner"
)

// Status es el resultado de parsear `git status --porcelain=v2 --branch -z`.
type Status struct {
	OID        string  // oid completo de HEAD; "" si el repo no tiene commits
	Branch     *string // nil con HEAD separado
	Detached   bool
	Unborn     bool    // repo recién iniciado, sin commits
	Upstream   *string // nil sin upstream
	Ahead      *int    // nil sin upstream o con upstream desaparecido
	Behind     *int
	Staged     int
	Unstaged   int
	Untracked  int
	Conflicted int
}

// Commit es el último commit (sin autor ni email).
type Commit struct {
	SHA         string // abreviado
	CommittedAt string // RFC 3339 en UTC
}

// Remote es el remoto origin sin credenciales.
type Remote struct {
	Name, Host, Owner, Repo string
}

// Info es todo lo que se lee de un repo.
type Info struct {
	Status
	StashCount int
	LastCommit *Commit // nil si no hay commits
	Remote     *Remote // nil sin origin o con URL no interpretable
}

// ParseStatus interpreta la salida de `git status --porcelain=v2 --branch -z`.
func ParseStatus(out []byte) (Status, error) {
	var st Status
	recs := bytes.Split(out, []byte{0})
	for i := 0; i < len(recs); i++ {
		rec := string(recs[i])
		if rec == "" {
			continue
		}
		switch rec[0] {
		case '#':
			if err := st.header(rec); err != nil {
				return st, err
			}
		case '1', '2':
			x, y, err := xy(rec)
			if err != nil {
				return st, err
			}
			st.count(x, y)
			if rec[0] == '2' {
				i++ // el registro siguiente es la ruta original del renombrado
			}
		case 'u':
			st.Conflicted++
		case '?':
			st.Untracked++
		case '!': // ignorados: no se piden, pero no son un error
		default:
			return st, fmt.Errorf("unexpected status record %q", truncate(rec, 16))
		}
	}
	return st, nil
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

func xy(rec string) (x, y byte, err error) {
	f := strings.SplitN(rec, " ", 3)
	if len(f) < 3 || len(f[1]) != 2 {
		return 0, 0, fmt.Errorf("malformed status record %q", truncate(rec, 16))
	}
	return f[1][0], f[1][1], nil
}

func (s *Status) count(x, y byte) {
	if x != '.' {
		s.Staged++
	}
	if y != '.' {
		s.Unstaged++
	}
}

func (s *Status) header(rec string) error {
	key, val, _ := strings.Cut(strings.TrimPrefix(rec, "# "), " ")
	switch key {
	case "branch.oid":
		if val == "(initial)" {
			s.Unborn = true
		} else {
			s.OID = val
		}
	case "branch.head":
		if val == "(detached)" {
			s.Detached = true
		} else {
			b := val
			s.Branch = &b
		}
	case "branch.upstream":
		u := val
		s.Upstream = &u
	case "branch.ab":
		var a, b int
		if _, err := fmt.Sscanf(val, "+%d -%d", &a, &b); err != nil {
			return fmt.Errorf("malformed branch.ab %q", truncate(val, 32))
		}
		s.Ahead, s.Behind = &a, &b
	}
	return nil
}

// GitError es un fallo de git (código de salida distinto de 0).
type GitError struct {
	Op       string
	ExitCode int
	Stderr   string // saneado y truncado
}

func (e *GitError) Error() string { return fmt.Sprintf("git %s exited %d", e.Op, e.ExitCode) }

// DubiousOwnership indica que git rechazó el repo por propietario distinto.
func (e *GitError) DubiousOwnership() bool { return IsDubiousOwnership(e.Stderr) }

// IsDubiousOwnership reconoce el mensaje de git (`safe.directory`). proy nunca
// añade safe.directory (ADR-0003 T10).
func IsDubiousOwnership(stderr string) bool { return strings.Contains(stderr, "dubious ownership") }

// run ejecuta un comando de lectura y exige código 0.
func run(ctx context.Context, r runner.Runner, dir, op string, args ...string) ([]byte, error) {
	res, err := r.Run(ctx, runner.Request{Tool: runner.Git, Dir: dir, Args: args})
	if err != nil {
		return nil, err
	}
	if res.ExitCode != 0 {
		return nil, &GitError{Op: op, ExitCode: res.ExitCode, Stderr: res.SafeStderr()}
	}
	return res.Stdout, nil
}

// Read recopila status, stash, último commit y remoto de dir. Cualquier fallo
// es fatal para el repo, salvo un origin ausente: `remote get-url` sale con
// código 2 solo en ese caso, y es el único código que se tolera.
func Read(ctx context.Context, r runner.Runner, dir string) (Info, error) {
	var info Info
	out, err := run(ctx, r, dir, "status", "status", "--porcelain=v2", "--branch", "--ignore-submodules=all", "-z")
	if err != nil {
		return info, err
	}
	if info.Status, err = ParseStatus(out); err != nil {
		return info, err
	}

	if out, err = run(ctx, r, dir, "stash list", "stash", "list"); err != nil {
		return info, err
	}
	info.StashCount = CountStashes(out)

	if !info.Unborn {
		if out, err = run(ctx, r, dir, "log", "log", "-1", runner.LogFormatShort); err != nil {
			return info, err
		}
		if info.LastCommit, err = ParseCommit(out); err != nil {
			return info, err
		}
	}

	res, err := r.Run(ctx, runner.Request{Tool: runner.Git, Dir: dir, Args: []string{"remote", "get-url", "origin"}})
	if err != nil {
		return info, err
	}
	switch res.ExitCode {
	case 0:
		info.Remote = ParseRemote("origin", strings.TrimSpace(string(res.Stdout)))
	case 2: // sin remoto origin
	default:
		return info, &GitError{Op: "remote get-url", ExitCode: res.ExitCode, Stderr: res.SafeStderr()}
	}
	return info, nil
}

// CountStashes cuenta las entradas de `git stash list`.
func CountStashes(out []byte) int {
	n := 0
	for _, l := range strings.Split(string(out), "\n") {
		if strings.HasPrefix(l, "stash@{") {
			n++
		}
	}
	return n
}

// ParseCommit interpreta `log -1 --format=%h%x1f%cI`.
func ParseCommit(out []byte) (*Commit, error) {
	sha, date, ok := strings.Cut(strings.TrimSpace(string(out)), "\x1f")
	if !ok || sha == "" {
		return nil, errors.New("malformed git log output")
	}
	t, err := time.Parse(time.RFC3339, date)
	if err != nil {
		return nil, fmt.Errorf("malformed commit date: %w", err)
	}
	return &Commit{SHA: sha, CommittedAt: t.UTC().Format(time.RFC3339)}, nil
}

// HasRemote indica si el repo tiene configurado algún remoto (cualquier
// `remote.<n>.url`). Solo así un repo cuenta como «sin remoto» para osv-scanner
// (ADR-0003 §C.1): un origin ausente con otro remoto, o con una URL que proy
// no interpreta, no es un repo sin remoto. `git config --get-regexp` sale con
// 1 si no hay coincidencias.
func HasRemote(ctx context.Context, r runner.Runner, dir string) (bool, error) {
	res, err := r.Run(ctx, runner.Request{Tool: runner.Git, Dir: dir, Args: []string{"config", "--get-regexp", `^remote\..*\.(url|pushurl)$`}})
	if err != nil {
		return false, err
	}
	switch res.ExitCode {
	case 0:
		return true, nil
	case 1:
		return false, nil
	}
	return false, &GitError{Op: "config", ExitCode: res.ExitCode, Stderr: res.SafeStderr()}
}
