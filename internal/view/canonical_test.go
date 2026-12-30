// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package view

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/ayode-institute/eland/internal/view/records"
	"github.com/ayode-institute/eland/internal/view/registry"
	"github.com/ayode-institute/eland/internal/view/render"
)

func writeCanonicalFixture(t *testing.T) (string, string) {
	t.Helper()
	storage := t.TempDir()
	registryRoot := filepath.Join(storage, "registry")
	leafDir := filepath.Join(registryRoot, "my-proj", "00", "00", "00", "01", "my-proj-00000001")
	if err := os.MkdirAll(filepath.Join(registryRoot, "_live"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(registryRoot, "_attention"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(leafDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../my-proj/00/00/00/01/my-proj-00000001", filepath.Join(registryRoot, "_attention", "my-proj-00000001")); err != nil {
		t.Fatal(err)
	}
	stateDir := filepath.Join(storage, "my-proj", "1", "state")
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeSnapshot(t, filepath.Join(stateDir, "workflow.json"),
		`{"v":2,"ts":"2026-12-30T05:54:49Z","issue":"o/my.proj#1","run":"run-old","step":"disposition","instance":"disposition-6","state":"disposition","stateKind":"holding","status":"suspended","suspension":{"reason":"decision","since":"2026-12-30T05:54:49Z","finding":"a decision owner must accept the work, cut a new route, or abandon"}}`)
	writeCollection(t, filepath.Join(leafDir, "@issue"),
		`{"version":1,"issue":"o/my-proj#1","title":"fresh route parked","description":"dependency parked","ts":"2026-12-30T10:01:57Z"}`)
	writeCollection(t, filepath.Join(leafDir, "@attempts"),
		`{"version":2,"issue":"o/my-proj#1","ticket":1105,"kind":"author","status":"suspended","suspension":{"reason":"dependency","since":"2026-12-30T10:01:57Z","dependency":{"dependsOn":"o/my.proj#2","wakeWhen":"delivered"}},"requestedAt":"2026-12-30T10:01:57Z","ts":"2026-12-30T10:01:57.729761161Z"}`)
	index := filepath.Join(registryRoot, "_index", "@pendingLeases")
	if err := os.MkdirAll(filepath.Dir(index), 0o755); err != nil {
		t.Fatal(err)
	}
	body := `{"version":2,"ticket":1105,"idempotencyKey":"author:/route","kind":"author","path":"/route","runDir":"/route","issue":"o/my-proj#1","requiredResources":[],"status":"suspended","suspension":{"reason":"dependency","since":"2026-12-30T10:01:57Z","dependency":{"dependsOn":"o/my.proj#2","wakeWhen":"delivered"}},"action":"parked","requestedAt":"2026-12-30T10:01:57Z","updatedAt":"2026-12-30T10:01:57.729761161Z","attempts":0,"blockers":[]}` + "\n" +
		`{"_metadata":{"fileVersion":"0000000000000000000000000000000000000000000000000000000000000000"}}` + "\n"
	if err := os.WriteFile(index, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return registryRoot, storage
}

func TestCanonicalCurrentStateSupersedesStaleDecisionWithDependencyTicket(t *testing.T) {
	registryRoot, storage := writeCanonicalFixture(t)
	root, err := registry.Open(registryRoot)
	if err != nil {
		t.Fatal(err)
	}
	document, _, err := scanLive(root)
	if err != nil {
		t.Fatal(err)
	}
	var instance *render.Instance
	var state liveState
	state = liveState{document: document}
	if len(document.Instances) != 1 {
		t.Fatalf("instances = %+v, want one", document.Instances)
	}
	if state.document.Instances[0].Queue == nil || state.document.Instances[0].Queue.Ticket != 1105 {
		t.Fatalf("queue = %+v, want ticket 1105", state.document.Instances[0].Queue)
	}
	instance = &state.document.Instances[0]
	if instance.WorkflowSource != "attempt" || instance.Workflow == nil ||
		instance.Workflow.Status != records.StatusSuspended ||
		instance.Workflow.Suspension == nil ||
		instance.Workflow.Suspension.Reason != records.ReasonDependency ||
		instance.Workflow.Suspension.Dependency == nil ||
		instance.Workflow.Suspension.Dependency.DependsOn != "o/my.proj#2" {
		t.Fatalf("current workflow = %+v source=%q", instance.Workflow, instance.WorkflowSource)
	}
	if instance.AttemptError != "" || instance.Attempt == nil || instance.Attempt.Ticket != 1105 {
		t.Fatalf("attempt = %+v error=%q", instance.Attempt, instance.AttemptError)
	}
	if instance.PreviousWorkflow == nil || instance.PreviousWorkflow.Suspension == nil ||
		instance.PreviousWorkflow.Suspension.Reason != records.ReasonDecision {
		t.Fatalf("previous workflow = %+v, want superseded decision snapshot", instance.PreviousWorkflow)
	}
	questions := state.questionsOf()
	for _, question := range questions {
		if question.Kind == "decision" && question.Status == "OPEN" {
			t.Fatalf("superseded decision still emitted as OPEN: %+v", question)
		}
	}
	doc := questionsDocument(root.Path(), "now", questions)
	if doc.Decisions != 0 || doc.Open != 0 {
		t.Fatalf("question counts = %+v, want no open decision or question", doc)
	}
	if document.Attention != 0 || document.Waiting != 1 || document.Suspended != 1 {
		t.Fatalf("document counts attention=%d waiting=%d suspended=%d, want dependency waiting", document.Attention, document.Waiting, document.Suspended)
	}
	if state.document.Instances[0].Issue != "o/my.proj#1" {
		t.Fatalf("canonical display issue = %q", state.document.Instances[0].Issue)
	}
	service := NewService(registryRoot, storage)
	show, err := service.Show("o/my.proj#1")
	if err != nil {
		t.Fatal(err)
	}
	if show.Queue == nil || show.Queue.Ticket != 1105 {
		t.Fatalf("show queue = %+v", show.Queue)
	}
	if show.WorkflowSource != "attempt" || show.Workflow == nil ||
		show.Workflow.Suspension == nil || show.Workflow.Suspension.Reason != records.ReasonDependency {
		t.Fatalf("show workflow = %+v source=%q", show.Workflow, show.WorkflowSource)
	}
	if show.PreviousWorkflow == nil || show.PreviousWorkflow.Suspension == nil ||
		show.PreviousWorkflow.Suspension.Reason != records.ReasonDecision {
		t.Fatalf("show previous workflow = %+v", show.PreviousWorkflow)
	}
	if show.AttemptError != "" {
		t.Fatalf("show attempt error = %q", show.AttemptError)
	}
}
