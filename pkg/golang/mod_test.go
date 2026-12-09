package golang

import (
	"fmt"
	urlpkg "net/url"
	"os"
	"testing"

	"github.com/vbatts/is-archived/pkg/check"
	"github.com/vbatts/is-archived/pkg/types"
	"github.com/vbatts/is-archived/pkg/vcs"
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

func TestToCheck(t *testing.T) {
	metas := map[string]string{
		"codeberg.org/o/r":          "https://codeberg.org/o/r.git",
		"git.example.org/o/r/v2":    "https://git.example.org/o/r",
		"golang.org/x/net":          "https://go.googlesource.com/net",
		"go.example.com/redirected": "https://github.com/o/redirected",
	}
	orig := metaImportForPath
	metaImportForPath = func(path string) (*urlpkg.URL, []vcs.MetaImport, error) {
		root, ok := metas[path]
		if !ok {
			return nil, nil, fmt.Errorf("no meta for %q", path)
		}
		return nil, []vcs.MetaImport{{Prefix: path, VCS: "git", RepoRoot: root}}, nil
	}
	t.Cleanup(func() { metaImportForPath = orig })

	m := &Mod{Require: []Import{
		{Path: "github.com/o/direct"},
		{Path: "codeberg.org/o/r"},
		{Path: "git.example.org/o/r/v2"},
		{Path: "golang.org/x/net"},
		{Path: "go.example.com/redirected"},
		{Path: "unreachable.example.com/x"},
	}}
	cks, err := ToCheck(m)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, ck := range cks {
		got[ck.PkgName] = ck.VcsUrl.String()
	}
	exp := map[string]string{
		"github.com/o/direct":       "https://github.com/o/direct",
		"codeberg.org/o/r":          "https://codeberg.org/o/r",
		"git.example.org/o/r/v2":    "https://git.example.org/o/r",
		"golang.org/x/net":          "https://go.googlesource.com/net",
		"go.example.com/redirected": "https://github.com/o/redirected",
	}
	if len(got) != len(exp) {
		t.Errorf("expected %d checks, got %d: %v", len(exp), len(got), got)
	}
	for k, v := range exp {
		if got[k] != v {
			t.Errorf("%q: expected %q, got %q", k, v, got[k])
		}
	}
}
