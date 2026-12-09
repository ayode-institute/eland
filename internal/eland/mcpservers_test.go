// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package eland

import (
	"encoding/json"
	"io"
	"log"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// fakeMCPServerScript is a server that answers the readiness probe on the
// --listen address Eland allocates, without needing a real MCP tool.
func fakeMCPServerScript(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "fake-mcp.sh")
	body := `#!/bin/sh
addr=""
while [ $# -gt 0 ]; do
  case "$1" in
    --listen) addr="$2"; shift 2 ;;
    *) shift ;;
  esac
done
exec python3 -m http.server "${addr##*:}" --bind 127.0.0.1
`
	if err := os.WriteFile(path, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

// Eland starts its own servers, publishes their addresses and health, and
// stops every process group it started when it exits.
func TestMCPServersStartPublishAndStop(t *testing.T) {
	script := fakeMCPServerScript(t)
	leaf := t.TempDir()
	configPath := filepath.Join(t.TempDir(), "mcp.json")
	config := MCPServersConfig{Servers: []MCPServerSpec{{
		Name: "ops-console", Command: []string{script}, Silo: "development",
	}}}
	data, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(configPath, data, 0o600); err != nil {
		t.Fatal(err)
	}
	logger := log.New(io.Discard, "", 0)
	servers, err := StartMCPServers(configPath, "testhost", logger)
	if err != nil {
		t.Fatal(err)
	}
	if err = servers.PublishTo(leaf); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(leaf, "@mcp"))
	if err != nil {
		t.Fatal(err)
	}
	var registry MCPRegistry
	if err = json.Unmarshal(raw, &registry); err != nil {
		t.Fatal(err)
	}
	if registry.Version != 1 || len(registry.Servers) != 1 {
		t.Fatalf("registry = %+v", registry)
	}
	entry := registry.Servers[0]
	if entry.Name != "ops-console" || entry.Transport != "http" || entry.Health != "ready" ||
		entry.Silo != "development" || entry.URL == "" || entry.PID <= 0 {
		t.Fatalf("entry = %+v", entry)
	}
	servers.check(t.Context())
	servers.Stop()
	if err = syscall.Kill(entry.PID, 0); err == nil {
		t.Fatalf("server pid %d survived Stop", entry.PID)
	}
	if _, err = os.Stat(filepath.Join(leaf, "@mcp")); !os.IsNotExist(err) {
		t.Fatalf("registry survived Stop: %v", err)
	}
}

// A server that never becomes ready is a startup failure, not a silent run
// without tools.
func TestMCPServersRefuseAnUnreadyServer(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "mcp.json")
	config := MCPServersConfig{Servers: []MCPServerSpec{{
		Name: "broken", Command: []string{"/bin/sh", "-c", "sleep 60"},
	}}}
	data, _ := json.Marshal(config)
	if err := os.WriteFile(configPath, data, 0o600); err != nil {
		t.Fatal(err)
	}
	previous := mcpReadyTimeout
	mcpReadyTimeout = 2 * time.Second
	t.Cleanup(func() { mcpReadyTimeout = previous })
	done := make(chan error, 1)
	go func() {
		_, err := StartMCPServers(configPath, "testhost", log.New(io.Discard, "", 0))
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("an unready server was accepted")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("an unready server did not fail within the readiness bound")
	}
}
