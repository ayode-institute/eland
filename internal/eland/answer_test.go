// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package eland

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeEscalation(t *testing.T, dir, body string) string {
	t.Helper()
	path := filepath.Join(dir, "escalation.json")
	if err := os.WriteFile(path, []byte(body+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func suspendForQuestion(t *testing.T, queue *LaunchQueue, ticket uint64, escalationPath string) {
	t.Helper()
	queue.MarkSuspended(ticket, 0, "selected", StateKindWork, LaunchSuspension{
		Reason: SuspensionQuestion, Since: "2026-12-18T18:00:00Z",
		Question: "Which approach should the route take?", Finding: "the record does not settle it",
		DecisionRef: escalationPath,
	})
}

func readAnswerDecision(t *testing.T, path string) answerDecision {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var decision answerDecision
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&decision); err != nil {
		t.Fatalf("decode decision: %v\n%s", err, raw)
	}
	return decision
}

const testEscalation = `{"version":1,"correlationId":"esc-1","step":"selected-1","at":"2026-12-18T18:00:00Z","question":"Which approach should the route take?","decision":"escalate","reason":"the record does not settle it","owner":"human:operator","response":{"decision":"escalate"}}`

// A human answer is bound to the escalation's correlation and question, written
// atomically, and requeued with the decision file the scheduler passes on.
func TestAnswerQueueEntryWritesTheCorrelatedDecisionAndRequeues(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	queue := openTestQueue(t, storage, now)
	route := writeLaunchRoute(t, filepath.Join(t.TempDir(), "route.json"), "planned", []string{"delivered"}, nil)
	entry := enqueueRouteForIssue(t, queue, route, "owner/project#1", nil)
	escalation := writeEscalation(t, t.TempDir(), testEscalation)
	suspendForQuestion(t, queue, entry.Ticket, escalation)

	resumed, err := queue.AnswerQueueEntry(entry.Ticket, AnswerRequest{
		Decision: "answer", Answer: "Use the narrow path.",
	})
	if err != nil {
		t.Fatal(err)
	}
	if resumed.Status != LaunchStatusQueued || resumed.Suspension != nil || resumed.DecisionFile == "" {
		t.Fatalf("resumed = %+v, want queued with a decision file", resumed)
	}
	if resumed.Action != "resume" {
		t.Fatalf("action = %q, want resume", resumed.Action)
	}
	decision := readAnswerDecision(t, resumed.DecisionFile)
	if decision.V != 1 || decision.CorrelationID != "esc-1" ||
		decision.Issue != "owner/project#1" || decision.Decision != "answer" ||
		decision.Question != "Which approach should the route take?" ||
		decision.Answer != "Use the narrow path." || decision.DecidedAt == "" {
		t.Fatalf("decision = %+v", decision)
	}
	info, err := os.Stat(resumed.DecisionFile)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("decision mode = %o, want 600", info.Mode().Perm())
	}
	if !strings.HasPrefix(resumed.DecisionFile, filepath.Join(storage, "project", "1", "decisions")) {
		t.Fatalf("decision file = %s, want the issue's storage tree", resumed.DecisionFile)
	}
	claimed, ok, err := queue.ClaimNext(now(), map[string]bool{})
	if err != nil || !ok || claimed.Ticket != entry.Ticket || claimed.DecisionFile != resumed.DecisionFile {
		t.Fatalf("claim = %+v ok=%t err=%v, want the decision file carried", claimed, ok, err)
	}
}

// An answer for a different escalation is refused before anything is written.
func TestAnswerQueueEntryRefusesAForeignCorrelation(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	queue := openTestQueue(t, storage, now)
	route := writeLaunchRoute(t, filepath.Join(t.TempDir(), "route.json"), "planned", []string{"delivered"}, nil)
	entry := enqueueRouteForIssue(t, queue, route, "owner/project#1", nil)
	suspendForQuestion(t, queue, entry.Ticket, writeEscalation(t, t.TempDir(), testEscalation))

	_, err := queue.AnswerQueueEntry(entry.Ticket, AnswerRequest{
		Decision: "answer", Answer: "A", CorrelationID: "esc-other",
	})
	if err == nil || !strings.Contains(err.Error(), "does not match") {
		t.Fatalf("answer = %v, want a correlation mismatch", err)
	}
	if got := queue.entries[entry.Ticket]; got.Status != LaunchStatusSuspended || got.DecisionFile != "" {
		t.Fatalf("ticket = %+v, want it still suspended with no decision file", got)
	}
}

// Only a human-decision suspension is answerable. Lease, dependency, failure and
// completion waits resume through their own paths.
func TestAnswerQueueEntryRefusesNonHumanSuspensions(t *testing.T) {
	for _, tc := range []struct {
		name       string
		suspension LaunchSuspension
	}{
		{"lease", LaunchSuspension{Reason: SuspensionLease, Since: "2026-12-18T18:00:00Z", Finding: "lease pending"}},
		{"dependency", LaunchSuspension{Reason: SuspensionDependency, Since: "2026-12-18T18:00:00Z", Dependency: &DependencySuspension{DependsOn: "ticket:9", WakeWhen: WakeWhenTerminal}}},
		{"failure", LaunchSuspension{Reason: SuspensionFailure, Since: "2026-12-18T18:00:00Z", Finding: "process exited"}},
		{"completion", LaunchSuspension{Reason: SuspensionCompletion, Since: "2026-12-18T18:00:00Z", Finding: "terminal agent refused"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			storage := t.TempDir()
			_, now := launchClock(t)
			queue := openTestQueue(t, storage, now)
			route := writeLaunchRoute(t, filepath.Join(t.TempDir(), "route.json"), "planned", []string{"delivered"}, nil)
			entry := enqueueRouteForIssue(t, queue, route, "owner/project#1", nil)
			queue.MarkSuspended(entry.Ticket, 0, "selected", StateKindWork, tc.suspension)
			if _, err := queue.AnswerQueueEntry(entry.Ticket, AnswerRequest{Decision: "answer", Answer: "A"}); err == nil ||
				!strings.Contains(err.Error(), "not a human decision") {
				t.Fatalf("answer = %v, want a refusal", err)
			}
		})
	}
}

// A live process owns the ticket; answer never races a running Hartebeest.
func TestAnswerQueueEntryRefusesALiveProcessAndWrongStatus(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	queue := openTestQueue(t, storage, now)
	route := writeLaunchRoute(t, filepath.Join(t.TempDir(), "route.json"), "planned", []string{"delivered"}, nil)
	entry := enqueueRouteForIssue(t, queue, route, "owner/project#1", nil)
	if _, err := queue.AnswerQueueEntry(entry.Ticket, AnswerRequest{Decision: "answer", Answer: "A"}); err == nil ||
		!strings.Contains(err.Error(), "not suspended") {
		t.Fatalf("queued answer = %v, want a status refusal", err)
	}
	escalation := writeEscalation(t, t.TempDir(), testEscalation)
	queue.MarkSuspended(entry.Ticket, 4242, "selected", StateKindWork, LaunchSuspension{
		Reason: SuspensionQuestion, Since: "2026-12-18T18:00:00Z",
		Question: "Which?", DecisionRef: escalation,
	})
	if _, err := queue.AnswerQueueEntry(entry.Ticket, AnswerRequest{Decision: "answer", Answer: "A"}); err == nil ||
		!strings.Contains(err.Error(), "live Hartebeest process") {
		t.Fatalf("live answer = %v, want a live-process refusal", err)
	}
}

// A disposition needs a non-delivery outcome and an authorised actor.
func TestAnswerQueueEntryDispositionNeedsAuthority(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	queue := openTestQueue(t, storage, now)
	route := writeLaunchRoute(t, filepath.Join(t.TempDir(), "route.json"), "planned", []string{"delivered"}, nil)
	entry := enqueueRouteForIssue(t, queue, route, "owner/project#1", nil)
	suspendForQuestion(t, queue, entry.Ticket, writeEscalation(t, t.TempDir(), testEscalation))

	if _, err := queue.AnswerQueueEntry(entry.Ticket, AnswerRequest{
		Decision: "disposition", Outcome: OutcomeWithdrawn,
	}); err == nil || !strings.Contains(err.Error(), "authorizedBy") {
		t.Fatalf("unauthorised disposition = %v", err)
	}
	if _, err := queue.AnswerQueueEntry(entry.Ticket, AnswerRequest{
		Decision: "disposition", Outcome: OutcomeDelivered,
		AuthorizedBy: "human:operator", Reason: "settled",
	}); err == nil || !strings.Contains(err.Error(), "non-delivery") {
		t.Fatalf("delivered disposition = %v", err)
	}
	if _, err := queue.AnswerQueueEntry(entry.Ticket, AnswerRequest{
		Decision: "answer", Answer: "A", DecidedAt: "yesterday",
	}); err == nil || !strings.Contains(err.Error(), "RFC3339") {
		t.Fatalf("malformed instant = %v, want an RFC3339 refusal", err)
	}
	resumed, err := queue.AnswerQueueEntry(entry.Ticket, AnswerRequest{
		Decision: "disposition", Outcome: OutcomeWithdrawn,
		AuthorizedBy: "human:operator", Reason: "the approach is no longer wanted",
	})
	if err != nil {
		t.Fatal(err)
	}
	decision := readAnswerDecision(t, resumed.DecisionFile)
	if decision.Decision != "disposition" || decision.Outcome != OutcomeWithdrawn ||
		decision.AuthorizedBy != "human:operator" || decision.Reason == "" {
		t.Fatalf("decision = %+v", decision)
	}
}

// The escalation is the authority for the question. A missing, malformed or
// unsupported record is refused rather than answered from the queue row.
func TestAnswerQueueEntryRefusesAnUnusableEscalation(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
		want string
	}{
		{"version", `{"version":2,"correlationId":"esc-1","question":"Q","decision":"escalate"}`, "version"},
		{"correlation", `{"version":1,"question":"Q","decision":"escalate"}`, "correlationId"},
		{"question", `{"version":1,"correlationId":"esc-1","decision":"escalate"}`, "question"},
		{"decision", `{"version":1,"correlationId":"esc-1","question":"Q","decision":"answer"}`, "decision"},
		{"instant", `{"version":1,"correlationId":"esc-1","at":"yesterday","question":"Q","decision":"escalate"}`, "RFC3339"},
		{"unknown field", `{"version":1,"correlationId":"esc-1","question":"Q","decision":"escalate","legacy":true}`, "unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			storage := t.TempDir()
			_, now := launchClock(t)
			queue := openTestQueue(t, storage, now)
			route := writeLaunchRoute(t, filepath.Join(t.TempDir(), "route.json"), "planned", []string{"delivered"}, nil)
			entry := enqueueRouteForIssue(t, queue, route, "owner/project#1", nil)
			suspendForQuestion(t, queue, entry.Ticket, writeEscalation(t, t.TempDir(), tc.body))
			if _, err := queue.AnswerQueueEntry(entry.Ticket, AnswerRequest{Decision: "answer", Answer: "A"}); err == nil ||
				!strings.Contains(err.Error(), tc.want) {
				t.Fatalf("answer = %v, want %q", err, tc.want)
			}
		})
	}
}

// A terminal ticket is settled; it must be re-opened, not answered.
func TestAnswerQueueEntryRefusesATerminalTicket(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	queue := openTestQueue(t, storage, now)
	route := writeLaunchRoute(t, filepath.Join(t.TempDir(), "route.json"), "planned", []string{"delivered"}, nil)
	entry := enqueueRouteForIssue(t, queue, route, "owner/project#1", nil)
	if _, err := queue.Cancel(entry.Ticket, "human:test", "settled before an answer"); err != nil {
		t.Fatal(err)
	}
	if _, err := queue.AnswerQueueEntry(entry.Ticket, AnswerRequest{Decision: "answer", Answer: "A"}); err == nil ||
		!strings.Contains(err.Error(), "already terminal") {
		t.Fatalf("answer = %v, want a terminal refusal", err)
	}
}

// The MCP tool exposes the same transition and returns the requeued ticket.
func TestMCPAnswerQueueEntry(t *testing.T) {
	root, _ := newRoot(t)
	now := time.Date(2026, 12, 18, 18, 0, 0, 0, time.UTC)
	controller := testController(t, root, &now, &fakeSteer{}, &fakeRegistry{}, time.Second)
	queue, err := OpenLaunchQueue(root, t.TempDir(), func() time.Time { return now }, nil)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(testHandlerWithQueue(t, controller, nil, queue))
	defer server.Close()

	rpc, status := rpcCall(t, server.URL, "tools/list", nil, testProtocol, "")
	if status != 200 || rpc.Error != nil {
		t.Fatalf("tools/list: %d %+v", status, rpc.Error)
	}
	var tools struct {
		Tools []mcpTool `json:"tools"`
	}
	if err := json.Unmarshal(rpc.Result, &tools); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, tool := range tools.Tools {
		if tool.Name == "answer_queue_entry" {
			found = true
		}
	}
	if !found {
		t.Fatal("tools/list is missing answer_queue_entry")
	}

	route := writeLaunchRoute(t, filepath.Join(t.TempDir(), "route.json"), "planned", []string{"delivered"}, nil)
	result := toolCall(t, server.URL, "enqueue_route", map[string]any{"route": route, "issue": "owner/project#1"})
	if result.IsError {
		t.Fatalf("enqueue_route = %+v", result)
	}
	var entry LaunchEntry
	if err := json.Unmarshal(result.StructuredContent, &entry); err != nil {
		t.Fatal(err)
	}
	queue.MarkSuspended(entry.Ticket, 0, "selected", StateKindWork, LaunchSuspension{
		Reason: SuspensionQuestion, Since: "2026-12-18T18:00:00Z",
		Question: "Which approach?", DecisionRef: writeEscalation(t, t.TempDir(), testEscalation),
	})
	result = toolCall(t, server.URL, "answer_queue_entry", map[string]any{
		"ticket": entry.Ticket, "decision": "answer", "answer": "Use the narrow path.",
	})
	if result.IsError {
		t.Fatalf("answer_queue_entry = %+v", result)
	}
	var resumed LaunchEntry
	if err := json.Unmarshal(result.StructuredContent, &resumed); err != nil {
		t.Fatal(err)
	}
	if resumed.Status != LaunchStatusQueued || resumed.DecisionFile == "" {
		t.Fatalf("resumed = %+v", resumed)
	}
}
