// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package eland

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/ayode-institute/kudu"
)

// Launch queue states. The queue is Eland's own in-memory admission state; every
// change is appended to the Sassaby collection _index/@pendingLeases, and a
// restart replays the newest row per ticket. It is not a Nyala work queue.
const (
	LaunchKindRun    = "run"
	LaunchKindRoute  = "route"
	LaunchKindAuthor = "author"

	LaunchQueued               = "queued"
	LaunchActive               = "active"
	LaunchWaitingForLease      = "waiting-for-lease"
	LaunchWaitingForDependency = "waiting-for-dependency"
	LaunchNeedsHuman           = "needs-human"
	LaunchFailed               = "failed"
	LaunchCompleted            = "completed"
	LaunchAbandoned            = "abandoned"
)

// launchLegacyStates maps old persisted tokens to the canonical state and the
// internal phase a reader must expose. Writers never emit the old tokens.
var launchLegacyStates = map[string]struct {
	state string
	phase string
}{
	"pending":       {state: LaunchQueued},
	"starting":      {state: LaunchActive, phase: "starting"},
	"running":       {state: LaunchActive, phase: "running"},
	"lease-pending": {state: LaunchWaitingForLease},
	"lease pending": {state: LaunchWaitingForLease},
	"done":          {state: LaunchCompleted},
	"cancelled":     {state: LaunchAbandoned},
}

// CanonicalLaunchState maps one persisted queue token to the canonical state.
// A legacy token is returned with its phase so the reader can expose it without
// rewriting the row.
func CanonicalLaunchState(raw string) (state, phase string, legacy bool, err error) {
	switch raw {
	case LaunchQueued, LaunchActive, LaunchWaitingForLease, LaunchWaitingForDependency,
		LaunchNeedsHuman, LaunchFailed, LaunchCompleted, LaunchAbandoned:
		return raw, "", false, nil
	}
	if mapped, ok := launchLegacyStates[raw]; ok {
		return mapped.state, mapped.phase, true, nil
	}
	return "", "", false, fmt.Errorf("launch queue state %q is not recognized", raw)
}

// ValidateAbandonedEntry is the write-time authority guard for the queue.
func ValidateAbandonedEntry(actor, reason, decidedAt string) error {
	actor = strings.TrimSpace(actor)
	if !strings.HasPrefix(actor, "human:") && !strings.HasPrefix(actor, "policy:") {
		return fmt.Errorf("abandonedBy %q must be human:<identity> or policy:<name>", actor)
	}
	if strings.TrimSpace(reason) == "" {
		return fmt.Errorf("abandonReason is required for abandoned")
	}
	if _, err := time.Parse(time.RFC3339, strings.TrimSpace(decidedAt)); err != nil {
		return fmt.Errorf("decidedAt %q is not RFC3339: %v", decidedAt, err)
	}
	return nil
}

// ValidateDependency is the write-time shape of a dependency wait. The
// dependency is a canonical issue or route reference; wakeWhen is the terminal
// state it must reach, normally completed.
func ValidateDependency(dependsOn, wakeWhen string) (string, string, error) {
	dependsOn = strings.TrimSpace(dependsOn)
	wakeWhen = strings.TrimSpace(wakeWhen)
	if dependsOn == "" {
		if wakeWhen != "" {
			return "", "", fmt.Errorf("wakeWhen %q needs dependsOn", wakeWhen)
		}
		return "", "", nil
	}
	if wakeWhen == "" {
		wakeWhen = LaunchCompleted
	}
	if wakeWhen != LaunchCompleted && wakeWhen != LaunchAbandoned {
		return "", "", fmt.Errorf("wakeWhen %q is not a terminal state (completed or abandoned)", wakeWhen)
	}
	return dependsOn, wakeWhen, nil
}

const launchRecordVersion = 1

// PendingLeasesPath is the recoverable launch-queue record inside a Sassaby
// root, beside _index/@agents and _index/@runs.
func PendingLeasesPath(registryRoot string) string {
	return filepath.Join(registryRoot, "_index", "@pendingLeases")
}

// AuthorRequest is the input for an authoring ticket: the operator prompt and
// the Hartebeest plan inputs. The ticket records this request so a restart can
// launch the route author without the caller being present.
type AuthorRequest struct {
	Issue           string `json:"issue"`
	PromptFile      string `json:"promptFile"`
	Cwd             string `json:"cwd"`
	Config          string `json:"config"`
	Machine         string `json:"machine"`
	StateRoot       string `json:"stateRoot"`
	ContextFile     string `json:"contextFile,omitempty"`
	SurfaceManifest string `json:"surfaceManifest,omitempty"`
	ProviderID      string `json:"providerId,omitempty"`
	Report          string `json:"report,omitempty"`
	MaxDuration     string `json:"maxDuration,omitempty"`
}

// LaunchEntry is one durable admission request. A row is a full snapshot: the
// newest row for a ticket is its current state, and older rows are the audit
// trail.
type LaunchEntry struct {
	Version           int            `json:"version"`
	Ticket            uint64         `json:"ticket"`
	IdempotencyKey    string         `json:"idempotencyKey"`
	Kind              string         `json:"kind"`
	Path              string         `json:"path"`
	RunDir            string         `json:"runDir,omitempty"`
	Issue             string         `json:"issue,omitempty"`
	Author            *AuthorRequest `json:"author,omitempty"`
	ProviderID        string         `json:"providerId,omitempty"`
	Report            string         `json:"report,omitempty"`
	MaxDuration       string         `json:"maxDuration,omitempty"`
	Priority          int            `json:"priority,omitempty"`
	RequiredResources []string       `json:"requiredResources"`
	State             string         `json:"state"`
	// Phase is Eland's internal detail (starting/running); the persisted
	// workflow state is active.
	Phase         string   `json:"phase,omitempty"`
	Action        string   `json:"action,omitempty"`
	RequestedAt   string   `json:"requestedAt"`
	UpdatedAt     string   `json:"updatedAt,omitempty"`
	StartedAt     string   `json:"startedAt,omitempty"`
	Attempts      int      `json:"attempts"`
	LastAttemptAt string   `json:"lastAttemptAt,omitempty"`
	NextAttemptAt string   `json:"nextAttemptAt,omitempty"`
	LastError     string   `json:"lastError,omitempty"`
	Blockers      []string `json:"blockers"`
	Position      int      `json:"position,omitempty"`
	PID           int      `json:"pid,omitempty"`
	LogPath       string   `json:"logPath,omitempty"`
	// Workflow attributes. They are not states.
	Gate         string   `json:"gate,omitempty"`
	GateResult   string   `json:"gateResult,omitempty"`
	Question     string   `json:"question,omitempty"`
	Finding      string   `json:"finding,omitempty"`
	PendingLease []string `json:"pendingLease,omitempty"`
	HeldBy       string   `json:"heldBy,omitempty"`
	ExpiresAt    string   `json:"expiresAt,omitempty"`
	RetryCount   int      `json:"retryCount,omitempty"`
	// Dependency attributes. A waiting-for-dependency entry names the issue or
	// route it is parked on, the terminal state that wakes it, and when it was
	// parked. They are attributes, never states.
	DependsOn     string `json:"dependsOn,omitempty"`
	WakeWhen      string `json:"wakeWhen,omitempty"`
	ParkedAt      string `json:"parkedAt,omitempty"`
	AbandonedBy   string `json:"abandonedBy,omitempty"`
	AbandonReason string `json:"abandonReason,omitempty"`
	DecidedAt     string `json:"decidedAt,omitempty"`
	// Reopened records that admission was an explicit new attempt or re-open.
	// Such a ticket may start even while the issue leaf still records a
	// terminal state.
	Reopened bool `json:"reopened,omitempty"`
	// LegacyState and AuthorityError are reader annotations. appendLocked clears
	// them before persisting, so they never rewrite historical rows.
	LegacyState    string `json:"legacyState,omitempty"`
	AuthorityError string `json:"authorityError,omitempty"`
}

// LaunchRequest asks to put one run or route in the queue.
type LaunchRequest struct {
	Kind              string         `json:"kind,omitempty"`
	Path              string         `json:"path,omitempty"`
	Run               string         `json:"run,omitempty"`
	Route             string         `json:"route,omitempty"`
	Author            *AuthorRequest `json:"author,omitempty"`
	Issue             string         `json:"issue,omitempty"`
	ProviderID        string         `json:"providerId,omitempty"`
	Report            string         `json:"report,omitempty"`
	MaxDuration       string         `json:"maxDuration,omitempty"`
	Priority          int            `json:"priority,omitempty"`
	RequiredResources []string       `json:"requiredResources,omitempty"`
	LogPath           string         `json:"logPath,omitempty"`
	Operation         string         `json:"operation,omitempty"`
	// DependsOn and WakeWhen admit the entry into waiting-for-dependency instead
	// of queued. WakeWhen defaults to completed.
	DependsOn string `json:"dependsOn,omitempty"`
	WakeWhen  string `json:"wakeWhen,omitempty"`
	// NewAttempt is the caller's explicit decision to start a new attempt for an
	// issue that already has an active ticket, or whose leaf records a terminal
	// state. The existing active ticket is superseded in the same transition.
	NewAttempt bool `json:"newAttempt,omitempty"`
	// Reopen is the explicit re-open that admits an issue whose leaf records a
	// terminal state. It is synonymous with NewAttempt.
	Reopen bool `json:"reopen,omitempty"`
}

// LaunchQueueStatus is the queue as list_queue and list_state expose it.
type LaunchQueueStatus struct {
	Version    int           `json:"version"`
	StoreRoot  string        `json:"storeRoot"`
	LastScanAt string        `json:"lastScanAt,omitempty"`
	LastError  string        `json:"lastError,omitempty"`
	Entries    []LaunchEntry `json:"entries"`
}

// LaunchQueue is Eland's in-memory admission queue. The Sassaby collection is
// the durable record; reading it is the only recovery step.
type LaunchQueue struct {
	mu          sync.Mutex
	path        string
	storageRoot string
	now         func() time.Time
	logger      *log.Logger
	nextTicket  uint64
	entries     map[uint64]LaunchEntry
	lastScanAt  string
	lastError   string
	// plain is set when the queue is not on a Sassaby mount. The mount's
	// [_count] selector is then unavailable, so the collection is appended
	// directly; a recovered queue must also work on a plain test directory.
	plain bool
	// transfer, when set, moves a terminal ticket's rows to the issue log and
	// deletes them from the live Sassaby table. transferred records the tickets
	// that succeeded, so a scheduler drain does not repeat a command.
	transfer    func(LaunchEntry) error
	transferred map[uint64]bool
	transferMu  sync.Mutex
	// registryRoot is the Sassaby root the issue leaves are addressed under.
	registryRoot string
	// attempts writes the per-issue current-attempt projection. It is nil until
	// a writer is configured; the queue still recovers from its own log.
	attempts AttemptWriter
	// projected is the newest projection this process wrote per issue. A
	// transition that does not change the current attempt appends no row.
	projected map[string]AttemptRecord
}

// OpenLaunchQueue reads and replays _index/@pendingLeases. A malformed row is
// refused: a partial queue is worse than a refused enqueue.
func OpenLaunchQueue(registryRoot, storageRoot string, now func() time.Time, logger *log.Logger) (*LaunchQueue, error) {
	if registryRoot == "" || !filepath.IsAbs(registryRoot) || filepath.Clean(registryRoot) != registryRoot {
		return nil, fmt.Errorf("launch queue needs a clean absolute Sassaby root")
	}
	if storageRoot != "" && (!filepath.IsAbs(storageRoot) || filepath.Clean(storageRoot) != storageRoot) {
		return nil, fmt.Errorf("launch queue storage root must be a clean absolute path")
	}
	if now == nil {
		now = time.Now
	}
	if logger == nil {
		logger = log.Default()
	}
	queue := &LaunchQueue{
		path: PendingLeasesPath(registryRoot), storageRoot: storageRoot,
		registryRoot: registryRoot,
		now:          now, logger: logger, nextTicket: 1, entries: map[uint64]LaunchEntry{},
		transferred: map[uint64]bool{}, projected: map[string]AttemptRecord{},
	}
	// A Sassaby mount provides the atomic [_count] append selector. A plain
	// directory does not; it appends directly to the collection file, which keeps
	// tests and a non-FUSE reader working without pretending the selector exists.
	mount, err := SassabyMountFor(filepath.Dir(queue.path))
	if err != nil {
		return nil, fmt.Errorf("launch queue mount: %w", err)
	}
	queue.plain = mount == ""
	body, err := os.ReadFile(queue.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return queue, nil
		}
		return nil, fmt.Errorf("read launch queue %s: %w", queue.path, err)
	}
	lines := strings.Split(string(body), "\n")
	for index, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" || strings.Contains(line, `"_metadata"`) {
			continue
		}
		var entry LaunchEntry
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			return nil, fmt.Errorf("launch queue %s line %d: %w", queue.path, index+1, err)
		}
		if entry.Version != launchRecordVersion || entry.Ticket == 0 {
			return nil, fmt.Errorf("launch queue %s line %d is incomplete", queue.path, index+1)
		}
		state, phase, legacy, stateErr := CanonicalLaunchState(entry.State)
		if stateErr != nil {
			return nil, fmt.Errorf("launch queue %s line %d: %w", queue.path, index+1, stateErr)
		}
		if legacy {
			entry.LegacyState = entry.State
			if entry.Phase == "" {
				entry.Phase = phase
			}
		}
		entry.State = state
		if entry.State == LaunchAbandoned {
			if err := ValidateAbandonedEntry(entry.AbandonedBy, entry.AbandonReason, entry.DecidedAt); err != nil {
				entry.AuthorityError = err.Error()
			}
		}
		queue.entries[entry.Ticket] = entry
		if entry.Ticket >= queue.nextTicket {
			queue.nextTicket = entry.Ticket + 1
		}
	}
	return queue, nil
}

// Path is the Sassaby collection this queue recovers from.
func (q *LaunchQueue) Path() string { return q.path }

// PendingLeasesReference is the collection path relative to the Sassaby root.
const PendingLeasesReference = "_index/@pendingLeases"

// SetAttempts enables the per-issue current-attempt projection. The admission
// log remains the durable queue; the projection is the small record readers use
// to tell a new ticket from the last step the issue completed.
//
// The projection is written through the mount's append selector. A plain
// directory has no selector, so the writer is refused rather than creating a
// literal `@attempts[_count]` file that no reader would ever see.
func (q *LaunchQueue) SetAttempts(writer AttemptWriter) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.plain {
		q.logger.Printf("eland: current-attempt projection disabled: %s is not a Sassaby mount", q.registryRoot)
		return
	}
	q.attempts = writer
}

// projectLocked writes the current-attempt projection for every issue whose
// attempt changed. It is called with the queue lock held, after a transition, so
// the row it writes is the attempt the queue has already accepted.
func (q *LaunchQueue) projectLocked() {
	if q.attempts == nil || q.registryRoot == "" {
		return
	}
	current := map[string]LaunchEntry{}
	for _, entry := range q.entries {
		issue := strings.TrimSpace(entry.Issue)
		if issue == "" {
			continue
		}
		existing, seen := current[issue]
		if !seen || attemptSupersedes(entry, existing) {
			current[issue] = entry
		}
	}
	for issue, entry := range current {
		row := AttemptRecord{
			Version: attemptRecordVersion, Issue: issue, Ticket: entry.Ticket,
			Kind: entry.Kind, State: entry.State, Phase: entry.Phase,
			RequestedAt: entry.RequestedAt, TS: entry.UpdatedAt,
		}
		if last, ok := q.projected[issue]; ok && sameAttemptProjection(last, row) {
			continue
		}
		leaf := q.projectionLeaf(issue)
		if leaf == "" {
			continue
		}
		if err := q.attempts.AppendAttempt(leaf, row); err != nil {
			q.logger.Printf("eland: append current attempt for %s: %v", issue, err)
			continue
		}
		q.projected[issue] = row
	}
}

// projectionLeaf returns the leaf a reader will actually answer from. A covered
// issue's leaf holds only `@pointer`, and the reader follows it to the umbrella,
// so a projection written on the covered leaf would be where nobody reads. The
// pointer is followed one hop; anything malformed or escaping leaves the
// projection on the issue's own leaf rather than guessing a target.
func (q *LaunchQueue) projectionLeaf(issue string) string {
	leaf := derivedRegistryLeaf(q.registryRoot, issue)
	if leaf == "" {
		return ""
	}
	body, err := os.ReadFile(filepath.Join(leaf, "@pointer"))
	if err != nil {
		return leaf
	}
	target := ""
	for _, line := range strings.Split(string(body), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.Contains(line, `"_metadata"`) {
			continue
		}
		var row struct {
			Leaf string `json:"leaf"`
		}
		if err := json.Unmarshal([]byte(line), &row); err != nil {
			return leaf
		}
		if strings.TrimSpace(row.Leaf) != "" {
			target = strings.TrimSpace(row.Leaf)
		}
	}
	if target == "" || filepath.IsAbs(target) {
		return leaf
	}
	cleaned := filepath.Clean(target)
	if cleaned == ".." || strings.HasPrefix(cleaned, ".."+string(filepath.Separator)) {
		return leaf
	}
	return filepath.Join(q.registryRoot, cleaned)
}

// SetTransfer enables terminal-ticket transfer through the Sassaby control
// socket. An empty socket or storage root leaves the feature disabled; the
// queue still appends and recovers, but terminal rows stay in the live table.
func (q *LaunchQueue) SetTransfer(socket, binary string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	socket = strings.TrimSpace(socket)
	binary = strings.TrimSpace(binary)
	if socket == "" || q.storageRoot == "" {
		q.transfer = nil
		return
	}
	if binary == "" {
		binary = "sassaby"
	}
	q.transfer = func(entry LaunchEntry) error {
		project, number, ok := splitIssueRef(entry.Issue)
		if !ok {
			return fmt.Errorf("ticket %d has no addressable issue %q", entry.Ticket, entry.Issue)
		}
		logPath := filepath.Join(q.storageRoot, project, number, "logs", "leases.jsonl")
		where := fmt.Sprintf(".ticket = %d", entry.Ticket)
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		command := exec.CommandContext(ctx, binary, "transfer",
			"--socket", socket,
			"--where", where,
			"--to", logPath,
			"--mkdir",
			"--quiet",
			PendingLeasesReference)
		output, err := command.CombinedOutput()
		if err != nil {
			return fmt.Errorf("sassaby transfer ticket %d: %w: %s", entry.Ticket, err, strings.TrimSpace(string(output)))
		}
		return nil
	}
}

// TransferTerminal moves every terminal ticket that has not yet been
// transferred to its per-issue log and deletes its rows from the live table.
// It is safe to call when transfers are disabled and safe to call repeatedly:
// a ticket that succeeded is not repeated.
func (q *LaunchQueue) TransferTerminal() {
	q.transferMu.Lock()
	defer q.transferMu.Unlock()
	q.mu.Lock()
	fn := q.transfer
	if fn == nil {
		q.mu.Unlock()
		return
	}
	pending := make([]LaunchEntry, 0)
	for _, entry := range q.entries {
		if terminalLaunchState(entry.State) && !q.transferred[entry.Ticket] {
			pending = append(pending, entry)
		}
	}
	q.mu.Unlock()
	sort.Slice(pending, func(left, right int) bool { return pending[left].Ticket < pending[right].Ticket })
	for _, entry := range pending {
		if err := fn(entry); err != nil {
			q.logger.Printf("eland: terminal queue transfer: %v", err)
			continue
		}
		q.mu.Lock()
		q.transferred[entry.Ticket] = true
		q.mu.Unlock()
	}
}

// Enqueue stores one request idempotently. An active entry with the same key is
// returned rather than given a second ticket.
func (q *LaunchQueue) Enqueue(request LaunchRequest) (LaunchEntry, bool, error) {
	kind, path, err := launchTarget(request)
	if err != nil {
		return LaunchEntry{}, false, err
	}
	operation := strings.TrimSpace(request.Operation)
	key := kind + ":" + path
	if operation != "" {
		key += ":" + operation
	}
	runDir := launchRunDir(kind, path)
	issue := strings.TrimSpace(request.Issue)
	if issue == "" && kind != LaunchKindAuthor {
		issue, _ = readHartebeestLeaf(runDir)
	}
	if kind == LaunchKindAuthor {
		if issue == "" {
			return LaunchEntry{}, false, fmt.Errorf("an authoring ticket requires an issue")
		}
		author := *request.Author
		author.Issue = issue
		author.Cwd = path
		request.Author = &author
	}
	resources := request.RequiredResources
	if len(resources) == 0 {
		resources, err = deriveLaunchResources(kind, path, issue, q.storageRoot)
		if err != nil {
			return LaunchEntry{}, false, err
		}
	}
	resources = normalizeResources(resources)
	logPath := strings.TrimSpace(request.LogPath)
	if logPath != "" {
		if !filepath.IsAbs(logPath) || filepath.Clean(logPath) != logPath {
			return LaunchEntry{}, false, fmt.Errorf("log path %q must be a clean absolute path", logPath)
		}
	}
	dependsOn, wakeWhen, err := ValidateDependency(request.DependsOn, request.WakeWhen)
	if err != nil {
		return LaunchEntry{}, false, err
	}
	if dependsOn != "" && (dependsOn == issue || dependsOn == path || dependsOn == key) {
		return LaunchEntry{}, false, fmt.Errorf("dependency %q names the entry itself", dependsOn)
	}
	// Read the issue's own leaf before admission. A terminal record is not
	// launchable again without the caller saying so explicitly, and the reason
	// names the ticket that recorded it whenever the queue can identify one.
	snapshot, hasSnapshot := readWorkflowSnapshot(runDir, issue, q.storageRoot)
	authoritativeLeaf := false
	if stateDir := derivedStateDir(q.storageRoot, issue); stateDir != "" {
		if leaf, ok := readWorkflowSnapshotFile(stateDir); ok {
			// The issue's own leaf is authoritative for whether the issue is
			// finished; a run directory may hold an older record.
			snapshot, hasSnapshot = leaf, true
			authoritativeLeaf = true
		}
	}
	explicit := request.NewAttempt || request.Reopen

	q.mu.Lock()
	defer q.mu.Unlock()
	defer q.projectLocked()
	if issue != "" && !explicit {
		leafState := ""
		if hasSnapshot && terminalLaunchState(snapshot.State) {
			leafState = snapshot.State
		}
		recorded, hasTicket := q.terminalTicketLocked(issue)
		if leafState == "" && !authoritativeLeaf {
			// The issue leaf has not been published; an existing ticket's run
			// directory can still record the terminal state that started this
			// condition.
			for _, entry := range q.entries {
				if entry.Issue != issue {
					continue
				}
				candidate, ok := q.entryTerminalSnapshot(entry)
				if !ok {
					continue
				}
				if !hasTicket || entry.Ticket > recorded.Ticket {
					recorded, hasTicket = entry, true
				}
				snapshot, leafState = candidate, candidate.State
			}
		}
		if leafState == "" && !hasSnapshot && hasTicket {
			// No leaf record survives: the terminal ticket is the durable
			// evidence that the issue already finished. An active ticket means
			// the issue was already re-opened, so it is returned below instead.
			if _, active := q.oldestActiveForIssueLocked(issue); !active {
				leafState = recorded.State
			}
		}
		if leafState != "" {
			if hasTicket {
				return LaunchEntry{}, false, fmt.Errorf(
					"issue %s is not launchable: terminal state %s recorded by ticket %d; enqueue requires an explicit re-open",
					issue, leafState, recorded.Ticket)
			}
			if ticket, ok := q.runTicketLocked(issue, snapshot.Run); ok {
				return LaunchEntry{}, false, fmt.Errorf(
					"issue %s is not launchable: terminal state %s recorded by ticket %d; enqueue requires an explicit re-open",
					issue, leafState, ticket)
			}
			if ticket, ok := q.newestTicketLocked(issue); ok {
				return LaunchEntry{}, false, fmt.Errorf(
					"issue %s is not launchable: terminal state %s recorded by ticket %d; enqueue requires an explicit re-open",
					issue, leafState, ticket)
			}
			return LaunchEntry{}, false, fmt.Errorf(
				"issue %s is not launchable: terminal state %s recorded by the issue leaf and no queue ticket recorded it; enqueue requires an explicit re-open",
				issue, leafState)
		}
	}
	for _, existing := range q.entries {
		if existing.IdempotencyKey == key && activeLaunchState(existing.State) {
			return existing, false, nil
		}
	}
	if issue != "" && !explicit {
		if existing, ok := q.oldestActiveForIssueLocked(issue); ok {
			return existing, false, nil
		}
	}
	now := q.now().UTC().Format(time.RFC3339Nano)
	state, action, parkedAt := LaunchQueued, "enqueue", ""
	if dependsOn != "" {
		state, action, parkedAt = LaunchWaitingForDependency, "parked", now
	}
	ticket := q.nextTicket
	if kind == LaunchKindAuthor && logPath == "" {
		logPath, err = q.authorLogPathLocked(issue, ticket)
		if err != nil {
			return LaunchEntry{}, false, err
		}
	}
	if issue != "" && explicit {
		// A legitimate new attempt supersedes the issue's active tickets in the
		// same transition. Settlement is a policy decision, and the row says so.
		q.settleIssueLocked(issue, LaunchAbandoned, "policy:superseded",
			fmt.Sprintf("superseded by ticket %d", ticket), now, 0)
	}
	entry := LaunchEntry{
		Version: launchRecordVersion, Ticket: ticket, IdempotencyKey: key,
		Kind: kind, Path: path, RunDir: launchRunDir(kind, path), Issue: issue,
		Author: request.Author, ProviderID: request.ProviderID,
		Report: request.Report, MaxDuration: request.MaxDuration,
		Priority: request.Priority, RequiredResources: resources,
		State: state, Action: action, RequestedAt: now, UpdatedAt: now,
		DependsOn: dependsOn, WakeWhen: wakeWhen, ParkedAt: parkedAt,
		Blockers: []string{}, LogPath: logPath, Reopened: explicit,
	}
	if err := q.appendLocked(&entry); err != nil {
		return LaunchEntry{}, false, err
	}
	q.entries[entry.Ticket] = entry
	q.nextTicket++
	return entry, true, nil
}

// AcceptAuthoredRoute is the authoring-to-route handoff. It completes one
// authoring ticket and creates the route ticket for the route it accepted in one
// queue transition, so a restart cannot leave the accepted route orphaned.
func (q *LaunchQueue) AcceptAuthoredRoute(ticket uint64, routePath string, at time.Time) (LaunchEntry, error) {
	routePath = strings.TrimSpace(routePath)
	if !filepath.IsAbs(routePath) || filepath.Clean(routePath) != routePath {
		return LaunchEntry{}, fmt.Errorf("route path %q must be a clean absolute path", routePath)
	}
	info, err := os.Stat(routePath)
	if err != nil || !info.Mode().IsRegular() {
		return LaunchEntry{}, fmt.Errorf("route %q is not a regular file", routePath)
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	defer q.projectLocked()
	author, ok := q.entries[ticket]
	if !ok {
		return LaunchEntry{}, fmt.Errorf("no queue entry for ticket %d", ticket)
	}
	if author.Kind != LaunchKindAuthor {
		return LaunchEntry{}, fmt.Errorf("ticket %d is %q, not an authoring ticket", ticket, author.Kind)
	}
	if !activeLaunchState(author.State) {
		return LaunchEntry{}, fmt.Errorf("authoring ticket %d is already %s", ticket, author.State)
	}
	if issue, _ := readHartebeestLeaf(filepath.Dir(routePath)); issue != "" && issue != author.Issue {
		return LaunchEntry{}, fmt.Errorf("accepted route names issue %s, but ticket %d is for %s", issue, ticket, author.Issue)
	}
	resources, err := deriveLaunchResources(LaunchKindRoute, routePath, author.Issue, q.storageRoot)
	if err != nil {
		return LaunchEntry{}, err
	}
	now := at.UTC().Format(time.RFC3339Nano)
	author.State = LaunchCompleted
	author.Phase = ""
	author.Action = "author-accepted"
	author.PID = 0
	author.Blockers = []string{}
	author.PendingLease = nil
	author.HeldBy = ""
	author.ExpiresAt = ""
	author.RetryCount = 0
	author.Question = ""
	author.Finding = ""
	author.LastError = ""
	author.UpdatedAt = now
	if err := q.appendLocked(&author); err != nil {
		return LaunchEntry{}, err
	}
	q.entries[ticket] = author

	runTicket := q.nextTicket
	q.nextTicket++
	entry := LaunchEntry{
		Version: launchRecordVersion, Ticket: runTicket,
		IdempotencyKey: LaunchKindRoute + ":" + routePath,
		Kind:           LaunchKindRoute, Path: routePath, RunDir: filepath.Dir(routePath),
		Issue: author.Issue, Priority: author.Priority,
		ProviderID: author.ProviderID, Report: author.Report, MaxDuration: author.MaxDuration,
		RequiredResources: normalizeResources(resources),
		State:             LaunchQueued, Action: "enqueue", RequestedAt: now, UpdatedAt: now,
		Blockers: []string{},
	}
	if err := q.appendLocked(&entry); err != nil {
		return LaunchEntry{}, err
	}
	q.entries[runTicket] = entry
	return entry, nil
}

// Cancel makes an entry terminal without touching the leaf or any run. A live
// Hartebeest process must be stopped first; cancellation is not a process kill.
// The actor and reason are the authorized decision: an agent may propose
// abandonment through needs-human, but only human:/policy: may cancel here.
func (q *LaunchQueue) Cancel(ticket uint64, actor, reason string) (LaunchEntry, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	defer q.projectLocked()
	entry, ok := q.entries[ticket]
	if !ok {
		return LaunchEntry{}, fmt.Errorf("no queue entry for ticket %d", ticket)
	}
	if entry.State == LaunchAbandoned || entry.State == LaunchCompleted {
		return entry, fmt.Errorf("ticket %d is already terminal (%s)", ticket, entry.State)
	}
	if entry.PID > 0 && entry.State == LaunchActive {
		return entry, fmt.Errorf("ticket %d is owned by a live Hartebeest process (pid %d); stop it first", ticket, entry.PID)
	}
	now := q.now().UTC().Format(time.RFC3339Nano)
	if err := ValidateAbandonedEntry(actor, reason, now); err != nil {
		return entry, err
	}
	entry.State = LaunchAbandoned
	entry.Phase = ""
	entry.Action = "cancel"
	entry.AbandonedBy = strings.TrimSpace(actor)
	entry.AbandonReason = strings.TrimSpace(reason)
	entry.DecidedAt = now
	entry.PID = 0
	entry.Blockers = []string{}
	entry.PendingLease = nil
	entry.HeldBy = ""
	entry.ExpiresAt = ""
	entry.RetryCount = 0
	entry.LastError = ""
	entry.Question = ""
	entry.Finding = ""
	entry.UpdatedAt = now
	if err := q.appendLocked(&entry); err != nil {
		return entry, err
	}
	q.entries[ticket] = entry
	return entry, nil
}

// authorLogPathLocked is the default plan log for an authoring ticket. The
// queue row carries the path so a restart can read the planner's result even
// after the process is gone.
func (q *LaunchQueue) authorLogPathLocked(issue string, ticket uint64) (string, error) {
	if q.storageRoot == "" {
		return "", fmt.Errorf("an authoring ticket needs a log path or a storage root")
	}
	project, number, ok := splitIssueRef(issue)
	if !ok {
		return "", fmt.Errorf("authoring issue %q is not canonical", issue)
	}
	dir := filepath.Join(q.storageRoot, project, number, "logs")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("create authoring log directory: %w", err)
	}
	return filepath.Join(dir, fmt.Sprintf("author-%d.log", ticket)), nil
}

// Entries returns every ticket: active entries first, sorted by priority then
// ticket with positions filled in, followed by the settled rows. A settled
// ticket is reported with its terminal state, not omitted.
func (q *LaunchQueue) Entries() []LaunchEntry {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.entriesLocked()
}

func (q *LaunchQueue) entriesLocked() []LaunchEntry {
	entries := make([]LaunchEntry, 0, len(q.entries))
	for _, entry := range q.entries {
		entries = append(entries, entry)
	}
	sort.SliceStable(entries, func(left, right int) bool {
		leftActive := activeLaunchState(entries[left].State)
		rightActive := activeLaunchState(entries[right].State)
		if leftActive != rightActive {
			return leftActive
		}
		if entries[left].Priority != entries[right].Priority {
			return entries[left].Priority > entries[right].Priority
		}
		return entries[left].Ticket < entries[right].Ticket
	})
	position := 0
	for index := range entries {
		if activeLaunchState(entries[index].State) {
			position++
			entries[index].Position = position
			continue
		}
		entries[index].Position = 0
	}
	return entries
}

// Status is the list_queue document.
func (q *LaunchQueue) Status() LaunchQueueStatus {
	q.mu.Lock()
	defer q.mu.Unlock()
	return LaunchQueueStatus{
		Version: launchRecordVersion, StoreRoot: q.path,
		LastScanAt: q.lastScanAt, LastError: q.lastError,
		Entries: q.entriesLocked(),
	}
}

// SetScan records one scheduler pass and its failure, if any.
func (q *LaunchQueue) SetScan(at time.Time, failure error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	defer q.projectLocked()
	q.lastScanAt = at.UTC().Format(time.RFC3339Nano)
	q.lastError = ""
	if failure != nil {
		q.lastError = failure.Error()
	}
}

// RefreshBlockers recomputes the blocker set of every pending entry and appends
// a row only when it changes.
func (q *LaunchQueue) RefreshBlockers(held map[string]bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for ticket, entry := range q.entries {
		if entry.State != LaunchQueued && entry.State != LaunchWaitingForLease {
			continue
		}
		if entry.PID > 0 {
			continue
		}
		blockers := blockersFor(entry.RequiredResources, held)
		if sameStrings(entry.Blockers, blockers) {
			continue
		}
		entry.Blockers = blockers
		entry.Action = "blockers"
		entry.UpdatedAt = q.now().UTC().Format(time.RFC3339Nano)
		if err := q.appendLocked(&entry); err != nil {
			q.logger.Printf("eland: launch queue append: %v", err)
		} else {
			q.entries[ticket] = entry
		}
	}
}

// ClaimNext starts the oldest eligible entry. It marks the entry starting and
// returns it; the caller launches Hartebeest outside the queue lock.
func (q *LaunchQueue) ClaimNext(at time.Time, held map[string]bool) (LaunchEntry, bool, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	defer q.projectLocked()
	for _, entry := range q.entriesLocked() {
		if entry.State != LaunchQueued && entry.State != LaunchWaitingForLease {
			continue
		}
		if entry.PID > 0 || len(entry.Blockers) > 0 {
			continue
		}
		// An issue whose leaf records a terminal state is not launched again
		// unless the ticket was admitted as an explicit new attempt.
		if entry.Issue != "" && !entry.Reopened {
			if _, terminal := q.entryTerminalSnapshot(entry); terminal {
				continue
			}
		}
		if entry.NextAttemptAt != "" {
			next, ok := parseInstant(entry.NextAttemptAt)
			if ok && next.After(at) {
				continue
			}
		}
		entry.State = LaunchActive
		entry.Phase = "starting"
		entry.Action = "starting"
		entry.PendingLease = nil
		entry.HeldBy = ""
		entry.ExpiresAt = ""
		entry.RetryCount = 0
		entry.Question = ""
		entry.Finding = ""
		entry.Attempts++
		entry.LastAttemptAt = at.UTC().Format(time.RFC3339Nano)
		entry.StartedAt = ""
		entry.NextAttemptAt = ""
		entry.LastError = ""
		entry.UpdatedAt = q.now().UTC().Format(time.RFC3339Nano)
		if err := q.appendLocked(&entry); err != nil {
			return LaunchEntry{}, false, err
		}
		q.entries[entry.Ticket] = entry
		return entry, true, nil
	}
	return LaunchEntry{}, false, nil
}

// MarkStarted records the Hartebeest process for a claimed ticket.
func (q *LaunchQueue) MarkStarted(ticket uint64, result HartebeestResult, at time.Time) {
	q.mu.Lock()
	defer q.mu.Unlock()
	defer q.projectLocked()
	entry, ok := q.entries[ticket]
	if !ok {
		return
	}
	entry.State = LaunchActive
	entry.Phase = "running"
	entry.Action = "start"
	entry.PID = result.PID
	entry.RunDir = result.Run
	if entry.RunDir == "" && entry.Kind == LaunchKindRoute {
		entry.RunDir = filepath.Dir(entry.Path)
	}
	entry.StartedAt = result.StartedAt
	if entry.StartedAt == "" {
		entry.StartedAt = at.UTC().Format(time.RFC3339Nano)
	}
	entry.LogPath = result.LogPath
	entry.LastError = ""
	entry.Blockers = []string{}
	entry.PendingLease = nil
	entry.HeldBy = ""
	entry.ExpiresAt = ""
	entry.RetryCount = 0
	entry.Question = ""
	entry.Finding = ""
	entry.UpdatedAt = q.now().UTC().Format(time.RFC3339Nano)
	if err := q.appendLocked(&entry); err != nil {
		q.logger.Printf("eland: launch queue append: %v", err)
	} else {
		q.entries[ticket] = entry
	}
}

// MarkStartFailed records a refused launch and schedules a bounded retry.
func (q *LaunchQueue) MarkStartFailed(ticket uint64, reason string, at time.Time, backoff time.Duration, maxAttempts int) {
	q.mu.Lock()
	defer q.mu.Unlock()
	defer q.projectLocked()
	entry, ok := q.entries[ticket]
	if !ok {
		return
	}
	entry.PID = 0
	entry.LastError = reason
	entry.PendingLease = nil
	entry.HeldBy = ""
	entry.ExpiresAt = ""
	entry.RetryCount = 0
	entry.Question = ""
	entry.Finding = ""
	if maxAttempts > 0 && entry.Attempts >= maxAttempts {
		entry.State = LaunchFailed
		entry.Phase = ""
		entry.Action = "failed"
	} else {
		entry.State = LaunchQueued
		entry.Phase = ""
		entry.Action = "start-failed"
		delay := backoff
		if delay <= 0 {
			delay = 30 * time.Second
		}
		for attempt := 1; attempt < entry.Attempts; attempt++ {
			delay *= 2
			if delay >= 10*time.Minute {
				delay = 10 * time.Minute
				break
			}
		}
		entry.NextAttemptAt = at.Add(delay).UTC().Format(time.RFC3339Nano)
	}
	entry.UpdatedAt = q.now().UTC().Format(time.RFC3339Nano)
	if err := q.appendLocked(&entry); err != nil {
		q.logger.Printf("eland: launch queue append: %v", err)
	} else {
		q.entries[ticket] = entry
	}
}

// SettleIssue settles every active ticket of one issue with an appended row.
// A completed route completes them; any other terminal outcome abandons them.
// It never rewrites an earlier row.
func (q *LaunchQueue) SettleIssue(issue, state, actor, reason, decidedAt string) []LaunchEntry {
	q.mu.Lock()
	defer q.mu.Unlock()
	settled := q.settleIssueLocked(issue, state, actor, reason, decidedAt, 0)
	q.projectLocked()
	return settled
}

// settleIssueLocked appends one terminal row for every other active ticket of
// the issue. A completed route completes its siblings; any other terminal
// outcome abandons them. Settlement never rewrites an earlier row, and an
// automatic abandonment names its policy actor.
func (q *LaunchQueue) settleIssueLocked(issue, state, actor, reason, decidedAt string, except uint64) []LaunchEntry {
	issue = strings.TrimSpace(issue)
	if issue == "" || !terminalLaunchState(state) {
		return nil
	}
	now := q.now().UTC()
	if state == LaunchAbandoned {
		decidedAt = strings.TrimSpace(decidedAt)
		if decidedAt == "" {
			decidedAt = now.Format(time.RFC3339Nano)
		}
		if err := ValidateAbandonedEntry(actor, reason, decidedAt); err != nil {
			// Settlement is a policy decision when the triggering record does
			// not itself carry an authorized human decision.
			actor = "policy:terminal"
			if strings.TrimSpace(reason) == "" {
				reason = "issue reached a terminal state that is not completed"
			}
			decidedAt = now.Format(time.RFC3339Nano)
		}
	}
	tickets := make([]uint64, 0)
	for ticket, entry := range q.entries {
		if ticket == except || entry.Issue != issue || !activeLaunchState(entry.State) {
			continue
		}
		tickets = append(tickets, ticket)
	}
	sort.Slice(tickets, func(left, right int) bool { return tickets[left] < tickets[right] })
	settled := make([]LaunchEntry, 0, len(tickets))
	for _, ticket := range tickets {
		entry := q.entries[ticket]
		entry.State = state
		entry.Phase = ""
		entry.Action = "settled"
		entry.PID = 0
		entry.Blockers = []string{}
		entry.PendingLease = nil
		entry.HeldBy = ""
		entry.ExpiresAt = ""
		entry.RetryCount = 0
		entry.Question = ""
		entry.Finding = ""
		entry.LastError = ""
		if state == LaunchAbandoned {
			entry.AbandonedBy = strings.TrimSpace(actor)
			entry.AbandonReason = strings.TrimSpace(reason)
			entry.DecidedAt = decidedAt
		}
		entry.UpdatedAt = now.Format(time.RFC3339Nano)
		if err := q.appendLocked(&entry); err != nil {
			q.logger.Printf("eland: launch queue append: %v", err)
			continue
		}
		q.entries[ticket] = entry
		settled = append(settled, entry)
	}
	return settled
}

// MarkDone records a terminal run and keeps the row for audit.
func (q *LaunchQueue) MarkDone(ticket uint64, reason string, at time.Time) {
	q.mu.Lock()
	defer q.mu.Unlock()
	defer q.projectLocked()
	entry, ok := q.entries[ticket]
	if !ok {
		return
	}
	entry.State = LaunchCompleted
	entry.Phase = ""
	entry.Action = "done"
	entry.PID = 0
	entry.Blockers = []string{}
	entry.PendingLease = nil
	entry.HeldBy = ""
	entry.ExpiresAt = ""
	entry.RetryCount = 0
	entry.Question = ""
	entry.Finding = ""
	entry.LastError = ""
	if entry.StartedAt == "" {
		entry.StartedAt = at.UTC().Format(time.RFC3339Nano)
	}
	entry.UpdatedAt = q.now().UTC().Format(time.RFC3339Nano)
	if err := q.appendLocked(&entry); err != nil {
		q.logger.Printf("eland: launch queue append: %v", err)
	} else {
		q.entries[ticket] = entry
	}
	// A completed route settles every other ticket for the same issue in the
	// same transition; the append-only rows keep the whole history.
	q.settleIssueLocked(entry.Issue, LaunchCompleted, "", "", "", ticket)
}

// MarkFailed records a terminal non-lease failure.
func (q *LaunchQueue) MarkFailed(ticket uint64, reason string, at time.Time) {
	q.mu.Lock()
	defer q.mu.Unlock()
	defer q.projectLocked()
	entry, ok := q.entries[ticket]
	if !ok {
		return
	}
	entry.State = LaunchFailed
	entry.Phase = ""
	entry.Action = "failed"
	entry.PID = 0
	entry.Blockers = []string{}
	entry.PendingLease = nil
	entry.HeldBy = ""
	entry.ExpiresAt = ""
	entry.RetryCount = 0
	entry.Question = ""
	entry.Finding = ""
	entry.LastError = reason
	entry.UpdatedAt = q.now().UTC().Format(time.RFC3339Nano)
	if err := q.appendLocked(&entry); err != nil {
		q.logger.Printf("eland: launch queue append: %v", err)
	} else {
		q.entries[ticket] = entry
	}
}

// MarkLeasePending records that Hartebeest is alive and waiting for a lease, or
// that it stopped on a lease denial and the entry is queued for a resume. The
// pending keys, holder, expiry and retry count are attributes, not states.
func (q *LaunchQueue) MarkLeasePending(ticket uint64, pid int, pendingLease []string, heldBy, expiresAt string, retryCount int, reason string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	defer q.projectLocked()
	entry, ok := q.entries[ticket]
	if !ok {
		return
	}
	pendingLease = normalizeResources(pendingLease)
	if entry.State == LaunchWaitingForLease && entry.PID == pid &&
		sameStrings(entry.PendingLease, pendingLease) && entry.HeldBy == heldBy &&
		entry.ExpiresAt == expiresAt && entry.RetryCount == retryCount {
		return
	}
	entry.State = LaunchWaitingForLease
	entry.Phase = ""
	entry.Action = "waiting-for-lease"
	entry.PID = pid
	entry.Blockers = append([]string(nil), pendingLease...)
	entry.PendingLease = append([]string(nil), pendingLease...)
	entry.HeldBy = heldBy
	entry.ExpiresAt = expiresAt
	entry.RetryCount = retryCount
	entry.LastError = reason
	entry.Question = ""
	entry.Finding = ""
	entry.UpdatedAt = q.now().UTC().Format(time.RFC3339Nano)
	if err := q.appendLocked(&entry); err != nil {
		q.logger.Printf("eland: launch queue append: %v", err)
	} else {
		q.entries[ticket] = entry
	}
}

// MarkWaitingForDependency parks an entry until another issue or route reaches
// its wake state. The dependency is named by the writer; it is never inferred.
// The scheduler evaluates it on the normal scan, not continuously.
func (q *LaunchQueue) MarkWaitingForDependency(ticket uint64, pid int, dependsOn, wakeWhen, parkedAt, reason string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	defer q.projectLocked()
	entry, ok := q.entries[ticket]
	if !ok {
		return
	}
	dependsOn, wakeWhen, err := ValidateDependency(dependsOn, wakeWhen)
	if err != nil || dependsOn == "" {
		// The state without a named dependency is not a wait this scheduler can
		// evaluate. Do not invent one: ask for the decision.
		finding := reason
		if err != nil {
			finding = err.Error()
		} else {
			finding = "waiting-for-dependency without dependsOn"
		}
		entry.State = LaunchNeedsHuman
		entry.Phase = ""
		entry.Action = "needs-human"
		entry.PID = 0
		entry.Blockers = []string{}
		entry.PendingLease = nil
		entry.HeldBy = ""
		entry.ExpiresAt = ""
		entry.Question = "The writer recorded waiting-for-dependency without a named dependency; inspect the run."
		entry.Finding = finding
		entry.LastError = finding
		entry.UpdatedAt = q.now().UTC().Format(time.RFC3339Nano)
		if appendErr := q.appendLocked(&entry); appendErr != nil {
			q.logger.Printf("eland: launch queue append: %v", appendErr)
		} else {
			q.entries[ticket] = entry
		}
		return
	}
	if parkedAt == "" {
		parkedAt = q.now().UTC().Format(time.RFC3339Nano)
	}
	if entry.State == LaunchWaitingForDependency && entry.PID == pid &&
		entry.DependsOn == dependsOn && entry.WakeWhen == wakeWhen && entry.ParkedAt == parkedAt {
		return
	}
	entry.State = LaunchWaitingForDependency
	entry.Phase = ""
	entry.Action = "waiting-for-dependency"
	entry.PID = pid
	entry.Blockers = []string{}
	entry.PendingLease = nil
	entry.HeldBy = ""
	entry.ExpiresAt = ""
	entry.DependsOn = dependsOn
	entry.WakeWhen = wakeWhen
	entry.ParkedAt = parkedAt
	entry.LastError = reason
	entry.Question = ""
	entry.Finding = ""
	entry.UpdatedAt = q.now().UTC().Format(time.RFC3339Nano)
	if err := q.appendLocked(&entry); err != nil {
		q.logger.Printf("eland: launch queue append: %v", err)
	} else {
		q.entries[ticket] = entry
	}
}

// DependencyState resolves the recorded workflow state of one named dependency.
// recorded is false when the dependency has no workflow record: a missing record
// is not a terminal state and is never guessed.
type DependencyState func(ref string) (state string, recorded bool, err error)

// Lookup resolves one dependency reference to its newest queue row. A reference
// may name a ticket, an issue, a run/route path or an idempotency key. Terminal
// rows stay in the collection, so a completed dependency is still answerable.
func (q *LaunchQueue) Lookup(ref string) (LaunchEntry, bool) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return LaunchEntry{}, false
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if ticket, ok := dependencyTicket(ref); ok {
		entry, found := q.entries[ticket]
		return entry, found
	}
	var best LaunchEntry
	found := false
	for _, entry := range q.entries {
		if entry.Issue != ref && entry.Path != ref && entry.IdempotencyKey != ref {
			continue
		}
		if !found || entry.Ticket > best.Ticket {
			best, found = entry, true
		}
	}
	return best, found
}

// dependencyTicket reads a ticket:<n> reference.
func dependencyTicket(ref string) (uint64, bool) {
	const prefix = "ticket:"
	if !strings.HasPrefix(ref, prefix) {
		return 0, false
	}
	var ticket uint64
	for _, character := range ref[len(prefix):] {
		if character < '0' || character > '9' {
			return 0, false
		}
		ticket = ticket*10 + uint64(character-'0')
	}
	return ticket, ticket > 0
}

// EvaluateDependencies moves every waiting-for-dependency entry according to the
// dependency's recorded state. The wake state requeues the entry; an abandoned
// dependency asks for a decision; a failed dependency fails the entry; a
// non-terminal or unrecorded dependency stays parked. It returns the tickets it
// moved.
func (q *LaunchQueue) EvaluateDependencies(resolve DependencyState) []uint64 {
	if resolve == nil {
		return nil
	}
	type wait struct {
		ticket    uint64
		dependsOn string
		wakeWhen  string
	}
	type decision struct {
		ticket uint64
		state  string
		reason string
	}
	q.mu.Lock()
	waits := make([]wait, 0)
	for _, entry := range q.entries {
		if entry.State == LaunchWaitingForDependency {
			waits = append(waits, wait{ticket: entry.Ticket, dependsOn: entry.DependsOn, wakeWhen: entry.WakeWhen})
		}
	}
	q.mu.Unlock()
	decisions := make([]decision, 0, len(waits))
	for _, waiting := range waits {
		if strings.TrimSpace(waiting.dependsOn) == "" {
			continue
		}
		state, recorded, err := resolve(waiting.dependsOn)
		if err != nil || !recorded {
			continue
		}
		wakeWhen := waiting.wakeWhen
		if wakeWhen == "" {
			wakeWhen = LaunchCompleted
		}
		switch {
		case state == wakeWhen:
			decisions = append(decisions, decision{ticket: waiting.ticket, state: LaunchQueued})
		case state == LaunchAbandoned:
			decisions = append(decisions, decision{ticket: waiting.ticket, state: LaunchNeedsHuman,
				reason: fmt.Sprintf("dependency %s was abandoned and cannot satisfy the wait for %s", waiting.dependsOn, wakeWhen)})
		case state == LaunchFailed:
			decisions = append(decisions, decision{ticket: waiting.ticket, state: LaunchFailed,
				reason: fmt.Sprintf("dependency %s failed", waiting.dependsOn)})
		case state == LaunchCompleted:
			decisions = append(decisions, decision{ticket: waiting.ticket, state: LaunchNeedsHuman,
				reason: fmt.Sprintf("dependency %s completed but the wait requires %s", waiting.dependsOn, wakeWhen)})
		}
	}
	if len(decisions) == 0 {
		return nil
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	defer q.projectLocked()
	now := q.now().UTC().Format(time.RFC3339Nano)
	moved := make([]uint64, 0, len(decisions))
	for _, decision := range decisions {
		entry, ok := q.entries[decision.ticket]
		if !ok || entry.State != LaunchWaitingForDependency {
			continue
		}
		switch decision.state {
		case LaunchQueued:
			entry.State = LaunchQueued
			entry.Action = "dependency-satisfied"
			entry.LastError = ""
		case LaunchFailed:
			entry.State = LaunchFailed
			entry.Action = "dependency-failed"
			entry.LastError = decision.reason
		default:
			entry.State = LaunchNeedsHuman
			entry.Action = "dependency-unsatisfied"
			entry.Question = "The dependency reached a terminal state that cannot satisfy the wait; continue, revise, or abandon?"
			entry.Finding = decision.reason
			entry.LastError = decision.reason
		}
		entry.Phase = ""
		entry.ParkedAt = ""
		entry.UpdatedAt = now
		if err := q.appendLocked(&entry); err != nil {
			q.logger.Printf("eland: launch queue append: %v", err)
			continue
		}
		q.entries[decision.ticket] = entry
		moved = append(moved, decision.ticket)
	}
	return moved
}

// MarkNeedsHuman parks an entry for an authorized decision. It is never claimed
// and never auto-cancelled.
func (q *LaunchQueue) MarkNeedsHuman(ticket uint64, question, finding, reason string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	defer q.projectLocked()
	entry, ok := q.entries[ticket]
	if !ok {
		return
	}
	if entry.State == LaunchNeedsHuman && entry.Question == question && entry.Finding == finding {
		return
	}
	entry.State = LaunchNeedsHuman
	entry.Phase = ""
	entry.Action = "needs-human"
	entry.PID = 0
	entry.Blockers = []string{}
	entry.PendingLease = nil
	entry.HeldBy = ""
	entry.ExpiresAt = ""
	entry.Question = question
	entry.Finding = finding
	entry.LastError = reason
	entry.UpdatedAt = q.now().UTC().Format(time.RFC3339Nano)
	if err := q.appendLocked(&entry); err != nil {
		q.logger.Printf("eland: launch queue append: %v", err)
	} else {
		q.entries[ticket] = entry
	}
}

// MarkAbandoned records an authorized decision already present in the writer's
// record. It is not the proposal path: an agent proposal writes needs-human.
func (q *LaunchQueue) MarkAbandoned(ticket uint64, actor, reason, decidedAt string) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	defer q.projectLocked()
	entry, ok := q.entries[ticket]
	if !ok {
		return fmt.Errorf("no queue entry for ticket %d", ticket)
	}
	if err := ValidateAbandonedEntry(actor, reason, decidedAt); err != nil {
		return err
	}
	entry.State = LaunchAbandoned
	entry.Phase = ""
	entry.Action = "abandoned"
	entry.PID = 0
	entry.Blockers = []string{}
	entry.PendingLease = nil
	entry.HeldBy = ""
	entry.ExpiresAt = ""
	entry.AbandonedBy = strings.TrimSpace(actor)
	entry.AbandonReason = strings.TrimSpace(reason)
	entry.DecidedAt = strings.TrimSpace(decidedAt)
	entry.Question = ""
	entry.Finding = ""
	entry.LastError = ""
	entry.UpdatedAt = q.now().UTC().Format(time.RFC3339Nano)
	if err := q.appendLocked(&entry); err != nil {
		return err
	}
	q.entries[ticket] = entry
	// The authorized abandonment also settles the issue's other active tickets;
	// they inherit the decision's actor and reason.
	q.settleIssueLocked(entry.Issue, LaunchAbandoned, entry.AbandonedBy, entry.AbandonReason, entry.DecidedAt, ticket)
	return nil
}

// MarkRunning returns a live process with no pending lease to running.
func (q *LaunchQueue) MarkRunning(ticket uint64, pid int) {
	q.mu.Lock()
	defer q.mu.Unlock()
	defer q.projectLocked()
	entry, ok := q.entries[ticket]
	if !ok {
		return
	}
	if entry.State == LaunchActive && entry.Phase == "running" && entry.PID == pid {
		return
	}
	entry.State = LaunchActive
	entry.Phase = "running"
	entry.Action = "running"
	entry.PID = pid
	entry.Blockers = []string{}
	entry.PendingLease = nil
	entry.HeldBy = ""
	entry.ExpiresAt = ""
	entry.LastError = ""
	entry.UpdatedAt = q.now().UTC().Format(time.RFC3339Nano)
	if err := q.appendLocked(&entry); err != nil {
		q.logger.Printf("eland: launch queue append: %v", err)
	} else {
		q.entries[ticket] = entry
	}
}

// appendLocked writes one full snapshot to the Sassaby collection. The newest
// row for a ticket is its state; the older rows are the audit trail.
func (q *LaunchQueue) appendLocked(entry *LaunchEntry) error {
	entry.Version = launchRecordVersion
	entry.UpdatedAt = q.now().UTC().Format(time.RFC3339Nano)
	// Dependency attributes belong to the wait. Any other state drops them in
	// place, so a caller cannot persist "parked on" beside an active row.
	if entry.State != LaunchWaitingForDependency {
		entry.DependsOn = ""
		entry.WakeWhen = ""
		entry.ParkedAt = ""
	}
	entry.LegacyState = ""
	entry.AuthorityError = ""
	entry.Position = 0
	encoded, err := json.Marshal(*entry)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(q.path), 0o700); err != nil {
		return err
	}
	if q.plain {
		return appendPlainQueueFile(q.path, encoded)
	}
	file, err := os.OpenFile(q.path+"[_count]", os.O_CREATE|os.O_WRONLY|os.O_TRUNC|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return err
	}
	_, writeErr := file.Write(append(encoded, '\n'))
	if closeErr := file.Close(); writeErr == nil {
		writeErr = closeErr
	}
	return writeErr
}

func appendPlainQueueFile(path string, encoded []byte) error {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	_, writeErr := file.Write(append(encoded, '\n'))
	if closeErr := file.Close(); writeErr == nil {
		writeErr = closeErr
	}
	return writeErr
}

func launchTarget(request LaunchRequest) (kind, path string, err error) {
	kind = strings.TrimSpace(request.Kind)
	path = strings.TrimSpace(request.Path)
	if kind == "" && request.Author != nil {
		kind = LaunchKindAuthor
	}
	if kind == LaunchKindAuthor {
		if request.Author == nil {
			return "", "", fmt.Errorf("authoring requires an author request")
		}
		if path == "" {
			path = strings.TrimSpace(request.Author.Cwd)
		}
		if path == "" || !filepath.IsAbs(path) || filepath.Clean(path) != path {
			return "", "", fmt.Errorf("authoring working directory %q must be a clean absolute path", path)
		}
		info, statErr := os.Stat(path)
		if statErr != nil || !info.IsDir() {
			return "", "", fmt.Errorf("authoring working directory %q is not a directory", path)
		}
		if strings.TrimSpace(request.Issue) == "" {
			return "", "", fmt.Errorf("authoring requires an issue")
		}
		if _, err := planInput(request.Author.PromptFile, path, "prompt file", true); err != nil {
			return "", "", err
		}
		if _, err := planInput(request.Author.Config, path, "config", true); err != nil {
			return "", "", err
		}
		if _, err := planInput(request.Author.Machine, path, "machine", true); err != nil {
			return "", "", err
		}
		if _, err := cleanAbsolute(request.Author.StateRoot, "state root"); err != nil {
			return "", "", err
		}
		for _, optional := range []struct {
			value string
			name  string
		}{
			{request.Author.ContextFile, "request-context file"},
			{request.Author.SurfaceManifest, "surface manifest"},
			{request.Author.Report, "model-validation report"},
		} {
			if strings.TrimSpace(optional.value) == "" {
				continue
			}
			if _, err := planInput(optional.value, path, optional.name, false); err != nil {
				return "", "", err
			}
		}
		if provider := strings.TrimSpace(request.Author.ProviderID); provider != "" && provider != "blesbok" && provider != "modelrouter" {
			return "", "", fmt.Errorf("provider %q must be blesbok or modelrouter", provider)
		}
		if strings.TrimSpace(request.Author.MaxDuration) != "" {
			if _, err := time.ParseDuration(request.Author.MaxDuration); err != nil {
				return "", "", fmt.Errorf("max duration %q: %w", request.Author.MaxDuration, err)
			}
		}
		return kind, path, nil
	}
	if path == "" {
		if strings.TrimSpace(request.Run) != "" && strings.TrimSpace(request.Route) != "" {
			return "", "", fmt.Errorf("enqueue takes exactly one of run or route")
		}
		if strings.TrimSpace(request.Run) != "" {
			kind, path = LaunchKindRun, request.Run
		} else if strings.TrimSpace(request.Route) != "" {
			kind, path = LaunchKindRoute, request.Route
		}
	}
	if kind == "" {
		kind = LaunchKindRun
	}
	if kind != LaunchKindRun && kind != LaunchKindRoute {
		return "", "", fmt.Errorf("kind must be %q, %q or %q", LaunchKindRun, LaunchKindRoute, LaunchKindAuthor)
	}
	path = strings.TrimSpace(path)
	if path == "" || !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return "", "", fmt.Errorf("path %q must be a clean absolute path", path)
	}
	if kind == LaunchKindRun {
		info, statErr := os.Stat(path)
		if statErr != nil || !info.IsDir() {
			return "", "", fmt.Errorf("run %q is not a directory", path)
		}
	} else {
		info, statErr := os.Stat(path)
		if statErr != nil || !info.Mode().IsRegular() {
			return "", "", fmt.Errorf("route %q is not a regular file", path)
		}
	}
	return kind, path, nil
}

func launchRunDir(kind, path string) string {
	if kind == LaunchKindRun || kind == LaunchKindAuthor {
		return path
	}
	return filepath.Dir(path)
}

func activeLaunchState(state string) bool {
	switch state {
	case LaunchQueued, LaunchActive, LaunchWaitingForLease, LaunchWaitingForDependency,
		LaunchNeedsHuman, LaunchFailed:
		return true
	}
	return false
}

// terminalLaunchState reports whether a queue or workflow state ends a ticket.
func terminalLaunchState(state string) bool {
	return state == LaunchCompleted || state == LaunchAbandoned
}

// terminalTicketLocked returns the newest terminal ticket for an issue. A
// ticket that reached the terminal state itself (not a sibling settled from it)
// is preferred: that is the ticket which recorded the finished route.
func (q *LaunchQueue) terminalTicketLocked(issue string) (LaunchEntry, bool) {
	issue = strings.TrimSpace(issue)
	var best, settled LaunchEntry
	found, settledFound := false, false
	for _, entry := range q.entries {
		if issue == "" || entry.Issue != issue || !terminalLaunchState(entry.State) {
			continue
		}
		if entry.Action == "settled" {
			if !settledFound || entry.Ticket > settled.Ticket {
				settled, settledFound = entry, true
			}
			continue
		}
		if !found || entry.Ticket > best.Ticket {
			best, found = entry, true
		}
	}
	if found {
		return best, true
	}
	return settled, settledFound
}

// oldestActiveForIssueLocked returns the issue's oldest active ticket, whatever
// path admitted it.
func (q *LaunchQueue) oldestActiveForIssueLocked(issue string) (LaunchEntry, bool) {
	issue = strings.TrimSpace(issue)
	var best LaunchEntry
	found := false
	for _, entry := range q.entries {
		if issue == "" || entry.Issue != issue || !activeLaunchState(entry.State) {
			continue
		}
		if !found || entry.Ticket < best.Ticket {
			best, found = entry, true
		}
	}
	return best, found
}

// entryTerminalSnapshot reads the issue leaf for an entry and reports it only
// when the recorded state is terminal. The issue's own leaf is authoritative;
// a run directory may hold an older record.
func (q *LaunchQueue) entryTerminalSnapshot(entry LaunchEntry) (workflowSnapshot, bool) {
	if strings.TrimSpace(entry.Issue) == "" {
		return workflowSnapshot{}, false
	}
	runDir := entry.RunDir
	if runDir == "" {
		runDir = launchRunDir(entry.Kind, entry.Path)
	}
	snapshot, ok := readWorkflowSnapshot(runDir, entry.Issue, q.storageRoot)
	if stateDir := derivedStateDir(q.storageRoot, entry.Issue); stateDir != "" {
		if leaf, leafOK := readWorkflowSnapshotFile(stateDir); leafOK {
			snapshot, ok = leaf, true
		}
	}
	if !ok || !terminalLaunchState(snapshot.State) {
		return workflowSnapshot{}, false
	}
	return snapshot, true
}

// newestTicketLocked returns the newest ticket for an issue, whatever its
// state. It is only used to name a ticket in a refusal when the leaf record is
// terminal but no terminal ticket row exists yet.
func (q *LaunchQueue) newestTicketLocked(issue string) (uint64, bool) {
	issue = strings.TrimSpace(issue)
	var ticket uint64
	for _, entry := range q.entries {
		if issue == "" || entry.Issue != issue {
			continue
		}
		if entry.Ticket > ticket {
			ticket = entry.Ticket
		}
	}
	return ticket, ticket > 0
}

// runTicketLocked maps a workflow record's run id to the queue ticket that
// launched it. This is only used to name the ticket in a refusal when no
// terminal ticket row is available.
func (q *LaunchQueue) runTicketLocked(issue, run string) (uint64, bool) {
	run = strings.TrimSpace(run)
	if run == "" {
		return 0, false
	}
	var ticket uint64
	for _, entry := range q.entries {
		if entry.Issue != issue {
			continue
		}
		runDir := entry.RunDir
		if runDir == "" {
			runDir = launchRunDir(entry.Kind, entry.Path)
		}
		if filepath.Base(runDir) != run {
			continue
		}
		if entry.Ticket > ticket {
			ticket = entry.Ticket
		}
	}
	return ticket, ticket > 0
}

func knownLaunchState(state string) bool {
	_, _, _, err := CanonicalLaunchState(state)
	return err == nil
}

func normalizeResources(resources []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(resources))
	for _, resource := range resources {
		resource = strings.TrimSpace(resource)
		if resource == "" || seen[resource] || resource == "merge:development" {
			continue
		}
		seen[resource] = true
		out = append(out, resource)
	}
	sort.Strings(out)
	return out
}

func blockersFor(resources []string, held map[string]bool) []string {
	out := []string{}
	for _, resource := range resources {
		if held[resource] {
			out = append(out, resource)
		}
	}
	sort.Strings(out)
	return out
}

func sameStrings(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}

type routeLeaseDocument struct {
	Entry      string   `json:"entry"`
	Terminal   []string `json:"terminal"`
	NodeLeases []struct {
		FromNode    string   `json:"fromNode"`
		ThroughNode string   `json:"throughNode"`
		AtNode      string   `json:"atNode"`
		Leases      []string `json:"leases"`
	} `json:"nodeLeases"`
	Steps map[string]struct {
		Locks []string `json:"locks"`
	} `json:"steps"`
}

func readRouteLeaseDocument(path string) (routeLeaseDocument, error) {
	var document routeLeaseDocument
	body, err := os.ReadFile(path)
	if err != nil {
		return document, err
	}
	if err := json.Unmarshal(body, &document); err != nil {
		return document, err
	}
	return document, nil
}

// deriveLaunchResources is intentionally conservative. A route admits on the
// spans that open at its entry state; a run uses the writer's current lease
// snapshot when it exists, otherwise the union of its non-merge spans. It never
// reserves merge:development: that key belongs to the trunk write, not to a
// planning or build launch.
func deriveLaunchResources(kind, path, issue, storageRoot string) ([]string, error) {
	if kind == LaunchKindAuthor {
		return nil, nil
	}
	routePath := path
	if kind == LaunchKindRun {
		routePath = filepath.Join(path, "route.accepted.json")
	}
	document, err := readRouteLeaseDocument(routePath)
	if err != nil {
		return nil, fmt.Errorf("read route for lease resources: %w", err)
	}
	if kind == LaunchKindRun {
		if snapshot, ok := readLaunchLeaseSnapshot(path, issue, storageRoot); ok {
			return normalizeResources(snapshot.Keys), nil
		}
	}
	if kind == LaunchKindRoute && document.Entry != "" {
		var keys []string
		for _, span := range document.NodeLeases {
			if span.AtNode == document.Entry || span.FromNode == document.Entry {
				keys = append(keys, span.Leases...)
			}
		}
		if len(keys) > 0 {
			return normalizeResources(keys), nil
		}
	}
	var keys []string
	for _, span := range document.NodeLeases {
		keys = append(keys, span.Leases...)
	}
	if len(keys) == 0 {
		for _, step := range document.Steps {
			keys = append(keys, step.Locks...)
		}
	}
	return normalizeResources(keys), nil
}

const leaseSnapshotPending = "lease-pending"

type launchLeaseSnapshot struct {
	State     string   `json:"state"`
	LeaseID   string   `json:"leaseId"`
	Keys      []string `json:"keys"`
	ExpiresAt string   `json:"expiresAt"`
	Pending   *struct {
		Keys     []string `json:"keys"`
		Blockers []struct {
			Resource string `json:"resource"`
		} `json:"blockers"`
	} `json:"pending"`
}

func launchStateDir(runDir, issue, storageRoot string) string {
	if body, err := os.ReadFile(filepath.Join(runDir, "planning.json")); err == nil {
		var planning struct {
			StateDir string `json:"stateDir"`
		}
		if json.Unmarshal(body, &planning) == nil && strings.TrimSpace(planning.StateDir) != "" {
			return planning.StateDir
		}
	}
	project, number, ok := splitIssueRef(issue)
	if ok && storageRoot != "" {
		return filepath.Join(storageRoot, project, number, "state")
	}
	return ""
}

func readLaunchLeaseSnapshot(runDir, issue, storageRoot string) (launchLeaseSnapshot, bool) {
	stateDir := launchStateDir(runDir, issue, storageRoot)
	if stateDir == "" {
		return launchLeaseSnapshot{}, false
	}
	snapshot, ok := readLeaseSnapshotFile(stateDir)
	if !ok {
		return launchLeaseSnapshot{}, false
	}
	if snapshot.State == leaseSnapshotPending {
		if snapshot.Pending != nil && len(snapshot.Pending.Keys) > 0 {
			snapshot.Keys = append([]string(nil), snapshot.Pending.Keys...)
		}
		for _, blocker := range snapshot.Pending.Blockers {
			snapshot.Keys = append(snapshot.Keys, blocker.Resource)
		}
		snapshot.Keys = normalizeResources(snapshot.Keys)
	}
	return snapshot, true
}

// readLeaseSnapshotFile reads the writer's lease snapshot from one state
// directory. A missing or malformed file is not a hold.
func readLeaseSnapshotFile(stateDir string) (launchLeaseSnapshot, bool) {
	if strings.TrimSpace(stateDir) == "" {
		return launchLeaseSnapshot{}, false
	}
	body, err := os.ReadFile(filepath.Join(stateDir, "lease.json"))
	if err != nil {
		return launchLeaseSnapshot{}, false
	}
	var snapshot launchLeaseSnapshot
	if json.Unmarshal(body, &snapshot) != nil {
		return launchLeaseSnapshot{}, false
	}
	return snapshot, true
}

// workflowSnapshot is the writer-read canonical workflow record at
// <stateDir>/workflow.json. It is separate from the lease state.
type workflowSnapshot struct {
	State          string   `json:"state"`
	Run            string   `json:"run,omitempty"`
	Phase          string   `json:"phase,omitempty"`
	Gate           string   `json:"gate,omitempty"`
	GateResult     string   `json:"gateResult,omitempty"`
	LastError      string   `json:"lastError,omitempty"`
	RetryCount     int      `json:"retryCount,omitempty"`
	PendingLease   []string `json:"pendingLease,omitempty"`
	HeldBy         string   `json:"heldBy,omitempty"`
	ExpiresAt      string   `json:"expiresAt,omitempty"`
	DependsOn      string   `json:"dependsOn,omitempty"`
	WakeWhen       string   `json:"wakeWhen,omitempty"`
	ParkedAt       string   `json:"parkedAt,omitempty"`
	Question       string   `json:"question,omitempty"`
	Finding        string   `json:"finding,omitempty"`
	AbandonedBy    string   `json:"abandonedBy,omitempty"`
	AbandonReason  string   `json:"abandonReason,omitempty"`
	DecidedAt      string   `json:"decidedAt,omitempty"`
	LegacyState    string   `json:"-"`
	AuthorityError string   `json:"-"`
}

func readWorkflowSnapshot(runDir, issue, storageRoot string) (workflowSnapshot, bool) {
	stateDir := launchStateDir(runDir, issue, storageRoot)
	if stateDir != "" {
		if snapshot, ok := readWorkflowSnapshotFile(stateDir); ok {
			return snapshot, true
		}
	}
	// A route directory can carry its own state/ without a planning receipt.
	if strings.TrimSpace(runDir) != "" {
		if snapshot, ok := readWorkflowSnapshotFile(filepath.Join(runDir, "state")); ok {
			return snapshot, true
		}
	}
	return workflowSnapshot{}, false
}

func readWorkflowSnapshotFile(stateDir string) (workflowSnapshot, bool) {
	if strings.TrimSpace(stateDir) == "" {
		return workflowSnapshot{}, false
	}
	body, err := os.ReadFile(filepath.Join(stateDir, "workflow.json"))
	if err != nil {
		return workflowSnapshot{}, false
	}
	var snapshot workflowSnapshot
	if err := json.Unmarshal(body, &snapshot); err != nil {
		return workflowSnapshot{AuthorityError: "workflow.json is unreadable: " + err.Error()}, true
	}
	state, phase, legacy, err := CanonicalLaunchState(snapshot.State)
	if err != nil {
		snapshot.State = ""
		snapshot.AuthorityError = err.Error()
		return snapshot, true
	}
	if legacy {
		snapshot.LegacyState = snapshot.State
	}
	snapshot.State = state
	if snapshot.Phase == "" {
		snapshot.Phase = phase
	}
	if snapshot.State == LaunchAbandoned {
		if err := ValidateAbandonedEntry(snapshot.AbandonedBy, snapshot.AbandonReason, snapshot.DecidedAt); err != nil {
			snapshot.AuthorityError = err.Error()
		}
	}
	return snapshot, true
}

func leaseStopReason(reason string) bool {
	lower := strings.ToLower(reason)
	return strings.Contains(lower, "lease:") ||
		strings.Contains(lower, "lease pending") ||
		strings.Contains(lower, "resources are held") ||
		strings.Contains(lower, "kudu:")
}

func routeTerminal(path, state string) bool {
	if state == "" {
		return false
	}
	document, err := readRouteLeaseDocument(path)
	if err != nil {
		return false
	}
	for _, terminal := range document.Terminal {
		if terminal == state {
			return true
		}
	}
	return false
}

func lastStopReason(runDir string) string {
	lines := tailLines(filepath.Join(runDir, "journal.jsonl"), recordWindow)
	for index := len(lines) - 1; index >= 0; index-- {
		var row struct {
			Outcome string `json:"outcome"`
			Reason  string `json:"reason"`
		}
		if json.Unmarshal([]byte(lines[index]), &row) != nil {
			continue
		}
		if row.Outcome == "stopped" {
			return row.Reason
		}
	}
	return ""
}

// LeaseAvailability is the slice of Kudu a scheduler needs. The production
// implementation queries the mounted lease store; tests inject a map.
type LeaseAvailability interface {
	Held(context.Context) (map[string]bool, error)
}

// LeaseStatus is the part of a held lease a stop result reports.
type LeaseStatus struct {
	LeaseID   string
	Resources []string
	ExpiresAt string
	Valid     bool
}

// LeaseInspector answers whether one lease id is still held. A nil result means
// the store does not list it; Valid reports whether a listed lease has expired.
type LeaseInspector interface {
	Lease(context.Context, string) (*LeaseStatus, error)
}

// KuduLeases reads the live lease document from a mounted Kudu store.
type KuduLeases struct{ Root string }

// Held returns every resource currently held by a valid lease.
func (k KuduLeases) Held(ctx context.Context) (map[string]bool, error) {
	if strings.TrimSpace(k.Root) == "" {
		return nil, fmt.Errorf("lease store root is not configured")
	}
	client, err := kudu.OpenSassaby(k.Root, kudu.Options{Service: "eland"})
	if err != nil {
		return nil, err
	}
	status, err := client.Status(ctx, kudu.StatusRequest{})
	if err != nil {
		return nil, err
	}
	held := map[string]bool{}
	for _, lease := range status.Leases {
		if !lease.Valid {
			continue
		}
		for _, grant := range lease.Resources {
			held[grant.Resource] = true
		}
	}
	return held, nil
}

// Lease reads one lease by id from the mounted store. A lease the store no
// longer lists is a released lease; a listed lease with Valid false has expired
// and is no longer a hold.
func (k KuduLeases) Lease(ctx context.Context, leaseID string) (*LeaseStatus, error) {
	if strings.TrimSpace(leaseID) == "" {
		return nil, nil
	}
	if strings.TrimSpace(k.Root) == "" {
		return nil, fmt.Errorf("lease store root is not configured")
	}
	client, err := kudu.OpenSassaby(k.Root, kudu.Options{Service: "eland"})
	if err != nil {
		return nil, err
	}
	status, err := client.Status(ctx, kudu.StatusRequest{LeaseID: leaseID})
	if err != nil {
		return nil, err
	}
	for _, lease := range status.Leases {
		if lease.ID != leaseID {
			continue
		}
		resources := make([]string, 0, len(lease.Resources))
		for _, grant := range lease.Resources {
			resources = append(resources, grant.Resource)
		}
		sort.Strings(resources)
		return &LeaseStatus{
			LeaseID: lease.ID, Resources: resources,
			ExpiresAt: lease.ExpiresAt.UTC().Format(time.RFC3339), Valid: lease.Valid,
		}, nil
	}
	return nil, nil
}

// RouteStarter starts one Hartebeest run or route. HartebeestController
// implements it; tests inject a fake.
type RouteStarter interface {
	Start(context.Context, HartebeestStart) (HartebeestResult, error)
}

// LaunchScheduler drives the queue: it reconciles running entries, refreshes
// blockers from Kudu, and starts the oldest eligible entry.
type LaunchScheduler struct {
	queue        *LaunchQueue
	leases       LeaseAvailability
	starter      RouteStarter
	interval     time.Duration
	maxAttempts  int
	retryBackoff time.Duration
	startGrace   time.Duration
	now          func() time.Time
	processAlive func(int) bool
	logger       *log.Logger
}

// NewLaunchScheduler validates and builds a scheduler. The process check is a
// field so tests can decide whether a recorded PID is alive.
func NewLaunchScheduler(queue *LaunchQueue, leases LeaseAvailability, starter RouteStarter, interval time.Duration, maxAttempts int, retryBackoff, startGrace time.Duration, now func() time.Time, logger *log.Logger) (*LaunchScheduler, error) {
	if queue == nil || leases == nil || starter == nil {
		return nil, fmt.Errorf("launch scheduler needs a queue, a lease source and a starter")
	}
	if interval <= 0 {
		interval = 10 * time.Second
	}
	if maxAttempts <= 0 {
		maxAttempts = 5
	}
	if retryBackoff <= 0 {
		retryBackoff = 30 * time.Second
	}
	if startGrace <= 0 {
		startGrace = 30 * time.Second
	}
	if now == nil {
		now = time.Now
	}
	if logger == nil {
		logger = log.Default()
	}
	return &LaunchScheduler{
		queue: queue, leases: leases, starter: starter, interval: interval,
		maxAttempts: maxAttempts, retryBackoff: retryBackoff, startGrace: startGrace,
		now: now, logger: logger, processAlive: hartebeestProcess,
	}, nil
}

// Run reconciles immediately, then on the configured interval.
func (s *LaunchScheduler) Run(ctx context.Context) {
	if err := s.Reconcile(ctx); err != nil && ctx.Err() == nil {
		s.logger.Printf("eland: launch queue: %v", err)
	}
	s.queue.TransferTerminal()
	ticker := time.NewTicker(s.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := s.Reconcile(ctx); err != nil && ctx.Err() == nil {
				s.logger.Printf("eland: launch queue: %v", err)
			}
			s.queue.TransferTerminal()
		}
	}
}

// Reconcile performs one admission pass.
func (s *LaunchScheduler) Reconcile(ctx context.Context) error {
	now := s.now()
	// A dependency wait is evaluated on the normal scan, never polled on a
	// timer of its own: a satisfied dependency requeues the parked entry, and
	// an abandoned or failed one asks for a decision or fails the entry.
	s.queue.EvaluateDependencies(s.dependencyState)
	// A terminal leaf discovered on a scan settles the issue's stale tickets,
	// including tickets recovered from a queue written before the transition was
	// observed. Without this they would remain active and eligible.
	s.settleTerminalIssues()
	// A queue entry can be recovered without the PID that started it: Eland may
	// have restarted after the launch but before MarkStarted committed. Adopt the
	// exact run the controller is already managing instead of starting a second
	// Hartebeest for the same run directory.
	running, exited := s.managedRuns()
	for _, entry := range s.queue.Entries() {
		// Settled rows are reported by the queue for audit but are no longer
		// reconciled or launched.
		if !activeLaunchState(entry.State) {
			continue
		}
		if entry.PID == 0 && (entry.State == LaunchQueued || entry.State == LaunchWaitingForLease) {
			runDir := entry.RunDir
			if runDir == "" {
				runDir = launchRunDir(entry.Kind, entry.Path)
			}
			if run, ok := running[runDir]; ok && settlesTicket(run, entry) {
				s.queue.MarkStarted(entry.Ticket, HartebeestResult{
					PID: run.PID, Run: run.Run, Route: run.Route,
					LogPath: run.LogPath, StartedAt: run.StartedAt,
					Issue: run.Issue, Leaf: run.Leaf,
				}, now)
				continue
			}
			if run, ok := exited[runDir]; ok && settlesTicket(run, entry) {
				s.settleExited(entry, now)
				continue
			}
		}
		if entry.PID > 0 {
			if s.processAlive(entry.PID) {
				if snapshot, ok := readWorkflowSnapshot(entry.RunDir, entry.Issue, s.queue.storageRoot); ok {
					switch snapshot.State {
					case LaunchWaitingForLease:
						s.queue.MarkLeasePending(entry.Ticket, entry.PID, snapshot.PendingLease,
							snapshot.HeldBy, snapshot.ExpiresAt, snapshot.RetryCount, snapshot.LastError)
						continue
					case LaunchWaitingForDependency:
						s.queue.MarkWaitingForDependency(entry.Ticket, entry.PID, snapshot.DependsOn,
							snapshot.WakeWhen, snapshot.ParkedAt, snapshot.LastError)
						continue
					case LaunchActive:
						s.queue.MarkRunning(entry.Ticket, entry.PID)
						continue
					}
				}
				if snapshot, ok := readLaunchLeaseSnapshot(entry.RunDir, entry.Issue, s.queue.storageRoot); ok && snapshot.State == leaseSnapshotPending {
					s.queue.MarkLeasePending(entry.Ticket, entry.PID, snapshot.Keys, "", "", 0, "Hartebeest is waiting for a lease")
				} else if entry.State == LaunchWaitingForLease {
					s.queue.MarkRunning(entry.Ticket, entry.PID)
				}
				continue
			}
			s.settleExited(entry, now)
			continue
		}
		if entry.State == LaunchActive && entry.Phase == "starting" {
			if started, ok := parseInstant(entry.LastAttemptAt); ok && now.Sub(started) >= s.startGrace {
				s.queue.MarkStartFailed(entry.Ticket, "start never produced a Hartebeest pid", now, s.retryBackoff, s.maxAttempts)
			}
		}
	}
	// A terminal transition discovered above — completed, abandoned or failed —
	// is a dependency transition too: evaluate once more in the same pass so a
	// parked entry does not wait for the next scan to notice it.
	s.queue.EvaluateDependencies(s.dependencyState)
	held, err := s.leases.Held(ctx)
	if err != nil {
		s.queue.SetScan(now, err)
		return err
	}
	s.queue.RefreshBlockers(held)
	claim, ok, err := s.queue.ClaimNext(now, held)
	if err != nil {
		s.queue.SetScan(now, err)
		return err
	}
	if ok {
		request := HartebeestStart{
			LogPath: claim.LogPath, ProviderID: claim.ProviderID,
			Report: claim.Report, MaxDuration: claim.MaxDuration,
		}
		switch claim.Kind {
		case LaunchKindAuthor:
			request.Plan = claim.Author
		case LaunchKindRoute:
			request.Route = claim.Path
		default:
			request.Run = claim.Path
		}
		result, startErr := s.starter.Start(ctx, request)
		if startErr != nil {
			s.queue.MarkStartFailed(claim.Ticket, startErr.Error(), s.now(), s.retryBackoff, s.maxAttempts)
		} else {
			s.queue.MarkStarted(claim.Ticket, result, s.now())
		}
	}
	s.queue.SetScan(now, nil)
	return nil
}

// settleTerminalIssues settles the active tickets of every issue whose leaf
// already records a terminal state. An issue with an explicit re-open ticket is
// exempt: that ticket is the authorized new attempt and may still start.
func (s *LaunchScheduler) settleTerminalIssues() {
	issues := map[string][]LaunchEntry{}
	for _, entry := range s.queue.Entries() {
		if !activeLaunchState(entry.State) || strings.TrimSpace(entry.Issue) == "" {
			continue
		}
		issues[entry.Issue] = append(issues[entry.Issue], entry)
	}
	for issue, entries := range issues {
		reopened := false
		for _, entry := range entries {
			if entry.Reopened {
				reopened = true
				break
			}
		}
		if reopened {
			continue
		}
		var snapshot workflowSnapshot
		terminal := false
		for _, entry := range entries {
			if candidate, ok := s.queue.entryTerminalSnapshot(entry); ok {
				snapshot, terminal = candidate, true
				break
			}
		}
		if !terminal {
			continue
		}
		actor, reason, decidedAt := "", fmt.Sprintf("issue leaf recorded terminal state %s", snapshot.State), ""
		if snapshot.State == LaunchAbandoned {
			actor, reason, decidedAt = snapshot.AbandonedBy, snapshot.AbandonReason, snapshot.DecidedAt
		}
		s.queue.SettleIssue(issue, snapshot.State, actor, reason, decidedAt)
	}
}

// dependencyState resolves the recorded workflow state of a named dependency.
// Eland's own queue is the first authority; a run or route path and a canonical
// issue reference read the writer's workflow record. A dependency with no
// record is reported as unrecorded, never guessed.
func (s *LaunchScheduler) dependencyState(ref string) (string, bool, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return "", false, nil
	}
	if entry, ok := s.queue.Lookup(ref); ok {
		return entry.State, true, nil
	}
	if filepath.IsAbs(ref) {
		runDir := ref
		if info, err := os.Stat(ref); err == nil && info.Mode().IsRegular() {
			runDir = filepath.Dir(ref)
		}
		if snapshot, ok := readWorkflowSnapshot(runDir, "", s.queue.storageRoot); ok && snapshot.State != "" {
			return snapshot.State, true, nil
		}
		return "", false, nil
	}
	if project, number, ok := splitIssueRef(ref); ok && s.queue.storageRoot != "" {
		stateDir := filepath.Join(s.queue.storageRoot, project, number, "state")
		if snapshot, ok := readWorkflowSnapshotFile(stateDir); ok && snapshot.State != "" {
			return snapshot.State, true, nil
		}
	}
	return "", false, nil
}

// managedRuns indexes the controller's runs by run directory. A starter that
// cannot enumerate its runs (a test fake) yields empty maps and leaves the
// existing queue behaviour unchanged.
func (s *LaunchScheduler) managedRuns() (running, exited map[string]HartebeestRun) {
	running = map[string]HartebeestRun{}
	exited = map[string]HartebeestRun{}
	lister, ok := s.starter.(interface{ State() []HartebeestRun })
	if !ok {
		return running, exited
	}
	for _, run := range lister.State() {
		if run.Run == "" {
			continue
		}
		if run.Status == "running" {
			running[run.Run] = run
		} else {
			exited[run.Run] = run
		}
	}
	return running, exited
}

// settlesTicket reports whether an exited Hartebeest run may settle this queue
// entry. A superseded attempt keeps the same run directory, so the ticket's
// request time is the boundary: a run that started before this ticket was
// requested belongs to the attempt it replaced and must not be read as this
// ticket's result. An adopted run carries no start time; a missing fact never
// excludes the run, so the recovery path is unchanged.
func settlesTicket(run HartebeestRun, entry LaunchEntry) bool {
	started, ok := parseInstant(run.StartedAt)
	if !ok {
		return true
	}
	requested, ok := parseInstant(entry.RequestedAt)
	if !ok {
		return true
	}
	return !started.Before(requested)
}

// settleAuthorExited closes an authoring ticket from the plan log. Acceptance
// creates the successor route ticket in the same transition; a refusal asks for a
// human decision and creates no run.
func (s *LaunchScheduler) settleAuthorExited(entry LaunchEntry, now time.Time) {
	outcome, err := readPlanOutcome(entry.LogPath)
	if err != nil {
		s.queue.MarkFailed(entry.Ticket, "route authoring exited without a readable plan log: "+err.Error(), now)
		return
	}
	switch {
	case outcome.Route != "":
		if _, err := s.queue.AcceptAuthoredRoute(entry.Ticket, outcome.Route, now); err != nil {
			s.queue.MarkNeedsHuman(entry.Ticket,
				"The route was accepted but its route ticket could not be enqueued; inspect the queue.",
				err.Error(), err.Error())
		}
	case outcome.Refusal != "":
		reason := strings.TrimSpace(outcome.Reason)
		if reason == "" {
			reason = "the route planner refused the request"
		}
		s.queue.MarkNeedsHuman(entry.Ticket,
			"The route planner refused the request; inspect the refusal before a new attempt.",
			reason, "route refused: "+outcome.Refusal)
	default:
		s.queue.MarkFailed(entry.Ticket,
			"route authoring exited without a route or refusal: "+planLogTail(entry.LogPath), now)
	}
}

func (s *LaunchScheduler) settleExited(entry LaunchEntry, now time.Time) {
	if entry.Kind == LaunchKindAuthor {
		s.settleAuthorExited(entry, now)
		return
	}
	runDir := entry.RunDir
	if runDir == "" {
		runDir = launchRunDir(entry.Kind, entry.Path)
	}
	if snapshot, ok := readWorkflowSnapshot(runDir, entry.Issue, s.queue.storageRoot); ok {
		s.applyWorkflowSnapshot(entry, snapshot, now)
		return
	}
	// Backward compatibility for a writer that has not published workflow.json.
	state, _, _, outcome := latestHartebeestState(runDir)
	routePath := entry.Path
	if entry.Kind == LaunchKindRun {
		routePath = filepath.Join(runDir, "route.accepted.json")
	}
	if routeTerminal(routePath, state) {
		s.queue.MarkDone(entry.Ticket, "route reached terminal state "+state, now)
		return
	}
	if snapshot, ok := readLaunchLeaseSnapshot(runDir, entry.Issue, s.queue.storageRoot); ok && snapshot.State == leaseSnapshotPending {
		s.queue.MarkLeasePending(entry.Ticket, 0, snapshot.Keys, "", "", 0, "Hartebeest stopped waiting for a lease")
		return
	}
	reason := ""
	if outcome == "stopped" {
		reason = lastStopReason(runDir)
	}
	if leaseStopReason(reason) {
		s.queue.MarkLeasePending(entry.Ticket, 0, nil, "", "", 0, reason)
		return
	}
	if reason == "" {
		reason = "Hartebeest exited at state " + valueOr(state, "unknown")
	}
	s.queue.MarkFailed(entry.Ticket, reason, now)
}

func (s *LaunchScheduler) applyWorkflowSnapshot(entry LaunchEntry, snapshot workflowSnapshot, now time.Time) {
	if snapshot.AuthorityError != "" {
		s.queue.MarkNeedsHuman(entry.Ticket,
			"The writer recorded abandoned without an authorized actor; confirm or reject the abandonment.",
			snapshot.AuthorityError, snapshot.AuthorityError)
		return
	}
	switch snapshot.State {
	case LaunchCompleted:
		s.queue.MarkDone(entry.Ticket, "workflow recorded completed", now)
	case LaunchAbandoned:
		if err := s.queue.MarkAbandoned(entry.Ticket, snapshot.AbandonedBy, snapshot.AbandonReason, snapshot.DecidedAt); err != nil {
			s.queue.MarkNeedsHuman(entry.Ticket,
				"The writer recorded abandoned but the decision is not authorized; confirm or reject it.",
				err.Error(), err.Error())
		}
	case LaunchNeedsHuman:
		s.queue.MarkNeedsHuman(entry.Ticket, snapshot.Question, snapshot.Finding, snapshot.LastError)
	case LaunchFailed:
		s.queue.MarkFailed(entry.Ticket, valueOr(snapshot.LastError, "workflow recorded failed"), now)
	case LaunchWaitingForLease:
		s.queue.MarkLeasePending(entry.Ticket, 0, snapshot.PendingLease,
			snapshot.HeldBy, snapshot.ExpiresAt, snapshot.RetryCount, snapshot.LastError)
	case LaunchWaitingForDependency:
		s.queue.MarkWaitingForDependency(entry.Ticket, 0, snapshot.DependsOn,
			snapshot.WakeWhen, snapshot.ParkedAt, snapshot.LastError)
	case LaunchActive:
		s.queue.MarkFailed(entry.Ticket, "Hartebeest exited while the workflow recorded active", now)
	case LaunchQueued:
		s.queue.MarkFailed(entry.Ticket, "Hartebeest exited before starting a queued workflow", now)
	default:
		s.queue.MarkNeedsHuman(entry.Ticket,
			"The writer recorded a workflow state this reader does not recognize; inspect the run.",
			snapshot.State, "unrecognized workflow state")
	}
}
