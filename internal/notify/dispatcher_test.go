// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package notify

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeDispatcherRoleConfig(t *testing.T, directory, body string) {
	t.Helper()
	if err := os.MkdirAll(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, "config.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestDefaultDispatcherRoleDirectoryAndLoad(t *testing.T) {
	xdg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdg)
	directory, err := DefaultDispatcherRoleDirectory()
	if err != nil {
		t.Fatal(err)
	}
	if directory != filepath.Join(xdg, "eland", "agent-dispatcher") {
		t.Fatalf("directory = %q", directory)
	}
	writeDispatcherRoleConfig(t, directory, `{"version":1,"role":"agent-dispatcher","specialAgent":"dispatcher","instructions":"instructions.md"}`)
	instructionsPath := filepath.Join(directory, "instructions.md")
	if err := os.WriteFile(instructionsPath, []byte("# Dispatcher\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	role, err := LoadDispatcherRole("")
	if err != nil {
		t.Fatalf("LoadDispatcherRole: %v", err)
	}
	if role.Version != DispatcherConfigVersion || role.Role != "agent-dispatcher" || role.SpecialAgent != DispatcherSpecialAgent ||
		role.Instructions != "instructions.md" || role.Directory != directory ||
		role.ConfigPath != filepath.Join(directory, "config.json") || role.InstructionsPath != instructionsPath {
		t.Fatalf("role = %+v", role)
	}
}

func TestLoadDispatcherRoleRefusesInvalidPackages(t *testing.T) {
	cases := []struct {
		name  string
		setup func(t *testing.T, directory string)
		want  string
	}{
		{"missing config", func(t *testing.T, directory string) {
			if err := os.MkdirAll(directory, 0o700); err != nil {
				t.Fatal(err)
			}
		}, "read dispatcher role config"},
		{"unknown field", func(t *testing.T, directory string) {
			writeDispatcherRoleConfig(t, directory, `{"version":1,"role":"agent-dispatcher","specialAgent":"dispatcher","instructions":"instructions.md","unknown":true}`)
		}, "decode dispatcher role config"},
		{"wrong version", func(t *testing.T, directory string) {
			writeDispatcherRoleConfig(t, directory, `{"version":2,"role":"agent-dispatcher","specialAgent":"dispatcher","instructions":"instructions.md"}`)
		}, "version must be 1"},
		{"missing role", func(t *testing.T, directory string) {
			writeDispatcherRoleConfig(t, directory, `{"version":1,"role":"","specialAgent":"dispatcher","instructions":"instructions.md"}`)
		}, "requires role"},
		{"wrong special agent", func(t *testing.T, directory string) {
			writeDispatcherRoleConfig(t, directory, `{"version":1,"role":"agent-dispatcher","specialAgent":"other","instructions":"instructions.md"}`)
		}, "must declare specialAgent"},
		{"absolute instructions", func(t *testing.T, directory string) {
			writeDispatcherRoleConfig(t, directory, `{"version":1,"role":"agent-dispatcher","specialAgent":"dispatcher","instructions":"/tmp/instructions.md"}`)
		}, "clean relative path"},
		{"traversal instructions", func(t *testing.T, directory string) {
			writeDispatcherRoleConfig(t, directory, `{"version":1,"role":"agent-dispatcher","specialAgent":"dispatcher","instructions":"../instructions.md"}`)
		}, "clean relative path"},
		{"missing instructions", func(t *testing.T, directory string) {
			writeDispatcherRoleConfig(t, directory, `{"version":1,"role":"agent-dispatcher","specialAgent":"dispatcher","instructions":"instructions.md"}`)
		}, "read dispatcher role instructions"},
		{"empty instructions", func(t *testing.T, directory string) {
			writeDispatcherRoleConfig(t, directory, `{"version":1,"role":"agent-dispatcher","specialAgent":"dispatcher","instructions":"instructions.md"}`)
			if err := os.WriteFile(filepath.Join(directory, "instructions.md"), nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}, "must not be empty"},
		{"directory instructions", func(t *testing.T, directory string) {
			writeDispatcherRoleConfig(t, directory, `{"version":1,"role":"agent-dispatcher","specialAgent":"dispatcher","instructions":"instructions.md"}`)
			if err := os.Mkdir(filepath.Join(directory, "instructions.md"), 0o700); err != nil {
				t.Fatal(err)
			}
		}, "regular file"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			directory := filepath.Join(t.TempDir(), "agent-dispatcher")
			test.setup(t, directory)
			if _, err := LoadDispatcherRole(directory); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("LoadDispatcherRole = %v, want %q", err, test.want)
			}
		})
	}
	if _, err := LoadDispatcherRole("relative/path"); err == nil || !strings.Contains(err.Error(), "clean absolute path") {
		t.Fatalf("relative directory = %v", err)
	}
}

func TestDispatcherDesignationEventTypeIsValid(t *testing.T) {
	event := Event{
		Version: EventVersion, EventID: "evt_designated", OccurredAt: "2026-12-29T16:00:00Z",
		Type: EventSessionDesignated, RequiresAction: true,
	}
	if err := event.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
}

func TestClearPendingRemovesOnlyPacketFiles(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "daemon-notification")
	now := time.Date(2026, 12, 29, 16, 0, 0, 0, time.UTC)
	writer := NewWriter(dir)
	writer.now = func() time.Time { return now }
	packet, err := writer.Write(Event{Version: EventVersion, EventID: "evt_pending", OccurredAt: now.Format(time.RFC3339Nano), Type: EventBlocked})
	if err != nil {
		t.Fatal(err)
	}
	hidden := filepath.Join(dir, ".temp.json")
	other := filepath.Join(dir, "note.txt")
	subdir := filepath.Join(dir, "kept.json")
	if err := os.WriteFile(hidden, []byte("hidden"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(other, []byte("other"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(subdir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := ClearPending(dir); err != nil {
		t.Fatalf("ClearPending: %v", err)
	}
	if _, err := os.Stat(packet); !os.IsNotExist(err) {
		t.Fatalf("pending packet survived: %v", err)
	}
	for _, kept := range []string{hidden, other, subdir} {
		if _, err := os.Stat(kept); err != nil {
			t.Fatalf("ClearPending removed %s: %v", kept, err)
		}
	}
	if err := ClearPending(filepath.Join(t.TempDir(), "missing")); err != nil {
		t.Fatalf("ClearPending missing directory: %v", err)
	}
}
