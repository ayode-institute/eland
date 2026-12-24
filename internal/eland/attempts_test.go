// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package eland

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// recordingAttempts is an AttemptWriter that keeps every row it was asked to
// append, so a test can assert what a reader would see.
type recordingAttempts struct {
	mu     sync.Mutex
	rows   map[string][]AttemptRecord
	fail   error
	failed int
}

func newRecordingAttempts() *recordingAttempts {
	return &recordingAttempts{rows: map[string][]AttemptRecord{}}
}

func (r *recordingAttempts) AppendAttempt(leaf string, row AttemptRecord) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.fail != nil {
		r.failed++
		return r.fail
	}
	r.rows[leaf] = append(r.rows[leaf], row)
	return nil
}

func (r *recordingAttempts) newest(leaf string) (AttemptRecord, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	rows := r.rows[leaf]
	if len(rows) == 0 {
		return AttemptRecord{}, false
	}
	return rows[len(rows)-1], true
}

func (r *recordingAttempts) count(leaf string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.rows[leaf])
}

// setAttemptsForTest installs the writer on a plain test root, where the mount
// guard in SetAttempts would refuse it.
func setAttemptsForTest(queue *LaunchQueue, writer AttemptWriter) {
	queue.mu.Lock()
	defer queue.mu.Unlock()
	queue.attempts = writer
}

func writeAttemptFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func attemptLeaf(t *testing.T, root, issue string) string {
	t.Helper()
	leaf := derivedRegistryLeaf(root, issue)
	if leaf == "" {
		t.Fatalf("issue %q has no derived leaf", issue)
	}
	if err := os.MkdirAll(leaf, 0o700); err != nil {
		t.Fatal(err)
	}
	return leaf
}

// TestCurrentAttemptProjectionFollowsTheTicket is the writer contract: every
// transition of the issue's current ticket appends a small row, and the newest
// row names the ticket a reader should show.
func TestCurrentAttemptProjectionFollowsTheTicket(t *testing.T) {
	storage := t.TempDir()
	clock, now := launchClock(t)
	queue := openTestQueue(t, storage, now)
	attempts := newRecordingAttempts()
	setAttemptsForTest(queue, attempts)
	issue := "owner/project#1"
	leaf := attemptLeaf(t, storage, issue)

	cwd, prompt, config, machine, stateRoot := authorFixture(t)
	entry := authorEntry(t, queue, cwd, prompt, config, machine, stateRoot, issue)

	row, ok := attempts.newest(leaf)
	if !ok {
		t.Fatal("enqueue wrote no current-attempt row")
	}
	if row.Version != 2 || row.Issue != issue || row.Ticket != entry.Ticket ||
		row.Kind != LaunchKindAuthor || row.Status != LaunchStatusQueued || row.State != "" {
		t.Fatalf("enqueue row = %+v", row)
	}
	if row.RequestedAt == "" || row.TS == "" {
		t.Fatalf("enqueue row has no timestamps: %+v", row)
	}

	*clock = clock.Add(time.Minute)
	if claimed, ok, err := queue.ClaimNext(*clock, nil); err != nil || !ok {
		t.Fatalf("ClaimNext = %+v ok=%v err=%v", claimed, ok, err)
	}
	row, _ = attempts.newest(leaf)
	if row.Status != LaunchStatusRunning {
		t.Fatalf("claimed row = %+v, want running", row)
	}

	*clock = clock.Add(time.Minute)
	queue.MarkStarted(entry.Ticket, HartebeestResult{PID: 4242, Run: cwd}, *clock)
	row, _ = attempts.newest(leaf)
	if row.Status != LaunchStatusRunning {
		t.Fatalf("started row = %+v, want running", row)
	}

	// A reconciliation of the same state is not a new attempt.
	before := attempts.count(leaf)
	queue.MarkRunning(entry.Ticket, 4242, "", "")
	queue.SetScan(*clock, nil)
	if got := attempts.count(leaf); got != before {
		t.Fatalf("no-op reconciliations appended %d row(s), want 0", got-before)
	}

	// Accepting the authored route completes the authoring ticket and admits a
	// route ticket for the same issue. The route ticket is the current attempt.
	route := writeLaunchRoute(t, filepath.Join(cwd, "route.accepted.json"), "triaged", []string{"delivered"}, nil)
	routeEntry, err := queue.AcceptAuthoredRoute(entry.Ticket, route, *clock)
	if err != nil {
		t.Fatal(err)
	}
	row, _ = attempts.newest(leaf)
	if row.Ticket != routeEntry.Ticket || row.Kind != LaunchKindRoute || row.Status != LaunchStatusQueued {
		t.Fatalf("accepted route row = %+v, want ticket %d route/queued", row, routeEntry.Ticket)
	}
}

// TestCurrentAttemptProjectionSupersedesAnOldTicket covers the masking case: a
// new attempt for the same issue must be the projection, never the ticket it
// superseded.
func TestCurrentAttemptProjectionSupersedesAnOldTicket(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	queue := openTestQueue(t, storage, now)
	attempts := newRecordingAttempts()
	setAttemptsForTest(queue, attempts)
	issue := "owner/project#1"
	leaf := attemptLeaf(t, storage, issue)

	cwd, prompt, config, machine, stateRoot := authorFixture(t)
	first := authorEntry(t, queue, cwd, prompt, config, machine, stateRoot, issue)
	second, created, err := queue.Enqueue(LaunchRequest{
		Kind: LaunchKindAuthor, Path: cwd, Issue: issue, NewAttempt: true,
		Operation: "new-attempt",
		Author: &AuthorRequest{
			Issue: issue, PromptFile: prompt, Cwd: cwd, Config: config,
			Machine: machine, StateRoot: stateRoot,
		},
	})
	if err != nil || !created {
		t.Fatalf("new attempt = %+v created=%v err=%v", second, created, err)
	}
	if second.Ticket == first.Ticket {
		t.Fatalf("new attempt reused ticket %d", first.Ticket)
	}
	row, ok := attempts.newest(leaf)
	if !ok {
		t.Fatal("no projection row")
	}
	if row.Ticket != second.Ticket || row.Status != LaunchStatusQueued {
		t.Fatalf("newest row = %+v, want the new ticket %d queued", row, second.Ticket)
	}
	if settled := queue.entries[first.Ticket]; settled.Status != LaunchStatusTerminal ||
		settled.Terminal == nil || settled.Terminal.Outcome != OutcomeSuperseded {
		t.Fatalf("superseded ticket %d = %+v, want one terminal superseded", first.Ticket, settled)
	}
}

// TestCurrentAttemptProjectionRetriesAfterAWriteFailure proves the projection is
// not allowed to break admission and is repaired on the next transition.
func TestCurrentAttemptProjectionRetriesAfterAWriteFailure(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	queue := openTestQueue(t, storage, now)
	attempts := newRecordingAttempts()
	attempts.fail = os.ErrPermission
	setAttemptsForTest(queue, attempts)
	issue := "owner/project#1"
	leaf := attemptLeaf(t, storage, issue)

	cwd, prompt, config, machine, stateRoot := authorFixture(t)
	entry := authorEntry(t, queue, cwd, prompt, config, machine, stateRoot, issue)
	if got := attempts.count(leaf); got != 0 {
		t.Fatalf("rows after a failed write = %d, want 0", got)
	}
	if got := queue.entries[entry.Ticket].Status; got != LaunchStatusQueued {
		t.Fatalf("queue status after a failed projection = %s, want queued", got)
	}

	attempts.mu.Lock()
	attempts.fail = nil
	attempts.mu.Unlock()
	queue.MarkStarted(entry.Ticket, HartebeestResult{PID: 4242, Run: cwd}, now())
	row, ok := attempts.newest(leaf)
	if !ok {
		t.Fatal("the projection was not retried")
	}
	if row.Ticket != entry.Ticket || row.Status != LaunchStatusRunning {
		t.Fatalf("retried row = %+v, want ticket %d active", row, entry.Ticket)
	}
}

// TestCurrentAttemptProjectionSkipsAMissingLeaf proves a ticket whose issue
// leaf does not exist yet neither attempts a projection nor fails admission;
// once the launcher creates the leaf, the next pass projects the attempt.
func TestCurrentAttemptProjectionSkipsAMissingLeaf(t *testing.T) {
	storage := t.TempDir()
	clock, now := launchClock(t)
	queue := openTestQueue(t, storage, now)
	attempts := newRecordingAttempts()
	setAttemptsForTest(queue, attempts)
	issue := "owner/project#1"
	leaf := derivedRegistryLeaf(storage, issue)

	cwd, prompt, config, machine, stateRoot := authorFixture(t)
	entry := authorEntry(t, queue, cwd, prompt, config, machine, stateRoot, issue)
	if got := attempts.count(leaf); got != 0 {
		t.Fatalf("rows for a missing leaf = %d, want 0", got)
	}
	if got := queue.entries[entry.Ticket].Status; got != LaunchStatusQueued {
		t.Fatalf("queue status after a skipped projection = %s, want queued", got)
	}

	attemptLeaf(t, storage, issue)
	queue.SetScan(*clock, nil)
	row, ok := attempts.newest(leaf)
	if !ok {
		t.Fatal("the projection was not written after the leaf was created")
	}
	if row.Ticket != entry.Ticket || row.Status != LaunchStatusQueued {
		t.Fatalf("projected row = %+v, want ticket %d queued", row, entry.Ticket)
	}

	queue.MarkStarted(entry.Ticket, HartebeestResult{PID: 4242, Run: cwd}, *clock)
	row, _ = attempts.newest(leaf)
	if row.Ticket != entry.Ticket || row.Status != LaunchStatusRunning {
		t.Fatalf("started row = %+v, want ticket %d running", row, entry.Ticket)
	}
}

// TestCurrentAttemptProjectionIsRepairedOnRecovery proves a restart writes the
// recovered attempt even though the queue was recovered, not mutated.
func TestCurrentAttemptProjectionIsRepairedOnRecovery(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	issue := "owner/project#1"
	attemptLeaf(t, storage, issue)

	queue := openTestQueue(t, storage, now)
	cwd, prompt, config, machine, stateRoot := authorFixture(t)
	entry := authorEntry(t, queue, cwd, prompt, config, machine, stateRoot, issue)

	recovered, err := OpenLaunchQueue(storage, storage, now, nil)
	if err != nil {
		t.Fatal(err)
	}
	attempts := newRecordingAttempts()
	setAttemptsForTest(recovered, attempts)
	recovered.SetScan(now(), nil)
	row, ok := attempts.newest(derivedRegistryLeaf(storage, issue))
	if !ok {
		t.Fatal("recovery wrote no projection row")
	}
	if row.Ticket != entry.Ticket || row.Status != LaunchStatusQueued {
		t.Fatalf("recovered row = %+v, want ticket %d queued", row, entry.Ticket)
	}
}

// TestCurrentAttemptProjectionIgnoresATicketWithoutAnIssue keeps the projection
// issue-addressed: a run with no issue has no leaf to project onto.
func TestCurrentAttemptProjectionIgnoresATicketWithoutAnIssue(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	queue := openTestQueue(t, storage, now)
	attempts := newRecordingAttempts()
	setAttemptsForTest(queue, attempts)

	run := filepath.Join(storage, "logs", "20261218T180000Z-abc")
	if err := os.MkdirAll(run, 0o700); err != nil {
		t.Fatal(err)
	}
	writeLaunchRoute(t, filepath.Join(run, "route.accepted.json"), "triaged", []string{"delivered"}, nil)
	if _, _, err := queue.Enqueue(LaunchRequest{Kind: LaunchKindRun, Path: run}); err != nil {
		t.Fatal(err)
	}
	if got := len(attempts.rows); got != 0 {
		t.Fatalf("projection rows for an issue-less ticket = %d, want 0", got)
	}
}

// A plain directory has no append selector; the projection is refused rather
// than writing a literal selector file no reader would see.
func TestCurrentAttemptProjectionNeedsAMount(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	queue := openTestQueue(t, storage, now)
	queue.SetAttempts(newRecordingAttempts())
	if queue.attempts != nil {
		t.Fatal("a plain root accepted the projection writer")
	}
}

// A covered issue's leaf carries only @pointer, and readers answer from the
// umbrella. The projection must land where the reader looks.
func TestCurrentAttemptProjectionFollowsThePointer(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	queue := openTestQueue(t, storage, now)
	attempts := newRecordingAttempts()
	setAttemptsForTest(queue, attempts)
	issue := "owner/project#1"
	covered := attemptLeaf(t, storage, issue)
	umbrella := attemptLeaf(t, storage, "owner/project#7")
	pointer := `{"v":1,"issue":"owner/project#1","umbrella":"owner/project#7","leaf":"project/00/00/00/07/project-00000007"}`
	writeAttemptFile(t, filepath.Join(covered, "@pointer"), pointer+"\n")

	cwd, prompt, config, machine, stateRoot := authorFixture(t)
	entry := authorEntry(t, queue, cwd, prompt, config, machine, stateRoot, issue)

	row, ok := attempts.newest(umbrella)
	if !ok {
		t.Fatal("the umbrella leaf has no projection row")
	}
	if row.Ticket != entry.Ticket || row.Issue != issue {
		t.Fatalf("umbrella row = %+v, want ticket %d for %s", row, entry.Ticket, issue)
	}
	if got := attempts.count(covered); got != 0 {
		t.Fatalf("covered leaf holds %d projection row(s), want 0", got)
	}
}

// A pointer that escapes the registry is refused by readers; the projection
// stays on the issue's own leaf rather than following it.
func TestCurrentAttemptProjectionRefusesAnEscapingPointer(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	queue := openTestQueue(t, storage, now)
	issue := "owner/project#1"
	covered := attemptLeaf(t, storage, issue)
	writeAttemptFile(t, filepath.Join(covered, "@pointer"),
		`{"v":1,"issue":"owner/project#1","umbrella":"owner/project#7","leaf":"../../outside"}`+"\n")

	if got := queue.projectionLeaf(issue); got != covered {
		t.Fatalf("projection leaf = %q, want the covered leaf %q", got, covered)
	}
}

// The projection exposes the new model: status, the machine state and kind, and
// the nested suspension or terminal a reader displays.
func TestCurrentAttemptProjectionCarriesSuspensionAndTerminal(t *testing.T) {
	storage := t.TempDir()
	_, now := launchClock(t)
	queue := openTestQueue(t, storage, now)
	attempts := newRecordingAttempts()
	setAttemptsForTest(queue, attempts)
	issue := "owner/project#1"
	leaf := attemptLeaf(t, storage, issue)
	entry := enqueueRouteForIssue(t, queue,
		writeLaunchRoute(t, filepath.Join(t.TempDir(), "route.json"), "planned", []string{"delivered"}, nil), issue, nil)

	queue.MarkSuspended(entry.Ticket, 0, "closed", StateKindTerminal, LaunchSuspension{
		Reason: SuspensionQuestion, Question: "Deliver?", Finding: "check failed",
	})
	row, ok := attempts.newest(leaf)
	if !ok {
		t.Fatal("no projection row after the suspension")
	}
	if row.Status != LaunchStatusSuspended || row.State != "closed" || row.StateKind != StateKindTerminal ||
		row.Suspension == nil || row.Suspension.Reason != SuspensionQuestion || row.Suspension.Question != "Deliver?" {
		t.Fatalf("suspension row = %+v", row)
	}
	if row.Terminal != nil {
		t.Fatalf("a suspended projection carries a terminal: %+v", row.Terminal)
	}

	if _, err := queue.Cancel(entry.Ticket, "human:operator", "scope withdrawn"); err != nil {
		t.Fatal(err)
	}
	row, _ = attempts.newest(leaf)
	if row.Status != LaunchStatusTerminal || row.Terminal == nil ||
		row.Terminal.Outcome != OutcomeCancelled || row.Terminal.AuthorizedBy != "human:operator" {
		t.Fatalf("terminal row = %+v", row)
	}
	if row.Suspension != nil {
		t.Fatalf("a terminal projection carries a suspension: %+v", row.Suspension)
	}
}
