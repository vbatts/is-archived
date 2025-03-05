package cratesio

import (
	"fmt"
	"testing"
)

func TestNormalizeRepoURL(t *testing.T) {
	cases := map[string]string{
		"https://github.com/tokio-rs/tokio":                                         "https://github.com/tokio-rs/tokio",
		"https://github.com/tokio-rs/tokio/":                                        "https://github.com/tokio-rs/tokio",
		"https://github.com/rust-lang/regex.git":                                    "https://github.com/rust-lang/regex",
		"http://www.GitHub.com/foo/bar":                                             "https://github.com/foo/bar",
		"https://github.com/rust-lang/cargo/tree/master/crates/cargo-platform":      "https://github.com/rust-lang/cargo/tree/master/crates/cargo-platform",
		"git+https://github.com/openanolis/csv-rs?rev=3045440#3045440238a4487fc468": "https://github.com/openanolis/csv-rs",
		"git+https://github.com/sigstore/sigstore-rs.git?rev=c39c519#c39c519":       "https://github.com/sigstore/sigstore-rs",
		"git+ssh://git@github.com/rust-lang/regex.git?branch=dev#regex@1.4.3":       "https://github.com/rust-lang/regex",
		"ssh://git@github.com/rust-lang/regex.git#regex@1.4.3":                      "https://github.com/rust-lang/regex",
		"git@github.com:rust-lang/regex.git":                                        "https://github.com/rust-lang/regex",
	}
	for in, exp := range cases {
		u, err := normalizeRepoURL(in)
		if err != nil {
			t.Errorf("%q: unexpected error: %s", in, err)
			continue
		}
		if got := u.String(); got != exp {
			t.Errorf("%q: expected %q, got %q", in, exp, got)
		}
	}

	for _, in := range []string{"", "registry+https://github.com/rust-lang/crates.io-index", "file:///tmp/foo"} {
		if u, err := normalizeRepoURL(in); err == nil {
			t.Errorf("%q: expected an error, got %q", in, u)
		}
	}
}

// stubCratesIo replaces crates.io lookups with the provided name -> repository map.
func stubCratesIo(t *testing.T, repos map[string]string) *[]string {
	t.Helper()
	fetched := []string{}
	origFetch, origCache := fetchSingle, cratesIoCache
	cratesIoCache = map[string]cratesIoResult{}
	fetchSingle = func(name string) (*Single, error) {
		fetched = append(fetched, name)
		repo, ok := repos[name]
		if !ok {
			return nil, fmt.Errorf("%q: %w", name, ErrNotFound)
		}
		return &Single{Crate: Crate{ID: name, Repository: repo}}, nil
	}
	t.Cleanup(func() { fetchSingle, cratesIoCache = origFetch, origCache })
	return &fetched
}

func TestToCheckCargo(t *testing.T) {
	fetched := stubCratesIo(t, map[string]string{
		"yall":     "https://github.com/example/yall.git",
		"tokio":    "https://github.com/tokio-rs/tokio",
		"hard-xml": "https://github.com/PoiScript/hard-xml",
		"uuid":     "https://github.com/uuid-rs/uuid",
		"yins":     "https://github.com/example/yins",
		"youins":   "https://github.com/example/youins",
		"winhttp":  "",
		"openssl":  "https://github.com/sfackler/rust-openssl",
	})
	c, err := LoadCargoFile("testdata/Cargo.toml")
	if err != nil {
		t.Fatal(err)
	}
	cks, err := ToCheckCargo(c)
	if err != nil {
		t.Fatal(err)
	}
	expected := map[string]string{
		"yall":     "https://github.com/example/yall",
		"tokio":    "https://github.com/tokio-rs/tokio",
		"hard-xml": "https://github.com/PoiScript/hard-xml",
		"uuid":     "https://github.com/uuid-rs/uuid",
		"yins":     "https://github.com/example/yins",
		"youins":   "https://github.com/example/youins",
		"openssl":  "https://github.com/sfackler/rust-openssl",
		"regex":    "https://github.com/rust-lang/regex", // from `git = ...`, not crates.io
	}
	got := map[string]string{}
	for _, ck := range cks {
		got[ck.PkgName] = ck.VcsUrl.String()
	}
	if len(got) != len(expected) {
		t.Errorf("expected %d checks, got %d: %v", len(expected), len(got), got)
	}
	for name, exp := range expected {
		if got[name] != exp {
			t.Errorf("%q: expected %q, got %q", name, exp, got[name])
		}
	}
	for _, name := range *fetched {
		switch name {
		case "regex", "examplename", "native-i686", "native-x86_64":
			t.Errorf("%q should not have been looked up on crates.io", name)
		}
	}
}

func TestToCheckCargoLock(t *testing.T) {
	fetched := stubCratesIo(t, map[string]string{
		"anyhow": "https://github.com/dtolnay/anyhow",
		"tokio":  "https://github.com/tokio-rs/tokio",
	})
	cl, err := LoadCargoLockFile("testdata/Cargo.lock")
	if err != nil {
		t.Fatal(err)
	}
	cks, err := ToCheckCargoLock(cl)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, ck := range cks {
		got[ck.PkgName] = ck.VcsUrl.String()
		if ck.VcsUrl.Path == "/rust-lang/crates.io-index" {
			t.Errorf("%q resolved to the crates.io index rather than its repository", ck.PkgName)
		}
	}
	expected := map[string]string{
		"anyhow":      "https://github.com/dtolnay/anyhow",
		"tokio":       "https://github.com/tokio-rs/tokio",
		"csv-rs":      "https://github.com/openanolis/csv-rs",
		"ehsm_client": "https://github.com/intel/ehsm",
		"loopdev":     "https://github.com/mdaffin/loopdev",
		"sigstore":    "https://github.com/sigstore/sigstore-rs",
	}
	for name, exp := range expected {
		if got[name] != exp {
			t.Errorf("%q: expected %q, got %q", name, exp, got[name])
		}
	}
	for _, name := range *fetched {
		for _, gitPkg := range []string{"csv-rs", "ehsm_client", "loopdev", "sigstore"} {
			if name == gitPkg {
				t.Errorf("git-sourced %q should not have been looked up on crates.io", name)
			}
		}
	}
	// every crates.io-sourced package should be looked up exactly once
	seen := map[string]int{}
	for _, name := range *fetched {
		seen[name]++
		if seen[name] > 1 {
			t.Errorf("%q was fetched more than once", name)
		}
	}
}
