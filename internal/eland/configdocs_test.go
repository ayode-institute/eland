// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package eland

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// The README is the configuration's only operator-facing reference; a file the
// code reads must be named there. This guard fails when a new one is added
// without documentation.
func TestReadmeNamesEveryConfigurationFile(t *testing.T) {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot locate the test source")
	}
	root := filepath.Join(filepath.Dir(file), "..", "..")
	raw, err := os.ReadFile(filepath.Join(root, "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	readme := string(raw)
	for _, name := range []string{
		"runtime.json",
		"registry.json",
		"~/.config/eland/registry.json",
		"~/.config/hartebeest/runtime.json",
		"~/.config/eland/jobs/config.json",
		"~/.config/server-limits.json",
	} {
		if !strings.Contains(readme, name) {
			t.Errorf("README does not name the configuration %q", name)
		}
	}
	if strings.Contains(readme, "~/.config/eland/runtime.json") {
		t.Error("README still documents the deprecated ~/.config/eland/runtime.json path")
	}
}
