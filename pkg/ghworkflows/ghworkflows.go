// Package ghworkflows checks the upstream repositories of the actions and
// reusable workflows that a repository's GitHub Actions workflows use.
//
// https://docs.github.com/en/actions/writing-workflows/workflow-syntax-for-github-actions#jobsjob_idstepsuses
// https://docs.github.com/en/actions/sharing-automations/reusing-workflows#calling-a-reusable-workflow
package ghworkflows

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	urlpkg "net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/sirupsen/logrus"
	"github.com/vbatts/is-archived/pkg/check"
	"github.com/vbatts/is-archived/pkg/types"
	"gopkg.in/yaml.v3"
)

const (
	Name         = "GitHub Actions"
	WorkflowsDir = ".github/workflows"
)

func init() {
	if err := types.RegisterPackager(workflowsPackager{}); err != nil {
		logrus.Errorf("failed to register Packager for %q", WorkflowsDir)
	}
}

type workflowsPackager struct{}

func (wp workflowsPackager) Name() string {
	return Name
}

func (wp workflowsPackager) FileType() string {
	return WorkflowsDir
}

func (wp workflowsPackager) LoadFile(dir string) ([]check.Check, error) {
	uses, err := LoadDir(dir)
	if err != nil {
		return nil, err
	}
	return ToCheck(uses), nil
}

// LoadDir collects the `uses:` references from every workflow in dir
// (usually ".github/workflows"), following local composite actions
// (`uses: ./path/to/action`) into their action.yml.
func LoadDir(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	// local action paths are relative to the repository root
	root := filepath.Join(dir, "..", "..")
	seen := map[string]bool{}
	uses := []string{}
	for _, e := range entries {
		ext := strings.ToLower(filepath.Ext(e.Name()))
		if e.IsDir() || (ext != ".yml" && ext != ".yaml") {
			continue
		}
		u, err := loadFollowing(filepath.Join(dir, e.Name()), root, seen)
		if err != nil {
			logrus.Warnf("[%s] %s", Name, err)
			continue
		}
		uses = append(uses, u...)
	}
	return uses, nil
}

// loadFollowing returns the `uses:` references in a workflow or action
// file, replacing local action references with the references inside them.
func loadFollowing(file, root string, seen map[string]bool) ([]string, error) {
	if seen[file] {
		return nil, nil
	}
	seen[file] = true

	fh, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer fh.Close()
	refs, err := ParseUses(fh)
	if err != nil {
		return nil, fmt.Errorf("parsing %s: %w", file, err)
	}

	uses := []string{}
	for _, ref := range refs {
		if !isLocal(ref) {
			uses = append(uses, ref)
			continue
		}
		action, err := findActionFile(filepath.Join(root, filepath.FromSlash(ref)))
		if err != nil {
			logrus.Infof("[%s] %s: local action %q: %s ... skipping", Name, file, ref, err)
			continue
		}
		u, err := loadFollowing(action, root, seen)
		if err != nil {
			logrus.Warnf("[%s] %s", Name, err)
			continue
		}
		uses = append(uses, u...)
	}
	return uses, nil
}

// findActionFile locates the metadata file of a local action, or a local
// reusable workflow file referenced directly.
func findActionFile(p string) (string, error) {
	if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
		return p, nil
	}
	for _, name := range []string{"action.yml", "action.yaml"} {
		f := filepath.Join(p, name)
		if _, err := os.Stat(f); err == nil {
			return f, nil
		}
	}
	return "", errors.New("no action.yml found")
}

// ParseUses returns the value of every `uses:` key in a workflow or action
// YAML document, wherever it appears (steps, or jobs calling a reusable
// workflow).
func ParseUses(rdr io.Reader) ([]string, error) {
	buf, err := io.ReadAll(rdr)
	if err != nil {
		return nil, err
	}
	dec := yaml.NewDecoder(bytes.NewReader(buf))
	uses := []string{}
	for {
		var doc yaml.Node
		if err := dec.Decode(&doc); err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return nil, err
		}
		collectUses(&doc, &uses)
	}
	return uses, nil
}

func collectUses(n *yaml.Node, uses *[]string) {
	if n.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(n.Content); i += 2 {
			k, v := n.Content[i], n.Content[i+1]
			if k.Value == "uses" && v.Kind == yaml.ScalarNode {
				*uses = append(*uses, strings.TrimSpace(v.Value))
				continue
			}
			collectUses(v, uses)
		}
		return
	}
	for _, c := range n.Content {
		collectUses(c, uses)
	}
}

func isLocal(ref string) bool {
	return strings.HasPrefix(ref, "./") || strings.HasPrefix(ref, "../")
}

// Ref is a parsed `uses:` reference to an action or reusable workflow in a
// GitHub repository: {owner}/{repo}[/{path}]@{ref}.
type Ref struct {
	Owner, Repo, Path, Version string
}

// ParseRef parses a remote `uses:` reference. Local (./...), docker://, and
// expression (${{ ... }}) references are not repositories, and return an
// error.
func ParseRef(s string) (*Ref, error) {
	switch {
	case isLocal(s):
		return nil, errors.New("local action")
	case strings.HasPrefix(s, "docker://"):
		return nil, errors.New("docker image")
	case strings.Contains(s, "${{"):
		return nil, errors.New("expression, resolved only at run time")
	}
	at := strings.LastIndex(s, "@")
	if at < 0 {
		return nil, errors.New("no @ref")
	}
	segs := strings.SplitN(s[:at], "/", 3)
	if len(segs) < 2 || segs[0] == "" || segs[1] == "" {
		return nil, errors.New("expected {owner}/{repo}[/{path}]@{ref}")
	}
	r := &Ref{Owner: segs[0], Repo: segs[1], Version: s[at+1:]}
	if len(segs) == 3 {
		r.Path = segs[2]
	}
	return r, nil
}

// ToCheck turns `uses:` references into checks of their GitHub repositories,
// one per repository.
func ToCheck(uses []string) []check.Check {
	byRepo := map[string]check.Check{}
	for _, s := range uses {
		r, err := ParseRef(s)
		if err != nil {
			logrus.Debugf("[%s] %q is not a repository reference (%s) ... skipping", Name, s, err)
			continue
		}
		name := r.Owner + "/" + r.Repo
		key := strings.ToLower(name)
		if _, ok := byRepo[key]; ok {
			continue
		}
		byRepo[key] = check.Check{
			Lang:    Name,
			PkgName: name,
			VcsUrl:  &urlpkg.URL{Scheme: "https", Host: "github.com", Path: "/" + name},
		}
	}
	toCheck := make([]check.Check, 0, len(byRepo))
	for _, ck := range byRepo {
		toCheck = append(toCheck, ck)
	}
	sort.Slice(toCheck, func(i, j int) bool { return toCheck[i].PkgName < toCheck[j].PkgName })
	return toCheck
}
