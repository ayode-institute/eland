// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package eland

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"syscall"
)

// IssueReference is the per-issue metadata collection Eland maintains beside
// the admission log. Every row is a snapshot of the issue's supplied metadata,
// and the newest row wins.
const IssueReference = "@issue"

const issueRecordVersion = 1

// IssueRecord is one row of the issue metadata collection: the issue title and
// description supplied when the issue was admitted. It is issue-level metadata,
// distinct from the current-attempt projection.
type IssueRecord struct {
	Version     int    `json:"version"`
	Issue       string `json:"issue"`
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"`
	TS          string `json:"ts"`
}

// IssueWriter appends one metadata row to an issue leaf. The production
// implementation is the Sassaby `[_count]` selector; tests can substitute a
// plain recorder.
type IssueWriter interface {
	AppendIssue(leaf string, row IssueRecord) error
}

// SassabyIssue appends the issue metadata through the mount's own append
// selector. It never rewrites an existing row.
type SassabyIssue struct{}

// AppendIssue writes one row to <leaf>/@issue[_count].
func (SassabyIssue) AppendIssue(leaf string, row IssueRecord) error {
	encoded, err := json.Marshal(row)
	if err != nil {
		return err
	}
	path := filepath.Join(leaf, IssueReference)
	file, err := os.OpenFile(path+"[_count]", os.O_CREATE|os.O_WRONLY|os.O_TRUNC|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return err
	}
	_, writeErr := file.Write(append(encoded, '\n'))
	return errors.Join(writeErr, file.Close())
}

// sameIssueRecord reports whether two rows carry the same issue metadata. The
// timestamp is excluded so a repeated reconciliation appends no row.
func sameIssueRecord(left, right IssueRecord) bool {
	return left.Issue == right.Issue && left.Title == right.Title &&
		left.Description == right.Description
}
