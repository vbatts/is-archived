package pypi

import (
	"fmt"
	urlpkg "net/url"
	"os"
	"regexp"
	"sort"
	"strings"

	"github.com/BurntSushi/toml"
	"github.com/sirupsen/logrus"
	"github.com/vbatts/is-archived/pkg/check"
	"github.com/vbatts/is-archived/pkg/types"
)

// https://packaging.python.org/en/latest/specifications/pyproject-toml/
// https://packaging.python.org/en/latest/specifications/dependency-groups/
// https://python-poetry.org/docs/pyproject/

const PyProjectFile = "pyproject.toml"

func init() {
	if err := types.RegisterPackager(pyprojectPackager{}); err != nil {
		logrus.Errorf("failed to register Packager for %q", PyProjectFile)
	}
}

type pyprojectPackager struct{}

func (pp pyprojectPackager) Name() string {
	return fmt.Sprintf("%s - %s", Name, PyProjectFile)
}

func (pp pyprojectPackager) FileType() string {
	return PyProjectFile
}

func (pp pyprojectPackager) LoadFile(filename string) ([]check.Check, error) {
	p, err := LoadPyProjectFile(filename)
	if err != nil {
		return nil, err
	}
	return ToCheckPyProject(p)
}

// PyProject is the subset of a `pyproject.toml` needed to collect dependencies.
type PyProject struct {
	BuildSystem struct {
		Requires []string `toml:"requires"`
	} `toml:"build-system"`

	Project struct {
		Name                 string              `toml:"name"`
		Dependencies         []string            `toml:"dependencies"`
		OptionalDependencies map[string][]string `toml:"optional-dependencies"`
		URLs                 map[string]string   `toml:"urls"`
	} `toml:"project"`

	// PEP 735. Entries are either PEP 508 strings or {include-group = "..."}
	// tables, which only reference other groups in this map.
	DependencyGroups map[string][]interface{} `toml:"dependency-groups"`

	Tool struct {
		Poetry poetry `toml:"poetry"`
	} `toml:"tool"`
}

type poetry struct {
	Name            string                 `toml:"name"`
	Repository      string                 `toml:"repository"`
	Homepage        string                 `toml:"homepage"`
	Dependencies    map[string]interface{} `toml:"dependencies"`
	DevDependencies map[string]interface{} `toml:"dev-dependencies"`
	Group           map[string]struct {
		Dependencies map[string]interface{} `toml:"dependencies"`
	} `toml:"group"`
}

// LoadPyProjectFile reads and decodes a `pyproject.toml`.
func LoadPyProjectFile(filename string) (*PyProject, error) {
	buf, err := os.ReadFile(filename)
	if err != nil {
		return nil, err
	}
	p := PyProject{}
	if _, err := toml.Decode(string(buf), &p); err != nil {
		return nil, fmt.Errorf("decoding %q: %w", filename, err)
	}
	return &p, nil
}

// requirement is a parsed PEP 508 dependency specifier.
type requirement struct {
	Name string // as written
	URL  string // direct reference, from `name @ url`
}

// https://peps.python.org/pep-0508/#names
var reqNameRe = regexp.MustCompile(`^\s*([A-Za-z0-9](?:[A-Za-z0-9._-]*[A-Za-z0-9])?)`)

// parseRequirement extracts the project name, and direct reference URL if
// any, from a PEP 508 string like `requests[socks]>=2.0; python_version>"3"`
// or `foo @ git+https://github.com/org/foo@v1.0`.
func parseRequirement(s string) (requirement, bool) {
	m := reqNameRe.FindStringSubmatch(s)
	if m == nil {
		return requirement{}, false
	}
	r := requirement{Name: m[1]}
	rest := s[len(m[0]):]
	if i := strings.Index(rest, ";"); i >= 0 {
		rest = rest[:i] // environment markers
	}
	if i := strings.Index(rest, "@"); i >= 0 {
		r.URL = strings.TrimSpace(rest[i+1:])
	}
	return r, true
}

var nameNormRe = regexp.MustCompile(`[-_.]+`)

// normalizeName is the PEP 503 normalized form of a project name.
func normalizeName(name string) string {
	return nameNormRe.ReplaceAllString(strings.ToLower(name), "-")
}

// vcsRepoURL turns a pip VCS URL (e.g. "git+https://github.com/org/repo.git@v1#egg=x")
// into the https URL of the repository. Non-git URLs (archives, wheels,
// local files) are not repositories, and return an error.
func vcsRepoURL(raw string) (*urlpkg.URL, error) {
	if !strings.HasPrefix(raw, "git+") {
		return nil, fmt.Errorf("not a git URL: %q", raw)
	}
	u, err := urlpkg.Parse(strings.TrimPrefix(raw, "git+"))
	if err != nil {
		return nil, err
	}
	switch u.Scheme {
	case "https", "http", "ssh", "git":
	default:
		return nil, fmt.Errorf("unsupported scheme %q in %q", u.Scheme, raw)
	}
	if u.Host == "" {
		return nil, fmt.Errorf("no host in %q", raw)
	}
	if i := strings.Index(u.Path, "@"); i >= 0 {
		u.Path = u.Path[:i] // pinned ref
	}
	u.Scheme = "https"
	u.User = nil
	u.RawQuery = ""
	u.Fragment = ""
	u.RawPath = ""
	u.Host = strings.ToLower(u.Hostname())
	u.Path = strings.TrimSuffix(strings.TrimSuffix(u.Path, "/"), ".git")
	return u, nil
}

// ToCheckPyProject collects the repositories of the project itself and of
// every dependency declared in a `pyproject.toml`: [build-system],
// [project] (and its optional-dependencies), [dependency-groups], and
// Poetry's [tool.poetry] dependency tables.
func ToCheckPyProject(p *PyProject) ([]check.Check, error) {
	toCheck := []check.Check{}

	// the project's own repository
	selfName, selfURLs := p.Project.Name, p.Project.URLs
	if selfName == "" {
		selfName = p.Tool.Poetry.Name
		selfURLs = map[string]string{
			"repository": p.Tool.Poetry.Repository,
			"homepage":   p.Tool.Poetry.Homepage,
		}
	}
	if u := repoURLFromProjectURLs(selfURLs); u != nil {
		toCheck = append(toCheck, check.Check{Lang: Name, PkgName: selfName, VcsUrl: u})
	}

	// PEP 508 strings from the standard tables
	specs := []string{}
	specs = append(specs, p.BuildSystem.Requires...)
	specs = append(specs, p.Project.Dependencies...)
	for _, group := range p.Project.OptionalDependencies {
		specs = append(specs, group...)
	}
	for group, entries := range p.DependencyGroups {
		for _, e := range entries {
			if s, ok := e.(string); ok {
				specs = append(specs, s)
			} else {
				logrus.Debugf("[pypi] dependency-group %q: skipping non-requirement entry %v", group, e)
			}
		}
	}

	names := map[string]string{}  // normalized -> as written
	direct := map[string]string{} // normalized -> git URL
	for _, s := range specs {
		r, ok := parseRequirement(s)
		if !ok {
			logrus.Infof("[pypi] could not parse requirement %q", s)
			continue
		}
		n := normalizeName(r.Name)
		if r.URL != "" {
			direct[n] = r.URL
			continue
		}
		names[n] = r.Name
	}

	// Poetry: {name = "version" | {version, git, path, url, ...} | [{...}, ...]}
	poetrySets := []map[string]interface{}{p.Tool.Poetry.Dependencies, p.Tool.Poetry.DevDependencies}
	for _, g := range p.Tool.Poetry.Group {
		poetrySets = append(poetrySets, g.Dependencies)
	}
	for _, set := range poetrySets {
		for name, val := range set {
			n := normalizeName(name)
			if n == "python" {
				continue // the interpreter constraint, not a package
			}
			if tbl, ok := val.(map[string]interface{}); ok {
				if git, ok := tbl["git"].(string); ok && git != "" {
					direct[n] = "git+" + strings.TrimPrefix(git, "git+")
					continue
				}
				if _, ok := tbl["path"]; ok {
					logrus.Debugf("[pypi] %q is a local path dependency ... skipping", name)
					continue
				}
				if _, ok := tbl["url"]; ok {
					logrus.Debugf("[pypi] %q is an archive URL dependency ... skipping", name)
					continue
				}
			}
			names[n] = name
		}
	}

	for n, raw := range direct {
		delete(names, n)
		u, err := vcsRepoURL(raw)
		if err != nil {
			logrus.Infof("[pypi] %q direct reference is not a repository (%s) ... skipping", n, err)
			continue
		}
		toCheck = append(toCheck, check.Check{Lang: Name, PkgName: n, VcsUrl: u})
	}

	reqs := make([]string, 0, len(names))
	for _, name := range names {
		reqs = append(reqs, name)
	}
	sort.Strings(reqs)
	fromIndex, err := ToCheck(reqs)
	if err != nil {
		return nil, err
	}
	toCheck = append(toCheck, fromIndex...)

	sort.Slice(toCheck, func(i, j int) bool { return toCheck[i].PkgName < toCheck[j].PkgName })
	return toCheck, nil
}
