package cratesio

import (
	"encoding/json"
	"errors"
	"fmt"
	urlpkg "net/url"
	"sort"
	"strings"

	"github.com/sirupsen/logrus"
	"github.com/vbatts/is-archived/pkg/check"
)

// fetchSingle is swappable so tests can avoid hitting crates.io.
var fetchSingle = FetchSingle

// crates.io index locations as they appear in a Cargo.lock "source" field.
var cratesIoIndexes = []string{
	"registry+https://github.com/rust-lang/crates.io-index",
	"sparse+https://index.crates.io/",
}

// isCratesIoSource reports whether a Cargo.lock "source" refers to crates.io.
func isCratesIoSource(source string) bool {
	for _, idx := range cratesIoIndexes {
		if strings.HasPrefix(source, idx) {
			return true
		}
	}
	return false
}

// normalizeRepoURL turns the many ways a repository is referenced
// (crates.io "repository" metadata, `git = "..."` dependencies, and Cargo.lock
// `git+...` sources) into a plain https URL of the repository, e.g.
// "git+ssh://git@github.com/foo/bar.git?rev=abc#abc" -> "https://github.com/foo/bar".
func normalizeRepoURL(raw string) (*urlpkg.URL, error) {
	raw = strings.TrimSpace(raw)
	raw = strings.TrimPrefix(raw, "git+")
	// scp-like syntax: git@github.com:foo/bar.git
	if !strings.Contains(raw, "://") {
		if at := strings.Index(raw, "@"); at >= 0 {
			if colon := strings.Index(raw[at:], ":"); colon >= 0 {
				raw = "ssh://" + raw[:at+colon] + "/" + raw[at+colon+1:]
			}
		}
	}
	u, err := urlpkg.Parse(raw)
	if err != nil {
		return nil, err
	}
	switch u.Scheme {
	case "http", "https", "ssh", "git":
	default:
		return nil, fmt.Errorf("unsupported repository scheme %q in %q", u.Scheme, raw)
	}
	if u.Host == "" {
		return nil, fmt.Errorf("no host in %q", raw)
	}
	u.Scheme = "https"
	u.User = nil
	u.RawQuery = ""
	u.Fragment = ""
	u.RawPath = ""
	u.Host = strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
	u.Path = strings.TrimSuffix(u.Path, "/")
	u.Path = strings.TrimSuffix(u.Path, ".git")
	return u, nil
}

// cratesIoRepo looks up the repository listed on crates.io for crate name.
// Results (including failures) are cached so each crate is only queried once
// per run, even when Cargo.lock lists several versions of it.
type cratesIoResult struct {
	url *urlpkg.URL
	err error
}

var cratesIoCache = map[string]cratesIoResult{}

func cratesIoRepo(name string) (*urlpkg.URL, error) {
	if r, ok := cratesIoCache[name]; ok {
		return r.url, r.err
	}
	u, err := lookupCratesIoRepo(name)
	cratesIoCache[name] = cratesIoResult{url: u, err: err}
	return u, err
}

// lookupCratesIoRepo returns a nil URL and nil error when the crate exists
// but lists no repository.
func lookupCratesIoRepo(name string) (*urlpkg.URL, error) {
	s, err := fetchSingle(name)
	if err != nil {
		return nil, err
	}
	if !strings.EqualFold(s.Crate.ID, name) {
		return nil, fmt.Errorf("%q: %w", name, ErrNotFound)
	}
	if s.Crate.Repository == "" {
		return nil, nil
	}
	return normalizeRepoURL(s.Crate.Repository)
}

// ToCheckCargo collects the repositories of the package and all dependencies
// (normal, dev, build, target-specific, and workspace) declared in a Cargo.toml.
func ToCheckCargo(c *Cargo) ([]check.Check, error) {
	toCheck := []check.Check{}

	if c.Package.Repository != "" {
		u, err := normalizeRepoURL(c.Package.Repository)
		if err != nil {
			logrus.Infof("%q did not parse correctly: %s", c.Package.Repository, err)
		} else {
			toCheck = append(toCheck, check.Check{
				Lang:    Name,
				PkgName: c.Package.Name,
				VcsUrl:  u,
			})
		}
	}

	// holding bin for all the various Dependencies. Duplicates across the
	// sections are the same crate, so the last one seen is fine.
	deps := map[string]interface{}{}
	sections := map[string]map[string]interface{}{
		"dependencies":           c.Dependencies,
		"dev-dependencies":       c.DevDependencies,
		"build-dependencies":     c.BuildDependencies,
		"workspace.dependencies": c.Workspace.Dependencies,
	}
	for target, t := range c.Target {
		sections["target."+target+".dependencies"] = t.Dependencies
		sections["target."+target+".dev-dependencies"] = t.DevDependencies
		sections["target."+target+".build-dependencies"] = t.BuildDependencies
	}
	for section, set := range sections {
		if len(set) > 0 {
			logrus.Debugf("reviewing %d deps in [%s]", len(set), section)
		}
		for dep, val := range set {
			deps[dep] = val
		}
	}

	for dep, val := range deps {
		dd, err := getDepData(val)
		if err != nil {
			logrus.Infof("%q value was not parsed correctly (%#v): %s", dep, val, err)
			continue
		}
		logrus.Debugf("%q value: %#v", dep, dd)

		var u *urlpkg.URL
		switch {
		case dd.Path != "":
			logrus.Debugf("%q is a local path dependency ... skipping", dep)
			continue
		case dd.Git != "":
			u, err = normalizeRepoURL(dd.Git)
			if err != nil {
				logrus.Infof("%q git source did not parse correctly: %s", dep, err)
				continue
			}
		case dd.Registry != "":
			logrus.Infof("%q is from alternate registry %q ... skipping", dep, dd.Registry)
			continue
		default:
			name := dep
			if dd.Package != "" {
				// renamed dependency: `foo = { package = "real-name" }`
				name = dd.Package
			}
			u, err = cratesIoRepo(name)
			if err != nil {
				logrus.Warnf("looking up %q: %s", name, err)
				continue
			}
			if u == nil {
				logrus.Infof("%q does not list a repository on %s/%s", name, baseUrl, name)
				continue
			}
		}
		toCheck = append(toCheck, check.Check{
			Lang:    Name,
			PkgName: dep,
			VcsUrl:  u,
		})
	}

	return uniqueChecks(toCheck), nil
}

// ToCheckCargoLock collects the repositories of every package in a Cargo.lock.
// Packages without a source (local workspace members) and those from
// alternate registries are skipped.
func ToCheckCargoLock(cl *CargoLock) ([]check.Check, error) {
	toCheck := []check.Check{}

	for _, pkg := range cl.Package {
		var u *urlpkg.URL
		var err error
		switch {
		case pkg.Source == "":
			logrus.Debugf("%q is a local package ... skipping", pkg.Name)
			continue
		case strings.HasPrefix(pkg.Source, "git+"):
			u, err = normalizeRepoURL(pkg.Source)
			if err != nil {
				logrus.Infof("%q source %q did not parse correctly: %s", pkg.Name, pkg.Source, err)
				continue
			}
		case isCratesIoSource(pkg.Source):
			u, err = cratesIoRepo(pkg.Name)
			if err != nil {
				logrus.Warnf("looking up %q: %s", pkg.Name, err)
				continue
			}
			if u == nil {
				logrus.Infof("%q does not list a repository on %s/%s", pkg.Name, baseUrl, pkg.Name)
				continue
			}
		default:
			logrus.Infof("%q is from unsupported source %q ... skipping", pkg.Name, pkg.Source)
			continue
		}
		toCheck = append(toCheck, check.Check{
			Lang:    Name,
			PkgName: pkg.Name,
			VcsUrl:  u,
		})
	}

	return uniqueChecks(toCheck), nil
}

// uniqueChecks de-duplicates by package name, returning them sorted by name.
func uniqueChecks(toCheck []check.Check) []check.Check {
	m := map[string]check.Check{}
	for _, ck := range toCheck {
		m[ck.PkgName] = ck
	}
	cks := make([]check.Check, 0, len(m))
	for _, v := range m {
		cks = append(cks, v)
	}
	sort.Slice(cks, func(i, j int) bool { return cks[i].PkgName < cks[j].PkgName })
	return cks
}

/*
this is a bit gross due to the flexibility of toml ...
```toml
[dependencies]
hello_utils = "0.1.0"
smallvec = { git = "https://github.com/servo/rust-smallvec.git", version = "1.0" }
bitflags = { path = "my-bitflags", version = "1.0" }
```
*/
func getDepData(d interface{}) (*depData, error) {
	// "1.2.0"
	s, ok := d.(string)
	if ok {
		return &depData{Version: s}, nil
	}
	// 1.0
	f, ok := d.(float64)
	if ok {
		return &depData{Version: fmt.Sprintf("%f", f)}, nil
	}
	// 1
	i, ok := d.(int64)
	if ok {
		return &depData{Version: fmt.Sprintf("%d", i)}, nil
	}

	buf, err := json.Marshal(d)
	if err != nil {
		return nil, err
	}
	dd := depData{}
	err = json.Unmarshal(buf, &dd)
	if err != nil {
		return nil, err
	}
	return &dd, nil
}

type depData struct {
	Version   string   `json:"version,omitempty"`
	Path      string   `json:"path,omitempty"`
	Git       string   `json:"git,omitempty"`
	Optional  bool     `json:"optional,omitempty"`
	Registry  string   `json:"registry,omitempty"`
	Package   string   `json:"package,omitempty"`
	Workspace bool     `json:"workspace,omitempty"`
	Features  []string `json:"features,omitempty"`
}

// ErrNotFound is returned when crates.io has no such crate.
var ErrNotFound = errors.New("crate not found on crates.io")
