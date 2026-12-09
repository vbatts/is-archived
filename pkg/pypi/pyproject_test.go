package pypi

import (
	"fmt"
	"os"
	"sort"
	"testing"

	"github.com/vbatts/is-archived/pkg/check"
	"github.com/vbatts/is-archived/pkg/types"
)

// stubRepoer stands in for pkg/gh, which only main.go imports, so that
// github.com is a known Repoer domain in these tests.
type stubRepoer struct{}

func (stubRepoer) Domain() string         { return "github.com" }
func (stubRepoer) Run(*check.Check) error { return nil }

func TestMain(m *testing.M) {
	types.RegisterRepoer(stubRepoer{})
	os.Exit(m.Run())
}

// stubPyPI replaces PyPI lookups: every project is reported as living at
// https://github.com/pypi-stub/<name>. It returns the names looked up.
func stubPyPI(t *testing.T, missing ...string) *[]string {
	t.Helper()
	fetched := []string{}
	orig := fetchSingle
	fetchSingle = func(name string) (*Package, error) {
		fetched = append(fetched, name)
		for _, m := range missing {
			if m == name {
				return nil, fmt.Errorf("%q: unexpected status 404 Not Found", name)
			}
		}
		return &Package{Info: Info{
			Name:        name,
			ProjectURLs: map[string]string{"Source": "https://github.com/pypi-stub/" + name},
		}}, nil
	}
	t.Cleanup(func() { fetchSingle = orig })
	return &fetched
}

func TestParseRequirement(t *testing.T) {
	cases := map[string]requirement{
		"requests":                       {Name: "requests"},
		"requests[socks,security]>=2.31": {Name: "requests"},
		"click~=8.0":                     {Name: "click"},
		"  colorama != 0.4.5":            {Name: "colorama"},
		`async-timeout<6.0,>=4.0; python_version < "3.11"`: {Name: "async-timeout"},
		"ruamel.yaml>=0.15":                                    {Name: "ruamel.yaml"},
		"mylib @ git+https://github.com/o/mylib@v1":            {Name: "mylib", URL: "git+https://github.com/o/mylib@v1"},
		`mylib@git+https://github.com/o/mylib ; os_name=="nt"`: {Name: "mylib", URL: "git+https://github.com/o/mylib"},
	}
	for in, exp := range cases {
		got, ok := parseRequirement(in)
		if !ok {
			t.Errorf("%q: failed to parse", in)
			continue
		}
		if got != exp {
			t.Errorf("%q: expected %+v, got %+v", in, exp, got)
		}
	}
	for _, in := range []string{"", "   ", ">=1.0", "-e ."} {
		if r, ok := parseRequirement(in); ok {
			t.Errorf("%q: expected a parse failure, got %+v", in, r)
		}
	}
}

func TestNormalizeName(t *testing.T) {
	for in, exp := range map[string]string{
		"Ruamel.YAML":   "ruamel-yaml",
		"async_timeout": "async-timeout",
		"Foo-._Bar":     "foo-bar",
		"requests":      "requests",
	} {
		if got := normalizeName(in); got != exp {
			t.Errorf("%q: expected %q, got %q", in, exp, got)
		}
	}
}

func TestVcsRepoURL(t *testing.T) {
	cases := map[string]string{
		"git+https://github.com/example/mylib.git@v1.2.0#egg=mylib": "https://github.com/example/mylib",
		"git+https://github.com/example/mylib":                      "https://github.com/example/mylib",
		"git+ssh://git@github.com/example/mylib.git@main":           "https://github.com/example/mylib",
		"git+https://codeberg.org/example/thing/":                   "https://codeberg.org/example/thing",
	}
	for in, exp := range cases {
		u, err := vcsRepoURL(in)
		if err != nil {
			t.Errorf("%q: unexpected error: %s", in, err)
			continue
		}
		if got := u.String(); got != exp {
			t.Errorf("%q: expected %q, got %q", in, exp, got)
		}
	}
	for _, in := range []string{
		"https://example.com/wheelonly-1.0-py3-none-any.whl",
		"file:///tmp/foo",
		"hg+https://example.com/repo",
	} {
		if u, err := vcsRepoURL(in); err == nil {
			t.Errorf("%q: expected an error, got %q", in, u)
		}
	}
}

func TestRepoURLFromProjectURLs(t *testing.T) {
	cases := []struct {
		urls map[string]string
		exp  string
	}{
		// a source-ish label wins over homepage, regardless of map order
		{map[string]string{"Homepage": "https://github.com/o/home", "Source": "https://github.com/o/src"}, "https://github.com/o/src"},
		{map[string]string{"GitHub: repo": "https://github.com/o/r", "GitHub: issues": "https://github.com/o/r/issues"}, "https://github.com/o/r"},
		{map[string]string{"Repository": "https://www.github.com/o/r.git/"}, "https://github.com/o/r"},
		// homepage on a docs site, so nothing usable
		{map[string]string{"Homepage": "https://o.readthedocs.io"}, ""},
		// repository labels on a host no Repoer claims are left for the
		// wildcard (forgejo/gitea) Repoer to probe
		{map[string]string{"Source": "https://codeberg.org/o/r"}, "https://codeberg.org/o/r"},
		{map[string]string{"Repository": "git+https://codeberg.org/o/r.git"}, "https://codeberg.org/o/r"},
		{map[string]string{"Homepage": "https://example.org", "Source Code": "https://git.example.org/o/r/"}, "https://git.example.org/o/r"},
		// ... but a known host still wins
		{map[string]string{"Source": "https://codeberg.org/o/r", "GitHub": "https://github.com/o/r"}, "https://github.com/o/r"},
		// homepage alone is not trusted on an unknown host
		{map[string]string{"Homepage": "https://codeberg.org/o/r"}, ""},
		// not a repository path
		{map[string]string{"Source": "https://codeberg.org/o"}, ""},
		{map[string]string{"Source": "ftp://example.org/o/r"}, ""},
		// falls through an unsupported host to the next label
		{map[string]string{"Source": "https://example.com/o/r", "home_page": "https://github.com/o/r"}, "https://github.com/o/r"},
	}
	for _, c := range cases {
		u := repoURLFromProjectURLs(c.urls)
		got := ""
		if u != nil {
			got = u.String()
		}
		if got != c.exp {
			t.Errorf("%v: expected %q, got %q", c.urls, c.exp, got)
		}
	}
}

func checksByName(t *testing.T, p *PyProject) map[string]string {
	t.Helper()
	cks, err := ToCheckPyProject(p)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, ck := range cks {
		if _, dup := got[ck.PkgName]; dup {
			t.Errorf("duplicate check for %q", ck.PkgName)
		}
		got[ck.PkgName] = ck.VcsUrl.String()
	}
	return got
}

func assertChecks(t *testing.T, got, exp map[string]string) {
	t.Helper()
	for name, url := range exp {
		if got[name] != url {
			t.Errorf("%q: expected %q, got %q", name, url, got[name])
		}
	}
	for name := range got {
		if _, ok := exp[name]; !ok {
			t.Errorf("unexpected check for %q (%s)", name, got[name])
		}
	}
}

func TestPyProjectPEP621(t *testing.T) {
	fetched := stubPyPI(t, "hatchling")
	p, err := LoadPyProjectFile("testdata/pyproject.toml")
	if err != nil {
		t.Fatal(err)
	}
	got := checksByName(t, p)
	assertChecks(t, got, map[string]string{
		"example":       "https://github.com/example/example", // [project.urls] "Source Code"
		"mylib":         "https://github.com/example/mylib",   // git direct reference
		"requests":      "https://github.com/pypi-stub/requests",
		"aiohttp":       "https://github.com/pypi-stub/aiohttp",
		"async-timeout": "https://github.com/pypi-stub/async-timeout",
		"Ruamel.YAML":   "https://github.com/pypi-stub/Ruamel.YAML",
		"click":         "https://github.com/pypi-stub/click",
		"colorama":      "https://github.com/pypi-stub/colorama",
		"pytest":        "https://github.com/pypi-stub/pytest",
		"ruff":          "https://github.com/pypi-stub/ruff",
		// hatchling: build-system requirement, but not found on PyPI
		// wheelonly: direct reference to an archive, not a repository
	})
	sort.Strings(*fetched)
	for _, name := range *fetched {
		if name == "mylib" || name == "wheelonly" {
			t.Errorf("direct reference %q should not be looked up on PyPI", name)
		}
	}
}

func TestPyProjectPoetry(t *testing.T) {
	fetched := stubPyPI(t)
	p, err := LoadPyProjectFile("testdata/pyproject.poetry.toml")
	if err != nil {
		t.Fatal(err)
	}
	got := checksByName(t, p)
	assertChecks(t, got, map[string]string{
		"poetry-example": "https://github.com/example/poetry-example",
		"forked":         "https://github.com/example/forked",
		"requests":       "https://github.com/pypi-stub/requests",
		"httpx":          "https://github.com/pypi-stub/httpx",
		"numpy":          "https://github.com/pypi-stub/numpy",
		"black":          "https://github.com/pypi-stub/black",
		"pytest":         "https://github.com/pypi-stub/pytest",
		"poetry-core":    "https://github.com/pypi-stub/poetry-core",
	})
	for _, name := range *fetched {
		switch name {
		case "python", "forked", "locallib", "tarball":
			t.Errorf("%q should not be looked up on PyPI", name)
		}
	}
}
