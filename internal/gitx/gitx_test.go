package gitx_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/AdrianMP-02/proy/internal/gitx"
	"github.com/AdrianMP-02/proy/internal/runner"
)

func z(recs ...string) []byte { return []byte(strings.Join(recs, "\x00") + "\x00") }

func TestParseStatus(t *testing.T) {
	out := z(
		"# branch.oid 0123456789abcdef0123456789abcdef01234567",
		"# branch.head feat/x y",
		"# branch.upstream origin/feat/x y",
		"# branch.ab +3 -2",
		"1 .M N... 100644 100644 100644 h1 h2 unstaged file.txt",
		"1 M. N... 100644 100644 100644 h1 h2 staged.txt",
		"1 MM N... 100644 100644 100644 h1 h2 both.txt",
		"2 R. N... 100644 100644 100644 h1 h2 R100 new name.txt", "old name.txt",
		"u UU N... 100644 100644 100644 100644 h1 h2 h3 conflict.txt",
		"? untracked 1.txt",
		"? untracked 2.txt",
		"! ignored.txt",
	)
	st, err := gitx.ParseStatus(out)
	if err != nil {
		t.Fatal(err)
	}
	if st.Branch == nil || *st.Branch != "feat/x y" || st.Detached || st.Unborn {
		t.Errorf("rama: %+v", st)
	}
	if st.Upstream == nil || *st.Upstream != "origin/feat/x y" || *st.Ahead != 3 || *st.Behind != 2 {
		t.Errorf("upstream: %+v", st)
	}
	// staged: staged.txt, both.txt, rename = 3; unstaged: unstaged.txt, both.txt = 2.
	if st.Staged != 3 || st.Unstaged != 2 || st.Untracked != 2 || st.Conflicted != 1 {
		t.Errorf("contadores: %+v", st)
	}
	if st.OID == "" {
		t.Error("sin oid")
	}
}

func TestParseStatusEdgeCases(t *testing.T) {
	det, err := gitx.ParseStatus(z("# branch.oid abc", "# branch.head (detached)"))
	if err != nil || !det.Detached || det.Branch != nil || det.Upstream != nil || det.Ahead != nil {
		t.Errorf("detached: %+v %v", det, err)
	}
	un, err := gitx.ParseStatus(z("# branch.oid (initial)", "# branch.head main"))
	if err != nil || !un.Unborn || un.OID != "" || *un.Branch != "main" {
		t.Errorf("unborn: %+v %v", un, err)
	}
	// Upstream desaparecido: hay upstream pero no branch.ab.
	gone, err := gitx.ParseStatus(z("# branch.oid abc", "# branch.head main", "# branch.upstream origin/main"))
	if err != nil || gone.Upstream == nil || gone.Ahead != nil || gone.Behind != nil {
		t.Errorf("upstream gone: %+v %v", gone, err)
	}
	if st, err := gitx.ParseStatus(nil); err != nil || st != (gitx.Status{}) {
		t.Errorf("vacío: %+v %v", st, err)
	}
	for _, bad := range [][]byte{z("Z weird"), z("1 X"), z("# branch.ab nonsense"), z("2 R.")} {
		if _, err := gitx.ParseStatus(bad); err == nil {
			t.Errorf("%q debe fallar", bad)
		}
	}
}

func TestCountStashes(t *testing.T) {
	if n := gitx.CountStashes([]byte("stash@{0}: WIP on main: abc x\nstash@{1}: On y: z\n")); n != 2 {
		t.Errorf("n = %d", n)
	}
	if n := gitx.CountStashes(nil); n != 0 {
		t.Errorf("n = %d", n)
	}
}

func TestParseCommit(t *testing.T) {
	c, err := gitx.ParseCommit([]byte("abc1234\x1f2026-12-05T20:02:11+02:00\n"))
	if err != nil || c.SHA != "abc1234" || c.CommittedAt != "2026-12-05T18:02:11Z" {
		t.Errorf("%+v %v", c, err)
	}
	for _, bad := range []string{"", "abc", "abc\x1fnotadate", "\x1f2026-12-05T20:02:11Z"} {
		if _, err := gitx.ParseCommit([]byte(bad)); err == nil {
			t.Errorf("%q debe fallar", bad)
		}
	}
}

func TestParseRemote(t *testing.T) {
	cases := []struct {
		in   string
		want gitx.Remote
	}{
		{"https://github.com/o/r.git", gitx.Remote{"origin", "github.com", "o", "r"}},
		{"https://user:SECRET@GitHub.com:8443/o/r", gitx.Remote{"origin", "github.com", "o", "r"}},
		{"https://TOKEN@github.com/o/r/", gitx.Remote{"origin", "github.com", "o", "r"}},
		{"ssh://git@github.com:22/o/r.git", gitx.Remote{"origin", "github.com", "o", "r"}},
		{"git@github.com:o/r.git", gitx.Remote{"origin", "github.com", "o", "r"}},
		{"git@gitlab.com:grp/sub/r.git", gitx.Remote{"origin", "gitlab.com", "grp/sub", "r"}},
		{"git://host.example/o/r.git?x=1#f", gitx.Remote{"origin", "host.example", "o", "r"}},
	}
	for _, c := range cases {
		got := gitx.ParseRemote("origin", c.in)
		if got == nil || *got != c.want {
			t.Errorf("ParseRemote(%q) = %+v, quiero %+v", c.in, got, c.want)
		}
		if got != nil && (strings.Contains(got.Host+got.Owner+got.Repo, "SECRET") || strings.Contains(got.Host+got.Owner+got.Repo, "TOKEN")) {
			t.Errorf("credencial en %+v", got)
		}
	}
	for _, none := range []string{
		"https://host.example/o%0a/r", "https://host.example/o/r%0a", "https://host.example/o/r%1b%5b31m", "https://ho%0ast/o/r",
		"git@host.example:o\x1b[31m/r.git", "https://host.example/o/r\u202e.git", "https://host.example/o\u200b/r",
		"https://host.example/../../etc", "https://host.example/o/..", "https://host.example/../r", "https://host.example/./r",
		"git@host.example:../../etc", "", "/srv/git/repo.git", "../repo", "file:///srv/repo.git", "https://host/", "https://host/onlyone", "https://", "C:/x", "u:SECRET@host.example:o/r",
	} {
		if got := gitx.ParseRemote("origin", none); got != nil {
			t.Errorf("ParseRemote(%q) = %+v, quiero nil", none, got)
		}
	}
}

const (
	statusArgs = "status --porcelain=v2 --branch --ignore-submodules=all -z"
)

func fake(status string, stash string, log string, remote runner.Result) *runner.Fake {
	f := &runner.Fake{}
	f.On(runner.Result{Stdout: []byte(status)}, nil, runner.Git, strings.Fields(statusArgs)...)
	f.On(runner.Result{Stdout: []byte(stash)}, nil, runner.Git, "stash", "list")
	f.On(runner.Result{Stdout: []byte(log)}, nil, runner.Git, "log", "-1", runner.LogFormatShort)
	f.On(remote, nil, runner.Git, "remote", "get-url", "origin")
	return f
}

func TestReadWithFake(t *testing.T) {
	f := fake(string(z("# branch.oid abc", "# branch.head main", "? x")), "stash@{0}: a\n",
		"abc1234\x1f2026-12-05T18:02:11Z\n", runner.Result{Stdout: []byte("https://u:p@github.com/o/r.git\n")})
	info, err := gitx.Read(context.Background(), f, "/repo")
	if err != nil {
		t.Fatal(err)
	}
	if info.StashCount != 1 || info.Untracked != 1 || info.LastCommit.SHA != "abc1234" || info.Remote.Owner != "o" {
		t.Errorf("%+v", info)
	}
	// Sin origin (código 2): sin error y remoto nil.
	f = fake(string(z("# branch.oid abc", "# branch.head main")), "", "abc1234\x1f2026-12-05T18:02:11Z\n", runner.Result{ExitCode: 2})
	if info, err = gitx.Read(context.Background(), f, "/repo"); err != nil || info.Remote != nil {
		t.Errorf("sin remoto: %+v %v", info, err)
	}
	// Repo sin commits: no se pide el log.
	f = &runner.Fake{}
	f.On(runner.Result{Stdout: z("# branch.oid (initial)", "# branch.head main")}, nil, runner.Git, strings.Fields(statusArgs)...)
	f.On(runner.Result{}, nil, runner.Git, "stash", "list")
	f.On(runner.Result{ExitCode: 2}, nil, runner.Git, "remote", "get-url", "origin")
	if info, err = gitx.Read(context.Background(), f, "/repo"); err != nil || info.LastCommit != nil || !info.Unborn {
		t.Errorf("unborn: %+v %v", info, err)
	}
}

func TestReadErrors(t *testing.T) {
	ctx := context.Background()
	f := &runner.Fake{}
	f.On(runner.Result{ExitCode: 128, Stderr: []byte("fatal: detected dubious ownership in repository")}, nil, runner.Git, strings.Fields(statusArgs)...)
	_, err := gitx.Read(ctx, f, "/r")
	var ge *gitx.GitError
	if !errors.As(err, &ge) || !ge.DubiousOwnership() || ge.ExitCode != 128 || !strings.Contains(err.Error(), "status") {
		t.Errorf("err = %v", err)
	}
	boom := errors.New("boom")
	f = &runner.Fake{}
	f.On(runner.Result{}, boom, runner.Git, strings.Fields(statusArgs)...)
	if _, err = gitx.Read(ctx, f, "/r"); !errors.Is(err, boom) {
		t.Errorf("err = %v", err)
	}
	// Fallos en cada paso posterior.
	ok := string(z("# branch.oid abc", "# branch.head main"))
	for name, tc := range map[string]*runner.Fake{
		"stash exit":  fake(ok, "", "", runner.Result{}).On(runner.Result{ExitCode: 1}, nil, runner.Git, "stash", "list"),
		"stash err":   fake(ok, "", "", runner.Result{}).On(runner.Result{}, boom, runner.Git, "stash", "list"),
		"log exit":    fake(ok, "", "", runner.Result{}).On(runner.Result{ExitCode: 128}, nil, runner.Git, "log", "-1", runner.LogFormatShort),
		"log garbage": fake(ok, "", "garbage", runner.Result{}),
		"remote err":  fake(ok, "", "abc\x1f2026-12-05T18:02:11Z", runner.Result{}).On(runner.Result{}, boom, runner.Git, "remote", "get-url", "origin"),
		"remote 128":  fake(ok, "", "abc\x1f2026-12-05T18:02:11Z", runner.Result{ExitCode: 128}),
		"bad status":  fake("Z nope\x00", "", "", runner.Result{}),
	} {
		if _, err := gitx.Read(ctx, tc, "/r"); err == nil {
			t.Errorf("%s: esperaba error", name)
		}
	}
}

func TestHasRemote(t *testing.T) {
	ctx := context.Background()
	args := []string{"config", "--get-regexp", `^remote\..*\.(url|pushurl)$`}
	for name, tc := range map[string]struct {
		res  runner.Result
		want bool
		err  bool
	}{
		"has remote": {runner.Result{Stdout: []byte("remote.upstream.url https://x/y.git\n")}, true, false},
		"none":       {runner.Result{ExitCode: 1}, false, false},
		"error":      {runner.Result{ExitCode: 128, Stderr: []byte("fatal")}, false, true},
	} {
		t.Run(name, func(t *testing.T) {
			f := (&runner.Fake{}).On(tc.res, nil, runner.Git, args...)
			got, err := gitx.HasRemote(ctx, f, "/r")
			if got != tc.want || (err != nil) != tc.err {
				t.Errorf("%v %v", got, err)
			}
		})
	}
}
