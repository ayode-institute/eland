// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package eland

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type steerCall struct {
	Ready string
	Text  string
}

type fakeSteer struct {
	calls  []steerCall
	output string
	err    error
}

func (f *fakeSteer) Steer(_ context.Context, ready, text string) (string, error) {
	f.calls = append(f.calls, steerCall{Ready: ready, Text: text})
	return f.output, f.err
}

type fakeRegistry struct {
	leaf string
	rows []InterventionRow
}

func (f *fakeRegistry) Append(leaf string, row InterventionRow) error {
	f.leaf = leaf
	f.rows = append(f.rows, row)
	return nil
}

func newRoot(t *testing.T) (string, string) {
	t.Helper()
	root := t.TempDir()
	live := filepath.Join(root, "_live")
	if err := os.MkdirAll(live, 0o700); err != nil {
		t.Fatal(err)
	}
	return root, live
}

func makeLeaf(t *testing.T, root, project, shard, name string) string {
	t.Helper()
	leaf := filepath.Join(root, project, "00", "00", "00", shard, name)
	if err := os.MkdirAll(leaf, 0o700); err != nil {
		t.Fatal(err)
	}
	return leaf
}

func link(t *testing.T, live, key, leaf string) {
	t.Helper()
	rel, err := filepath.Rel(live, leaf)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(rel, filepath.Join(live, key)); err != nil {
		t.Fatal(err)
	}
}

func writeRow(t *testing.T, path string, row any) {
	t.Helper()
	encoded, err := json.Marshal(row)
	if err != nil {
		t.Fatal(err)
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.Write(append(encoded, '\n')); err != nil {
		file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
}

func sessionRow(leaf, liveKey, instance, step, issue, readyFile string, at time.Time) map[string]any {
	return map[string]any{
		"v": 1, "ts": at.UTC().Format(time.RFC3339Nano),
		"issue": issue, "run": "target/run", "host": "target-host",
		"step": step, "instance": instance, "agent": "agent-planning",
		"kind": "ready", "pid": 4242, "leaf": leaf,
		"readyFile": readyFile, "liveKey": liveKey, "liveLink": true,
	}
}

func livenessRow(instance, verdict string, idle time.Duration, at time.Time) map[string]any {
	return map[string]any{
		"v": 1, "ts": at.UTC().Format(time.RFC3339Nano),
		"issue": "owner/project#1", "run": "gateway/run", "host": "target-host",
		"step": "planning-3", "instance": instance, "agent": "agent-planning",
		"pid": 4242, "sessionId": "ses_fixture", "state": "thinking",
		"verdict": verdict, "progressSeq": 7,
		"lastProgressAt": at.Add(-idle).UTC().Format(time.RFC3339Nano),
		"idleMs":         idle.Milliseconds(),
	}
}

func supervisionRow(instance string, alive bool, at time.Time) map[string]any {
	return map[string]any{
		"v": 1, "ts": at.UTC().Format(time.RFC3339Nano),
		"issue": "owner/project#1", "run": "klipspringer/run", "host": "target-host",
		"step": "planning-3", "instance": instance, "agent": "agent-planning",
		"pid": 4242, "alive": alive, "lastJournalSeq": 12, "lastJournalAgeMs": 1200,
	}
}

func newMonitor(t *testing.T, root string, now *time.Time, steer Steerer, registry Registry, staleAfter time.Duration) *Monitor {
	t.Helper()
	return newMonitorWithStorage(t, root, "", now, steer, registry, staleAfter)
}

func newMonitorWithStorage(t *testing.T, root, storageRoot string, now *time.Time, steer Steerer, registry Registry, staleAfter time.Duration) *Monitor {
	t.Helper()
	if staleAfter == 0 {
		staleAfter = 40 * time.Second
	}
	monitor, err := New(Config{
		Root:        root,
		StorageRoot: storageRoot,
		Interval:    time.Second,
		StaleAfter:  staleAfter,
		Cooldown:    10 * time.Minute,
		Steer:       steer,
		Registry:    registry,
		Clock:       func() time.Time { return *now },
		Host:        "eland-host",
		Run:         "eland/run",
	})
	if err != nil {
		t.Fatal(err)
	}
	return monitor
}

func writeLocalRow(t *testing.T, dir, name string, row any) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(row)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), append(encoded, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestStalledInstanceIsWokenAndLogged(t *testing.T) {
	root, live := newRoot(t)
	leaf := makeLeaf(t, root, "project", "01", "project-00000001")
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	writeRow(t, filepath.Join(leaf, "@session"), sessionRow(leaf, "project-00000001", "instance-1", "planning-3", "owner/project#1", "/state/ready.json", now))
	writeRow(t, filepath.Join(leaf, "@liveness"), livenessRow("instance-1", "stalled", 21*time.Minute, now))
	writeRow(t, filepath.Join(leaf, "@supervision"), supervisionRow("instance-1", true, now))
	link(t, live, "project-00000001", leaf)

	steer := &fakeSteer{}
	registry := &fakeRegistry{}
	monitor := newMonitor(t, root, &now, steer, registry, time.Hour)
	if err := monitor.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(steer.calls) != 1 {
		t.Fatalf("steer calls = %d, want 1", len(steer.calls))
	}
	if steer.calls[0].Ready != "/state/ready.json" || !strings.Contains(steer.calls[0].Text, "planning-3") {
		t.Fatalf("steer call = %+v", steer.calls[0])
	}
	if len(registry.rows) != 1 {
		t.Fatalf("registry rows = %d, want 1", len(registry.rows))
	}
	row := registry.rows[0]
	if row.Action != "wake-issued" || row.Outcome != "issued" || row.Instance != "instance-1" || row.Step != "planning-3" {
		t.Fatalf("row = %+v", row)
	}
	if !strings.Contains(row.Message, "owner/project#1") || !strings.Contains(row.Message, "planning-3") || !strings.Contains(row.Message, "issued wake") {
		t.Fatalf("message = %q", row.Message)
	}
	if row.IdleMs != (21 * time.Minute).Milliseconds() {
		t.Fatalf("idleMs = %d", row.IdleMs)
	}
	if row.TargetRun != "klipspringer/run" || row.TargetPID != 4242 {
		t.Fatalf("target = %q %d", row.TargetRun, row.TargetPID)
	}

	// Inside the cooldown, the same stuck state does not wake again.
	now = now.Add(time.Minute)
	if err := monitor.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(steer.calls) != 1 || len(registry.rows) != 1 {
		t.Fatalf("cooldown repeated the wake: calls=%d rows=%d", len(steer.calls), len(registry.rows))
	}

	// After the cooldown, a fresh stalled row wakes again.
	now = now.Add(10 * time.Minute)
	writeRow(t, filepath.Join(leaf, "@liveness"), livenessRow("instance-1", "stalled", 31*time.Minute, now))
	writeRow(t, filepath.Join(leaf, "@supervision"), supervisionRow("instance-1", true, now))
	if err := monitor.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(steer.calls) != 2 || len(registry.rows) != 2 {
		t.Fatalf("cooldown did not expire: calls=%d rows=%d", len(steer.calls), len(registry.rows))
	}
}

func TestWorkingInstanceIsNotWoken(t *testing.T) {
	root, live := newRoot(t)
	leaf := makeLeaf(t, root, "project", "01", "project-00000001")
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	writeRow(t, filepath.Join(leaf, "@session"), sessionRow(leaf, "project-00000001", "instance-1", "planning-3", "owner/project#1", "/state/ready.json", now))
	writeRow(t, filepath.Join(leaf, "@liveness"), livenessRow("instance-1", "working", time.Second, now))
	writeRow(t, filepath.Join(leaf, "@supervision"), supervisionRow("instance-1", true, now))
	link(t, live, "project-00000001", leaf)

	steer := &fakeSteer{}
	registry := &fakeRegistry{}
	monitor := newMonitor(t, root, &now, steer, registry, time.Hour)
	if err := monitor.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(steer.calls) != 0 || len(registry.rows) != 0 {
		t.Fatalf("a working instance was acted on: calls=%d rows=%d", len(steer.calls), len(registry.rows))
	}
}

func TestWorkingHeartbeatWithStaleProgressIsClassifiedStalledAndWoken(t *testing.T) {
	root, live := newRoot(t)
	leaf := makeLeaf(t, root, "project", "01", "project-00000001")
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	writeRow(t, filepath.Join(leaf, "@session"), sessionRow(leaf, "project-00000001", "instance-1", "planning-3", "owner/project#1", "/state/ready.json", now))
	writeRow(t, filepath.Join(leaf, "@liveness"), livenessRow("instance-1", "working", 21*time.Minute, now))
	writeRow(t, filepath.Join(leaf, "@supervision"), supervisionRow("instance-1", true, now))
	link(t, live, "project-00000001", leaf)

	steer := &fakeSteer{}
	registry := &fakeRegistry{}
	monitor := newMonitor(t, root, &now, steer, registry, time.Hour)
	if err := monitor.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(steer.calls) != 1 || len(registry.rows) != 1 {
		t.Fatalf("stale progress was not acted on: calls=%d rows=%+v", len(steer.calls), registry.rows)
	}
	row := registry.rows[0]
	if row.Action != "wake-issued" || row.Verdict != string(Stalled) || row.IdleMs != (21*time.Minute).Milliseconds() {
		t.Fatalf("row = %+v", row)
	}
	if !strings.Contains(row.Message, "issued wake") || !strings.Contains(row.Message, "21m") {
		t.Fatalf("message = %q", row.Message)
	}
	snapshot := monitor.Snapshot()
	if len(snapshot.Instances) != 1 || snapshot.Instances[0].Verdict != string(Stalled) {
		t.Fatalf("snapshot = %+v", snapshot.Instances)
	}
}

func TestFreshProgressKeepsWorkingHeartbeatHealthy(t *testing.T) {
	root, live := newRoot(t)
	leaf := makeLeaf(t, root, "project", "01", "project-00000001")
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	writeRow(t, filepath.Join(leaf, "@session"), sessionRow(leaf, "project-00000001", "instance-1", "planning-3", "owner/project#1", "/state/ready.json", now))
	writeRow(t, filepath.Join(leaf, "@liveness"), livenessRow("instance-1", "working", time.Minute, now))
	writeRow(t, filepath.Join(leaf, "@supervision"), supervisionRow("instance-1", true, now))
	link(t, live, "project-00000001", leaf)

	steer := &fakeSteer{}
	registry := &fakeRegistry{}
	monitor := newMonitor(t, root, &now, steer, registry, time.Hour)
	if err := monitor.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(steer.calls) != 0 || len(registry.rows) != 0 {
		t.Fatalf("fresh progress was acted on: calls=%d rows=%+v", len(steer.calls), registry.rows)
	}
	snapshot := monitor.Snapshot()
	if len(snapshot.Instances) != 1 || snapshot.Instances[0].Verdict != string(Healthy) {
		t.Fatalf("snapshot = %+v", snapshot.Instances)
	}
}

func TestPausedOrDeadPrecedenceSurvivesStaleProgress(t *testing.T) {
	for _, tc := range []struct {
		name     string
		verdict  string
		alive    bool
		want     Verdict
		wantRows int
	}{
		{"paused", "paused", true, Paused, 0},
		{"supervisor dead", "working", false, Dead, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, live := newRoot(t)
			leaf := makeLeaf(t, root, "project", "01", "project-00000001")
			now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
			writeRow(t, filepath.Join(leaf, "@session"), sessionRow(leaf, "project-00000001", "instance-1", "planning-3", "owner/project#1", "/state/ready.json", now))
			writeRow(t, filepath.Join(leaf, "@liveness"), livenessRow("instance-1", tc.verdict, 21*time.Minute, now))
			writeRow(t, filepath.Join(leaf, "@supervision"), supervisionRow("instance-1", tc.alive, now))
			link(t, live, "project-00000001", leaf)

			steer := &fakeSteer{}
			registry := &fakeRegistry{}
			monitor := newMonitor(t, root, &now, steer, registry, time.Hour)
			if err := monitor.Scan(context.Background()); err != nil {
				t.Fatal(err)
			}
			if len(steer.calls) != 0 || len(registry.rows) != tc.wantRows {
				t.Fatalf("calls=%d rows=%+v, want rows=%d", len(steer.calls), registry.rows, tc.wantRows)
			}
			if snapshot := monitor.Snapshot(); len(snapshot.Instances) != 1 || snapshot.Instances[0].Verdict != string(tc.want) {
				t.Fatalf("snapshot = %+v, want %s", snapshot.Instances, tc.want)
			}
		})
	}
}

func TestProgressStaleAfterIsConfigurableAndFallsBackToIdleMs(t *testing.T) {
	root, live := newRoot(t)
	leaf := makeLeaf(t, root, "project", "01", "project-00000001")
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	writeRow(t, filepath.Join(leaf, "@session"), sessionRow(leaf, "project-00000001", "instance-1", "planning-3", "owner/project#1", "/state/ready.json", now))
	row := livenessRow("instance-1", "working", 6*time.Minute, now)
	delete(row, "lastProgressAt")
	writeRow(t, filepath.Join(leaf, "@liveness"), row)
	writeRow(t, filepath.Join(leaf, "@supervision"), supervisionRow("instance-1", true, now))
	link(t, live, "project-00000001", leaf)

	steer := &fakeSteer{}
	registry := &fakeRegistry{}
	monitor, err := New(Config{
		Root: root, StorageRoot: "", Interval: time.Second,
		StaleAfter: time.Hour, ProgressStaleAfter: 5 * time.Minute,
		Cooldown: 10 * time.Minute, Steer: steer, Registry: registry,
		Clock: func() time.Time { return now }, Host: "eland-host", Run: "eland/run",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := monitor.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(steer.calls) != 1 || len(registry.rows) != 1 || registry.rows[0].Verdict != string(Stalled) {
		t.Fatalf("configured threshold/fallback did not classify stalled: calls=%d rows=%+v", len(steer.calls), registry.rows)
	}
}

func TestDeadInstanceIsLoggedNotWoken(t *testing.T) {
	root, live := newRoot(t)
	leaf := makeLeaf(t, root, "project", "01", "project-00000001")
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	writeRow(t, filepath.Join(leaf, "@session"), sessionRow(leaf, "project-00000001", "instance-1", "planning-3", "owner/project#1", "/state/ready.json", now))
	writeRow(t, filepath.Join(leaf, "@liveness"), livenessRow("instance-1", "working", time.Second, now))
	writeRow(t, filepath.Join(leaf, "@supervision"), supervisionRow("instance-1", false, now))
	link(t, live, "project-00000001", leaf)

	steer := &fakeSteer{}
	registry := &fakeRegistry{}
	monitor := newMonitor(t, root, &now, steer, registry, time.Hour)
	if err := monitor.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(steer.calls) != 0 {
		t.Fatalf("a dead instance was woken: %+v", steer.calls)
	}
	if len(registry.rows) != 1 || registry.rows[0].Action != "dead" {
		t.Fatalf("rows = %+v", registry.rows)
	}
	if !strings.Contains(registry.rows[0].Message, "is dead") {
		t.Fatalf("message = %q", registry.rows[0].Message)
	}
}

func TestStaleLivenessIsUnobservable(t *testing.T) {
	root, live := newRoot(t)
	leaf := makeLeaf(t, root, "project", "01", "project-00000001")
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	writeRow(t, filepath.Join(leaf, "@session"), sessionRow(leaf, "project-00000001", "instance-1", "planning-3", "owner/project#1", "/state/ready.json", now))
	writeRow(t, filepath.Join(leaf, "@liveness"), livenessRow("instance-1", "stalled", time.Minute, now.Add(-2*time.Minute)))
	writeRow(t, filepath.Join(leaf, "@supervision"), supervisionRow("instance-1", true, now))
	link(t, live, "project-00000001", leaf)

	steer := &fakeSteer{}
	registry := &fakeRegistry{}
	monitor := newMonitor(t, root, &now, steer, registry, 40*time.Second)
	if err := monitor.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(steer.calls) != 0 {
		t.Fatalf("an unobservable instance was woken: %+v", steer.calls)
	}
	if len(registry.rows) != 1 || registry.rows[0].Action != "unobservable" {
		t.Fatalf("rows = %+v", registry.rows)
	}
	if err := monitor.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(registry.rows) != 1 {
		t.Fatalf("unobservable state was logged repeatedly: %d", len(registry.rows))
	}
}

func TestObserverRowsAreSelectedByLiveKey(t *testing.T) {
	root, live := newRoot(t)
	leaf := makeLeaf(t, root, "project", "01", "project-00000001")
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	writeRow(t, filepath.Join(leaf, "@session"), sessionRow(leaf, "project-00000001", "worker-instance", "planning-3", "owner/project#1", "/state/worker-ready.json", now))
	writeRow(t, filepath.Join(leaf, "@session"), sessionRow(leaf, "project-00000001-observer-abc", "observer-instance", "plan-review-1", "owner/project#1", "/state/observer-ready.json", now))
	writeRow(t, filepath.Join(leaf, "@liveness"), livenessRow("worker-instance", "stalled", 21*time.Minute, now))
	writeRow(t, filepath.Join(leaf, "@liveness"), livenessRow("observer-instance", "working", time.Second, now))
	writeRow(t, filepath.Join(leaf, "@supervision"), supervisionRow("worker-instance", true, now))
	writeRow(t, filepath.Join(leaf, "@supervision"), supervisionRow("observer-instance", true, now))
	link(t, live, "project-00000001", leaf)
	link(t, live, "project-00000001-observer-abc", leaf)

	steer := &fakeSteer{}
	registry := &fakeRegistry{}
	monitor := newMonitor(t, root, &now, steer, registry, time.Hour)
	if err := monitor.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(steer.calls) != 1 {
		t.Fatalf("steer calls = %d, want only the worker", len(steer.calls))
	}
	if steer.calls[0].Ready != "/state/worker-ready.json" || !strings.Contains(steer.calls[0].Text, "planning-3") {
		t.Fatalf("steered the wrong instance: %+v", steer.calls[0])
	}
	if len(registry.rows) != 1 || registry.rows[0].Instance != "worker-instance" {
		t.Fatalf("rows = %+v", registry.rows)
	}
}

func TestRecoveredInstanceIsLogged(t *testing.T) {
	root, live := newRoot(t)
	leaf := makeLeaf(t, root, "project", "01", "project-00000001")
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	writeRow(t, filepath.Join(leaf, "@session"), sessionRow(leaf, "project-00000001", "instance-1", "planning-3", "owner/project#1", "/state/ready.json", now))
	writeRow(t, filepath.Join(leaf, "@liveness"), livenessRow("instance-1", "stalled", 21*time.Minute, now))
	writeRow(t, filepath.Join(leaf, "@supervision"), supervisionRow("instance-1", true, now))
	link(t, live, "project-00000001", leaf)

	steer := &fakeSteer{}
	registry := &fakeRegistry{}
	monitor := newMonitor(t, root, &now, steer, registry, time.Hour)
	if err := monitor.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Minute)
	writeRow(t, filepath.Join(leaf, "@liveness"), livenessRow("instance-1", "working", time.Second, now))
	writeRow(t, filepath.Join(leaf, "@supervision"), supervisionRow("instance-1", true, now))
	if err := monitor.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(steer.calls) != 1 {
		t.Fatalf("steer calls = %d", len(steer.calls))
	}
	if len(registry.rows) != 2 || registry.rows[1].Action != "recovered" {
		t.Fatalf("rows = %+v", registry.rows)
	}
	if !strings.Contains(registry.rows[1].Message, "recovered") {
		t.Fatalf("message = %q", registry.rows[1].Message)
	}
}

func TestRestartRespectsCooldown(t *testing.T) {
	root, live := newRoot(t)
	leaf := makeLeaf(t, root, "project", "01", "project-00000001")
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	writeRow(t, filepath.Join(leaf, "@session"), sessionRow(leaf, "project-00000001", "instance-1", "planning-3", "owner/project#1", "/state/ready.json", now))
	writeRow(t, filepath.Join(leaf, "@liveness"), livenessRow("instance-1", "stalled", 21*time.Minute, now))
	writeRow(t, filepath.Join(leaf, "@supervision"), supervisionRow("instance-1", true, now))
	link(t, live, "project-00000001", leaf)

	steer := &fakeSteer{}
	registry := &fakeRegistry{}
	first := newMonitor(t, root, &now, steer, registry, time.Hour)
	if err := first.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(steer.calls) != 1 {
		t.Fatalf("first scan calls = %d", len(steer.calls))
	}
	// The test registry is in memory; put the row where a restarted daemon reads it.
	writeRow(t, filepath.Join(leaf, "@interventions"), registry.rows[0])

	now = now.Add(time.Minute)
	secondSteer := &fakeSteer{}
	second := newMonitor(t, root, &now, secondSteer, &fakeRegistry{}, time.Hour)
	if err := second.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(secondSteer.calls) != 0 {
		t.Fatalf("a restart re-woke inside the cooldown: %+v", secondSteer.calls)
	}
}

func TestLocalStateIsPreferredToLegacyRows(t *testing.T) {
	root, live := newRoot(t)
	leaf := makeLeaf(t, root, "project", "01", "project-00000001")
	stateDir := filepath.Join(t.TempDir(), "state")
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	session := sessionRow(leaf, "project-00000001", "instance-1", "planning-3", "owner/project#1", "/state/ready.json", now)
	session["storage"] = map[string]any{"stateDir": stateDir}
	writeRow(t, filepath.Join(leaf, "@session"), session)
	writeRow(t, filepath.Join(leaf, "@liveness"), livenessRow("instance-1", "stalled", 21*time.Minute, now))
	writeRow(t, filepath.Join(leaf, "@supervision"), supervisionRow("instance-1", true, now))
	writeLocalRow(t, stateDir, "liveness.json", livenessRow("instance-1", "working", time.Second, now))
	writeLocalRow(t, stateDir, "supervision.json", supervisionRow("instance-1", true, now))
	link(t, live, "project-00000001", leaf)

	steer := &fakeSteer{}
	registry := &fakeRegistry{}
	monitor := newMonitorWithStorage(t, root, t.TempDir(), &now, steer, registry, time.Hour)
	if err := monitor.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(steer.calls) != 0 || len(registry.rows) != 0 {
		t.Fatalf("the legacy stalled row overrode local working state: calls=%d rows=%+v", len(steer.calls), registry.rows)
	}

	now = now.Add(time.Minute)
	writeLocalRow(t, stateDir, "liveness.json", livenessRow("instance-1", "stalled", 5*time.Minute, now))
	writeLocalRow(t, stateDir, "supervision.json", supervisionRow("instance-1", true, now))
	if err := monitor.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(steer.calls) != 1 || len(registry.rows) != 1 || registry.rows[0].Action != "wake-issued" {
		t.Fatalf("local stalled state was not woken: calls=%d rows=%+v", len(steer.calls), registry.rows)
	}
	snapshot := monitor.Snapshot()
	if len(snapshot.Instances) != 1 || snapshot.Instances[0].StateSource != "local" || snapshot.Instances[0].StateDir != stateDir {
		t.Fatalf("snapshot state source = %+v", snapshot.Instances)
	}
}

func TestLocalSupervisionDeadBeatsLegacyAlive(t *testing.T) {
	root, live := newRoot(t)
	leaf := makeLeaf(t, root, "project", "01", "project-00000001")
	stateDir := filepath.Join(t.TempDir(), "state")
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	session := sessionRow(leaf, "project-00000001", "instance-1", "planning-3", "owner/project#1", "/state/ready.json", now)
	session["storage"] = map[string]any{"stateDir": stateDir}
	writeRow(t, filepath.Join(leaf, "@session"), session)
	writeRow(t, filepath.Join(leaf, "@supervision"), supervisionRow("instance-1", true, now))
	writeLocalRow(t, stateDir, "liveness.json", livenessRow("instance-1", "working", time.Second, now))
	writeLocalRow(t, stateDir, "supervision.json", supervisionRow("instance-1", false, now))
	link(t, live, "project-00000001", leaf)

	steer := &fakeSteer{}
	registry := &fakeRegistry{}
	monitor := newMonitor(t, root, &now, steer, registry, time.Hour)
	if err := monitor.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(steer.calls) != 0 {
		t.Fatalf("a locally dead instance was woken: %+v", steer.calls)
	}
	if len(registry.rows) != 1 || registry.rows[0].Action != "dead" {
		t.Fatalf("rows = %+v", registry.rows)
	}
}

func TestLocalAndLegacyRecordsCombineIndependently(t *testing.T) {
	root, live := newRoot(t)
	leaf := makeLeaf(t, root, "project", "01", "project-00000001")
	stateDir := filepath.Join(t.TempDir(), "state")
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	session := sessionRow(leaf, "project-00000001", "instance-1", "planning-3", "owner/project#1", "/state/ready.json", now)
	session["storage"] = map[string]any{"stateDir": stateDir}
	writeRow(t, filepath.Join(leaf, "@session"), session)
	writeRow(t, filepath.Join(leaf, "@liveness"), livenessRow("instance-1", "stalled", 21*time.Minute, now))
	writeLocalRow(t, stateDir, "supervision.json", supervisionRow("instance-1", true, now))
	link(t, live, "project-00000001", leaf)

	steer := &fakeSteer{}
	registry := &fakeRegistry{}
	monitor := newMonitor(t, root, &now, steer, registry, time.Hour)
	if err := monitor.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(steer.calls) != 1 || len(registry.rows) != 1 || registry.rows[0].Action != "wake-issued" {
		t.Fatalf("mixed local and legacy state was not used: calls=%d rows=%+v", len(steer.calls), registry.rows)
	}
	snapshot := monitor.Snapshot()
	if len(snapshot.Instances) != 1 || snapshot.Instances[0].StateSource != "mixed" {
		t.Fatalf("snapshot state source = %+v", snapshot.Instances)
	}
}

func TestStorageRootDerivesSanitizedIssueStateDir(t *testing.T) {
	root, live := newRoot(t)
	leaf := makeLeaf(t, root, "project", "01", "project-00000001")
	storageRoot := t.TempDir()
	stateDir := filepath.Join(storageRoot, "codermerlin-academy-backend", "4979", "state")
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	writeRow(t, filepath.Join(leaf, "@session"),
		sessionRow(leaf, "project-00000001", "instance-1", "planning-3", "ayode-institute/codermerlin.academy-backend#4979", "/state/ready.json", now))
	writeLocalRow(t, stateDir, "liveness.json", livenessRow("instance-1", "stalled", 21*time.Minute, now))
	writeLocalRow(t, stateDir, "supervision.json", supervisionRow("instance-1", true, now))
	link(t, live, "project-00000001", leaf)

	steer := &fakeSteer{}
	registry := &fakeRegistry{}
	monitor := newMonitorWithStorage(t, root, storageRoot, &now, steer, registry, time.Hour)
	if err := monitor.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(steer.calls) != 1 || len(registry.rows) != 1 || registry.rows[0].Action != "wake-issued" {
		t.Fatalf("derived local state was not used: calls=%d rows=%+v", len(steer.calls), registry.rows)
	}
	snapshot := monitor.Snapshot()
	if snapshot.StorageRoot != storageRoot || len(snapshot.Instances) != 1 ||
		snapshot.Instances[0].StateDir != stateDir || snapshot.Instances[0].StateSource != "local" {
		t.Fatalf("snapshot = %+v", snapshot)
	}
}

func TestLegacyRowsRemainFallbackWhenLocalFilesAreAbsent(t *testing.T) {
	root, live := newRoot(t)
	leaf := makeLeaf(t, root, "project", "01", "project-00000001")
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	writeRow(t, filepath.Join(leaf, "@session"),
		sessionRow(leaf, "project-00000001", "instance-1", "planning-3", "owner/project#1", "/state/ready.json", now))
	writeRow(t, filepath.Join(leaf, "@liveness"), livenessRow("instance-1", "stalled", 21*time.Minute, now))
	writeRow(t, filepath.Join(leaf, "@supervision"), supervisionRow("instance-1", true, now))
	link(t, live, "project-00000001", leaf)

	steer := &fakeSteer{}
	registry := &fakeRegistry{}
	monitor := newMonitorWithStorage(t, root, t.TempDir(), &now, steer, registry, time.Hour)
	if err := monitor.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(steer.calls) != 1 || len(registry.rows) != 1 || registry.rows[0].Action != "wake-issued" {
		t.Fatalf("legacy fallback did not wake: calls=%d rows=%+v", len(steer.calls), registry.rows)
	}
	snapshot := monitor.Snapshot()
	if len(snapshot.Instances) != 1 || snapshot.Instances[0].StateSource != "legacy" {
		t.Fatalf("snapshot state source = %+v", snapshot.Instances)
	}
}

func TestMissingLocalAndLegacyStateIsUnobservable(t *testing.T) {
	root, live := newRoot(t)
	leaf := makeLeaf(t, root, "project", "01", "project-00000001")
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	writeRow(t, filepath.Join(leaf, "@session"),
		sessionRow(leaf, "project-00000001", "instance-1", "planning-3", "owner/project#1", "/state/ready.json", now))
	link(t, live, "project-00000001", leaf)

	steer := &fakeSteer{}
	registry := &fakeRegistry{}
	monitor := newMonitorWithStorage(t, root, t.TempDir(), &now, steer, registry, time.Hour)
	if err := monitor.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(steer.calls) != 0 {
		t.Fatalf("an unmeasured instance was woken: %+v", steer.calls)
	}
	if len(registry.rows) != 1 || registry.rows[0].Action != "unobservable" {
		t.Fatalf("rows = %+v", registry.rows)
	}
	if !strings.Contains(registry.rows[0].Message, "no liveness record") {
		t.Fatalf("message = %q", registry.rows[0].Message)
	}
	if err := monitor.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(registry.rows) != 1 {
		t.Fatalf("unobservable state was logged repeatedly: %d", len(registry.rows))
	}
}

func TestLocalSnapshotForAnotherInstanceFallsBackToLegacy(t *testing.T) {
	root, live := newRoot(t)
	leaf := makeLeaf(t, root, "project", "01", "project-00000001")
	stateDir := filepath.Join(t.TempDir(), "state")
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	session := sessionRow(leaf, "project-00000001", "instance-1", "planning-3", "owner/project#1", "/state/ready.json", now)
	session["storage"] = map[string]any{"stateDir": stateDir}
	writeRow(t, filepath.Join(leaf, "@session"), session)
	writeRow(t, filepath.Join(leaf, "@liveness"), livenessRow("instance-1", "working", time.Second, now))
	writeLocalRow(t, stateDir, "liveness.json", livenessRow("other-instance", "stalled", 21*time.Minute, now))
	link(t, live, "project-00000001", leaf)

	steer := &fakeSteer{}
	registry := &fakeRegistry{}
	monitor := newMonitor(t, root, &now, steer, registry, time.Hour)
	if err := monitor.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(steer.calls) != 0 || len(registry.rows) != 0 {
		t.Fatalf("another instance's local snapshot was used: calls=%d rows=%+v", len(steer.calls), registry.rows)
	}
	snapshot := monitor.Snapshot()
	if len(snapshot.Instances) != 1 || snapshot.Instances[0].StateSource != "legacy" {
		t.Fatalf("snapshot state source = %+v", snapshot.Instances)
	}
}

func TestNewRejectsRelativeStorageRoot(t *testing.T) {
	root, _ := newRoot(t)
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	_, err := New(Config{
		Root: root, StorageRoot: "eland", Interval: time.Second, StaleAfter: time.Second,
		Steer: &fakeSteer{}, Registry: &fakeRegistry{}, Clock: func() time.Time { return now },
	})
	if err == nil {
		t.Fatal("a relative storage root was accepted")
	}
}

func TestHartebeestSteererRunsHartebeestSteer(t *testing.T) {
	argsPath := filepath.Join(t.TempDir(), "args.txt")
	script := filepath.Join(t.TempDir(), "fake-hartebeest")
	body := "#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$ARGS_FILE\"\n"
	if err := os.WriteFile(script, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ARGS_FILE", argsPath)
	if _, err := (HartebeestSteerer{Binary: script, Timeout: 2 * time.Second}).Steer(context.Background(), "/state/ready.json", "wake text"); err != nil {
		t.Fatal(err)
	}
	bodyBytes, err := os.ReadFile(argsPath)
	if err != nil {
		t.Fatal(err)
	}
	want := "steer\n--ready-file\n/state/ready.json\n--text\nwake text\n"
	if string(bodyBytes) != want {
		t.Fatalf("args = %q, want %q", bodyBytes, want)
	}
}

func TestSassabyRegistryAppendsIntervention(t *testing.T) {
	leaf := t.TempDir()
	row := InterventionRow{V: 1, TS: time.Now().UTC().Format(time.RFC3339Nano), Issue: "owner/project#1", Action: "wake-issued"}
	if err := (SassabyRegistry{}).Append(leaf, row); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(filepath.Join(leaf, "@interventions[_count]"))
	if err != nil {
		t.Fatal(err)
	}
	var got InterventionRow
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	if got.Action != "wake-issued" || got.Issue != "owner/project#1" {
		t.Fatalf("row = %+v", got)
	}
}

func TestDiscoveryIgnoresDanglingAndOutsideLinks(t *testing.T) {
	root, live := newRoot(t)
	leaf := makeLeaf(t, root, "project", "01", "project-00000001")
	link(t, live, "project-00000001", leaf)
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(live, "outside")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(live, "missing"), filepath.Join(live, "dangling")); err != nil {
		t.Fatal(err)
	}
	links, err := discoverLive(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(links) != 1 || links[0].Key != "project-00000001" || links[0].Leaf != leaf {
		t.Fatalf("links = %+v", links)
	}
	if links, err := discoverLive(filepath.Join(root, "absent")); err != nil || len(links) != 0 {
		t.Fatalf("absent _live = %+v %v", links, err)
	}
}
