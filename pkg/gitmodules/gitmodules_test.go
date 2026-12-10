package gitmodules

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	subs, err := LoadFile("testdata/gitmodules")
	if err != nil {
		t.Fatal(err)
	}
	exp := []Submodule{
		{Name: "vendor/https", Path: "vendor/https", URL: "https://github.com/example/https.git"},
		{Name: "vendor/scp", Path: "vendor/scp", URL: "git@github.com:example/scp.git"},
		{Name: `Quoted "Name"`, Path: "vendor/with space", URL: "ssh://git@gitlab.com/group/sub/proj.git"},
		{Name: "sibling", Path: "sibling", URL: "../sibling.git"},
		{Name: "child", Path: "child", URL: "./child"},
		{Name: "local", Path: "local", URL: "/srv/git/local.git"},
		{Name: "nourl", Path: "nourl"},
		{Name: "continued", Path: "continued", URL: "https://codeberg.org/example/continued"},
	}
	if !reflect.DeepEqual(subs, exp) {
		t.Errorf("expected\n%+v\ngot\n%+v", exp, subs)
	}
}

func TestParseErrors(t *testing.T) {
	for _, in := range []string{
		"[submodule \"x\"\n\turl = https://github.com/o/r\n",
		"[submodule x]\n",
		"[submodule \"x\"]\n\turl = \"https://github.com/o/r\n",
	} {
		if subs, err := Parse(strings.NewReader(in)); err == nil {
			t.Errorf("%q: expected an error, got %+v", in, subs)
		}
	}
}

func stubOrigin(t *testing.T, url string, err error) {
	t.Helper()
	orig := originURL
	originURL = func(string) (string, error) { return url, err }
	t.Cleanup(func() { originURL = orig })
}

func checksByName(t *testing.T) map[string]string {
	t.Helper()
	subs, err := LoadFile("testdata/gitmodules")
	if err != nil {
		t.Fatal(err)
	}
	cks, err := ToCheck(subs, ".")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, ck := range cks {
		got[ck.PkgName] = ck.VcsUrl.String()
	}
	return got
}

func TestToCheck(t *testing.T) {
	stubOrigin(t, "git@github.com:example/super.git", nil)
	got := checksByName(t)
	exp := map[string]string{
		"vendor/https":      "https://github.com/example/https",
		"vendor/scp":        "https://github.com/example/scp",
		"vendor/with space": "https://gitlab.com/group/sub/proj",
		"sibling":           "https://github.com/example/sibling",
		"child":             "https://github.com/example/super/child",
		"continued":         "https://codeberg.org/example/continued",
		// local: a filesystem path, not a remote repository
		// nourl: nothing to check
	}
	if !reflect.DeepEqual(got, exp) {
		t.Errorf("expected\n%v\ngot\n%v", exp, got)
	}
}

func TestToCheckNoOrigin(t *testing.T) {
	stubOrigin(t, "", errors.New("no remote"))
	got := checksByName(t)
	for _, rel := range []string{"sibling", "child"} {
		if u, ok := got[rel]; ok {
			t.Errorf("%q: expected relative url to be skipped without an origin, got %q", rel, u)
		}
	}
	if _, ok := got["vendor/https"]; !ok {
		t.Errorf("absolute urls should still be checked without an origin")
	}
}
