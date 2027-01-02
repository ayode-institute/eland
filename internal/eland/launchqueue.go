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

	"github.com/ayode-institute/eland/internal/notify"
	"github.com/ayode-institute/eland/internal/view/records"
	"github.com/ayode-institute/kudu"
)

// Launch queue ticket kinds. The queue is Eland's own admission state; every
// change is appended to the Sassaby collection _index/@pendingLeases, and a
// restart replays the newest row per ticket. It is not a Nyala work queue.
const (
	LaunchKindRun    = "run"
	LaunchKindRoute  = "route"
	LaunchKindAuthor = "author"
)

// Ticket statuses. Status is the ticket's admission status: it is admitted,
// running, suspended in its current machine state, or terminal. It is not a
// machine state and terminality is never inferred from a state name.
const (
	LaunchStatusQueued    = "queued"
	LaunchStatusRunning   = "running"
	LaunchStatusSuspended = "suspended"
	LaunchStatusTerminal  = "terminal"
)

// State kinds are declared by membership in the machine's terminalStates and
// holdingStates lists. A work state is every other declared state.
const (
	StateKindWork     = "work"
	StateKindHolding  = "holding"
	StateKindTerminal = "terminal"
)

// Suspension reasons describe why execution is halted in the current state.
// They are never machine states.
const (
	SuspensionQuestion    = "question"
	SuspensionDecision    = "decision"
	SuspensionFailure     = "failure"
	SuspensionLease       = "lease"
	SuspensionDependency  = "dependency"
	SuspensionCompletion  = "completion"
	SuspensionIdleTimeout = "idle-timeout"
	SuspensionMaxDuration = "max-duration"
)

// Terminal outcomes. Only delivered means the goal was achieved; every other
// outcome requires an authorised decision.
const (
	OutcomeDelivered       = "delivered"
	OutcomeSuperseded      = "superseded"
	OutcomeWithdrawn       = "withdrawn"
	OutcomeDuplicate       = "duplicate"
	OutcomeNotReproducible = "not-reproducible"
	OutcomeRejected        = "rejected"
	OutcomeCancelled       = "cancelled"
)

// WakeWhenTerminal is the default dependency wake condition: any terminal
// ticket, whatever its outcome.
const WakeWhenTerminal = "terminal"

// closedState is the machine state a ticket records when it becomes terminal
// before it ever entered a route.
const closedState = "closed"

// launchRecordVersion is the only queue row version this reader accepts. There
// is no version-1 compatibility path.
const launchRecordVersion = 2

// LeaseSuspension carries the attributes of a lease wait.
type LeaseSuspension struct {
	Pending         []string `json:"pending,omitempty"`
	HeldBy          string   `json:"heldBy,omitempty"`
	ExpiresAt       string   `json:"expiresAt,omitempty"`
	RetryCount      int      `json:"retryCount,omitempty"`
	TicketID        string   `json:"ticketId,omitempty"`
	Position        int      `json:"position,omitempty"`
	WaitersAhead    int      `json:"waitersAhead,omitempty"`
	TicketExpiresAt string   `json:"ticketExpiresAt,omitempty"`
}

// LeaseQueueWait carries the Kudu queue ticket attributes a lease suspension
// may record alongside the pending keys and blockers.
type LeaseQueueWait struct {
	TicketID        string
	Position        int
	WaitersAhead    int
	TicketExpiresAt string
}

// DependencySuspension carries the attributes of a dependency wait.
type DependencySuspension struct {
	DependsOn string `json:"dependsOn"`
	WakeWhen  string `json:"wakeWhen"`
	// MissingProducer is set by reconciliation when no queue ticket or
	// recorded workflow snapshot can advance DependsOn. The ticket stays
	// dependency-suspended at the same state; the flag is advisory visibility.
	MissingProducer bool `json:"missingProducer,omitempty"`
	// MissingProducerReason names why no producer can be reached, including
	// an auto-enqueue failure when a persisted authoring template exists.
	MissingProducerReason string `json:"missingProducerReason,omitempty"`
}

// LaunchSuspension is why execution is halted in the current state. It is never
// a state and never a terminal.
type LaunchSuspension struct {
	Reason      string                `json:"reason"`
	Since       string                `json:"since,omitempty"`
	Question    string                `json:"question,omitempty"`
	Finding     string                `json:"finding,omitempty"`
	DecisionRef string                `json:"decisionRef,omitempty"`
	Lease       *LeaseSuspension      `json:"lease,omitempty"`
	Dependency  *DependencySuspension `json:"dependency,omitempty"`
}

// LaunchTerminal is the completion a ticket records when it ends. A
// non-delivery outcome carries the authorised decision that accepted it.
type LaunchTerminal struct {
	Outcome      string `json:"outcome"`
	Delivered    bool   `json:"delivered"`
	AuthorizedBy string `json:"authorizedBy,omitempty"`
	Reason       string `json:"reason,omitempty"`
	DecidedAt    string `json:"decidedAt,omitempty"`
}

// ValidateDependency is the write-time shape of a dependency wait. The
// dependency is a canonical issue or route reference, or a ticket:<n>
// reference; wakeWhen is `terminal` or one terminal outcome.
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
		wakeWhen = WakeWhenTerminal
	}
	if wakeWhen != WakeWhenTerminal && !validOutcome(wakeWhen) {
		return "", "", fmt.Errorf("wakeWhen %q must be terminal or a terminal outcome", wakeWhen)
	}
	return dependsOn, wakeWhen, nil
}

// ValidateSuspension is the write-time shape of a suspension.
func ValidateSuspension(suspension LaunchSuspension) error {
	if !validSuspensionReason(suspension.Reason) {
		return fmt.Errorf("suspension reason %q is not recognized", suspension.Reason)
	}
	if strings.TrimSpace(suspension.Since) != "" {
		if _, err := time.Parse(time.RFC3339, strings.TrimSpace(suspension.Since)); err != nil {
			return fmt.Errorf("suspension since %q is not RFC3339: %v", suspension.Since, err)
		}
	}
	if suspension.Lease != nil {
		if strings.TrimSpace(suspension.Lease.ExpiresAt) != "" {
			if _, err := time.Parse(time.RFC3339, strings.TrimSpace(suspension.Lease.ExpiresAt)); err != nil {
				return fmt.Errorf("lease expiresAt %q is not RFC3339: %v", suspension.Lease.ExpiresAt, err)
			}
		}
		if suspension.Lease.RetryCount < 0 {
			return fmt.Errorf("lease retryCount must not be negative")
		}
		if suspension.Lease.Position < 0 {
			return fmt.Errorf("lease position must not be negative")
		}
		if suspension.Lease.WaitersAhead < 0 {
			return fmt.Errorf("lease waitersAhead must not be negative")
		}
		if strings.TrimSpace(suspension.Lease.TicketExpiresAt) != "" {
			if _, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(suspension.Lease.TicketExpiresAt)); err != nil {
				return fmt.Errorf("lease ticketExpiresAt %q is not RFC3339: %v", suspension.Lease.TicketExpiresAt, err)
			}
		}
	}
	if suspension.Dependency != nil {
		dependsOn, _, err := ValidateDependency(suspension.Dependency.DependsOn, suspension.Dependency.WakeWhen)
		if err != nil {
			return err
		}
		if dependsOn == "" {
			return fmt.Errorf("a dependency suspension needs dependsOn")
		}
	}
	return nil
}

// ValidateTerminal is the completion contract: delivered, or a non-delivery
// outcome backed by an authorised decision.
func ValidateTerminal(terminal LaunchTerminal) error {
	if !validOutcome(terminal.Outcome) {
		return fmt.Errorf("terminal outcome %q is not recognized", terminal.Outcome)
	}
	if terminal.Delivered != (terminal.Outcome == OutcomeDelivered) {
		return fmt.Errorf("terminal outcome %q and delivered=%t disagree", terminal.Outcome, terminal.Delivered)
	}
	if terminal.Delivered {
		return nil
	}
	return validateTerminalAuthority(terminal.AuthorizedBy, terminal.Reason, terminal.DecidedAt)
}

func validOutcome(outcome string) bool {
	switch outcome {
	case OutcomeDelivered, OutcomeSuperseded, OutcomeWithdrawn, OutcomeDuplicate,
		OutcomeNotReproducible, OutcomeRejected, OutcomeCancelled:
		return true
	}
	return false
}

func validSuspensionReason(reason string) bool {
	switch reason {
	case SuspensionQuestion, SuspensionDecision, SuspensionFailure,
		SuspensionLease, SuspensionDependency, SuspensionCompletion,
		SuspensionIdleTimeout, SuspensionMaxDuration:
		return true
	}
	return false
}

func watchdogSuspensionReason(reason string) bool {
	return reason == SuspensionIdleTimeout || reason == SuspensionMaxDuration
}

func validStateKind(kind string) bool {
	switch kind {
	case StateKindWork, StateKindHolding, StateKindTerminal:
		return true
	}
	return false
}

func validateTerminalAuthority(actor, reason, decidedAt string) error {
	actor = strings.TrimSpace(actor)
	if !strings.HasPrefix(actor, "human:") && !strings.HasPrefix(actor, "policy:") {
		return fmt.Errorf("authorizedBy %q must be human:<identity> or policy:<name>", actor)
	}
	if strings.TrimSpace(reason) == "" {
		return fmt.Errorf("reason is required for a non-delivery completion")
	}
	if _, err := time.Parse(time.RFC3339, strings.TrimSpace(decidedAt)); err != nil {
		return fmt.Errorf("decidedAt %q is not RFC3339: %v", decidedAt, err)
	}
	return nil
}

// PendingLeasesPath is the recoverable launch-queue record inside a Sassaby
// root, beside _index/@agents and _index/@runs.
func PendingLeasesPath(registryRoot string) string {
	return filepath.Join(registryRoot, "_index", "@pendingLeases")
}

// AuthorRequest is the input for an authoring ticket: the operator prompt,
// optional issue title and description, and the Hartebeest plan inputs. The
// ticket records this request so a restart can launch the route author without
// the caller being present.
type AuthorRequest struct {
	Issue           string `json:"issue"`
	Title           string `json:"title,omitempty"`
	Description     string `json:"description,omitempty"`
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
	Title             string         `json:"title,omitempty"`
	Description       string         `json:"description,omitempty"`
	Author            *AuthorRequest `json:"author,omitempty"`
	ProviderID        string         `json:"providerId,omitempty"`
	Report            string         `json:"report,omitempty"`
	MaxDuration       string         `json:"maxDuration,omitempty"`
	Priority          int            `json:"priority,omitempty"`
	RequiredResources []string       `json:"requiredResources"`
	// Status is the ticket's admission status. State and StateKind name the
	// machine state and its declared kind; they never imply terminality.
	Status        string            `json:"status"`
	State         string            `json:"state,omitempty"`
	StateKind     string            `json:"stateKind,omitempty"`
	Suspension    *LaunchSuspension `json:"suspension,omitempty"`
	Terminal      *LaunchTerminal   `json:"terminal,omitempty"`
	DecisionFile  string            `json:"decisionFile,omitempty"`
	Action        string            `json:"action,omitempty"`
	RequestedAt   string            `json:"requestedAt"`
	UpdatedAt     string            `json:"updatedAt,omitempty"`
	StartedAt     string            `json:"startedAt,omitempty"`
	Attempts      int               `json:"attempts"`
	LastAttemptAt string            `json:"lastAttemptAt,omitempty"` // Current attempt boundary, set at claim and refreshed at every requeue.
	NextAttemptAt string            `json:"nextAttemptAt,omitempty"`
	LastError     string            `json:"lastError,omitempty"`
	Blockers      []string          `json:"blockers"`
	// DeferredReason names why admission capacity or host memory pressure kept
	// a queued ticket from being claimed on the latest pass. It is visible in
	// list_queue and cleared when capacity or memory allows the next claim.
	DeferredReason string `json:"deferredReason,omitempty"`
	Position       int    `json:"position,omitempty"`
	PID            int    `json:"pid,omitempty"`
	LogPath        string `json:"logPath,omitempty"`
	// Reopened records that admission was an explicit new attempt or re-open.
	// Such a ticket may start even while the issue leaf still records a
	// terminal status.
	Reopened bool `json:"reopened,omitempty"`
	// AutoResumeAttempts counts automatic resumes the daemon watchdog has
	// issued for transient infrastructure stops at AutoResumeAnchor. It is
	// separate from launch Attempts, which counts process starts.
	AutoResumeAttempts int `json:"autoResumeAttempts,omitempty"`
	// AutoResumeAnchor identifies the stopped state/step the attempts belong
	// to, so a fresh stop at a later step gets its own bounded budget.
	AutoResumeAnchor string `json:"autoResumeAnchor,omitempty"`
	// RuntimeVersions is the resolved Hartebeest/Blesbok/Klipspringer version
	// set the current or last attempt used. It is cleared on migration and
	// replaced when the relaunched Hartebeest reports its versions.
	RuntimeVersions *RuntimeVersions `json:"runtimeVersions,omitempty"`
	// RuntimeMigration records the authorised migration that requeued this
	// ticket in place on the current runtime, with the version set it left.
	RuntimeMigration *RuntimeMigration `json:"runtimeMigration,omitempty"`
	// DependencyProducer is the authoring template persisted with a
	// dependency wait so reconciliation can auto-enqueue a missing producer
	// after restart. It is cleared when the ticket leaves the dependency wait.
	DependencyProducer *AuthorRequest `json:"dependencyProducer,omitempty"`
}

// LaunchRequest asks to put one run or route in the queue.
type LaunchRequest struct {
	Kind              string         `json:"kind,omitempty"`
	Path              string         `json:"path,omitempty"`
	Run               string         `json:"run,omitempty"`
	Route             string         `json:"route,omitempty"`
	Author            *AuthorRequest `json:"author,omitempty"`
	Issue             string         `json:"issue,omitempty"`
	Title             string         `json:"title,omitempty"`
	Description       string         `json:"description,omitempty"`
	ProviderID        string         `json:"providerId,omitempty"`
	Report            string         `json:"report,omitempty"`
	MaxDuration       string         `json:"maxDuration,omitempty"`
	Priority          int            `json:"priority,omitempty"`
	RequiredResources []string       `json:"requiredResources,omitempty"`
	LogPath           string         `json:"logPath,omitempty"`
	Operation         string         `json:"operation,omitempty"`
	// DependsOn and WakeWhen admit the entry as a dependency suspension instead
	// of queued. WakeWhen defaults to terminal.
	DependsOn string `json:"dependsOn,omitempty"`
	WakeWhen  string `json:"wakeWhen,omitempty"`
	// DependencyProducer is the authoring template Eland uses to auto-enqueue a
	// producer ticket for a canonical-issue dependency that has no active or
	// runnable producer ticket. Its Issue is replaced with the dependency issue.
	DependencyProducer *AuthorRequest `json:"dependencyProducer,omitempty"`
	// DecisionFile is the authorised decision record that resumes a suspended
	// run. It is passed to `hartebeest resume --decision-file`.
	DecisionFile string `json:"decisionFile,omitempty"`
	// NewAttempt is the caller's explicit decision to start a new attempt for an
	// issue that already has an unfinished ticket, or whose leaf records a
	// terminal status. The existing unfinished ticket is superseded in the same
	// transition.
	NewAttempt bool `json:"newAttempt,omitempty"`
	// Reopen is the explicit re-open that admits an issue whose leaf records a
	// terminal status. It is synonymous with NewAttempt.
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
	// issues writes the per-issue title/description metadata collection. It is
	// nil until a writer is configured.
	issues IssueWriter
	// issueProjected is the newest metadata this process wrote per issue, so a
	// repeated reconciliation appends no row.
	issueProjected map[string]IssueRecord
	// interventions is the issue-leaf action log. It is nil on a plain directory
	// and for callers that have not attached a writer.
	interventions Registry
	// notifications writes transient issue-transition packets for the optional
	// external notification relay. It is nil until configured.
	notifications *notify.Writer
}

// OpenLaunchQueue reads and replays _index/@pendingLeases. A malformed or
// version-1 row is refused: a partial queue is worse than a refused enqueue.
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
		issueProjected: map[string]IssueRecord{},
	}
	// A Sassaby mount provides the atomic [_count] append selector. A plain
	// directory does not; it appends directly to the collection file, which keeps
	// tests and a non-FUSE reader working without pretending the selector exists.
	mount, err := SassabyMountFor(filepath.Dir(queue.path))
	if err != nil {
		return nil, fmt.Errorf("launch queue mount: %w", err)
	}
	queue.plain = mount == ""
	if !queue.plain {
		queue.interventions = SassabyRegistry{}
	}
	body, err := os.ReadFile(queue.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return queue, nil
		}
		return nil, fmt.Errorf("read launch queue %s: %w", queue.path, err)
	}
	canonicalIssues := map[string]string{}
	lines := strings.Split(string(body), "\n")
	for index, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" || strings.Contains(line, `"_metadata"`) {
			continue
		}
		var entry LaunchEntry
		decoder := json.NewDecoder(strings.NewReader(line))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&entry); err != nil {
			return nil, fmt.Errorf("launch queue %s line %d: %w", queue.path, index+1, err)
		}
		if entry.Version != launchRecordVersion || entry.Ticket == 0 {
			return nil, fmt.Errorf("launch queue %s line %d is version %d, not %d", queue.path, index+1, entry.Version, launchRecordVersion)
		}
		if err := validateLaunchEntry(entry); err != nil {
			return nil, fmt.Errorf("launch queue %s line %d: %w", queue.path, index+1, err)
		}
		if canonical, ok := canonicalIssues[entry.Issue]; ok {
			entry.Issue = canonical
		} else {
			rawIssue := entry.Issue
			canonical := canonicalIssueForLeaf(queue.registryRoot, queue.storageRoot, rawIssue)
			canonicalIssues[rawIssue] = canonical
			entry.Issue = canonical
		}
		entry.RequiredResources = normalizeResources(entry.RequiredResources)
		queue.entries[entry.Ticket] = entry
		if entry.Ticket >= queue.nextTicket {
			queue.nextTicket = entry.Ticket + 1
		}
	}
	return queue, nil
}

// validateLaunchEntry enforces the row contract on write and on recovery. Status
// alone decides whether a row is unfinished or terminal; state and stateKind
// describe the machine state and never imply terminality.
func validateLaunchEntry(entry LaunchEntry) error {
	switch entry.Status {
	case LaunchStatusQueued, LaunchStatusRunning:
		if entry.Suspension != nil || entry.Terminal != nil {
			return fmt.Errorf("ticket %d is %s and carries a suspension or terminal", entry.Ticket, entry.Status)
		}
	case LaunchStatusSuspended:
		if entry.Suspension == nil || entry.Terminal != nil {
			return fmt.Errorf("ticket %d is suspended and needs a suspension and no terminal", entry.Ticket)
		}
		if err := ValidateSuspension(*entry.Suspension); err != nil {
			return fmt.Errorf("ticket %d suspension: %w", entry.Ticket, err)
		}
	case LaunchStatusTerminal:
		if entry.Terminal == nil || entry.Suspension != nil {
			return fmt.Errorf("ticket %d is terminal and needs a terminal and no suspension", entry.Ticket)
		}
		if err := ValidateTerminal(*entry.Terminal); err != nil {
			return fmt.Errorf("ticket %d terminal: %w", entry.Ticket, err)
		}
		if strings.TrimSpace(entry.State) == "" {
			return fmt.Errorf("ticket %d is terminal and names no state", entry.Ticket)
		}
	default:
		return fmt.Errorf("ticket %d status %q is not queued, running, suspended or terminal", entry.Ticket, entry.Status)
	}
	if (strings.TrimSpace(entry.State) == "") != (strings.TrimSpace(entry.StateKind) == "") {
		return fmt.Errorf("ticket %d declares state and stateKind together", entry.Ticket)
	}
	if entry.StateKind != "" && !validStateKind(entry.StateKind) {
		return fmt.Errorf("ticket %d stateKind %q is not work, holding or terminal", entry.Ticket, entry.StateKind)
	}
	if entry.AutoResumeAttempts < 0 {
		return fmt.Errorf("ticket %d auto-resume attempts must not be negative", entry.Ticket)
	}
	if entry.RuntimeMigration != nil {
		if err := validateTerminalAuthority(entry.RuntimeMigration.AuthorizedBy, entry.RuntimeMigration.Reason, entry.RuntimeMigration.At); err != nil {
			return fmt.Errorf("ticket %d runtime migration: %w", entry.Ticket, err)
		}
	}
	return nil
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

// SetIssue enables the per-issue metadata collection. Like the attempt
// projection, it is written through the mount's append selector and refused on
// a plain directory.
func (q *LaunchQueue) SetIssue(writer IssueWriter) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.plain {
		q.logger.Printf("eland: issue metadata projection disabled: %s is not a Sassaby mount", q.registryRoot)
		return
	}
	q.issues = writer
}

// projectLocked writes the current-attempt projection and issue metadata for
// every issue whose records changed. It is called with the queue lock held,
// after a transition, so the rows it writes describe the queue it has already
// accepted.
func (q *LaunchQueue) projectLocked() {
	if q.registryRoot == "" || (q.attempts == nil && q.issues == nil) {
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
	if q.attempts != nil {
		for issue, entry := range current {
			row := AttemptRecord{
				Version: attemptRecordVersion, Issue: issue, Ticket: entry.Ticket,
				Kind: entry.Kind, Status: entry.Status, State: entry.State, StateKind: entry.StateKind,
				RequestedAt: entry.RequestedAt, TS: entry.UpdatedAt,
			}
			if entry.Suspension != nil {
				suspension := *entry.Suspension
				row.Suspension = &suspension
			}
			if entry.Terminal != nil {
				terminal := *entry.Terminal
				row.Terminal = &terminal
			}
			if last, ok := q.projected[issue]; ok && sameAttemptProjection(last, row) {
				continue
			}
			leaf := q.projectionLeaf(issue)
			if leaf == "" {
				continue
			}
			// The launcher creates the leaf when a route starts. A ticket admitted
			// before then, such as an authoring ticket suspended on a dependency,
			// has nowhere to project; skip it silently and write once the leaf exists.
			if _, err := os.Stat(leaf); os.IsNotExist(err) {
				continue
			}
			if err := q.attempts.AppendAttempt(leaf, row); err != nil {
				q.logger.Printf("eland: append current attempt for %s: %v", issue, err)
				continue
			}
			q.projected[issue] = row
		}
	}
	if q.issues != nil {
		for issue, entry := range current {
			title, description := entry.Title, entry.Description
			if title == "" && description == "" && entry.Author != nil {
				title, description = entry.Author.Title, entry.Author.Description
			}
			if title == "" && description == "" {
				continue
			}
			row := IssueRecord{
				Version: issueRecordVersion, Issue: issue,
				Title: title, Description: description,
				TS: q.now().UTC().Format(time.RFC3339Nano),
			}
			if last, ok := q.issueProjected[issue]; ok && sameIssueRecord(last, row) {
				continue
			}
			leaf := q.projectionLeaf(issue)
			if leaf == "" {
				continue
			}
			if _, err := os.Stat(leaf); os.IsNotExist(err) {
				continue
			}
			if err := q.issues.AppendIssue(leaf, row); err != nil {
				q.logger.Printf("eland: append issue metadata for %s: %v", issue, err)
				continue
			}
			q.issueProjected[issue] = row
		}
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
// SetInterventions attaches the issue-leaf @interventions writer. Tests can
// substitute a recorder; production keeps the Sassaby append writer opened with
// the mounted queue.
func (q *LaunchQueue) SetInterventions(writer Registry) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.interventions = writer
}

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
		if terminalLaunchStatus(entry.Status) && !q.transferred[entry.Ticket] {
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

// Enqueue stores one request idempotently. An unfinished entry with the same
// key is returned rather than given a second ticket. A request that names a
// decision file resumes a suspended ticket in place.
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
	issue = canonicalIssueForLeaf(q.registryRoot, q.storageRoot, issue)
	title, description := request.Title, request.Description
	if kind == LaunchKindAuthor {
		if issue == "" {
			return LaunchEntry{}, false, fmt.Errorf("an authoring ticket requires an issue")
		}
		author := *request.Author
		author.Issue = issue
		author.Cwd = path
		if author.Title == "" {
			author.Title = title
		}
		if author.Description == "" {
			author.Description = description
		}
		title, description = author.Title, author.Description
		request.Author = &author
	}
	decisionFile, err := cleanDecisionFile(request.DecisionFile, kind)
	if err != nil {
		return LaunchEntry{}, false, err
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
	var dependencyProducer *AuthorRequest
	if dependsOn != "" && request.DependencyProducer != nil {
		dependencyProducer = cloneAuthorRequest(request.DependencyProducer)
	}
	if dependsOn != "" {
		if err := q.ensureDependencyProducer(dependsOn, request); err != nil {
			return LaunchEntry{}, false, err
		}
	}

	q.mu.Lock()
	defer q.mu.Unlock()
	defer q.projectLocked()
	if issue != "" && !explicit {
		leafState := ""
		if hasSnapshot && snapshot.DecodeError == "" && terminalLaunchStatus(snapshot.Status) {
			leafState = snapshot.State
		}
		recorded, hasTicket := q.terminalTicketLocked(issue)
		if leafState == "" && !authoritativeLeaf {
			// The issue leaf has not been published; an existing ticket's run
			// directory can still record the terminal status that started this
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
			// evidence that the issue already finished. An unfinished ticket
			// means the issue was already re-opened, so it is returned below.
			if _, active := q.oldestUnfinishedForIssueLocked(issue); !active {
				leafState = recorded.State
				if recorded.Terminal != nil {
					snapshot = workflowSnapshot{State: recorded.State, Status: LaunchStatusTerminal, Terminal: recorded.Terminal}
				}
			}
		}
		if leafState != "" {
			outcome := ""
			if snapshot.Terminal != nil {
				outcome = snapshot.Terminal.Outcome
			}
			if hasTicket {
				return LaunchEntry{}, false, terminalLaunchRefusal(issue, leafState, outcome, fmt.Sprintf("ticket %d", recorded.Ticket))
			}
			if ticket, ok := q.runTicketLocked(issue, snapshot.Run); ok {
				return LaunchEntry{}, false, terminalLaunchRefusal(issue, leafState, outcome, fmt.Sprintf("ticket %d", ticket))
			}
			if ticket, ok := q.newestTicketLocked(issue); ok {
				return LaunchEntry{}, false, terminalLaunchRefusal(issue, leafState, outcome, fmt.Sprintf("ticket %d", ticket))
			}
			return LaunchEntry{}, false, terminalLaunchRefusal(issue, leafState, outcome, "the issue leaf and no queue ticket")
		}
	}
	for _, existing := range q.entries {
		if existing.IdempotencyKey != key || terminalLaunchStatus(existing.Status) {
			continue
		}
		if decisionFile != "" && !explicit && existing.Status == LaunchStatusSuspended {
			return q.resumeSuspendedLocked(existing, decisionFile)
		}
		return existing, false, nil
	}
	if decisionFile != "" && !explicit {
		if existing, ok := q.newestSuspendedForTargetLocked(kind, path, issue); ok {
			return q.resumeSuspendedLocked(existing, decisionFile)
		}
	}
	if issue != "" && !explicit {
		if existing, ok := q.oldestUnfinishedForIssueLocked(issue); ok {
			return existing, false, nil
		}
	}
	if decisionFile != "" && kind == LaunchKindRoute {
		return LaunchEntry{}, false, fmt.Errorf("a decision file applies to a suspended route, not a new route")
	}
	if decisionFile != "" && kind == LaunchKindAuthor {
		return LaunchEntry{}, false, fmt.Errorf("a decision file applies to a suspended run or route, not an authoring ticket")
	}
	now := q.now().UTC().Format(time.RFC3339Nano)
	ticket := q.nextTicket
	if kind == LaunchKindAuthor && logPath == "" {
		logPath, err = q.authorLogPathLocked(issue, ticket)
		if err != nil {
			return LaunchEntry{}, false, err
		}
	}
	if issue != "" && explicit {
		// A legitimate new attempt supersedes the issue's unfinished tickets in
		// the same transition. Settlement is a policy decision, and the row says
		// so.
		q.settleIssueLocked(issue, 0, fmt.Sprintf("superseded by ticket %d", ticket), now, q.now())
	}
	entry := LaunchEntry{
		Version: launchRecordVersion, Ticket: ticket, IdempotencyKey: key,
		Kind: kind, Path: path, RunDir: launchRunDir(kind, path), Issue: issue,
		Title: title, Description: description,
		Author: request.Author, ProviderID: request.ProviderID,
		Report: request.Report, MaxDuration: request.MaxDuration,
		Priority: request.Priority, RequiredResources: resources,
		Status: LaunchStatusQueued, Action: "enqueue", RequestedAt: now, UpdatedAt: now,
		DecisionFile: decisionFile, Blockers: []string{}, LogPath: logPath, Reopened: explicit,
		DependencyProducer: dependencyProducer,
	}
	if dependsOn != "" {
		entry.Status = LaunchStatusSuspended
		entry.Action = "parked"
		entry.Suspension = &LaunchSuspension{
			Reason: SuspensionDependency, Since: now,
			Dependency: &DependencySuspension{DependsOn: dependsOn, WakeWhen: wakeWhen},
		}
	}
	if err := q.appendLocked(&entry); err != nil {
		return LaunchEntry{}, false, err
	}
	q.entries[entry.Ticket] = entry
	q.nextTicket++
	return entry, true, nil
}

// ensureDependencyProducer auto-enqueues a missing producer before the waiting
// ticket takes the admission lock. The producer goes through the same validated
// Enqueue path, so the later waiting admission sees a consistent queue state.
func (q *LaunchQueue) ensureDependencyProducer(dependsOn string, request LaunchRequest) error {
	q.mu.Lock()
	producer, err := q.dependencyProducerRequestLocked(dependsOn, request)
	q.mu.Unlock()
	if err != nil {
		return err
	}
	if producer == nil {
		return nil
	}
	if _, _, err := q.Enqueue(*producer); err != nil {
		return fmt.Errorf("auto-enqueue dependency producer %s: %w", dependsOn, err)
	}
	return nil
}

// dependencyProducerRequestLocked returns an authoring or route/run request
// that auto-enqueues a producer for a dependency which has no active or
// runnable queue ticket. A canonical-issue dependency needs a supplied
// authoring template because Eland never invents consumer-specific route
// configuration; a path dependency carries its own launch target. A nil result
// means the dependency already has a queue record or a recorded workflow
// snapshot, so the caller may park normally.
func (q *LaunchQueue) dependencyProducerRequestLocked(dependsOn string, request LaunchRequest) (*LaunchRequest, error) {
	dependsOn = strings.TrimSpace(dependsOn)
	if dependsOn == "" {
		return nil, nil
	}
	if _, _, ok := splitIssueRef(dependsOn); ok {
		canonical := canonicalIssueForLeaf(q.registryRoot, q.storageRoot, dependsOn)
		for _, entry := range q.entries {
			if entry.Issue != "" && records.SameIssue(entry.Issue, canonical) {
				return nil, nil
			}
		}
		if stateDir := derivedStateDir(q.storageRoot, canonical); stateDir != "" {
			if snapshot, ok := readWorkflowSnapshotFile(stateDir); ok && snapshot.DecodeError == "" {
				return nil, nil
			}
		}
		if request.DependencyProducer == nil {
			return nil, fmt.Errorf("dependency %s has no active or runnable producer ticket and no dependency producer authoring template to auto-enqueue one", canonical)
		}
		template := *request.DependencyProducer
		template.Issue = canonical
		return &LaunchRequest{
			Kind: LaunchKindAuthor, Path: template.Cwd, Issue: canonical,
			Author: &template, Title: template.Title, Description: template.Description,
			ProviderID: template.ProviderID, Report: template.Report,
			MaxDuration: template.MaxDuration, Priority: request.Priority,
			Operation: "dependency-producer:" + canonical,
		}, nil
	}
	if filepath.IsAbs(dependsOn) {
		for _, entry := range q.entries {
			if entry.Path == dependsOn || entry.RunDir == dependsOn {
				return nil, nil
			}
		}
		info, err := os.Stat(dependsOn)
		if err != nil {
			return nil, fmt.Errorf("dependency %s has no active or runnable producer ticket: %v", dependsOn, err)
		}
		kind := LaunchKindRun
		if info.Mode().IsRegular() {
			kind = LaunchKindRoute
		}
		return &LaunchRequest{
			Kind: kind, Path: dependsOn, Priority: request.Priority,
			Operation: "dependency-producer:" + dependsOn,
		}, nil
	}
	// ticket:<n> and other references have no authoring context to enqueue;
	// the scheduler evaluates their recorded terminal state and wakes or asks
	// for a decision.
	return nil, nil
}

func cloneAuthorRequest(request *AuthorRequest) *AuthorRequest {
	if request == nil {
		return nil
	}
	copy := *request
	return &copy
}

// validateDependencyProducerTemplate applies the same authoring input checks
// admission uses, without creating a ticket.
func validateDependencyProducerTemplate(template *AuthorRequest) error {
	if template == nil {
		return nil
	}
	_, _, err := launchTarget(LaunchRequest{
		Kind: LaunchKindAuthor, Path: template.Cwd, Issue: template.Issue, Author: template,
	})
	return err
}

func terminalLaunchRefusal(issue, state, outcome, recordedBy string) error {
	terminal := state
	if outcome != "" {
		terminal = fmt.Sprintf("%s (%s)", state, outcome)
	}
	return fmt.Errorf("issue %s is not launchable: terminal state %s recorded by %s; enqueue requires an explicit re-open", issue, terminal, recordedBy)
}

// resumeSuspendedLocked requeues a suspended ticket with the authorised decision
// that resumes it. The decision reference stays on the ticket so the scheduler
// passes it to `hartebeest resume --decision-file`.
func (q *LaunchQueue) resumeSuspendedLocked(entry LaunchEntry, decisionFile string) (LaunchEntry, bool, error) {
	now := q.now().UTC().Format(time.RFC3339Nano)
	entry.Status = LaunchStatusQueued
	entry.Suspension = nil
	entry.DecisionFile = decisionFile
	entry.Action = "resume"
	entry.PID = 0
	entry.Blockers = []string{}
	entry.LastError = ""
	entry.NextAttemptAt = ""
	entry.LastAttemptAt = now
	entry.AutoResumeAttempts = 0
	entry.AutoResumeAnchor = ""
	entry.UpdatedAt = now
	if err := q.appendLocked(&entry); err != nil {
		return LaunchEntry{}, false, err
	}
	q.entries[entry.Ticket] = entry
	return entry, false, nil
}

// cleanDecisionFile validates the authorised decision record a resume carries.
func cleanDecisionFile(value, kind string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", nil
	}
	if !filepath.IsAbs(value) || filepath.Clean(value) != value {
		return "", fmt.Errorf("decision file %q must be a clean absolute path", value)
	}
	info, err := os.Stat(value)
	if err != nil || !info.Mode().IsRegular() {
		return "", fmt.Errorf("decision file %q is not a regular file", value)
	}
	return value, nil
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
	if terminalLaunchStatus(author.Status) {
		return LaunchEntry{}, fmt.Errorf("authoring ticket %d is already terminal", ticket)
	}
	if issue, _ := readHartebeestLeaf(filepath.Dir(routePath)); issue != "" && !records.SameIssue(issue, author.Issue) {
		return LaunchEntry{}, fmt.Errorf("accepted route names issue %s, but ticket %d is for %s", issue, ticket, author.Issue)
	}
	resources, err := deriveLaunchResources(LaunchKindRoute, routePath, author.Issue, q.storageRoot)
	if err != nil {
		return LaunchEntry{}, err
	}
	now := at.UTC().Format(time.RFC3339Nano)
	terminal := LaunchTerminal{Outcome: OutcomeDelivered, Delivered: true, DecidedAt: now}
	author.Status = LaunchStatusTerminal
	author.State = closedState
	author.StateKind = StateKindTerminal
	author.Terminal = &terminal
	author.Suspension = nil
	author.Action = "author-accepted"
	author.PID = 0
	author.Blockers = []string{}
	author.LastError = ""
	author.UpdatedAt = now
	if err := q.appendLocked(&author); err != nil {
		return LaunchEntry{}, err
	}
	q.entries[ticket] = author
	// The accepted authoring attempt is the issue's finished attempt; a sibling
	// ticket is superseded in the same transition.
	q.settleIssueLocked(author.Issue, ticket, fmt.Sprintf("ticket %d accepted the issue's route", ticket), now, at)

	runTicket := q.nextTicket
	q.nextTicket++
	title, description := author.Title, author.Description
	if author.Author != nil {
		if title == "" {
			title = author.Author.Title
		}
		if description == "" {
			description = author.Author.Description
		}
	}
	entry := LaunchEntry{
		Version: launchRecordVersion, Ticket: runTicket,
		IdempotencyKey: LaunchKindRoute + ":" + routePath,
		Kind:           LaunchKindRoute, Path: routePath, RunDir: filepath.Dir(routePath),
		Issue: author.Issue, Title: title, Description: description,
		Priority:   author.Priority,
		ProviderID: author.ProviderID, Report: author.Report, MaxDuration: author.MaxDuration,
		RequiredResources: normalizeResources(resources),
		Status:            LaunchStatusQueued, Action: "enqueue", RequestedAt: now, UpdatedAt: now,
		Blockers: []string{},
	}
	if err := q.appendLocked(&entry); err != nil {
		return LaunchEntry{}, err
	}
	q.entries[runTicket] = entry
	return entry, nil
}

// Cancel makes an entry terminal with an authorised non-delivery outcome. A live
// Hartebeest process must be stopped first; cancellation is not a process kill.
// The actor and reason are the authorised decision: an agent may propose a
// cancellation through a decision suspension, but only human:/policy: may write
// the terminal.
func (q *LaunchQueue) Cancel(ticket uint64, actor, reason string) (LaunchEntry, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	defer q.projectLocked()
	entry, ok := q.entries[ticket]
	if !ok {
		return LaunchEntry{}, fmt.Errorf("no queue entry for ticket %d", ticket)
	}
	if terminalLaunchStatus(entry.Status) {
		outcome := ""
		if entry.Terminal != nil {
			outcome = entry.Terminal.Outcome
		}
		return entry, fmt.Errorf("ticket %d is already terminal (%s)", ticket, outcome)
	}
	if entry.PID > 0 {
		return entry, fmt.Errorf("ticket %d is owned by a live Hartebeest process (pid %d); stop it first", ticket, entry.PID)
	}
	now := q.now().UTC().Format(time.RFC3339Nano)
	terminal := LaunchTerminal{
		Outcome: OutcomeCancelled, Delivered: false,
		AuthorizedBy: strings.TrimSpace(actor), Reason: strings.TrimSpace(reason), DecidedAt: now,
	}
	if err := ValidateTerminal(terminal); err != nil {
		return entry, err
	}
	entry.Status = LaunchStatusTerminal
	entry.Terminal = &terminal
	entry.Suspension = nil
	if strings.TrimSpace(entry.State) == "" {
		entry.State, entry.StateKind = closedState, StateKindTerminal
	}
	entry.Action = "cancel"
	entry.PID = 0
	entry.Blockers = []string{}
	entry.LastError = ""
	entry.UpdatedAt = now
	if err := q.appendLocked(&entry); err != nil {
		return entry, err
	}
	q.entries[ticket] = entry
	q.settleIssueLocked(entry.Issue, ticket,
		fmt.Sprintf("ticket %d cancelled the issue's attempt", ticket), terminal.DecidedAt, q.now())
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

// Entries returns every ticket: unfinished entries first, sorted by priority
// then ticket with positions filled in, followed by the terminal rows. A
// terminal ticket is reported with its terminal, not omitted.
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
		leftActive := !terminalLaunchStatus(entries[left].Status)
		rightActive := !terminalLaunchStatus(entries[right].Status)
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
		if !terminalLaunchStatus(entries[index].Status) {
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

// RefreshBlockers recomputes the blocker set of every queued entry and appends a
// row only when it changes. A suspension carries its own attributes and is not
// a resource block.
func (q *LaunchQueue) RefreshBlockers(held map[string]bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for ticket, entry := range q.entries {
		if entry.Status != LaunchStatusQueued {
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

// SetAdmissionDeferrals records the scheduler's capacity or memory deferral
// reason on every queued entry. It is separate from Blockers so resource
// blockers keep their existing meaning; a queued entry with a deferral is
// skipped by ClaimNext until the scheduler clears it. A row is appended only
// when the reason changes.
func (q *LaunchQueue) SetAdmissionDeferrals(reasons map[uint64]string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	defer q.projectLocked()
	for ticket, entry := range q.entries {
		if entry.Status != LaunchStatusQueued {
			continue
		}
		wanted := strings.TrimSpace(reasons[ticket])
		if entry.DeferredReason == wanted {
			continue
		}
		previous := entry.DeferredReason
		entry.DeferredReason = wanted
		if err := q.appendLocked(&entry); err != nil {
			q.logger.Printf("eland: launch queue append: %v", err)
			continue
		}
		q.entries[ticket] = entry
		if wanted != "" && wanted != previous {
			q.logger.Printf("eland: ticket %d admission deferred: %s", ticket, wanted)
		}
	}
}

// ClaimNext starts the oldest eligible queued entry. A suspended ticket is
// never claimed: it resumes only when a decision requeues it. It marks the entry
// running and returns it; the caller launches Hartebeest outside the queue lock.
func (q *LaunchQueue) ClaimNext(at time.Time, held map[string]bool) (LaunchEntry, bool, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	defer q.projectLocked()
	for _, entry := range q.entriesLocked() {
		if entry.Status != LaunchStatusQueued {
			continue
		}
		if entry.PID > 0 || len(entry.Blockers) > 0 || entry.DeferredReason != "" {
			continue
		}
		// An issue whose leaf records a terminal status is not launched again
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
		entry.Status = LaunchStatusRunning
		entry.Suspension = nil
		entry.Action = "starting"
		entry.Blockers = []string{}
		entry.DeferredReason = ""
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
	entry.Status = LaunchStatusRunning
	entry.Suspension = nil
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
	entry.RuntimeVersions = cloneRuntimeVersions(result.RuntimeVersions)
	entry.UpdatedAt = q.now().UTC().Format(time.RFC3339Nano)
	if err := q.appendLocked(&entry); err != nil {
		q.logger.Printf("eland: launch queue append: %v", err)
	} else {
		q.entries[ticket] = entry
	}
}

// MarkStartFailed records a refused launch and schedules a bounded retry. When
// the attempt budget is spent the ticket is suspended with reason=failure; it is
// never marked done.
func (q *LaunchQueue) MarkStartFailed(ticket uint64, reason string, at time.Time, backoff time.Duration, maxAttempts int) {
	q.mu.Lock()
	defer q.mu.Unlock()
	defer q.projectLocked()
	entry, ok := q.entries[ticket]
	if !ok || terminalLaunchStatus(entry.Status) {
		return
	}
	entry.PID = 0
	entry.LastError = reason
	if maxAttempts > 0 && entry.Attempts >= maxAttempts {
		q.markSuspendedLocked(&entry, 0, "", "", LaunchSuspension{
			Reason: SuspensionFailure, Finding: reason,
		}, "failed")
		return
	}
	entry.Status = LaunchStatusQueued
	entry.Suspension = nil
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
	entry.LastAttemptAt = at.UTC().Format(time.RFC3339Nano)
	entry.UpdatedAt = q.now().UTC().Format(time.RFC3339Nano)
	if err := q.appendLocked(&entry); err != nil {
		q.logger.Printf("eland: launch queue append: %v", err)
	} else {
		q.entries[ticket] = entry
	}
}

// ResumeLeaseWaits requeues every lease-suspended ticket whose pending keys are
// no longer held. A live Hartebeest process is left alone: it retries the lease
// itself. A lease wait is a suspension, not a decision, so the queue may resume
// it without an operator.
func (q *LaunchQueue) ResumeLeaseWaits(held map[string]bool) []uint64 {
	q.mu.Lock()
	defer q.mu.Unlock()
	defer q.projectLocked()
	moved := make([]uint64, 0)
	now := q.now().UTC().Format(time.RFC3339Nano)
	for ticket, entry := range q.entries {
		if entry.Status != LaunchStatusSuspended || entry.PID > 0 ||
			entry.Suspension == nil || entry.Suspension.Reason != SuspensionLease {
			continue
		}
		var pending []string
		if entry.Suspension.Lease != nil {
			pending = entry.Suspension.Lease.Pending
		}
		blocked := false
		for _, resource := range pending {
			if held[resource] {
				blocked = true
				break
			}
		}
		if blocked {
			continue
		}
		entry.Status = LaunchStatusQueued
		entry.Suspension = nil
		entry.Action = "lease-acquired"
		entry.Blockers = []string{}
		entry.LastAttemptAt = now
		entry.UpdatedAt = now
		if err := q.appendLocked(&entry); err != nil {
			q.logger.Printf("eland: launch queue append: %v", err)
			continue
		}
		q.entries[ticket] = entry
		moved = append(moved, ticket)
	}
	return moved
}

// MarkRunning returns a live process with no suspension to running in its
// current machine state.
func (q *LaunchQueue) MarkRunning(ticket uint64, pid int, state, stateKind string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	defer q.projectLocked()
	q.markRunningLocked(ticket, pid, state, stateKind)
}

func (q *LaunchQueue) markRunningLocked(ticket uint64, pid int, state, stateKind string) {
	entry, ok := q.entries[ticket]
	if !ok || terminalLaunchStatus(entry.Status) {
		return
	}
	nextState, nextKind := state, stateKind
	if strings.TrimSpace(nextState) == "" {
		nextState, nextKind = entry.State, entry.StateKind
	}
	if entry.Status == LaunchStatusRunning && entry.PID == pid &&
		entry.State == nextState && entry.StateKind == nextKind {
		return
	}
	entry.Status = LaunchStatusRunning
	entry.Suspension = nil
	entry.Action = "running"
	entry.PID = pid
	entry.State, entry.StateKind = nextState, nextKind
	entry.Blockers = []string{}
	entry.LastError = ""
	entry.UpdatedAt = q.now().UTC().Format(time.RFC3339Nano)
	if err := q.appendLocked(&entry); err != nil {
		q.logger.Printf("eland: launch queue append: %v", err)
	} else {
		q.entries[ticket] = entry
	}
}

// MarkSuspended records why execution is halted in the current state. The
// ticket remains active and resumable; it is never a terminal.
func (q *LaunchQueue) MarkSuspended(ticket uint64, pid int, state, stateKind string, suspension LaunchSuspension) {
	q.mu.Lock()
	defer q.mu.Unlock()
	defer q.projectLocked()
	entry, ok := q.entries[ticket]
	if !ok {
		return
	}
	q.markSuspendedLocked(&entry, pid, state, stateKind, suspension, "suspended")
}

// ActiveEntryForIssue returns the newest non-terminal queue ticket serving one
// issue, preferring the running ticket over queued/suspended history.
func (q *LaunchQueue) ActiveEntryForIssue(issue string) (LaunchEntry, bool) {
	issue = strings.TrimSpace(issue)
	if issue == "" {
		return LaunchEntry{}, false
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	var best LaunchEntry
	found := false
	for _, entry := range q.entries {
		if terminalLaunchStatus(entry.Status) || strings.TrimSpace(entry.Issue) == "" {
			continue
		}
		if !records.SameIssue(entry.Issue, issue) {
			continue
		}
		better := !found || entry.Ticket > best.Ticket
		if found && entry.Status == LaunchStatusRunning && best.Status != LaunchStatusRunning {
			better = true
		}
		if better {
			best, found = entry, true
		}
	}
	return best, found
}

// LaunchDeadline reports the ticket's hard maxDuration deadline from the start
// of its current attempt. No maxDuration or unparseable start means no deadline.
func LaunchDeadline(entry LaunchEntry) (time.Time, bool) {
	if strings.TrimSpace(entry.MaxDuration) == "" {
		return time.Time{}, false
	}
	limit, err := time.ParseDuration(strings.TrimSpace(entry.MaxDuration))
	if err != nil || limit <= 0 {
		return time.Time{}, false
	}
	base := entry.StartedAt
	if strings.TrimSpace(base) == "" {
		base = entry.LastAttemptAt
	}
	started, ok := parseInstant(base)
	if !ok {
		return time.Time{}, false
	}
	return started.Add(limit), true
}

// SuspendWatchdog parks the active ticket for an issue with the structured
// watchdog reason (idle-timeout or max-duration). It keeps the ticket's PID so
// the scheduler does not mistake the still-exiting Hartebeest process for a
// brand-new running attempt; the watchdog-stop action makes the scheduler
// preserve this suspension until Hartebeest's workflow record catches up.
func (q *LaunchQueue) SuspendWatchdog(issue, step, reason, detail string, at time.Time) (uint64, bool) {
	if !validSuspensionReason(reason) {
		return 0, false
	}
	if at.IsZero() {
		at = q.now()
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	defer q.projectLocked()
	entry, ok := q.activeEntryForIssueLocked(issue)
	if !ok {
		return 0, false
	}
	state, kind := entry.State, entry.StateKind
	if strings.TrimSpace(state) == "" {
		state, kind = step, StateKindWork
	}
	if strings.TrimSpace(kind) == "" {
		kind = StateKindWork
	}
	suspension := LaunchSuspension{Reason: reason, Since: at.UTC().Format(time.RFC3339Nano), Finding: detail}
	q.markSuspendedLocked(&entry, entry.PID, state, kind, suspension, "watchdog-stop")
	if updated, ok := q.entries[entry.Ticket]; ok && updated.Status == LaunchStatusSuspended &&
		updated.Suspension != nil && updated.Suspension.Reason == reason {
		return entry.Ticket, true
	}
	return 0, false
}

func (q *LaunchQueue) activeEntryForIssueLocked(issue string) (LaunchEntry, bool) {
	issue = strings.TrimSpace(issue)
	if issue == "" {
		return LaunchEntry{}, false
	}
	var best LaunchEntry
	found := false
	for _, entry := range q.entries {
		if terminalLaunchStatus(entry.Status) || strings.TrimSpace(entry.Issue) == "" {
			continue
		}
		if !records.SameIssue(entry.Issue, issue) {
			continue
		}
		better := !found || entry.Ticket > best.Ticket
		if found && entry.Status == LaunchStatusRunning && best.Status != LaunchStatusRunning {
			better = true
		}
		if better {
			best, found = entry, true
		}
	}
	return best, found
}

func (q *LaunchQueue) markSuspendedLocked(entry *LaunchEntry, pid int, state, stateKind string, suspension LaunchSuspension, action string) {
	if terminalLaunchStatus(entry.Status) {
		return
	}
	if strings.TrimSpace(suspension.Since) == "" {
		suspension.Since = q.now().UTC().Format(time.RFC3339Nano)
	}
	if err := ValidateSuspension(suspension); err != nil {
		q.logger.Printf("eland: ticket %d suspension refused: %v", entry.Ticket, err)
		return
	}
	if suspension.Dependency != nil {
		dependsOn, wakeWhen, err := ValidateDependency(suspension.Dependency.DependsOn, suspension.Dependency.WakeWhen)
		if err != nil {
			q.logger.Printf("eland: ticket %d dependency suspension refused: %v", entry.Ticket, err)
			return
		}
		suspension.Dependency.DependsOn, suspension.Dependency.WakeWhen = dependsOn, wakeWhen
	}
	nextState, nextKind := state, stateKind
	if strings.TrimSpace(nextState) == "" {
		nextState, nextKind = entry.State, entry.StateKind
	}
	if suspension.Reason != SuspensionDependency {
		entry.DependencyProducer = nil
	}
	storedTemplate := (*AuthorRequest)(nil)
	if stored, ok := q.entries[entry.Ticket]; ok {
		storedTemplate = stored.DependencyProducer
	}
	if entry.Status == LaunchStatusSuspended && entry.PID == pid &&
		entry.State == nextState && entry.StateKind == nextKind &&
		sameSuspension(entry.Suspension, &suspension) &&
		sameAuthorRequest(entry.DependencyProducer, storedTemplate) {
		return
	}
	entry.Status = LaunchStatusSuspended
	entry.Suspension = &suspension
	entry.Action = action
	entry.PID = pid
	entry.State, entry.StateKind = nextState, nextKind
	entry.Blockers = []string{}
	entry.NextAttemptAt = ""
	entry.LastError = ""
	entry.UpdatedAt = q.now().UTC().Format(time.RFC3339Nano)
	if err := q.appendLocked(entry); err != nil {
		q.logger.Printf("eland: launch queue append: %v", err)
	} else {
		q.entries[entry.Ticket] = *entry
	}
}

// MarkLeasePending records a lease suspension. The pending keys, holder, expiry
// and retry count are suspension attributes, never states. An optional queue
// wait adds the Kudu ticket identity, FIFO position, waiters-ahead count and
// ticket expiry.
func (q *LaunchQueue) MarkLeasePending(ticket uint64, pid int, state, stateKind string, pendingLease []string, heldBy, expiresAt string, retryCount int, reason string, queue ...LeaseQueueWait) {
	q.mu.Lock()
	defer q.mu.Unlock()
	defer q.projectLocked()
	entry, ok := q.entries[ticket]
	if !ok {
		return
	}
	pendingLease = normalizeResources(pendingLease)
	lease := LeaseSuspension{
		Pending: pendingLease, HeldBy: heldBy, ExpiresAt: expiresAt, RetryCount: retryCount,
	}
	if len(queue) > 0 {
		lease.TicketID = strings.TrimSpace(queue[0].TicketID)
		lease.Position = queue[0].Position
		lease.WaitersAhead = queue[0].WaitersAhead
		lease.TicketExpiresAt = strings.TrimSpace(queue[0].TicketExpiresAt)
	}
	suspension := LaunchSuspension{
		Reason: SuspensionLease, Finding: reason,
		Lease: &lease,
	}
	q.markSuspendedLocked(&entry, pid, state, stateKind, suspension, "lease-wait")
}

// AttachDependency parks an existing unfinished ticket on a dependency wait.
// The ticket keeps its identity, state and stateKind; a live Hartebeest process
// must be stopped first, and a dead recorded PID is cleared. When the
// dependency reaches its wake condition EvaluateDependencies requeues the
// ticket through the normal claim path, where a route resumes from its journal.
func (q *LaunchQueue) AttachDependency(ticket uint64, dependsOn, wakeWhen string) (LaunchEntry, error) {
	return q.AttachDependencyWithProducer(ticket, dependsOn, wakeWhen, nil)
}

// AttachDependencyWithProducer parks an existing unfinished ticket on a
// dependency wait and persists an optional authoring template for a missing
// canonical-issue producer. Reconciliation auto-enqueues that producer on its
// next pass; a nil template leaves the wait visible as a missing producer.
func (q *LaunchQueue) AttachDependencyWithProducer(ticket uint64, dependsOn, wakeWhen string, producer *AuthorRequest) (LaunchEntry, error) {
	dependsOn, wakeWhen, err := ValidateDependency(dependsOn, wakeWhen)
	if err != nil {
		return LaunchEntry{}, err
	}
	if dependsOn == "" {
		return LaunchEntry{}, fmt.Errorf("a dependency attachment needs dependsOn")
	}
	var template *AuthorRequest
	if producer != nil {
		canonical, _, ok := splitIssueRef(dependsOn)
		if !ok {
			return LaunchEntry{}, fmt.Errorf("a dependency producer template applies to a canonical issue dependency")
		}
		template = cloneAuthorRequest(producer)
		template.Issue = canonical
		if err := validateDependencyProducerTemplate(template); err != nil {
			return LaunchEntry{}, fmt.Errorf("dependency producer template: %w", err)
		}
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	defer q.projectLocked()
	entry, ok := q.entries[ticket]
	if !ok {
		return LaunchEntry{}, fmt.Errorf("no queue entry for ticket %d", ticket)
	}
	if terminalLaunchStatus(entry.Status) {
		return entry, fmt.Errorf("ticket %d is already terminal", ticket)
	}
	if dependencyNamesEntry(entry, dependsOn) {
		return entry, fmt.Errorf("dependency %q names the entry itself", dependsOn)
	}
	if entry.PID > 0 && processRunning(entry.PID) {
		return entry, fmt.Errorf("ticket %d is owned by a live Hartebeest process (pid %d); stop it first", ticket, entry.PID)
	}
	entry.DecisionFile = ""
	entry.AutoResumeAttempts = 0
	entry.AutoResumeAnchor = ""
	entry.DependencyProducer = template
	q.markSuspendedLocked(&entry, 0, entry.State, entry.StateKind, LaunchSuspension{
		Reason:     SuspensionDependency,
		Dependency: &DependencySuspension{DependsOn: dependsOn, WakeWhen: wakeWhen},
	}, "dependency-wait")
	updated, ok := q.entries[ticket]
	if !ok || updated.Status != LaunchStatusSuspended || updated.Suspension == nil ||
		updated.Suspension.Reason != SuspensionDependency || updated.Suspension.Dependency == nil ||
		updated.Suspension.Dependency.DependsOn != dependsOn || updated.Suspension.Dependency.WakeWhen != wakeWhen {
		return entry, fmt.Errorf("could not record dependency suspension for ticket %d", ticket)
	}
	return updated, nil
}

// dependencyNamesEntry reports whether a dependency reference names the entry
// itself, whether by exact target, ticket identity or the same canonical issue.
func dependencyNamesEntry(entry LaunchEntry, dependsOn string) bool {
	dependsOn = strings.TrimSpace(dependsOn)
	if dependsOn == "" {
		return false
	}
	if entry.Ticket > 0 {
		if ticket, ok := dependencyTicket(dependsOn); ok && ticket == entry.Ticket {
			return true
		}
	}
	for _, value := range []string{entry.Issue, entry.Path, entry.RunDir, entry.IdempotencyKey} {
		if strings.TrimSpace(value) != "" && dependsOn == strings.TrimSpace(value) {
			return true
		}
	}
	return entry.Issue != "" && records.SameIssue(entry.Issue, dependsOn)
}

// MarkWaitingForDependency records a dependency suspension. The dependency is
// named by the writer; it is never inferred. A dependency wait with no named
// dependency is a decision for the operator, never a wait the scheduler
// pretends to evaluate.
func (q *LaunchQueue) MarkWaitingForDependency(ticket uint64, pid int, state, stateKind, dependsOn, wakeWhen, reason string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	defer q.projectLocked()
	entry, ok := q.entries[ticket]
	if !ok {
		return
	}
	entry.DependencyProducer = nil
	dependsOn, wakeWhen, err := ValidateDependency(dependsOn, wakeWhen)
	if err != nil || dependsOn == "" {
		finding := reason
		if err != nil {
			finding = err.Error()
		} else {
			finding = "a dependency wait named no dependency"
		}
		q.markSuspendedLocked(&entry, 0, state, stateKind, LaunchSuspension{
			Reason:   SuspensionDecision,
			Question: "The writer recorded a dependency wait without a named dependency; inspect the run.",
			Finding:  finding,
		}, "suspended")
		return
	}
	q.markSuspendedLocked(&entry, pid, state, stateKind, LaunchSuspension{
		Reason:     SuspensionDependency,
		Dependency: &DependencySuspension{DependsOn: dependsOn, WakeWhen: wakeWhen},
	}, "dependency-wait")
}

// MarkTerminal records the completion a ticket ended with. A route is terminal
// because its status and terminal object say so, never because a state name
// looks final. Other unfinished tickets of the same issue are superseded in the
// same transition.
func (q *LaunchQueue) MarkTerminal(ticket uint64, state, stateKind string, terminal LaunchTerminal, at time.Time) {
	q.mu.Lock()
	defer q.mu.Unlock()
	defer q.projectLocked()
	entry, ok := q.entries[ticket]
	if !ok || terminalLaunchStatus(entry.Status) {
		return
	}
	if strings.TrimSpace(terminal.DecidedAt) == "" {
		terminal.DecidedAt = at.UTC().Format(time.RFC3339Nano)
	}
	if err := ValidateTerminal(terminal); err != nil {
		q.logger.Printf("eland: ticket %d terminal refused: %v", ticket, err)
		return
	}
	if strings.TrimSpace(state) == "" {
		state, stateKind = closedState, StateKindTerminal
	}
	now := q.now().UTC().Format(time.RFC3339Nano)
	entry.Status = LaunchStatusTerminal
	entry.Terminal = &terminal
	entry.Suspension = nil
	entry.State, entry.StateKind = state, stateKind
	entry.Action = "terminal"
	entry.PID = 0
	entry.Blockers = []string{}
	entry.LastError = ""
	if entry.StartedAt == "" {
		entry.StartedAt = at.UTC().Format(time.RFC3339Nano)
	}
	entry.UpdatedAt = now
	if err := q.appendLocked(&entry); err != nil {
		q.logger.Printf("eland: launch queue append: %v", err)
		return
	}
	q.entries[ticket] = entry
	q.settleIssueLocked(entry.Issue, ticket,
		fmt.Sprintf("ticket %d closed the issue as %s", ticket, terminal.Outcome), terminal.DecidedAt, q.now())
}

// SettleIssue supersedes every unfinished ticket of one issue. It never rewrites
// an earlier row and never marks a ticket done without a terminal object.
func (q *LaunchQueue) SettleIssue(issue, reason string) []LaunchEntry {
	q.mu.Lock()
	defer q.mu.Unlock()
	settled := q.settleIssueLocked(issue, 0, reason, "", q.now())
	q.projectLocked()
	return settled
}

// settleIssueLocked makes every other unfinished ticket of the issue terminal
// with outcome=superseded. The superseding decision is a policy decision, and
// the row names it. Settlement never rewrites an earlier row, and an unfinished
// ticket is never silently deleted.
func (q *LaunchQueue) settleIssueLocked(issue string, except uint64, reason, decidedAt string, at time.Time) []LaunchEntry {
	issue = strings.TrimSpace(issue)
	if issue == "" {
		return nil
	}
	now := at.UTC()
	if now.IsZero() {
		now = q.now().UTC()
	}
	decidedAt = strings.TrimSpace(decidedAt)
	if decidedAt == "" {
		decidedAt = now.Format(time.RFC3339Nano)
	}
	if strings.TrimSpace(reason) == "" {
		reason = fmt.Sprintf("superseded beside ticket %d", except)
	}
	tickets := make([]uint64, 0)
	for ticket, entry := range q.entries {
		if ticket == except || entry.Issue != issue || terminalLaunchStatus(entry.Status) {
			continue
		}
		tickets = append(tickets, ticket)
	}
	sort.Slice(tickets, func(left, right int) bool { return tickets[left] < tickets[right] })
	settled := make([]LaunchEntry, 0, len(tickets))
	for _, ticket := range tickets {
		entry := q.entries[ticket]
		terminal := LaunchTerminal{
			Outcome: OutcomeSuperseded, Delivered: false,
			AuthorizedBy: "policy:superseded", Reason: strings.TrimSpace(reason), DecidedAt: decidedAt,
		}
		if strings.TrimSpace(entry.State) == "" {
			entry.State, entry.StateKind = closedState, StateKindTerminal
		}
		entry.Status = LaunchStatusTerminal
		entry.Terminal = &terminal
		entry.Suspension = nil
		entry.Action = "settled"
		entry.PID = 0
		entry.Blockers = []string{}
		entry.LastError = ""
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

// appendLocked writes one full snapshot to the Sassaby collection. The newest
// row for a ticket is its state; the older rows are the audit trail.
func (q *LaunchQueue) appendLocked(entry *LaunchEntry) error {
	previous, existed := q.entries[entry.Ticket]
	entry.Version = launchRecordVersion
	entry.UpdatedAt = q.now().UTC().Format(time.RFC3339Nano)
	switch entry.Status {
	case LaunchStatusSuspended:
		entry.Terminal = nil
	case LaunchStatusTerminal:
		entry.Suspension = nil
	default:
		entry.Suspension = nil
		entry.Terminal = nil
	}
	if entry.Status != LaunchStatusQueued {
		entry.DeferredReason = ""
	}
	entry.Position = 0
	if err := validateLaunchEntry(*entry); err != nil {
		return err
	}
	encoded, err := json.Marshal(*entry)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(q.path), 0o700); err != nil {
		return err
	}
	var writeErr error
	if q.plain {
		writeErr = appendPlainQueueFile(q.path, encoded)
	} else {
		file, err := os.OpenFile(q.path+"[_count]", os.O_CREATE|os.O_WRONLY|os.O_TRUNC|syscall.O_NOFOLLOW, 0o600)
		if err != nil {
			return err
		}
		_, writeErr = file.Write(append(encoded, '\n'))
		if closeErr := file.Close(); writeErr == nil {
			writeErr = closeErr
		}
	}
	if writeErr == nil {
		if !existed {
			previous = LaunchEntry{}
		}
		q.notifyTransitionLocked(previous, *entry)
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

// terminalLaunchStatus reports whether a ticket status ends a ticket. State
// names and state kinds never decide this.
func terminalLaunchStatus(status string) bool {
	return status == LaunchStatusTerminal
}

// terminalTicketLocked returns the newest terminal ticket for an issue. A
// ticket that reached its terminal itself (not a sibling settled from it) is
// preferred: that is the ticket which recorded the finished route.
func (q *LaunchQueue) terminalTicketLocked(issue string) (LaunchEntry, bool) {
	issue = strings.TrimSpace(issue)
	var best, settled LaunchEntry
	found, settledFound := false, false
	for _, entry := range q.entries {
		if issue == "" || entry.Issue != issue || !terminalLaunchStatus(entry.Status) {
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

// newestSuspendedForTargetLocked returns the newest suspended ticket for a
// decision resume whose idempotency key omitted the original operation suffix.
// Issues restrict the match when both the request and ticket name one.
func (q *LaunchQueue) newestSuspendedForTargetLocked(kind, path, issue string) (LaunchEntry, bool) {
	issue = strings.TrimSpace(issue)
	var best LaunchEntry
	found := false
	for _, entry := range q.entries {
		if entry.Status != LaunchStatusSuspended || terminalLaunchStatus(entry.Status) ||
			entry.Kind != kind || entry.Path != path {
			continue
		}
		if issue != "" && entry.Issue != "" && entry.Issue != issue {
			continue
		}
		if !found || entry.Ticket > best.Ticket {
			best, found = entry, true
		}
	}
	return best, found
}

// oldestUnfinishedForIssueLocked returns the issue's oldest unfinished ticket,
// whatever path admitted it. A suspended ticket is unfinished and resumable.
func (q *LaunchQueue) oldestUnfinishedForIssueLocked(issue string) (LaunchEntry, bool) {
	issue = strings.TrimSpace(issue)
	var best LaunchEntry
	found := false
	for _, entry := range q.entries {
		if issue == "" || entry.Issue != issue || terminalLaunchStatus(entry.Status) {
			continue
		}
		if !found || entry.Ticket < best.Ticket {
			best, found = entry, true
		}
	}
	return best, found
}

// entryTerminalSnapshot reads the issue leaf for an entry and reports it only
// when the recorded status is terminal. The issue's own leaf is authoritative;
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
	if !ok || snapshot.DecodeError != "" || !terminalLaunchStatus(snapshot.Status) {
		return workflowSnapshot{}, false
	}
	return snapshot, true
}

// newestTicketLocked returns the newest ticket for an issue, whatever its
// status. It is only used to name a ticket in a refusal when the leaf record is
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

func normalizeResources(resources []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(resources))
	for _, resource := range resources {
		resource = strings.TrimSpace(resource)
		if resource == "" || seen[resource] || resource == "merge:development" || strings.HasSuffix(resource, "/merge:development") {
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

func sameSuspension(left, right *LaunchSuspension) bool {
	if left == nil || right == nil {
		return left == right
	}
	if left.Reason != right.Reason || left.Question != right.Question ||
		left.Finding != right.Finding || left.DecisionRef != right.DecisionRef {
		return false
	}
	return sameLease(left.Lease, right.Lease) && sameDependency(left.Dependency, right.Dependency)
}

func sameLease(left, right *LeaseSuspension) bool {
	if left == nil || right == nil {
		return left == right
	}
	return sameStrings(left.Pending, right.Pending) && left.HeldBy == right.HeldBy &&
		left.ExpiresAt == right.ExpiresAt && left.RetryCount == right.RetryCount &&
		left.TicketID == right.TicketID && left.Position == right.Position &&
		left.WaitersAhead == right.WaitersAhead && left.TicketExpiresAt == right.TicketExpiresAt
}

func sameAuthorRequest(left, right *AuthorRequest) bool {
	if left == nil || right == nil {
		return left == right
	}
	return left.Issue == right.Issue && left.Title == right.Title &&
		left.Description == right.Description && left.PromptFile == right.PromptFile &&
		left.Cwd == right.Cwd && left.Config == right.Config &&
		left.Machine == right.Machine && left.StateRoot == right.StateRoot &&
		left.ContextFile == right.ContextFile && left.SurfaceManifest == right.SurfaceManifest &&
		left.ProviderID == right.ProviderID && left.Report == right.Report &&
		left.MaxDuration == right.MaxDuration
}

func sameDependency(left, right *DependencySuspension) bool {
	if left == nil || right == nil {
		return left == right
	}
	return left.DependsOn == right.DependsOn && left.WakeWhen == right.WakeWhen &&
		left.MissingProducer == right.MissingProducer &&
		left.MissingProducerReason == right.MissingProducerReason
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
		Locks                 []string `json:"locks"`
		WorkloadCGroup        string   `json:"workloadCGroup"`
		ConcurrencyLimitGroup string   `json:"concurrencyLimitGroup"`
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
		// A route whose entry opens no span requires no admission lease. Do not
		// reserve future spans: Hartebeest acquires each span when the walk opens it.
		return normalizeResources(keys), nil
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
		TicketID        string `json:"ticketId"`
		Position        int    `json:"position"`
		WaitersAhead    int    `json:"waitersAhead"`
		TicketExpiresAt string `json:"ticketExpiresAt"`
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
		if snapshot.Pending != nil {
			if len(snapshot.Pending.Keys) > 0 {
				snapshot.Keys = append([]string(nil), snapshot.Pending.Keys...)
			}
			for _, blocker := range snapshot.Pending.Blockers {
				snapshot.Keys = append(snapshot.Keys, blocker.Resource)
			}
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

// workflowSnapshot is the writer-read version-2 workflow record at
// <stateDir>/workflow.json. It is separate from the lease state. Status decides
// whether the route is running, suspended or terminal; state and stateKind
// describe the machine state and never imply terminality.
type workflowSnapshot struct {
	V                     int               `json:"v"`
	TS                    string            `json:"ts,omitempty"`
	Issue                 string            `json:"issue,omitempty"`
	Run                   string            `json:"run"`
	Step                  string            `json:"step,omitempty"`
	Instance              string            `json:"instance,omitempty"`
	State                 string            `json:"state"`
	StateKind             string            `json:"stateKind"`
	WorkloadCGroup        string            `json:"workloadCGroup,omitempty"`
	ConcurrencyLimitGroup string            `json:"concurrencyLimitGroup,omitempty"`
	Status                string            `json:"status"`
	Suspension            *LaunchSuspension `json:"suspension,omitempty"`
	Terminal              *LaunchTerminal   `json:"terminal,omitempty"`
	// DecodeError names why a present record is unreadable. A missing record is
	// not an error: the run directory simply has none.
	DecodeError string `json:"-"`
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
	record, err := decodeWorkflowSnapshot(body)
	if err != nil {
		return workflowSnapshot{DecodeError: err.Error()}, true
	}
	return record, true
}

// decodeWorkflowSnapshot reads one version-2 workflow record. An unknown field,
// version, state kind or status is refused; there is no legacy mapping.
func decodeWorkflowSnapshot(body []byte) (workflowSnapshot, error) {
	var record workflowSnapshot
	decoder := json.NewDecoder(strings.NewReader(string(body)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&record); err != nil {
		return workflowSnapshot{}, fmt.Errorf("workflow.json is unreadable: %v", err)
	}
	if record.V != 2 {
		return workflowSnapshot{}, fmt.Errorf("workflow.json version %d is not 2", record.V)
	}
	if strings.TrimSpace(record.State) == "" || strings.TrimSpace(record.Run) == "" {
		return workflowSnapshot{}, fmt.Errorf("workflow.json needs state and run")
	}
	if !validStateKind(record.StateKind) {
		return workflowSnapshot{}, fmt.Errorf("workflow.json stateKind %q is not work, holding or terminal", record.StateKind)
	}
	switch record.Status {
	case LaunchStatusRunning:
		if record.Suspension != nil || record.Terminal != nil {
			return workflowSnapshot{}, fmt.Errorf("a running workflow record carries no suspension or terminal")
		}
	case LaunchStatusSuspended:
		if record.Suspension == nil || record.Terminal != nil {
			return workflowSnapshot{}, fmt.Errorf("a suspended workflow record needs a suspension and no terminal")
		}
		if err := ValidateSuspension(*record.Suspension); err != nil {
			return workflowSnapshot{}, err
		}
	case LaunchStatusTerminal:
		if record.Terminal == nil || record.Suspension != nil {
			return workflowSnapshot{}, fmt.Errorf("a terminal workflow record needs a terminal and no suspension")
		}
		if err := ValidateTerminal(*record.Terminal); err != nil {
			return workflowSnapshot{}, err
		}
	default:
		return workflowSnapshot{}, fmt.Errorf("workflow.json status %q is not running, suspended or terminal", record.Status)
	}
	return record, nil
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
type KuduLeases struct {
	Root       string
	HistoryDir string
}

func (k KuduLeases) clientOptions() kudu.Options {
	historyDir := strings.TrimSpace(k.HistoryDir)
	if historyDir == "" {
		historyDir = KuduHistoryDir(k.Root)
	}
	return kudu.Options{Service: "eland", HistoryDir: historyDir}
}

// Held returns every resource currently held by a valid lease.
func (k KuduLeases) Held(ctx context.Context) (map[string]bool, error) {
	if strings.TrimSpace(k.Root) == "" {
		return nil, fmt.Errorf("lease store root is not configured")
	}
	client, err := kudu.OpenSassaby(k.Root, k.clientOptions())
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
	client, err := kudu.OpenSassaby(k.Root, k.clientOptions())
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

// ExitedRunRetirer is implemented by starters that can forget an exited managed
// run after its queue ticket settles. Test starters may omit it.
type ExitedRunRetirer interface {
	RetireExited(run string, pid int) bool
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
	// autoResumeAttempts bounds the daemon watchdog's automatic resumes of a
	// transient infrastructure stop at one state/step; zero disables it.
	autoResumeAttempts int
	autoResumeBackoff  time.Duration
	// limits is the optional server-limits configuration. A nil or disabled
	// value preserves the default unbounded admission behaviour.
	limits *ServerLimits
	// meminfoPath and memAvailable make host memory pressure parsing testable.
	meminfoPath  string
	memAvailable func() (uint64, error)
}

// SetServerLimits attaches the optional server-limits configuration to the
// scheduler: concurrency caps and the host MemAvailable admission threshold.
func (s *LaunchScheduler) SetServerLimits(limits *ServerLimits) {
	s.limits = limits
}

// SetMeminfoPath overrides the meminfo file read for host memory pressure.
// An empty path restores /proc/meminfo.
func (s *LaunchScheduler) SetMeminfoPath(path string) {
	s.meminfoPath = strings.TrimSpace(path)
}

// SetMemAvailableReader overrides the host memory reader; tests use it to
// exercise read failures without touching the host.
func (s *LaunchScheduler) SetMemAvailableReader(reader func() (uint64, error)) {
	s.memAvailable = reader
}

// SetAutoResumePolicy sets the daemon watchdog's bounded recovery policy for
// transient infrastructure stops. A zero attempt budget disables automatic
// resumes; a non-positive backoff uses the default base.
func (s *LaunchScheduler) SetAutoResumePolicy(maxAttempts int, backoff time.Duration) {
	if maxAttempts < 0 {
		maxAttempts = 0
	}
	if backoff <= 0 {
		backoff = 15 * time.Second
	}
	s.autoResumeAttempts = maxAttempts
	s.autoResumeBackoff = backoff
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
		autoResumeAttempts: 3, autoResumeBackoff: 15 * time.Second,
		meminfoPath: "/proc/meminfo",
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
	// timer of its own. Missing producers are reconciled on the same pass so a
	// parked wait with no reachable producer becomes visible or auto-enqueues
	// from its persisted template before admission chooses the next claim.
	s.queue.EvaluateDependencies(s.dependencyState)
	s.queue.ReconcileDependencyProducers()
	// A terminal leaf discovered on a scan settles the issue's stale tickets,
	// including tickets recovered from a queue written before the transition was
	// observed. Without this they would remain active and eligible.
	s.settleTerminalIssues(now)
	// A queue entry can be recovered without the PID that started it: Eland may
	// have restarted after the launch but before MarkStarted committed. Adopt the
	// exact run the controller is already managing instead of starting a second
	// Hartebeest for the same run directory.
	running, exited := s.managedRuns()
	for _, entry := range s.queue.Entries() {
		if terminalLaunchStatus(entry.Status) {
			continue
		}
		if entry.PID == 0 {
			runDir := entry.RunDir
			if runDir == "" {
				runDir = launchRunDir(entry.Kind, entry.Path)
			}
			if run, ok := running[runDir]; ok && settlesTicket(run, entry) {
				s.queue.MarkStarted(entry.Ticket, HartebeestResult{
					PID: run.PID, Run: run.Run, Route: run.Route,
					LogPath: run.LogPath, StartedAt: run.StartedAt,
					Issue: run.Issue, Leaf: run.Leaf,
					RuntimeVersions: run.RuntimeVersions,
				}, now)
				if live, ok := s.queue.entryByTicket(entry.Ticket); ok {
					s.applyLiveSnapshot(live, run.PID, now)
				}
				continue
			}
			if run, ok := exited[runDir]; ok && settlesTicket(run, entry) && entry.Action != "resume" {
				s.settleExited(entry, now)
				s.retireExitedRun(run.Run, run.PID)
				continue
			}
		}
		if entry.PID > 0 {
			runDir := entry.RunDir
			if runDir == "" {
				runDir = launchRunDir(entry.Kind, entry.Path)
			}
			if s.processAlive(entry.PID) {
				if run, ok := running[runDir]; ok && run.PID == entry.PID && run.RuntimeVersions != nil &&
					!sameRuntimeVersions(entry.RuntimeVersions, run.RuntimeVersions) {
					s.queue.SetRuntimeVersions(entry.Ticket, run.RuntimeVersions, now)
					if updated, ok := s.queue.entryByTicket(entry.Ticket); ok {
						entry = updated
					}
				}
				s.applyLiveSnapshot(entry, entry.PID, now)
				continue
			}
			if run, ok := exited[runDir]; ok && run.PID == entry.PID && run.RuntimeVersions != nil &&
				!sameRuntimeVersions(entry.RuntimeVersions, run.RuntimeVersions) {
				s.queue.SetRuntimeVersions(entry.Ticket, run.RuntimeVersions, now)
				if updated, ok := s.queue.entryByTicket(entry.Ticket); ok {
					entry = updated
				}
			}
			s.settleExited(entry, now)
			s.retireExitedRun(runDir, entry.PID)
			continue
		}
		if entry.Status == LaunchStatusRunning && entry.PID == 0 {
			if started, ok := parseInstant(entry.LastAttemptAt); ok && now.Sub(started) >= s.startGrace {
				s.queue.MarkStartFailed(entry.Ticket, "start never produced a Hartebeest pid", now, s.retryBackoff, s.maxAttempts)
			}
		}
	}
	// The daemon watchdog recovers transient infrastructure stops without an
	// operator session: the queue job stays the same and resumes with bounded
	// backoff. A work failure, missing journal or exhausted budget is untouched.
	if s.autoResumeAttempts > 0 {
		s.queue.AutoResumeInfrastructure(now, s.autoResumeAttempts, s.autoResumeBackoff)
	}
	// A terminal transition discovered above is a dependency transition too:
	// evaluate once more in the same pass so a parked entry does not wait for
	// the next scan to notice it.
	s.queue.EvaluateDependencies(s.dependencyState)
	held, err := s.leases.Held(ctx)
	if err != nil {
		s.queue.SetScan(now, err)
		return err
	}
	// A lease wait is a suspension, not a decision: once its keys are free the
	// ticket requeues without an operator. A live process retries on its own and
	// is not requeued beside.
	s.queue.ResumeLeaseWaits(held)
	s.queue.RefreshBlockers(held)
	// Server-limits capacity and memory-pressure admission runs after settling
	// live entries and before choosing the next claim. Over-cap work stays
	// queued with a visible deferredReason and is claimed on a later pass.
	s.applyAdmissionLimits(now)
	claim, ok, err := s.queue.ClaimNext(now, held)
	if err != nil {
		s.queue.SetScan(now, err)
		return err
	}
	if ok {
		request := HartebeestStart{
			LogPath: claim.LogPath, ProviderID: claim.ProviderID,
			Report: claim.Report, MaxDuration: claim.MaxDuration,
			DecisionFile: claim.DecisionFile,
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
		// Refresh deferral reasons after the claim so remaining over-cap queued
		// entries are visibly deferred without waiting for another pass.
		s.applyAdmissionLimits(s.now())
	}
	s.queue.SetScan(now, nil)
	return nil
}

// applyAdmissionLimits computes capacity and memory-pressure deferrals for the
// queued entries and records them visibly. When limits are disabled it clears
// any stale deferral left by an earlier configuration, preserving the default
// admission behaviour.
func (s *LaunchScheduler) applyAdmissionLimits(now time.Time) {
	if s.limits == nil || !s.limits.Enabled() {
		s.queue.SetAdmissionDeferrals(nil)
		return
	}
	s.queue.SetAdmissionDeferrals(s.admissionDeferrals())
}

func (s *LaunchScheduler) admissionDeferrals() map[uint64]string {
	entries := s.queue.Entries()
	queued := make([]LaunchEntry, 0, len(entries))
	for _, entry := range entries {
		if entry.Status == LaunchStatusQueued {
			queued = append(queued, entry)
		}
	}
	reasons := map[uint64]string{}
	if len(queued) == 0 {
		return reasons
	}
	if threshold := s.limits.Host.MinAvailableBytes; threshold > 0 {
		available, err := s.readMemAvailable()
		if err != nil {
			reason := fmt.Sprintf("server-limits:minAvailableMemory unavailable: %v", err)
			for _, entry := range queued {
				reasons[entry.Ticket] = reason
			}
			return reasons
		}
		if available < threshold {
			reason := fmt.Sprintf("server-limits:minAvailableMemory: MemAvailable %s below %s",
				FormatMemoryBytes(available), FormatMemoryBytes(threshold))
			for _, entry := range queued {
				reasons[entry.Ticket] = reason
			}
			return reasons
		}
	}
	maxActive := s.limits.Concurrency.MaxActiveRoutes
	groupLimits := s.limits.Concurrency.LimitGroups
	if maxActive <= 0 && len(groupLimits) == 0 {
		return reasons
	}
	active, groupCounts := s.activeLaunchCounts(entries)
	if maxActive > 0 && active >= maxActive {
		reason := fmt.Sprintf("server-limits:maxActiveRoutes: %d active at cap %d", active, maxActive)
		for _, entry := range queued {
			reasons[entry.Ticket] = reason
		}
		return reasons
	}
	if len(groupLimits) > 0 {
		for _, entry := range queued {
			_, group := s.entryWorkloadControls(entry)
			group = strings.TrimSpace(group)
			if group == "" {
				continue
			}
			limit, ok := groupLimits[group]
			if !ok {
				reasons[entry.Ticket] = fmt.Sprintf("server-limits:concurrencyLimitGroup:%s: group is not configured", group)
				continue
			}
			if limit.MaxActive <= 0 {
				continue
			}
			if count := groupCounts[group]; count >= limit.MaxActive {
				reasons[entry.Ticket] = fmt.Sprintf("server-limits:concurrencyLimitGroup:%s: %d active at cap %d", group, count, limit.MaxActive)
			}
		}
	}
	return reasons
}

func (s *LaunchScheduler) readMemAvailable() (uint64, error) {
	if s.memAvailable != nil {
		return s.memAvailable()
	}
	path := strings.TrimSpace(s.meminfoPath)
	if path == "" {
		path = "/proc/meminfo"
	}
	return ReadMemAvailable(path)
}

func (s *LaunchScheduler) activeLaunchCounts(entries []LaunchEntry) (active int, groupCounts map[string]int) {
	groupCounts = map[string]int{}
	for _, entry := range entries {
		if terminalLaunchStatus(entry.Status) {
			continue
		}
		if entry.Status != LaunchStatusRunning && entry.PID <= 0 {
			continue
		}
		active++
		_, group := s.entryWorkloadControls(entry)
		if group = strings.TrimSpace(group); group != "" {
			groupCounts[group]++
		}
	}
	return active, groupCounts
}

// entryWorkloadControls reads the machine-declared workload cgroup profile and
// concurrency limit group for an entry's current state.
func (s *LaunchScheduler) entryWorkloadControls(entry LaunchEntry) (string, string) {
	if entry.Kind == LaunchKindAuthor {
		return "", ""
	}
	runDir := strings.TrimSpace(entry.RunDir)
	if runDir == "" {
		runDir = launchRunDir(entry.Kind, entry.Path)
	}
	routePath := ""
	if entry.Kind == LaunchKindRoute {
		routePath = entry.Path
	} else if runDir != "" {
		routePath = filepath.Join(runDir, "route.accepted.json")
	}
	return readDeclaredWorkloadControls(runDir, routePath, entry.Issue, s.queue.storageRoot, entry.State)
}

// readDeclaredWorkloadControls reads the explicit workloadCGroup and
// concurrencyLimitGroup for a launch state, preferring the current workflow
// snapshot and falling back to the accepted route's declared step. An empty
// result means the writer did not declare these controls.
func readDeclaredWorkloadControls(runDir, routePath, issue, storageRoot, fallbackState string) (string, string) {
	state := strings.TrimSpace(fallbackState)
	if snapshot, ok := readWorkflowSnapshot(runDir, issue, storageRoot); ok && snapshot.DecodeError == "" {
		if snapshot.WorkloadCGroup != "" || snapshot.ConcurrencyLimitGroup != "" {
			return strings.TrimSpace(snapshot.WorkloadCGroup), strings.TrimSpace(snapshot.ConcurrencyLimitGroup)
		}
		if strings.TrimSpace(snapshot.State) != "" {
			state = strings.TrimSpace(snapshot.State)
		}
	}
	if strings.TrimSpace(routePath) == "" && strings.TrimSpace(runDir) != "" {
		routePath = filepath.Join(runDir, "route.accepted.json")
	}
	if strings.TrimSpace(routePath) != "" {
		if document, err := readRouteLeaseDocument(routePath); err == nil {
			if state == "" {
				state = strings.TrimSpace(document.Entry)
			}
			if step, ok := document.Steps[state]; ok {
				return strings.TrimSpace(step.WorkloadCGroup), strings.TrimSpace(step.ConcurrencyLimitGroup)
			}
		}
	}
	return "", ""
}

// entryByTicket returns the queue's newest row for one ticket.
func (q *LaunchQueue) entryByTicket(ticket uint64) (LaunchEntry, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	entry, ok := q.entries[ticket]
	return entry, ok
}

// applyLiveSnapshot records what the live writer's workflow record says. A
// missing or stale record leaves the live ticket running: absence and history
// are never a current suspension.
func (s *LaunchScheduler) applyLiveSnapshot(entry LaunchEntry, pid int, now time.Time) {
	if entry.Kind == LaunchKindAuthor {
		// An authoring ticket has no route workflow of its own; its leaf state
		// belongs to a previous route and must never suspend this ticket.
		return
	}
	snapshot, ok := readWorkflowSnapshot(entry.RunDir, entry.Issue, s.queue.storageRoot)
	if !ok || !workflowSnapshotBelongsToEntry(entry, snapshot) {
		if entry.Status != LaunchStatusRunning && !watchdogPreservesSuspension(entry, snapshot) {
			s.queue.MarkRunning(entry.Ticket, pid, entry.State, entry.StateKind)
		}
		return
	}
	s.applyWorkflowSnapshot(entry, snapshot, pid, now)
}

// watchdogPreservesSuspension keeps a structured watchdog suspension until the
// writer's workflow record catches up with the same stop.
func watchdogPreservesSuspension(entry LaunchEntry, snapshot workflowSnapshot) bool {
	return entry.Status == LaunchStatusSuspended && entry.Action == "watchdog-stop" &&
		entry.Suspension != nil && watchdogSuspensionReason(entry.Suspension.Reason) &&
		snapshot.Status == LaunchStatusRunning
}

// ticketAttemptBoundary is the later of a ticket's request time and its latest
// claim or requeue time. A workflow record older than this boundary belongs to
// an earlier attempt.
func ticketAttemptBoundary(entry LaunchEntry) (time.Time, bool) {
	var boundary time.Time
	found := false
	for _, raw := range []string{entry.RequestedAt, entry.LastAttemptAt} {
		at, ok := parseInstant(raw)
		if ok && (!found || at.After(boundary)) {
			boundary, found = at, true
		}
	}
	return boundary, found
}

// workflowSnapshotBelongsToEntry reports whether a writer snapshot is current
// for this ticket rather than history from a superseded route or run.
func workflowSnapshotBelongsToEntry(entry LaunchEntry, snapshot workflowSnapshot) bool {
	if snapshot.DecodeError != "" || entry.Kind == LaunchKindAuthor {
		return false
	}
	if expected := ticketRunIdentity(entry); expected != "" && snapshot.Run != expected {
		return false
	}
	boundary, ok := ticketAttemptBoundary(entry)
	if !ok {
		return true
	}
	if at, has := parseInstant(snapshot.TS); has && at.Before(boundary) {
		return false
	}
	if snapshot.Suspension != nil {
		if since, has := parseInstant(snapshot.Suspension.Since); has && since.Before(boundary) {
			return false
		}
	}
	return true
}

// ticketRunIdentity is the run name a route/run ticket owns.
func ticketRunIdentity(entry LaunchEntry) string {
	if entry.Kind == LaunchKindAuthor {
		return ""
	}
	runDir := strings.TrimSpace(entry.RunDir)
	if runDir == "" {
		runDir = launchRunDir(entry.Kind, entry.Path)
	}
	if strings.TrimSpace(runDir) == "" {
		return ""
	}
	return filepath.Base(filepath.Clean(runDir))
}

// suspensionFreshForEntry reports whether a suspension belongs to the ticket's
// current attempt rather than being inherited from superseded history.
func suspensionFreshForEntry(entry LaunchEntry, suspension LaunchSuspension) bool {
	boundary, ok := ticketAttemptBoundary(entry)
	if !ok {
		return true
	}
	since, has := parseInstant(suspension.Since)
	return !has || !since.Before(boundary)
}

// settleTerminalIssues settles the unfinished tickets of every issue whose leaf
// already records a terminal status. An issue with an explicit re-open ticket is
// exempt: that ticket is the authorized new attempt and may still start.
func (s *LaunchScheduler) settleTerminalIssues(now time.Time) {
	issues := map[string][]LaunchEntry{}
	for _, entry := range s.queue.Entries() {
		if terminalLaunchStatus(entry.Status) || strings.TrimSpace(entry.Issue) == "" {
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
		// The ticket whose run wrote the terminal record carries the true
		// outcome; every other unfinished ticket was superseded.
		owner, hasOwner := s.queue.runTicketLocked(issue, snapshot.Run)
		if hasOwner {
			if entry, ok := s.queue.entryByTicket(owner); ok && !terminalLaunchStatus(entry.Status) {
				s.queue.MarkTerminal(owner, snapshot.State, snapshot.StateKind, *snapshot.Terminal, now)
				continue
			}
		}
		s.queue.SettleIssue(issue, fmt.Sprintf("issue leaf recorded terminal state %s (%s)", snapshot.State, snapshot.Terminal.Outcome))
	}
}

// DependencyState resolves the recorded status and terminal outcome of one named
// dependency. recorded is false when the dependency has no readable record: a
// missing record is not a terminal and is never guessed.
type DependencyState func(ref string) (status, outcome string, recorded bool, err error)

// Lookup resolves one dependency reference to its newest queue row. A reference
// may name a ticket, an issue, a run/route path or an idempotency key. Terminal
// rows stay in the collection, so a terminal dependency is still answerable.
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

// EvaluateDependencies moves every dependency-suspended entry according to the
// dependency's recorded status. A terminal dependency that satisfies the wake
// condition requeues the entry; a terminal dependency that cannot satisfy it
// asks for a decision; a suspended, running or unrecorded dependency leaves the
// entry parked. It returns the tickets it moved.
func (q *LaunchQueue) EvaluateDependencies(resolve DependencyState) []uint64 {
	if resolve == nil {
		return nil
	}
	type wait struct {
		ticket    uint64
		dependsOn string
		wakeWhen  string
	}
	q.mu.Lock()
	waits := make([]wait, 0)
	for _, entry := range q.entries {
		if entry.Status != LaunchStatusSuspended || entry.Suspension == nil ||
			entry.Suspension.Reason != SuspensionDependency || entry.Suspension.Dependency == nil {
			continue
		}
		waits = append(waits, wait{
			ticket: entry.Ticket, dependsOn: entry.Suspension.Dependency.DependsOn,
			wakeWhen: entry.Suspension.Dependency.WakeWhen,
		})
	}
	q.mu.Unlock()
	type decision struct {
		ticket  uint64
		requeue bool
		finding string
	}
	decisions := make([]decision, 0, len(waits))
	for _, waiting := range waits {
		if strings.TrimSpace(waiting.dependsOn) == "" {
			continue
		}
		status, outcome, recorded, err := resolve(waiting.dependsOn)
		if err != nil || !recorded {
			continue
		}
		if status != LaunchStatusTerminal {
			continue
		}
		wakeWhen := waiting.wakeWhen
		if wakeWhen == "" {
			wakeWhen = WakeWhenTerminal
		}
		if wakeWhen == WakeWhenTerminal || outcome == wakeWhen {
			decisions = append(decisions, decision{ticket: waiting.ticket, requeue: true})
			continue
		}
		decisions = append(decisions, decision{ticket: waiting.ticket,
			finding: fmt.Sprintf("dependency %s closed with outcome %s, which cannot satisfy the wait for %s",
				waiting.dependsOn, outcome, wakeWhen)})
	}
	if len(decisions) == 0 {
		return nil
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	defer q.projectLocked()
	moved := make([]uint64, 0, len(decisions))
	for _, decision := range decisions {
		entry, ok := q.entries[decision.ticket]
		if !ok || entry.Status != LaunchStatusSuspended || entry.Suspension == nil ||
			entry.Suspension.Reason != SuspensionDependency {
			continue
		}
		if decision.requeue {
			entry.Status = LaunchStatusQueued
			entry.Suspension = nil
			entry.Action = "dependency-satisfied"
			entry.DependencyProducer = nil
			entry.LastError = ""
			entry.LastAttemptAt = q.now().UTC().Format(time.RFC3339Nano)
		} else {
			q.markSuspendedLocked(&entry, 0, entry.State, entry.StateKind, LaunchSuspension{
				Reason:   SuspensionDecision,
				Question: "The dependency reached a terminal outcome that cannot satisfy the wait; continue, revise, or cancel?",
				Finding:  decision.finding,
				Dependency: &DependencySuspension{
					DependsOn: entry.Suspension.Dependency.DependsOn,
					WakeWhen:  entry.Suspension.Dependency.WakeWhen,
				},
			}, "dependency-unsatisfied")
			moved = append(moved, decision.ticket)
			continue
		}
		entry.UpdatedAt = q.now().UTC().Format(time.RFC3339Nano)
		if err := q.appendLocked(&entry); err != nil {
			q.logger.Printf("eland: launch queue append: %v", err)
			continue
		}
		q.entries[decision.ticket] = entry
		moved = append(moved, decision.ticket)
	}
	return moved
}

// dependencyProducerStateLocked reports whether one dependency-suspended entry
// has no reachable producer for its target and, when the entry persisted an
// authoring template, the producer request reconciliation should enqueue.
func (q *LaunchQueue) dependencyProducerStateLocked(entry LaunchEntry) (missing bool, reason string, request *LaunchRequest) {
	if entry.Suspension == nil || entry.Suspension.Dependency == nil {
		return false, "", nil
	}
	dependsOn := strings.TrimSpace(entry.Suspension.Dependency.DependsOn)
	if dependsOn == "" {
		return false, "", nil
	}
	if _, _, ok := splitIssueRef(dependsOn); ok {
		canonical := canonicalIssueForLeaf(q.registryRoot, q.storageRoot, dependsOn)
		for _, candidate := range q.entries {
			if candidate.Issue != "" && records.SameIssue(candidate.Issue, canonical) {
				return false, "", nil
			}
		}
		if stateDir := derivedStateDir(q.storageRoot, canonical); stateDir != "" {
			if snapshot, ok := readWorkflowSnapshotFile(stateDir); ok && snapshot.DecodeError == "" {
				return false, "", nil
			}
		}
		if entry.DependencyProducer == nil {
			return true, fmt.Sprintf("dependency %s has no queue ticket or recorded workflow snapshot and no dependency producer authoring template", canonical), nil
		}
		template := *entry.DependencyProducer
		template.Issue = canonical
		return true, "", &LaunchRequest{
			Kind: LaunchKindAuthor, Path: template.Cwd, Issue: canonical,
			Author: &template, Title: template.Title, Description: template.Description,
			ProviderID: template.ProviderID, Report: template.Report,
			MaxDuration: template.MaxDuration, Priority: entry.Priority,
			Operation: "dependency-producer:" + canonical,
		}
	}
	if filepath.IsAbs(dependsOn) {
		for _, candidate := range q.entries {
			if candidate.Path == dependsOn || candidate.RunDir == dependsOn {
				return false, "", nil
			}
		}
		info, err := os.Stat(dependsOn)
		if err != nil {
			return true, fmt.Sprintf("dependency path %s has no queue ticket and is not readable: %v", dependsOn, err), nil
		}
		kind := LaunchKindRun
		if info.Mode().IsRegular() {
			kind = LaunchKindRoute
		}
		return true, "", &LaunchRequest{
			Kind: kind, Path: dependsOn, Priority: entry.Priority,
			Operation: "dependency-producer:" + dependsOn,
		}
	}
	// ticket:<n> and other references are resolved by EvaluateDependencies on
	// their recorded terminal state and have no producer to reconcile.
	return false, "", nil
}

// ReconcileDependencyProducers audits every dependency-suspended ticket on a
// scan. A persisted authoring template auto-enqueues a missing canonical-issue
// producer through the normal Enqueue path; otherwise a genuinely missing
// producer is recorded on the dependency suspension (missingProducer and its
// reason) without inventing configuration or changing the wait. A later pass
// clears the flag once a queue ticket or workflow snapshot exists. It returns
// the tickets whose row changed.
func (q *LaunchQueue) ReconcileDependencyProducers() []uint64 {
	type check struct {
		ticket     uint64
		dependency string
		missing    bool
		reason     string
		request    *LaunchRequest
	}
	q.mu.Lock()
	tickets := make([]uint64, 0)
	for ticket, entry := range q.entries {
		if entry.Status != LaunchStatusSuspended || entry.Suspension == nil ||
			entry.Suspension.Reason != SuspensionDependency || entry.Suspension.Dependency == nil {
			continue
		}
		tickets = append(tickets, ticket)
	}
	sort.Slice(tickets, func(left, right int) bool { return tickets[left] < tickets[right] })
	checks := make([]check, 0, len(tickets))
	for _, ticket := range tickets {
		entry := q.entries[ticket]
		missing, reason, request := q.dependencyProducerStateLocked(entry)
		checks = append(checks, check{
			ticket: ticket, dependency: entry.Suspension.Dependency.DependsOn,
			missing: missing, reason: reason, request: request,
		})
	}
	q.mu.Unlock()
	for index := range checks {
		current := &checks[index]
		if current.request == nil {
			continue
		}
		if _, _, err := q.Enqueue(*current.request); err != nil {
			current.missing = true
			current.reason = fmt.Sprintf("auto-enqueue dependency producer for %s failed: %v", current.dependency, err)
			continue
		}
		current.missing = false
		current.reason = ""
		if q.logger != nil {
			q.logger.Printf("eland: reconciled dependency producer %s for ticket %d", current.dependency, current.ticket)
		}
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	defer q.projectLocked()
	changed := make([]uint64, 0)
	for _, current := range checks {
		entry, ok := q.entries[current.ticket]
		if !ok || entry.Status != LaunchStatusSuspended || entry.Suspension == nil ||
			entry.Suspension.Reason != SuspensionDependency || entry.Suspension.Dependency == nil ||
			entry.Suspension.Dependency.DependsOn != current.dependency {
			continue
		}
		dependency := *entry.Suspension.Dependency
		if dependency.MissingProducer == current.missing && dependency.MissingProducerReason == current.reason {
			continue
		}
		dependency.MissingProducer = current.missing
		dependency.MissingProducerReason = current.reason
		suspension := *entry.Suspension
		suspension.Dependency = &dependency
		entry.Suspension = &suspension
		entry.UpdatedAt = q.now().UTC().Format(time.RFC3339Nano)
		if err := q.appendLocked(&entry); err != nil {
			q.logger.Printf("eland: launch queue append: %v", err)
			continue
		}
		q.entries[current.ticket] = entry
		changed = append(changed, current.ticket)
		if current.missing && q.logger != nil {
			q.logger.Printf("eland: ticket %d dependency %s has a missing producer: %s", current.ticket, current.dependency, current.reason)
		}
	}
	return changed
}

// dependencyState resolves the recorded status of a named dependency. Eland's
// own queue is the first authority; a run or route path and a canonical issue
// reference read the writer's workflow record. A dependency with no readable
// record is reported as unrecorded, never guessed.
func (s *LaunchScheduler) dependencyState(ref string) (string, string, bool, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return "", "", false, nil
	}
	if entry, ok := s.queue.Lookup(ref); ok {
		if entry.Status == LaunchStatusTerminal && entry.Terminal != nil {
			return entry.Status, entry.Terminal.Outcome, true, nil
		}
		return entry.Status, "", true, nil
	}
	if filepath.IsAbs(ref) {
		runDir := ref
		if info, err := os.Stat(ref); err == nil && info.Mode().IsRegular() {
			runDir = filepath.Dir(ref)
		}
		if snapshot, ok := readWorkflowSnapshot(runDir, "", s.queue.storageRoot); ok && snapshot.DecodeError == "" {
			return snapshot.Status, workflowOutcome(snapshot), true, nil
		}
		return "", "", false, nil
	}
	if project, number, ok := splitIssueRef(ref); ok && s.queue.storageRoot != "" {
		stateDir := filepath.Join(s.queue.storageRoot, project, number, "state")
		if snapshot, ok := readWorkflowSnapshotFile(stateDir); ok && snapshot.DecodeError == "" {
			return snapshot.Status, workflowOutcome(snapshot), true, nil
		}
	}
	return "", "", false, nil
}

func workflowOutcome(snapshot workflowSnapshot) string {
	if snapshot.Terminal == nil {
		return ""
	}
	return snapshot.Terminal.Outcome
}

func (s *LaunchScheduler) retireExitedRun(run string, pid int) {
	if retirer, ok := s.starter.(ExitedRunRetirer); ok {
		retirer.RetireExited(run, pid)
	}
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

// settlesTicket reports whether a Hartebeest run belongs to this queue entry's
// current attempt. The running adoption and exited settlement branches both use
// this boundary. A run that started before the later of the ticket's request
// and its latest claim or requeue belongs to an earlier attempt. An adopted run
// or an old row may omit a timestamp; a missing or unparseable required fact
// never excludes the run, so the recovery path is unchanged.
func settlesTicket(run HartebeestRun, entry LaunchEntry) bool {
	started, ok := parseInstant(run.StartedAt)
	if !ok {
		return true
	}
	boundary, ok := parseInstant(entry.RequestedAt)
	if !ok {
		return true
	}
	if lastAttempt, ok := parseInstant(entry.LastAttemptAt); ok && lastAttempt.After(boundary) {
		boundary = lastAttempt
	}
	return !started.Before(boundary)
}

// settleAuthorExited closes an authoring ticket from the plan log. Acceptance
// creates the successor route ticket in the same transition; a refusal suspends
// the ticket for a decision and creates no run.
func (s *LaunchScheduler) settleAuthorExited(entry LaunchEntry, now time.Time) {
	outcome, err := readPlanOutcome(entry.LogPath)
	if err != nil {
		s.queue.MarkSuspended(entry.Ticket, 0, entry.State, entry.StateKind, LaunchSuspension{
			Reason:  SuspensionFailure,
			Finding: "route authoring exited without a readable plan log: " + err.Error(),
		})
		return
	}
	switch {
	case outcome.Route != "":
		if _, err := s.queue.AcceptAuthoredRoute(entry.Ticket, outcome.Route, now); err != nil {
			s.queue.MarkSuspended(entry.Ticket, 0, entry.State, entry.StateKind, LaunchSuspension{
				Reason:   SuspensionDecision,
				Question: "The route was accepted but its route ticket could not be enqueued; inspect the queue.",
				Finding:  err.Error(),
			})
		}
	case outcome.Refusal != "":
		reason := strings.TrimSpace(outcome.Reason)
		if reason == "" {
			reason = "the route planner refused the request"
		}
		s.queue.MarkSuspended(entry.Ticket, 0, entry.State, entry.StateKind, LaunchSuspension{
			Reason:      SuspensionDecision,
			Question:    "The route planner refused the request; inspect the refusal before a new attempt.",
			Finding:     reason,
			DecisionRef: entry.LogPath,
		})
	default:
		s.queue.MarkSuspended(entry.Ticket, 0, entry.State, entry.StateKind, LaunchSuspension{
			Reason:  SuspensionFailure,
			Finding: "route authoring exited without a route or refusal: " + planLogTail(entry.LogPath),
		})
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
	snapshot, ok := readWorkflowSnapshot(runDir, entry.Issue, s.queue.storageRoot)
	if !ok {
		// A missing workflow record is not a completion and never marks the
		// ticket done: the exit has no honest outcome, so the ticket suspends.
		s.queue.MarkSuspended(entry.Ticket, 0, entry.State, entry.StateKind, LaunchSuspension{
			Reason:  SuspensionFailure,
			Finding: fmt.Sprintf("Hartebeest exited without a readable workflow record for run %s", runDir),
		})
		return
	}
	if snapshot.DecodeError != "" {
		s.queue.MarkSuspended(entry.Ticket, 0, entry.State, entry.StateKind, LaunchSuspension{
			Reason:  SuspensionFailure,
			Finding: snapshot.DecodeError,
		})
		return
	}
	if !workflowSnapshotBelongsToEntry(entry, snapshot) {
		// A stale record from a superseded route/run is history, not this
		// ticket's suspension.
		s.queue.MarkSuspended(entry.Ticket, 0, entry.State, entry.StateKind, LaunchSuspension{
			Reason:  SuspensionFailure,
			Finding: fmt.Sprintf("Hartebeest exited without a current workflow record for run %s", runDir),
		})
		return
	}
	s.applyWorkflowSnapshot(entry, snapshot, 0, now)
}

// applyWorkflowSnapshot records what the writer's workflow record says. Status
// decides: a record may carry stateKind=terminal while its status is suspended
// (a question refusal at a terminal state), and that ticket stays suspended and
// resumable.
func (s *LaunchScheduler) applyWorkflowSnapshot(entry LaunchEntry, snapshot workflowSnapshot, pid int, now time.Time) {
	if watchdogPreservesSuspension(entry, snapshot) {
		return
	}
	switch snapshot.Status {
	case LaunchStatusRunning:
		if pid == 0 {
			// The process is gone but the record still says running. The writer
			// stopped without publishing a suspension; that is a failure, never
			// a completion.
			s.queue.MarkSuspended(entry.Ticket, 0, snapshot.State, snapshot.StateKind, LaunchSuspension{
				Reason:  SuspensionFailure,
				Finding: fmt.Sprintf("Hartebeest exited while the workflow recorded running at state %s", snapshot.State),
			})
			return
		}
		s.queue.MarkRunning(entry.Ticket, pid, snapshot.State, snapshot.StateKind)
	case LaunchStatusSuspended:
		s.queue.MarkSuspended(entry.Ticket, pid, snapshot.State, snapshot.StateKind, *snapshot.Suspension)
	case LaunchStatusTerminal:
		s.queue.MarkTerminal(entry.Ticket, snapshot.State, snapshot.StateKind, *snapshot.Terminal, now)
	}
}
