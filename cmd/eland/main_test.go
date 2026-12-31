// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package main

import (
	"flag"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestRunRefusesMalformedServerLimits(t *testing.T) {
	path := filepath.Join(t.TempDir(), "server-limits.json")
	if err := os.WriteFile(path, []byte(`{"version":1,"step":`), 0o600); err != nil {
		t.Fatal(err)
	}
	oldArgs := os.Args
	oldCommandLine := flag.CommandLine
	defer func() {
		os.Args = oldArgs
		flag.CommandLine = oldCommandLine
	}()
	flag.CommandLine = flag.NewFlagSet("eland", flag.ContinueOnError)
	flag.CommandLine.SetOutput(io.Discard)
	os.Args = []string{"eland", "--server-limits", path}
	if code := run(); code != 2 {
		t.Fatalf("run() = %d, want 2 for malformed existing server-limits config", code)
	}
}

func TestRunRefusesHostLimitsWithoutSystemdRun(t *testing.T) {
	path := filepath.Join(t.TempDir(), "server-limits.json")
	body := `{"version":1,"host":{"cgroup":{"memoryHigh":"40G","memoryMax":"48G","memorySwapMax":"8G"}}}`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ELAND_HOST_SCOPE_ACTIVE", "")
	t.Setenv("PATH", t.TempDir())
	oldArgs := os.Args
	oldCommandLine := flag.CommandLine
	defer func() {
		os.Args = oldArgs
		flag.CommandLine = oldCommandLine
	}()
	flag.CommandLine = flag.NewFlagSet("eland", flag.ContinueOnError)
	flag.CommandLine.SetOutput(io.Discard)
	os.Args = []string{"eland", "--server-limits", path}
	if code := run(); code != 2 {
		t.Fatalf("run() = %d, want 2 when host limits are configured and systemd-run is unavailable", code)
	}
}

func TestStripOpenCodeEnvironment(t *testing.T) {
	t.Setenv("OPENCODE_SESSION_ID", "ses_fixture")
	t.Setenv("OPENCODE", "1")
	t.Setenv("OPENCODE_TERMINAL", "1")
	t.Setenv("ELAND_KEEP_TEST_VALUE", "keep")
	stripOpenCodeEnvironment()
	for _, name := range []string{"OPENCODE_SESSION_ID", "OPENCODE", "OPENCODE_TERMINAL"} {
		if value, ok := os.LookupEnv(name); ok {
			t.Fatalf("%s still present with value %q", name, value)
		}
	}
	if got := os.Getenv("ELAND_KEEP_TEST_VALUE"); got != "keep" {
		t.Fatalf("unrelated environment changed: %q", got)
	}
}
