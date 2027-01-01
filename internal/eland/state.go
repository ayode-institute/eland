// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package eland

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// stateFileLimit bounds one local snapshot. Liveness and supervision files are
// single JSON objects, not append-only collections.
const stateFileLimit = 1 << 20

// recordOrigin says where a liveness or supervision snapshot came from. The
// local files are the storage-v2 source; the legacy Sassaby rows only serve old
// leaves that have no local snapshot yet.
type recordOrigin string

const (
	originNone   recordOrigin = ""
	originLocal  recordOrigin = "local"
	originLegacy recordOrigin = "legacy"
)

// resolveStateDir returns the issue state directory for one live instance. A
// ready row's @session.storage.stateDir is authoritative when present; old
// leaves fall back to <storage-root>/<project>/<issue>/state.
func resolveStateDir(session SessionRow, storageRoot string) string {
	if session.Storage != nil {
		if dir := strings.TrimSpace(session.Storage.StateDir); dir != "" && filepath.IsAbs(dir) {
			return filepath.Clean(dir)
		}
	}
	return derivedStateDir(storageRoot, session.Issue)
}

// derivedStateDir builds the issue state directory from the canonical issue and
// the leaf project. It returns "" when either part is unusable.
func derivedStateDir(storageRoot, issue string) string {
	if strings.TrimSpace(storageRoot) == "" {
		return ""
	}
	project, number, ok := splitIssueRef(issue)
	if !ok {
		return ""
	}
	return filepath.Join(storageRoot, project, number, "state")
}

// splitIssueRef splits owner/project#42 into the sanitized leaf project and the
// decimal issue number. Dots in the project become hyphens, matching the fleet's
// directory naming.
func splitIssueRef(issue string) (string, string, bool) {
	issue = strings.TrimSpace(issue)
	hash := strings.LastIndex(issue, "#")
	if hash <= 0 || hash == len(issue)-1 {
		return "", "", false
	}
	number := issue[hash+1:]
	if !decimal(number) {
		return "", "", false
	}
	reference := issue[:hash]
	slash := strings.LastIndex(reference, "/")
	project := sanitizeProject(reference[slash+1:])
	if project == "" || project == "." || project == ".." {
		return "", "", false
	}
	return project, number, true
}

// sanitizeProject keeps the characters the storage tree uses and replaces
// everything else, notably dots, with a hyphen.
func sanitizeProject(value string) string {
	var out strings.Builder
	out.Grow(len(value))
	for _, character := range value {
		switch {
		case character >= 'a' && character <= 'z',
			character >= 'A' && character <= 'Z',
			character >= '0' && character <= '9',
			character == '-', character == '_':
			out.WriteRune(character)
		default:
			out.WriteRune('-')
		}
	}
	return out.String()
}

func decimal(value string) bool {
	if value == "" {
		return false
	}
	for _, character := range value {
		if character < '0' || character > '9' {
			return false
		}
	}
	return true
}

// readLivenessSnapshot prefers state/liveness.json and falls back to the newest
// legacy @liveness row for this instance when the local file is absent or does
// not describe the instance.
func readLivenessSnapshot(leaf, stateDir, instance string) (*LivenessRow, recordOrigin) {
	if row, ok := readLocalLiveness(stateDir, instance); ok {
		return row, originLocal
	}
	if row, ok := readLiveness(leaf, instance); ok {
		return row, originLegacy
	}
	return nil, originNone
}

// readProgressSnapshot reads Hartebeest's semantic progress snapshot from the
// issue state directory. It has no legacy @progress fallback: older writers did
// not produce one, and the liveness row remains the fallback signal.
func readProgressSnapshot(stateDir, instance string) (*ProgressRow, recordOrigin) {
	if strings.TrimSpace(stateDir) == "" {
		return nil, originNone
	}
	var row ProgressRow
	if !readLocalSnapshot(filepath.Join(stateDir, "progress.json"), &row) {
		return nil, originNone
	}
	if row.Instance != "" && row.Instance != instance {
		return nil, originNone
	}
	return &row, originLocal
}

// readSupervisionSnapshot prefers state/supervision.json and falls back to the
// newest legacy @supervision row for this instance when the local file is
// absent or does not describe the instance.
func readSupervisionSnapshot(leaf, stateDir, instance string) (*SupervisionRow, recordOrigin) {
	if row, ok := readLocalSupervision(stateDir, instance); ok {
		return row, originLocal
	}
	if row, ok := readSupervision(leaf, instance); ok {
		return row, originLegacy
	}
	return nil, originNone
}

func readLocalLiveness(stateDir, instance string) (*LivenessRow, bool) {
	if strings.TrimSpace(stateDir) == "" {
		return nil, false
	}
	var row LivenessRow
	if !readLocalSnapshot(filepath.Join(stateDir, "liveness.json"), &row) {
		return nil, false
	}
	if row.Instance != "" && row.Instance != instance {
		return nil, false
	}
	return &row, true
}

func readLocalSupervision(stateDir, instance string) (*SupervisionRow, bool) {
	if strings.TrimSpace(stateDir) == "" {
		return nil, false
	}
	var row SupervisionRow
	if !readLocalSnapshot(filepath.Join(stateDir, "supervision.json"), &row) {
		return nil, false
	}
	if row.Instance != "" && row.Instance != instance {
		return nil, false
	}
	return &row, true
}

// readLocalSnapshot decodes one atomically replaced JSON object.
func readLocalSnapshot(path string, target any) bool {
	file, err := os.Open(path)
	if err != nil {
		return false
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || info.Size() > stateFileLimit {
		return false
	}
	body, err := io.ReadAll(io.LimitReader(file, stateFileLimit+1))
	if err != nil || len(body) > stateFileLimit {
		return false
	}
	return json.Unmarshal(body, target) == nil
}

// combineStateSource names the evidence Eland used in list_state: local
// snapshots, legacy Sassaby rows, both, or neither.
func combineStateSource(origins ...recordOrigin) string {
	local, legacy := false, false
	for _, origin := range origins {
		switch origin {
		case originLocal:
			local = true
		case originLegacy:
			legacy = true
		}
	}
	switch {
	case local && legacy:
		return "mixed"
	case local:
		return "local"
	case legacy:
		return "legacy"
	default:
		return ""
	}
}
