// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package eland

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func terminalQueue(t *testing.T) (*LaunchQueue, string) {
	t.Helper()
	storage := t.TempDir()
	registry := t.TempDir()
	q, err := OpenLaunchQueue(registry, storage, func() time.Time {
		return time.Date(2026, 12, 20, 21, 0, 0, 0, time.UTC)
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	q.entries[7] = LaunchEntry{Ticket: 7, Issue: "owner/project#7", Status: LaunchStatusTerminal,
		Terminal: &LaunchTerminal{Outcome: OutcomeDelivered, Delivered: true, DecidedAt: "2026-12-20T21:00:00Z"}}
	q.entries[8] = LaunchEntry{Ticket: 8, Issue: "owner/project#8", Status: LaunchStatusRunning}
	return q, storage
}

func TestTransferTerminalSkipsActiveAndRepeats(t *testing.T) {
	q, storage := terminalQueue(t)
	var transferred []uint64
	q.transfer = func(entry LaunchEntry) error {
		transferred = append(transferred, entry.Ticket)
		if !strings.HasPrefix(storage, "/") {
			t.Fatal("storage root is not absolute")
		}
		return nil
	}
	q.TransferTerminal()
	if len(transferred) != 1 || transferred[0] != 7 {
		t.Fatalf("transferred = %v, want ticket 7 only", transferred)
	}
	q.TransferTerminal()
	if len(transferred) != 1 {
		t.Fatalf("a successful transfer repeated: %v", transferred)
	}
}

func TestTransferTerminalRetriesAfterFailure(t *testing.T) {
	q, _ := terminalQueue(t)
	var calls int
	q.transfer = func(entry LaunchEntry) error {
		calls++
		if calls == 1 {
			return errors.New("socket unavailable")
		}
		return nil
	}
	q.TransferTerminal()
	q.TransferTerminal()
	if calls != 2 {
		t.Fatalf("transfer calls = %d, want a retry", calls)
	}
}

func TestSetTransferCommand(t *testing.T) {
	q, storage := terminalQueue(t)
	argsFile := filepath.Join(t.TempDir(), "args")
	script := filepath.Join(t.TempDir(), "sassaby")
	body := "#!/bin/sh\nprintf '%s\\n' \"$@\" > " + argsFile + "\n"
	if err := os.WriteFile(script, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
	q.SetTransfer(filepath.Join(t.TempDir(), "control.sock"), script)
	q.TransferTerminal()
	bodyBytes, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatal(err)
	}
	args := strings.Split(strings.TrimSpace(string(bodyBytes)), "\n")
	wantLog := filepath.Join(storage, "project", "7", "logs", "leases.jsonl")
	for _, want := range []string{"transfer", "--socket", "--where", ".ticket = 7", "--to", wantLog, "--mkdir", "--quiet", "_index/@pendingLeases"} {
		found := false
		for _, arg := range args {
			if arg == want {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("args = %q, missing %q", args, want)
		}
	}
}
