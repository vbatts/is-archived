// Package gitlab checks whether repositories hosted on gitlab.com, or on a
// self-hosted GitLab instance, are archived.
//
// GitLab's REST API omits the `archived` field for unauthenticated requests,
// so this uses the GraphQL API, which exposes it for public projects:
//
//	curl -sG https://gitlab.com/api/graphql \
//	  --data-urlencode 'query={ project(fullPath: "gitlab-org/gitlab-ui") { archived } }'
package gitlab
