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
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// mountSassaby mounts a disposable real mount. The integration is opt-in for the
// same reason the other repositories' mount tests are: it needs FUSE.
func mountSassaby(t *testing.T) string {
	t.Helper()
	if os.Getenv("ELAND_FUSE_TEST") != "1" {
		t.Skip("requires disposable real Sassaby mount")
	}
	binary := os.Getenv("SASSABY")
	if !filepath.IsAbs(binary) {
		t.Fatal("absolute Sassaby binary required")
	}
	if _, err := exec.LookPath("fusermount3"); err != nil {
		t.Fatal("fusermount3 is required")
	}
	mount, backing := t.TempDir(), t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	command := exec.CommandContext(ctx, binary, "mount", mount, "--source", backing)
	var stderr bytes.Buffer
	command.Stderr = &stderr
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- command.Wait() }()
	attached := false
	detach := func() {
		if attached {
			if output, err := exec.Command("fusermount3", "-u", "-z", mount).CombinedOutput(); err != nil {
				t.Fatalf("unmount: %v %s", err, output)
			}
			attached = false
		}
	}
	t.Cleanup(func() {
		detach()
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("mount did not stop")
		}
	})
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		var stat syscall.Statfs_t
		if syscall.Statfs(mount, &stat) == nil && stat.Type == 0x65735546 {
			attached = true
			return mount
		}
		select {
		case err := <-done:
			t.Fatalf("mount exited %v %s", err, stderr.String())
		default:
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("mount not ready")
	return ""
}

// A real mount proves the _live symlink, the leaf reads and the [_count] append
// on the filesystem that actually serves them.
func TestRealMountPublishesIntervention(t *testing.T) {
	root := mountSassaby(t)
	leaf := filepath.Join(root, "project", "00", "00", "00", "01", "project-00000001")
	if err := os.MkdirAll(leaf, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "_live"), 0o700); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	writeRow(t, filepath.Join(leaf, "@session"), sessionRow(leaf, "project-00000001", "instance-1", "planning-3", "owner/project#1", "/state/ready.json", now))
	writeRow(t, filepath.Join(leaf, "@liveness"), livenessRow("instance-1", "stalled", 21*time.Minute, now))
	writeRow(t, filepath.Join(leaf, "@supervision"), supervisionRow("instance-1", true, now))
	if err := os.Symlink("../project/00/00/00/01/project-00000001", filepath.Join(root, "_live", "project-00000001")); err != nil {
		t.Fatal(err)
	}

	monitor, err := New(Config{
		Root: root, Interval: time.Second, StaleAfter: time.Hour, Cooldown: 10 * time.Minute,
		Steer: &fakeSteer{}, Registry: SassabyRegistry{}, Clock: time.Now,
		Host: "eland-host", Run: "eland/run",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := monitor.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(filepath.Join(leaf, "@interventions"))
	if err != nil {
		t.Fatal(err)
	}
	lines := bytes.Split(body, []byte{'\n'})
	for _, line := range lines {
		if len(bytes.TrimSpace(line)) == 0 || bytes.Contains(line, []byte(`"_metadata"`)) {
			continue
		}
		var row InterventionRow
		if err := json.Unmarshal(line, &row); err != nil {
			t.Fatalf("row is not JSON: %v: %s", err, line)
		}
		if row.Action != "wake-issued" || row.Instance != "instance-1" {
			t.Fatalf("row = %+v", row)
		}
		return
	}
	t.Fatal("no intervention row was appended")
}
