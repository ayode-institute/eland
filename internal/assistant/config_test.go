// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package assistant

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestLoadAssistantConfig(t *testing.T) {
	dir := t.TempDir()
	role := filepath.Join(dir, "assistant", "role.md")
	writeFile(t, role, "You are the assistant.\n")
	path := filepath.Join(dir, "config.json")
	writeFile(t, path, `{"version":1,"assistant":{"enabled":true,"role":"oribi-assistant","model":"example/model","effort":"high"}}`)
	config, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if !config.Assistant.Enabled || config.Assistant.Role != "oribi-assistant" ||
		config.Assistant.RoleDocument != role || config.Assistant.Access != "mirror" ||
		config.Assistant.TurnLimit().String() != "10m0s" || config.Assistant.MaxTurns != 24 {
		t.Fatalf("config = %+v", config.Assistant)
	}
}

func TestLoadAssistantConfigRefusesAnUnusableFile(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "assistant", "role.md"), "role\n")
	for _, tc := range []struct{ name, body, want string }{
		{"version", `{"version":2,"assistant":{"enabled":true,"model":"m"}}`, "version"},
		{"missing model", `{"version":1,"assistant":{"enabled":true}}`, "model"},
		{"access", `{"version":1,"assistant":{"enabled":true,"model":"m","access":"write"}}`, "access"},
		{"relative agents", `{"version":1,"assistant":{"enabled":true,"model":"m","agents":"a.json","report":"/r"}}`, "absolute"},
		{"partial pair", `{"version":1,"assistant":{"enabled":true,"model":"m","agents":"/a"}}`, "together"},
		{"unknown field", `{"version":1,"assistant":{"enabled":true,"model":"m"},"legacy":true}`, "unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(dir, "bad.json")
			writeFile(t, path, tc.body)
			if _, err := Load(path); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Load = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestLoadAssistantConfigRequiresTheRoleDocument(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	writeFile(t, path, `{"version":1,"assistant":{"enabled":true,"model":"m","roleDocument":"/does/not/exist"}}`)
	if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "role document") {
		t.Fatalf("Load = %v, want the missing role document", err)
	}
}
