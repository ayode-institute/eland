// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package view

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ayode-institute/eland/internal/view/registry"
	"github.com/ayode-institute/eland/internal/view/render"
)

const terminalWorkflow = `{"v":2,"ts":"2026-12-27T22:52:20Z","issue":"o/proj#1","run":"run-1","step":"closed-1","instance":"i-1","state":"closed","stateKind":"terminal","status":"terminal","terminal":{"outcome":"cancelled","delivered":false,"authorizedBy":"policy:route-monitor","reason":"Operator override","decidedAt":"2026-12-27T22:52:20Z"}}`

const suspendedWorkflow = `{"v":2,"ts":"2026-12-27T22:47:37Z","issue":"o/proj#1","run":"run-1","step":"deploying-1","instance":"i-1","state":"deploying","stateKind":"work","status":"suspended","suspension":{"reason":"failure","since":"2026-12-27T22:47:37Z","finding":"context canceled"}}`

const terminalAttempt = `{"version":2,"issue":"o/proj#1","ticket":673,"kind":"route","state":"deploying","stateKind":"work","status":"terminal","terminal":{"outcome":"cancelled","delivered":false,"authorizedBy":"policy:route-monitor","reason":"Operator override","decidedAt":"2026-12-27T22:52:20Z"},"requestedAt":"2026-12-27T15:22:34Z","ts":"2026-12-27T22:52:20Z"}`

type linkFixture struct {
	storage      string
	registryRoot string
	leafDir      string
	linkPath     string
}

func newLinkFixture(t *testing.T, bucket, workflow, attempts string) linkFixture {
	t.Helper()
	storage := t.TempDir()
	registryRoot := filepath.Join(storage, "registry")
	leafDir := filepath.Join(registryRoot, "proj", "00", "00", "00", "01", "proj-00000001")
	if err := os.MkdirAll(leafDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(registryRoot, "_live"), 0o755); err != nil {
		t.Fatal(err)
	}
	bucketDir := filepath.Join(registryRoot, bucket)
	if err := os.MkdirAll(bucketDir, 0o755); err != nil {
		t.Fatal(err)
	}
	linkPath := filepath.Join(bucketDir, "proj-00000001")
	if err := os.Symlink("../proj/00/00/00/01/proj-00000001", linkPath); err != nil {
		t.Fatal(err)
	}
	stateDir := filepath.Join(storage, "proj", "1", "state")
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if workflow != "" {
		writeSnapshot(t, filepath.Join(stateDir, "workflow.json"), workflow)
	}
	if attempts != "" {
		writeCollection(t, filepath.Join(leafDir, "@attempts"), attempts)
	}
	return linkFixture{storage: storage, registryRoot: registryRoot, leafDir: leafDir, linkPath: linkPath}
}

func writeSnapshot(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func writeCollection(t *testing.T, path, row string) {
	t.Helper()
	body := row + "\n" + `{"_metadata":{"fileVersion":"0000000000000000000000000000000000000000000000000000000000000000"}}` + "\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestRemoveTerminalLinkClearsStaleSuspendedLinkForCompletedLeaf(t *testing.T) {
	for _, tc := range []struct {
		name     string
		bucket   string
		workflow string
		attempts string
	}{
		{"terminal workflow in attention", "_attention", terminalWorkflow, ""},
		{"terminal workflow in waiting", "_waiting", terminalWorkflow, ""},
		{"newer terminal attempt over suspended workflow", "_attention", suspendedWorkflow, terminalAttempt},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := newLinkFixture(t, tc.bucket, tc.workflow, tc.attempts)
			service := NewService(fixture.registryRoot, fixture.storage)
			if err := service.RemoveTerminalLink("_closed", "proj-00000001"); err != nil {
				t.Fatalf("RemoveTerminalLink: %v", err)
			}
			if _, err := os.Lstat(fixture.linkPath); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("the stale %s link survived: %v", tc.bucket, err)
			}
			if _, err := os.Stat(fixture.leafDir); err != nil {
				t.Fatalf("the leaf was removed: %v", err)
			}
		})
	}
}

func TestRemoveTerminalLinkRefusesStaleSuspendedLinkForNonTerminalLeaf(t *testing.T) {
	fixture := newLinkFixture(t, "_attention", suspendedWorkflow, "")
	service := NewService(fixture.registryRoot, fixture.storage)
	err := service.RemoveTerminalLink("_closed", "proj-00000001")
	if err == nil {
		t.Fatal("a nonterminal stale attention link was removed")
	}
	if !strings.Contains(err.Error(), "remove _closed link") {
		t.Fatalf("error = %v, want the missing terminal-link refusal", err)
	}
	if _, statErr := os.Lstat(fixture.linkPath); statErr != nil {
		t.Fatalf("the attention link was altered: %v", statErr)
	}
}

func TestRemoveTerminalLinkRemovesTheNamedTerminalLinkFirst(t *testing.T) {
	fixture := newLinkFixture(t, "_closed", terminalWorkflow, "")
	service := NewService(fixture.registryRoot, fixture.storage)
	if err := service.RemoveTerminalLink("_closed", "proj-00000001"); err != nil {
		t.Fatalf("RemoveTerminalLink: %v", err)
	}
	if _, err := os.Lstat(fixture.linkPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the closed link survived: %v", err)
	}
}

func TestAttachIssueMetadataReadsIssueCollection(t *testing.T) {
	leafDir := t.TempDir()
	writeCollection(t, filepath.Join(leafDir, "@issue"),
		`{"version":1,"issue":"o/proj#1","title":"Stored title","description":"Stored description","ts":"2026-12-28T01:00:00Z"}`)
	brokenDir := t.TempDir()
	writeCollection(t, filepath.Join(brokenDir, "@issue"), `{"version":2,"issue":"o/proj#2","ts":"2026-12-28T01:00:00Z"}`)
	instances := []render.Instance{
		{Key: "with-issue", Issue: "o/proj#1", Verdict: "working"},
		{Key: "broken-issue", Issue: "o/proj#2", Verdict: "working"},
	}
	attachIssueMetadata(instances, map[string]*registry.Leaf{
		"with-issue":   {Path: leafDir},
		"broken-issue": {Path: brokenDir},
	})
	if instances[0].Title != "Stored title" || instances[0].Description != "Stored description" || instances[0].IssueError != "" {
		t.Fatalf("issue metadata = %+v", instances[0])
	}
	if instances[1].Title != "" || instances[1].IssueError == "" {
		t.Fatalf("broken issue metadata = %+v", instances[1])
	}
	state := liveState{document: render.Live{Instances: instances}}
	rows := state.rowsOf()
	if len(rows) != 2 {
		t.Fatalf("rows = %+v", rows)
	}
	for _, row := range rows {
		if row.Key == "with-issue" && (row.Title != "Stored title" || row.Description != "Stored description") {
			t.Fatalf("issue row = %+v", row)
		}
	}
}
