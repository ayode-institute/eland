// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package eland

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeControlRow(t *testing.T, leaf, instance, state string, pendingOn []string, at time.Time) {
	t.Helper()
	writeRow(t, filepath.Join(leaf, "@control"), map[string]any{
		"v": 1, "eventId": "evt-" + state, "ts": at.UTC().Format(time.RFC3339Nano),
		"issue": "owner/project#1", "run": "host/run", "host": "target-host",
		"step": "planning-3", "instance": instance, "agent": "agent-planning",
		"event": state, "state": state, "pendingOn": pendingOn, "activeRequests": 0,
	})
}

func controlReadyFile(t *testing.T, pid int) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "ready.json")
	body, _ := json.Marshal(map[string]any{
		"url": "http://127.0.0.1:1", "sessionID": "ses_control", "pid": pid,
	})
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

type pauseCall struct {
	ready  string
	paused bool
}

type fakePauser struct {
	calls []pauseCall
}

func (f *fakePauser) SetPaused(_ context.Context, ready string, paused bool) (string, string, error) {
	f.calls = append(f.calls, pauseCall{ready: ready, paused: paused})
	if paused {
		return "paused", "pause recorded", nil
	}
	return "resumed", "resume recorded", nil
}

type fakeStatusReporter struct {
	calls  []string
	report *ReportedInstanceStatus
	err    error
}

func (f *fakeStatusReporter) Status(_ context.Context, ready string) (*ReportedInstanceStatus, error) {
	f.calls = append(f.calls, ready)
	if f.err != nil {
		return nil, f.err
	}
	return f.report, nil
}

func TestPausedInstanceIsReportedAndNotWoken(t *testing.T) {
	root, live := newRoot(t)
	leaf := makeLeaf(t, root, "project", "01", "project-00000001")
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	writeRow(t, filepath.Join(leaf, "@session"), sessionRow(leaf, "project-00000001", "instance-1", "planning-3", "owner/project#1", "/state/ready.json", now))
	paused := livenessRow("instance-1", "paused", 21*time.Minute, now)
	paused["state"] = "paused"
	writeRow(t, filepath.Join(leaf, "@liveness"), paused)
	writeRow(t, filepath.Join(leaf, "@supervision"), supervisionRow("instance-1", true, now))
	writeControlRow(t, leaf, "instance-1", "pause-effective", nil, now)
	link(t, live, "project-00000001", leaf)

	steer := &fakeSteer{}
	registry := &fakeRegistry{}
	monitor := newMonitor(t, root, &now, steer, registry, time.Hour)
	if err := monitor.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	instances := monitor.Instances()
	if len(instances) != 1 || instances[0].Verdict != string(Paused) || instances[0].State != "paused" || instances[0].ControlState != "pause-effective" {
		t.Fatalf("instances = %+v", instances)
	}
	if len(steer.calls) != 0 || len(registry.rows) != 0 {
		t.Fatalf("a paused instance was acted on: calls=%d rows=%d", len(steer.calls), len(registry.rows))
	}
}

func TestControllerSetPausedUsesTheStepPauserAndLogs(t *testing.T) {
	root, live := newRoot(t)
	leaf := makeLeaf(t, root, "project", "01", "project-00000001")
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	ready := controlReadyFile(t, os.Getpid())
	writeRow(t, filepath.Join(leaf, "@session"), sessionRow(leaf, "project-00000001", "instance-1", "planning-3", "owner/project#1", ready, now))
	writeRow(t, filepath.Join(leaf, "@liveness"), livenessRow("instance-1", "working", time.Second, now))
	writeRow(t, filepath.Join(leaf, "@supervision"), supervisionRow("instance-1", true, now))
	link(t, live, "project-00000001", leaf)

	pauser := &fakePauser{}
	registry := &fakeRegistry{}
	controller := testController(t, root, &now, &fakeSteer{}, registry, time.Second)
	writeControlRow(t, leaf, "instance-1", "pause-requested", []string{"tool"}, now)
	controller.SetStepPauser(pauser)
	if err := controller.monitor.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	results, err := controller.SetPaused(context.Background(), PauseRequest{LiveKeys: []string{"project-00000001"}}, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || results[0].Outcome != "paused" || results[0].PID != os.Getpid() || results[0].Ready != ready || results[0].Instance != "instance-1" {
		t.Fatalf("pause results = %+v", results)
	}
	if len(pauser.calls) != 1 || pauser.calls[0].ready != ready || !pauser.calls[0].paused {
		t.Fatalf("pauser calls = %+v", pauser.calls)
	}
	if len(registry.rows) != 2 || registry.rows[0].Action != "pause-issued" || registry.rows[1].Action != "pause-succeeded" {
		t.Fatalf("pause rows = %+v", registry.rows)
	}
	results, err = controller.SetPaused(context.Background(), PauseRequest{All: true}, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || results[0].Outcome != "resumed" || len(pauser.calls) != 2 || pauser.calls[1].paused {
		t.Fatalf("resume = %+v calls=%+v", results, pauser.calls)
	}
	if registry.rows[len(registry.rows)-1].Action != "resume-succeeded" {
		t.Fatalf("resume rows = %+v", registry.rows)
	}
	if _, err := controller.SetPaused(context.Background(), PauseRequest{LiveKeys: []string{"missing"}}, true); err == nil {
		t.Fatal("a missing live key was accepted")
	}
	if _, err := controller.SetPaused(context.Background(), PauseRequest{All: true, Instances: []string{"instance-1"}}, true); err == nil {
		t.Fatal("all plus explicit targets was accepted")
	}
}

func TestHartebeestPauserRunsReadyFileControl(t *testing.T) {
	argsPath := filepath.Join(t.TempDir(), "args.txt")
	script := filepath.Join(t.TempDir(), "hartebeest")
	body := "#!/bin/sh\nprintf '%s\\n' \"$@\" > " + argsPath + "\nprintf '%s\\n' \"$1 planned-1 ses paused=true\"\n"
	if err := os.WriteFile(script, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
	outcome, _, err := (HartebeestPauser{Binary: script, Timeout: 2 * time.Second}).
		SetPaused(context.Background(), "/state/ready.json", true)
	if err != nil || outcome != "paused" {
		t.Fatalf("pause = %q %v", outcome, err)
	}
	args, err := os.ReadFile(argsPath)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(strings.Fields(string(args)), " "); got != "pause --ready-file /state/ready.json" {
		t.Fatalf("args = %q", got)
	}
	outcome, _, err = (HartebeestPauser{Binary: script, Timeout: 2 * time.Second}).
		SetPaused(context.Background(), "/state/ready.json", false)
	if err != nil || outcome != "resumed" {
		t.Fatalf("resume = %q %v", outcome, err)
	}
	failing := filepath.Join(t.TempDir(), "hartebeest")
	if err := os.WriteFile(failing, []byte("#!/bin/sh\necho refused >&2\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	outcome, message, err := (HartebeestPauser{Binary: failing}).
		SetPaused(context.Background(), "/state/ready.json", true)
	if err != nil || outcome != "refused" || !strings.Contains(message, "refused") {
		t.Fatalf("refusal = %q %q %v", outcome, message, err)
	}
}

func TestHartebeestStatusReporterCollectsJSON(t *testing.T) {
	argsPath := filepath.Join(t.TempDir(), "args.txt")
	script := filepath.Join(t.TempDir(), "hartebeest")
	report := `{"readyFile":"/state/ready.json","stepId":"planned-1","runDir":"/run","state":"planned","agent":"agent-planning","outcome":"completed","klipspringer":{"readyFile":"/state/ready.json","pid":42,"sessionID":"ses_status","alive":true,"paused":true,"pauseState":"pending","pausePendingOn":["modelRequest","tool"],"toolsPath":"/telemetry/tools.jsonl","activeToolCalls":[{"callId":"c1","tool":"shell","phase":"start"}],"agent":{"state":"paused","verdict":"paused","alive":true,"paused":true,"activeRequests":1,"idleMs":42}}}`
	body := "#!/bin/sh\nprintf '%s\\n' \"$@\" > " + argsPath + "\ncat <<'EOF'\n" + report + "\nEOF\n"
	if err := os.WriteFile(script, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
	got, err := (HartebeestStatusReporter{Binary: script, Timeout: 2 * time.Second}).Status(context.Background(), "/state/ready.json")
	if err != nil {
		t.Fatal(err)
	}
	if got.State != "planned" || got.Klipspringer == nil || !got.Klipspringer.Paused ||
		got.Klipspringer.Agent == nil || got.Klipspringer.Agent.Verdict != "paused" || got.Klipspringer.Agent.IdleMs != 42 ||
		got.Klipspringer.Agent.ActiveRequests != 1 {
		t.Fatalf("status = %+v", got)
	}
	if got.Klipspringer.PauseState != "pending" || len(got.Klipspringer.PausePendingOn) != 2 ||
		got.Klipspringer.ToolsPath != "/telemetry/tools.jsonl" || len(got.Klipspringer.ActiveToolCalls) != 1 ||
		got.Klipspringer.ActiveToolCalls[0].CallID != "c1" {
		t.Fatalf("pause classification = %+v", got.Klipspringer)
	}
	args, err := os.ReadFile(argsPath)
	if err != nil {
		t.Fatal(err)
	}
	if gotArgs := strings.Join(strings.Fields(string(args)), " "); gotArgs != "status --ready-file /state/ready.json --json" {
		t.Fatalf("args = %q", gotArgs)
	}
	failing := filepath.Join(t.TempDir(), "hartebeest")
	if err := os.WriteFile(failing, []byte("#!/bin/sh\necho status failed >&2\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := (HartebeestStatusReporter{Binary: failing}).Status(context.Background(), "/state/ready.json"); err == nil || !strings.Contains(err.Error(), "status failed") {
		t.Fatalf("status refusal = %v", err)
	}
}

func TestControllerStateMergesReportedStatus(t *testing.T) {
	root, live := newRoot(t)
	leaf := makeLeaf(t, root, "project", "01", "project-00000001")
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	ready := controlReadyFile(t, os.Getpid())
	writeRow(t, filepath.Join(leaf, "@session"), sessionRow(leaf, "project-00000001", "instance-1", "planning-3", "owner/project#1", ready, now))
	writeRow(t, filepath.Join(leaf, "@liveness"), livenessRow("instance-1", "working", time.Second, now))
	writeRow(t, filepath.Join(leaf, "@supervision"), supervisionRow("instance-1", true, now))
	link(t, live, "project-00000001", leaf)

	controller := testController(t, root, &now, &fakeSteer{}, &fakeRegistry{}, time.Second)
	if err := controller.monitor.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	writeControlRow(t, leaf, "instance-1", "pause-requested", []string{"modelRequest"}, now)
	reporter := &fakeStatusReporter{report: &ReportedInstanceStatus{
		ReadyFile: ready, StepID: "planned-1", RunDir: "/run", State: "planned", Outcome: "completed",
		Klipspringer: &ReportedKlipspringerStatus{
			ReadyFile: ready, PID: 4242, SessionID: "ses_live", Alive: true, Paused: true,
			PauseState: "pending", PausePendingOn: []string{"modelRequest"},
			ActiveToolCalls: []ReportedActiveToolCall{{CallID: "c1", Tool: "shell", Phase: "start"}},
			Agent: &ReportedAgentStatus{
				State: "paused", Verdict: "paused", Alive: true, Paused: true, ActiveRequests: 1, IdleMs: 42,
				ProgressSeq: 7, LastProgressAt: now.Format(time.RFC3339Nano),
			},
		},
	}}
	controller.SetStatusReporter(reporter)
	state := controller.State(context.Background())
	if len(state.Instances) != 1 {
		t.Fatalf("instances = %+v", state.Instances)
	}
	instance := state.Instances[0]
	if instance.Verdict != string(Paused) || !instance.Paused || instance.State != "paused" ||
		instance.ControlState != "pause-requested" || len(instance.ControlPendingOn) != 1 || instance.ControlPendingOn[0] != "modelRequest" ||
		instance.RouteState != "planned" || instance.RouteOutcome != "completed" || instance.Status == nil {
		t.Fatalf("instance = %+v", instance)
	}
	if len(reporter.calls) != 1 || reporter.calls[0] != ready {
		t.Fatalf("status calls = %v", reporter.calls)
	}
}

func TestMCPPauseResumeAndStatusTools(t *testing.T) {
	root, live := newRoot(t)
	leaf := makeLeaf(t, root, "project", "01", "project-00000001")
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	ready := controlReadyFile(t, os.Getpid())
	writeRow(t, filepath.Join(leaf, "@session"), sessionRow(leaf, "project-00000001", "instance-1", "planning-3", "owner/project#1", ready, now))
	writeRow(t, filepath.Join(leaf, "@liveness"), livenessRow("instance-1", "working", time.Second, now))
	writeRow(t, filepath.Join(leaf, "@supervision"), supervisionRow("instance-1", true, now))
	link(t, live, "project-00000001", leaf)

	registry := &fakeRegistry{}
	pauser := &fakePauser{}
	controller := testController(t, root, &now, &fakeSteer{}, registry, time.Second)
	writeControlRow(t, leaf, "instance-1", "pause-requested", []string{"tool"}, now)
	controller.SetStepPauser(pauser)
	controller.SetStatusReporter(&fakeStatusReporter{report: &ReportedInstanceStatus{
		ReadyFile: ready, StepID: "planned-1", State: "planned",
		Klipspringer: &ReportedKlipspringerStatus{PID: 4242, Alive: true, Paused: true,
			PauseState: "pending", PausePendingOn: []string{"tool"},
			ActiveToolCalls: []ReportedActiveToolCall{{CallID: "c1", Tool: "shell", Phase: "start"}},
			Agent:           &ReportedAgentStatus{State: "paused", Verdict: "paused", Alive: true, Paused: true}},
	}})
	if err := controller.monitor.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(testHandler(t, controller, nil))
	defer server.Close()

	rpc, status := rpcCall(t, server.URL, "tools/list", nil, testProtocol, "")
	if status != http.StatusOK || rpc.Error != nil {
		t.Fatalf("tools/list: %d %+v", status, rpc.Error)
	}
	var tools struct {
		Tools []mcpTool `json:"tools"`
	}
	if err := json.Unmarshal(rpc.Result, &tools); err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, tool := range tools.Tools {
		names[tool.Name] = true
	}
	for _, name := range []string{"pause_instances", "resume_instances"} {
		if !names[name] {
			t.Fatalf("tools/list is missing %s", name)
		}
	}

	result := toolCall(t, server.URL, "pause_instances", map[string]any{"instances": []string{"instance-1"}})
	if result.IsError {
		t.Fatalf("pause_instances = %+v", result)
	}
	var paused struct {
		Results []PauseResult `json:"results"`
	}
	if err := json.Unmarshal(result.StructuredContent, &paused); err != nil {
		t.Fatal(err)
	}
	if len(paused.Results) != 1 || paused.Results[0].Outcome != "paused" || len(pauser.calls) != 1 {
		t.Fatalf("pause result = %+v calls=%+v", paused.Results, pauser.calls)
	}
	result = toolCall(t, server.URL, "list_instances", map[string]any{})
	if result.IsError {
		t.Fatalf("list_instances = %+v", result)
	}
	var listed struct {
		Instances []InstanceState `json:"instances"`
	}
	if err := json.Unmarshal(result.StructuredContent, &listed); err != nil {
		t.Fatal(err)
	}
	if len(listed.Instances) != 1 || listed.Instances[0].Verdict != string(Paused) || !listed.Instances[0].Paused ||
		listed.Instances[0].ControlState != "pause-requested" || len(listed.Instances[0].ControlPendingOn) != 1 ||
		listed.Instances[0].ControlPendingOn[0] != "tool" || listed.Instances[0].Status == nil ||
		listed.Instances[0].RouteState != "planned" {
		t.Fatalf("listed = %+v", listed.Instances)
	}
	if text := result.Content[0].Text; !strings.Contains(text, "control: pause-requested (tool)") {
		t.Fatalf("list_instances text lacks control state:\n%s", text)
	}

	result = toolCall(t, server.URL, "resume_instances", map[string]any{"live_keys": []string{"project-00000001"}})
	if result.IsError {
		t.Fatalf("resume_instances = %+v", result)
	}
	var resumed struct {
		Results []PauseResult `json:"results"`
	}
	if err := json.Unmarshal(result.StructuredContent, &resumed); err != nil {
		t.Fatal(err)
	}
	if len(resumed.Results) != 1 || resumed.Results[0].Outcome != "resumed" || len(pauser.calls) != 2 || pauser.calls[1].paused {
		t.Fatalf("resume result = %+v calls=%+v", resumed.Results, pauser.calls)
	}
}

func TestControllerStateCarriesEffectivePauseState(t *testing.T) {
	root, live := newRoot(t)
	leaf := makeLeaf(t, root, "project", "01", "project-00000001")
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	ready := controlReadyFile(t, os.Getpid())
	writeRow(t, filepath.Join(leaf, "@session"), sessionRow(leaf, "project-00000001", "instance-1", "planning-3", "owner/project#1", ready, now))
	writeRow(t, filepath.Join(leaf, "@liveness"), livenessRow("instance-1", "working", time.Second, now))
	writeRow(t, filepath.Join(leaf, "@supervision"), supervisionRow("instance-1", true, now))
	link(t, live, "project-00000001", leaf)

	controller := testController(t, root, &now, &fakeSteer{}, &fakeRegistry{}, time.Second)
	if err := controller.monitor.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	writeControlRow(t, leaf, "instance-1", "pause-effective", nil, now)
	controller.SetStatusReporter(&fakeStatusReporter{report: &ReportedInstanceStatus{
		ReadyFile: ready, StepID: "planned-1", State: "planned",
		Klipspringer: &ReportedKlipspringerStatus{PID: 4242, Alive: true, Paused: true,
			PauseState: "effective",
			Agent:      &ReportedAgentStatus{State: "paused", Verdict: "paused", Alive: true, Paused: true, ActiveRequests: 0}},
	}})
	state := controller.State(context.Background())
	if len(state.Instances) != 1 || state.Instances[0].ControlState != "pause-effective" ||
		len(state.Instances[0].ControlPendingOn) != 0 || state.Instances[0].Verdict != string(Paused) {
		t.Fatalf("instances = %+v", state.Instances)
	}
}
