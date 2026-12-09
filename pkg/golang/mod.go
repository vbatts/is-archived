package golang

import (
	"encoding/json"
	"fmt"
	urlpkg "net/url"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/sirupsen/logrus"
	"github.com/vbatts/is-archived/pkg/check"
	"github.com/vbatts/is-archived/pkg/types"
	"github.com/vbatts/is-archived/pkg/vcs"
)

const (
	Name      = "go.mod (golang)"
	GoModFile = "go.mod"
)

func init() {
	if err := types.RegisterPackager(goPackager{fileType: GoModFile}); err != nil {
		logrus.Errorf("failed to register Packager for %q", GoModFile)
	}
}

type goPackager struct {
	fileType string
}

func (gp goPackager) Name() string {
	return Name
}

func (gp goPackager) FileType() string {
	return gp.fileType
}

func (gp goPackager) LoadFile(filename string) ([]check.Check, error) {
	gmf, err := LoadGoModFile(filename)
	if err != nil {
		return nil, err
	}
	return ToCheck(gmf)
}

func LoadGoModFile(fpath string) (*Mod, error) {
	cmd := exec.Command("go", "mod", "edit", "-json")
	base := filepath.Base(fpath)
	if base != "." && base != "go.mod" {
		// then we're not running against our current directory
		cmd.Dir = fpath // maybe should insure this is a directory :-D
	}

	buf, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("failed getting go.mod from %q: %w", fpath, err)
	}
	// get modfile struct
	m := Mod{}
	err = json.Unmarshal(buf, &m)
	if err != nil {
		return nil, fmt.Errorf("failed to unmarshal %q: %w", fpath, err)
	}
	return &m, nil
}

type Mod struct {
	Require []Import `json:"Require"`
}

type Import struct {
	Path     string `json:"Path"`
	Version  string `json:"Version"`
	Indirect bool   `json:"Indirect"`
}

func hasPrefixArray(str string, arr []string) bool {
	for _, v := range arr {
		if strings.HasPrefix(str, v) {
			return true
		}
	}
	return false
}

// metaImportForPath is swappable so tests can avoid network lookups.
var metaImportForPath = vcs.MetaImportForPath

func ToCheck(m *Mod) ([]check.Check, error) {
	// collect the list first
	toCheck := []check.Check{}
	rDomains := types.RepoerDomains()
	for _, req := range m.Require {
		if !hasPrefixArray(req.Path, rDomains) {
			logrus.Debugf("[%s] inspecting possible meta path %q", Name, req.Path)
			_, mi, err := metaImportForPath(req.Path)
			if err == nil { // ignoring this error as we'll just skip and continue ...
				if len(mi) == 0 {
					// we didn't get any meta imports from that import path
					logrus.Debugf("[%s] skipping %q as it had no HTML Meta go-imports", Name, req.Path)
					continue
				}
				u, err := urlpkg.Parse(mi[0].RepoRoot)
				if err != nil {
					logrus.Infof("[%s] skipping %q as %q didn't parse well: %v", Name, req.Path, mi[0].RepoRoot, err)
					continue
				}
				// Hand it on even if no Repoer claims u.Host by domain:
				// types.RepoerRun falls back to wildcard Repoers (e.g.
				// forgejo/gitea, which may be self-hosted anywhere).
				u.Path = strings.TrimSuffix(u.Path, ".git")
				toCheck = append(toCheck, check.Check{
					Lang:    Name,
					PkgName: req.Path,
					VcsUrl:  u,
				})
			}
			continue
		}

		u, err := urlpkg.Parse(fmt.Sprintf("https://%s", req.Path))
		if err != nil {
			logrus.Debugf("[%s] skipping %q as %q didn't parse well: %v", Name, req.Path, fmt.Sprintf("https://%s", req.Path), err)
			continue
		}
		toCheck = append(toCheck, check.Check{
			Lang:    Name,
			PkgName: req.Path,
			VcsUrl:  u,
		})
	}
	return toCheck, nil
}
