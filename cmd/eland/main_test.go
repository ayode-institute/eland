// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package main

import (
	"os"
	"testing"
)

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
