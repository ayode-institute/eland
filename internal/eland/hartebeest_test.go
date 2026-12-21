// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package eland

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// TestMain doubles as the fake Hartebeest process used by the adoption test. The
// test binary is started with argv[0] set to "hartebeest" and a resume command
// line, so /proc names it exactly as a real Hartebeest resume.
func TestMain(m *testing.M) {
	switch os.Getenv("ELAND_TEST_CHILD") {
	case "hartebeest":
		runDir := os.Getenv("ELAND_TEST_RUN_DIR")
		lock, err := os.OpenFile(filepath.Join(runDir, "journal.jsonl.lock"), os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			os.Exit(2)
		}
		defer lock.Close()
		waitForStop()
		os.Exit(0)
	case "klipspringer":
		ready := os.Getenv("ELAND_TEST_READY")
		body := `{"url":"http://127.0.0.1:1","sessionID":"ses_fixture","pid":` + fmt.Sprint(os.Getpid()) + `}`
		if err := os.WriteFile(ready, []byte(body), 0o600); err != nil {
			os.Exit(2)
		}
		waitForStop()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func waitForStop() {
	signals := make(chan os.Signal, 1)
	if os.Getenv("ELAND_TEST_IGNORE_INT") == "1" {
		signal.Ignore(syscall.SIGINT)
		signal.Notify(signals, syscall.SIGTERM)
	} else {
		signal.Notify(signals, syscall.SIGINT, syscall.SIGTERM)
	}
	if marker := os.Getenv("ELAND_TEST_SIGNAL_READY"); marker != "" {
		_ = os.WriteFile(marker, []byte("ready\n"), 0o600)
	}
	<-signals
}

func TestHartebeestAdoptRunningResume(t *testing.T) {
	root, _ := newRoot(t)
	leaf := makeLeaf(t, root, "project", "01", "project-00000001")
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	runDir := writeHartebeestRun(t, leaf)
	registry := &fakeRegistry{}
	controller := testController(t, root, &now, &fakeSteer{}, registry, time.Second)
	hb := NewHartebeestController(controller.monitor, registry, "/bin/true", "/bin/true",
		"eland-host", "eland/run", time.Second, 3*time.Second, nil)

	command := exec.Command(os.Args[0], "resume", "--run", runDir)
	command.Args[0] = "hartebeest"
	command.Env = append(os.Environ(),
		"ELAND_TEST_CHILD=hartebeest", "ELAND_TEST_RUN_DIR="+runDir)
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = command.Process.Kill()
		_, _ = command.Process.Wait()
	}()

	var adopted []HartebeestRun
	deadline := time.Now().Add(5 * time.Second)
	for {
		var err error
		adopted, err = hb.Adopt()
		if err != nil {
			t.Fatal(err)
		}
		if len(adopted) == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("adopted %d Hartebeest runs, want 1", len(adopted))
		}
		time.Sleep(20 * time.Millisecond)
	}
	got := adopted[0]
	if got.PID != command.Process.Pid || got.Mode != "resume" || got.Run != runDir ||
		got.Issue != "owner/project#1" || got.Leaf != leaf || !got.Adopted ||
		got.Status != "running" || got.Step != "implemented-1" {
		t.Fatalf("adopted = %+v", got)
	}
	if len(registry.rows) != 1 || registry.rows[0].Action != "adopted" || registry.rows[0].Outcome != "observed" {
		t.Fatalf("adoption rows = %+v", registry.rows)
	}
	again, err := hb.Adopt()
	if err != nil {
		t.Fatal(err)
	}
	if len(again) != 0 {
		t.Fatalf("second Adopt adopted %+v, want no duplicate", again)
	}

	results, err := hb.Stop(context.Background(), HartebeestStopRequest{All: true, Force: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || results[0].Outcome != "stopped" {
		t.Fatalf("stop results = %+v", results)
	}
	seen := map[string]bool{}
	for _, row := range registry.rows {
		seen[row.Action] = true
	}
	for _, action := range []string{"adopted", "stop-issued", "stop-succeeded"} {
		if !seen[action] {
			t.Fatalf("missing %s in %+v", action, registry.rows)
		}
	}
}

// A run that has only its planning receipt still names its issue leaf; Eland
// must publish the MCP registry before Hartebeest starts, when no step has
// written registry-leaf.json yet.
func TestReadHartebeestLeafFallsBackToPlanningReceipt(t *testing.T) {
	runDir := t.TempDir()
	planning := `{"registryLeaf":"/registry/project/00/00/00/42/project-00000042","issueRef":"o/project#42"}`
	if err := os.WriteFile(filepath.Join(runDir, "planning.json"), []byte(planning), 0o600); err != nil {
		t.Fatal(err)
	}
	issue, leaf := readHartebeestLeaf(runDir)
	if issue != "o/project#42" || leaf != "/registry/project/00/00/00/42/project-00000042" {
		t.Fatalf("issue=%q leaf=%q", issue, leaf)
	}
}

func TestHartebeestAdoptRunningPlan(t *testing.T) {
	root, _ := newRoot(t)
	now := time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC)
	cwd := t.TempDir()
	registry := &fakeRegistry{}
	controller := testController(t, root, &now, &fakeSteer{}, registry, time.Second)
	hb := NewHartebeestController(controller.monitor, registry, "/bin/true", "/bin/true",
		"eland-host", "eland/run", time.Second, 3*time.Second, nil)
	hb.SetRegistryRoot(root)

	command := exec.Command(os.Args[0], "plan", "--cwd", cwd, "--registry-root", root, "--planning-issue", "owner/project#1")
	command.Args[0] = "hartebeest"
	command.Env = append(os.Environ(),
		"ELAND_TEST_CHILD=hartebeest", "ELAND_TEST_RUN_DIR="+cwd)
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = command.Process.Kill()
		_, _ = command.Process.Wait()
	}()

	var adopted []HartebeestRun
	deadline := time.Now().Add(5 * time.Second)
	for {
		var err error
		adopted, err = hb.Adopt()
		if err != nil {
			t.Fatal(err)
		}
		if len(adopted) == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("adopted %d plans, want 1", len(adopted))
		}
		time.Sleep(20 * time.Millisecond)
	}
	got := adopted[0]
	if got.Mode != "plan" || got.Run != cwd || got.Issue != "owner/project#1" ||
		got.Leaf != derivedRegistryLeaf(root, "owner/project#1") || got.Status != "running" {
		t.Fatalf("adopted plan = %+v", got)
	}
}
