// Package github talks to the GitHub REST API for a validated repository.
package github

import (
	"fmt"
	"regexp"
	"strings"
)

var (
	ownerPattern = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,37}[A-Za-z0-9])?$`)
	repoPattern  = regexp.MustCompile(`^[A-Za-z0-9._-]{1,100}$`)
)

// Repo is a validated GitHub repository identifier (owner/name).
type Repo struct {
	Owner string
	Name  string
}

// String formats the repository as owner/name.
func (r Repo) String() string {
	return r.Owner + "/" + r.Name
}

// ParseRepo validates and parses an "owner/name" repository identifier.
func ParseRepo(raw string) (Repo, error) {
	owner, name, ok := strings.Cut(raw, "/")
	if !ok || strings.Contains(name, "/") {
		return Repo{}, fmt.Errorf("invalid repository %q: expected owner/name", raw)
	}
	if !ownerPattern.MatchString(owner) {
		return Repo{}, fmt.Errorf("invalid repository owner %q", owner)
	}
	if name == "." || name == ".." || !repoPattern.MatchString(name) {
		return Repo{}, fmt.Errorf("invalid repository name %q", name)
	}
	return Repo{Owner: owner, Name: name}, nil
}
