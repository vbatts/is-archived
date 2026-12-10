package ghworkflows

import (
	"reflect"
	"sort"
	"strings"
	"testing"
)

func TestParseRef(t *testing.T) {
	cases := map[string]Ref{
		"actions/checkout@v4":                                       {Owner: "actions", Repo: "checkout", Version: "v4"},
		"github/codeql-action/init@v3":                              {Owner: "github", Repo: "codeql-action", Path: "init", Version: "v3"},
		"o/r/.github/workflows/b.yml@main":                          {Owner: "o", Repo: "r", Path: ".github/workflows/b.yml", Version: "main"},
		"actions/checkout@8e5e7e5ab8b370d6c329ec480221332ada57f0ab": {Owner: "actions", Repo: "checkout", Version: "8e5e7e5ab8b370d6c329ec480221332ada57f0ab"},
	}
	for in, exp := range cases {
		got, err := ParseRef(in)
		if err != nil {
			t.Errorf("%q: unexpected error: %s", in, err)
			continue
		}
		if *got != exp {
			t.Errorf("%q: expected %+v, got %+v", in, exp, *got)
		}
	}
	for _, in := range []string{
		"./.github/actions/setup",
		"../elsewhere",
		"docker://alpine:3.20",
		"${{ matrix.action }}",
		"actions/checkout",
		"checkout@v4",
		"/checkout@v4",
	} {
		if r, err := ParseRef(in); err == nil {
			t.Errorf("%q: expected an error, got %+v", in, r)
		}
	}
}

func TestParseUses(t *testing.T) {
	doc := `
jobs:
  a:
    steps:
      - uses: one/two@v1
      - run: "uses: nope/nope@v1"
  b: {uses: "three/four/.github/workflows/x.yml@main"}
---
runs:
  steps:
    - uses: five/six@v2  # comment
`
	got, err := ParseUses(strings.NewReader(doc))
	if err != nil {
		t.Fatal(err)
	}
	exp := []string{"one/two@v1", "three/four/.github/workflows/x.yml@main", "five/six@v2"}
	if !reflect.DeepEqual(got, exp) {
		t.Errorf("expected %q, got %q", exp, got)
	}

	if _, err := ParseUses(strings.NewReader("jobs: [unclosed")); err == nil {
		t.Errorf("expected an error for invalid YAML")
	}
}

func TestLoadDir(t *testing.T) {
	uses, err := LoadDir("testdata/repo/.github/workflows")
	if err != nil {
		t.Fatal(err)
	}
	cks := ToCheck(uses)
	got := []string{}
	for _, ck := range cks {
		if exp := "https://github.com/" + ck.PkgName; ck.VcsUrl.String() != exp {
			t.Errorf("%q: expected url %q, got %q", ck.PkgName, exp, ck.VcsUrl)
		}
		got = append(got, ck.PkgName)
	}
	exp := []string{
		"Some-Org/Some-Action", // first seen wins; some-org/some-action is the same repo
		"actions/checkout",
		"actions/setup-go",
		"composite-org/inner-action", // via local composite action
		"github/codeql-action",
		"loop-org/loop-action", // via a local action that refers back to its caller
		"octo-org/shared-workflows",
		"reusable-org/only-in-reusable",
	}
	sort.Strings(exp)
	if !reflect.DeepEqual(got, exp) {
		t.Errorf("expected\n%q\ngot\n%q", exp, got)
	}
}
