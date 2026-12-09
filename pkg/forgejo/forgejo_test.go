package forgejo

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"testing"

	"github.com/vbatts/is-archived/pkg/check"
)

func TestParseRepo(t *testing.T) {
	buf, err := os.ReadFile("testdata/forgejo.json")
	if err != nil {
		t.Fatal(err)
	}
	r := Repo{}
	if err := json.Unmarshal(buf, &r); err != nil {
		t.Fatal(err)
	}
	if expected := "vbatts/too-soon"; r.FullName != expected {
		t.Errorf("expected full_name %q, got %q", expected, r.FullName)
	}
	if r.Archived {
		t.Errorf("expected archived to be false")
	}
}

func TestOrgRepoFromURL(t *testing.T) {
	tests := []struct {
		url       string
		org, repo string
	}{
		{"https://git.batts.cloud/vbatts/too-soon", "vbatts", "too-soon"},
		{"https://git.batts.cloud/vbatts/too-soon.git", "vbatts", "too-soon"},
		{"https://git.batts.cloud/vbatts", "", ""},
	}
	for _, tt := range tests {
		u, err := url.Parse(tt.url)
		if err != nil {
			t.Fatal(err)
		}
		org, repo := orgRepoFromURL(u)
		if org != tt.org || repo != tt.repo {
			t.Errorf("%q: expected org=%q repo=%q; got org=%q repo=%q", tt.url, tt.org, tt.repo, org, repo)
		}
	}
}

func TestAPIScheme(t *testing.T) {
	for in, exp := range map[string]string{
		"https://codeberg.org/o/r":         "https",
		"http://git.example.org/o/r":       "http",
		"git+https://codeberg.org/o/r.git": "https",
		"ssh://git@codeberg.org/o/r.git":   "https",
		"git://codeberg.org/o/r.git":       "https",
	} {
		u, err := url.Parse(in)
		if err != nil {
			t.Fatal(err)
		}
		if got := apiScheme(u); got != exp {
			t.Errorf("%q: expected %q, got %q", in, exp, got)
		}
	}
}

func TestRun(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/repos/o/archived":
			fmt.Fprint(w, `{"id": 1, "full_name": "o/archived", "archived": true}`)
		case "/api/v1/repos/o/active":
			fmt.Fprint(w, `{"id": 2, "full_name": "o/active", "archived": false}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	for repo, exp := range map[string]bool{"archived.git": true, "active": false, "missing": false} {
		u, err := url.Parse(srv.URL + "/o/" + repo)
		if err != nil {
			t.Fatal(err)
		}
		ck := check.Check{PkgName: repo, VcsUrl: u}
		if err := (forgejoRepoer{}).Run(&ck); err != nil {
			t.Errorf("%q: unexpected error: %s", repo, err)
		}
		if ck.Archived != exp {
			t.Errorf("%q: expected archived=%t, got %t", repo, exp, ck.Archived)
		}
	}
}
