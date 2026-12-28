// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package eland

import (
	"sync"
)

// recordingIssues is an IssueWriter that keeps every row it was asked to
// append, so a test can assert what a reader would see.
type recordingIssues struct {
	mu     sync.Mutex
	rows   map[string][]IssueRecord
	fail   error
	failed int
}

func newRecordingIssues() *recordingIssues {
	return &recordingIssues{rows: map[string][]IssueRecord{}}
}

func (r *recordingIssues) AppendIssue(leaf string, row IssueRecord) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.fail != nil {
		r.failed++
		return r.fail
	}
	r.rows[leaf] = append(r.rows[leaf], row)
	return nil
}

func (r *recordingIssues) newest(leaf string) (IssueRecord, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	rows := r.rows[leaf]
	if len(rows) == 0 {
		return IssueRecord{}, false
	}
	return rows[len(rows)-1], true
}

func (r *recordingIssues) count(leaf string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.rows[leaf])
}

// setIssuesForTest installs the writer on a plain test root, where the mount
// guard in SetIssue would refuse it.
func setIssuesForTest(queue *LaunchQueue, writer IssueWriter) {
	queue.mu.Lock()
	defer queue.mu.Unlock()
	queue.issues = writer
}
