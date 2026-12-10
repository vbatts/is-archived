package check

import (
	"fmt"
	urlpkg "net/url"
	"strings"
)

// ParseRepoURL turns the many ways a git repository is referenced into a
// plain https URL of the repository, e.g.
//
//	git+ssh://git@github.com/foo/bar.git?rev=abc#abc -> https://github.com/foo/bar
//	git@github.com:foo/bar.git                       -> https://github.com/foo/bar
//	git://example.org/foo/bar                        -> https://example.org/foo/bar
//
// A port is kept only for http(s) URLs, since an ssh or git port says
// nothing about where the web API is served.
func ParseRepoURL(raw string) (*urlpkg.URL, error) {
	raw = strings.TrimSpace(raw)
	raw = strings.TrimPrefix(raw, "git+")
	if isSCPLike(raw) {
		// [user@]host:path, as understood by git
		i := strings.Index(raw, ":")
		raw = "ssh://" + raw[:i] + "/" + strings.TrimPrefix(raw[i+1:], "/")
	}
	u, err := urlpkg.Parse(raw)
	if err != nil {
		return nil, err
	}
	keepPort := false
	switch u.Scheme {
	case "http", "https":
		keepPort = true
	case "ssh", "git":
	default:
		return nil, fmt.Errorf("unsupported repository scheme %q in %q", u.Scheme, raw)
	}
	if u.Host == "" {
		return nil, fmt.Errorf("no host in %q", raw)
	}
	host := strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
	if port := u.Port(); keepPort && port != "" {
		host = host + ":" + port
	}
	u.Scheme = "https"
	u.User = nil
	u.Host = host
	u.RawQuery = ""
	u.Fragment = ""
	u.RawPath = ""
	u.Path = strings.TrimSuffix(strings.TrimSuffix(u.Path, "/"), ".git")
	return u, nil
}

// isSCPLike reports whether raw is git's scp-like syntax, [user@]host:path,
// which git only recognizes when there's no "://" and the first colon comes
// before any slash.
func isSCPLike(raw string) bool {
	if strings.Contains(raw, "://") {
		return false
	}
	colon := strings.Index(raw, ":")
	if colon <= 0 {
		return false
	}
	slash := strings.Index(raw, "/")
	return slash < 0 || colon < slash
}
