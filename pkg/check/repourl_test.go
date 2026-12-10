package check

import "testing"

func TestParseRepoURL(t *testing.T) {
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
		"github.com:rust-lang/regex.git":                                            "https://github.com/rust-lang/regex",
		"git@gitlab.com:/group/sub/proj.git":                                        "https://gitlab.com/group/sub/proj",
		"git://git.example.org/foo/bar":                                             "https://git.example.org/foo/bar",
		"https://git.example.org:8443/foo/bar.git":                                  "https://git.example.org:8443/foo/bar",
		"ssh://git@git.example.org:2222/foo/bar.git":                                "https://git.example.org/foo/bar",
		"  https://github.com/foo/bar  ":                                            "https://github.com/foo/bar",
	}
	for in, exp := range cases {
		u, err := ParseRepoURL(in)
		if err != nil {
			t.Errorf("%q: unexpected error: %s", in, err)
			continue
		}
		if got := u.String(); got != exp {
			t.Errorf("%q: expected %q, got %q", in, exp, got)
		}
	}

	for _, in := range []string{
		"",
		"registry+https://github.com/rust-lang/crates.io-index",
		"file:///tmp/foo",
		"../sibling.git",
		"./child",
		"/srv/git/repo.git",
	} {
		if u, err := ParseRepoURL(in); err == nil {
			t.Errorf("%q: expected an error, got %q", in, u)
		}
	}
}
