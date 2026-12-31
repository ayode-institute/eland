// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package eland

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const exampleServerLimits = `{
  "version": 1,
  "host": {
    "cgroup": {"memoryHigh": "40G", "memoryMax": "48G", "memorySwapMax": "8G"},
    "minAvailableMemory": "12G"
  },
  "step": {
    "cgroup": {"memoryHigh": "5G", "memoryMax": "7G", "memorySwapMax": "1G", "cpuQuotaPercent": 400, "tasksMax": 512},
    "builder": {"memoryHigh": "8G", "memoryMax": "12G", "memorySwapMax": "2G", "cpuQuotaPercent": 400, "tasksMax": 512}
  },
  "goCheck": {"gomaxprocs": 4, "packageParallelism": 4},
  "shell": {"blockedPrograms": ["go", "govulncheck"]},
  "concurrency": {"maxActiveRoutes": 8, "maxHeavySteps": 4}
}`

func writeServerLimitsFile(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "server-limits.json")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func mustParseServerLimits(t *testing.T, body string) *ServerLimits {
	t.Helper()
	limits, err := ParseServerLimits([]byte(body), "server-limits.json")
	if err != nil {
		t.Fatal(err)
	}
	return limits
}

func TestLoadServerLimitsAbsentDisables(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing", "server-limits.json")
	limits, err := LoadServerLimits(path)
	if err != nil {
		t.Fatalf("absent config returned error: %v", err)
	}
	if limits == nil || limits.Enabled() || limits.Present() {
		t.Fatalf("absent config = %+v, want disabled zero limits", limits)
	}
	empty, err := LoadServerLimits("")
	if err != nil || empty == nil || empty.Enabled() {
		t.Fatalf("empty path = %+v err=%v, want disabled", empty, err)
	}
}

func TestLoadServerLimitsParsesExample(t *testing.T) {
	path := writeServerLimitsFile(t, exampleServerLimits)
	limits, err := LoadServerLimits(path)
	if err != nil {
		t.Fatal(err)
	}
	if !limits.Enabled() || !limits.Present() || limits.Version != 1 {
		t.Fatalf("limits metadata = %+v", limits)
	}
	if limits.Host.Cgroup.MemoryHighBytes != 40*(1<<30) ||
		limits.Host.Cgroup.MemoryMaxBytes != 48*(1<<30) ||
		limits.Host.Cgroup.MemorySwapMaxBytes != 8*(1<<30) {
		t.Fatalf("host cgroup bytes = %+v", limits.Host.Cgroup)
	}
	if limits.Host.MinAvailableMemory != "12G" || limits.Host.MinAvailableBytes != 12*(1<<30) {
		t.Fatalf("minAvailableMemory = %q bytes=%d", limits.Host.MinAvailableMemory, limits.Host.MinAvailableBytes)
	}
	if limits.Step.Cgroup.MemoryHighBytes != 5*(1<<30) ||
		limits.Step.Cgroup.MemoryMaxBytes != 7*(1<<30) ||
		limits.Step.Cgroup.MemorySwapMaxBytes != 1*(1<<30) ||
		limits.Step.Cgroup.CPUQuotaPercent != 400 || limits.Step.Cgroup.TasksMax != 512 {
		t.Fatalf("step cgroup = %+v", limits.Step.Cgroup)
	}
	if limits.Step.Builder.MemoryHighBytes != 8*(1<<30) ||
		limits.Step.Builder.MemoryMaxBytes != 12*(1<<30) ||
		limits.Step.Builder.CPUQuotaPercent != 400 || limits.Step.Builder.TasksMax != 512 {
		t.Fatalf("builder cgroup = %+v", limits.Step.Builder)
	}
	if limits.Concurrency.MaxActiveRoutes != 8 || limits.Concurrency.MaxHeavySteps != 4 {
		t.Fatalf("concurrency = %+v", limits.Concurrency)
	}
}

func TestLoadServerLimitsMalformedFailsClosed(t *testing.T) {
	cases := map[string]string{
		"malformed json":       `{"version":1`,
		"unknown top field":    `{"version":1,"extra":true}`,
		"unknown nested field": `{"version":1,"step":{"cgroup":{"memoryMax":"1G","unknown":1}}}`,
		"wrong version":        `{"version":2}`,
		"missing version":      `{}`,
		"wrong type":           `{"version":1,"step":{"cgroup":{"memoryMax":48}}}`,
		"unknown size suffix":  `{"version":1,"step":{"cgroup":{"memoryHigh":"12XB"}}}`,
		"zero size":            `{"version":1,"step":{"cgroup":{"memoryMax":"0G"}}}`,
		"empty size":           `{"version":1,"step":{"cgroup":{"memoryMax":""}}}`,
		"negative quota":       `{"version":1,"step":{"cgroup":{"cpuQuotaPercent":-1}}}`,
		"zero tasks max":       `{"version":1,"step":{"cgroup":{"tasksMax":0}}}`,
		"zero active cap":      `{"version":1,"concurrency":{"maxActiveRoutes":0}}`,
		"negative heavy cap":   `{"version":1,"concurrency":{"maxHeavySteps":-2}}`,
		"high above max":       `{"version":1,"step":{"cgroup":{"memoryHigh":"9G","memoryMax":"7G"}}}`,
		"bad min available":    `{"version":1,"host":{"minAvailableMemory":"lots"}}`,
		"empty min available":  `{"version":1,"host":{"minAvailableMemory":""}}`,
		"trailing content":     `{"version":1} {"version":1}`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			path := writeServerLimitsFile(t, body)
			limits, err := LoadServerLimits(path)
			if err == nil {
				t.Fatalf("malformed config loaded: %+v", limits)
			}
			if !errors.Is(err, ErrServerLimitsConfig) {
				t.Fatalf("error = %v, want ErrServerLimitsConfig", err)
			}
			if limits != nil {
				t.Fatalf("malformed config returned limits %+v", limits)
			}
		})
	}
}

func TestParseMemorySize(t *testing.T) {
	valid := map[string]uint64{
		"1024":   1024,
		"512M":   512 * (1 << 20),
		"5G":     5 * (1 << 30),
		"2TiB":   2 * (1 << 40),
		"1.5G":   3 * (1 << 29),
		" 4 GiB": 4 * (1 << 30),
	}
	for input, want := range valid {
		got, err := parseMemorySize(input)
		if err != nil || got != want {
			t.Errorf("parseMemorySize(%q) = %d, %v; want %d", input, got, err, want)
		}
	}
	for _, input := range []string{"", "G", "-1G", "0G", "1XB", "1e3G", "12.3.4G"} {
		if got, err := parseMemorySize(input); err == nil {
			t.Errorf("parseMemorySize(%q) = %d, want error", input, got)
		}
	}
}

func TestParseMemAvailable(t *testing.T) {
	body := "MemTotal:        67108864 kB\nMemFree:         1000 kB\nMemAvailable:    8388608 kB\nBuffers: 1 kB\n"
	got, err := ParseMemAvailable([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	if got != 8*(1<<30) {
		t.Fatalf("MemAvailable = %d, want %d", got, uint64(8*(1<<30)))
	}
	if _, err := ParseMemAvailable([]byte("MemTotal: 1 kB\n")); err == nil {
		t.Fatal("missing MemAvailable accepted")
	}
	if _, err := ParseMemAvailable([]byte("MemAvailable: nope kB\n")); err == nil {
		t.Fatal("malformed MemAvailable accepted")
	}
	if _, err := ParseMemAvailable([]byte("MemAvailable: 1 XB\n")); err == nil {
		t.Fatal("unknown MemAvailable unit accepted")
	}
}

func TestWrapCgroupCommandArgv(t *testing.T) {
	limits := mustParseServerLimits(t, exampleServerLimits)
	args := []string{"run", "--route", "/tmp/route.accepted.json", "--accept", "evidence"}
	binary, argv := wrapCgroupCommand("/usr/bin/systemd-run", "/usr/bin/hartebeest", args,
		limits.Step.Cgroup, "eland-hartebeest-run-fixture-1-2", HostSliceName)
	if binary != "/usr/bin/systemd-run" {
		t.Fatalf("binary = %q", binary)
	}
	want := []string{
		"--user", "--scope", "--quiet",
		"--slice=eland.slice",
		"--unit=eland-hartebeest-run-fixture-1-2",
		"--property=MemoryHigh=5G",
		"--property=MemoryMax=7G",
		"--property=MemorySwapMax=1G",
		"--property=CPUQuota=400%",
		"--property=TasksMax=512",
		"--", "/usr/bin/hartebeest",
		"run", "--route", "/tmp/route.accepted.json", "--accept", "evidence",
	}
	if strings.Join(argv, "\x00") != strings.Join(want, "\x00") {
		t.Fatalf("argv = %#v\nwant  = %#v", argv, want)
	}
}

func TestSystemdUnitNameIsSanitizedAndUnique(t *testing.T) {
	at := time.Date(2026, 12, 31, 1, 2, 3, 4, time.UTC)
	first := newHartebeestSystemdUnit("resume", "/tmp/route with spaces/Route.JSON", at)
	second := newHartebeestSystemdUnit("resume", "/tmp/route with spaces/Route.JSON", at.Add(time.Nanosecond))
	if first == second {
		t.Fatalf("unit names collided: %q", first)
	}
	for _, name := range []string{first, second} {
		for _, character := range name {
			if !((character >= 'a' && character <= 'z') || (character >= '0' && character <= '9') ||
				character == '-' || character == '_' || character == '.') {
				t.Fatalf("unit name %q contains unsanitized character %q", name, character)
			}
		}
		if !strings.HasPrefix(name, "eland-hartebeest-resume-") {
			t.Fatalf("unit name = %q", name)
		}
	}
}

func TestHeavyAndBuilderStateClassification(t *testing.T) {
	for _, state := range []string{"building", "building-1", "deploying", "Deploying-2", "implementing-3", "fixing-1"} {
		if !IsHeavyLaunchState(state) {
			t.Errorf("IsHeavyLaunchState(%q) = false, want true", state)
		}
	}
	for _, state := range []string{"", "planned", "reviewing", "closing", "merged"} {
		if IsHeavyLaunchState(state) {
			t.Errorf("IsHeavyLaunchState(%q) = true, want false", state)
		}
	}
	for _, state := range []string{"building", "deploying-2"} {
		if !IsBuilderLaunchState(state) {
			t.Errorf("IsBuilderLaunchState(%q) = false, want true", state)
		}
	}
	for _, state := range []string{"", "implementing-1", "fixing-1", "planned"} {
		if IsBuilderLaunchState(state) {
			t.Errorf("IsBuilderLaunchState(%q) = true, want false", state)
		}
	}
}

func newLimitsHartebeestController(t *testing.T, limits *ServerLimits) *HartebeestController {
	t.Helper()
	controller := NewHartebeestController(nil, &fakeRegistry{}, "/bin/true",
		"eland-host", "eland/run", 100*time.Millisecond, time.Second, nil)
	controller.SetServerLimits(limits)
	return controller
}

func TestHartebeestLaunchCgroupSelection(t *testing.T) {
	limits := mustParseServerLimits(t, exampleServerLimits)
	controller := newLimitsHartebeestController(t, limits)
	runDir := t.TempDir()
	writeWorkflowFile(t, runDir, map[string]any{
		"v": 2, "run": filepath.Base(runDir), "state": "building", "stateKind": StateKindWork, "status": "running",
	})
	if got := controller.launchCgroup(false, runDir, "", ""); got.MemoryHigh != "8G" {
		t.Fatalf("building state cgroup = %+v, want builder profile", got)
	}
	writeWorkflowFile(t, runDir, map[string]any{
		"v": 2, "run": filepath.Base(runDir), "state": "implementing", "stateKind": StateKindWork, "status": "running",
	})
	if got := controller.launchCgroup(false, runDir, "", ""); got.MemoryHigh != "5G" {
		t.Fatalf("implementing state cgroup = %+v, want step profile", got)
	}
	route := writeLaunchRoute(t, filepath.Join(t.TempDir(), "route.json"), "deploying", []string{"delivered"}, nil)
	if got := controller.launchCgroup(false, t.TempDir(), route, ""); got.MemoryHigh != "8G" {
		t.Fatalf("deploying route cgroup = %+v, want builder profile", got)
	}
	if got := controller.launchCgroup(true, runDir, "", ""); got.MemoryHigh != "5G" {
		t.Fatalf("plan cgroup = %+v, want step profile", got)
	}
}

func TestHartebeestStartRefusesWithoutSystemdRun(t *testing.T) {
	limits := mustParseServerLimits(t, exampleServerLimits)
	controller := newLimitsHartebeestController(t, limits)
	controller.SetSystemdRunLookup(func() (string, error) {
		return "", errors.New("systemd-run not installed")
	})
	route := writeLaunchRoute(t, filepath.Join(t.TempDir(), "route.json"), "planned", []string{"delivered"}, nil)
	logPath := filepath.Join(t.TempDir(), "hartebeest.log")
	_, err := controller.Start(context.Background(), HartebeestStart{Route: route, LogPath: logPath})
	if err == nil {
		t.Fatal("Start succeeded without systemd-run despite configured cgroup limits")
	}
	if !strings.Contains(err.Error(), "systemd-run is unavailable") {
		t.Fatalf("Start error = %v, want systemd-run unavailable refusal", err)
	}
	if runs := controller.State(); len(runs) != 0 {
		t.Fatalf("refused launch left managed runs: %+v", runs)
	}
}

func writeExecutableScript(t *testing.T, dir, name, body string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

func waitForFileContains(t *testing.T, path, needle string, timeout time.Duration) string {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		body, err := os.ReadFile(path)
		if err == nil && strings.Contains(string(body), needle) {
			return string(body)
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %q in %s (err=%v)", needle, path, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestHartebeestStartWrapsInSystemdRunAndPreservesProcess(t *testing.T) {
	limits := mustParseServerLimits(t, exampleServerLimits)
	scripts := t.TempDir()
	systemdArgsPath := filepath.Join(t.TempDir(), "systemd-args")
	hartebeestArgsPath := filepath.Join(t.TempDir(), "hartebeest-args")
	hartebeestEnvPath := filepath.Join(t.TempDir(), "hartebeest-env")
	hartebeestIsolationPath := filepath.Join(t.TempDir(), "hartebeest-isolation")
	fakeSystemdRun := writeExecutableScript(t, scripts, "systemd-run", `#!/bin/sh
for arg in "$@"; do
  printf '%s\n' "$arg" >> "$ELAND_TEST_SYSTEMD_ARGS"
done
while [ $# -gt 0 ]; do
  if [ "$1" = "--" ]; then
    shift
    break
  fi
  shift
done
exec "$@"
`)
	fakeHartebeest := writeExecutableScript(t, scripts, "hartebeest", `#!/bin/sh
printf '%s\n' "$@" > "$ELAND_TEST_HARTEBEEST_ARGS"
printf '%s\n' "$ELAND_TEST_PASSTHROUGH" > "$ELAND_TEST_HARTEBEEST_ENV"
printf '%s\n' "$AYODE_BUILD_ISOLATION_ACTIVE" > "$ELAND_TEST_HARTEBEEST_ISOLATION"
printf 'stdout-marker\n'
printf 'stderr-marker\n' >&2
sleep 0.2
exit 0
`)
	t.Setenv("ELAND_TEST_SYSTEMD_ARGS", systemdArgsPath)
	t.Setenv("ELAND_TEST_HARTEBEEST_ARGS", hartebeestArgsPath)
	t.Setenv("ELAND_TEST_HARTEBEEST_ENV", hartebeestEnvPath)
	t.Setenv("ELAND_TEST_HARTEBEEST_ISOLATION", hartebeestIsolationPath)
	t.Setenv("ELAND_TEST_PASSTHROUGH", "preserved-value")

	runDir := t.TempDir()
	logPath := filepath.Join(t.TempDir(), "hartebeest.log")
	controller := NewHartebeestController(nil, &fakeRegistry{}, fakeHartebeest,
		"eland-host", "eland/run", 150*time.Millisecond, time.Second, nil)
	controller.SetServerLimits(limits)
	controller.SetSystemdRunLookup(func() (string, error) { return fakeSystemdRun, nil })
	result, err := controller.Start(context.Background(), HartebeestStart{Run: runDir, LogPath: logPath})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if result.PID <= 0 {
		t.Fatalf("result PID = %d, want the Hartebeest process pid", result.PID)
	}
	runs := controller.State()
	if len(runs) != 1 || runs[0].PID != result.PID || runs[0].Status != "running" {
		t.Fatalf("managed runs = %+v, want tracked Hartebeest pid %d", runs, result.PID)
	}
	argsBody := waitForFileContains(t, systemdArgsPath, "evidence", 2*time.Second)
	lines := strings.Split(strings.TrimSpace(argsBody), "\n")
	if len(lines) < 7 || lines[0] != "--user" || lines[1] != "--scope" || lines[2] != "--quiet" {
		t.Fatalf("systemd-run argv prefix = %#v", lines)
	}
	if lines[3] != "--slice=eland.slice" {
		t.Fatalf("slice argument = %q, want --slice=eland.slice", lines[3])
	}
	if !strings.HasPrefix(lines[4], "--unit=eland-hartebeest-resume-") {
		t.Fatalf("unit argument = %q", lines[4])
	}
	wantProperties := map[string]bool{
		"--property=MemoryHigh=5G": false, "--property=MemoryMax=7G": false,
		"--property=MemorySwapMax=1G": false, "--property=CPUQuota=400%": false,
		"--property=TasksMax=512": false,
	}
	for _, line := range lines[5:] {
		if _, ok := wantProperties[line]; ok {
			wantProperties[line] = true
		}
	}
	for property, seen := range wantProperties {
		if !seen {
			t.Fatalf("systemd-run argv missing %s: %#v", property, lines)
		}
	}
	for index, line := range lines {
		if line == "--" {
			if index+4 >= len(lines) || lines[index+1] != fakeHartebeest ||
				lines[index+2] != "resume" || lines[index+3] != "--run" || lines[index+4] != runDir {
				t.Fatalf("systemd-run executed argv = %#v", lines[index:])
			}
		}
	}
	hartebeestArgs := strings.Fields(waitForFileContains(t, hartebeestArgsPath, "--accept", 2*time.Second))
	if len(hartebeestArgs) < 4 || hartebeestArgs[0] != "resume" || hartebeestArgs[1] != "--run" || hartebeestArgs[2] != runDir {
		t.Fatalf("Hartebeest args = %#v", hartebeestArgs)
	}
	waitForFileContains(t, hartebeestEnvPath, "preserved-value", 2*time.Second)
	waitForFileContains(t, hartebeestIsolationPath, "1", 2*time.Second)
	waitForFileContains(t, logPath, "stdout-marker", 2*time.Second)
	waitForFileContains(t, logPath, "stderr-marker", 2*time.Second)
	deadline := time.Now().Add(2 * time.Second)
	for {
		state := controller.State()
		if len(state) == 1 && state[0].Status == "exited" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("fake Hartebeest did not exit: %+v", state)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestHartebeestStartDoesNotLookUpSystemdWithoutLimits(t *testing.T) {
	called := false
	fakeHartebeest := writeExecutableScript(t, t.TempDir(), "hartebeest", "#!/bin/sh\nexit 0\n")
	controller := NewHartebeestController(nil, &fakeRegistry{}, fakeHartebeest,
		"eland-host", "eland/run", 100*time.Millisecond, time.Second, nil)
	controller.SetSystemdRunLookup(func() (string, error) {
		called = true
		return "", errors.New("should not be consulted")
	})
	runDir := t.TempDir()
	logPath := filepath.Join(t.TempDir(), "hartebeest.log")
	_, err := controller.Start(context.Background(), HartebeestStart{Run: runDir, LogPath: logPath})
	if err == nil {
		t.Fatal("expected the immediate-exit fake Hartebeest to fail startup")
	}
	if called || strings.Contains(err.Error(), "systemd-run") {
		t.Fatalf("systemd-run consulted without limits: called=%v error=%v", called, err)
	}
}

func queuedRawRouteRow(ticket int, routePath, issue, state string) map[string]any {
	return map[string]any{
		"version": launchRecordVersion, "ticket": ticket,
		"idempotencyKey": fmt.Sprintf("route:%s", routePath),
		"kind":           LaunchKindRoute, "path": routePath,
		"runDir": filepath.Dir(routePath), "issue": issue,
		"state": state, "stateKind": StateKindWork,
		"requiredResources": []string{}, "status": LaunchStatusQueued,
		"requestedAt": "2026-12-18T18:00:00Z", "updatedAt": "2026-12-18T18:00:00Z",
		"attempts": 0, "blockers": []string{},
	}
}

func entryByTicketFromQueue(t *testing.T, queue *LaunchQueue, ticket uint64) LaunchEntry {
	t.Helper()
	for _, entry := range queue.Entries() {
		if entry.Ticket == ticket {
			return entry
		}
	}
	t.Fatalf("ticket %d is absent from %+v", ticket, queue.Entries())
	return LaunchEntry{}
}

func TestLaunchConcurrencyMaxActiveRoutesAndRecovery(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	firstRoute := writeLaunchRoute(t, filepath.Join(t.TempDir(), "first.json"), "planned", []string{"delivered"}, nil)
	secondRoute := writeLaunchRoute(t, filepath.Join(t.TempDir(), "second.json"), "planned", []string{"delivered"}, nil)
	writeRawQueue(t, storage,
		queuedRawRouteRow(1, firstRoute, "owner/project#1", "planned"),
		queuedRawRouteRow(2, secondRoute, "owner/project#2", "planned"),
	)
	queue := openTestQueue(t, storage, now)
	limits := mustParseServerLimits(t, `{"version":1,"concurrency":{"maxActiveRoutes":1}}`)
	starter := &fakeLaunchStarter{}
	scheduler := testScheduler(t, queue, &fakeLaunchLeases{}, starter, now, 3, time.Second, time.Second)
	scheduler.SetServerLimits(limits)

	if err := scheduler.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	calls := starter.called()
	if len(calls) != 1 || calls[0].Route != firstRoute {
		t.Fatalf("first pass calls = %+v, want first route only", calls)
	}
	second := entryByTicketFromQueue(t, queue, 2)
	if second.Status != LaunchStatusQueued || !strings.Contains(second.DeferredReason, "maxActiveRoutes") {
		t.Fatalf("second ticket = %+v, want queued with maxActiveRoutes deferral", second)
	}
	if err := scheduler.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(starter.called()) != 1 {
		t.Fatalf("over-cap pass started another entry: %+v", starter.called())
	}
	queue.MarkTerminal(1, "closed", StateKindTerminal, LaunchTerminal{
		Outcome: OutcomeDelivered, Delivered: true,
	}, now())
	if err := scheduler.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	calls = starter.called()
	if len(calls) != 2 || calls[1].Route != secondRoute {
		t.Fatalf("post-completion calls = %+v, want second route", calls)
	}
	second = entryByTicketFromQueue(t, queue, 2)
	if second.Status != LaunchStatusRunning || second.DeferredReason != "" {
		t.Fatalf("second ticket after capacity freed = %+v", second)
	}
}

func TestLaunchConcurrencyMaxHeavyStepsWithMixedEntries(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	heavyOne := writeLaunchRoute(t, filepath.Join(t.TempDir(), "heavy-one.json"), "building", []string{"delivered"}, nil)
	heavyTwo := writeLaunchRoute(t, filepath.Join(t.TempDir(), "heavy-two.json"), "implementing", []string{"delivered"}, nil)
	light := writeLaunchRoute(t, filepath.Join(t.TempDir(), "light.json"), "reviewing", []string{"delivered"}, nil)
	writeRawQueue(t, storage,
		queuedRawRouteRow(1, heavyOne, "owner/project#1", "building"),
		queuedRawRouteRow(2, heavyTwo, "owner/project#2", "implementing-2"),
		queuedRawRouteRow(3, light, "owner/project#3", "reviewing"),
	)
	queue := openTestQueue(t, storage, now)
	limits := mustParseServerLimits(t, `{"version":1,"concurrency":{"maxActiveRoutes":4,"maxHeavySteps":1}}`)
	starter := &fakeLaunchStarter{}
	scheduler := testScheduler(t, queue, &fakeLaunchLeases{}, starter, now, 3, time.Second, time.Second)
	scheduler.SetServerLimits(limits)

	if err := scheduler.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	calls := starter.called()
	if len(calls) != 1 || calls[0].Route != heavyOne {
		t.Fatalf("first pass calls = %+v, want first heavy route", calls)
	}
	if second := entryByTicketFromQueue(t, queue, 2); second.Status != LaunchStatusQueued ||
		!strings.Contains(second.DeferredReason, "maxHeavySteps") {
		t.Fatalf("second heavy ticket = %+v, want queued heavy deferral", second)
	}
	if err := scheduler.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	calls = starter.called()
	if len(calls) != 2 || calls[1].Route != light {
		t.Fatalf("second pass calls = %+v, want light route while heavy cap is full", calls)
	}
	queue.MarkTerminal(1, "closed", StateKindTerminal, LaunchTerminal{
		Outcome: OutcomeDelivered, Delivered: true,
	}, now())
	if err := scheduler.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	calls = starter.called()
	if len(calls) != 3 || calls[2].Route != heavyTwo {
		t.Fatalf("post-completion calls = %+v, want deferred heavy route", calls)
	}
}

func writeMeminfoFile(t *testing.T, path string, availableKiB uint64) {
	t.Helper()
	body := fmt.Sprintf("MemTotal:        67108864 kB\nMemFree:         1024 kB\nMemAvailable:    %d kB\n", availableKiB)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestLaunchMemoryPressureDefersAndRecovers(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	route := writeLaunchRoute(t, filepath.Join(t.TempDir(), "route.json"), "planned", []string{"delivered"}, nil)
	queue := openTestQueue(t, storage, now)
	entry := enqueueRoute(t, queue, route, nil)
	meminfo := filepath.Join(t.TempDir(), "meminfo")
	writeMeminfoFile(t, meminfo, 8*1024*1024) // 8 GiB, below 12 GiB
	limits := mustParseServerLimits(t, `{"version":1,"host":{"minAvailableMemory":"12G"}}`)
	starter := &fakeLaunchStarter{}
	scheduler := testScheduler(t, queue, &fakeLaunchLeases{}, starter, now, 3, time.Second, time.Second)
	scheduler.SetServerLimits(limits)
	scheduler.SetMeminfoPath(meminfo)

	if err := scheduler.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(starter.called()) != 0 {
		t.Fatalf("memory-pressure pass claimed %+v, want deferral", starter.called())
	}
	got := entryByTicketFromQueue(t, queue, entry.Ticket)
	if got.Status != LaunchStatusQueued || !strings.Contains(got.DeferredReason, "minAvailableMemory") {
		t.Fatalf("deferred entry = %+v, want queued with minAvailableMemory reason", got)
	}
	writeMeminfoFile(t, meminfo, 16*1024*1024) // 16 GiB, above threshold
	if err := scheduler.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	calls := starter.called()
	if len(calls) != 1 || calls[0].Route != route {
		t.Fatalf("recovered pass calls = %+v, want one claim", calls)
	}
	got = entryByTicketFromQueue(t, queue, entry.Ticket)
	if got.Status != LaunchStatusRunning || got.DeferredReason != "" {
		t.Fatalf("recovered entry = %+v, want running with cleared deferral", got)
	}
}

func TestLaunchDisabledLimitsClearsStaleDeferral(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	route := writeLaunchRoute(t, filepath.Join(t.TempDir(), "route.json"), "planned", []string{"delivered"}, nil)
	row := queuedRawRouteRow(1, route, "owner/project#1", "planned")
	row["deferredReason"] = "server-limits:maxActiveRoutes"
	writeRawQueue(t, storage, row)
	queue := openTestQueue(t, storage, now)
	starter := &fakeLaunchStarter{}
	scheduler := testScheduler(t, queue, &fakeLaunchLeases{}, starter, now, 3, time.Second, time.Second)

	if err := scheduler.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if calls := starter.called(); len(calls) != 1 || calls[0].Route != route {
		t.Fatalf("disabled limits did not clear stale deferral: calls=%+v", calls)
	}
}

func TestLaunchMemoryPressureUnreadableMeminfoDefers(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	route := writeLaunchRoute(t, filepath.Join(t.TempDir(), "route.json"), "planned", []string{"delivered"}, nil)
	queue := openTestQueue(t, storage, now)
	entry := enqueueRoute(t, queue, route, nil)
	limits := mustParseServerLimits(t, `{"version":1,"host":{"minAvailableMemory":"12G"}}`)
	starter := &fakeLaunchStarter{}
	scheduler := testScheduler(t, queue, &fakeLaunchLeases{}, starter, now, 3, time.Second, time.Second)
	scheduler.SetServerLimits(limits)
	scheduler.SetMeminfoPath(filepath.Join(t.TempDir(), "missing-meminfo"))

	if err := scheduler.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(starter.called()) != 0 {
		t.Fatalf("unreadable meminfo claimed %+v, want fail-closed deferral", starter.called())
	}
	got := entryByTicketFromQueue(t, queue, entry.Ticket)
	if got.Status != LaunchStatusQueued || !strings.Contains(got.DeferredReason, "unavailable") {
		t.Fatalf("deferred entry = %+v, want queued with unavailable reason", got)
	}
}
