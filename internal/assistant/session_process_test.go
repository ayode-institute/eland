// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package assistant

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// fakeKlipspringer writes the ready document from the launch envelope, then
// waits for the session stop signal.
const fakeKlipspringer = `#!/bin/sh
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

func TestSessionStartsFakeKlipspringerAndConverts(t *testing.T) {
	dir := t.TempDir()
	agents := filepath.Join(dir, "agents.json")
	report := filepath.Join(dir, "report.json")
	role := filepath.Join(dir, "role.md")
	writeFile(t, agents, routingDocument())
	writeFile(t, report, `{"mode":"live","config_sha256":"x","diagnostics":[],"models":[{}],"providers":[{}]}`)
	writeFile(t, role, "You are the assistant.\n")
	fake := filepath.Join(dir, "klipspringer")
	writeFile(t, fake, fakeKlipspringer)
	if err := os.Chmod(fake, 0o700); err != nil {
		t.Fatal(err)
	}
	stepDir := filepath.Join(dir, "run", "steps", "implemented-1")
	launchPath := filepath.Join(stepDir, "launch.json")
	launch, _ := json.Marshal(map[string]any{"version": 1, "options": map[string]any{
		"config": "/c", "report": "/r", "projectDirectory": dir,
		"sassaby-root": "/s", "storage-root": "/st", "registry-leaf": "/s/leaf",
		"issue-ref": "o/p#1", "step": "implemented-1",
	}})
	writeFile(t, launchPath, string(launch))
	target := Target{Issue: "o/p#1", Ticket: 7, Step: "implemented-1",
		CorrelationID: "q-1", StepDir: stepDir, LaunchFile: launchPath}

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
			writer.WriteHeader(http.StatusOK)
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

	config := Config{Version: 1, Assistant: AssistantConfig{
		Enabled: true, Role: "oribi-assistant", Model: "deepseek/deepseek-v4.1-flash-1214",
		Effort: "high", Agents: agents, Report: report, RoleDocument: role,
		Access: "mirror", TurnTimeout: "2s", MaxTurns: 4, Klipspringer: fake,
	}}
	sessionDir := filepath.Join(dir, "assistant", "session-1")
	if err := os.MkdirAll(sessionDir, 0o700); err != nil {
		t.Fatal(err)
	}
	session, err := newSession(config, target, sessionDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := session.start(); err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	first, err := session.NextTurn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if first.Text != "Here are the options." || len(first.Options) != 1 || first.Options[0].Label != "Wait" {
		t.Fatalf("first turn = %+v", first)
	}
	if err := session.Steer(t.Context(), "Tell me more."); err != nil {
		t.Fatal(err)
	}
	second, err := session.NextTurn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if second.Text != "After the follow-up." || second.Options[0].Answer != "Go ahead" {
		t.Fatalf("second turn = %+v", second)
	}
	raw, err := os.ReadFile(filepath.Join(session.dir, "launch.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"agent-observer": true`) {
		t.Fatalf("launch lacks observer mode: %s", raw)
	}
}
