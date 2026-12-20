package ghx_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/AdrianMP-02/proy/internal/ghx"
	"github.com/AdrianMP-02/proy/internal/runner"
)

func mergedPR(n int, head, oid, mergedAt string) string {
	return fmt.Sprintf(`{"number":%d,"title":"t","url":"","state":"MERGED","isDraft":false,"headRefName":%q,"baseRefName":"main",`+
		`"isCrossRepository":false,"updatedAt":"2026-12-05T09:00:00Z","mergedAt":%q,"headRefOid":%q}`, n, head, mergedAt, oid)
}

const oid40 = "0123456789abcdef0123456789abcdef01234567"

func TestMergedInvocationAndParsing(t *testing.T) {
	f := newFake(out(list(mergedPR(3, "feat", strings.ToUpper(oid40), "2026-12-01T10:00:00+02:00"))), nil)
	c := ghx.New(f, "github.com", nil)
	res := c.MergedPullRequests(context.Background(), rm("o", "r"))
	want := "pr list -R github.com/o/r --state merged --json number,title,url,state,isDraft,headRefName,baseRefName,isCrossRepository,updatedAt,mergedAt,headRefOid --limit 1000"
	if got := strings.Join(f.reqs[0].Args, " "); got != want {
		t.Errorf("invocación: %s", got)
	}
	if res.Status != "ok" || res.Err != nil || len(res.PRs) != 1 {
		t.Fatalf("%+v", res)
	}
	p := res.PRs[0]
	if p.State != "merged" || p.HeadOID != oid40 || p.MergedAt != "2026-12-01T08:00:00Z" || p.StackedOn != nil {
		t.Errorf("%+v", p)
	}
	// Caché independiente por estado: otra consulta de merged no repite; open sí es otra.
	c.MergedPullRequests(context.Background(), rm("o", "r"))
	c.PullRequests(context.Background(), rm("o", "r"))
	if len(f.reqs) != 2 {
		t.Errorf("llamadas = %d, quiero 2", len(f.reqs))
	}
}

func TestMergedMalformedEntriesAreSkipped(t *testing.T) {
	bad := []string{
		mergedPR(1, "a", "nothex", "2026-12-01T10:00:00Z"),
		mergedPR(2, "b", oid40, "not a date"),
		strings.Replace(mergedPR(3, "c", oid40, "2026-12-01T10:00:00Z"), "MERGED", "OPEN", 1),
		mergedPR(4, "ok", oid40, "2026-12-01T10:00:00Z"),
	}
	res := ghx.New(newFake(out(list(bad...)), nil), "github.com", nil).MergedPullRequests(context.Background(), rm("o", "r"))
	if len(res.PRs) != 1 || res.PRs[0].Number != 4 || res.Err == nil || res.Err.Code != ghx.CodeMalformed {
		t.Errorf("%+v", res)
	}
}

func TestMergedTruncatedAtLimit(t *testing.T) {
	var prs []string
	for i := 1; i <= ghx.MergedLimit; i++ {
		prs = append(prs, mergedPR(i, "h", oid40, "2026-12-01T10:00:00Z"))
	}
	res := ghx.New(newFake(out(list(prs...)), nil), "github.com", nil).MergedPullRequests(context.Background(), rm("o", "r"))
	if res.Err == nil || res.Err.Code != ghx.CodeTruncated || !strings.Contains(res.Err.Message, "merged") || len(res.PRs) != ghx.MergedLimit {
		t.Errorf("%+v", res.Err)
	}
}

func TestMergedNotGitHub(t *testing.T) {
	f := newFake(out("[]"), nil)
	res := ghx.New(f, "github.com", nil).MergedPullRequests(context.Background(), nil)
	if res.Status != ghx.StatusNotGitHub || len(f.reqs) != 0 {
		t.Errorf("%+v", res)
	}
}

func TestParseScopes(t *testing.T) {
	cases := []struct {
		name   string
		in     string
		scopes []string
		ok     bool
	}{
		{"crlf", "HTTP/2.0 200 OK\r\nX-Oauth-Scopes: repo, read:org , delete_repo\r\nX-Other: x\r\n\r\n{\"login\":\"u\"}", []string{"repo", "read:org", "delete_repo"}, true},
		{"lf and case", "HTTP/1.1 200 OK\nx-oauth-scopes: repo\n\n{}", []string{"repo"}, true},
		{"empty header", "HTTP/2.0 200 OK\r\nX-Oauth-Scopes: \r\n\r\n{}", []string{}, true},
		{"absent", "HTTP/2.0 200 OK\r\nContent-Type: x\r\n\r\n{}", []string{}, false},
		{"header only in body", "HTTP/2.0 200 OK\r\n\r\nX-Oauth-Scopes: repo", []string{}, false},
		{"invalid names dropped", "HTTP/2.0 200 OK\r\nX-Oauth-Scopes: repo, a b, $(x), ok_1\r\n\r\n", []string{"repo", "ok_1"}, true},
	}
	for _, tc := range cases {
		got, ok := ghx.ParseScopes([]byte(tc.in))
		if ok != tc.ok || !reflect.DeepEqual(got, tc.scopes) {
			t.Errorf("%s: %v %v, quiero %v %v", tc.name, got, ok, tc.scopes, tc.ok)
		}
	}
	var many []string
	for i := 0; i < 300; i++ {
		many = append(many, fmt.Sprintf("s%d", i))
	}
	if got, _ := ghx.ParseScopes([]byte("X-Oauth-Scopes: " + strings.Join(many, ",") + "\n\n")); len(got) != 100 {
		t.Errorf("tope de scopes: %d", len(got))
	}
}

func TestAuthScopesInvocationAndCache(t *testing.T) {
	f := newFake(out("HTTP/2.0 200 OK\r\nX-Oauth-Scopes: repo\r\n\r\n{}"), nil)
	c := ghx.New(f, "github.com", nil)
	for range 3 {
		if r := c.AuthScopes(context.Background()); r.Status != "ok" || !r.HasHeader || !reflect.DeepEqual(r.Scopes, []string{"repo"}) {
			t.Fatalf("%+v", r)
		}
	}
	if len(f.reqs) != 1 || strings.Join(f.reqs[0].Args, " ") != "api -i user" {
		t.Errorf("%v", f.reqs)
	}
	// Host distinto: --hostname, nunca GH_HOST.
	f = newFake(out("HTTP/2.0 200 OK\r\n\r\n"), nil)
	r := ghx.New(f, "GHE.example.com", nil).AuthScopes(context.Background())
	if strings.Join(f.reqs[0].Args, " ") != "api --hostname ghe.example.com -i user" || r.HasHeader {
		t.Errorf("%v %+v", f.reqs[0].Args, r)
	}
}

func TestAuthScopesFailures(t *testing.T) {
	cases := []struct {
		name   string
		res    runner.Result
		err    error
		status string
		code   string
	}{
		{"missing", runner.Result{}, runner.ErrToolMissing, ghx.StatusGHMissing, ghx.CodeMissing},
		{"timeout", runner.Result{}, runner.ErrTimeout, ghx.StatusError, ghx.CodeTimeout},
		{"output", runner.Result{}, runner.ErrOutputLimit, ghx.StatusError, ghx.CodeOutputLimit},
		{"other", runner.Result{}, errors.New("boom"), ghx.StatusError, ghx.CodeError},
		{"unauth", runner.Result{ExitCode: 4, Stderr: []byte("gh auth login")}, nil, ghx.StatusGHUnauthenticated, ghx.CodeUnauthenticated},
		{"rate", runner.Result{ExitCode: 1, Stderr: []byte("API rate limit exceeded")}, nil, ghx.StatusRateLimited, ghx.CodeRateLimited},
	}
	for _, tc := range cases {
		r := ghx.New(newFake(tc.res, tc.err), "github.com", nil).AuthScopes(context.Background())
		if r.Status != tc.status || r.Err == nil || r.Err.Code != tc.code || r.HasHeader {
			t.Errorf("%s: %+v", tc.name, r)
		}
	}
	// Host no válido para la lista blanca: no se invoca gh.
	f := newFake(out(""), nil)
	if r := ghx.New(f, "-evil", nil).AuthScopes(context.Background()); r.Err == nil || len(f.reqs) != 0 {
		t.Errorf("%+v", r)
	}
}

func TestCleanRef(t *testing.T) {
	if ghx.CleanRef("feat/\u202ex\x1b[31m") != "feat/x" {
		t.Error("CleanRef no sanea")
	}
}

// Sin repo (la consulta de scopes no tiene owner/repo) el mensaje es neutro:
// no dice «this repository» ni sugiere `git remote -v`.
func TestAuthScopesNeutralMessages(t *testing.T) {
	cases := map[string]struct{ stderr, want string }{
		"404": {
			"HTTP 404: Not Found (https://api.github.com/user)",
			`GitHub returned "not found" for this request: this gh login may lack access to it (check "gh auth status")`,
		},
		"saml 403": {
			"HTTP 403: Resource protected by organization SAML enforcement.",
			`GitHub denied access: the organisation requires SSO authorisation for this token (check "gh auth status")`,
		},
	}
	for name, tc := range cases {
		r := ghx.New(newFake(runner.Result{ExitCode: 1, Stderr: []byte(tc.stderr)}, nil), "github.com", nil).AuthScopes(context.Background())
		if r.Status != ghx.StatusError || r.Err == nil || r.Err.Code != ghx.CodeError || r.Err.Message != tc.want {
			t.Errorf("%s: %+v", name, r.Err)
		}
	}
}
