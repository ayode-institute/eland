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
	"time"
)

const (
	// sessionWindow covers a leaf's ready, bound and stop rows for the instances
	// still active. A collection is append-only, so the active instance's rows are
	// at the end.
	sessionWindow = 1 << 20
	// recordWindow covers the newest rows of the ten-second collections.
	recordWindow = 256 << 10
)

// liveLink is one entry in <root>/_live. Key is the claim key and therefore the
// session row's liveKey; Leaf is the resolved issue leaf.
type liveLink struct {
	Key  string
	Leaf string
}

// discoverLive enumerates the Sassaby live claims. It reads nothing else: _live
// is the registry's own index of instances that currently hold a claim.
func discoverLive(root string) ([]liveLink, error) {
	liveRoot := filepath.Join(root, "_live")
	entries, err := os.ReadDir(liveRoot)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	links := make([]liveLink, 0, len(entries))
	for _, entry := range entries {
		if entry.Type()&os.ModeSymlink == 0 {
			continue
		}
		target, err := os.Readlink(filepath.Join(liveRoot, entry.Name()))
		if err != nil {
			continue
		}
		leaf := target
		if !filepath.IsAbs(leaf) {
			leaf = filepath.Join(liveRoot, target)
		}
		leaf = filepath.Clean(leaf)
		if !within(root, leaf) {
			continue
		}
		info, err := os.Stat(leaf)
		if err != nil || !info.IsDir() {
			continue
		}
		links = append(links, liveLink{Key: entry.Name(), Leaf: leaf})
	}
	return links, nil
}

// readSession selects the newest ready row for one claim key. A leaf can hold a
// worker and observer ready rows, so the claim key is the identity here, not the
// newest row in the collection.
func readSession(leaf, liveKey string) (SessionRow, bool) {
	lines := tailLines(filepath.Join(leaf, "@session"), sessionWindow)
	for index := len(lines) - 1; index >= 0; index-- {
		line := lines[index]
		var probe struct {
			Kind    string `json:"kind"`
			LiveKey string `json:"liveKey"`
		}
		if json.Unmarshal([]byte(line), &probe) != nil {
			continue
		}
		if probe.Kind != "ready" || probe.LiveKey != liveKey {
			continue
		}
		var row SessionRow
		if json.Unmarshal([]byte(line), &row) != nil || row.Instance == "" {
			continue
		}
		return row, true
	}
	return SessionRow{}, false
}

// readLiveness selects the newest liveness row for one instance. The row header
// carries the instance because a shared leaf interleaves worker and observer.
func readLiveness(leaf, instance string) (*LivenessRow, bool) {
	lines := tailLines(filepath.Join(leaf, "@liveness"), recordWindow)
	for index := len(lines) - 1; index >= 0; index-- {
		line := lines[index]
		var probe struct {
			Instance string `json:"instance"`
		}
		if json.Unmarshal([]byte(line), &probe) != nil || probe.Instance != instance {
			continue
		}
		var row LivenessRow
		if json.Unmarshal([]byte(line), &row) != nil {
			continue
		}
		return &row, true
	}
	return nil, false
}

// readSupervision selects the newest supervision row for one instance.
func readSupervision(leaf, instance string) (*SupervisionRow, bool) {
	lines := tailLines(filepath.Join(leaf, "@supervision"), recordWindow)
	for index := len(lines) - 1; index >= 0; index-- {
		line := lines[index]
		var probe struct {
			Instance string `json:"instance"`
		}
		if json.Unmarshal([]byte(line), &probe) != nil || probe.Instance != instance {
			continue
		}
		var row SupervisionRow
		if json.Unmarshal([]byte(line), &row) != nil {
			continue
		}
		return &row, true
	}
	return nil, false
}

// readLatestControl selects the newest @control row for one instance. Eland
// relies only on this Sassaby collection for current control state; the flat
// audit file is not a status source.
func readLatestControl(leaf, instance string) (*ControlRow, bool) {
	lines := tailLines(filepath.Join(leaf, "@control"), recordWindow)
	for index := len(lines) - 1; index >= 0; index-- {
		line := lines[index]
		var probe struct {
			Instance string `json:"instance"`
		}
		if json.Unmarshal([]byte(line), &probe) != nil {
			continue
		}
		if instance != "" && probe.Instance != "" && probe.Instance != instance {
			continue
		}
		var row ControlRow
		if json.Unmarshal([]byte(line), &row) != nil || row.State == "" {
			continue
		}
		return &row, true
	}
	return nil, false
}

// readLatestIntervention finds the newest @interventions row for an instance so
// a restarted Eland does not wake the same instance again inside its cooldown.
func readLatestIntervention(leaf, instance string) (InterventionRow, bool) {
	lines := tailLines(filepath.Join(leaf, "@interventions"), recordWindow)
	for index := len(lines) - 1; index >= 0; index-- {
		line := lines[index]
		var probe struct {
			Instance string `json:"instance"`
		}
		if json.Unmarshal([]byte(line), &probe) != nil || probe.Instance != instance {
			continue
		}
		var row InterventionRow
		if json.Unmarshal([]byte(line), &row) != nil {
			continue
		}
		return row, true
	}
	return InterventionRow{}, false
}

// tailLines reads a bounded end of a Sassaby collection and skips the version
// trailer. A window that starts mid-line yields one undecodable line, which the
// callers skip.
func tailLines(path string, window int64) []string {
	file, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil
	}
	start := info.Size() - window
	if start < 0 {
		start = 0
	}
	if _, err := file.Seek(start, io.SeekStart); err != nil {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(file, window))
	if err != nil {
		return nil
	}
	lines := strings.Split(string(data), "\n")
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" || strings.Contains(line, `"_metadata"`) {
			continue
		}
		out = append(out, line)
	}
	return out
}

// parseInstant reads the fleet's RFC 3339 timestamps.
func parseInstant(raw string) (time.Time, bool) {
	if strings.TrimSpace(raw) == "" {
		return time.Time{}, false
	}
	parsed, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		return time.Time{}, false
	}
	return parsed, true
}

// fresh reports whether a row was published within the staleness allowance.
func fresh(now time.Time, raw string, staleAfter time.Duration) bool {
	published, ok := parseInstant(raw)
	if !ok {
		return false
	}
	age := now.Sub(published)
	return age >= -5*time.Second && age <= staleAfter
}

// within is the containment check for a resolved live target.
func within(root, path string) bool {
	return path == root || strings.HasPrefix(path, strings.TrimSuffix(root, string(filepath.Separator))+string(filepath.Separator))
}

// readSessionByReadyFile finds the ready row whose control handle is the given
// ready file. Start uses it after readiness to learn the instance and agent that
// were assigned to the envelope.
func readSessionByReadyFile(leaf, readyFile string) (SessionRow, bool) {
	lines := tailLines(filepath.Join(leaf, "@session"), sessionWindow)
	for index := len(lines) - 1; index >= 0; index-- {
		var probe struct {
			Kind      string `json:"kind"`
			ReadyFile string `json:"readyFile"`
		}
		if json.Unmarshal([]byte(lines[index]), &probe) != nil {
			continue
		}
		if probe.Kind != "ready" || probe.ReadyFile != readyFile {
			continue
		}
		var row SessionRow
		if json.Unmarshal([]byte(lines[index]), &row) != nil || row.Instance == "" {
			continue
		}
		return row, true
	}
	return SessionRow{}, false
}
