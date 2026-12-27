// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package eland

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func suspendForDecision(t *testing.T, queue *LaunchQueue, ticket uint64, finding string) {
	t.Helper()
	queue.MarkSuspended(ticket, 0, "disposition", StateKindHolding, LaunchSuspension{
		Reason: SuspensionDecision, Since: "2026-12-22T01:22:22Z", Finding: finding,
	})
}

func TestDecideQueueEntryAcceptWritesAnAuthorizeDecision(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	queue := openTestQueue(t, storage, now)
	route := writeLaunchRoute(t, filepath.Join(t.TempDir(), "route.json"), "planned", []string{"delivered"}, nil)
	entry := enqueueRouteForIssue(t, queue, route, "owner/project#1", nil)
	suspendForDecision(t, queue, entry.Ticket, "route-cycle budget exhausted")
	resumed, err := queue.DecideQueueEntry(entry.Ticket, DecideRequest{
		Action: "accept", AuthorizedBy: "human:operator", Reason: "proceed with the approved plan",
	})
	if err != nil {
		t.Fatal(err)
	}
	if resumed.Status != LaunchStatusQueued || resumed.DecisionFile == "" {
		t.Fatalf("resumed = %+v, want queued with a decision file", resumed)
	}
	decision := readAnswerDecision(t, resumed.DecisionFile)
	if decision.Decision != "authorize" || len(decision.Checks) != 1 || decision.Checks[0] != "route-cycle-budget" ||
		decision.AuthorizedBy != "human:operator" || decision.Reason != "proceed with the approved plan" || decision.DecidedAt == "" {
		t.Fatalf("decision = %+v", decision)
	}
	claimed, ok, err := queue.ClaimNext(now(), map[string]bool{})
	if err != nil || !ok || claimed.Ticket != entry.Ticket || claimed.DecisionFile != resumed.DecisionFile {
		t.Fatalf("claim = %+v ok=%t err=%v", claimed, ok, err)
	}
}

func TestDecideQueueEntryAbandonWritesADispositionDecision(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	queue := openTestQueue(t, storage, now)
	route := writeLaunchRoute(t, filepath.Join(t.TempDir(), "route.json"), "planned", []string{"delivered"}, nil)
	entry := enqueueRouteForIssue(t, queue, route, "owner/project#1", nil)
	suspendForDecision(t, queue, entry.Ticket, "route-cycle budget exhausted")
	resumed, err := queue.DecideQueueEntry(entry.Ticket, DecideRequest{
		Action: "abandon", Outcome: OutcomeWithdrawn,
		AuthorizedBy: "human:operator", Reason: "scope no longer wanted",
	})
	if err != nil {
		t.Fatal(err)
	}
	decision := readAnswerDecision(t, resumed.DecisionFile)
	if decision.Decision != "disposition" || decision.Outcome != OutcomeWithdrawn ||
		decision.AuthorizedBy != "human:operator" || decision.Reason != "scope no longer wanted" {
		t.Fatalf("decision = %+v", decision)
	}
	otherRoute := writeLaunchRoute(t, filepath.Join(t.TempDir(), "route2.json"), "planned", []string{"delivered"}, nil)
	other := enqueueRouteForIssue(t, queue, otherRoute, "owner/project#2", nil)
	suspendForDecision(t, queue, other.Ticket, "route-cycle budget exhausted")
	if _, err := queue.DecideQueueEntry(other.Ticket, DecideRequest{
		Action: "abandon", Outcome: OutcomeDelivered,
		AuthorizedBy: "human:operator", Reason: "not allowed",
	}); err == nil || !strings.Contains(err.Error(), "non-delivery") {
		t.Fatalf("delivered abandon = %v, want refusal", err)
	}
}

func TestDecideQueueEntryCutEnqueuesRouteAuthoringAndSupersedes(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	queue := openTestQueue(t, storage, now)
	routeDir := t.TempDir()
	route := writeLaunchRoute(t, filepath.Join(routeDir, "route.json"), "planned", []string{"delivered"}, nil)
	entry := enqueueRouteForIssue(t, queue, route, "owner/project#1", nil)
	suspendForDecision(t, queue, entry.Ticket, "route-cycle budget exhausted")
	worktree := t.TempDir()
	configPath := filepath.Join(worktree, "agents.json")
	machinePath := filepath.Join(worktree, "machine.json")
	if err := os.WriteFile(configPath, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(machinePath, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	planning := map[string]any{
		"configPath": configPath, "machinePath": machinePath, "cwd": worktree,
		"stateRoot": t.TempDir(), "issueRef": "owner/project#1",
	}
	raw, _ := json.Marshal(planning)
	if err := os.WriteFile(filepath.Join(routeDir, "planning.json"), append(raw, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	created, err := queue.DecideQueueEntry(entry.Ticket, DecideRequest{
		Action: "cut", AuthorizedBy: "human:operator", Reason: "resolve the lease phase conflict",
		Instructions: "Move configurator promotion into agent-delivery and finish BUILD-2.",
	})
	if err != nil {
		t.Fatal(err)
	}
	if created.Ticket == entry.Ticket || created.Kind != LaunchKindAuthor || created.Status != LaunchStatusQueued || created.Issue != "owner/project#1" {
		t.Fatalf("created = %+v", created)
	}
	if created.Author == nil || created.Author.PromptFile == "" {
		t.Fatalf("author = %+v", created.Author)
	}
	prompt, err := os.ReadFile(created.Author.PromptFile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(prompt), "Move configurator promotion into agent-delivery") ||
		!strings.Contains(string(prompt), "resolve the lease phase conflict") {
		t.Fatalf("prompt = %s", prompt)
	}
	old, ok := queue.Lookup(fmt.Sprintf("ticket:%d", entry.Ticket))
	if !ok || old.Status != LaunchStatusTerminal || old.Terminal == nil || old.Terminal.Outcome != OutcomeSuperseded {
		t.Fatalf("old ticket = %+v ok=%t, want superseded", old, ok)
	}
}

func TestDecideQueueEntryRefusesEscalationsAndWrongActions(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	queue := openTestQueue(t, storage, now)
	route := writeLaunchRoute(t, filepath.Join(t.TempDir(), "route.json"), "planned", []string{"delivered"}, nil)
	entry := enqueueRouteForIssue(t, queue, route, "owner/project#1", nil)
	escalation := writeEscalation(t, t.TempDir(), testEscalation)
	suspendForQuestion(t, queue, entry.Ticket, escalation)
	if _, err := queue.DecideQueueEntry(entry.Ticket, DecideRequest{
		Action: "accept", AuthorizedBy: "human:operator", Reason: "x",
	}); err == nil || !strings.Contains(err.Error(), "answer_queue_entry") {
		t.Fatalf("escalation decision = %v, want answer_queue_entry refusal", err)
	}
	suspendForDecision(t, queue, entry.Ticket, "budget")
	if _, err := queue.DecideQueueEntry(entry.Ticket, DecideRequest{
		Action: "retry", AuthorizedBy: "human:operator", Reason: "x",
	}); err == nil || !strings.Contains(err.Error(), "must be accept, cut or abandon") {
		t.Fatalf("unknown action = %v", err)
	}
	if _, err := queue.DecideQueueEntry(entry.Ticket, DecideRequest{
		Action: "accept", AuthorizedBy: "agent:nobody", Reason: "x",
	}); err == nil || !strings.Contains(err.Error(), "authorizedBy") {
		t.Fatalf("unauthorised accept = %v", err)
	}
}

func TestMCPDecideQueueEntry(t *testing.T) {
	root, _ := newRoot(t)
	now := time.Date(2026, 12, 22, 2, 0, 0, 0, time.UTC)
	controller := testController(t, root, &now, &fakeSteer{}, &fakeRegistry{}, time.Second)
	storage := t.TempDir()
	queue := openTestQueue(t, storage, func() time.Time { return now })
	server := httptest.NewServer(testHandlerWithQueue(t, controller, nil, queue))
	defer server.Close()
	route := writeLaunchRoute(t, filepath.Join(t.TempDir(), "route.json"), "planned", []string{"delivered"}, nil)
	result := toolCall(t, server.URL, "enqueue_route", map[string]any{"route": route, "issue": "owner/project#1"})
	if result.IsError {
		t.Fatalf("enqueue_route = %+v", result)
	}
	var entry LaunchEntry
	if err := json.Unmarshal(result.StructuredContent, &entry); err != nil {
		t.Fatal(err)
	}
	suspendForDecision(t, queue, entry.Ticket, "route-cycle budget exhausted")
	result = toolCall(t, server.URL, "decide_queue_entry", map[string]any{
		"ticket": entry.Ticket, "action": "accept",
		"authorized_by": "human:operator", "reason": "approved plan may proceed",
	})
	if result.IsError {
		t.Fatalf("decide_queue_entry = %+v", result)
	}
	var resumed LaunchEntry
	if err := json.Unmarshal(result.StructuredContent, &resumed); err != nil {
		t.Fatal(err)
	}
	if resumed.Status != LaunchStatusQueued || resumed.DecisionFile == "" {
		t.Fatalf("resumed = %+v", resumed)
	}
}
