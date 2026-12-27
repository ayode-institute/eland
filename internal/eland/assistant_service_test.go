// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package eland

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ayode-institute/eland/internal/assistant"
)

const assistantFakeKlipspringer = `#!/bin/sh
launch=""
while [ "$#" -gt 0 ]; do
  case "$1" in
    --run-config) launch="$2"; shift 2 ;;
    *) shift ;;
  esac
done
python3 - "$launch" "$FAKE_READY_URL" "$FAKE_READY_SESSION" <<'PY'
import json, os, sys
launch = json.load(open(sys.argv[1]))
ready = launch["options"]["ready-file"]
json.dump({"url": sys.argv[2], "sessionID": sys.argv[3], "pid": os.getpid()}, open(ready, "w"))
PY
trap 'exit 0' TERM INT
while :; do sleep 1; done
`

func assistantRoutingDocument() string {
	return `{
  "providers": {
    "alpha": {"models": {"assistant-high": {"id": "deepseek/deepseek-v4.1-flash-1214", "context_window_tokens": 1048576, "parameters": {"reasoning": {"effort": "high"}}}}}
  },
  "agents": {
    "oribi-assistant": {"selection": "price", "choices": [
      {"provider": "alpha", "model": "assistant-high"}
    ]}
  }
}`
}

func writeAssistantConfig(t *testing.T, dir string, klipspringer string) assistant.Config {
	t.Helper()
	agents := filepath.Join(dir, "agents.json")
	report := filepath.Join(dir, "report.json")
	role := filepath.Join(dir, "role.md")
	writeFile := func(path, body string) {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	writeFile(agents, assistantRoutingDocument())
	writeFile(report, `{"mode":"live","config_sha256":"x","diagnostics":[],"models":[{}],"providers":[{}]}`)
	writeFile(role, "You are the assistant.\n")
	return assistant.Config{Version: 1, Assistant: assistant.AssistantConfig{
		Enabled: true, Role: "oribi-assistant", Model: "deepseek/deepseek-v4.1-flash-1214",
		Effort: "high", Agents: agents, Report: report, RoleDocument: role,
		Access: "mirror", TurnTimeout: "2s", MaxTurns: 4, Klipspringer: klipspringer,
	}}
}

func writeAssistantStep(t *testing.T, root, projectDir string) string {
	t.Helper()
	stepDir := filepath.Join(t.TempDir(), "run", "steps", "selected-1")
	if err := os.MkdirAll(stepDir, 0o700); err != nil {
		t.Fatal(err)
	}
	escalation := writeEscalation(t, stepDir, testEscalation)
	launch := map[string]any{"version": 1, "options": map[string]any{
		"config": "/c", "report": "/r", "projectDirectory": projectDir,
		"sassaby-root": root, "storage-root": t.TempDir(), "registry-leaf": "/s/leaf",
		"issue-ref": "owner/project#1", "step": "selected-1",
		"state-root": "/request/state", "ready-file": "/request/ready.json",
	}}
	raw, _ := json.Marshal(launch)
	if err := os.WriteFile(filepath.Join(stepDir, "launch.json"), append(raw, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stepDir, "question.json"), []byte(`{"version":1,"correlationId":"esc-1","text":"Which approach?"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return escalation
}

func TestAssistantServiceStartsOwnsAndStopsASession(t *testing.T) {
	storage := t.TempDir()
	root, _ := newRoot(t)
	_, clock := launchClock(t)
	queue := openTestQueue(t, storage, clock)
	route := writeLaunchRoute(t, filepath.Join(t.TempDir(), "route.json"), "planned", []string{"delivered"}, nil)
	entry := enqueueRouteForIssue(t, queue, route, "owner/project#1", nil)
	projectDir := t.TempDir()
	escalation := writeAssistantStep(t, root, projectDir)
	suspendForQuestion(t, queue, entry.Ticket, escalation)

	dir := t.TempDir()
	fake := filepath.Join(dir, "klipspringer")
	if err := os.WriteFile(fake, []byte(assistantFakeKlipspringer), 0o700); err != nil {
		t.Fatal(err)
	}
	config := writeAssistantConfig(t, dir, fake)

	var mu sync.Mutex
	stepped := false
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		user, password, ok := request.BasicAuth()
		if !ok || user != "opencode" || password == "" {
			writer.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch {
		case request.Method == http.MethodPost && strings.HasSuffix(request.URL.Path, "/prompt"):
			mu.Lock()
			stepped = true
			mu.Unlock()
			writer.Header().Set("Content-Type", "application/json")
			_, _ = writer.Write([]byte(`{"id":"msg_user"}`))
		case request.Method == http.MethodGet && strings.HasSuffix(request.URL.Path, "/message"):
			mu.Lock()
			next := stepped
			mu.Unlock()
			writer.Header().Set("Content-Type", "application/json")
			if next {
				_, _ = writer.Write([]byte(`{"data":[{"id":"msg_2","type":"assistant","finish":"stop","text":"{\"message\":\"After the follow-up.\",\"options\":[{\"label\":\"Go\",\"answer\":\"Go ahead\"}]}"}]}`))
			} else {
				_, _ = writer.Write([]byte(`{"data":[{"id":"msg_1","type":"assistant","finish":"stop","text":"{\"message\":\"Here are the options.\",\"options\":[{\"label\":\"Wait\",\"answer\":\"Wait\"}]}"}]}`))
			}
		default:
			writer.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	t.Setenv("FAKE_READY_URL", server.URL)
	t.Setenv("FAKE_READY_SESSION", "ses_1")

	registry := &fakeRegistry{}
	service, err := NewAssistantService(config, storage, queue, registry, nil, root, "eland-host", "eland/run", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()

	started, err := service.Start(entry.Ticket, "esc-1", "owner/project#1")
	if err != nil {
		t.Fatal(err)
	}
	if started.SessionID == "" || started.Ticket != entry.Ticket || started.Issue != "owner/project#1" {
		t.Fatalf("started = %+v", started)
	}
	status := waitAssistantMessages(t, service, started.SessionID, 1)
	if len(status.Messages) != 1 || status.Messages[0].Text != "Here are the options." ||
		len(status.Messages[0].Options) != 1 || status.Messages[0].Options[0].Label != "Wait" {
		t.Fatalf("first status = %+v", status)
	}
	if _, err := service.Send(started.SessionID, "Tell me more."); err != nil {
		t.Fatal(err)
	}
	status = waitAssistantMessages(t, service, started.SessionID, 2)
	if status.Messages[1].Text != "After the follow-up." || status.Messages[1].Options[0].Answer != "Go ahead" {
		t.Fatalf("second status = %+v", status)
	}
	if err := service.Select(started.SessionID, "Go", "Go ahead"); err != nil {
		t.Fatal(err)
	}
	stopped, err := service.Stop(started.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	if stopped.State != "stopped" {
		t.Fatalf("stopped = %+v", stopped)
	}

	sessionDir := filepath.Join(storage, "assistant", started.SessionID)
	launchRaw, err := os.ReadFile(filepath.Join(sessionDir, "launch.json"))
	if err != nil {
		t.Fatal(err)
	}
	launchText := string(launchRaw)
	if !strings.Contains(launchText, `"agent-observer": true`) || strings.Contains(launchText, "/request/state") {
		t.Fatalf("launch = %s", launchText)
	}
	conversation, err := os.ReadFile(filepath.Join(sessionDir, "conversation.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(conversation), `"role":"selection"`) {
		t.Fatalf("conversation = %s", conversation)
	}
	seen := map[string]bool{}
	for _, row := range registry.rows {
		seen[row.Action] = true
	}
	for _, want := range []string{"assistant-start", "assistant-send", "assistant-select", "assistant-stop"} {
		if !seen[want] {
			t.Fatalf("registry lacks %s: %+v", want, registry.rows)
		}
	}
}

func waitAssistantMessages(t *testing.T, service *AssistantService, sessionID string, count int) assistant.Status {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		status, err := service.Status(sessionID)
		if err != nil {
			t.Fatal(err)
		}
		if status.Error != "" {
			t.Fatalf("assistant error: %s", status.Error)
		}
		if len(status.Messages) >= count {
			return status
		}
		if time.Now().After(deadline) {
			t.Fatalf("assistant did not reach %d message(s): %+v", count, status)
		}
		time.Sleep(25 * time.Millisecond)
	}
}

func TestAssistantServiceRefusesABareDecisionAndBadCorrelation(t *testing.T) {
	storage := t.TempDir()
	_, clock := launchClock(t)
	queue := openTestQueue(t, storage, clock)
	route := writeLaunchRoute(t, filepath.Join(t.TempDir(), "route.json"), "planned", []string{"delivered"}, nil)
	entry := enqueueRouteForIssue(t, queue, route, "owner/project#1", nil)
	queue.MarkSuspended(entry.Ticket, 0, "disposition", StateKindHolding, LaunchSuspension{
		Reason: SuspensionDecision, Since: "2026-12-22T01:22:22Z", Finding: "route-cycle budget exhausted",
	})
	dir := t.TempDir()
	config := writeAssistantConfig(t, dir, filepath.Join(dir, "missing-klipspringer"))
	service, err := NewAssistantService(config, storage, queue, &fakeRegistry{}, nil, t.TempDir(), "host", "run", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	if _, err := service.Start(entry.Ticket, "", ""); err == nil || !strings.Contains(err.Error(), "not an answerable question") {
		t.Fatalf("bare decision = %v, want refusal", err)
	}

	escalation := writeAssistantStep(t, t.TempDir(), t.TempDir())
	queue.MarkSuspended(entry.Ticket, 0, "selected", StateKindWork, LaunchSuspension{
		Reason: SuspensionQuestion, Since: "2026-12-22T01:22:22Z", DecisionRef: escalation,
	})
	if _, err := service.Start(entry.Ticket, "other", "owner/project#1"); err == nil || !strings.Contains(err.Error(), "does not match") {
		t.Fatalf("correlation = %v, want refusal", err)
	}
	if _, err := service.Start(entry.Ticket, "", "owner/other#2"); err == nil || !strings.Contains(err.Error(), "belongs to issue") {
		t.Fatalf("issue = %v, want refusal", err)
	}
}

func TestMCPAssistantToolsUseTheService(t *testing.T) {
	root, _ := newRoot(t)
	now, clock := launchClock(t)
	controller := testController(t, root, now, &fakeSteer{}, &fakeRegistry{}, time.Second)
	storage := t.TempDir()
	queue := openTestQueue(t, storage, clock)
	dir := t.TempDir()
	config := writeAssistantConfig(t, dir, filepath.Join(dir, "klipspringer"))
	service, err := NewAssistantService(config, storage, queue, &fakeRegistry{}, nil, root, "host", "run", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	hb := NewHartebeestController(controller.monitor, &fakeRegistry{}, "/bin/true", "host", "run", time.Second, time.Second, nil)
	server := httptest.NewServer(NewMCPHandlerWithAssistant(controller, hb, queue, service))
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
	for _, name := range []string{"assistant_start", "assistant_send", "assistant_stop", "assistant_status", "assistant_select"} {
		if !names[name] {
			t.Fatalf("tools/list is missing %s", name)
		}
	}
	result := toolCall(t, server.URL, "assistant_start", map[string]any{"ticket": 1})
	if !result.IsError || !strings.Contains(result.Content[0].Text, "not suspended") && !strings.Contains(result.Content[0].Text, "no queue entry") {
		t.Fatalf("assistant_start for absent ticket = %+v", result)
	}
	result = toolCall(t, server.URL, "assistant_status", map[string]any{"session_id": "missing"})
	if !result.IsError || !strings.Contains(result.Content[0].Text, "no assistant session") {
		t.Fatalf("assistant_status = %+v", result)
	}
}
