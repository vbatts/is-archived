package gitlab

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"regexp"
	"testing"

	"github.com/vbatts/is-archived/pkg/check"
)

func mustURL(t *testing.T, s string) *url.URL {
	t.Helper()
	u, err := url.Parse(s)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func TestProjectPathCandidates(t *testing.T) {
	cases := map[string][]string{
		"https://gitlab.com/o/r":                     {"o/r"},
		"https://gitlab.com/o/r.git":                 {"o/r"},
		"https://gitlab.com/o/r/":                    {"o/r"},
		"https://gitlab.com/group/sub/r":             {"group/sub/r", "group/sub"},
		"https://gitlab.com/o/r/-/tree/main/pkg":     {"o/r"},
		"https://gitlab.com/group/sub/r/-/blob/x.go": {"group/sub/r", "group/sub"},
		// a Go module path, with a subdirectory and major version
		"https://gitlab.com/o/r/pkg/v2": {"o/r/pkg/v2", "o/r/pkg", "o/r"},
		"https://gitlab.com/o":          {},
		"https://gitlab.com/":           {},
	}
	for in, exp := range cases {
		got := projectPathCandidates(mustURL(t, in))
		if len(got) == 0 && len(exp) == 0 {
			continue
		}
		if !reflect.DeepEqual(got, exp) {
			t.Errorf("%q: expected %q, got %q", in, exp, got)
		}
	}

	deep := "https://gitlab.com/a/b/c/d/e/f/g/h/i/j/k/l"
	if got := projectPathCandidates(mustURL(t, deep)); len(got) != maxCandidates {
		t.Errorf("expected candidates capped at %d, got %d", maxCandidates, len(got))
	}
}

func TestAPIScheme(t *testing.T) {
	for in, exp := range map[string]string{
		"https://gitlab.com/o/r":           "https",
		"http://gitlab.example.org/o/r":    "http",
		"git+https://gitlab.com/o/r.git":   "https",
		"ssh://git@gitlab.com/o/r.git":     "https",
		"git+ssh://git@gitlab.com/o/r.git": "https",
	} {
		if got := apiScheme(mustURL(t, in)); got != exp {
			t.Errorf("%q: expected %q, got %q", in, exp, got)
		}
	}
}

// fakeGitLab serves a minimal GraphQL endpoint: it resolves each
// `pN: project(fullPath: $pN)` alias in the query against projects.
func fakeGitLab(t *testing.T, projects map[string]bool, gotAuth *string) *httptest.Server {
	t.Helper()
	aliasRe := regexp.MustCompile(`(p\d+): project\(fullPath: \$(p\d+)\)`)
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/graphql" || r.Method != http.MethodGet {
			http.NotFound(w, r)
			return
		}
		if gotAuth != nil {
			*gotAuth = r.Header.Get("Authorization")
		}
		vars := map[string]string{}
		if err := json.Unmarshal([]byte(r.URL.Query().Get("variables")), &vars); err != nil {
			t.Errorf("bad variables: %s", err)
		}
		data := map[string]interface{}{}
		for _, m := range aliasRe.FindAllStringSubmatch(r.URL.Query().Get("query"), -1) {
			path := vars[m[2]]
			if archived, ok := projects[path]; ok {
				data[m[1]] = Project{FullPath: path, Archived: archived}
			} else {
				data[m[1]] = nil
			}
		}
		json.NewEncoder(w).Encode(map[string]interface{}{"data": data})
	}))
}

func TestFetchProject(t *testing.T) {
	var auth string
	srv := fakeGitLab(t, map[string]bool{
		"o/archived":     true,
		"o/active":       false,
		"group/sub/proj": true,
		"group/sub":      false, // a group-level project of the same prefix
	}, &auth)
	defer srv.Close()

	cases := []struct {
		path     string
		fullPath string // "" for not found
		archived bool
	}{
		{"/o/archived", "o/archived", true},
		{"/o/active.git", "o/active", false},
		{"/o/archived/-/tree/main", "o/archived", true},
		{"/group/sub/proj/pkg/v2", "group/sub/proj", true}, // longest match wins
		{"/o/missing", "", false},
	}
	for _, c := range cases {
		p, err := FetchProject(mustURL(t, srv.URL+c.path), "")
		if err != nil {
			t.Errorf("%q: unexpected error: %s", c.path, err)
			continue
		}
		if c.fullPath == "" {
			if p != nil {
				t.Errorf("%q: expected not found, got %+v", c.path, p)
			}
			continue
		}
		if p == nil || p.FullPath != c.fullPath || p.Archived != c.archived {
			t.Errorf("%q: expected {%s %t}, got %+v", c.path, c.fullPath, c.archived, p)
		}
	}
	if auth != "" {
		t.Errorf("expected no Authorization header without a token, got %q", auth)
	}

	if _, err := FetchProject(mustURL(t, srv.URL+"/o/active"), "s3cret"); err != nil {
		t.Fatal(err)
	}
	if auth != "Bearer s3cret" {
		t.Errorf("expected bearer token to be sent, got %q", auth)
	}
}

func TestRepoers(t *testing.T) {
	gl := fakeGitLab(t, map[string]bool{"o/archived": true, "o/active": false}, nil)
	defer gl.Close()
	notGL := httptest.NewServer(http.NotFoundHandler())
	defer notGL.Close()
	htmlOK := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("<html>not an API</html>"))
	}))
	defer htmlOK.Close()

	// self-hosted wildcard: quietly ignores hosts that aren't GitLab
	for _, c := range []struct {
		url      string
		archived bool
	}{
		{gl.URL + "/o/archived", true},
		{gl.URL + "/o/active", false},
		{gl.URL + "/o/missing", false},
		{notGL.URL + "/o/archived", false},
		{htmlOK.URL + "/o/archived", false},
	} {
		ck := check.Check{PkgName: c.url, VcsUrl: mustURL(t, c.url)}
		if err := (selfHostedRepoer{}).Run(&ck); err != nil {
			t.Errorf("self-hosted %q: unexpected error: %s", c.url, err)
		}
		if ck.Archived != c.archived {
			t.Errorf("self-hosted %q: expected archived=%t, got %t", c.url, c.archived, ck.Archived)
		}
	}

	// gitlab.com: the host is known to be GitLab, so problems are errors
	ck := check.Check{VcsUrl: mustURL(t, gl.URL+"/o/archived")}
	if err := (gitlabRepoer{}).Run(&ck); err != nil || !ck.Archived {
		t.Errorf("expected archived without error; got archived=%t err=%v", ck.Archived, err)
	}
	ck = check.Check{VcsUrl: mustURL(t, gl.URL+"/o/missing")}
	if err := (gitlabRepoer{}).Run(&ck); err == nil {
		t.Errorf("expected an error for a missing project on %s", domain)
	}
	ck = check.Check{VcsUrl: mustURL(t, notGL.URL+"/o/r")}
	if err := (gitlabRepoer{}).Run(&ck); err == nil {
		t.Errorf("expected an error when %s's API is unreachable", domain)
	}
}
