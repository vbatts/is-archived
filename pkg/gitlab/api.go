package gitlab

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	urlpkg "net/url"
	"strings"

	"github.com/vbatts/is-archived/version"
)

// maxCandidates bounds how many nested-group prefixes of a path are tried.
const maxCandidates = 8

// Project is the subset of a GitLab GraphQL Project that is used here.
type Project struct {
	FullPath string `json:"fullPath"`
	Archived bool   `json:"archived"`
}

// projectPathCandidates returns the possible project paths in a repository
// URL, longest first. GitLab projects can sit under nested groups
// (group/subgroup/project), and URLs may carry more after the project
// (a Go module subdirectory, or "/-/tree/main"), so the project's own path
// isn't known up front. At least two segments (namespace/project) are needed.
func projectPathCandidates(u *urlpkg.URL) []string {
	p := u.Path
	if i := strings.Index(p, "/-/"); i >= 0 {
		p = p[:i] // GitLab puts everything that isn't the project after "/-/"
	}
	p = strings.TrimSuffix(strings.Trim(p, "/"), ".git")
	segs := []string{}
	for _, s := range strings.Split(p, "/") {
		if s != "" {
			segs = append(segs, s)
		}
	}
	cands := []string{}
	for n := len(segs); n >= 2 && len(cands) < maxCandidates; n-- {
		cands = append(cands, strings.Join(segs[:n], "/"))
	}
	return cands
}

// apiScheme is the scheme to reach the GitLab API at: https, or plain http
// only if the repository URL explicitly said so (not git+https://, ssh://, ...).
func apiScheme(u *urlpkg.URL) string {
	if u.Scheme == "http" {
		return "http"
	}
	return "https"
}

// buildQuery makes one GraphQL query looking up every candidate path, each
// under its own alias, with the paths passed as variables.
func buildQuery(cands []string) (string, map[string]string) {
	decls := []string{}
	fields := []string{}
	vars := map[string]string{}
	for i, c := range cands {
		decls = append(decls, fmt.Sprintf("$p%d: ID!", i))
		fields = append(fields, fmt.Sprintf("p%d: project(fullPath: $p%d) { fullPath archived }", i, i))
		vars[fmt.Sprintf("p%d", i)] = c
	}
	q := fmt.Sprintf("query(%s) { %s }", strings.Join(decls, ", "), strings.Join(fields, " "))
	return q, vars
}

type graphqlResponse struct {
	Data   map[string]*Project `json:"data"`
	Errors []struct {
		Message string `json:"message"`
	} `json:"errors"`
}

// notGitLabError marks a response that doesn't look like a GitLab GraphQL
// endpoint at all, as opposed to a GitLab instance that returned an error.
type notGitLabError struct{ msg string }

func (e notGitLabError) Error() string { return e.msg }

// FetchProject looks up the project a repository URL points at. It returns
// a nil Project, and nil error, when the host is GitLab but has no such
// (public) project. token, if not empty, is sent as a bearer token.
func FetchProject(u *urlpkg.URL, token string) (*Project, error) {
	cands := projectPathCandidates(u)
	if len(cands) == 0 {
		return nil, nil
	}
	query, vars := buildQuery(cands)
	varsJSON, err := json.Marshal(vars)
	if err != nil {
		return nil, err
	}
	endpoint := fmt.Sprintf("%s://%s/api/graphql", apiScheme(u), u.Host)
	params := urlpkg.Values{"query": {query}, "variables": {string(varsJSON)}}

	req, err := http.NewRequest("GET", endpoint+"?"+params.Encode(), nil)
	if err != nil {
		return nil, fmt.Errorf("fetching %q: %w", endpoint, err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", fmt.Sprintf("%s/%s", version.Project, version.Version))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, notGitLabError{fmt.Sprintf("fetching %q: %s", endpoint, err)}
	}
	defer resp.Body.Close()

	switch {
	case resp.StatusCode == http.StatusTooManyRequests:
		return nil, fmt.Errorf("fetching %q: rate limited (429). For gitlab.com, try setting GITLAB_TOKEN", endpoint)
	case resp.StatusCode == http.StatusUnauthorized && token != "":
		return nil, fmt.Errorf("fetching %q: %s. Check GITLAB_TOKEN", endpoint, resp.Status)
	case resp.StatusCode != http.StatusOK:
		return nil, notGitLabError{fmt.Sprintf("fetching %q: unexpected status %s", endpoint, resp.Status)}
	}

	buf, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("reading %q: %w", endpoint, err)
	}
	gr := graphqlResponse{}
	if err := json.Unmarshal(buf, &gr); err != nil || (gr.Data == nil && len(gr.Errors) == 0) {
		return nil, notGitLabError{fmt.Sprintf("%q did not return a GraphQL response", endpoint)}
	}
	if gr.Data == nil {
		return nil, fmt.Errorf("querying %q: %s", endpoint, gr.Errors[0].Message)
	}
	for i := range cands {
		if p := gr.Data[fmt.Sprintf("p%d", i)]; p != nil {
			return p, nil
		}
	}
	return nil, nil
}
