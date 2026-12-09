package gitlab

import (
	"errors"
	"fmt"
	"os"

	"github.com/sirupsen/logrus"
	"github.com/vbatts/is-archived/pkg/check"
	"github.com/vbatts/is-archived/pkg/types"
)

// Name identifies this Repoer's checks in logs.
const Name = "GitLab"

const domain = "gitlab.com"

func init() {
	types.RegisterRepoer(gitlabRepoer{token: os.Getenv("GITLAB_TOKEN")})
	types.RegisterRepoer(selfHostedRepoer{})
}

// gitlabRepoer checks repositories on gitlab.com. GITLAB_TOKEN is optional,
// but raises the rate limit and allows checking private projects.
type gitlabRepoer struct {
	token string
}

func (r gitlabRepoer) Domain() string {
	return domain
}

func (r gitlabRepoer) Run(ck *check.Check) error {
	p, err := FetchProject(ck.VcsUrl, r.token)
	if err != nil {
		return err
	}
	if p == nil {
		return fmt.Errorf("no project found on %s for %q (renamed, private, or not a project URL?)", domain, ck.VcsUrl.Path)
	}
	ck.Archived = p.Archived
	return nil
}

// selfHostedRepoer is a wildcard Repoer for self-hosted GitLab instances
// (e.g. gitlab.gnome.org, salsa.debian.org), which can be at any domain. See
// types.Repoer.Domain. It is tried against hosts no other Repoer claimed, so
// a host that doesn't look like GitLab is expected, not an error. It never
// sends GITLAB_TOKEN, since that is a gitlab.com credential and these hosts
// are arbitrary.
type selfHostedRepoer struct{}

func (r selfHostedRepoer) Domain() string {
	return ""
}

func (r selfHostedRepoer) Run(ck *check.Check) error {
	p, err := FetchProject(ck.VcsUrl, "")
	if err != nil {
		var ngl notGitLabError
		if errors.As(err, &ngl) {
			logrus.Debugf("[%s] %s does not look like a GitLab instance: %s", Name, ck.VcsUrl.Host, err)
			return nil
		}
		return err
	}
	if p == nil {
		logrus.Debugf("[%s] %s has no project for %q", Name, ck.VcsUrl.Host, ck.VcsUrl.Path)
		return nil
	}
	ck.Archived = p.Archived
	return nil
}
