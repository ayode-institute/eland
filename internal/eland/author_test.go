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

func authorFixture(t *testing.T) (cwd, prompt, config, machine, stateRoot string) {
	t.Helper()
	base := t.TempDir()
	cwd = filepath.Join(base, "checkout")
	stateRoot = filepath.Join(base, "state-root")
	for _, dir := range []string{cwd, stateRoot, filepath.Join(cwd, "agents")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	prompt = filepath.Join(base, "prompt.md")
	config = filepath.Join(cwd, "agents", "hartebeest.json")
	machine = filepath.Join(cwd, "agents", "state-machine.json")
	for path, body := range map[string]string{
		prompt:  "Build one route for the issue.\n",
		config:  "{}\n",
		machine: "{}\n",
	} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return cwd, prompt, config, machine, stateRoot
}

func authorEntry(t *testing.T, queue *LaunchQueue, cwd, prompt, config, machine, stateRoot, issue string) LaunchEntry {
	t.Helper()
	entry, created, err := queue.Enqueue(LaunchRequest{
		Kind: LaunchKindAuthor, Path: cwd, Issue: issue,
		Author: &AuthorRequest{
			Issue: issue, PromptFile: prompt, Cwd: cwd, Config: config,
			Machine: machine, StateRoot: stateRoot,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !created {
		t.Fatal("authoring ticket was not created")
	}
	return entry
}

func TestAuthoringTicketIsCarriedAndRecovered(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	queue := openTestQueue(t, storage, now)
	cwd, prompt, config, machine, stateRoot := authorFixture(t)
	entry := authorEntry(t, queue, cwd, prompt, config, machine, stateRoot, "owner/project#1")

	if entry.Kind != LaunchKindAuthor || entry.Status != LaunchStatusQueued || entry.Author == nil {
		t.Fatalf("authoring ticket = %+v", entry)
	}
	if entry.Author.Issue != "owner/project#1" || entry.Author.Cwd != cwd {
		t.Fatalf("author request = %+v", entry.Author)
	}
	if entry.LogPath == "" || !filepath.IsAbs(entry.LogPath) {
		t.Fatalf("authoring log path = %q", entry.LogPath)
	}
	if len(entry.RequiredResources) != 0 {
		t.Fatalf("authoring resources = %v, want none", entry.RequiredResources)
	}

	recovered, err := OpenLaunchQueue(storage, storage, now, nil)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := recovered.Lookup("author:" + cwd)
	if !ok || got.Ticket != entry.Ticket || got.Author == nil || got.Author.PromptFile != prompt {
		t.Fatalf("recovered = %+v, ok=%v", got, ok)
	}
}

func TestAuthoringTicketRunsPlanAndCreatesTheRunTicket(t *testing.T) {
	storage := t.TempDir()
	clock, now := launchClock(t)
	queue := openTestQueue(t, storage, now)
	cwd, prompt, config, machine, stateRoot := authorFixture(t)
	entry := authorEntry(t, queue, cwd, prompt, config, machine, stateRoot, "owner/project#1")

	claimed, ok, err := queue.ClaimNext(*clock, nil)
	if err != nil || !ok || claimed.Ticket != entry.Ticket {
		t.Fatalf("claim = %+v, ok=%v, err=%v", claimed, ok, err)
	}
	queue.MarkStarted(entry.Ticket, HartebeestResult{
		PID: 4242, Mode: "plan", Run: cwd, LogPath: entry.LogPath,
		Issue: entry.Issue, StartedAt: now().UTC().Format(time.RFC3339Nano),
	}, *clock)
	running := queue.entries[entry.Ticket]
	if running.Status != LaunchStatusRunning || running.RunDir != cwd {
		t.Fatalf("started authoring ticket = %+v", running)
	}

	planDir := filepath.Join(cwd, "plans", "run-1")
	if err := os.MkdirAll(planDir, 0o700); err != nil {
		t.Fatal(err)
	}
	routePath := writeLaunchRoute(t, filepath.Join(planDir, "route.accepted.json"), "planned", []string{"succeeded"}, []map[string]any{
		{"atNode": "planned", "leases": []string{"build:global", "stack:development/example/blue"}},
	})
	if err := os.WriteFile(filepath.Join(planDir, "planning.json"),
		[]byte(`{"issueRef":"owner/project#1"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(entry.LogPath,
		[]byte("run "+planDir+"\nroute accepted "+routePath+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	starter := &fakeLaunchStarter{}
	scheduler := testScheduler(t, queue, &fakeLaunchLeases{}, starter, now, 3, time.Second, time.Second)
	scheduler.settleAuthorExited(running, *clock)

	author := queue.entries[entry.Ticket]
	if author.Status != LaunchStatusTerminal || author.Terminal == nil ||
		author.Terminal.Outcome != OutcomeDelivered || author.Action != "author-accepted" {
		t.Fatalf("authoring ticket after acceptance = %+v", author)
	}
	var run *LaunchEntry
	for _, candidate := range queue.Entries() {
		if candidate.Kind == LaunchKindRoute && candidate.Path == routePath {
			copy := candidate
			run = &copy
		}
	}
	if run == nil {
		t.Fatal("no run ticket was created for the accepted route")
	}
	if run.Issue != "owner/project#1" || run.Status != LaunchStatusQueued {
		t.Fatalf("run ticket = %+v", run)
	}
	if len(run.RequiredResources) != 2 {
		t.Fatalf("run resources = %v, want build and stack", run.RequiredResources)
	}
	if err := scheduler.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	calls := starter.called()
	if len(calls) != 1 || calls[0].Route != routePath {
		t.Fatalf("starter calls = %+v, want the accepted route", calls)
	}
}

func TestAuthoringRefusalNeedsHumanAndCreatesNoRun(t *testing.T) {
	storage := t.TempDir()
	clock, now := launchClock(t)
	queue := openTestQueue(t, storage, now)
	cwd, prompt, config, machine, stateRoot := authorFixture(t)
	entry := authorEntry(t, queue, cwd, prompt, config, machine, stateRoot, "owner/project#2")

	claimed, ok, err := queue.ClaimNext(*clock, nil)
	if err != nil || !ok {
		t.Fatalf("claim = %+v, ok=%v, err=%v", claimed, ok, err)
	}
	queue.MarkStarted(entry.Ticket, HartebeestResult{PID: 4243, Mode: "plan", Run: cwd, LogPath: entry.LogPath}, *clock)
	refusalPath := filepath.Join(cwd, "plans", "run-2", "refusal.json")
	if err := os.MkdirAll(filepath.Dir(refusalPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(entry.LogPath,
		[]byte("run "+filepath.Dir(refusalPath)+"\nroute refused "+refusalPath+"\nreason conflicting lease scopes\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	scheduler := testScheduler(t, queue, &fakeLaunchLeases{}, &fakeLaunchStarter{}, now, 3, time.Second, time.Second)
	scheduler.settleAuthorExited(queue.entries[entry.Ticket], *clock)

	author := queue.entries[entry.Ticket]
	if author.Status != LaunchStatusSuspended || author.Suspension == nil ||
		author.Suspension.Reason != SuspensionDecision ||
		!strings.Contains(author.Suspension.Finding, "conflicting lease scopes") {
		t.Fatalf("authoring ticket after refusal = %+v", author)
	}
	for _, candidate := range queue.Entries() {
		if candidate.Kind == LaunchKindRoute {
			t.Fatalf("a refusal created a run ticket: %+v", candidate)
		}
	}
}

func TestPlanArgsCarryAuthoringInputsAndModelSelection(t *testing.T) {
	cwd, prompt, config, machine, stateRoot := authorFixture(t)
	report := filepath.Join(cwd, "report.json")
	if err := os.WriteFile(report, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	controller := NewHartebeestController(nil, &fakeRegistry{}, "/bin/true",
		"host", "run", time.Second, time.Second, nil)
	controller.SetLeaseInspector(filepath.Dir(stateRoot), nil)
	controller.SetRegistryRoot(filepath.Dir(cwd))
	args, err := controller.planArgs(&AuthorRequest{
		Issue: "owner/project#1", PromptFile: prompt, Cwd: cwd,
		Config: config, Machine: machine, StateRoot: stateRoot,
		ProviderID: "modelrouter", Report: report, MaxDuration: "2h",
	})
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(args, " ")
	for _, want := range []string{
		"plan --config", "--machine", "--cwd " + cwd, "--state-root " + stateRoot,
		"--planning-issue owner/project#1", "--provider-id modelrouter",
		"--report " + report, "--max-duration 2h", "--sassaby-root",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("plan args %q do not contain %q", joined, want)
		}
	}
}

func TestReadPlanOutcomeReadsAnAcceptedAndARefusedLog(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "plan.log")
	if err := os.WriteFile(logPath,
		[]byte("run /tmp/plan-1\nroute accepted /tmp/plan-1/route.accepted.json\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	outcome, err := readPlanOutcome(logPath)
	if err != nil || outcome.RunDir != "/tmp/plan-1" || outcome.Route != "/tmp/plan-1/route.accepted.json" {
		t.Fatalf("accepted outcome = %+v, err=%v", outcome, err)
	}
	if err := os.WriteFile(logPath,
		[]byte("run /tmp/plan-2\nroute refused /tmp/plan-2/refusal.json\nreason lease conflict\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	outcome, err = readPlanOutcome(logPath)
	if err != nil || outcome.Refusal != "/tmp/plan-2/refusal.json" || outcome.Reason != "lease conflict" {
		t.Fatalf("refused outcome = %+v, err=%v", outcome, err)
	}
}

func TestStartPlanReturnsAResultWhenPlanExitsDuringStartup(t *testing.T) {
	cwd, prompt, config, machine, stateRoot := authorFixture(t)
	script := filepath.Join(t.TempDir(), "hartebeest")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nprintf 'run /tmp/plan-1\\n'\nprintf 'route accepted /tmp/plan-1/route.accepted.json\\n'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(t.TempDir(), "plan.log")
	controller := NewHartebeestController(nil, &fakeRegistry{}, script,
		"host", "run", 200*time.Millisecond, time.Second, nil)
	controller.SetLeaseInspector(filepath.Dir(stateRoot), nil)
	controller.SetRegistryRoot(filepath.Dir(cwd))
	result, err := controller.Start(context.Background(), HartebeestStart{
		Plan: &AuthorRequest{
			Issue: "owner/project#1", PromptFile: prompt, Cwd: cwd,
			Config: config, Machine: machine, StateRoot: stateRoot,
		},
		LogPath: logPath,
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Mode != "plan" || result.Run != cwd || result.LogPath != logPath {
		t.Fatalf("plan start result = %+v", result)
	}
	outcome, err := readPlanOutcome(logPath)
	if err != nil || outcome.Route == "" {
		t.Fatalf("plan outcome = %+v, err=%v", outcome, err)
	}
}

func TestSchedulerDoesNotSettleANewAuthorAttemptAgainstAPriorExit(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	queue := openTestQueue(t, storage, now)
	cwd, prompt, config, machine, stateRoot := authorFixture(t)
	entry := authorEntry(t, queue, cwd, prompt, config, machine, stateRoot, "owner/project#4")

	// The superseded attempt left its plan behind under the same run directory.
	// It started before this ticket was requested, so it cannot answer for it.
	starter := &fakeLaunchStarter{
		running: []HartebeestRun{{
			Run: cwd, Mode: "plan", PID: 4242, Status: "exited",
			LogPath:   filepath.Join(cwd, ".eland-plan.log"),
			StartedAt: now().Add(-time.Minute).UTC().Format(time.RFC3339Nano),
		}},
		result: HartebeestResult{Mode: "plan", Run: cwd, LogPath: entry.LogPath},
	}
	scheduler := testScheduler(t, queue, &fakeLaunchLeases{}, starter, now, 3, time.Second, time.Second)
	if err := scheduler.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	calls := starter.called()
	if len(calls) != 1 || calls[0].Plan == nil {
		t.Fatalf("starter calls = %+v, want the new attempt launched", calls)
	}
	started := queue.entries[entry.Ticket]
	if started.Status != LaunchStatusRunning || started.LogPath != entry.LogPath {
		t.Fatalf("authoring ticket after reconcile = %+v", started)
	}
}

func TestSchedulerDoesNotAdoptAPredecessorRunThatStartedBeforeTheTicket(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	queue := openTestQueue(t, storage, now)
	cwd, prompt, config, machine, stateRoot := authorFixture(t)
	entry := authorEntry(t, queue, cwd, prompt, config, machine, stateRoot, "owner/project#6")

	// A predecessor is still live under the same run directory. It started
	// before this ticket was requested, so it is not this ticket's run.
	starter := &fakeLaunchStarter{
		running: []HartebeestRun{{
			Run: cwd, Mode: "plan", PID: 4242, Status: "running",
			LogPath:   filepath.Join(cwd, ".eland-plan.log"),
			StartedAt: now().Add(-time.Minute).UTC().Format(time.RFC3339Nano),
		}},
		result: HartebeestResult{Mode: "plan", Run: cwd, LogPath: entry.LogPath},
	}
	scheduler := testScheduler(t, queue, &fakeLaunchLeases{}, starter, now, 3, time.Second, time.Second)
	if err := scheduler.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	calls := starter.called()
	if len(calls) != 1 || calls[0].Plan == nil {
		t.Fatalf("starter calls = %+v, want the new attempt launched", calls)
	}
	started := queue.entries[entry.Ticket]
	if started.Status != LaunchStatusRunning || started.PID == 4242 {
		t.Fatalf("authoring ticket after reconcile = %+v, want its own run", started)
	}
}

func TestSchedulerAdoptsARecoveredRunWithNoStartTime(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	queue := openTestQueue(t, storage, now)
	cwd, prompt, config, machine, stateRoot := authorFixture(t)
	entry := authorEntry(t, queue, cwd, prompt, config, machine, stateRoot, "owner/project#7")

	// An adopted run carries no start time. A missing fact never excludes it,
	// so the recovery path still adopts the exact run the controller manages.
	starter := &fakeLaunchStarter{
		running: []HartebeestRun{{
			Run: cwd, Mode: "plan", PID: 4242, Status: "running",
			LogPath: entry.LogPath,
		}},
	}
	scheduler := testScheduler(t, queue, &fakeLaunchLeases{}, starter, now, 3, time.Second, time.Second)
	if err := scheduler.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if calls := starter.called(); len(calls) != 0 {
		t.Fatalf("starter calls = %+v, want the managed run adopted", calls)
	}
	adopted := queue.entries[entry.Ticket]
	if adopted.PID != 4242 || adopted.Status != LaunchStatusRunning {
		t.Fatalf("authoring ticket after recovery = %+v", adopted)
	}
}

func TestSchedulerSettlesARecoveredAuthorAttemptAgainstItsOwnExit(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	queue := openTestQueue(t, storage, now)
	cwd, prompt, config, machine, stateRoot := authorFixture(t)
	entry := authorEntry(t, queue, cwd, prompt, config, machine, stateRoot, "owner/project#5")

	planDir := filepath.Join(cwd, "plans", "recovered")
	if err := os.MkdirAll(planDir, 0o700); err != nil {
		t.Fatal(err)
	}
	routePath := writeLaunchRoute(t, filepath.Join(planDir, "route.accepted.json"), "planned", []string{"succeeded"}, nil)
	if err := os.WriteFile(entry.LogPath,
		[]byte("run "+planDir+"\nroute accepted "+routePath+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	starter := &fakeLaunchStarter{
		running: []HartebeestRun{{
			Run: cwd, Mode: "plan", PID: 4242, Status: "exited",
			LogPath:   entry.LogPath,
			StartedAt: now().Add(time.Second).UTC().Format(time.RFC3339Nano),
		}},
	}
	scheduler := testScheduler(t, queue, &fakeLaunchLeases{}, starter, now, 3, time.Second, time.Second)
	if err := scheduler.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, call := range starter.called() {
		if call.Plan != nil {
			t.Fatalf("starter calls = %+v, want the recorded exit settled without a second plan", starter.called())
		}
	}
	author := queue.entries[entry.Ticket]
	if author.Status != LaunchStatusTerminal || author.Terminal == nil ||
		author.Terminal.Outcome != OutcomeDelivered || author.Action != "author-accepted" {
		t.Fatalf("authoring ticket after recovery = %+v", author)
	}
}

func TestMCPEnqueueIssueCreatesAnAuthoringTicket(t *testing.T) {
	root, _ := newRoot(t)
	clock, now := launchClock(t)
	controller := testController(t, root, clock, &fakeSteer{}, &fakeRegistry{}, time.Second)
	storage := t.TempDir()
	queue := openTestQueue(t, storage, now)
	server := httptest.NewServer(testHandlerWithQueue(t, controller, nil, queue))
	defer server.Close()

	cwd, prompt, config, machine, stateRoot := authorFixture(t)
	result := toolCall(t, server.URL, "enqueue_issue", map[string]any{
		"issue": "owner/project#1", "title": "Issue title", "description": "Issue description",
		"prompt_file": prompt, "cwd": cwd,
		"config": config, "machine": machine, "state_root": stateRoot,
	})
	if result.IsError {
		t.Fatalf("enqueue_issue failed: %s", string(result.Content[0].Text))
	}
	var entry LaunchEntry
	if err := json.Unmarshal(result.StructuredContent, &entry); err != nil {
		t.Fatal(err)
	}
	if entry.Kind != LaunchKindAuthor || entry.Author == nil || entry.Author.PromptFile != prompt {
		t.Fatalf("enqueue_issue entry = %+v", entry)
	}
	if entry.Author.Title != "Issue title" || entry.Author.Description != "Issue description" {
		t.Fatalf("enqueue_issue author metadata = %+v", entry.Author)
	}
}

func TestMCPDependQueueEntryAttachesDependency(t *testing.T) {
	root, _ := newRoot(t)
	clock, now := launchClock(t)
	controller := testController(t, root, clock, &fakeSteer{}, &fakeRegistry{}, time.Second)
	storage := t.TempDir()
	queue := openTestQueue(t, storage, now)
	server := httptest.NewServer(testHandlerWithQueue(t, controller, nil, queue))
	defer server.Close()
	entry := enqueueRoute(t, queue, writeLaunchRoute(t, filepath.Join(t.TempDir(), "waiting.json"), "planned", []string{"delivered"}, nil), nil)
	result := toolCall(t, server.URL, "depend_queue_entry", map[string]any{
		"ticket": entry.Ticket, "dependsOn": "owner/project#2",
	})
	if result.IsError {
		t.Fatalf("depend_queue_entry failed: %s", string(result.Content[0].Text))
	}
	var attached LaunchEntry
	if err := json.Unmarshal(result.StructuredContent, &attached); err != nil {
		t.Fatal(err)
	}
	if attached.Ticket != entry.Ticket || attached.Status != LaunchStatusSuspended || attached.Suspension == nil ||
		attached.Suspension.Reason != SuspensionDependency || attached.Suspension.Dependency == nil ||
		attached.Suspension.Dependency.DependsOn != "owner/project#2" ||
		attached.Suspension.Dependency.WakeWhen != WakeWhenTerminal {
		t.Fatalf("attached entry = %+v", attached)
	}
}

func TestMCPEnqueueDependencyProducerTemplate(t *testing.T) {
	root, _ := newRoot(t)
	clock, now := launchClock(t)
	controller := testController(t, root, clock, &fakeSteer{}, &fakeRegistry{}, time.Second)
	storage := t.TempDir()
	queue := openTestQueue(t, storage, now)
	server := httptest.NewServer(testHandlerWithQueue(t, controller, nil, queue))
	defer server.Close()
	cwd, prompt, config, machine, stateRoot := authorFixture(t)
	waitingPath := writeLaunchRoute(t, filepath.Join(t.TempDir(), "waiting.json"), "planned", []string{"delivered"}, nil)
	result := toolCall(t, server.URL, "enqueue_route", map[string]any{
		"route": waitingPath, "issue": "owner/project#2", "dependsOn": "owner/project#1",
		"dependency_producer": map[string]any{
			"prompt_file": prompt, "cwd": cwd, "config": config, "machine": machine, "state_root": stateRoot,
		},
	})
	if result.IsError {
		t.Fatalf("enqueue_route failed: %s", string(result.Content[0].Text))
	}
	var producer *LaunchEntry
	for _, entry := range queue.Entries() {
		if entry.Issue == "owner/project#1" {
			copy := entry
			producer = &copy
		}
	}
	if producer == nil || producer.Kind != LaunchKindAuthor || producer.Author == nil || producer.Author.PromptFile != prompt {
		t.Fatalf("auto-enqueued producer = %+v, entries=%+v", producer, queue.Entries())
	}
}

func TestAuthoringTicketRecoversIssueTitleAndDescription(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	queue := openTestQueue(t, storage, now)
	cwd, prompt, config, machine, stateRoot := authorFixture(t)
	entry, created, err := queue.Enqueue(LaunchRequest{
		Kind: LaunchKindAuthor, Path: cwd, Issue: "owner/project#8",
		Author: &AuthorRequest{
			Issue: "owner/project#8", Title: "Recovered title", Description: "Recovered description",
			PromptFile: prompt, Cwd: cwd, Config: config, Machine: machine, StateRoot: stateRoot,
		},
	})
	if err != nil || !created {
		t.Fatalf("enqueue = %+v, created=%v, err=%v", entry, created, err)
	}
	recovered, err := OpenLaunchQueue(storage, storage, now, nil)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := recovered.Lookup("author:" + cwd)
	if !ok || got.Author == nil || got.Author.Title != "Recovered title" || got.Author.Description != "Recovered description" {
		t.Fatalf("recovered = %+v, ok=%v", got, ok)
	}
}

func TestSchedulerStartsAnAuthoringTicketWithThePlanRequest(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	queue := openTestQueue(t, storage, now)
	cwd, prompt, config, machine, stateRoot := authorFixture(t)
	entry := authorEntry(t, queue, cwd, prompt, config, machine, stateRoot, "owner/project#3")
	starter := &fakeLaunchStarter{result: HartebeestResult{Mode: "plan", Run: cwd, LogPath: entry.LogPath}}
	scheduler := testScheduler(t, queue, &fakeLaunchLeases{}, starter, now, 3, time.Second, time.Second)

	if err := scheduler.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	calls := starter.called()
	if len(calls) != 1 || calls[0].Plan == nil || calls[0].Plan.PromptFile != prompt || calls[0].Run != "" || calls[0].Route != "" {
		t.Fatalf("authoring starter calls = %+v", calls)
	}
	started := queue.entries[entry.Ticket]
	if started.Status != LaunchStatusRunning || started.LogPath != entry.LogPath {
		t.Fatalf("authoring ticket after start = %+v", started)
	}
}

func TestIssueMetadataFollowsAuthoringToRouteAndIssueCollection(t *testing.T) {
	storage := t.TempDir()
	clock, now := launchClock(t)
	queue := openTestQueue(t, storage, now)
	issues := newRecordingIssues()
	setIssuesForTest(queue, issues)
	attempts := newRecordingAttempts()
	setAttemptsForTest(queue, attempts)
	issue := "owner/project#9"
	leaf := attemptLeaf(t, storage, issue)
	cwd, prompt, config, machine, stateRoot := authorFixture(t)
	entry, created, err := queue.Enqueue(LaunchRequest{
		Kind: LaunchKindAuthor, Path: cwd, Issue: issue,
		Author: &AuthorRequest{
			Issue: issue, Title: "Route title", Description: "Route description",
			PromptFile: prompt, Cwd: cwd, Config: config, Machine: machine, StateRoot: stateRoot,
		},
	})
	if err != nil || !created {
		t.Fatalf("enqueue = %+v, created=%v, err=%v", entry, created, err)
	}
	if entry.Title != "Route title" || entry.Description != "Route description" ||
		entry.Author == nil || entry.Author.Title != "Route title" || entry.Author.Description != "Route description" {
		t.Fatalf("authoring metadata = %+v", entry)
	}
	row, ok := issues.newest(leaf)
	if !ok || row.Issue != issue || row.Title != "Route title" || row.Description != "Route description" {
		t.Fatalf("authoring issue metadata = %+v, ok=%v", row, ok)
	}
	if attempt, ok := attempts.newest(leaf); !ok || attempt.Issue != issue {
		t.Fatalf("authoring attempt row = %+v, ok=%v", attempt, ok)
	}

	route := writeLaunchRoute(t, filepath.Join(cwd, "route.accepted.json"), "triaged", []string{"delivered"}, nil)
	routeEntry, err := queue.AcceptAuthoredRoute(entry.Ticket, route, *clock)
	if err != nil {
		t.Fatal(err)
	}
	if routeEntry.Title != "Route title" || routeEntry.Description != "Route description" {
		t.Fatalf("route ticket metadata = %+v", routeEntry)
	}
	if got := issues.count(leaf); got != 1 {
		t.Fatalf("unchanged issue metadata appended %d row(s), want 1 total", got)
	}
	row, ok = issues.newest(leaf)
	if !ok || row.Title != "Route title" || row.Description != "Route description" {
		t.Fatalf("route issue metadata = %+v, ok=%v", row, ok)
	}
}
