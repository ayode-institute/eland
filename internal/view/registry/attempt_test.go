// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package registry

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ayode-institute/eland/internal/view/records"
)

const attemptTestMeta = `{"_metadata":{"fileVersion":"0000000000000000000000000000000000000000000000000000000000000000"}}` + "\n"

func writeAttemptRows(t *testing.T, dir, name string, rows ...string) {
	t.Helper()
	body := strings.Join(rows, "\n") + "\n" + attemptTestMeta
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// The newest row is the current attempt; a missing collection is an absence, not
// a zero.
func TestCurrentAttemptReadsTheNewestRow(t *testing.T) {
	leaf := &Leaf{Path: t.TempDir()}
	attempt, err := leaf.CurrentAttempt()
	if err != nil || attempt != nil {
		t.Fatalf("empty leaf: attempt=%+v err=%v", attempt, err)
	}
	writeAttemptRows(t, leaf.Path, "@attempts",
		`{"version":2,"issue":"o/p#1","ticket":78,"kind":"author","status":"queued","requestedAt":"2026-12-21T02:30:00Z","ts":"2026-12-21T02:30:01Z"}`,
		`{"version":2,"issue":"o/p#1","ticket":78,"kind":"author","state":"implemented","stateKind":"work","status":"running","requestedAt":"2026-12-21T02:30:00Z","ts":"2026-12-21T02:31:00Z"}`,
	)
	attempt, err = leaf.CurrentAttempt()
	if err != nil {
		t.Fatal(err)
	}
	if attempt == nil || attempt.Ticket != 78 || attempt.Status != records.StatusRunning ||
		attempt.State != "implemented" {
		t.Fatalf("attempt = %+v", attempt)
	}
}

// The TUI reads every leaf collection through describeLogRow; the projection is
// a row it can show, not "no log format".
func TestDescribeAttemptLogRow(t *testing.T) {
	row, err := describeLogRow("@attempts", []byte(`{"version":2,"issue":"o/p#1","ticket":78,"kind":"author","state":"implemented","stateKind":"work","status":"running","requestedAt":"2026-12-21T02:30:00Z","ts":"2026-12-21T02:31:00Z"}`))
	if err != nil {
		t.Fatal(err)
	}
	if row.subject != "attempt" || len(row.words) != 3 || row.words[0] != "author" || row.words[1] != "running" || row.words[2] != "implemented" {
		t.Fatalf("row = %+v", row)
	}
	fields := map[string]string{}
	for _, field := range row.fields {
		fields[field.name] = field.value
	}
	if fields["ticket"] != "78" || fields["requested"] == "" || fields["updated"] == "" {
		t.Fatalf("fields = %v", fields)
	}
	if row.at.IsZero() {
		t.Fatal("the row carries no time")
	}
}
