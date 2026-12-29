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
	"testing"
	"time"

	"github.com/ayode-institute/eland/internal/notify"
)

func notificationEvents(t *testing.T, dir string) []notify.Event {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		t.Fatal(err)
	}
	events := make([]notify.Event, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".json" {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		var event notify.Event
		if err := json.Unmarshal(raw, &event); err != nil {
			t.Fatalf("decode %s: %v", entry.Name(), err)
		}
		events = append(events, event)
	}
	return events
}

func TestQueueEmitsTransientEventsOnMeaningfulTransitions(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	runDir := writeLaunchRun(t, filepath.Join(t.TempDir(), "run"), "planned", []string{"delivered"}, nil)
	queue := openTestQueue(t, storage, now)
	notifyDir := filepath.Join(t.TempDir(), "daemon-notification")
	if err := queue.SetNotificationDir(notifyDir); err != nil {
		t.Fatal(err)
	}
	entry, _, err := queue.Enqueue(LaunchRequest{Kind: LaunchKindRun, Path: runDir, Issue: "owner/project#31"})
	if err != nil {
		t.Fatal(err)
	}
	if events := notificationEvents(t, notifyDir); len(events) != 0 {
		t.Fatalf("enqueue emitted %d event(s), want none", len(events))
	}
	question := LaunchSuspension{Reason: SuspensionQuestion, Since: "2026-12-18T18:00:00Z", Question: "Continue?", Finding: "needs answer"}
	queue.MarkSuspended(entry.Ticket, 0, "planned", StateKindWork, question)
	events := notificationEvents(t, notifyDir)
	if len(events) != 1 || events[0].Type != notify.EventHumanAttention || !events[0].RequiresAction ||
		events[0].Reason != SuspensionQuestion || events[0].Issue != "owner/project#31" || events[0].Ticket != entry.Ticket {
		t.Fatalf("question events = %+v", events)
	}
	if events[0].Details["suspension"] == nil {
		t.Fatalf("question event has no suspension details: %+v", events[0])
	}
	// Repeating the same question does not produce another packet.
	queue.MarkSuspended(entry.Ticket, 0, "planned", StateKindWork, question)
	if events = notificationEvents(t, notifyDir); len(events) != 1 {
		t.Fatalf("repeated question emitted %d events, want 1", len(events))
	}
	// Entering a lease wait writes one blocked event; position-only lease
	// refreshes do not write again.
	queue.MarkLeasePending(entry.Ticket, 0, "planned", StateKindWork, []string{"stack:development/example/blue"}, "holder", "2026-12-18T19:00:00Z", 0, "waiting", LeaseQueueWait{TicketID: "tkt_1", Position: 1, WaitersAhead: 0})
	events = notificationEvents(t, notifyDir)
	if len(events) != 2 || !hasEvent(events, notify.EventBlocked, SuspensionLease, false) {
		t.Fatalf("lease events = %+v", events)
	}
	queue.MarkLeasePending(entry.Ticket, 0, "planned", StateKindWork, []string{"stack:development/example/blue"}, "holder", "2026-12-18T19:05:00Z", 1, "waiting", LeaseQueueWait{TicketID: "tkt_1", Position: 2, WaitersAhead: 1})
	if events = notificationEvents(t, notifyDir); len(events) != 2 {
		t.Fatalf("lease position refresh emitted an extra event: %+v", events)
	}
	// A failure suspension requires agent attention.
	queue.MarkSuspended(entry.Ticket, 0, "planned", StateKindWork, LaunchSuspension{Reason: SuspensionFailure, Since: "2026-12-18T18:10:00Z", Finding: "build failed"})
	events = notificationEvents(t, notifyDir)
	if len(events) != 3 || !hasEvent(events, notify.EventAgentAttention, SuspensionFailure, true) {
		t.Fatalf("failure events = %+v", events)
	}
	// A dependency suspension is blocked.
	queue.MarkWaitingForDependency(entry.Ticket, 0, "planned", StateKindWork, "ticket:9", WakeWhenTerminal, "waiting")
	events = notificationEvents(t, notifyDir)
	if len(events) != 4 || !hasEvent(events, notify.EventBlocked, SuspensionDependency, false) {
		t.Fatalf("dependency events = %+v", events)
	}
	if queue.entries[entry.Ticket].Suspension == nil || queue.entries[entry.Ticket].Suspension.Reason != SuspensionDependency {
		t.Fatal("dependency suspension missing")
	}
}

func hasEvent(events []notify.Event, eventType, reason string, requiresAction bool) bool {
	for _, event := range events {
		if event.Type == eventType && event.Reason == reason && event.RequiresAction == requiresAction {
			return true
		}
	}
	return false
}

func TestQueueNotificationResumeAndCompletion(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	runDir := writeLaunchRun(t, filepath.Join(t.TempDir(), "run"), "planned", []string{"delivered"}, nil)
	queue := openTestQueue(t, storage, now)
	notifyDir := filepath.Join(t.TempDir(), "daemon-notification")
	if err := queue.SetNotificationDir(notifyDir); err != nil {
		t.Fatal(err)
	}
	entry, _, err := queue.Enqueue(LaunchRequest{Kind: LaunchKindRun, Path: runDir, Issue: "owner/project#32"})
	if err != nil {
		t.Fatal(err)
	}
	queue.MarkLeasePending(entry.Ticket, 0, "planned", StateKindWork, []string{"resource"}, "holder", "2026-12-18T19:00:00Z", 0, "waiting")
	if moved := queue.ResumeLeaseWaits(map[string]bool{}); len(moved) != 1 || moved[0] != entry.Ticket {
		t.Fatalf("ResumeLeaseWaits = %v", moved)
	}
	queue.MarkTerminal(entry.Ticket, "closed", StateKindTerminal, LaunchTerminal{Outcome: OutcomeDelivered, Delivered: true, DecidedAt: "2026-12-18T18:30:00Z"}, now())

	events := notificationEvents(t, notifyDir)
	if len(events) != 3 {
		t.Fatalf("events = %+v, want blocked/resumed/completed", events)
	}
	types := map[string]notify.Event{}
	for _, event := range events {
		types[event.Type] = event
	}
	for _, want := range []string{notify.EventBlocked, notify.EventResumed, notify.EventCompleted} {
		if _, ok := types[want]; !ok {
			t.Fatalf("missing event type %q in %+v", want, events)
		}
	}
	completed := types[notify.EventCompleted]
	if completed.Summary != "issue completed: delivered" || completed.Details["terminal"] == nil {
		t.Fatalf("completion event = %+v", completed)
	}
	if len(completed.Refs) == 0 {
		t.Fatalf("completion event missing refs: %+v", completed)
	}
}

func TestSetNotificationDirRefusesRelativePath(t *testing.T) {
	queue := openTestQueue(t, t.TempDir(), time.Now)
	if err := queue.SetNotificationDir("relative/notify"); err == nil {
		t.Fatal("relative notification directory was accepted")
	}
	if err := queue.SetNotificationDir(""); err != nil {
		t.Fatalf("blank directory did not disable notifications: %v", err)
	}
}

func TestQueueEnqueueDependencyEmitsBlockedEvent(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	runDir := writeLaunchRun(t, filepath.Join(t.TempDir(), "run"), "planned", []string{"delivered"}, nil)
	queue := openTestQueue(t, storage, now)
	notifyDir := filepath.Join(t.TempDir(), "daemon-notification")
	if err := queue.SetNotificationDir(notifyDir); err != nil {
		t.Fatal(err)
	}
	entry, _, err := queue.Enqueue(LaunchRequest{Kind: LaunchKindRun, Path: runDir, Issue: "owner/project#33", DependsOn: "ticket:9", WakeWhen: WakeWhenTerminal})
	if err != nil {
		t.Fatal(err)
	}
	events := notificationEvents(t, notifyDir)
	if len(events) != 1 || events[0].Type != notify.EventBlocked || events[0].Reason != SuspensionDependency || events[0].Ticket != entry.Ticket {
		t.Fatalf("dependency enqueue events = %+v", events)
	}
}

func writeDispatcherRoleFixture(t *testing.T, xdg string) (string, string) {
	t.Helper()
	directory := filepath.Join(xdg, "eland", "agent-dispatcher")
	if err := os.MkdirAll(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	config := `{"version":1,"role":"agent-dispatcher","specialAgent":"dispatcher","instructions":"instructions.md"}`
	if err := os.WriteFile(filepath.Join(directory, "config.json"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	instructionsPath := filepath.Join(directory, "instructions.md")
	if err := os.WriteFile(instructionsPath, []byte("# Dispatcher instructions\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return directory, instructionsPath
}

func TestMCPDesignateOpenCodeSessionWritesConfig(t *testing.T) {
	xdg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdg)
	_, instructionsPath := writeDispatcherRoleFixture(t, xdg)
	root, _ := newRoot(t)
	now := time.Date(2026, 12, 29, 16, 0, 0, 0, time.UTC)
	controller := testController(t, root, &now, &fakeSteer{}, &fakeRegistry{}, time.Second)
	queue := openTestQueue(t, t.TempDir(), time.Now)
	notifyDir := filepath.Join(t.TempDir(), "daemon-notification")
	if err := queue.SetNotificationDir(notifyDir); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(testHandlerWithQueue(t, controller, nil, queue))
	defer server.Close()
	passwordFile := filepath.Join(t.TempDir(), "service.json")
	result := toolCall(t, server.URL, "designate_opencode_session", map[string]any{
		"session_id": "ses_fixture", "server_url": "http://127.0.0.1:49374",
		"password_file": passwordFile, "updated_by": "human:operator",
	})
	if result.IsError {
		t.Fatalf("designation failed: %s", string(result.StructuredContent))
	}
	var response struct {
		ConfigPath       string `json:"configPath"`
		SessionID        string `json:"sessionId"`
		Role             string `json:"role"`
		SpecialAgent     string `json:"specialAgent"`
		InstructionsPath string `json:"instructionsPath"`
		Bootstrap        bool   `json:"bootstrap"`
		BootstrapEventID string `json:"bootstrapEventId"`
	}
	if err := json.Unmarshal(result.StructuredContent, &response); err != nil {
		t.Fatal(err)
	}
	if !response.Bootstrap || response.BootstrapEventID == "" || response.Role != "agent-dispatcher" ||
		response.SpecialAgent != notify.DispatcherSpecialAgent || response.InstructionsPath != instructionsPath {
		t.Fatalf("designation response = %+v", response)
	}
	path := filepath.Join(xdg, "eland", "opencode", "config.json")
	config, err := notify.LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if !config.Enabled || config.SessionID != "ses_fixture" || config.ServerURL != "http://127.0.0.1:49374" ||
		config.PasswordFile != passwordFile || config.UpdatedBy != "human:operator" || config.UpdatedAt == "" {
		t.Fatalf("config = %+v", config)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("config mode = %o, want 600", info.Mode().Perm())
	}
	events := notificationEvents(t, notifyDir)
	if len(events) != 1 || events[0].Type != notify.EventSessionDesignated || !events[0].RequiresAction ||
		events[0].Details["role"] != "agent-dispatcher" || events[0].Details["specialAgent"] != notify.DispatcherSpecialAgent ||
		events[0].Details["instructionsPath"] != instructionsPath || events[0].Refs["instructions"] != instructionsPath ||
		events[0].Details["sessionId"] != "ses_fixture" {
		t.Fatalf("bootstrap events = %+v", events)
	}
	designated, err := time.Parse(time.RFC3339Nano, config.UpdatedAt)
	if err != nil {
		t.Fatal(err)
	}
	occurred, err := time.Parse(time.RFC3339Nano, events[0].OccurredAt)
	if err != nil || occurred.Before(designated) {
		t.Fatalf("bootstrap time = %s, designation = %s, err = %v", events[0].OccurredAt, config.UpdatedAt, err)
	}

	// Re-designating the same session is idempotent: same timestamp, no new
	// bootstrap, and pending packets are preserved.
	same := toolCall(t, server.URL, "designate_opencode_session", map[string]any{
		"session_id": "ses_fixture", "server_url": "http://127.0.0.1:49374",
		"password_file": passwordFile, "updated_by": "human:operator",
	})
	if same.IsError {
		t.Fatalf("same-session designation failed: %s", string(same.StructuredContent))
	}
	if err := json.Unmarshal(same.StructuredContent, &response); err != nil {
		t.Fatal(err)
	}
	if response.Bootstrap || response.BootstrapEventID != "" {
		t.Fatalf("same-session designation bootstrapped again: %+v", response)
	}
	reloaded, err := notify.LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.UpdatedAt != config.UpdatedAt {
		t.Fatalf("same-session designation changed updatedAt from %s to %s", config.UpdatedAt, reloaded.UpdatedAt)
	}
	if events = notificationEvents(t, notifyDir); len(events) != 1 || events[0].Type != notify.EventSessionDesignated {
		t.Fatalf("same-session designation changed events: %+v", events)
	}

	// Changing the session clears pending packets for the old session and
	// bootstraps the new session.
	if _, err := notify.NewWriter(notifyDir).Write(notify.Event{
		Version: notify.EventVersion, EventID: "evt_old_pending",
		OccurredAt: time.Now().UTC().Format(time.RFC3339Nano), Type: notify.EventBlocked, Ticket: 77,
	}); err != nil {
		t.Fatal(err)
	}
	changed := toolCall(t, server.URL, "designate_opencode_session", map[string]any{
		"session_id": "ses_fixture_two", "server_url": "http://127.0.0.1:49374",
		"password_file": passwordFile, "updated_by": "human:operator",
	})
	if changed.IsError {
		t.Fatalf("changed-session designation failed: %s", string(changed.StructuredContent))
	}
	if err := json.Unmarshal(changed.StructuredContent, &response); err != nil {
		t.Fatal(err)
	}
	if !response.Bootstrap || response.SessionID != "ses_fixture_two" {
		t.Fatalf("changed-session response = %+v", response)
	}
	events = notificationEvents(t, notifyDir)
	if len(events) != 1 || events[0].Type != notify.EventSessionDesignated || events[0].Details["sessionId"] != "ses_fixture_two" {
		t.Fatalf("changed-session events = %+v", events)
	}
	if _, err := os.Stat(filepath.Join(notifyDir, "evt_old_pending.json")); !os.IsNotExist(err) {
		t.Fatalf("old-session pending packet survived: %v", err)
	}

	// An explicit force_bootstrap emits another bootstrap for the same session
	// without clearing unrelated pending packets.
	if _, err := notify.NewWriter(notifyDir).Write(notify.Event{
		Version: notify.EventVersion, EventID: "evt_keep_pending",
		OccurredAt: time.Now().UTC().Format(time.RFC3339Nano), Type: notify.EventBlocked, Ticket: 78,
	}); err != nil {
		t.Fatal(err)
	}
	forced := toolCall(t, server.URL, "designate_opencode_session", map[string]any{
		"session_id": "ses_fixture_two", "server_url": "http://127.0.0.1:49374",
		"password_file": passwordFile, "updated_by": "human:operator", "force_bootstrap": true,
	})
	if forced.IsError {
		t.Fatalf("forced designation failed: %s", string(forced.StructuredContent))
	}
	if err := json.Unmarshal(forced.StructuredContent, &response); err != nil {
		t.Fatal(err)
	}
	if !response.Bootstrap || response.BootstrapEventID == "" {
		t.Fatalf("forced designation response = %+v", response)
	}
	events = notificationEvents(t, notifyDir)
	bootstraps := 0
	for _, event := range events {
		if event.Type == notify.EventSessionDesignated {
			bootstraps++
		}
	}
	if len(events) != 3 || bootstraps != 2 {
		t.Fatalf("forced designation events = %+v", events)
	}
	if _, err := os.Stat(filepath.Join(notifyDir, "evt_keep_pending.json")); err != nil {
		t.Fatalf("forced same-session designation cleared pending packet: %v", err)
	}

	refused := toolCall(t, server.URL, "designate_opencode_session", map[string]any{
		"session_id": "ses_fixture", "server_url": "http://example.com:49374", "password_file": passwordFile,
	})
	if !refused.IsError {
		t.Fatal("non-loopback OpenCode server was accepted")
	}
}

func TestMCPDesignateOpenCodeSessionRequiresDispatcherRole(t *testing.T) {
	xdg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdg)
	root, _ := newRoot(t)
	now := time.Date(2026, 12, 29, 16, 0, 0, 0, time.UTC)
	controller := testController(t, root, &now, &fakeSteer{}, &fakeRegistry{}, time.Second)
	server := httptest.NewServer(testHandler(t, controller, nil))
	defer server.Close()
	passwordFile := filepath.Join(t.TempDir(), "service.json")
	result := toolCall(t, server.URL, "designate_opencode_session", map[string]any{
		"session_id": "ses_fixture", "server_url": "http://127.0.0.1:49374", "password_file": passwordFile,
	})
	if !result.IsError {
		t.Fatal("designation succeeded without a dispatcher role package")
	}
	if _, err := os.Stat(filepath.Join(xdg, "eland", "opencode", "config.json")); !os.IsNotExist(err) {
		t.Fatalf("designation wrote config without a dispatcher role: %v", err)
	}
}
