// Package gitmodules checks the upstream repositories of git submodules,
// as listed in a superproject's `.gitmodules`.
//
// https://git-scm.com/docs/gitmodules
package gitmodules

import (
	"bufio"
	"fmt"
	"io"
	urlpkg "net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/sirupsen/logrus"
	"github.com/vbatts/is-archived/pkg/check"
	"github.com/vbatts/is-archived/pkg/types"
)

const (
	Name           = "git submodules"
	GitModulesFile = ".gitmodules"
)

func init() {
	if err := types.RegisterPackager(gitmodulesPackager{}); err != nil {
		logrus.Errorf("failed to register Packager for %q", GitModulesFile)
	}
}

type gitmodulesPackager struct{}

func (gp gitmodulesPackager) Name() string {
	return Name
}

func (gp gitmodulesPackager) FileType() string {
	return GitModulesFile
}

func (gp gitmodulesPackager) LoadFile(filename string) ([]check.Check, error) {
	subs, err := LoadFile(filename)
	if err != nil {
		return nil, err
	}
	return ToCheck(subs, filepath.Dir(filename))
}

// Submodule is one `[submodule "name"]` section.
type Submodule struct {
	Name string
	Path string
	URL  string
}

// LoadFile reads and parses a `.gitmodules` file.
func LoadFile(filename string) ([]Submodule, error) {
	fh, err := os.Open(filename)
	if err != nil {
		return nil, err
	}
	defer fh.Close()
	return Parse(fh)
}

// Parse reads the submodule sections of a git-config formatted `.gitmodules`.
// It handles what appears in practice: `[submodule "name"]` headers,
// case-insensitive keys, quoted values, `#`/`;` comments, and backslash line
// continuations. Sections other than submodule are ignored.
func Parse(rdr io.Reader) ([]Submodule, error) {
	subs := []Submodule{}
	var cur *Submodule
	scanner := bufio.NewScanner(rdr)
	lineno := 0
	for scanner.Scan() {
		lineno++
		line := scanner.Text()
		for strings.HasSuffix(line, `\`) && scanner.Scan() {
			lineno++
			line = strings.TrimSuffix(line, `\`) + scanner.Text()
		}
		line = strings.TrimSpace(line)
		if line == "" || line[0] == '#' || line[0] == ';' {
			continue
		}

		if line[0] == '[' {
			end := strings.LastIndex(line, "]")
			if end < 0 {
				return nil, fmt.Errorf("line %d: unterminated section header %q", lineno, line)
			}
			cur = nil
			header := strings.TrimSpace(line[1:end])
			sp := strings.IndexAny(header, " \t")
			if sp < 0 || !strings.EqualFold(header[:sp], "submodule") {
				continue
			}
			name, err := unquote(strings.TrimSpace(header[sp:]))
			if err != nil {
				return nil, fmt.Errorf("line %d: %w", lineno, err)
			}
			subs = append(subs, Submodule{Name: name})
			cur = &subs[len(subs)-1]
			continue
		}
		if cur == nil {
			continue
		}

		key, val, found := strings.Cut(line, "=")
		key = strings.ToLower(strings.TrimSpace(key))
		if !found {
			continue // a bare key is a boolean true; nothing we need
		}
		v, err := parseValue(val)
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", lineno, err)
		}
		switch key {
		case "path":
			cur.Path = v
		case "url":
			cur.URL = v
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return subs, nil
}

// unquote handles a section's `"subsection name"`.
func unquote(s string) (string, error) {
	if len(s) < 2 || s[0] != '"' || s[len(s)-1] != '"' {
		return "", fmt.Errorf("expected a quoted submodule name, got %q", s)
	}
	return strings.NewReplacer(`\"`, `"`, `\\`, `\`).Replace(s[1 : len(s)-1]), nil
}

// parseValue handles a value's surrounding whitespace, double-quoted parts,
// backslash escapes, and trailing comments.
func parseValue(s string) (string, error) {
	var b strings.Builder
	inQuote := false
	s = strings.TrimSpace(s)
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '"':
			inQuote = !inQuote
		case c == '\\' && i+1 < len(s):
			i++
			switch s[i] {
			case 'n':
				b.WriteByte('\n')
			case 't':
				b.WriteByte('\t')
			default:
				b.WriteByte(s[i])
			}
		case (c == '#' || c == ';') && !inQuote:
			return strings.TrimSpace(b.String()), nil
		default:
			b.WriteByte(c)
		}
	}
	if inQuote {
		return "", fmt.Errorf("unterminated quote in %q", s)
	}
	return strings.TrimSpace(b.String()), nil
}

// originURL returns the superproject's `origin` remote URL, which relative
// submodule URLs are resolved against. Swappable for tests.
var originURL = func(dir string) (string, error) {
	out, err := exec.Command("git", "-C", dir, "config", "--get", "remote.origin.url").Output()
	if err != nil {
		return "", fmt.Errorf("getting remote.origin.url in %q: %w", dir, err)
	}
	return strings.TrimSpace(string(out)), nil
}

func isRelative(u string) bool {
	return strings.HasPrefix(u, "./") || strings.HasPrefix(u, "../")
}

// resolveRelative resolves a submodule URL like "../sibling.git" the way git
// does: relative to the superproject's remote URL, as though that were a
// directory. So "../sibling" against https://host/org/super is
// https://host/org/sibling.
func resolveRelative(base *urlpkg.URL, rel string) *urlpkg.URL {
	u := *base
	u.Path = strings.TrimSuffix(path.Join(base.Path, rel), ".git")
	return &u
}

// ToCheck resolves each submodule's URL to the upstream repository. dir is
// the superproject's directory, needed only for relative URLs.
func ToCheck(subs []Submodule, dir string) ([]check.Check, error) {
	toCheck := []check.Check{}
	var base *urlpkg.URL
	var baseErr error
	baseLoaded := false

	for _, sub := range subs {
		name := sub.Path
		if name == "" {
			name = sub.Name
		}
		if sub.URL == "" {
			logrus.Infof("[%s] %q has no url ... skipping", Name, name)
			continue
		}

		var u *urlpkg.URL
		if isRelative(sub.URL) {
			if !baseLoaded {
				baseLoaded = true
				var raw string
				if raw, baseErr = originURL(dir); baseErr == nil {
					base, baseErr = check.ParseRepoURL(raw)
				}
			}
			if baseErr != nil {
				logrus.Infof("[%s] %q has relative url %q, but the superproject's origin could not be determined (%s) ... skipping", Name, name, sub.URL, baseErr)
				continue
			}
			u = resolveRelative(base, sub.URL)
		} else {
			var err error
			u, err = check.ParseRepoURL(sub.URL)
			if err != nil {
				logrus.Infof("[%s] %q url %q is not a remote repository (%s) ... skipping", Name, name, sub.URL, err)
				continue
			}
		}
		toCheck = append(toCheck, check.Check{
			Lang:    Name,
			PkgName: name,
			VcsUrl:  u,
		})
	}

	sort.Slice(toCheck, func(i, j int) bool { return toCheck[i].PkgName < toCheck[j].PkgName })
	return toCheck, nil
}
