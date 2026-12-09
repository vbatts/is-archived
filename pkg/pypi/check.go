package pypi

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	urlpkg "net/url"
	"os"
	"regexp"
	"strings"

	"github.com/sirupsen/logrus"
	"github.com/vbatts/is-archived/pkg/check"
	"github.com/vbatts/is-archived/pkg/types"
	"github.com/vbatts/is-archived/version"
)

// https://docs.pypi.org/api/json/

const (
	Name        = "Python pip/pypi"
	PythonFile  = "requirements.txt"
	apiEndpoint = "https://pypi.org/pypi"
)

func init() {
	if err := types.RegisterPackager(pythonPackager{fileType: PythonFile}); err != nil {
		logrus.Errorf("failed to register Packager for %q", PythonFile)
	}
}

type pythonPackager struct {
	fileType string
}

func (pp pythonPackager) Name() string {
	return Name
}

func (pp pythonPackager) FileType() string {
	return pp.fileType
}

func (pp pythonPackager) LoadFile(filename string) ([]check.Check, error) {
	pf, err := LoadRequirementsFile(filename)
	if err != nil {
		return nil, err
	}
	return ToCheck(pf)
}

func LoadRequirementsFile(filename string) ([]string, error) {
	fd, err := os.Open(filename)
	if err != nil {
		return nil, err
	}
	defer fd.Close()
	pkgs := []string{}
	scanner := bufio.NewScanner(fd)
	for scanner.Scan() {
		txt := scanner.Text()
		if txt == "" {
			continue
		}
		pkgs = append(pkgs, parseReqLine(txt))
	}
	return pkgs, nil
}

var parseTokens = []string{";", "<", "<=", ">", ">=", "="}

func parseReqLine(line string) string {
	// TODO this needs splitting on ';' and equalit symbols
	logrus.Debugf("[pypi] before: %q", line)
	for _, tok := range parseTokens {
		if strings.Contains(line, tok) {
			line = strings.Split(line, tok)[0]
		}
	}
	logrus.Debugf("[pypi] after: %q", line)
	return line
}

// fetchSingle is swappable so tests can avoid hitting PyPI.
var fetchSingle = FetchSingle

// ToCheck looks up each project name on PyPI and collects the source
// repository it lists.
func ToCheck(reqs []string) ([]check.Check, error) {
	checks := []check.Check{}
	for _, req := range reqs {
		pkg, err := fetchSingle(req)
		if err != nil {
			logrus.Errorf("[pypi] failed to fetch for %q: %s", req, err)
			continue
		}
		urls := map[string]string{"home_page": pkg.Info.HomePage}
		for k, v := range pkg.Info.ProjectURLs {
			urls[k] = v
		}
		u := repoURLFromProjectURLs(urls)
		if u == nil {
			logrus.Infof("  could not determine source repo for %q", pkg.Info.Name)
			continue
		}
		checks = append(checks, check.Check{
			Lang:    Name,
			PkgName: pkg.Info.Name,
			VcsUrl:  u,
		})
	}
	return checks, nil
}

// projectUrlNames are the project URL labels most likely to point at the
// source repository, most preferred first. Labels are compared after
// lowercasing and dropping everything but letters and digits, so
// "Source Code", "source_code", and "GitHub: repo" all match.
var projectUrlNames = []string{"source", "sourcecode", "repository", "repo", "code", "githubrepo", "github", "homepage"}

// repoLabels are the projectUrlNames that name a repository outright, so
// their URL is worth checking even on a host no Repoer claims by domain
// (e.g. a self-hosted forgejo/gitea, or codeberg.org).
var repoLabels = []string{"source", "sourcecode", "repository", "repo", "code", "githubrepo", "github"}

var labelNormRe = regexp.MustCompile(`[^a-z0-9]+`)

// repoURLFromProjectURLs picks the most likely source repository from a set
// of labeled project URLs (PyPI's project_urls, home_page, or a
// pyproject.toml [project.urls] table).
//
// URLs on a host with a registered Repoer (e.g. github.com) are preferred,
// in projectUrlNames order. Failing that, a URL under one of the repoLabels
// is used whatever its host, leaving it to the wildcard Repoers to probe.
// "Homepage" is only trusted on a known host, since it often points at a
// documentation site.
func repoURLFromProjectURLs(urls map[string]string) *urlpkg.URL {
	byLabel := map[string]*urlpkg.URL{}
	for k, v := range urls {
		if v == "" {
			continue
		}
		label := labelNormRe.ReplaceAllString(strings.ToLower(k), "")
		u, err := urlpkg.Parse(strings.TrimPrefix(strings.TrimSpace(v), "git+"))
		if err != nil {
			logrus.Debugf("[pypi] error parsing %s URL %q: %s", k, v, err)
			continue
		}
		if u.Scheme != "https" && u.Scheme != "http" {
			continue
		}
		u.User = nil
		u.RawQuery = ""
		u.Fragment = ""
		u.Host = strings.TrimPrefix(strings.ToLower(u.Host), "www.")
		u.Path = strings.TrimSuffix(strings.TrimSuffix(u.Path, "/"), ".git")
		byLabel[label] = u
	}

	domains := types.RepoerDomains()
	for _, label := range projectUrlNames {
		u, ok := byLabel[label]
		if !ok {
			continue
		}
		for _, domain := range domains {
			if u.Host == domain {
				return u
			}
		}
	}
	for _, label := range repoLabels {
		u, ok := byLabel[label]
		if !ok {
			continue
		}
		// needs at least /org/repo to be a repository
		if strings.Count(strings.Trim(u.Path, "/"), "/") >= 1 {
			return u
		}
	}
	return nil
}

type Package struct {
	Info Info `json:"info"`
}

type Info struct {
	Name            string            `json:"name"`
	Summary         string            `json:"summary"`
	RequiresDist    []string          `json:"requires_dist"`
	HomePage        string            `json:"home_page"`
	Maintainer      string            `json:"maintainer"`
	MaintainerEmail string            `json:"maintainer_email"`
	ProjectURLs     map[string]string `json:"project_urls"`

	// ... obviously load more
}

func FetchSingle(pkg string) (*Package, error) {
	u := fmt.Sprintf("%s/%s/json", apiEndpoint, pkg)

	req, err := http.NewRequest("GET", u, nil)
	if err != nil {
		return nil, fmt.Errorf("fetching %q: %w", u, err)
	}
	req.Header.Set("User-Agent", fmt.Sprintf("%s/%s", version.Project, version.Version))
	req.Header.Set("Accept", "application/json")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fetching %q: unexpected status %s", u, resp.Status)
	}

	buf, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	//logrus.Infof("%#v", string(buf))

	p := Package{}
	err = json.Unmarshal(buf, &p)
	if err != nil {
		return nil, err
	}

	//logrus.Info(p.Repository.URL)
	return &p, nil
}
