// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package registry

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/ayode-institute/eland/internal/view/records"
)

// Telemetry is one leaf's current provider/summary/tools records, with the
// provenance of each.
//
// The three are independent: a leaf can have a local provider journal and fall
// back to a legacy summary row, or the reverse. A Source is empty when no record
// was found, which is the caller's cue to omit that section rather than invent
// zeroes.
type Telemetry struct {
	// Dir is the telemetry directory the reader resolved, or "" when no local
	// telemetry directory exists.
	Dir string
	// Provider is the last finish row, if any.
	Provider *records.Provider
	// Summary is the last summary row, if any.
	Summary *records.Summary
	// Tools is the last tool row, if any.
	Tools *records.Tools

	ProviderSource Source
	SummarySource  Source
	ToolsSource    Source
}

// CurrentTelemetry reads the leaf's current provider finish, summary and tool
// rows.
//
// Local telemetry lives under the run's telemetry directory
// (`logs/<run-id>/telemetry/{provider,summary,tools}.jsonl`) and is
// authoritative when a file is present. The legacy `@provider`, `@summary` and
// `@tools` collections are read only for the half that is absent, so a leaf
// migrating from the old contract is read without inventing a stale turn. A
// present file with no finish row (a turn still in flight) is a definite "no
// finish yet", not a reason to fall back to an older legacy row.
func (l *Leaf) CurrentTelemetry() (Telemetry, error) {
	current := Telemetry{}
	dir, err := l.telemetryDir()
	if err != nil {
		return current, err
	}
	current.Dir = dir

	providerPresent, summaryPresent, toolsPresent := false, false, false
	if dir != "" {
		provider, present, err := readLastProviderFinish(filepath.Join(dir, "provider.jsonl"))
		if err != nil {
			return current, err
		}
		providerPresent = present
		if provider != nil {
			current.Provider, current.ProviderSource = provider, SourceLocal
		}

		summary, present, err := readLastSummary(filepath.Join(dir, "summary.jsonl"))
		if err != nil {
			return current, err
		}
		summaryPresent = present
		if summary != nil {
			current.Summary, current.SummarySource = summary, SourceLocal
		}

		tools, present, err := readLastTools(filepath.Join(dir, "tools.jsonl"))
		if err != nil {
			return current, err
		}
		toolsPresent = present
		if tools != nil {
			current.Tools, current.ToolsSource = tools, SourceLocal
		}
	}

	if !providerPresent {
		provider, err := l.LastProviderFinish()
		if err != nil {
			return current, err
		}
		if provider != nil {
			current.Provider, current.ProviderSource = provider, SourceLegacy
		}
	}
	if !summaryPresent {
		summary, err := l.Summary()
		if err != nil {
			return current, err
		}
		if summary != nil {
			current.Summary, current.SummarySource = summary, SourceLegacy
		}
	}
	if !toolsPresent {
		tools, err := l.Tools()
		if err != nil {
			return current, err
		}
		if tools != nil {
			current.Tools, current.ToolsSource = tools, SourceLegacy
		}
	}
	return current, nil
}

// telemetryDir resolves the local telemetry directory.
//
// The references the writer published are tried first: `storage.logDir` may name
// the telemetry directory itself or the run directory that contains it, and
// `storage.runDir/telemetry` is the third candidate. When no reference names a
// run, the issue directory's `logs/<run-id>/telemetry` is derived from the
// newest `@state.run`, or from the only run directory when exactly one exists.
// The first candidate that actually holds a telemetry file wins; no file means
// no local telemetry, and the caller falls back to the legacy collections.
func (l *Leaf) telemetryDir() (string, error) {
	storage, err := l.StorageRefs()
	if err != nil {
		return "", err
	}
	var candidates []string
	add := func(dir string) {
		if dir == "" {
			return
		}
		cleaned := filepath.Clean(dir)
		for _, known := range candidates {
			if known == cleaned {
				return
			}
		}
		candidates = append(candidates, cleaned)
	}

	if storage != nil {
		if storage.LogDir != "" {
			add(storage.LogDir)
			add(filepath.Join(storage.LogDir, "telemetry"))
		}
		if storage.RunDir != "" {
			add(filepath.Join(storage.RunDir, "telemetry"))
		}
	}
	if issueDir, ok := l.DerivedIssueDir(); ok {
		addIssueTelemetry(issueDir, l.latestRunID(), add)
	}
	if storage != nil && storage.IssueDir != "" && storage.RunDir == "" {
		addIssueTelemetry(storage.IssueDir, l.latestRunID(), add)
	}

	for _, dir := range candidates {
		if hasTelemetryFile(dir) {
			return dir, nil
		}
	}
	return "", nil
}

// addIssueTelemetry adds the derived run telemetry candidates for one issue
// directory.
func addIssueTelemetry(issueDir, runID string, add func(string)) {
	logsDir := filepath.Join(issueDir, "logs")
	if runID != "" {
		add(filepath.Join(logsDir, runID, "telemetry"))
		return
	}
	// No @state run id: use the only run directory that holds telemetry, and do
	// not guess when several could be current.
	if dir := onlyTelemetryRun(logsDir); dir != "" {
		add(dir)
	}
}

// onlyTelemetryRun returns the telemetry directory of the single run under logsDir
// that holds telemetry, or "" when none or several do.
func onlyTelemetryRun(logsDir string) string {
	entries, err := os.ReadDir(logsDir)
	if err != nil {
		return ""
	}
	found := ""
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		dir := filepath.Join(logsDir, entry.Name(), "telemetry")
		if !hasTelemetryFile(dir) {
			continue
		}
		if found != "" {
			return ""
		}
		found = dir
	}
	return found
}

// hasTelemetryFile reports whether dir holds at least one of the three telemetry
// journals.
func hasTelemetryFile(dir string) bool {
	for _, name := range []string{"provider.jsonl", "summary.jsonl", "tools.jsonl"} {
		if info, err := os.Stat(filepath.Join(dir, name)); err == nil && !info.IsDir() {
			return true
		}
	}
	return false
}

// TelemetryDir returns the resolved local telemetry directory, or "".
func (l *Leaf) TelemetryDir() string {
	dir, err := l.telemetryDir()
	if err != nil {
		return ""
	}
	return dir
}

// latestRunID returns the run id of the newest @state row, or "".
func (l *Leaf) latestRunID() string {
	route, err := l.LastRouteState()
	if err != nil || route == nil {
		return ""
	}
	return route.Run
}

// readLastProviderFinish scans the provider journal and keeps the last finish
// row. It returns whether the file exists, so a present journal with no finish
// row does not fall back to a legacy collection.
func readLastProviderFinish(path string) (*records.Provider, bool, error) {
	var last *records.Provider
	present, err := scanJSONLines(path, func(line []byte) error {
		row, err := records.DecodeProvider(line)
		if err != nil {
			return err
		}
		if row.Kind == records.ProviderFinish {
			candidate := row
			last = &candidate
		}
		return nil
	})
	return last, present, err
}

// readLastSummary scans the summary journal and keeps the last row.
func readLastSummary(path string) (*records.Summary, bool, error) {
	var last *records.Summary
	present, err := scanJSONLines(path, func(line []byte) error {
		row, err := records.DecodeSummary(line)
		if err != nil {
			return err
		}
		candidate := row
		last = &candidate
		return nil
	})
	return last, present, err
}

// readLastTools scans the tools journal and keeps the last row.
func readLastTools(path string) (*records.Tools, bool, error) {
	var last *records.Tools
	present, err := scanJSONLines(path, func(line []byte) error {
		row, err := records.DecodeTools(line)
		if err != nil {
			return err
		}
		candidate := row
		last = &candidate
		return nil
	})
	return last, present, err
}

// scanJSONLines streams one JSONL file, visiting each non-blank line. It reports
// whether the file exists; a missing file is an absence, not a failure.
func scanJSONLines(path string, visit func([]byte) error) (bool, error) {
	file, err := os.Open(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 64*1024), 8<<20)
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		if err := visit(append([]byte(nil), line...)); err != nil {
			return true, fmt.Errorf("%s: %w", path, err)
		}
	}
	if err := scanner.Err(); err != nil {
		return true, fmt.Errorf("%s: %w", path, err)
	}
	return true, nil
}
