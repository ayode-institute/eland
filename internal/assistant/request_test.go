// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package assistant

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func TestBuildOptionsCopiesAccessAndIsolatesRuntime(t *testing.T) {
	dir := t.TempDir()
	agents := filepath.Join(dir, "agents.json")
	report := filepath.Join(dir, "report.json")
	writeFile(t, agents, routingDocument())
	writeFile(t, report, `{"mode":"live","config_sha256":"x","diagnostics":[],"models":[{}],"providers":[{}]}`)
	stepDir := filepath.Join(dir, "run", "steps", "implemented-1")
	launch := filepath.Join(stepDir, "launch.json")
	envelope := map[string]any{"version": 1, "options": map[string]any{
		"config": "/request/agents.json", "report": "/request/report.json",
		"projectDirectory": dir, "sassaby-root": "/sassaby", "storage-root": "/storage",
		"registry-leaf": "/sassaby/leaf", "issue-ref": "o/p#1", "tmpdir-root": "/tmp",
		"permissions": "/permissions.json", "mcp-worktree": "/mcp.json",
		"child-environment": []string{"A=replace:/a"}, "capture-root": []string{"/capture"},
		"opencode": "/opencode", "blesbok": "/blesbok", "provider-id": "blesbok",
		"state-root": "/request/state", "ready-file": "/request/ready.json",
	}}
	raw, _ := json.Marshal(envelope)
	writeFile(t, launch, string(raw))
	target := Target{Issue: "o/p#1", Ticket: 7, Step: "implemented-1", CorrelationID: "q-1",
		StepDir: stepDir, LaunchFile: launch}
	config := Config{Version: 1, Assistant: AssistantConfig{
		Enabled: true, Role: "oribi-assistant", Model: "deepseek/deepseek-v4.1-flash-1214",
		Effort: "high", Agents: agents, Report: report, Access: "mirror", MaxTurns: 24,
	}}
	request, err := LoadRequest(target)
	if err != nil {
		t.Fatal(err)
	}
	assistantDir := filepath.Join(dir, "assistant")
	options, err := request.BuildOptions(config, target, assistantDir, filepath.Join(assistantDir, "instructions", "manifest.json"), filepath.Join(assistantDir, "prompt.txt"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"projectDirectory", "sassaby-root", "storage-root", "registry-leaf", "issue-ref", "permissions", "mcp-worktree", "child-environment", "capture-root", "opencode", "blesbok", "provider-id", "config", "report", "instructions", "state-root", "state-dir", "log-dir", "ready-file", "prompt-file", "step", "parent-pid", "agent-observer"} {
		if _, ok := options[want]; !ok {
			t.Fatalf("options lack %q: %+v", want, options)
		}
	}
	if options["state-root"] == "/request/state" || options["ready-file"] == "/request/ready.json" {
		t.Fatalf("requesting state paths were copied: %+v", options)
	}
	if !strings.HasPrefix(options["ready-file"].(string), assistantDir) ||
		!strings.HasPrefix(options["state-root"].(string), assistantDir) ||
		!strings.HasPrefix(options["prompt-file"].(string), assistantDir) {
		t.Fatalf("assistant paths are not isolated: %+v", options)
	}
	if options["config"] != agents || options["report"] != report {
		t.Fatalf("dedicated routing pair not used: %+v", options)
	}
	if options["step"] == "implemented-1" {
		t.Fatalf("assistant reuses the requesting step: %+v", options)
	}
}

func TestLoadRequestRefusesAnIssueMismatch(t *testing.T) {
	dir := t.TempDir()
	launch := filepath.Join(dir, "launch.json")
	writeFile(t, launch, `{"version":1,"options":{"config":"/c","report":"/r","projectDirectory":"/p","sassaby-root":"/s","storage-root":"/st","registry-leaf":"/s/l","issue-ref":"o/p#2","step":"s"}}`)
	target := Target{Issue: "o/p#1", LaunchFile: launch}
	if _, err := LoadRequest(target); err == nil || !strings.Contains(err.Error(), "names issue") {
		t.Fatalf("LoadRequest = %v, want the issue mismatch", err)
	}
}

func TestLoadRequestRefusesARelativeLaunch(t *testing.T) {
	target := Target{Issue: "o/p#1", LaunchFile: "relative/launch.json"}
	if _, err := LoadRequest(target); err == nil || !strings.Contains(err.Error(), "absolute") {
		t.Fatalf("LoadRequest = %v, want the relative path refusal", err)
	}
}
