// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

// Package verify checks a registry tree against the invariants the writers must
// keep, including the storage v2 route, storage-reference and collection rules.
//
// Every finding is pass, fail or indeterminate, and indeterminate is never
// reported as a pass. Several invariants — that no secret was written, that a
// delta was deduplicated — cannot be established by reading rows at all; those
// are reported indeterminate with the reason, because a monitor that reports an
// unprovable invariant as passed is worse than one that reports nothing.
package verify

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/ayode-institute/eland/internal/view/address"
	"github.com/ayode-institute/eland/internal/view/records"
	"github.com/ayode-institute/eland/internal/view/registry"
	"github.com/ayode-institute/eland/internal/view/sassaby"
)

// Status is the outcome of one invariant check.
type Status string

const (
	// Pass means the invariant held everywhere it was checked.
	Pass Status = "pass"
	// Fail means a checked row broke the invariant.
	Fail Status = "fail"
	// Indeterminate means the invariant cannot be established from the rows.
	Indeterminate Status = "indeterminate"
)

// Invariant names the contract rule a finding is about.
type Invariant string

const (
	InvOneFilePerCollection Invariant = "one-file-per-collection"
	InvLeafTotality         Invariant = "leaf-totality"
	InvLeafIdentity         Invariant = "leaf-identity"
	InvMonotonicity         Invariant = "monotonicity"
	InvCadence              Invariant = "cadence"
	InvClassification       Invariant = "classification"
	InvLiveTotality         Invariant = "live-totality"
	InvNoParallelStorage    Invariant = "no-parallel-storage"
	InvInterventions        Invariant = "interventions-recorded"
	InvNoSecrets            Invariant = "no-secrets"

	// InvStateSequence is the `@state` sequence and from-to continuity rule.
	InvStateSequence Invariant = "state-sequence"
	// InvStateTerminal is the `@state` terminal-row rule.
	InvStateTerminal Invariant = "state-terminal"
	// InvStorageRefs is the rule that a new leaf's ready rows publish usable
	// storage references.
	InvStorageRefs Invariant = "storage-references"
	// InvNoTelemetry is the rule that a new leaf carries no telemetry
	// collections: the raw telemetry belongs under the storage tree.
	InvNoTelemetry Invariant = "no-telemetry-collections"
	// InvNoProjection is the rule that neither projection-v1 nor registry-v2
	// appears anywhere a reader can see.
	InvNoProjection Invariant = "no-projection-directories"
)

// Options selects the contract a verification pass applies. The retired
// legacy-only verification surface is gone; storage v2 is the only contract.
type Options struct{}

// Finding is one invariant's result for one leaf, or for the root when Leaf is
// empty.
type Finding struct {
	Invariant Invariant `json:"invariant"`
	Status    Status    `json:"status"`
	Leaf      string    `json:"leaf,omitempty"`
	Detail    string    `json:"detail,omitempty"`
	// Advisory marks a finding this reader cannot establish and therefore does
	// not let decide the exit code. It is still printed: an invariant nobody
	// checked must be visible, and it is never reported as a pass.
	Advisory bool `json:"advisory,omitempty"`
}

// Report is a whole verification pass.
type Report struct {
	Root     string    `json:"root"`
	Leaves   int       `json:"leaves"`
	Findings []Finding `json:"findings"`
}

// Worst returns the most severe status among the findings that decide the
// result. An advisory finding never decides it, because a check that cannot be
// performed would otherwise make the guard permanently red and therefore
// useless; its absence from this sum is why it is printed separately.
func (r Report) Worst() (Status, bool) {
	worst, any := Pass, false
	for _, finding := range r.Findings {
		if finding.Advisory {
			continue
		}
		if finding.Status == Fail {
			return Fail, true
		}
		if finding.Status == Indeterminate {
			worst = Indeterminate
		}
		any = true
	}
	return worst, any
}

// Advisories returns the findings that did not decide the result.
func (r Report) Advisories() []Finding {
	var advisories []Finding
	for _, finding := range r.Findings {
		if finding.Advisory {
			advisories = append(advisories, finding)
		}
	}
	return advisories
}

// livenessCadence is the interval the contract requires between `@liveness` rows.
const livenessCadence = 10 * time.Second

// deltaWindow is the window a `@provider` delta row covers.
const deltaWindow = 5 * time.Second

// declaredSecrets are key names no row may carry. The list is deliberately
// short and exact: a broad pattern would refuse ordinary vocabulary.
var declaredSecret = map[string]bool{
	"authorization": true, "cookie": true, "api_key": true, "apikey": true,
	"secret": true, "password": true, "bearer": true, "private_key": true,
}

// Run walks the tree and reports under the storage v2 contract, accepting
// legacy leaves that still carry @liveness/@supervision.
func Run(root *registry.Root) (Report, error) {
	return RunWith(root, Options{})
}

// RunWith walks the tree and reports under the selected contract.
func RunWith(root *registry.Root, options Options) (Report, error) {
	report := Report{Root: root.Path()}

	for _, invariant := range []Invariant{InvOneFilePerCollection, InvNoParallelStorage, InvNoProjection} {
		finding, err := checkRoot(root, invariant)
		if err != nil {
			return report, err
		}
		report.Findings = append(report.Findings, finding)
	}
	// A check that could not read the tree must not report a pass.
	report.Findings = append(report.Findings, Finding{
		Invariant: InvNoSecrets,
		Status:    Indeterminate,
		Advisory:  true,
		Detail:    "a reader cannot prove the absence of secrets in rows it did not write; retain the store privately and audit the writers",
	})
	// The invisible half of the intervention rule: an attempt that leaves no row
	// is indistinguishable from an attempt nobody made.
	report.Findings = append(report.Findings, Finding{
		Invariant: InvInterventions,
		Status:    Indeterminate,
		Advisory:  true,
		Detail:    "an attempt that left no row is indistinguishable from no attempt; only the writers can prove every attempt was recorded",
	})

	live, err := root.LiveLinks()
	if err != nil {
		return report, err
	}
	report.Findings = append(report.Findings, checkLiveTotality(root, live))

	leaves, err := root.Leaves()
	if err != nil {
		return report, err
	}
	report.Leaves = len(leaves)
	cadenceExercised, stateExercised := false, false
	legacyLeaves := 0
	for _, leaf := range leaves {
		findings, kind, err := checkLeaf(leaf)
		if err != nil {
			return report, err
		}
		if kind == leafLegacy {
			legacyLeaves++
		}
		for _, finding := range findings {
			switch finding.Invariant {
			case InvCadence:
				cadenceExercised = true
			case InvStateSequence:
				if finding.Status == Pass || finding.Status == Fail {
					stateExercised = true
				}
			}
		}
		report.Findings = append(report.Findings, findings...)
	}
	if !cadenceExercised {
		// Silence here would read as a pass. The cadence rule was never measured,
		// so the report says so rather than leaving the invariant out.
		report.Findings = append(report.Findings, Finding{
			Invariant: InvCadence, Status: Indeterminate,
			Detail: "cadence was not exercised: no leaf carried two @liveness rows, so the interval was never measured",
		})
	}
	if !stateExercised {
		report.Findings = append(report.Findings, Finding{
			Invariant: InvStateSequence, Status: Indeterminate,
			Detail: "no new-contract leaf carried @state rows, so the route sequence was never measured",
		})
	}
	if legacyLeaves > 0 {
		report.Findings = append(report.Findings, Finding{
			Invariant: InvStateSequence, Status: Indeterminate, Advisory: true,
			Detail: fmt.Sprintf("%d legacy leaf(leaves) carry no @state and are read under the legacy contract; their @liveness/@supervision collections are not a failure", legacyLeaves),
		})
	}
	return report, nil
}

func checkRoot(root *registry.Root, invariant Invariant) (Finding, error) {
	entries, err := os.ReadDir(root.Path())
	if err != nil {
		return Finding{}, err
	}
	switch invariant {
	case InvOneFilePerCollection:
		// A collection is a file. A chunk directory where a collection file is
		// expected is the retired format's shape, and it returns EINVAL when a
		// reader addresses it as a collection.
		for _, entry := range entries {
			if entry.IsDir() && !strings.HasPrefix(entry.Name(), "_") {
				continue
			}
			if !entry.IsDir() && strings.HasPrefix(entry.Name(), "@") {
				return Finding{Invariant: invariant, Status: Fail,
					Detail: fmt.Sprintf("root holds the collection %q; collections belong in a leaf", entry.Name())}, nil
			}
		}
		return Finding{Invariant: invariant, Status: Pass, Detail: "no collection files or chunk directories at the root"}, nil
	case InvNoParallelStorage:
		for _, entry := range entries {
			if !entry.IsDir() || entry.Name() != "agents" {
				continue
			}
			return Finding{Invariant: invariant, Status: Fail,
				Detail: `root holds a parallel "agents" tree; a per-role view is built from _index/@agents, never from a second copy of every row`}, nil
		}
		return Finding{Invariant: invariant, Status: Pass, Detail: "no parallel per-role storage at the root"}, nil
	case InvNoProjection:
		for _, entry := range entries {
			if entry.IsDir() && legacyMarkers[entry.Name()] {
				return Finding{Invariant: invariant, Status: Fail,
					Detail: fmt.Sprintf("root holds the retired publication directory %q; storage v2 forbids projection-v1 and registry-v2 anywhere under the registry", entry.Name())}, nil
			}
		}
		return Finding{Invariant: invariant, Status: Pass, Detail: "no projection-v1 or registry-v2 directory at the root"}, nil
	}
	return Finding{}, fmt.Errorf("unknown root invariant %s", invariant)
}

// legacyMarkers are the retired directory names the storage v2 contract removes.
var legacyMarkers = map[string]bool{
	"projection-v1": true,
	"registry-v2":   true,
}

func checkLiveTotality(root *registry.Root, live []registry.Live) Finding {
	var problems []string
	for _, entry := range live {
		if entry.Err != nil {
			// A dangling link is a link; its instance is treated as ended. It is a
			// finding about staleness, not a failure to check.
			problems = append(problems, fmt.Sprintf("%s: %v", entry.Key, entry.Err))
			continue
		}
		session, err := entry.Leaf.Session()
		if err != nil {
			problems = append(problems, fmt.Sprintf("%s: %v", entry.Key, err))
			continue
		}
		if session != nil && session.Kind == records.SessionStop {
			problems = append(problems, fmt.Sprintf("%s: leaf records a stop but the link survives", entry.Key))
		}
	}
	for _, problem := range problems {
		if strings.Contains(problem, "survives") {
			return Finding{Invariant: InvLiveTotality, Status: Fail, Detail: strings.Join(problems, "; ")}
		}
	}
	if len(problems) > 0 {
		return Finding{Invariant: InvLiveTotality, Status: Indeterminate, Detail: strings.Join(problems, "; ")}
	}
	return Finding{Invariant: InvLiveTotality, Status: Pass,
		Detail: fmt.Sprintf("%d link(s); none outlives its @session stop", len(live))}
}

// leafKind is the contract a leaf is judged against.
type leafKind int

const (
	leafLegacy leafKind = iota
	leafCurrent
)

// checkLeaf checks one leaf and reports which contract it was judged against.
func checkLeaf(leaf *registry.Leaf) ([]Finding, leafKind, error) {
	collections, err := leaf.Collections()
	if err != nil {
		return nil, leafLegacy, err
	}
	present := make(map[string]bool, len(collections))
	for _, name := range collections {
		present[name] = true
	}

	var findings []Finding
	// Every entry a leaf publishes is a collection file, and nothing else. A
	// directory where a collection belongs is the retired chunked shape.
	var chunkDirs, projectionDirs []string
	entries, err := os.ReadDir(leaf.Path)
	if err != nil {
		return nil, leafLegacy, err
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		if legacyMarkers[entry.Name()] {
			projectionDirs = append(projectionDirs, entry.Name())
		}
		chunkDirs = append(chunkDirs, entry.Name())
	}
	if len(chunkDirs) > 0 {
		findings = append(findings, Finding{
			Invariant: InvOneFilePerCollection, Status: Fail, Leaf: leaf.Rel,
			Detail: fmt.Sprintf("chunk directories where collection files belong: %s", strings.Join(chunkDirs, ", ")),
		})
	} else {
		findings = append(findings, Finding{Invariant: InvOneFilePerCollection, Status: Pass, Leaf: leaf.Rel,
			Detail: fmt.Sprintf("%d collection file(s), no chunk directories", len(collections))})
	}
	if len(projectionDirs) > 0 {
		findings = append(findings, Finding{
			Invariant: InvNoProjection, Status: Fail, Leaf: leaf.Rel,
			Detail: fmt.Sprintf("retired publication directories in the leaf: %s", strings.Join(projectionDirs, ", ")),
		})
	}

	// Read every collection once and check the row-level invariants.
	rows := map[string][]json.RawMessage{}
	for _, name := range collections {
		data, err := sassaby.All(filepath.Join(leaf.Path, name))
		if err != nil {
			if errors.Is(err, sassaby.ErrNoRecord) {
				continue
			}
			return nil, leafLegacy, err
		}
		for _, row := range data {
			rows[name] = append(rows[name], json.RawMessage(row.Bytes))
		}
	}

	kind := classifyLeaf(rows, present)
	if kind == leafCurrent {
		findings = append(findings, checkNoTelemetry(leaf, present)...)
		findings = append(findings, checkStorageRefs(leaf, rows)...)
		findings = append(findings, checkStateSequence(leaf, rows)...)
		if present["@result"] {
			findings = append(findings, Finding{
				Invariant: InvStateTerminal, Status: Fail, Leaf: leaf.Rel,
				Detail: "the leaf carries a separate @result collection; the last @state row is the result, and there is no @result",
			})
		}
	} else {
		findings = append(findings, checkLegacyOnly(leaf, present)...)
	}

	findings = append(findings, checkTotality(leaf, rows)...)
	findings = append(findings, checkLivenessCadence(leaf, rows)...)
	findings = append(findings, checkMonotonicity(leaf, rows)...)
	findings = append(findings, checkProvider(leaf, rows)...)
	findings = append(findings, checkInterventions(leaf, rows)...)
	return findings, kind, nil
}

// classifyLeaf decides which contract a leaf was written under.
//
// A new leaf publishes `@state`, and its ready rows publish storage references.
// A legacy leaf has neither and keeps @liveness/@supervision; it is accepted as
// it is rather than failed for carrying the collections the new contract removed.
func classifyLeaf(rows map[string][]json.RawMessage, present map[string]bool) leafKind {
	if present["@state"] || len(rows["@state"]) > 0 {
		return leafCurrent
	}
	for _, raw := range rows["@session"] {
		var row records.Session
		if err := json.Unmarshal(raw, &row); err != nil {
			continue
		}
		if row.Storage != nil {
			return leafCurrent
		}
	}
	return leafLegacy
}

// telemetryCollections are the collections the storage v2 contract removes from
// a new leaf. Their contents belong under the storage tree, not in Sassaby.
var telemetryCollections = []string{"@liveness", "@supervision", "@provider", "@tools", "@summary"}

// checkNoTelemetry reports a new leaf that still writes a removed collection.
func checkNoTelemetry(leaf *registry.Leaf, present map[string]bool) []Finding {
	var found []string
	for _, name := range telemetryCollections {
		if present[name] {
			found = append(found, name)
		}
	}
	status, detail := Pass, "no telemetry collection in the leaf; telemetry lives under the storage tree"
	if len(found) > 0 {
		status = Fail
		detail = fmt.Sprintf("new-contract leaf carries removed telemetry collection(s): %s", strings.Join(found, ", "))
	}
	return []Finding{{Invariant: InvNoTelemetry, Status: status, Leaf: leaf.Rel, Detail: detail}}
}

// checkLegacyOnly reports the legacy leaf as read, not as a failure. It is an
// advisory because the reader can still answer every question the leaf records.
func checkLegacyOnly(leaf *registry.Leaf, present map[string]bool) []Finding {
	var carried []string
	for _, name := range telemetryCollections {
		if present[name] {
			carried = append(carried, name)
		}
	}
	if len(carried) == 0 {
		return nil
	}
	return []Finding{{
		Invariant: InvNoTelemetry, Status: Indeterminate, Advisory: true, Leaf: leaf.Rel,
		Detail: fmt.Sprintf("legacy leaf carries %s; accepted under the legacy contract", strings.Join(carried, ", ")),
	}}
}

// checkStorageRefs checks that a new leaf's ready rows publish the storage paths
// the reader needs, and that those paths agree with each other.
func checkStorageRefs(leaf *registry.Leaf, rows map[string][]json.RawMessage) []Finding {
	var problems []string
	ready, withStorage := 0, 0
	for index, raw := range rows["@session"] {
		var row records.Session
		if err := json.Unmarshal(raw, &row); err != nil {
			problems = append(problems, fmt.Sprintf("@session[%d]: %v", index, err))
			continue
		}
		if row.Kind != records.SessionReady {
			continue
		}
		ready++
		if row.Storage == nil {
			problems = append(problems, fmt.Sprintf("@session[%d] is a ready row with no storage references", index))
			continue
		}
		withStorage++
		if missing := row.Storage.Missing(); missing != "" {
			problems = append(problems, fmt.Sprintf("@session[%d].storage omits %s", index, missing))
			continue
		}
		if relative := row.Storage.Relative(); relative != "" {
			problems = append(problems, fmt.Sprintf("@session[%d].storage.%s is relative; storage paths must be absolute", index, relative))
		}
		if stateDir := filepath.Join(row.Storage.IssueDir, "state"); row.Storage.StateDir != stateDir {
			problems = append(problems, fmt.Sprintf("@session[%d].storage.stateDir %q is not %q", index, row.Storage.StateDir, stateDir))
		}
		if !within(row.Storage.IssueDir, row.Storage.Root) {
			problems = append(problems, fmt.Sprintf("@session[%d].storage.issueDir is not inside root", index))
		}
		for _, part := range []struct{ name, dir, parent string }{
			{"runDir", row.Storage.RunDir, filepath.Join(row.Storage.IssueDir, "logs")},
			{"logDir", row.Storage.LogDir, filepath.Join(row.Storage.IssueDir, "logs")},
			{"plansDir", row.Storage.PlansDir, filepath.Join(row.Storage.IssueDir, "plans")},
			{"evidenceDir", row.Storage.EvidenceDir, filepath.Join(row.Storage.IssueDir, "evidence")},
		} {
			if !within(part.dir, part.parent) {
				problems = append(problems, fmt.Sprintf("@session[%d].storage.%s %q is not inside %q", index, part.name, part.dir, part.parent))
			}
		}
		if issue, err := address.Parse(row.Issue.String()); err == nil {
			if got := filepath.Base(row.Storage.IssueDir); got != strconv.FormatInt(issue.Number, 10) {
				problems = append(problems, fmt.Sprintf("@session[%d].storage.issueDir names issue %q, but the row names #%d", index, got, issue.Number))
			}
		}
	}
	switch {
	case len(problems) > 0:
		return []Finding{{Invariant: InvStorageRefs, Status: Fail, Leaf: leaf.Rel, Detail: strings.Join(problems, "; ")}}
	case ready == 0:
		return []Finding{{Invariant: InvStorageRefs, Status: Indeterminate, Leaf: leaf.Rel,
			Detail: "the new leaf records no ready @session row, so its storage references were never measured"}}
	}
	return []Finding{{Invariant: InvStorageRefs, Status: Pass, Leaf: leaf.Rel,
		Detail: fmt.Sprintf("%d ready row(s), %d carrying complete storage references", ready, withStorage)}}
}

// within reports whether path is inside parent (or equal to it).
func within(path, parent string) bool {
	rel, err := filepath.Rel(parent, path)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// checkStateSequence applies the `@state` history rules: sequence increases
// globally per issue leaf, each visit starts where the previous visit IN THE SAME
// RUN ended, and no row for a run follows that run's terminal row.
//
// A leaf is per issue, and an issue can be re-run. A new run may start at any
// route state after the previous run ended, and its sequence continues the
// leaf's global counter rather than restarting.
func checkStateSequence(leaf *registry.Leaf, rows map[string][]json.RawMessage) []Finding {
	rawRows := rows["@state"]
	if len(rawRows) == 0 {
		return []Finding{{Invariant: InvStateSequence, Status: Indeterminate, Leaf: leaf.Rel,
			Detail: "the new leaf has no @state rows yet; the route history was not measured"}}
	}
	var sequenceProblems, terminalProblems []string
	var maxSeq uint64
	seqKnown := false
	lastByRun := map[string]records.RouteState{}
	terminalAt := map[string]int{}
	for index, raw := range rawRows {
		row, err := records.DecodeRouteState(raw)
		if err != nil {
			sequenceProblems = append(sequenceProblems, fmt.Sprintf("@state[%d]: %v", index, err))
			continue
		}
		if seqKnown && row.Seq <= maxSeq {
			sequenceProblems = append(sequenceProblems, fmt.Sprintf("@state[%d].seq %d did not increase past %d", index, row.Seq, maxSeq))
		}
		// Gaps are allowed: a new run continues the leaf's global counter after
		// the previous run ended, so the next seq need not be contiguous.
		if !seqKnown || row.Seq > maxSeq {
			maxSeq = row.Seq
		}
		seqKnown = true

		run := row.Run
		if previous, seen := lastByRun[run]; seen && row.From != previous.To {
			sequenceProblems = append(sequenceProblems, fmt.Sprintf(
				"run %q: @state[%d] starts at %q but the previous row for that run ended at %q",
				run, index, row.From, previous.To))
		}
		if at, terminated := terminalAt[run]; terminated {
			terminalProblems = append(terminalProblems, fmt.Sprintf(
				"run %q: @state[%d] follows that run's terminal row at @state[%d]",
				run, index, at))
		}
		if row.Terminal {
			terminalAt[run] = index
		}
		lastByRun[run] = row
	}

	status, detail := Pass, fmt.Sprintf(
		"%d transition(s) across %d run(s); seq increases and each run's visits are continuous",
		len(rawRows), len(lastByRun))
	if len(sequenceProblems) > 0 {
		status, detail = Fail, strings.Join(sequenceProblems, "; ")
	}

	terminalStatus, terminalDetail := Pass, "no terminal row recorded; no run continued past an ending"
	if len(terminalAt) > 0 {
		terminalDetail = fmt.Sprintf("%d run(s) reached a terminal row; no row for a run follows it", len(terminalAt))
	}
	if len(terminalProblems) > 0 {
		terminalStatus = Fail
		terminalDetail = strings.Join(terminalProblems, "; ")
	}
	return []Finding{
		{Invariant: InvStateSequence, Status: status, Leaf: leaf.Rel, Detail: detail},
		{Invariant: InvStateTerminal, Status: terminalStatus, Leaf: leaf.Rel, Detail: terminalDetail},
	}
}

// checkInterventions applies the rules a recorded attempt must keep.
//
// A row is read as the union of both writers' vocabularies. A contract kind row
// (nudge/steer/interrupt) is validated against the contract. An Eland action row
// (wake-issued, start-issued, adopted, ...) is a lifecycle fact and is accepted as
// recorded; only the contract rows carry the nudge/steer rules. Help rows are
// counted for the summary; other actions are counted apart so the report does not
// call them attempts.
//
// Only rows that exist can be checked. That every attempt produced a row is the
// other half of the invariant, and it is not provable from the tree at all — Run
// reports that half as a permanent advisory so the gap is visible rather than
// silently assumed.
func checkInterventions(leaf *registry.Leaf, rows map[string][]json.RawMessage) []Finding {
	var problems []string
	var delivered, failed, actions int
	for index, raw := range rows["@interventions"] {
		var logRow records.InterventionLog
		if err := json.Unmarshal(raw, &logRow); err != nil {
			problems = append(problems, fmt.Sprintf("@interventions[%d]: %v", index, err))
			continue
		}
		switch {
		case logRow.Kind != "":
			var row records.Intervention
			if err := json.Unmarshal(raw, &row); err != nil {
				problems = append(problems, fmt.Sprintf("@interventions[%d]: %v", index, err))
				continue
			}
			if detail := row.Validate(); detail != "" {
				problems = append(problems, fmt.Sprintf("@interventions[%d]: %s", index, detail))
			}
			if logRow.Delivered() {
				delivered++
			} else {
				failed++
			}
		case logRow.Action != "":
			if logRow.IsHelp() {
				if logRow.Delivered() {
					delivered++
				} else {
					failed++
				}
			} else {
				actions++
			}
		default:
			problems = append(problems, fmt.Sprintf("@interventions[%d] carries neither a kind nor an action", index))
		}
	}
	if len(problems) > 0 {
		return []Finding{{Invariant: InvInterventions, Status: Fail, Leaf: leaf.Rel, Detail: strings.Join(problems, "; ")}}
	}
	if len(rows["@interventions"]) == 0 {
		return []Finding{{Invariant: InvInterventions, Status: Pass, Leaf: leaf.Rel,
			Detail: "no attempt recorded; every attempt that does exist keeps the rules"}}
	}
	if actions > 0 {
		return []Finding{{Invariant: InvInterventions, Status: Pass, Leaf: leaf.Rel,
			Detail: fmt.Sprintf("%d help attempt(s): %d delivered, %d that never reached the session; %d lifecycle action row(s) recorded and not counted as help",
				delivered+failed, delivered, failed, actions)}}
	}
	return []Finding{{Invariant: InvInterventions, Status: Pass, Leaf: leaf.Rel,
		Detail: fmt.Sprintf("%d attempt(s): %d delivered, %d that never reached the session", delivered+failed, delivered, failed)}}
}

// identityCollections are the collections whose rows must carry the full row
// identity.
var identityCollections = map[string]bool{
	"@liveness": true, "@session": true, "@tools": true, "@provider": true, "@summary": true,
	"@interventions": true, "@state": true,
}

func checkTotality(leaf *registry.Leaf, rows map[string][]json.RawMessage) []Finding {
	var problems []string
	identityGaps := map[string]int{}
	identityRows, totalRows := 0, 0
	for name, collection := range rows {
		if !identityCollections[name] {
			continue
		}
		for index, raw := range collection {
			var common records.Common
			if err := json.Unmarshal(raw, &common); err != nil {
				problems = append(problems, fmt.Sprintf("%s[%d]: %v", name, index, err))
				continue
			}
			totalRows++
			if missing := common.Missing(); missing != "" {
				problems = append(problems, fmt.Sprintf("%s[%d] omits %s", name, index, missing))
			}
			if missing := common.MissingIdentity(); missing != "" {
				identityGaps[missing]++
				identityRows++
			}
		}
	}

	var findings []Finding
	status, detail := Pass, "every projection row carries v and a timestamp"
	if len(problems) > 0 {
		status, detail = Fail, strings.Join(problems, "; ")
	}
	findings = append(findings, Finding{Invariant: InvLeafTotality, Status: status, Leaf: leaf.Rel, Detail: detail})

	// Attribution is reported apart from totality, and as an advisory, because
	// its absence does not stop the reader answering what it exists to answer:
	// the leaf is still dated and still carries the verdict the writers own. It is
	// never counted as a pass.
	switch {
	case identityRows > 0:
		names := make([]string, 0, len(identityGaps))
		for name := range identityGaps {
			names = append(names, name)
		}
		sort.Strings(names)
		findings = append(findings, Finding{
			Invariant: InvLeafIdentity, Status: Indeterminate, Advisory: true, Leaf: leaf.Rel,
			Detail: fmt.Sprintf("%d of %d row(s) omit an attribution field (%s); a per-role or per-run view needs _index, not a leaf",
				identityRows, totalRows, strings.Join(names, ", ")),
		})
	case totalRows > 0:
		findings = append(findings, Finding{
			Invariant: InvLeafIdentity, Status: Pass, Leaf: leaf.Rel,
			Detail: "every projection row carries issue, run, host, step, instance and agent",
		})
	}
	return findings
}

func checkLivenessCadence(leaf *registry.Leaf, rows map[string][]json.RawMessage) []Finding {
	var stamps []time.Time
	for _, raw := range rows["@liveness"] {
		var row records.Liveness
		if err := json.Unmarshal(raw, &row); err != nil {
			continue
		}
		if parsed, err := time.Parse(time.RFC3339Nano, row.Timestamp()); err == nil {
			stamps = append(stamps, parsed)
		}
	}
	if len(stamps) < 2 {
		return nil
	}
	sort.Slice(stamps, func(i, j int) bool { return stamps[i].Before(stamps[j]) })
	worst := time.Duration(0)
	for i := 1; i < len(stamps); i++ {
		if gap := stamps[i].Sub(stamps[i-1]); gap > worst {
			worst = gap
		}
	}
	status, detail := Pass, fmt.Sprintf("worst gap %s across %d rows", worst, len(stamps))
	if worst > livenessCadence {
		status = Fail
		detail = fmt.Sprintf("worst gap %s exceeds the %s cadence", worst, livenessCadence)
	}
	return []Finding{{Invariant: InvCadence, Status: status, Leaf: leaf.Rel, Detail: detail}}
}

func checkMonotonicity(leaf *registry.Leaf, rows map[string][]json.RawMessage) []Finding {
	var findings []Finding
	var problems []string
	var lastProgress uint64
	var last records.SinceStart
	first := true
	for _, raw := range rows["@liveness"] {
		var row records.Liveness
		if err := json.Unmarshal(raw, &row); err != nil {
			continue
		}
		progress := row.Progress()
		if !first {
			if progress.ProgressSeq < lastProgress {
				problems = append(problems, fmt.Sprintf("progressSeq fell %d → %d", lastProgress, progress.ProgressSeq))
			}
			if progress.ReasoningChars < last.ReasoningChars ||
				progress.ContentChars < last.ContentChars ||
				progress.ToolArgChars < last.ToolArgChars ||
				progress.EndedToolCalls < last.EndedToolCalls ||
				progress.Turns < last.Turns {
				problems = append(problems, fmt.Sprintf("sinceStart fell at progressSeq %d (P %d → %d)", progress.ProgressSeq, last.Sum(), progress.Sum()))
			}
		}
		first = false
		lastProgress, last = progress.ProgressSeq, progress
	}
	status := Pass
	detail := "progressSeq and every sinceStart counter are non-decreasing"
	if len(problems) > 0 {
		status, detail = Fail, strings.Join(problems, "; ")
	}
	findings = append(findings, Finding{Invariant: InvMonotonicity, Status: status, Leaf: leaf.Rel, Detail: detail})

	var cumulativeProblems []string
	cumulative := map[string]records.Counts{}
	for _, raw := range rows["@provider"] {
		var row records.Provider
		if err := json.Unmarshal(raw, &row); err != nil {
			continue
		}
		if row.Kind != records.ProviderDelta || row.Cumulative == nil {
			continue
		}
		previous, seen := cumulative[row.ReqID]
		current := *row.Cumulative
		if seen {
			if current.Reasoning < previous.Reasoning || current.Content < previous.Content || current.ToolArgs < previous.ToolArgs {
				cumulativeProblems = append(cumulativeProblems, fmt.Sprintf("cumulative fell for %s", row.ReqID))
			}
		}
		cumulative[row.ReqID] = current
	}
	if len(cumulativeProblems) > 0 {
		findings = append(findings, Finding{Invariant: InvMonotonicity, Status: Fail, Leaf: leaf.Rel, Detail: strings.Join(cumulativeProblems, "; ")})
	}
	return findings
}

func checkProvider(leaf *registry.Leaf, rows map[string][]json.RawMessage) []Finding {
	var problems []string
	var lastClass records.DeltaClass
	classified := true
	for _, raw := range rows["@provider"] {
		var row records.Provider
		if err := json.Unmarshal(raw, &row); err != nil {
			continue
		}
		if row.Kind != records.ProviderDelta {
			continue
		}
		if !row.Class.Known() {
			classified = false
			problems = append(problems, fmt.Sprintf("delta class %q is not one of reasoning, content or tool_args", row.Class))
			continue
		}
		lastClass = row.Class
		if row.WindowMs != 0 && time.Duration(row.WindowMs)*time.Millisecond != deltaWindow {
			problems = append(problems, fmt.Sprintf("delta window %dms is not the declared %s", row.WindowMs, deltaWindow))
		}
	}
	status := Pass
	detail := fmt.Sprintf("every delta carries exactly one class (last %q)", lastClass)
	if !classified || len(problems) > 0 {
		status, detail = Fail, strings.Join(problems, "; ")
	}
	findings := []Finding{{Invariant: InvClassification, Status: status, Leaf: leaf.Rel, Detail: detail}}
	_ = lastClass
	return findings
}
