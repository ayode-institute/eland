// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package eland

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const testProtocol = "2025-06-18"

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  json.RawMessage `json:"result"`
	Error   *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func rpcCall(t *testing.T, endpoint, method string, params any, protocol, origin string) (rpcResponse, int) {
	t.Helper()
	payload := map[string]any{"jsonrpc": "2.0", "id": 1, "method": method}
	if params != nil {
		payload["params"] = params
	}
	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	request, err := http.NewRequest(http.MethodPost, endpoint+"/mcp", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/json")
	if protocol != "" {
		request.Header.Set("MCP-Protocol-Version", protocol)
	}
	if origin != "" {
		request.Header.Set("Origin", origin)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	var rpc rpcResponse
	_ = json.NewDecoder(response.Body).Decode(&rpc)
	return rpc, response.StatusCode
}

type rawToolResult struct {
	Content           []mcpContent    `json:"content"`
	StructuredContent json.RawMessage `json:"structuredContent"`
	IsError           bool            `json:"isError"`
}

func toolCall(t *testing.T, endpoint, name string, arguments any) rawToolResult {
	t.Helper()
	rpc, status := rpcCall(t, endpoint, "tools/call", map[string]any{"name": name, "arguments": arguments}, testProtocol, "")
	if status != http.StatusOK || rpc.Error != nil {
		t.Fatalf("%s: status=%d error=%+v", name, status, rpc.Error)
	}
	var result rawToolResult
	if err := json.Unmarshal(rpc.Result, &result); err != nil {
		t.Fatal(err)
	}
	return result
}

func testController(t *testing.T, root string, now *time.Time, steer Steerer, registry Registry, stopTimeout time.Duration) *Controller {
	t.Helper()
	return testControllerWithStorage(t, root, "", now, steer, registry, stopTimeout)
}

func testControllerWithStorage(t *testing.T, root, storageRoot string, now *time.Time, steer Steerer, registry Registry, stopTimeout time.Duration) *Controller {
	t.Helper()
	monitor := newMonitorWithStorage(t, root, storageRoot, now, steer, registry, time.Hour)
	controller := NewController(monitor, registry, "eland-host", "eland/run", stopTimeout, nil)
	controller.SetStepStopper(fakeStepStopper{timeout: time.Second})
	return controller
}

func testHandler(t *testing.T, controller *Controller, hartebeest *HartebeestController) http.Handler {
	return testHandlerWithQueue(t, controller, hartebeest, nil)
}

func testHandlerWithQueue(t *testing.T, controller *Controller, hartebeest *HartebeestController, queue *LaunchQueue) http.Handler {
	t.Helper()
	if hartebeest == nil {
		hartebeest = NewHartebeestController(controller.monitor, &fakeRegistry{}, "/bin/true", "eland-host", "eland/run", time.Second, time.Second, nil)
	}
	return NewMCPHandler(controller, hartebeest, queue)
}

func fakeKlipspringer(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "klipspringer")
	body := `#!/bin/sh
set -e
config="$3"
ready=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["options"]["ready-file"])' "$config")
pid=$$
printf '{"url":"http://127.0.0.1:1","sessionID":"ses_fixture","pid":%s,"runDir":"/tmp/run","run":"host/run"}\n' "$pid" > "$ready"
trap 'exit 0' INT TERM
while true; do sleep 0.2; done
`
	if err := os.WriteFile(path, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

func writeEnvelope(t *testing.T, root, leaf, readyFile string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "run.json")
	document := map[string]any{
		"version": 1,
		"options": map[string]any{
			"sassaby-root": root, "registry-leaf": leaf, "issue-ref": "owner/project#1",
			"step": "planning-3", "ready-file": readyFile,
		},
		"parameters": map[string]any{},
	}
	body, err := json.Marshal(document)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(body, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestMCPInitializeListsToolsAndRejectsBadRequests(t *testing.T) {
	root, _ := newRoot(t)
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	controller := testController(t, root, &now, &fakeSteer{}, &fakeRegistry{}, time.Second)
	server := httptest.NewServer(testHandler(t, controller, nil))
	defer server.Close()

	rpc, status := rpcCall(t, server.URL, "initialize", map[string]any{}, "", "")
	if status != http.StatusOK || rpc.Error != nil {
		t.Fatalf("initialize: %d %+v", status, rpc.Error)
	}
	var initialized struct {
		ProtocolVersion string         `json:"protocolVersion"`
		Capabilities    map[string]any `json:"capabilities"`
		ServerInfo      struct {
			Name    string `json:"name"`
			Version string `json:"version"`
		} `json:"serverInfo"`
	}
	if err := json.Unmarshal(rpc.Result, &initialized); err != nil {
		t.Fatal(err)
	}
	if initialized.ProtocolVersion != testProtocol || initialized.ServerInfo.Name != "eland" {
		t.Fatalf("initialize = %+v", initialized)
	}

	rpc, status = rpcCall(t, server.URL, "tools/list", nil, testProtocol, "")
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
	for _, name := range []string{"list_state", "list_instances", "start_instance", "stop_instances", "stop_runs", "cleanup_orphans", "designate_opencode_session", "list_queue", "enqueue_run", "enqueue_route", "enqueue_issue", "answer_queue_entry", "depend_queue_entry", "migrate_queue_entry", "cancel_queue_entry", "assistant_start", "assistant_send", "assistant_status", "assistant_select", "assistant_stop", "decide_queue_entry"} {
		if !names[name] {
			t.Fatalf("tools/list is missing %s: %+v", name, tools.Tools)
		}
	}

	rpc, status = rpcCall(t, server.URL, "tools/list", nil, "", "")
	if status != http.StatusBadRequest || rpc.Error == nil {
		t.Fatalf("a missing protocol header answered %d %+v", status, rpc.Error)
	}
	rpc, status = rpcCall(t, server.URL, "tools/list", nil, testProtocol, "https://evil.example")
	if status != http.StatusForbidden || rpc.Error == nil {
		t.Fatalf("a non-loopback origin answered %d %+v", status, rpc.Error)
	}
}

func TestMCPListStateAndInstances(t *testing.T) {
	root, live := newRoot(t)
	leaf := makeLeaf(t, root, "project", "01", "project-00000001")
	storageRoot := t.TempDir()
	stateDir := filepath.Join(storageRoot, "project", "1", "state")
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	writeRow(t, filepath.Join(leaf, "@session"), sessionRow(leaf, "project-00000001", "instance-1", "planning-3", "owner/project#1", "/state/ready.json", now))
	writeLocalRow(t, stateDir, "liveness.json", livenessRow("instance-1", "stalled", 21*time.Minute, now))
	writeLocalRow(t, stateDir, "supervision.json", supervisionRow("instance-1", true, now))
	link(t, live, "project-00000001", leaf)

	controller := testControllerWithStorage(t, root, storageRoot, &now, &fakeSteer{}, &fakeRegistry{}, time.Second)
	if err := controller.monitor.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(testHandler(t, controller, nil))
	defer server.Close()

	result := toolCall(t, server.URL, "list_state", map[string]any{})
	if result.IsError {
		t.Fatalf("list_state is an error: %+v", result)
	}
	var state StateSnapshot
	if err := json.Unmarshal(result.StructuredContent, &state); err != nil {
		t.Fatal(err)
	}
	if len(state.Instances) != 1 || state.Instances[0].LiveKey != "project-00000001" ||
		state.Instances[0].Verdict != "stalled" || state.Instances[0].StateSource != "local" ||
		state.Instances[0].StateDir != stateDir {
		t.Fatalf("state = %+v", state)
	}
	stateText := result.Content[0].Text
	for _, want := range []string{
		"storage root: " + storageRoot,
		"issue: owner/project#1",
		"step: planning-3",
		"verdict: stalled (thinking)",
		"klipspringer: pid 4242",
		"opencode: pid 4242 (session ses_fixture)",
		"state: local (" + stateDir + ")",
	} {
		if !strings.Contains(stateText, want) {
			t.Fatalf("list_state text lacks %q:\n%s", want, stateText)
		}
	}

	result = toolCall(t, server.URL, "list_instances", map[string]any{})
	var list struct {
		Instances []InstanceState `json:"instances"`
	}
	if err := json.Unmarshal(result.StructuredContent, &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Instances) != 1 || list.Instances[0].Instance != "instance-1" || list.Instances[0].Verdict != "stalled" {
		t.Fatalf("instances = %+v", list.Instances)
	}
	text := result.Content[0].Text
	for _, want := range []string{
		"issue: owner/project#1",
		"step: planning-3",
		"verdict: stalled (thinking)",
		"klipspringer: pid 4242",
		"opencode: pid 4242 (session ses_fixture)",
		"state: local (" + stateDir + ")",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("list_instances text lacks %q:\n%s", want, text)
		}
	}
}

func TestMCPStopByLiveKey(t *testing.T) {
	root, live := newRoot(t)
	leaf := makeLeaf(t, root, "project", "01", "project-00000001")
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	readyFile := filepath.Join(t.TempDir(), "ready.json")
	envelope := writeEnvelope(t, root, leaf, readyFile)
	klipspringer := fakeKlipspringer(t)

	command := exec.Command(klipspringer, "run", "--run-config", envelope)
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = command.Process.Kill()
		_ = command.Wait()
	})
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(readyFile); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("fake instance did not become ready")
		}
		time.Sleep(20 * time.Millisecond)
	}
	writeRow(t, filepath.Join(leaf, "@session"), sessionRow(leaf, "project-00000001", "instance-1", "planning-3", "owner/project#1", readyFile, now))
	writeRow(t, filepath.Join(leaf, "@liveness"), livenessRow("instance-1", "working", time.Second, now))
	writeRow(t, filepath.Join(leaf, "@supervision"), supervisionRow("instance-1", true, now))
	link(t, live, "project-00000001", leaf)

	registry := &fakeRegistry{}
	controller := testController(t, root, &now, &fakeSteer{}, registry, 3*time.Second)
	if err := controller.monitor.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(testHandler(t, controller, nil))
	defer server.Close()

	result := toolCall(t, server.URL, "stop_instances", map[string]any{"live_keys": []string{"project-00000001"}})
	var stops struct {
		Results []StopResult `json:"results"`
	}
	if err := json.Unmarshal(result.StructuredContent, &stops); err != nil {
		t.Fatal(err)
	}
	if len(stops.Results) != 1 || stops.Results[0].Outcome != "stopped" {
		t.Fatalf("stop result = %+v", stops.Results)
	}
	if len(registry.rows) < 2 || registry.rows[0].Action != "stop-issued" || registry.rows[len(registry.rows)-1].Action != "stop-succeeded" {
		t.Fatalf("stop rows = %+v", registry.rows)
	}
}

func fakeHartebeest(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "hartebeest")
	body := "#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$ARGS_FILE\"\ntrap 'exit 0' INT TERM\nwhile true; do sleep 0.2; done\n"
	if err := os.WriteFile(path, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

func writeHartebeestRun(t *testing.T, leaf string) string {
	t.Helper()
	runDir := t.TempDir()
	record := map[string]any{
		"version": 2, "project": "project", "issue": 1,
		"ref": "owner/project#1", "leaf": leaf,
	}
	body, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(runDir, "registry-leaf.json"), append(body, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	writeRow(t, filepath.Join(runDir, "journal.jsonl"), map[string]any{
		"version": 1, "runId": "run-1", "stepId": "implemented-1",
		"state": "implemented", "agent": "agent-implementation", "outcome": "completed",
	})
	return runDir
}

func TestMCPStartHartebeestAndStopRuns(t *testing.T) {
	root, _ := newRoot(t)
	leaf := makeLeaf(t, root, "project", "01", "project-00000001")
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	runDir := writeHartebeestRun(t, leaf)
	argsPath := filepath.Join(t.TempDir(), "args.txt")
	t.Setenv("ARGS_FILE", argsPath)
	hartebeest := fakeHartebeest(t)
	registry := &fakeRegistry{}
	controller := testController(t, root, &now, &fakeSteer{}, registry, 3*time.Second)
	hb := NewHartebeestController(controller.monitor, registry, hartebeest, "eland-host", "eland/run", 2*time.Second, 3*time.Second, nil)
	server := httptest.NewServer(testHandler(t, controller, hb))
	defer server.Close()

	result := toolCall(t, server.URL, "start_instance", map[string]any{"run": runDir})
	if result.IsError {
		t.Fatalf("start_instance = %+v", result)
	}
	var started HartebeestResult
	if err := json.Unmarshal(result.StructuredContent, &started); err != nil {
		t.Fatal(err)
	}
	if started.PID <= 0 || started.Mode != "resume" || started.Run != runDir || started.Issue != "owner/project#1" || started.Leaf != leaf {
		t.Fatalf("started = %+v", started)
	}
	args, err := os.ReadFile(argsPath)
	if err != nil {
		t.Fatal(err)
	}
	want := "resume\n--run\n" + runDir + "\n--accept\nevidence\n"
	if string(args) != want {
		t.Fatalf("args = %q, want %q", args, want)
	}
	if len(registry.rows) != 1 || registry.rows[0].Action != "start-issued" {
		t.Fatalf("start rows = %+v", registry.rows)
	}

	stateResult := toolCall(t, server.URL, "list_state", map[string]any{})
	var state StateSnapshot
	if err := json.Unmarshal(stateResult.StructuredContent, &state); err != nil {
		t.Fatal(err)
	}
	if len(state.Hartebeest) != 1 || state.Hartebeest[0].Status != "running" || state.Hartebeest[0].Step != "implemented-1" {
		t.Fatalf("state = %+v", state.Hartebeest)
	}

	stopped := toolCall(t, server.URL, "stop_runs", map[string]any{"all": true, "force": true})
	var stops struct {
		Results []HartebeestStopResult `json:"results"`
	}
	if err := json.Unmarshal(stopped.StructuredContent, &stops); err != nil {
		t.Fatal(err)
	}
	if len(stops.Results) != 1 || stops.Results[0].Outcome != "stopped" {
		t.Fatalf("stop results = %+v", stops.Results)
	}
	seen := map[string]bool{}
	for _, row := range registry.rows {
		seen[row.Action] = true
	}
	for _, action := range []string{"start-issued", "stop-issued", "stop-succeeded"} {
		if !seen[action] {
			t.Fatalf("missing %s in %+v", action, registry.rows)
		}
	}
}

func TestMCPStartHartebeestFailureIsRecorded(t *testing.T) {
	root, _ := newRoot(t)
	leaf := makeLeaf(t, root, "project", "01", "project-00000001")
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	runDir := writeHartebeestRun(t, leaf)
	failing := filepath.Join(t.TempDir(), "hartebeest")
	if err := os.WriteFile(failing, []byte("#!/bin/sh\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	registry := &fakeRegistry{}
	controller := testController(t, root, &now, &fakeSteer{}, registry, time.Second)
	hb := NewHartebeestController(controller.monitor, registry, failing, "eland-host", "eland/run", 2*time.Second, time.Second, nil)
	server := httptest.NewServer(testHandler(t, controller, hb))
	defer server.Close()

	result := toolCall(t, server.URL, "start_instance", map[string]any{"run": runDir})
	if !result.IsError {
		t.Fatalf("a failed start was reported as success: %+v", result)
	}
	if len(registry.rows) != 1 || registry.rows[0].Action != "start-failed" {
		t.Fatalf("start failure rows = %+v", registry.rows)
	}
}

func TestMCPLaunchQueueTools(t *testing.T) {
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
	for _, name := range []string{"list_queue", "enqueue_run", "enqueue_route", "answer_queue_entry", "depend_queue_entry", "cancel_queue_entry"} {
		if !names[name] {
			t.Fatalf("tools/list is missing %s", name)
		}
	}

	route := writeLaunchRoute(t, filepath.Join(t.TempDir(), "route.json"), "planned", []string{"delivered"}, nil)
	result := toolCall(t, server.URL, "enqueue_route", map[string]any{"route": route, "requiredResources": []string{"build:global"}})
	if result.IsError {
		t.Fatalf("enqueue_route = %+v", result)
	}
	var entry LaunchEntry
	if err := json.Unmarshal(result.StructuredContent, &entry); err != nil {
		t.Fatal(err)
	}
	if entry.Ticket == 0 || entry.Status != LaunchStatusQueued || entry.RequiredResources[0] != "build:global" {
		t.Fatalf("entry = %+v", entry)
	}

	result = toolCall(t, server.URL, "list_queue", map[string]any{})
	var queueStatus LaunchQueueStatus
	if err := json.Unmarshal(result.StructuredContent, &queueStatus); err != nil {
		t.Fatal(err)
	}
	if len(queueStatus.Entries) != 1 || queueStatus.Entries[0].Ticket != entry.Ticket {
		t.Fatalf("queue = %+v", queueStatus)
	}

	result = toolCall(t, server.URL, "cancel_queue_entry", map[string]any{
		"ticket": entry.Ticket, "actor": "human:test", "reason": "test cancellation",
	})
	if result.IsError {
		t.Fatalf("cancel = %+v", result)
	}
	result = toolCall(t, server.URL, "list_queue", map[string]any{})
	if err := json.Unmarshal(result.StructuredContent, &queueStatus); err != nil {
		t.Fatal(err)
	}
	if len(queueStatus.Entries) != 1 || queueStatus.Entries[0].Status != LaunchStatusTerminal ||
		queueStatus.Entries[0].Terminal == nil || queueStatus.Entries[0].Terminal.Outcome != OutcomeCancelled {
		t.Fatalf("cancelled queue = %+v, want the settled ticket reported", queueStatus)
	}
}

func TestMCPStartInstanceQueuesAndListStateCarriesTheQueue(t *testing.T) {
	root, _ := newRoot(t)
	now := time.Date(2026, 12, 18, 18, 0, 0, 0, time.UTC)
	controller := testController(t, root, &now, &fakeSteer{}, &fakeRegistry{}, time.Second)
	queue, err := OpenLaunchQueue(root, t.TempDir(), func() time.Time { return now }, nil)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(testHandlerWithQueue(t, controller, nil, queue))
	defer server.Close()

	runDir := writeLaunchRun(t, t.TempDir(), "planned", []string{"delivered"}, nil)
	result := toolCall(t, server.URL, "start_instance", map[string]any{"run": runDir, "queue": true})
	if result.IsError {
		t.Fatalf("start_instance queue = %+v", result)
	}
	var entry LaunchEntry
	if err := json.Unmarshal(result.StructuredContent, &entry); err != nil {
		t.Fatal(err)
	}
	if entry.Kind != LaunchKindRun || entry.Path != runDir || entry.Ticket == 0 {
		t.Fatalf("entry = %+v", entry)
	}

	stateResult := toolCall(t, server.URL, "list_state", map[string]any{})
	var state StateSnapshot
	if err := json.Unmarshal(stateResult.StructuredContent, &state); err != nil {
		t.Fatal(err)
	}
	if state.LaunchQueue == nil || len(state.LaunchQueue.Entries) != 1 {
		t.Fatalf("state queue = %+v", state.LaunchQueue)
	}
}
