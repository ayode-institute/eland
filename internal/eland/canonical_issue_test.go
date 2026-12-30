// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package eland

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCanonicalIssueForLeafUsesWriterStateSpelling(t *testing.T) {
	storage := t.TempDir()
	registryRoot := filepath.Join(storage, "registry")
	leaf := filepath.Join(registryRoot, "my-proj", "00", "00", "00", "01", "my-proj-00000001")
	stateDir := filepath.Join(storage, "my-proj", "1", "state")
	if err := os.MkdirAll(leaf, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stateDir, "workflow.json"),
		[]byte(`{"v":2,"issue":"o/my.proj#1"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := canonicalIssueForLeaf(registryRoot, storage, "o/my-proj#1"); got != "o/my.proj#1" {
		t.Fatalf("canonical issue = %q, want canonical writer spelling", got)
	}
}

func TestOpenLaunchQueueNormalizesIssueSpellingFromLeaf(t *testing.T) {
	storage := t.TempDir()
	registryRoot := filepath.Join(storage, "registry")
	leaf := filepath.Join(registryRoot, "my-proj", "00", "00", "00", "01", "my-proj-00000001")
	stateDir := filepath.Join(storage, "my-proj", "1", "state")
	if err := os.MkdirAll(leaf, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stateDir, "workflow.json"),
		[]byte(`{"v":2,"issue":"o/my.proj#1"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	index := filepath.Join(registryRoot, "_index", "@pendingLeases")
	if err := os.MkdirAll(filepath.Dir(index), 0o755); err != nil {
		t.Fatal(err)
	}
	body := `{"version":2,"ticket":1,"idempotencyKey":"author:/route","kind":"author","path":"/route","issue":"o/my-proj#1","requiredResources":[],"status":"suspended","suspension":{"reason":"dependency","since":"2026-12-30T10:01:57Z","dependency":{"dependsOn":"o/my.proj#2","wakeWhen":"delivered"}},"action":"parked","requestedAt":"2026-12-30T10:01:57Z","updatedAt":"2026-12-30T10:01:57Z","attempts":0,"blockers":[]}` + "\n"
	if err := os.WriteFile(index, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	queue, err := OpenLaunchQueue(registryRoot, storage, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	entries := queue.Entries()
	if len(entries) != 1 || entries[0].Issue != "o/my.proj#1" {
		t.Fatalf("recovered entry issue = %+v, want canonical o/my.proj#1", entries)
	}
}
