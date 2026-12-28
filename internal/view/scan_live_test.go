// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package view

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ayode-institute/eland/internal/view/address"
	"github.com/ayode-institute/eland/internal/view/registry"
)

func mustParseIssue(t *testing.T, raw string) address.Issue {
	t.Helper()
	issue, err := address.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return issue
}

func TestScanLiveQueueRowDoesNotDuplicateLiveLeafWithoutIssue(t *testing.T) {
	rootDir := t.TempDir()
	leafDir := filepath.Join(rootDir, "proj", "00", "00", "00", "01", "proj-00000001")
	if err := os.MkdirAll(leafDir, 0o755); err != nil {
		t.Fatal(err)
	}
	issueRow := `{"description":"d","issue":"o/proj#1","title":"t","ts":"2026-12-28T17:07:05Z","version":1}` + "\n" +
		`{"_metadata":{"fileVersion":"` + strings.Repeat("0", 64) + `"}}` + "\n"
	if err := os.WriteFile(filepath.Join(leafDir, "@issue"), []byte(issueRow), 0o644); err != nil {
		t.Fatal(err)
	}
	liveDir := filepath.Join(rootDir, "_live")
	if err := os.MkdirAll(liveDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../proj/00/00/00/01/proj-00000001", filepath.Join(liveDir, "proj-00000001")); err != nil {
		t.Fatal(err)
	}
	index := filepath.Join(rootDir, "_index", "@pendingLeases")
	if err := os.MkdirAll(filepath.Dir(index), 0o755); err != nil {
		t.Fatal(err)
	}
	body := `{"version":2,"ticket":1,"issue":"o/proj#1","status":"running","requiredResources":[],"action":"starting"}` + "\n" +
		`{"_metadata":{"fileVersion":"` + strings.Repeat("0", 64) + `"}}` + "\n"
	if err := os.WriteFile(index, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	root, err := registry.Open(rootDir)
	if err != nil {
		t.Fatal(err)
	}
	if leaf, found, leafErr := root.Leaf(mustParseIssue(t, "o/proj#1")); leafErr != nil || !found {
		t.Fatalf("leaf lookup found=%v err=%v leaf=%v", found, leafErr, leaf)
	}
	document, _, err := scanLive(root)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]int{}
	for _, instance := range document.Instances {
		seen[instance.Key]++
	}
	if seen["proj-00000001"] != 1 {
		t.Fatalf("rows for proj-00000001 = %d, want 1: %+v", seen["proj-00000001"], document.Instances)
	}
	if len(document.Instances) != 1 {
		t.Fatalf("instances = %+v, want one row", document.Instances)
	}
	instance := document.Instances[0]
	if instance.Issue != "o/proj#1" || instance.Queue == nil || instance.Queue.Ticket != 1 {
		t.Fatalf("instance = %+v, want queue attached with issue", instance)
	}
}
