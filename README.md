# is-archived

Check if the repos you're depending on are archived upstream.

Currently checks:
- golang `go.mod`
- rust `Cargo.toml` and `Cargo.lock`
- nodejs `package.json`
- python `requirements.txt` and `pyproject.toml`
- git submodules `.gitmodules`
- GitHub Actions `uses:` in `.github/workflows/*`

## Usage

```shell
vbatts@weasel:~/src/github.com/vbatts/is-archived$ is-archived
INFO[0000] found 'go.mod'. Running `go mod edit -json'
INFO[0000] checking 6 github projects ...
vbatts@possibly:~/src/cc/image-rs$ is-archived
INFO[0000] found 'Cargo.toml'                           
INFO[0000] "" does not match "attestation_agent"        
INFO[0001] "" does not match "ocicrypt-rs"              
INFO[0001] "sigstore" does not list a repository        
INFO[0001] checking 28 github projects ...              
vbatts@possibly:~/src/cc/image-rs$ 

```

## Install

```shell
go install github.com/vbatts/is-archived@latest
```

## Github Rate Limit

With even a project like kubernetes, you'll hit the Github rate limit on the first run.

Go create a personal access token (PAT) on your [Github Setting](https://github.com/settings/tokens?type=beta), and export it as a local environment variable.

```shell
export GITHUB_TOKEN=<your_github_pat>
```

## GitLab

Projects on gitlab.com, and on self-hosted GitLab instances, are checked without a token.
Optionally, a gitlab.com personal access token (with `read_api` scope) raises the rate limit and allows checking private projects.
It is only ever sent to gitlab.com.

```shell
export GITLAB_TOKEN=<your_gitlab_pat>
```

## Roadmap Ideas

- [ ] multiple source code services
  - [x] github repo API
  - [x] gitlab GraphQL API (gitlab.com and self-hosted) https://docs.gitlab.com/api/graphql/reference/#queryproject
  - [ ] bitbucket project API (like https://developer.atlassian.com/cloud/bitbucket/rest/api-group-repositories/#api-repositories-workspace-repo-slug-get)
  - [x] gogs/gitea/forgejo API (like https://docs.gitea.com/api/1.23/#tag/repository/operation/repoGet)
- [ ] multiple languages
  - [x] golang `go.mod`
  - [x] javascript / npm `packages.json`
  - [x] python / pypi `requirements.txt`
    - [x] `pyproject.toml` https://packaging.python.org/en/latest/guides/writing-pyproject-toml/
  - [x] rust `Cargo.toml`
  - [x] `.gitmodules`
  - [x] sourced workflows in `.github/workflows/*`
  - [ ] ruby / rubygems `Gemfile`
    - [API](https://guides.rubygems.org/rubygems-org-api/)
    - [Gemfile locks](https://stackoverflow.com/questions/7517524/understanding-the-gemfile-lock-file)
    - [Bundler Lockfile parser](https://github.com/rubygems/rubygems/blob/07e3756fd894e5ded0206bc309dc64ff8ba48f8f/bundler/lib/bundler/lockfile_parser.rb#L4)
  - [ ] C#/.NET `*.csproj` has PackageReference's
  - [ ] PHP `composer.json`
  - [ ] Java / Kotlin `pom.xml` and `build.gradle` files
  - [ ] who knows?
- [x] golang to pull-through the HTML `<meta name="go-import" ...` redirects
- [ ] detect if stdout is terminal or pipe. If Terminal, then get fancy with [bubbletea](https://github.com/charmbracelet/bubbletea)

