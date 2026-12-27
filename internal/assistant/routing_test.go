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

func routingDocument() string {
	return `{
  "providers": {
    "alpha": {"models": {"assistant-high": {"id": "deepseek/deepseek-v4.1-flash-1214", "context_window_tokens": 1048576, "parameters": {"reasoning": {"effort": "high"}}}}},
    "beta":  {"models": {"assistant-high": {"id": "deepseek/deepseek-v4.1-flash-1214", "context_window_tokens": 1048576, "parameters": {"reasoning": {"effort": "high"}}}}}
  },
  "agents": {
    "oribi-assistant": {"selection": "price", "choices": [
      {"provider": "alpha", "model": "assistant-high"},
      {"provider": "beta", "model": "assistant-high"}
    ]}
  }
}`
}

func TestValidateRoutingPinsOneModelAcrossProviders(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agents.json")
	writeFile(t, path, routingDocument())
	route, err := ValidateRouting(path, "oribi-assistant", "deepseek/deepseek-v4.1-flash-1214", "high")
	if err != nil {
		t.Fatal(err)
	}
	if route.ModelID != "deepseek/deepseek-v4.1-flash-1214" || route.Effort != "high" ||
		len(route.Providers) != 2 || route.Providers[0] != "alpha" || route.Providers[1] != "beta" {
		t.Fatalf("route = %+v", route)
	}
	// The config may name the model without its provider namespace.
	if _, err := ValidateRouting(path, "oribi-assistant", "deepseek-v4.1-flash-1214", "high"); err != nil {
		t.Fatalf("unprefixed model: %v", err)
	}
}

func TestValidateRoutingRefusesAMismatch(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agents.json")
	writeFile(t, path, routingDocument())
	for _, tc := range []struct{ name, role, model, effort, want string }{
		{"role", "missing", "deepseek/deepseek-v4.1-flash-1214", "high", "no"},
		{"model", "oribi-assistant", "other/model", "high", "not the configured model"},
		{"effort", "oribi-assistant", "deepseek/deepseek-v4.1-flash-1214", "low", "effort"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ValidateRouting(path, tc.role, tc.model, tc.effort); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("ValidateRouting = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestValidateReport(t *testing.T) {
	path := filepath.Join(t.TempDir(), "report.json")
	writeFile(t, path, `{"mode":"live","config_sha256":"x","diagnostics":[],"models":[{}],"providers":[{}]}`)
	if err := ValidateReport(path); err != nil {
		t.Fatal(err)
	}
	writeFile(t, path, `{"mode":"offline","diagnostics":[],"models":[{}],"providers":[{}]}`)
	if err := ValidateReport(path); err == nil || !strings.Contains(err.Error(), "live") {
		t.Fatalf("ValidateReport = %v, want a live-mode refusal", err)
	}
}

func TestWriteInstructionsHashesTheRoleDocument(t *testing.T) {
	dir := t.TempDir()
	manifest, err := WriteInstructions(dir, "oribi-assistant", []byte("You are the assistant.\n"))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(manifest)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	for _, want := range []string{`"role": "oribi-assistant"`, `"path": "role.md"`, `"sha256":`, `"entrypoints"`} {
		if !strings.Contains(text, want) {
			t.Fatalf("manifest lacks %q:\n%s", want, text)
		}
	}
}
