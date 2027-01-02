// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package eland

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestReconcileDependencyProducersFlagsAndClearsMissingProducer(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	queue := openTestQueue(t, storage, now)
	routePath := writeLaunchRoute(t, filepath.Join(t.TempDir(), "waiting.json"), "planned", []string{"delivered"}, nil)
	entry := enqueueRouteForIssue(t, queue, routePath, "owner/project#2", nil)
	attached, err := queue.AttachDependency(entry.Ticket, "owner/project#9", "")
	if err != nil {
		t.Fatal(err)
	}
	if attached.Suspension == nil || attached.Suspension.Dependency == nil || attached.Suspension.Dependency.MissingProducer {
		t.Fatalf("attached ticket already missing producer before reconciliation: %+v", attached)
	}

	changed := queue.ReconcileDependencyProducers()
	if len(changed) != 1 || changed[0] != entry.Ticket {
		t.Fatalf("changed = %v, want ticket %d", changed, entry.Ticket)
	}
	got := queue.entries[entry.Ticket]
	if got.Status != LaunchStatusSuspended || got.Suspension == nil || got.Suspension.Reason != SuspensionDependency ||
		got.Suspension.Dependency == nil || !got.Suspension.Dependency.MissingProducer ||
		!strings.Contains(got.Suspension.Dependency.MissingProducerReason, "no queue ticket or recorded workflow snapshot") {
		t.Fatalf("reconciled entry = %+v", got)
	}
	body, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), `"missingProducer":true`) || !strings.Contains(string(body), `"missingProducerReason"`) {
		t.Fatalf("queue JSON lacks missing producer fields: %s", body)
	}
	if rendered := renderLaunchEntry(got); !strings.Contains(rendered, "missing producer:") {
		t.Fatalf("rendered = %q", rendered)
	}
	before, err := os.ReadFile(queue.Path())
	if err != nil {
		t.Fatal(err)
	}
	if again := queue.ReconcileDependencyProducers(); len(again) != 0 {
		t.Fatalf("second reconcile changed %v, want none", again)
	}
	after, err := os.ReadFile(queue.Path())
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatal("an unchanged reconcile appended a row")
	}

	// The missing-producer marking survives a daemon restart.
	recovered, err := OpenLaunchQueue(storage, storage, now, nil)
	if err != nil {
		t.Fatal(err)
	}
	persisted, ok := recovered.entryByTicket(entry.Ticket)
	if !ok || persisted.Suspension == nil || persisted.Suspension.Dependency == nil ||
		!persisted.Suspension.Dependency.MissingProducer {
		t.Fatalf("recovered entry = %+v", persisted)
	}

	// A real producer queue ticket clears the flag and leaves the wait intact.
	cwd, prompt, config, machine, stateRoot := authorFixture(t)
	authorEntry(t, queue, cwd, prompt, config, machine, stateRoot, "owner/project#9")
	changed = queue.ReconcileDependencyProducers()
	if len(changed) != 1 || changed[0] != entry.Ticket {
		t.Fatalf("clear changed = %v, want ticket %d", changed, entry.Ticket)
	}
	cleared := queue.entries[entry.Ticket]
	if cleared.Status != LaunchStatusSuspended || cleared.Suspension == nil || cleared.Suspension.Dependency == nil ||
		cleared.Suspension.Dependency.MissingProducer || cleared.Suspension.Dependency.MissingProducerReason != "" {
		t.Fatalf("cleared entry = %+v", cleared)
	}
	if rendered := renderLaunchEntry(cleared); strings.Contains(rendered, "missing producer:") {
		t.Fatalf("rendered still reports missing producer: %q", rendered)
	}
}

func TestReconcileDependencyProducersAutoEnqueuesFromPersistedTemplate(t *testing.T) {
	storage := t.TempDir()
	clock, now := launchClock(t)
	queue := openTestQueue(t, storage, now)
	cwd, prompt, config, machine, stateRoot := authorFixture(t)
	routePath := writeLaunchRoute(t, filepath.Join(t.TempDir(), "waiting.json"), "planned", []string{"delivered"}, nil)
	entry := enqueueRouteForIssue(t, queue, routePath, "owner/project#2", nil)
	attached, err := queue.AttachDependencyWithProducer(entry.Ticket, "owner/project#9", "", &AuthorRequest{
		Title: "producer title", Description: "producer description",
		PromptFile: prompt, Cwd: cwd, Config: config, Machine: machine, StateRoot: stateRoot,
	})
	if err != nil {
		t.Fatal(err)
	}
	if attached.DependencyProducer == nil || attached.DependencyProducer.Cwd != cwd ||
		attached.DependencyProducer.Machine != machine {
		t.Fatalf("attached template = %+v", attached.DependencyProducer)
	}
	encoded, err := json.Marshal(attached)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(encoded), `"dependencyProducer"`) {
		t.Fatalf("persisted row lacks dependencyProducer: %s", encoded)
	}

	// Recover from disk so the test proves reconciliation uses the persisted
	// template after a restart, not an in-memory request.
	recovered, err := OpenLaunchQueue(storage, storage, now, nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = recovered.ReconcileDependencyProducers()
	var producer *LaunchEntry
	entries := recovered.Entries()
	if len(entries) != 2 {
		t.Fatalf("entries = %+v, want waiting plus one producer", entries)
	}
	for _, candidate := range entries {
		if candidate.Issue == "owner/project#9" {
			copy := candidate
			producer = &copy
		}
	}
	if producer == nil || producer.Kind != LaunchKindAuthor || producer.Status != LaunchStatusQueued ||
		producer.Author == nil || producer.Author.Title != "producer title" ||
		producer.Author.Description != "producer description" || producer.Author.Cwd != cwd {
		t.Fatalf("producer ticket = %+v, entries=%+v", producer, entries)
	}
	waiting := recovered.entries[entry.Ticket]
	if waiting.Status != LaunchStatusSuspended || waiting.Suspension == nil || waiting.Suspension.Dependency == nil ||
		waiting.Suspension.Dependency.MissingProducer || waiting.Suspension.Dependency.MissingProducerReason != "" {
		t.Fatalf("waiting ticket after auto-enqueue = %+v", waiting)
	}
	if again := recovered.ReconcileDependencyProducers(); len(again) != 0 {
		t.Fatalf("second reconcile changed %v, want none", again)
	}
	if len(recovered.Entries()) != 2 {
		t.Fatalf("reconciliation duplicated the producer: %+v", recovered.Entries())
	}
	claimed, ok, err := recovered.ClaimNext(*clock, map[string]bool{})
	if err != nil || !ok || claimed.Ticket != producer.Ticket {
		t.Fatalf("claim = %+v ok=%v err=%v, want producer ticket %d", claimed, ok, err, producer.Ticket)
	}
}

func TestSchedulerReconcileMarksMissingDependencyProducer(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	queue := openTestQueue(t, storage, now)
	routePath := writeLaunchRoute(t, filepath.Join(t.TempDir(), "waiting.json"), "planned", []string{"delivered"}, nil)
	entry := enqueueRouteForIssue(t, queue, routePath, "owner/project#2", nil)
	if _, err := queue.AttachDependency(entry.Ticket, "owner/project#9", ""); err != nil {
		t.Fatal(err)
	}
	scheduler := testScheduler(t, queue, &fakeLaunchLeases{}, &fakeLaunchStarter{}, now, 3, time.Second, time.Second)
	if err := scheduler.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	got := queue.entries[entry.Ticket]
	if got.Suspension == nil || got.Suspension.Dependency == nil || !got.Suspension.Dependency.MissingProducer {
		t.Fatalf("scheduler did not reconcile missing producer: %+v", got)
	}
}

func TestMCPDependQueueEntryReconcilesDependencyProducer(t *testing.T) {
	root, _ := newRoot(t)
	now := time.Date(2026, 12, 18, 18, 0, 0, 0, time.UTC)
	controller := testController(t, root, &now, &fakeSteer{}, &fakeRegistry{}, time.Second)
	queue, err := OpenLaunchQueue(root, t.TempDir(), func() time.Time { return now }, nil)
	if err != nil {
		t.Fatal(err)
	}
	routePath := writeLaunchRoute(t, filepath.Join(t.TempDir(), "waiting.json"), "planned", []string{"delivered"}, nil)
	entry := enqueueRouteForIssue(t, queue, routePath, "owner/project#2", nil)
	cwd, prompt, config, machine, stateRoot := authorFixture(t)
	server := httptest.NewServer(testHandlerWithQueue(t, controller, nil, queue))
	defer server.Close()

	result := toolCall(t, server.URL, "depend_queue_entry", map[string]any{
		"ticket": entry.Ticket, "dependsOn": "owner/project#9",
		"dependency_producer": map[string]any{
			"title": "mcp producer", "prompt_file": prompt, "cwd": cwd,
			"config": config, "machine": machine, "state_root": stateRoot,
		},
	})
	if result.IsError {
		t.Fatalf("depend_queue_entry = %+v", result)
	}
	var attached LaunchEntry
	if err := json.Unmarshal(result.StructuredContent, &attached); err != nil {
		t.Fatal(err)
	}
	if attached.Status != LaunchStatusSuspended || attached.Suspension == nil || attached.Suspension.Dependency == nil ||
		attached.Suspension.Dependency.MissingProducer || attached.DependencyProducer == nil {
		t.Fatalf("attached = %+v", attached)
	}
	var producer *LaunchEntry
	for _, candidate := range queue.Entries() {
		if candidate.Issue == "owner/project#9" {
			copy := candidate
			producer = &copy
		}
	}
	if producer == nil || producer.Status != LaunchStatusQueued || producer.Author == nil ||
		producer.Author.Title != "mcp producer" {
		t.Fatalf("producer = %+v entries=%+v", producer, queue.Entries())
	}
}

func TestAttachDependencyWithProducerUpdatesExistingWait(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	queue := openTestQueue(t, storage, now)
	cwd, prompt, config, machine, stateRoot := authorFixture(t)
	routePath := writeLaunchRoute(t, filepath.Join(t.TempDir(), "waiting.json"), "planned", []string{"delivered"}, nil)
	entry := enqueueRouteForIssue(t, queue, routePath, "owner/project#2", nil)
	if _, err := queue.AttachDependency(entry.Ticket, "owner/project#9", ""); err != nil {
		t.Fatal(err)
	}
	if changed := queue.ReconcileDependencyProducers(); len(changed) != 1 {
		t.Fatalf("changed = %v, want missing-producer marker", changed)
	}
	if _, err := queue.AttachDependencyWithProducer(entry.Ticket, "owner/project#9", "", &AuthorRequest{
		PromptFile: prompt, Cwd: cwd, Config: config, Machine: machine, StateRoot: stateRoot,
	}); err != nil {
		t.Fatal(err)
	}
	updated := queue.entries[entry.Ticket]
	if updated.DependencyProducer == nil || updated.DependencyProducer.PromptFile != prompt {
		t.Fatalf("existing dependency wait did not persist the producer template: %+v", updated)
	}
	queue.ReconcileDependencyProducers()
	var producer *LaunchEntry
	for _, candidate := range queue.Entries() {
		if candidate.Issue == "owner/project#9" {
			copy := candidate
			producer = &copy
		}
	}
	if producer == nil || producer.Status != LaunchStatusQueued {
		t.Fatalf("producer = %+v, entries=%+v", producer, queue.Entries())
	}
	waiting := queue.entries[entry.Ticket]
	if waiting.Suspension == nil || waiting.Suspension.Dependency == nil ||
		waiting.Suspension.Dependency.MissingProducer {
		t.Fatalf("waiting ticket still reports missing producer: %+v", waiting)
	}
}
