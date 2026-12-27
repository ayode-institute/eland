// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package assistant

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// WriteInstructions publishes the role document and a Blesbok-v1 manifest
// beside it. The manifest names the configured role and hashes the exact bytes
// the assistant will be given.
func WriteInstructions(dir, role string, roleDocument []byte) (string, error) {
	if len(roleDocument) == 0 {
		return "", fmt.Errorf("%w: role document is empty", ErrConfig)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("create assistant instructions: %w", err)
	}
	rolePath := filepath.Join(dir, "role.md")
	if err := os.WriteFile(rolePath, roleDocument, 0o600); err != nil {
		return "", fmt.Errorf("write assistant role document: %w", err)
	}
	sum := sha256.Sum256(roleDocument)
	manifest := map[string]any{
		"version": 1,
		"role":    role,
		"sources": []map[string]any{{"id": "assistant", "root": "."}},
		"files": []map[string]any{{
			"id": "role", "source": "assistant", "path": "role.md", "sha256": hex.EncodeToString(sum[:]),
		}},
		"entrypoints": []string{"role"},
		"order":       []string{"role"},
		"references":  []map[string]any{},
	}
	raw, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return "", fmt.Errorf("encode assistant instructions: %w", err)
	}
	path := filepath.Join(dir, "manifest.json")
	if err := os.WriteFile(path, append(raw, '\n'), 0o600); err != nil {
		return "", fmt.Errorf("write assistant instructions manifest: %w", err)
	}
	return path, nil
}
