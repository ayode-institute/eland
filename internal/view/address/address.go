// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

// Package address computes a registry leaf path from an issue, and nothing else.
//
// The address is a pure function of one issue string: a leaf name never changes,
// so a path is addressable only while the function that produced it never
// changes. There is deliberately no version level, no configurable depth and no
// fallback: a geometry that varies destroys the one property being bought.
//
// The declared geometry is four levels of two decimal digits and eight digits of
// zero padding:
//
//	<root>/<project>/<dd>/<dd>/<dd>/<dd>/<project>-<8 digits>/
//	issue 4979 → example-project/00/00/49/79/example-project-00004979
//
// A pointer to a pointer is a defect and this package offers no way to follow
// one; resolving a pointer is the registry package's single hop, not a chain.
package address

import (
	"errors"
	"fmt"
	"path"
	"regexp"
	"strconv"
	"strings"
)

// MaxIssue is the largest addressable issue number. A number above it is a
// schema event, so the address is refused rather than invented.
const MaxIssue = 99999999

// ProjectPattern is the directory-name grammar every component of a leaf path
// must satisfy. It is written to match the mounted store's own rule for
// directory components, so an address this package accepts is always a path the
// store can represent. The leading class excludes `_`, which the store reserves
// for system use at every depth.
var ProjectPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*$`)

// ErrAddress names every refusal this package makes.
var ErrAddress = errors.New("invalid registry address")

// Issue is one canonical issue: owner, repository and number.
type Issue struct {
	Owner  string
	Repo   string
	Number int64
}

// Parse reads the canonical `owner/repo#number` form.
//
// The canonical form is the only form accepted. Vaguer spellings — a bare
// number, a full URL, an owner omitted — are refused rather than normalized,
// because a normalized address is a guessed address.
func Parse(s string) (Issue, error) {
	hash := strings.LastIndexByte(s, '#')
	if hash < 0 {
		return Issue{}, fmt.Errorf("%w: %q has no #number", ErrAddress, s)
	}
	ownerRepo, digits := s[:hash], s[hash+1:]
	slash := strings.IndexByte(ownerRepo, '/')
	if slash <= 0 || slash == len(ownerRepo)-1 {
		return Issue{}, fmt.Errorf("%w: %q is not owner/repo", ErrAddress, ownerRepo)
	}
	owner, repo := ownerRepo[:slash], ownerRepo[slash+1:]
	if strings.Contains(repo, "/") {
		return Issue{}, fmt.Errorf("%w: %q has more than one repository component", ErrAddress, ownerRepo)
	}
	if digits == "" || strings.Trim(digits, "0123456789") != "" {
		return Issue{}, fmt.Errorf("%w: %q is not a decimal issue number", ErrAddress, digits)
	}
	number, err := strconv.ParseInt(digits, 10, 64)
	if err != nil {
		return Issue{}, fmt.Errorf("%w: issue number %q is out of range", ErrAddress, digits)
	}
	if number < 1 {
		return Issue{}, fmt.Errorf("%w: issue number %d is not addressable", ErrAddress, number)
	}
	if number > MaxIssue {
		return Issue{}, fmt.Errorf("%w: issue number %d exceeds %d, which is a schema event rather than a path", ErrAddress, number, MaxIssue)
	}
	issue := Issue{Owner: owner, Repo: repo, Number: number}
	// A parsed issue is always addressable: the project must reduce to a valid
	// directory name, or the value would be parseable and useless.
	if _, err := issue.Leaf(); err != nil {
		return Issue{}, err
	}
	return issue, nil
}

// String returns the canonical `owner/repo#number` form carried by every row.
func (i Issue) String() string {
	return fmt.Sprintf("%s/%s#%d", i.Owner, i.Repo, i.Number)
}

// Project returns the project component of the leaf path: the repository name
// with dots replaced by hyphens.
//
// Dots are replaced because the mounted store reserves `.` for field
// references. The owner is not part of the path — the declared geometry names
// the repository only — so the owner survives in the rows and not in the
// address.
func (i Issue) Project() (string, error) {
	project := strings.ReplaceAll(i.Repo, ".", "-")
	if !ProjectPattern.MatchString(project) {
		return "", fmt.Errorf("%w: repository %q does not reduce to a valid directory name (%q)", ErrAddress, i.Repo, project)
	}
	return project, nil
}

// Leaf returns the leaf path segments, relative to a registry root.
//
// Sharding is most-significant first: issue 123456 becomes 00/12/34/56.
func (i Issue) Leaf() ([]string, error) {
	project, err := i.Project()
	if err != nil {
		return nil, err
	}
	padded := fmt.Sprintf("%08d", i.Number)
	if len(padded) != 8 {
		return nil, fmt.Errorf("%w: issue number %d does not fit eight digits", ErrAddress, i.Number)
	}
	return []string{
		project,
		padded[0:2],
		padded[2:4],
		padded[4:6],
		padded[6:8],
		project + "-" + padded,
	}, nil
}

// LeafPath returns the leaf path relative to a registry root, slash separated.
func (i Issue) LeafPath() (string, error) {
	parts, err := i.Leaf()
	if err != nil {
		return "", err
	}
	return path.Join(parts...), nil
}
