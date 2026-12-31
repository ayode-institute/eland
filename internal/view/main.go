// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

// Command oribi reads a registry and reports what it says.
//
// It writes nothing, derives nothing and repairs nothing. The root is a launch
// parameter with no default, because a reader that chooses its own root answers
// questions about a tree nobody asked about.
package view

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/ayode-institute/eland/internal/view/action"
	"github.com/ayode-institute/eland/internal/view/address"
	"github.com/ayode-institute/eland/internal/view/answer"
	"github.com/ayode-institute/eland/internal/view/assistant"
	"github.com/ayode-institute/eland/internal/view/control"
	"github.com/ayode-institute/eland/internal/view/corpus"
	"github.com/ayode-institute/eland/internal/view/decide"
	"github.com/ayode-institute/eland/internal/view/records"
	"github.com/ayode-institute/eland/internal/view/registry"
	"github.com/ayode-institute/eland/internal/view/render"
	"github.com/ayode-institute/eland/internal/view/roles"
	"github.com/ayode-institute/eland/internal/view/tui"
)

// version is stamped at build time by the installer.
var version = "devel"

// Exit codes. A stalled or dead instance is a result rather than a failure, so
// each has its own code instead of being folded into exit 1.
const (
	exitOK            = 0
	exitError         = 1
	exitUsage         = 2
	exitStalled       = 3
	exitDead          = 4
	exitUnmeasured    = 5
	exitIndeterminate = 2
)

func main() {
	if len(os.Args) < 2 {
		usage(os.Stderr)
		os.Exit(exitUsage)
	}
	// A leading flag names a live-view option, so `oribi --mode=tui --root DIR`
	// and `oribi live --mode=tui --root DIR` are the same command. One spelling is
	// not privileged over the other; both resolve to `live`.
	if strings.HasPrefix(os.Args[1], "-") {
		os.Args = append([]string{os.Args[0], "live"}, os.Args[1:]...)
	}
	var err error
	switch os.Args[1] {
	case "live":
		err = liveCommand(os.Args[2:])
	case "show":
		err = showCommand(os.Args[2:])
	case "check":
		err = checkCommand(os.Args[2:])
	case "agents":
		err = agentsCommand(os.Args[2:])
	case "runs":
		err = runsCommand(os.Args[2:])
	case "interventions":
		err = interventionsCommand(os.Args[2:])
	case "questions":
		err = questionsCommand(os.Args[2:])
	case "answer":
		err = answerCommand(os.Args[2:])
	case "corpus":
		err = corpusCommand(os.Args[2:])
	case "version":
		fmt.Printf("oribi %s\n", version)
	case "help", "-h", "--help":
		usage(os.Stdout)
	default:
		fmt.Fprintf(os.Stderr, "oribi: unknown command %q\n\n", os.Args[1])
		usage(os.Stderr)
		os.Exit(exitUsage)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "oribi: %v\n", err)
		os.Exit(exitError)
	}
}

func usage(w *os.File) {
	fmt.Fprint(w, `oribi — read a registry and report what it says

The root is required and is supplied at launch. There is no default, no
discovery and no legacy tree: a retired publication format is refused by name.

Two output modes for the live view:
  --mode=console  one table, one line per live instance, and the refusal text in
                  full (the default)
  --mode=tui      the interactive board: a fixed header band of host metrics and
                  filesystem usage, the live instances below it, and the selected
                  instance's record beside them. Keys: up/down (or k/j), Tab,
                  Page Up/Down, p)ause, r)esume, R refresh, q quit.

A leading flag names a live option, so "oribi --mode=tui --root DIR" and
"oribi live --mode=tui --root DIR" are the same command.

Usage:
  oribi live    --root DIR [--storage-root DIR] [--mode console|tui] [--json]
                                                       what is running now
                                                       tui: [--interval 15s] [--no-color] [--eland URL]
  oribi show    --root DIR [--storage-root DIR] --issue OWNER/REPO#N [--json]
                                                       one issue's leaf
  oribi check   --root DIR [--storage-root DIR] --issue OWNER/REPO#N
                                                       the liveness decision
  oribi agents  --root DIR [--agent NAME] [--json]     the instance index
  oribi runs    --root DIR [--run ID] [--json]         the run index
  oribi interventions --root DIR --issue OWNER/REPO#N [--limit N] [--json]
                                                       what was done to help
  oribi questions --root DIR [--storage-root DIR] [--json]
                                                       escalations, questions and responses
  oribi answer  --root DIR (--ticket N | --issue OWNER/REPO#N)
                [--decision answer|revise|repair|disposition]
                [--answer TEXT] [--outcome OUTCOME] [--authorized-by ACTOR]
                [--reason TEXT] [--decided-at RFC3339] [--eland URL] [--json]
                                                       answer a suspended escalation
                                                       the writer invariants
  oribi version

Storage root:
  --storage-root names the tree holding <project>/<issue>/state/liveness.json
  and supervision.json. It defaults to the parent of a registry root named
  "registry", as in <storage-root>/registry.

Exit codes:
  0  success, or verdict working        (verify: every invariant held)
  2  usage error
  3  verdict stalled
  4  verdict dead
  5  verdict unmeasured: neither a local snapshot nor a legacy row measured the instance
`)
}

func stamp() string { return time.Now().UTC().Format(time.RFC3339Nano) }

// rootFlag registers and returns the required root flag.
func rootFlag(flags *flag.FlagSet) *string {
	return flags.String("root", "", "registry root (required; absolute)")
}

// storageRootFlag registers the storage root. It is optional: when absent the
// registry root's parent is used if the registry is `<storage-root>/registry`.
func storageRootFlag(flags *flag.FlagSet) *string {
	return flags.String("storage-root", "", "storage root holding <project>/<issue>/state (absolute; default: the parent of a registry root named registry)")
}

// openRoot opens the parsed root, refusing an empty value with the reason that
// matters: the root is a launch parameter, not a default.
func openRoot(path, storageRoot string) (*registry.Root, error) {
	if path == "" {
		return nil, fmt.Errorf("%w: --root is required; the registry root is a launch parameter", registry.ErrRoot)
	}
	root, err := registry.Open(path)
	if err != nil {
		return nil, err
	}
	if err := root.SetStorageRoot(storageRoot); err != nil {
		return nil, err
	}
	return root, nil
}

func noArgs(flags *flag.FlagSet) error {
	if flags.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q", flags.Arg(0))
	}
	return nil
}

// conclude reads one leaf's current records and applies the contract.
func conclude(leaf *registry.Leaf) (decide.Decision, error) {
	decision, _, err := concludeLeaf(leaf)
	return decision, err
}

// concludeLeaf is conclude plus the current-record provenance, which `show`
// reports so a reader can tell a local snapshot from a legacy row.
func concludeLeaf(leaf *registry.Leaf) (decide.Decision, registry.Current, error) {
	current, err := leaf.Current()
	if err != nil {
		return decide.Decision{}, current, err
	}
	// Cheapest answer first. The intervention record is read only when it can
	// change the report: a working verdict never depends on it, so the fleet view
	// costs one read per live leaf rather than two. A stalled, dead or unmeasured
	// verdict cannot be stated honestly without it.
	decision, err := decide.Decide(current.Liveness, current.Supervision, decide.InterventionState{})
	if err != nil {
		return decision, current, err
	}
	decision, err = decide.WithLease(decision, current.Lease)
	if err != nil {
		return decide.Decision{}, current, err
	}
	decision.LeaseError = current.LeaseError
	decision.Workflow = current.Workflow
	decision.WorkflowError = current.WorkflowError
	if decision.Verdict == records.VerdictWorking || decision.Verdict == records.VerdictLeasePending {
		// A pending lease is the writer's route status: the intervention record
		// cannot change it, and reading it would be a second opinion.
		return decision, current, nil
	}
	newest, recorded, err := leaf.LastIntervention()
	if err != nil {
		return decide.Decision{}, current, err
	}
	decision, err = decide.Decide(current.Liveness, current.Supervision, decide.InterventionState{Recorded: recorded, Newest: newest})
	if err != nil {
		return decision, current, err
	}
	decision, err = decide.WithLease(decision, current.Lease)
	if err != nil {
		return decide.Decision{}, current, err
	}
	decision.LeaseError = current.LeaseError
	decision.Workflow = current.Workflow
	decision.WorkflowError = current.WorkflowError
	return decision, current, nil
}

func instanceOf(key string, decision decide.Decision) render.Instance {
	instance := render.Instance{
		Key: key, Verdict: string(decision.Verdict), Reason: string(decision.Reason), Refusal: decision.Refusal,
		InterventionVerdict: string(decision.InterventionVerdict),
		Subject:             string(decision.Subject),
		Intervention:        decision.Intervention,
		Lease:               decision.Lease,
		LeaseError:          decision.LeaseError,
		Workflow:            decision.Workflow,
		WorkflowError:       decision.WorkflowError,
	}
	if decision.Workflow != nil {
		instance.WorkflowSource = "snapshot"
	}
	if row := decision.Liveness; row != nil {
		instance.Issue = row.Issue.String()
		instance.Agent = row.Agent
		instance.Step = row.Step
		instance.Instance = row.Instance
		instance.State = string(row.State)
		instance.SessionID = row.SessionID
		instance.Idle = decide.Idleness(row.IdleMs)
		instance.LastProgress = row.LastProgressAt
		since := row.Progress()
		instance.ProgressSeq = since.ProgressSeq
		instance.SinceStart = &since
		instance.LogFailures = row.LogFailures
		if row.Model.Model != "" {
			instance.Model = row.Model.Provider + "/" + row.Model.Model
			if row.Model.Effort != "" {
				instance.Model += " effort=" + row.Model.Effort
			}
		}
		instance.Message = row.Message.String()
	}
	if supervision := decision.Supervision; supervision != nil {
		instance.Process = processOf(supervision)
	}
	return instance
}

// processOf renders the supervisor's row as the process table the pane shows.
// It is shared with the finished indexes, whose rows have no live liveness but
// still carry the last supervision the leaf recorded.
func processOf(supervision *records.Supervision) *render.Process {
	if supervision == nil {
		return nil
	}
	process := &render.Process{
		PID: supervision.PID, RSSBytes: supervision.RSSBytes, CPUTicks: supervision.CPUTicks,
		OpenFiles: supervision.OpenFiles, JournalSeq: supervision.LastJournalSeq,
		JournalAgeMs: supervision.LastJournalAgeMs, Agent: supervision.Agent,
		Step: supervision.Step, Instance: supervision.Instance, Issue: supervision.Issue,
		Run: supervision.Run,
	}
	if supervision.Alive != nil {
		process.Alive = *supervision.Alive
	}
	return process
}

func scanLive(root *registry.Root) (render.Live, map[string]*registry.Leaf, error) {
	links, err := root.LiveLinks()
	if err != nil {
		return render.Live{}, nil, err
	}
	waiting, err := root.WaitingLinks()
	if err != nil {
		return render.Live{}, nil, err
	}
	attention, err := root.AttentionLinks()
	if err != nil {
		return render.Live{}, nil, err
	}
	succeeded, err := root.SucceededLinks()
	if err != nil {
		return render.Live{}, nil, err
	}
	closed, err := root.ClosedLinks()
	if err != nil {
		return render.Live{}, nil, err
	}
	document := render.Live{
		Root: root.Path(), ReadAt: stamp(), Links: len(links), Instances: []render.Instance{},
	}
	pendingLeases, queueErr := root.PendingLeases()
	if queueErr != nil {
		document.QueueError = queueErr.Error()
		document.Instances = append(document.Instances, render.Instance{
			Key: "_pendingLeases", Verdict: string(records.VerdictUnmeasured),
			Reason: "queue-unreadable", Error: queueErr.Error(),
		})
	}
	queueByIssue := map[string]records.PendingLease{}
	queueByKey := map[string]records.PendingLease{}
	for _, entry := range pendingLeases {
		if !entry.Active() || strings.TrimSpace(entry.Issue) == "" {
			continue
		}
		key := issueIdentityKey(entry.Issue)
		if key == "" {
			continue
		}
		if existing, exists := queueByIssue[key]; !exists || entry.Ticket > existing.Ticket {
			queueByIssue[key] = entry
		}
		if parsed, err := address.Parse(entry.Issue); err == nil {
			if leaf, found, err := root.Leaf(parsed); err == nil && found {
				leafKey := filepath.Base(leaf.Path)
				if existing, exists := queueByKey[leafKey]; !exists || entry.Ticket > existing.Ticket {
					queueByKey[leafKey] = entry
				}
			}
		}
	}
	leaves := make(map[string]*registry.Leaf, len(links)+len(waiting)+len(attention)+len(succeeded)+len(closed))
	for _, link := range links {
		if link.Err != nil {
			// A dangling link is a link: it is reported, and its instance is
			// treated as ended rather than omitted.
			document.Instances = append(document.Instances, render.Instance{
				Key: link.Key, Verdict: string(records.VerdictDead), Reason: "dangling-live-link", Error: link.Err.Error(),
			})
			continue
		}
		leaves[link.Key] = link.Leaf
		decision, err := conclude(link.Leaf)
		if err != nil {
			document.Instances = append(document.Instances, render.Instance{
				Key: link.Key, Verdict: string(records.VerdictDead), Reason: "unreadable-leaf", Error: err.Error(),
			})
			continue
		}
		document.Instances = append(document.Instances, instanceOf(link.Key, decision))
	}
	// The suspended and finished indexes are enumeration only: the leaf's
	// version-2 workflow record is the authority for its state, status and
	// outcome. A live claim always wins; then attention before waiting before
	// succeeded before closed, so a stale link cannot mask a more urgent one.
	bucketTracked := map[string]bool{}
	bucketCounted := map[string]bool{}
	for _, bucket := range []struct {
		name  string
		links []registry.Live
	}{
		{registry.AttentionDirectory, attention},
		{registry.WaitingDirectory, waiting},
		{registry.SucceededDirectory, succeeded},
		{registry.ClosedDirectory, closed},
	} {
		for _, link := range bucket.links {
			if _, seen := leaves[link.Key]; seen || link.Err != nil || link.Leaf == nil {
				continue
			}
			leaves[link.Key] = link.Leaf
			instance, counted := workflowBucketInstance(link.Key, bucket.name, link.Leaf, queueFor(queueByKey, link.Key))
			document.Instances = append(document.Instances, instance)
			bucketTracked[link.Key] = true
			bucketCounted[link.Key] = counted
			if !counted {
				document.Stale++
			}
		}
	}
	// Attach the newest active queue row to the live or finished issue it
	// describes. Matching is by canonical IssueID, never by the raw spelling.
	matched := map[string]bool{}
	for index := range document.Instances {
		instance := &document.Instances[index]
		entry, ok := queueByIssue[issueIdentityKey(instance.Issue)]
		if !ok && instance.Issue == "" {
			// A leaf can be live before its liveness row names the issue. The
			// leaf's own key still identifies the queue entry's row, so attach
			// the queue there instead of creating a second row for the leaf.
			entry, ok = queueByKey[instance.Key]
		}
		if !ok {
			continue
		}
		copy := entry
		instance.Queue = &copy
		if instance.Issue == "" {
			instance.Issue = entry.Issue
		}
		matched[issueIdentityKey(entry.Issue)] = true
	}
	// A queued issue with no live or finished row still belongs on the board: it
	// is waiting for a resource, not absent. The synthetic row cites Eland's row
	// and carries no liveness claim.
	for _, entry := range pendingLeases {
		identity := issueIdentityKey(entry.Issue)
		if matched[identity] || identity == "" {
			continue
		}
		if !entry.Active() {
			continue
		}
		rowKey := fmt.Sprintf("queue-%d", entry.Ticket)
		if parsed, err := address.Parse(entry.Issue); err == nil {
			if leaf, found, err := root.Leaf(parsed); err == nil && found {
				rowKey = filepath.Base(leaf.Path)
				leaves[rowKey] = leaf
			}
		}
		duplicateKey := false
		for _, instance := range document.Instances {
			if instance.Key == rowKey {
				duplicateKey = true
				break
			}
		}
		if duplicateKey {
			continue
		}
		copy := entry
		document.Instances = append(document.Instances, render.Instance{
			Key: rowKey, Issue: entry.Issue, Verdict: string(records.VerdictUnmeasured),
			State: entry.State, Idle: "-",
			Reason:         fmt.Sprintf("queue ticket %d · %s", entry.Ticket, entry.Status),
			Queue:          &copy,
			Workflow:       workflowFromPendingLease(entry),
			WorkflowSource: "queue",
		})
		// A queued issue owns exactly one synthetic row.
		matched[identity] = true
	}
	attachCurrentAttempts(document.Instances, leaves)
	for index := range document.Instances {
		instance := &document.Instances[index]
		if !bucketTracked[instance.Key] || !bucketCounted[instance.Key] {
			continue
		}
		applyBucketWorkflow(instance)
		switch instance.Verdict {
		case render.SuspendedVerdict:
			document.Suspended++
			document.Attention++
			if instance.Workflow != nil && instance.Workflow.Suspension != nil &&
				suspensionIsWaiting(instance.Workflow.Suspension.Reason) {
				document.Attention--
				document.Waiting++
			}
		case render.SucceededVerdict:
			document.Succeeded++
		case render.ClosedVerdict:
			document.Closed++
		}
	}
	attachIssueMetadata(document.Instances, leaves)
	attachControls(document.Instances, leaves)
	return document, leaves, nil
}

// attachIssueMetadata fills each row's issue title and description from the
// leaf's `@issue` metadata collection. An unreadable row is reported on the
// instance and leaves the metadata empty.
func attachIssueMetadata(instances []render.Instance, leaves map[string]*registry.Leaf) {
	for index := range instances {
		instance := &instances[index]
		leaf := leaves[instance.Key]
		if leaf == nil {
			continue
		}
		issue, err := leaf.CurrentIssue()
		if err != nil {
			instance.IssueError = err.Error()
			continue
		}
		if issue != nil {
			instance.Title = issue.Title
			instance.Description = issue.Description
		}
	}
}

// attachControls reads each instance's newest Sassaby @control row. The flat
// audit log is not read: @control is the authoritative current control state.
func attachControls(instances []render.Instance, leaves map[string]*registry.Leaf) {
	for index := range instances {
		instance := &instances[index]
		leaf := leaves[instance.Key]
		if leaf == nil {
			continue
		}
		name := controlInstance(*instance)
		if name == "" {
			continue
		}
		control, err := leaf.LatestControl(name)
		if err != nil {
			instance.ControlError = err.Error()
			continue
		}
		instance.Control = control
	}
}

// controlInstance names the instance whose @control row describes this row:
// the liveness instance first, then the supervisor's process instance, then
// the workflow record's instance.
func controlInstance(instance render.Instance) string {
	if instance.Instance != "" {
		return instance.Instance
	}
	if instance.Process != nil && instance.Process.Instance != "" {
		return instance.Process.Instance
	}
	if instance.Workflow != nil {
		return instance.Workflow.Instance
	}
	return ""
}

// controlStateOf is the current Sassaby @control state, or "" when the leaf has
// no row for this instance.
func controlStateOf(instance render.Instance) string {
	if instance.Control == nil {
		return ""
	}
	return string(instance.Control.State)
}

// controlStateText returns the full description for an active control state
// when it describes the running execution. Queued, suspended, terminal and
// dead route states keep their own state phrase.
func controlStateText(instance render.Instance) string {
	status := workflowStatusOf(instance)
	if status == "" {
		status = queueStatusOf(instance)
	}
	switch status {
	case "running":
		if instance.Verdict == "dead" || instance.Verdict == "failed" {
			return ""
		}
	case "":
		switch instance.Verdict {
		case "", "working", "stalled":
		default:
			return ""
		}
	default:
		return ""
	}
	return render.ControlPhrase(controlStateOf(instance))
}

// workflowBucketInstance renders one leaf enumerated from a suspended or
// finished index. The bucket is enumeration, not classification: the recorded
// status decides whether the route is suspended or terminal, and a terminal
// status requires the terminal object. A bucket that disagrees with the record
// is reported, never obeyed. counted is false when the record is absent,
// unreadable or still running, so the caller counts the row as stale.
func workflowBucketInstance(key, bucket string, leaf *registry.Leaf, queue *records.PendingLease) (render.Instance, bool) {
	instance := render.Instance{
		Key: key, Verdict: string(records.VerdictUnmeasured), Idle: "-",
	}
	current, err := leaf.Current()
	if err != nil {
		instance.Reason = "unreadable-workflow"
		instance.WorkflowError = err.Error()
		return instance, false
	}
	workflow := current.Workflow
	source := "snapshot"
	if workflow == nil && queue != nil {
		workflow = workflowFromPendingLease(*queue)
		source = "queue"
	}
	if workflow == nil {
		// The projection is the current ticket even when the workflow snapshot
		// is absent. It is the only other version-2 writer record for the leaf.
		attempt, attemptErr := leaf.CurrentAttempt()
		if attemptErr == nil && attempt != nil {
			workflow = workflowFromAttempt(*attempt)
			source = "attempt"
		} else if attemptErr != nil {
			instance.WorkflowError = attemptErr.Error()
		}
	}
	if workflow == nil {
		instance.Reason = "workflow-not-recorded"
		if current.WorkflowError != "" {
			instance.WorkflowError = current.WorkflowError
		} else if instance.WorkflowError == "" {
			instance.WorkflowError = "no version-2 workflow record for " + bucket
		}
		return instance, false
	}
	instance.Workflow = workflow
	instance.WorkflowSource = source
	instance.Issue = workflow.Issue
	instance.State = workflow.State
	instance.Step = workflow.Step
	instance.Instance = workflow.Instance
	instance.LastProgress = workflow.TS
	if current.Supervision != nil {
		instance.Process = processOf(current.Supervision)
		instance.Agent = current.Supervision.Agent
	}
	instance.Lease = current.Lease
	instance.LeaseError = current.LeaseError
	if expected := workflowBucket(workflow); expected != "" && expected != bucket {
		instance.WorkflowError = "linked in " + bucket + " but the workflow is " + expected
	}
	switch workflow.Status {
	case records.StatusSuspended:
		instance.Verdict = render.SuspendedVerdict
		instance.Reason = records.SuspensionSummary(workflow.Suspension)
		return instance, true
	case records.StatusTerminal:
		if workflow.Terminal == nil {
			// validateExecution refuses this at decode, so a nil terminal here is
			// a hand-built record, not a writer's row.
			instance.Reason = "terminal-without-completion"
			return instance, false
		}
		instance.Reason = workflow.Terminal.Reason
		if instance.Reason == "" {
			instance.Reason = string(workflow.Terminal.Outcome)
		}
		if workflow.Terminal.Delivered {
			instance.Verdict = render.SucceededVerdict
		} else {
			instance.Verdict = render.ClosedVerdict
		}
		return instance, true
	case records.StatusRunning:
		instance.Reason = "stale-finished-link"
		instance.WorkflowError = "the workflow is running but the leaf is linked in " + bucket
		return instance, false
	case records.StatusQueued:
		instance.Reason = "queued-in-finished-index"
		instance.WorkflowError = "the ticket is queued but the leaf is linked in " + bucket
		return instance, false
	}
	instance.Reason = "unrecognized-status"
	return instance, false
}

// applyBucketWorkflow updates a bucket-enumerated instance's display verdict and
// reason from the canonical current workflow after queue/attempt resolution.
func applyBucketWorkflow(instance *render.Instance) {
	workflow := instance.Workflow
	if workflow == nil {
		return
	}
	instance.State = workflow.State
	instance.Step = workflow.Step
	instance.Instance = workflow.Instance
	instance.LastProgress = workflow.TS
	switch workflow.Status {
	case records.StatusSuspended:
		instance.Verdict = render.SuspendedVerdict
		instance.Reason = records.SuspensionSummary(workflow.Suspension)
	case records.StatusTerminal:
		if workflow.Terminal == nil {
			return
		}
		instance.Reason = workflow.Terminal.Reason
		if instance.Reason == "" {
			instance.Reason = string(workflow.Terminal.Outcome)
		}
		if workflow.Terminal.Delivered {
			instance.Verdict = render.SucceededVerdict
		} else {
			instance.Verdict = render.ClosedVerdict
		}
	}
}

// queueFor returns the active queue row keyed to a leaf, or nil.
func queueFor(rows map[string]records.PendingLease, key string) *records.PendingLease {
	entry, ok := rows[key]
	if !ok {
		return nil
	}
	return &entry
}

// workflowBucket names the index a workflow record belongs in, or "" when the
// record does not classify. It implements the bucket contract so a disagreement
// can be reported.
func workflowBucket(workflow *records.Workflow) string {
	if workflow == nil {
		return ""
	}
	switch workflow.Status {
	case records.StatusSuspended:
		if workflow.Suspension != nil && suspensionIsWaiting(workflow.Suspension.Reason) {
			return registry.WaitingDirectory
		}
		return registry.AttentionDirectory
	case records.StatusTerminal:
		if workflow.Terminal != nil && workflow.Terminal.Delivered {
			return registry.SucceededDirectory
		}
		return registry.ClosedDirectory
	case records.StatusRunning:
		return registry.LiveDirectory
	}
	return ""
}

// suspensionIsWaiting reports whether a suspension is a lease or dependency
// wait. Those live in `_waiting`; every other reason needs attention.
func suspensionIsWaiting(reason records.SuspensionReason) bool {
	return reason == records.ReasonLease || reason == records.ReasonDependency
}

// attachCurrentAttempts resolves Eland's current-attempt projection against each
// instance's workflow record. Both are writer records; the newest one wins, so a
// stale `@state` or `state/workflow.json` from the previous attempt cannot mask a
// ticket admitted after it. The leaf's `@state` is still shown as the last
// completed step in its own fields.
func attachCurrentAttempts(instances []render.Instance, leaves map[string]*registry.Leaf) {
	for index := range instances {
		instance := &instances[index]
		if instance.Issue == "" && instance.Queue != nil {
			instance.Issue = instance.Queue.Issue
		}
		var snapshot *records.Workflow
		if instance.WorkflowSource == "snapshot" || (instance.Workflow != nil && instance.WorkflowSource == "") {
			snapshot = instance.Workflow
		}
		leaf := leaves[instance.Key]
		if leaf == nil {
			state := resolveCurrentState(snapshot, instance.Queue, nil)
			instance.Workflow = state.Workflow
			instance.WorkflowSource = state.Source
			instance.PreviousWorkflow = state.PreviousWorkflow
			instance.PreviousWorkflowSource = state.PreviousSource
			continue
		}
		resolved := resolveLeafCurrent(leaf, instance.Issue, snapshot, instance.Queue)
		instance.Attempt = resolved.Attempt
		if resolved.AttemptError != "" {
			instance.AttemptError = resolved.AttemptError
		}
		instance.Workflow = resolved.State.Workflow
		instance.WorkflowSource = resolved.State.Source
		instance.PreviousWorkflow = resolved.State.PreviousWorkflow
		instance.PreviousWorkflowSource = resolved.State.PreviousSource
		if resolved.State.PreviousWorkflow != nil {
			applyBucketWorkflow(instance)
		}
	}
}

// workflowFromAttempt renders the projection as the workflow record the rest of
// the reader understands. The ticket stays on Instance.Attempt.
func workflowFromAttempt(attempt records.Attempt) *records.Workflow {
	return &records.Workflow{
		V: attempt.Version, TS: attempt.TS, Issue: attempt.Issue,
		State: attempt.State, StateKind: attempt.StateKind, Status: attempt.Status,
		Suspension: attempt.Suspension, Terminal: attempt.Terminal,
	}
}

// workflowFromPendingLease maps Eland's version-2 queue row to the same
// writer-read workflow record. The queue row is a writer record; it is not
// inferred from the leaf or from Kudu.
func workflowFromPendingLease(entry records.PendingLease) *records.Workflow {
	ts := strings.TrimSpace(entry.UpdatedAt)
	if ts == "" {
		ts = entry.RequestedAt
	}
	return &records.Workflow{
		V: entry.Version, TS: ts, Issue: entry.Issue,
		State: entry.State, StateKind: entry.StateKind, Status: entry.Status,
		Suspension: entry.Suspension, Terminal: entry.Terminal,
	}
}

func liveCommand(args []string) error {
	flags := flag.NewFlagSet("live", flag.ExitOnError)
	rootPath := rootFlag(flags)
	storageRoot := storageRootFlag(flags)
	jsonFlag := flags.Bool("json", false, "print a JSON document")
	mode := flags.String("mode", "console", "output mode: console or tui")
	interval := flags.Duration("interval", 15*time.Second, "tui: registry refresh interval")
	noColour := flags.Bool("no-color", false, "tui: disable terminal colour")
	printFrame := flags.Bool("print-frame", false, "tui: print one frame at 160x30 and exit (for review and CI)")
	elandURL := flags.String("eland", "http://127.0.0.1:18090/mcp", "Eland MCP endpoint used by the interactive answer prompt; loopback only")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if err := noArgs(flags); err != nil {
		return err
	}
	switch *mode {
	case "console", "tui":
	default:
		return fmt.Errorf("unknown --mode %q: use console or tui", *mode)
	}
	root, err := openRoot(*rootPath, *storageRoot)
	if err != nil {
		return err
	}
	if *mode == "tui" {
		if *jsonFlag {
			return errors.New("--json is a console option")
		}
		if *printFrame {
			return printOneFrame(root, *noColour)
		}
		return runTUI(root, *interval, *noColour, *elandURL)
	}
	store := transitionStorePath(root)
	memory := loadTransitions(store, transitionWindow, time.Now().UTC())
	state := memory.apply(readLive(root), time.Now().UTC())
	if state.err != nil {
		return state.err
	}
	memory.save(store)
	document := state.document
	if *jsonFlag {
		return render.WriteJSON(os.Stdout, document)
	}
	render.WriteLive(os.Stdout, document)
	return nil
}

// printOneFrame renders a single frame outside a terminal, so the layout can be
// reviewed and diffed without an interactive session.
func printOneFrame(root *registry.Root, noColour bool) error {
	model := &tui.Model{Root: root.Path()}
	state := readLive(root)
	model.Analyse = func(key string) []tui.AnalysisLine {
		instance, _ := state.instances[key]
		return analyseIssue(state.leaves[key], key, instance.Issue, instance)
	}
	model.GraphFor = func(key string, width int, now time.Time) []tui.AnalysisLine {
		instance, _ := state.instances[key]
		return graphIssue(state.leaves[key], instance, width, now)
	}
	model.MCPFor = func(key, step string) []string {
		return declaredForLeaf(state.leaves[key], step)
	}
	model.Rows, model.ReadAt = state.rowsOf(), time.Now().UTC()
	model.Questions = state.questionsOf()
	if state.err != nil {
		model.Err = state.err.Error()
	} else if len(model.Rows) > 0 {
		model.Records = state.recordsOf(model.Rows[0].Key)
		model.LogNames = model.Records.Collections
		if len(model.LogNames) > 0 {
			model.LogName = model.LogNames[0]
			model.Log = state.logsOf(model.Rows[0].Key, model.LogName)
		}
	}
	fmt.Println(model.Frame(160, 30, !noColour))
	return nil
}

// runTUI hands the live view to the terminal, refreshing it on the interval.
func runTUI(root *registry.Root, interval time.Duration, noColour bool, elandURL string) error {
	current := liveState{}
	model := &tui.Model{Root: root.Path()}
	assistantClient, err := assistant.NewManager(elandURL)
	if err != nil {
		return err
	}
	model.AssistantPort = assistantClient
	defer assistantClient.Close()
	model.Analyse = func(key string) []tui.AnalysisLine {
		instance, _ := current.instances[key]
		return analyseIssue(current.leaves[key], key, instance.Issue, instance)
	}
	model.GraphFor = func(key string, width int, now time.Time) []tui.AnalysisLine {
		instance, _ := current.instances[key]
		return graphIssue(current.leaves[key], instance, width, now)
	}
	model.MCPFor = func(key, step string) []string {
		return declaredForLeaf(current.leaves[key], step)
	}
	// The board displays the escalation and submits the answer; Eland validates
	// the correlation, writes the decision and requeues the ticket.
	client, err := answer.New(elandURL)
	if err != nil {
		return err
	}
	model.Answer = func(request tui.AnswerRequest) (string, error) {
		result, err := client.Answer(context.Background(), answer.Request{
			Ticket: request.Ticket, Decision: "answer", Answer: request.Answer,
			CorrelationID: request.CorrelationID,
		})
		if err != nil {
			return "", err
		}
		return result.Summary, nil
	}
	actionClient, err := action.New(elandURL)
	if err != nil {
		return err
	}
	actor := "human:" + os.Getenv("USER")
	if strings.TrimSpace(os.Getenv("USER")) == "" {
		actor = "human:operator"
	}
	model.Actor = actor
	model.Decide = func(request tui.DecisionRequest) (string, error) {
		result, err := actionClient.Decide(context.Background(), action.Request{
			Ticket: request.Ticket, Action: request.Action,
			AuthorizedBy: request.AuthorizedBy, Reason: request.Reason,
			Outcome: request.Outcome, Instructions: request.Instructions,
		})
		if err != nil {
			return "", err
		}
		return result.Summary, nil
	}
	controlClient, err := control.New(elandURL)
	if err != nil {
		return err
	}
	model.Control = func(request tui.ControlRequest) (string, error) {
		target := control.Request{LiveKey: request.LiveKey, Instance: request.Instance}
		var result control.Result
		var err error
		if request.Action == "pause" {
			result, err = controlClient.Pause(context.Background(), target)
		} else {
			result, err = controlClient.Resume(context.Background(), target)
		}
		if err != nil {
			return "", err
		}
		return result.Summary, nil
	}
	store := transitionStorePath(root)
	transitions := loadTransitions(store, transitionWindow, time.Now().UTC())
	// A removed terminal link is an acknowledgement, not a disappearing live
	// step: drop the transition memory too so the row does not come back as
	// "transitioning" for the rest of the window.
	model.Remove = func(link, key string) error {
		var err error
		switch link {
		case registry.SucceededDirectory:
			err = root.RemoveSucceeded(key)
		case registry.ClosedDirectory:
			err = root.RemoveClosed(key)
		default:
			return fmt.Errorf("remove: unknown terminal index %q", link)
		}
		if err != nil {
			return err
		}
		delete(transitions.last, key)
		transitions.save(store)
		return nil
	}
	refresh := func() ([]tui.Row, time.Time, string) {
		current = transitions.apply(readLive(root), time.Now().UTC())
		transitions.save(store)
		readAt := time.Now().UTC()
		if current.err != nil {
			// The previous rows are kept: an unreadable registry is not an empty
			// fleet, and the title marks the view stale.
			return nil, readAt, current.err.Error()
		}
		return current.rowsOf(), readAt, ""
	}
	return tui.Run(model, refresh, recordsFunc(&current), logsFunc(&current), statsFunc(&current), journalFunc(&current), func() []tui.Question {
		return current.questionsOf()
	}, func() []tui.Question {
		return current.questionHistory(root.StorageRoot())
	}, interval, noColour)
}

// liveState is one read of the live view: the concluded rows, and the leaves and
// instances they came from, so the selected row's record can be read without
// reading every leaf.
type liveState struct {
	document  render.Live
	leaves    map[string]*registry.Leaf
	instances map[string]render.Instance
	err       error
}

// readLive reads every live link and concludes about it.
//
// It reads only what the board shows: the liveness row, the supervisor row, and —
// for a leaf whose verdict is not working — the intervention collection. A leaf
// whose verdict is working never pays for the rest.
func readLive(root *registry.Root) liveState {
	document, leaves, err := scanLive(root)
	state := liveState{document: document, leaves: leaves, err: err, instances: map[string]render.Instance{}}
	for _, instance := range document.Instances {
		state.instances[instance.Key] = instance
	}
	return state
}

// processIssue is the issue the run's process row recorded, when the live row
// does not name one itself.
func processIssue(instance render.Instance) string {
	if instance.Process == nil {
		return ""
	}
	return instance.Process.Issue
}

// stepOf is the step the job's newest instance served: the liveness row's step,
// or the supervisor's when the liveness row recorded none. It is the same first
// field the record's history row shows.
func stepOf(instance render.Instance) string {
	if instance.Step != "" {
		return instance.Step
	}
	if instance.Process != nil {
		return instance.Process.Step
	}
	return ""
}

// rowsOf renders the job rows.
//
// Each row carries the use its own log measured, so the board answers what an
// instance has spent without opening its record. The read is the same one the
// history block uses; a row whose leaf or journal cannot be read shows dashes,
// never zeros, because an unreadable log is not an idle one.
// workflowText renders the version-2 execution status the board shows: the
// current state while running, `suspended <elapsed>` while suspended, and
// `<state> <outcome>` when terminal. Elapsed time is display-only.
func workflowText(instance render.Instance) string {
	return render.DisplayWorkflow(instance.Workflow, time.Now())
}

// workflowStatusOf names the recorded execution status, or "" when the writer
// recorded no workflow. The board uses it for the glyph, never the state name.
func workflowStatusOf(instance render.Instance) string {
	if instance.Workflow == nil {
		return ""
	}
	return string(instance.Workflow.Status)
}

// outcomeOf names the terminal outcome, or "" for a route that is not terminal.
func stateKindOf(instance render.Instance) string {
	if instance.Workflow == nil {
		return ""
	}
	return string(instance.Workflow.StateKind)
}

func queueKindOf(instance render.Instance) string {
	if instance.Queue == nil {
		return ""
	}
	return instance.Queue.Kind
}

func queueStatusOf(instance render.Instance) string {
	if instance.Queue == nil {
		return ""
	}
	return string(instance.Queue.Status)
}

func outcomeOf(instance render.Instance) string {
	if instance.Workflow == nil || instance.Workflow.Terminal == nil {
		return ""
	}
	return string(instance.Workflow.Terminal.Outcome)
}

// instanceSuspensionReason is the writer-recorded suspension reason on the
// current workflow, queue or attempt record.
func instanceSuspensionReason(instance render.Instance) string {
	if instance.Workflow != nil && instance.Workflow.Suspension != nil {
		return string(instance.Workflow.Suspension.Reason)
	}
	return ""
}

func (s liveState) rowsOf() []tui.Row {
	rows := make([]tui.Row, 0, len(s.document.Instances))
	for _, instance := range s.document.Instances {
		leaf := s.leaves[instance.Key]
		routeProgress, routeProgressCounts, routeProgressAgents := routeProgress(leaf, instance)
		row := tui.Row{
			Key: instance.Key, Issue: instance.Issue,
			Title: instance.Title, Description: instance.Description,
			Verdict:          instance.Verdict,
			Workflow:         workflowText(instance),
			WorkflowStatus:   workflowStatusOf(instance),
			SuspensionReason: instanceSuspensionReason(instance),
			ControlState:     controlStateOf(instance),
			StateKind:        stateKindOf(instance),
			Kind:             queueKindOf(instance),
			QueueStatus:      queueStatusOf(instance),
			Outcome:          outcomeOf(instance),
			Idle:             instance.Idle, Step: stepOf(instance),
			Instance:            instance.Instance,
			RouteProgress:       routeProgress,
			RouteProgressCounts: routeProgressCounts,
			RouteProgressAgents: routeProgressAgents,
		}
		if instance.Queue != nil && instance.Queue.Ticket > 0 {
			if escalation, reference, escalationErr := escalationFor(instance.Workflow); escalationErr == nil && escalation != nil {
				row.Escalation = &tui.Escalation{
					Ticket: instance.Queue.Ticket, CorrelationID: escalation.CorrelationID,
					Owner: escalation.Owner, Question: escalation.Question,
					Reason: escalation.Reason, Reference: reference,
				}
			}
		}
		if leaf != nil {
			if measured, err := leaf.UsageStat(); err == nil {
				running := measured.Running && (instance.Verdict == "working" || instance.Verdict == "stalled")
				row.Usage = &tui.JobUsage{
					TotalTokens:   measured.InputTokens + measured.OutputTokens,
					ToolCalls:     measured.ToolCalls,
					Agents:        measured.Agents,
					Wall:          measured.Wall,
					WallAt:        measured.WallAt,
					Running:       running,
					CostUSD:       measured.CostUSD,
					CostEstimated: measured.CostEstimated,
				}
			}
		}
		rows = append(rows, row)
	}
	sort.Slice(rows, func(left, right int) bool {
		leftClosed, rightClosed := rows[left].Completed(), rows[right].Completed()
		if leftClosed != rightClosed {
			return !leftClosed
		}
		return rows[left].Key < rows[right].Key
	})
	return rows
}

// logsFunc binds the log reader to the state a refresh replaces, for the same
// reason recordsFunc exists: a method value would capture a copy.
func logsFunc(current *liveState) tui.Logs {
	return func(key, collection string) []string { return current.logsOf(key, collection) }
}

// statsFunc binds the per-instance metric read to the state a refresh replaces.
func statsFunc(current *liveState) tui.Stats {
	return func(key, instance string) tui.HistoryStat {
		leaf := current.leaves[key]
		if leaf == nil {
			return tui.HistoryStat{Err: "the leaf is no longer selected"}
		}
		stat, err := leaf.HistoryStat(instance)
		if err != nil {
			return tui.HistoryStat{Err: err.Error()}
		}
		return tui.HistoryStat{
			Start: stat.Start, End: stat.End, Running: stat.Running, Wall: stat.Wall,
			CostUSD: stat.CostUSD, CostEstimated: stat.CostEstimated,
			InputTokens: stat.InputTokens, CachedTokens: stat.CachedTokens,
			OutputTokens: stat.OutputTokens, ReasoningTokens: stat.ReasoningTokens,
			ToolCalls: stat.ToolCalls,
		}
	}
}

// journalFunc binds the raw journal reader to the state a refresh replaces.
func journalFunc(current *liveState) tui.Journal {
	return func(key, instance, callID string) []string {
		return current.journalOf(key, instance, callID)
	}
}

// recordsFunc binds the record reader to the state a refresh replaces.
//
// A method value will not do: x.M evaluates and saves its receiver, so
// `current.recordsOf` bound before the first read would answer from the zero state
// for the life of the view and the pane would stay empty. A closure reads the
// variable at call time.
func recordsFunc(current *liveState) tui.Details {
	return func(key string) tui.Record { return current.recordsOf(key) }
}

// logLimit bounds how many rows of each collection the log pane reads.
const logLimit = 40

// journalOf reads the journal entry for one tool call of the selected job.
func (s liveState) journalOf(key, instance, callID string) []string {
	leaf := s.leaves[key]
	if leaf == nil {
		return nil
	}
	lines, err := leaf.JournalEntry(instance, callID)
	if err != nil {
		return []string{"journal unreadable: " + err.Error()}
	}
	return lines
}

// logsOf reads one collection of the selected job.
func (s liveState) logsOf(key, collection string) []string {
	leaf := s.leaves[key]
	if leaf == nil {
		return nil
	}
	// An MCP node names a server of one history instance, not a collection: the
	// pane states what the step launched and what the process is doing now.
	if strings.HasPrefix(collection, "mcp/") {
		return s.mcpDetail(leaf, collection)
	}
	lines, err := leaf.Log(collection, logLimit)
	if err != nil {
		return []string{"log unreadable: " + err.Error()}
	}
	return lines
}

// mcpDetail states one MCP server of a history instance: what the step declared
// and launched, and the statistics that show whether the process is doing
// anything now. The node is built by name, so the pane can reach a server of a
// step that is no longer running without reading its journal.
func (s liveState) mcpDetail(leaf *registry.Leaf, name string) []string {
	parts := strings.SplitN(strings.TrimPrefix(name, "mcp/"), "/", 2)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return []string{"mcp unreadable: " + name + " names no instance and server"}
	}
	instance, server := parts[0], parts[1]
	spans, _, err := leaf.Sessions(0)
	if err != nil {
		return []string{"mcp unreadable: " + err.Error()}
	}
	var span *registry.SessionSpan
	for index := range spans {
		if spans[index].Instance == instance {
			span = &spans[index]
			break
		}
	}
	if span == nil {
		return []string{"mcp unreadable: " + instance + " is not a history instance"}
	}
	if span.Storage == nil || span.Storage.RunDir == "" {
		return []string{"mcp unreadable: the history row records no run directory"}
	}
	runDir := span.Storage.RunDir
	declared, known := declaredServers(runDir, span.Step)
	launched := launchedServers(runDir, span.Step)[server]
	lines := []string{
		"mcp       " + server,
		"step      " + valueOr(span.Step),
		"instance  " + instance,
	}
	mentioned := false
	for _, candidate := range declared {
		if candidate == server {
			mentioned = true
		}
	}
	switch {
	case mentioned:
		lines = append(lines, "declared  yes — the route names it for "+stateOf(span.Step))
	case known:
		lines = append(lines, "declared  no — the route names "+valueOr(strings.Join(declared, ", ")))
	default:
		lines = append(lines, "declared  unknown — the route was not read")
	}
	if launched == nil {
		lines = append(lines, "launched  no — the step recorded no process")
		return lines
	}
	lines = append(lines, "launched  yes")
	if launched.Commit != "" {
		lines = append(lines, "commit    "+launched.Commit)
	}
	lines = append(lines, fmt.Sprintf("pid       %d", launched.PID))
	stats, alive := processUsage(launched.PID)
	if !alive {
		lines = append(lines, "process   gone — the process is no longer running")
	} else {
		lines = append(lines, "process   "+serverStatsText(launched.PID, stats))
	}
	// The server's own output is captured while it runs: that is the log this
	// node exists to show, and the summary above is only its cover.
	output := serverOutput(runDir, span.Step, instance, server, serverOutputLines)
	if len(output) == 0 {
		return append(lines, "", "output    (nothing captured)")
	}
	lines = append(lines, "", "── output ──")
	return append(lines, output...)
}

// recordsOf renders the selected job's whole record: the producers' records in
// the pane's order, gateway status first. Only the selected row is ever asked
// for.
func (s liveState) recordsOf(key string) tui.Record {
	if key == "" {
		return tui.Record{}
	}
	instance, known := s.instances[key]
	if !known {
		return tui.Record{}
	}
	leaf := s.leaves[key]
	if leaf == nil {
		// The leaf is absent, but the row still carries what its own instance
		// recorded: the issue it serves, its session identity, and the gateway's
		// status. A read that failed is reported first, with its reason.
		whole := gatewayRecord(instance)
		whole = append(whole, hartebeestRecord(nil, instance)...)
		whole = append(whole, klipspringerRecord(nil, instance)...)
		if instance.Error != "" {
			whole = append([]string{"unreadable: " + instance.Error}, whole...)
		}
		return tui.Record{Whole: whole, Workflow: render.WorkflowLines(instance.Workflow, time.Now())}
	}
	spans, spanTotal, spanErr := leaf.Sessions(0)
	hartebeest := hartebeestRecord(leaf, instance)
	klipspringer := klipspringerRecordFrom(leaf, instance, spans, spanTotal, spanErr)
	blesbok := blesbokRecord(leaf, instance)
	collections, _ := leaf.Collections()
	// The local snapshots live outside the registry but are part of the leaf's
	// current record, so the log strip exposes them beside the collections when
	// the storage root resolves.
	collections = append(collections, leaf.LocalLogNames()...)
	// Every past instance carries its own log. They are not strip entries: the
	// history row selects its instance's log, and the pane's title names it.
	historyLogs := []string{}
	for _, span := range spans {
		if span.Instance == "" {
			continue
		}
		// The archivist writes a report, not a tool log: its history line
		// selects that instance's archive record, the step evidence the
		// leaf's @state row names.
		if span.Agent == "archivist" {
			historyLogs = append(historyLogs, "history/"+span.Instance+".md")
			continue
		}
		if span.Storage != nil {
			historyLogs = append(historyLogs, "history/"+span.Instance+".log")
		}
	}
	// The whole record leads with the gateway's verdict and state, then the route
	// and session identity, and ends with the instance history that Klipspringer
	// carries. A complete history can be long; the status the operator acts on
	// must not be pushed off the pane by it.
	arbiter := arbiterLines(leaf, instance, 5)
	whole := make([]string, 0, len(blesbok)+len(hartebeest)+len(arbiter)+len(klipspringer))
	workflow := render.WorkflowLines(instance.Workflow, time.Now())
	if instance.WorkflowError != "" {
		workflow = append(workflow, "workflow   refused: "+instance.WorkflowError)
	}
	if instance.PreviousWorkflow != nil {
		previous := render.WorkflowLines(instance.PreviousWorkflow, time.Now())
		if len(previous) > 0 {
			previous[0] = "superseded " + strings.TrimPrefix(previous[0], "workflow   ")
		}
		workflow = append(workflow, previous...)
	}
	whole = append(whole, blesbok...)
	whole = append(whole, hartebeest...)
	whole = append(whole, arbiter...)
	whole = append(whole, klipspringer...)
	suspension := ""
	if instance.Verdict == render.SuspendedVerdict {
		suspension = suspensionExplanation(instance)
	}
	history := []tui.HistoryEntry{}
	if spanErr == nil {
		for _, span := range spans {
			history = append(history, tui.HistoryEntry{Step: span.Step, Agent: span.Agent, Instance: span.Instance})
		}
	}
	return tui.Record{Whole: whole, Collections: collections, HistoryLogs: historyLogs, History: history,
		RoleDescriptions: roleDescriptions(leaf), Suspension: suspension,
		Workflow: workflow}
}

// suspensionExplanation states why a route is suspended, from the version-2
// workflow record itself: its display form (including the elapsed time and a
// holding state), the recorded reason, question and finding, and any lease or
// dependency attributes. It never reads a route stop row to reconstruct a cause
// the workflow record already carries, and it never treats age as a decision.
func suspensionExplanation(instance render.Instance) string {
	workflow := instance.Workflow
	if workflow == nil || workflow.Status != records.StatusSuspended || workflow.Suspension == nil {
		if strings.TrimSpace(instance.Reason) == "" {
			return ""
		}
		return fmt.Sprintf("The route is suspended at %s (%s): %s.",
			valueOr(instance.State), valueOr(instance.Agent), instance.Reason)
	}
	suspension := workflow.Suspension
	// The resolved current workflow is the one writer authority. The previous
	// snapshot and queue row cannot introduce a second suspension explanation.
	escalation, _, escalationErr := escalationFor(workflow)
	var note strings.Builder
	fmt.Fprintf(&note, "The route is %s at %s", render.DisplayWorkflow(workflow, time.Now()), valueOr(workflow.State))
	if instance.Agent != "" {
		fmt.Fprintf(&note, " (%s)", instance.Agent)
	}
	fmt.Fprintf(&note, ". Reason: %s.", suspension.Reason)
	question := suspension.Question
	if escalation != nil {
		question = escalation.Question
	}
	if question != "" {
		fmt.Fprintf(&note, " Question: %s.", question)
	}
	if suspension.Finding != "" {
		fmt.Fprintf(&note, " Finding: %s.", suspension.Finding)
	}
	if suspension.DecisionRef != "" {
		fmt.Fprintf(&note, " Decision: %s.", suspension.DecisionRef)
	}
	if escalation != nil {
		fmt.Fprintf(&note, " Escalation correlation %s", escalation.CorrelationID)
		if escalation.Owner != "" {
			fmt.Fprintf(&note, ", owner %s", escalation.Owner)
		}
		note.WriteString(".")
	} else if escalationErr != nil && suspension.DecisionRef != "" {
		fmt.Fprintf(&note, " Escalation record unreadable: %s.", escalationErr)
	}
	if suspension.Lease != nil {
		if len(suspension.Lease.Pending) > 0 {
			fmt.Fprintf(&note, " Pending lease: %s.", strings.Join(suspension.Lease.Pending, ", "))
		}
		if suspension.Lease.HeldBy != "" {
			fmt.Fprintf(&note, " Held by %s.", suspension.Lease.HeldBy)
		}
		if suspension.Lease.ExpiresAt != "" {
			fmt.Fprintf(&note, " Expires %s.", suspension.Lease.ExpiresAt)
		}
	}
	if suspension.Dependency != nil {
		fmt.Fprintf(&note, " Parked on %s; wake when %s.",
			valueOr(suspension.Dependency.DependsOn), valueOr(suspension.Dependency.WakeWhen))
	}
	if escalation != nil && instance.Queue != nil && instance.Queue.Ticket > 0 && instance.Queue.Status == records.StatusSuspended {
		fmt.Fprintf(&note, " Answer with `oribi answer --ticket %d` or press a in the interactive view.", instance.Queue.Ticket)
	} else {
		note.WriteString(" A recorded decision or a new run resumes it; elapsed time never closes the route.")
	}
	return note.String()
}

// escalationFor reads the versioned escalation a human-decision suspension
// points at. It returns nil for a suspension that is not a human decision, and
// the record path when one is named.
func escalationFor(workflow *records.Workflow) (*records.Escalation, string, error) {
	if workflow == nil || workflow.Status != records.StatusSuspended || workflow.Suspension == nil {
		return nil, "", nil
	}
	if workflow.Suspension.Reason != records.ReasonQuestion && workflow.Suspension.Reason != records.ReasonDecision {
		return nil, "", nil
	}
	reference := strings.TrimSpace(workflow.Suspension.DecisionRef)
	if reference == "" {
		return nil, "", nil
	}
	if !filepath.IsAbs(reference) || filepath.Clean(reference) != reference {
		return nil, reference, fmt.Errorf("escalation record %q must be a clean absolute path", reference)
	}
	raw, err := os.ReadFile(reference)
	if err != nil {
		return nil, reference, err
	}
	escalation, err := records.DecodeEscalation(raw)
	if err != nil {
		return nil, reference, err
	}
	return &escalation, reference, nil
}

// roleDescriptions reads the purpose the run's agents configuration records for
// each role.
//
// The run's session names the run directory it wrote, and the planning receipt
// beside it names the configuration the run was planned with. That is the
// configuration whose roles the record names; a leaf that recorded no run, or a
// configuration that cannot be read, carries no purposes rather than invented
// ones. The registry itself does not carry a role's purpose, so this is the one
// reference the description column reads from outside the leaf.
func roleDescriptions(leaf *registry.Leaf) map[string]string {
	if leaf == nil {
		return nil
	}
	session, err := leaf.ReadySession()
	if err != nil || session == nil || session.Storage == nil {
		return nil
	}
	runDir := session.Storage.RunDir
	if runDir == "" {
		runDir = session.Storage.LogDir
	}
	if runDir == "" {
		return nil
	}
	var receipt struct {
		ConfigPath string `json:"configPath"`
	}
	raw, err := os.ReadFile(filepath.Join(runDir, "planning.json"))
	if err != nil || json.Unmarshal(raw, &receipt) != nil || strings.TrimSpace(receipt.ConfigPath) == "" {
		return nil
	}
	purposes, err := roles.Read(receipt.ConfigPath)
	if err != nil {
		return nil
	}
	return purposes
}

// hartebeestRecord is the job as the leaf addresses it, plus the current route
// state when Hartebeest published one.
func hartebeestRecord(leaf *registry.Leaf, instance render.Instance) []string {
	issue := instance.Issue
	if issue == "" {
		issue = processIssue(instance)
	}
	lines := []string{"issue     " + valueOr(issue)}
	if leaf != nil {
		lines = append(lines, "leaf      "+leaf.Rel)
	}
	if leaf != nil {
		if route, err := leaf.LastRouteState(); err != nil {
			lines = append(lines, "route     unreadable: "+err.Error())
		} else if route != nil {
			lines = append(lines, fmt.Sprintf("route     run=%s %s → %s · %s · seq=%d",
				valueOr(route.Run), valueOr(route.From), valueOr(route.To), valueOr(string(route.Outcome)), route.Seq))
			if route.Decision != "" || route.Reason != "" {
				lines = append(lines, "result    "+valueOr(route.Decision)+" "+valueOr(route.Reason))
			}
			if route.Terminal {
				lines = append(lines, "terminal  true")
			}
		}
	}
	if instance.LeaseError != "" {
		lines = append(lines, "lease     refused: "+instance.LeaseError)
	} else if instance.Lease != nil {
		for _, line := range render.LeaseLines(instance.Lease) {
			lines = append(lines, strings.Replace(line, "lease   ", "lease     ", 1))
		}
	}
	if instance.Queue != nil {
		lines = append(lines, "queue     "+render.QueueSummary(instance.Queue, time.Now()))
	}
	if instance.IssueError != "" {
		lines = append(lines, "issue     metadata refused: "+instance.IssueError)
	}
	if instance.AttemptError != "" {
		lines = append(lines, "attempt   refused: "+instance.AttemptError)
	} else if instance.Attempt != nil {
		lines = append(lines, "attempt   "+render.AttemptSummary(instance.Attempt, time.Now()))
	}
	if line := convergenceLine(leaf); line != "" {
		lines = append(lines, line)
	}
	return lines
}

// convergenceLine counts the feature-review rounds in the current run. Two
// rounds are already worth seeing: the work has been reviewed twice, whether
// the second review accepted it or the convergence route took it to disposition.
// The latest decision is included so the reader knows what the second review
// decided.
func convergenceLine(leaf *registry.Leaf) string {
	if leaf == nil {
		return ""
	}
	states, total, err := leaf.RouteStates(50)
	if err != nil || total == 0 {
		return ""
	}
	run := states[0].Run
	rounds := 0
	latest := ""
	for _, row := range states {
		if row.Run != run {
			break
		}
		if row.From == "feature-reviewed" {
			rounds++
			if latest == "" {
				latest = row.Decision
			}
		}
	}
	if rounds < 2 || latest == "approve" {
		return ""
	}
	line := fmt.Sprintf("cycle     %d review rounds", rounds)
	if latest != "" {
		line += " · latest " + latest
	}
	return line
}

// klipspringerRecord is the session: the role it served, the process table, and
// every instance that has worked this issue.
func klipspringerRecord(leaf *registry.Leaf, instance render.Instance) []string {
	var spans []registry.SessionSpan
	var total int
	var err error
	if leaf != nil {
		spans, total, err = leaf.Sessions(0)
	}
	return klipspringerRecordFrom(leaf, instance, spans, total, err)
}

// klipspringerRecordFrom renders the same record from a session read the caller
// already made. History selection needs the instance behind each displayed row,
// so the row text and the hidden key must come from one read.
func klipspringerRecordFrom(leaf *registry.Leaf, instance render.Instance, spans []registry.SessionSpan, total int, sessionsErr error) []string {
	agent := instance.Agent
	process := instance.Process
	if process != nil && agent == "" {
		agent = process.Agent
	}
	step := stepOf(instance)
	lines := []string{
		"role      " + valueOr(agent),
		"step      " + valueOr(step),
	}
	if process == nil {
		// The process table is an optional record; the history below is not. A
		// finished route's last supervision is usually present, but a legacy leaf
		// may have none, and the history must still be readable.
		lines = append(lines, "process   (no @supervision row)")
	} else {
		if process.Instance != "" {
			lines = append(lines, "instance  "+process.Instance)
		}
		lines = append(lines, fmt.Sprintf("pid       %d alive=%t rss=%s cpu=%s openFiles=%d",
			process.PID, process.Alive, records.Mebibytes(process.RSSBytes), records.CPUTime(process.CPUTicks), process.OpenFiles))
		lines = append(lines, fmt.Sprintf("journal   seq=%d age=%s",
			process.JournalSeq, (time.Duration(process.JournalAgeMs)*time.Millisecond).Truncate(time.Second)))
		if instance.SessionID != "" {
			// The runtime Klipspringer launched, named by the session the gateway is
			// speaking to. The registry carries the session, not the runtime version.
			lines = append(lines, "opencode  "+instance.SessionID)
		}
		if process.Run != "" {
			// The supervisor's run key names Klipspringer's raw evidence directory, not
			// an address in this registry: leaves are issue-addressed and runs are not.
			lines = append(lines, "evidence  "+process.Run)
		}
	}
	if leaf != nil {
		switch {
		case sessionsErr != nil:
			lines = append(lines, tui.LogStripMarker, "history   unreadable: "+sessionsErr.Error())
		case total > 0:
			lines = append(lines, tui.LogStripMarker)
			lines = append(lines, historyLines(spans, total, instance, spanServers(leaf, spans))...)
		}
	}
	return lines
}

// historyLines formats every instance that has worked the issue, newest first,
// in aligned columns: step, agent and outcome. The instance id is not repeated
// in the row: the log pane's title names it when the row is selected. The
// section is one record and the reader compares rows, so each field starts at
// the same column on every row and the whole history is present — the pane
// scrolls, it does not truncate.
// historySpan is one aligned history row before the wall column is measured.
type historySpan struct {
	step, agent, instance string // instance selects the row's MCP servers, not a displayed column
	// status is the outcome without the wall: running, no stop row, or
	// stopped <reason>[ exit=N].
	status string
	// wallMs is the recorded wall time, or zero when the span has none.
	wallMs int64
}

func historyLines(spans []registry.SessionSpan, total int, current render.Instance, servers map[string][]string) []string {
	rows := make([]historySpan, 0, len(spans))
	stepWidth, agentWidth := 0, 0
	prefixWidth, hourWidth := 0, 0
	now := time.Now()
	for _, span := range spans {
		row := spanFields(span, current, now)
		rows = append(rows, row)
		stepWidth = max(stepWidth, len(row.step))
		agentWidth = max(agentWidth, len(row.agent))
		if row.wallMs <= 0 {
			continue
		}
		prefixWidth = max(prefixWidth, len(row.status))
		if hours := row.wallMs / 3600000; hours > 0 {
			hourWidth = max(hourWidth, digits(hours))
		}
	}
	lines := []string{fmt.Sprintf("history   %d instance(s), newest first", total)}
	for _, row := range rows {
		status := row.status
		if row.wallMs > 0 {
			// The wall starts at the same column on every stopped row, and the
			// minutes and seconds fields are fixed width, so the unit letters line
			// up down the history.
			status += strings.Repeat(" ", prefixWidth-len(row.status)) + " wall=" + formatWall(row.wallMs, hourWidth)
		}
		// The servers a step names are part of what the row is: a reader looking
		// for the step that ran the tool reads them here, and the arrows reach
		// each one as a node of its own.
		trail := ""
		if named := servers[row.instance]; len(named) > 0 {
			// Two cells around every name: the node mark spends one on each side
			// of the chosen name, and the row keeps its width and its gaps.
			trail = "  mcp  " + strings.Join(named, "  ")
		}
		lines = append(lines, "          "+
			padRight(row.step, stepWidth)+"  "+
			padRight(row.agent, agentWidth)+"  "+
			status+trail)
	}
	return lines
}

// serverOutputLines bounds how much of a server's captured output the node
// shows. The whole capture can be hundreds of thousands of lines; the pane is a
// reader, not an archive.
const serverOutputLines = 40

// serverOutput reads the newest captured lines the step's launcher recorded for
// one server. Klipspringer captures every process of the step — the gateway, the
// runtime and each MCP server — as process.output rows in its own journal, and
// the server's own name selects it. Only the tail of each segment is read: a
// suite can print tens of thousands of lines, and the pane asks for a screenful.
func serverOutput(runDir, step, instance, server string, limit int) []string {
	if runDir == "" || step == "" || instance == "" || server == "" || limit <= 0 {
		return nil
	}
	pattern := filepath.Join(runDir, "steps", step, "klipspringer", "raw", "*", "*", instance, "journal", "*.jsonl")
	segments, err := filepath.Glob(pattern)
	if err != nil || len(segments) == 0 {
		return nil
	}
	sort.Strings(segments)
	var found []string
	for index := len(segments) - 1; index >= 0 && len(found) < limit; index-- {
		found = append(found, tailProcessOutput(segments[index], server, limit-len(found))...)
	}
	// The segments were walked newest first, and so were the lines within each:
	// the pane reads a log newest first, like every other record here.
	return found
}

// tailProcessOutput reads the last lines of one journal segment that the named
// process wrote. It seeks into the tail rather than parsing the file: the
// capture of a running step is large and only its end is on screen.
func tailProcessOutput(path, server string, limit int) []string {
	file, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil
	}
	const window = 256 << 10
	offset := info.Size() - window
	if offset < 0 {
		offset = 0
	}
	if _, err = file.Seek(offset, 0); err != nil {
		return nil
	}
	body, err := io.ReadAll(file)
	if err != nil {
		return nil
	}
	lines := strings.Split(string(body), "\n")
	// A tail that starts mid-record begins with a partial line: it is dropped
	// unless the window reached the file's start.
	if offset > 0 && len(lines) > 0 {
		lines = lines[1:]
	}
	var found []string
	for index := len(lines) - 1; index >= 0 && len(found) < limit; index-- {
		raw := strings.TrimSpace(lines[index])
		if raw == "" {
			continue
		}
		var row struct {
			Kind      string `json:"kind"`
			Timestamp string `json:"timestamp"`
			Data      struct {
				Name    string `json:"name"`
				Channel string `json:"channel"`
				Text    string `json:"text"`
			} `json:"data"`
		}
		if json.Unmarshal([]byte(raw), &row) != nil || row.Kind != "process.output" || row.Data.Name != server {
			continue
		}
		text := strings.TrimRight(row.Data.Text, "\n")
		if text == "" {
			continue
		}
		found = append(found, fmt.Sprintf("%s %-6s %s", clockOf(row.Timestamp), row.Data.Channel, text))
	}
	return found
}

// spanServers reads the MCP servers each instance named: the route's declaration
// for its step, then any server it launched that the route does not name. The
// question is what the step was meant to have and what it actually started, and a
// step that names none is absent from the map.
func spanServers(leaf *registry.Leaf, spans []registry.SessionSpan) map[string][]string {
	if leaf == nil {
		return nil
	}
	servers := make(map[string][]string, len(spans))
	for _, span := range spans {
		if span.Instance == "" || span.Step == "" || span.Storage == nil || span.Storage.RunDir == "" {
			continue
		}
		// The span's Run is Klipspringer's evidence key, not the run directory:
		// the storage row names the run the step directory sits in.
		runDir := span.Storage.RunDir
		declared, _ := declaredServers(runDir, span.Step)
		names := append([]string(nil), declared...)
		seen := map[string]bool{}
		for _, name := range names {
			seen[name] = true
		}
		for name := range launchedServers(runDir, span.Step) {
			if !seen[name] {
				names = append(names, name)
				seen[name] = true
			}
		}
		if len(names) > 0 {
			sort.Strings(names[1:])
			servers[span.Instance] = names
		}
	}
	return servers
}

// spanFields splits one instance span into the columns the history aligns.
func spanFields(span registry.SessionSpan, current render.Instance, now time.Time) historySpan {
	row := historySpan{step: span.Step, agent: valueOr(span.Agent), instance: span.Instance}
	if row.step == "" {
		row.step = "-"
	}
	// The current instance is only "running" while its route is live. A finished
	// route's last instance completed without a stop row, and labelling it running
	// would contradict the status above it.
	finished := current.Verdict == render.SuspendedVerdict ||
		current.Verdict == render.SucceededVerdict || current.Verdict == render.ClosedVerdict
	switch {
	case span.Instance != "" && span.Instance == current.Instance && !finished && !span.Stopped:
		row.status = "running"
		// A running visit has a wall too: it starts when the instance did and
		// ticks while the row is on screen, in the same column as a stopped
		// visit's. The reader compares a live visit with the ones before it.
		if started, err := time.Parse(time.RFC3339Nano, span.StartedAt); err == nil {
			row.wallMs = now.Sub(started).Milliseconds()
		}
	case span.Instance != "" && span.Instance == current.Instance && finished && !span.Stopped:
		row.status = "last instance"
	case !span.Stopped:
		// No stop row and not the current instance: the process left without
		// recording an ending, which is what a kill looks like.
		row.status = "no stop row"
	default:
		row.status = "stopped " + valueOr(span.StopReason)
		if span.ExitCode != 0 {
			row.status += fmt.Sprintf(" exit=%d", span.ExitCode)
		}
		row.wallMs = span.WallMs
	}
	return row
}

// formatWall renders a wall time in fixed columns. Minutes and seconds are two
// cells wide, so the `m` and `s` units sit at the same column on every row. An
// hours field is reserved only when the record has an hour-long span; the rows
// below an hour pad it with a zero so the units still line up.
func formatWall(wallMs int64, hourWidth int) string {
	total := wallMs / 1000
	hours := total / 3600
	minutes := (total % 3600) / 60
	seconds := total % 60
	if hourWidth > 0 {
		return fmt.Sprintf("%*dh%2dm%2ds", hourWidth, hours, minutes, seconds)
	}
	return fmt.Sprintf("%2dm%2ds", minutes, seconds)
}

// digits counts the decimal digits of a non-negative number.
func digits(value int64) int {
	count := 1
	for value >= 10 {
		value /= 10
		count++
	}
	return count
}

// padRight pads an ASCII identifier to width so the next column starts at the
// same place on every row.
func padRight(text string, width int) string {
	if len(text) >= width {
		return text
	}
	return text + strings.Repeat(" ", width-len(text))
}

// gatewayRecord is what the gateway itself reported: its verdict, its state and
// idleness, and the model work in flight. It reads only the instance, so it is
// also the record of a row whose leaf is absent.
func gatewayRecord(instance render.Instance) []string {
	status := workflowStatusOf(instance)
	if status == "" {
		status = queueStatusOf(instance)
	}
	stateText := render.StateText(status, queueKindOf(instance), stateKindOf(instance),
		instanceSuspensionReason(instance), instance.Verdict, outcomeOf(instance))
	if control := controlStateText(instance); control != "" {
		stateText = control
	}
	line := "state     " + stateText
	lines := []string{line}
	if instance.ControlError != "" {
		lines = append(lines, "control   refused: "+instance.ControlError)
	}
	if instance.State != "" || instance.Idle != "" {
		lines = append(lines, "state     "+valueOr(instance.State)+" · idle "+valueOr(instance.Idle))
	}
	if instance.Refusal != "" {
		lines = append(lines, "refusal   "+instance.Refusal)
	}
	if instance.Model != "" {
		lines = append(lines, "model     "+instance.Model)
	}
	if progress := instance.SinceStart; progress != nil {
		lines = append(lines, fmt.Sprintf(
			"progress  reasoning=%d content=%d toolArgs=%d endedToolCalls=%d turns=%d frames=%d seq=%d",
			progress.ReasoningChars, progress.ContentChars, progress.ToolArgChars,
			progress.EndedToolCalls, progress.Turns, progress.Frames, instance.ProgressSeq))
	}
	if instance.Message != "" {
		lines = append(lines, "message   "+instance.Message)
	}
	return lines
}

// blesbokRecord is the gateway: what it was doing, on which model, and how its
// last turn ended.
func blesbokRecord(leaf *registry.Leaf, instance render.Instance) []string {
	lines := gatewayRecord(instance)
	if session, err := leaf.Session(); err == nil && session != nil {
		detail := "session   " + string(session.Kind)
		if collections := session.CoveredCollections(); len(collections) > 0 {
			detail += " records " + strings.Join(collections, ",")
		}
		if issues := session.CoveredIssues(); len(issues) > 0 {
			detail += " covers " + strings.Join(issues, ",")
		}
		if session.LiveKey != "" {
			detail += " liveKey=" + session.LiveKey
		}
		lines = append(lines, detail)
		if session.Kind == records.SessionStop {
			lines = append(lines, fmt.Sprintf("ended     %s exit=%d wallMs=%d treeKilled=%s logFailures=%d",
				valueOr(session.Reason), session.ExitCode, session.WallMs,
				valueOr(session.TreeKilled.String()), session.LogFailures))
		}
	}
	telemetry, telemetryErr := leaf.CurrentTelemetry()
	if telemetryErr == nil && telemetry.Tools != nil {
		tools := telemetry.Tools
		detail := fmt.Sprintf("tools     %s phase=%s callId=%s inputCharsSoFar=%d",
			valueOr(tools.Tool), tools.Phase, valueOr(tools.CallID), tools.InputCharsSoFar)
		if tools.Source != "" {
			detail += " source=" + tools.Source
		}
		lines = append(lines, detail)
	}
	// The servers the step launched are the other half of a tool call: a call in
	// flight is working if the process behind it is, and lost if it is not.
	if issueDir, ok := leaf.DerivedIssueDir(); ok && instance.Step != "" {
		if runDir := newestRunDir(issueDir); runDir != "" {
			for _, line := range serverLines(runDir, instance.Step) {
				lines = append(lines, line.Text)
			}
		}
	}
	if telemetryErr == nil && telemetry.Provider != nil {
		if outcome, basis, err := records.ClassifyTurn(*telemetry.Provider); err == nil {
			lines = append(lines, "turn      "+string(outcome)+" — "+basis)
		}
	}
	if telemetryErr == nil && telemetry.Summary != nil {
		summary := telemetry.Summary
		lines = append(lines, fmt.Sprintf("summary   turns=%d modelCalls=%d toolCalls=%d longestTurnMs=%d longestGapMs=%d",
			summary.Turns, summary.ModelCalls, summary.ToolCalls, summary.LongestTurnMs, summary.LongestGapMs))
	}
	if telemetryErr != nil {
		lines = append(lines, "telemetry unreadable: "+telemetryErr.Error())
	}
	newest, recorded, err := leaf.LastIntervention()
	switch {
	case err != nil:
		lines = append(lines, "tried     unreadable: "+err.Error())
	case newest == nil && !recorded:
		lines = append(lines, "tried     not recorded — the leaf has no @interventions collection")
	case newest == nil:
		lines = append(lines, "tried     nothing — the collection exists and holds no help attempt")
	default:
		lines = append(lines, "tried     "+newest.Label()+" ("+valueOr(newest.Source)+") "+valueOr(newest.OutcomeText())+" "+valueOr(newest.Reason))
	}
	if instance.LogFailures > 0 {
		lines = append(lines, fmt.Sprintf("lost      logFailures=%d — the record itself is incomplete", instance.LogFailures))
	}
	// The leaf's collections are not repeated here: the log strip above the record
	// is that list, and it is the one a reader can act on. Printing them again also
	// reused the "leaf" label for something that is not the leaf's address.
	return lines
}

// valueOr renders a field, or a dash when it is absent.
func valueOr(text string) string {
	if strings.TrimSpace(text) == "" {
		return "-"
	}
	return text
}

func showCommand(args []string) error {
	flags := flag.NewFlagSet("show", flag.ExitOnError)
	rootPath := rootFlag(flags)
	storageRoot := storageRootFlag(flags)
	issueText := flags.String("issue", "", "canonical owner/repo#number (required)")
	jsonFlag := flags.Bool("json", false, "print a JSON document")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if err := noArgs(flags); err != nil {
		return err
	}
	if *issueText == "" {
		return errors.New("show requires --issue OWNER/REPO#NUMBER")
	}
	issue, err := address.Parse(*issueText)
	if err != nil {
		return err
	}
	root, err := openRoot(*rootPath, *storageRoot)
	if err != nil {
		return err
	}
	document := render.Show{Root: root.Path(), ReadAt: stamp(), Issue: issue.String()}
	if pending, queueErr := root.PendingLeases(); queueErr != nil {
		document.QueueError = queueErr.Error()
	} else {
		document.Queue = pendingLeaseForIssue(pending, issue.String())
	}
	leaf, found, err := root.Leaf(issue)
	if err != nil {
		return err
	}
	document.Found = found
	if found {
		document.Leaf = leaf.Rel
		document.Via = leaf.Via
		decision, current, err := concludeLeaf(leaf)
		if err != nil {
			return err
		}
		instance := instanceOf(leaf.Rel, decision)
		document.Decision = &instance
		document.Workflow = current.Workflow
		if document.Workflow != nil {
			document.WorkflowSource = "snapshot"
		}
		resolved := resolveLeafCurrent(leaf, issue.String(), document.Workflow, document.Queue)
		document.Attempt = resolved.Attempt
		document.AttemptError = resolved.AttemptError
		if resolved.State.Workflow != nil {
			document.Workflow = resolved.State.Workflow
			document.WorkflowSource = resolved.State.Source
			document.PreviousWorkflow = resolved.State.PreviousWorkflow
			document.PreviousWorkflowSource = resolved.State.PreviousSource
			instance.Workflow = resolved.State.Workflow
			instance.WorkflowSource = resolved.State.Source
			instance.PreviousWorkflow = resolved.State.PreviousWorkflow
			instance.PreviousWorkflowSource = resolved.State.PreviousSource
		}
		document.WorkflowError = current.WorkflowError
		document.Arbiter = arbiterLinesForShow(leaf, instance)
		if escalation, reference, escalationErr := escalationFor(document.Workflow); escalationErr != nil {
			document.EscalationError = escalationErr.Error()
			document.EscalationRef = reference
		} else if escalation != nil {
			document.Escalation = escalation
			document.EscalationRef = reference
		}
		document.StateDir = current.StateDir
		document.LivenessSource = string(current.LivenessSource)
		document.SupervisionSource = string(current.SupervisionSource)
		document.State, document.StateTotal, err = leaf.RouteStates(showStateLimit)
		if err != nil {
			return err
		}
		if len(document.State) > 0 {
			document.Route = &document.State[0]
		}
		if document.Session, err = leaf.Session(); err != nil {
			return err
		}
		telemetry, err := leaf.CurrentTelemetry()
		if err != nil {
			return err
		}
		document.TelemetryDir = telemetry.Dir
		document.Tools, document.Summary = telemetry.Tools, telemetry.Summary
		document.Supervision = current.Supervision
		document.Interventions, document.InterventionsRecorded, err = leaf.Interventions()
		if err != nil {
			return err
		}
		if document.Collections, err = leaf.Collections(); err != nil {
			return err
		}
		if finish := telemetry.Provider; finish != nil {
			outcome, basis, err := records.ClassifyTurn(*finish)
			if err != nil {
				return err
			}
			document.Turn = &render.Turn{Outcome: string(outcome), Basis: basis, Request: finish.ReqID}
		}
	}
	if *jsonFlag {
		return render.WriteJSON(os.Stdout, document)
	}
	render.WriteShow(os.Stdout, document)
	return nil
}

// showStateLimit bounds how many route transitions `show` prints. The whole
// history is counted, so a bounded report can say what it left out.
const showStateLimit = 50

func checkCommand(args []string) error {
	flags := flag.NewFlagSet("check", flag.ExitOnError)
	rootPath := rootFlag(flags)
	storageRoot := storageRootFlag(flags)
	issueText := flags.String("issue", "", "canonical owner/repo#number (required)")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if err := noArgs(flags); err != nil {
		return err
	}
	if *issueText == "" {
		return errors.New("check requires --issue OWNER/REPO#NUMBER")
	}
	issue, err := address.Parse(*issueText)
	if err != nil {
		return err
	}
	root, err := openRoot(*rootPath, *storageRoot)
	if err != nil {
		return err
	}
	leaf, found, err := root.Leaf(issue)
	if err != nil {
		return err
	}
	if !found {
		fmt.Printf("%s: no data for this issue\n", issue)
		os.Exit(exitDead)
	}
	decision, err := conclude(leaf)
	if err != nil {
		return err
	}
	fmt.Println(render.VerdictSummary(decision))
	if decision.Refusal != "" {
		fmt.Println(decision.Refusal)
	}
	switch decision.Verdict {
	case records.VerdictWorking:
		os.Exit(exitOK)
	case records.VerdictStalled:
		os.Exit(exitStalled)
	case records.VerdictDead:
		os.Exit(exitDead)
	case records.VerdictUnmeasured:
		os.Exit(exitUnmeasured)
	}
	return nil
}

// answerCommand displays one suspended escalation and submits the human's
// response to Eland. Oribi never writes the decision or the queue row: Eland
// validates the correlation, writes the decision file and requeues the ticket.
func answerCommand(args []string) error {
	flags := flag.NewFlagSet("answer", flag.ExitOnError)
	rootPath := rootFlag(flags)
	storageRoot := storageRootFlag(flags)
	ticket := flags.Uint64("ticket", 0, "suspended queue ticket (one of --ticket or --issue)")
	issueText := flags.String("issue", "", "canonical owner/repo#number (one of --ticket or --issue)")
	decision := flags.String("decision", "answer", "answer, revise, repair or disposition")
	answerText := flags.String("answer", "", "the answer for answer or revise; prompted when absent")
	outcome := flags.String("outcome", "", "non-delivery terminal outcome for disposition")
	authorizedBy := flags.String("authorized-by", "", "authorized actor for disposition: human:<identity> or policy:<name>")
	reason := flags.String("reason", "", "reason for repair or disposition; prompted when absent")
	decidedAt := flags.String("decided-at", "", "RFC3339 decision instant; defaults to now")
	correlationID := flags.String("correlation-id", "", "optional correlation confirmation; a mismatch is refused")
	elandURL := flags.String("eland", "http://127.0.0.1:18090/mcp", "Eland MCP endpoint; loopback only")
	jsonFlag := flags.Bool("json", false, "print Eland's structured ticket")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if err := noArgs(flags); err != nil {
		return err
	}
	if (*ticket == 0) == (*issueText == "") {
		return errors.New("answer requires exactly one of --ticket or --issue")
	}
	root, err := openRoot(*rootPath, *storageRoot)
	if err != nil {
		return err
	}
	rows, err := root.PendingLeases()
	if err != nil {
		return fmt.Errorf("read the launch queue: %w", err)
	}
	var entry records.PendingLease
	found := false
	if *ticket != 0 {
		for _, row := range rows {
			if row.Ticket == *ticket {
				entry, found = row, true
				break
			}
		}
		if !found {
			return fmt.Errorf("no queue entry for ticket %d", *ticket)
		}
	} else {
		issue, parseErr := address.Parse(*issueText)
		if parseErr != nil {
			return parseErr
		}
		matches := make([]records.PendingLease, 0, 1)
		for _, row := range rows {
			if row.Issue == issue.String() && row.Status == records.StatusSuspended {
				matches = append(matches, row)
			}
		}
		switch len(matches) {
		case 0:
			return fmt.Errorf("no suspended ticket for %s", issue)
		case 1:
			entry = matches[0]
		default:
			tickets := make([]string, 0, len(matches))
			for _, row := range matches {
				tickets = append(tickets, fmt.Sprint(row.Ticket))
			}
			return fmt.Errorf("%s has %d suspended tickets (%s); name one with --ticket",
				issue, len(matches), strings.Join(tickets, ", "))
		}
	}
	if entry.Status != records.StatusSuspended || entry.Suspension == nil {
		return fmt.Errorf("ticket %d is %s, not suspended for a human decision", entry.Ticket, entry.Status)
	}
	escalation, reference, err := escalationFor(workflowFromPendingLease(entry))
	if err != nil {
		return fmt.Errorf("ticket %d escalation: %w", entry.Ticket, err)
	}
	if escalation == nil {
		return fmt.Errorf("ticket %d is suspended for %s, not a human escalation", entry.Ticket, entry.Suspension.Reason)
	}
	if supplied := strings.TrimSpace(*correlationID); supplied != "" && supplied != escalation.CorrelationID {
		return fmt.Errorf("correlationId %q does not match the escalation %q", supplied, escalation.CorrelationID)
	}
	*decision = strings.TrimSpace(*decision)
	switch *decision {
	case "answer", "revise", "repair", "disposition":
	default:
		return fmt.Errorf("decision %q must be answer, revise, repair or disposition", *decision)
	}
	if !*jsonFlag {
		writeEscalation(os.Stdout, entry, escalation, reference)
	}

	if (*decision == "answer" || *decision == "revise") && strings.TrimSpace(*answerText) == "" {
		label := "Answer: "
		if *decision == "revise" {
			label = "Revision: "
		}
		value, promptErr := promptLine(label)
		if promptErr != nil {
			return promptErr
		}
		*answerText = value
	}
	if (*decision == "repair" || *decision == "disposition") && strings.TrimSpace(*reason) == "" {
		value, promptErr := promptLine("Reason: ")
		if promptErr != nil {
			return promptErr
		}
		*reason = value
	}
	if *decision == "disposition" {
		if strings.TrimSpace(*outcome) == "" {
			return errors.New("disposition requires --outcome with a non-delivery outcome")
		}
		if strings.TrimSpace(*authorizedBy) == "" {
			return errors.New("disposition requires --authorized-by human:<identity> or policy:<name>")
		}
	}
	client, err := answer.New(*elandURL)
	if err != nil {
		return err
	}
	result, err := client.Answer(context.Background(), answer.Request{
		Ticket: entry.Ticket, Decision: *decision, Answer: strings.TrimSpace(*answerText),
		Outcome: strings.TrimSpace(*outcome), AuthorizedBy: strings.TrimSpace(*authorizedBy),
		Reason: strings.TrimSpace(*reason), DecidedAt: strings.TrimSpace(*decidedAt),
		CorrelationID: escalation.CorrelationID,
	})
	if err != nil {
		return err
	}
	if *jsonFlag {
		fmt.Println(string(result.Structured))
		return nil
	}
	fmt.Println(result.Summary)
	return nil
}

// writeEscalation states the request the human is answering.
func writeEscalation(w io.Writer, entry records.PendingLease, escalation *records.Escalation, reference string) {
	fmt.Fprintf(w, "ticket %d · %s", entry.Ticket, entry.Suspension.Reason)
	if entry.State != "" {
		fmt.Fprintf(w, " at %s (%s)", entry.State, entry.StateKind)
	}
	fmt.Fprintln(w)
	if entry.Issue != "" {
		fmt.Fprintf(w, "  issue       %s\n", entry.Issue)
	}
	if entry.Suspension.Finding != "" {
		fmt.Fprintf(w, "  finding     %s\n", entry.Suspension.Finding)
	}
	fmt.Fprintf(w, "  correlation %s\n", escalation.CorrelationID)
	if escalation.Owner != "" {
		fmt.Fprintf(w, "  owner       %s\n", escalation.Owner)
	}
	fmt.Fprintf(w, "  question    %s\n", escalation.Question)
	if escalation.Reason != "" {
		fmt.Fprintf(w, "  reason      %s\n", escalation.Reason)
	}
	if reference != "" {
		fmt.Fprintf(w, "  record      %s\n", reference)
	}
}

// promptLine reads one line from stdin. EOF with text is that text; EOF with
// nothing is a refusal, not an empty answer.
func promptLine(label string) (string, error) {
	fmt.Fprint(os.Stderr, label)
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	value := strings.TrimSpace(line)
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	if value == "" {
		return "", errors.New("an empty response is not an answer")
	}
	return value, nil
}

func agentsCommand(args []string) error {
	flags := flag.NewFlagSet("agents", flag.ExitOnError)
	rootPath := rootFlag(flags)
	agent := flags.String("agent", "", "print only this agent's rows")
	jsonFlag := flags.Bool("json", false, "print a JSON document")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if err := noArgs(flags); err != nil {
		return err
	}
	root, err := openRoot(*rootPath, "")
	if err != nil {
		return err
	}
	rows, err := root.Agents()
	if err != nil {
		return err
	}
	document := render.Index{Root: root.Path(), ReadAt: stamp(), Name: "_index/@agents"}
	for _, row := range rows {
		name := row.Agent
		if name == "" {
			name = row.Role
		}
		if *agent != "" && name != *agent {
			continue
		}
		document.Rows = append(document.Rows, []string{name, row.Run, row.Step, row.Instance, row.Leaf})
	}
	if *jsonFlag {
		return render.WriteJSON(os.Stdout, document)
	}
	render.WriteIndex(os.Stdout, document, []string{"AGENT", "RUN", "STEP", "INSTANCE", "LEAF"})
	return nil
}

func runsCommand(args []string) error {
	flags := flag.NewFlagSet("runs", flag.ExitOnError)
	rootPath := rootFlag(flags)
	run := flags.String("run", "", "print only this run's row")
	jsonFlag := flags.Bool("json", false, "print a JSON document")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if err := noArgs(flags); err != nil {
		return err
	}
	root, err := openRoot(*rootPath, "")
	if err != nil {
		return err
	}
	rows, err := root.Runs()
	if err != nil {
		return err
	}
	document := render.Index{Root: root.Path(), ReadAt: stamp(), Name: "_index/@runs"}
	for _, row := range rows {
		if *run != "" && row.Run != *run {
			continue
		}
		document.Rows = append(document.Rows, []string{row.Run, row.Host, fmt.Sprint(len(row.Leaves)), join(row.Leaves)})
	}
	if *jsonFlag {
		return render.WriteJSON(os.Stdout, document)
	}
	render.WriteIndex(os.Stdout, document, []string{"RUN", "HOST", "LEAVES", "PATHS"})
	return nil
}

// interventionsCommand answers "what was done to help", including the attempts
// that never arrived.
func interventionsCommand(args []string) error {
	flags := flag.NewFlagSet("interventions", flag.ExitOnError)
	rootPath := rootFlag(flags)
	issueText := flags.String("issue", "", "canonical owner/repo#number (required)")
	limit := flags.Int("limit", 10, "print only the newest N attempts; 0 prints all")
	jsonFlag := flags.Bool("json", false, "print a JSON document")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if err := noArgs(flags); err != nil {
		return err
	}
	if *issueText == "" {
		return errors.New("interventions requires --issue OWNER/REPO#NUMBER")
	}
	issue, err := address.Parse(*issueText)
	if err != nil {
		return err
	}
	root, err := openRoot(*rootPath, "")
	if err != nil {
		return err
	}
	leaf, found, err := root.Leaf(issue)
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("%s: no data for this issue", issue)
	}
	rows, recorded, err := leaf.Interventions()
	if err != nil {
		return err
	}
	newest := records.NewestHelp(rows)
	if *limit > 0 && len(rows) > *limit {
		rows = rows[len(rows)-*limit:]
	}
	document := render.Interventions{
		Root: root.Path(), ReadAt: stamp(), Issue: issue.String(), Leaf: leaf.Rel,
		Count: len(rows), Rows: rows, Recorded: recorded, Newest: newest,
	}
	if *jsonFlag {
		return render.WriteJSON(os.Stdout, document)
	}
	render.WriteInterventions(os.Stdout, document)
	return nil
}

func corpusCommand(args []string) error {
	if len(args) == 0 || args[0] != "build" {
		return errors.New("usage: oribi corpus build --out DIR")
	}
	flags := flag.NewFlagSet("corpus build", flag.ExitOnError)
	out := flags.String("out", "", "directory to write the corpus into (required)")
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if *out == "" {
		return errors.New("corpus build requires --out DIR")
	}
	absolute, err := filepath.Abs(*out)
	if err != nil {
		return err
	}
	if err := corpus.Write(absolute); err != nil {
		return err
	}
	fmt.Printf("wrote the conformance storage tree to %s\n", absolute)
	fmt.Printf("  registry root %s (the local state lives beside it)\n", corpus.RegistryRoot(absolute))
	for _, scenario := range corpus.Cases() {
		expect := string(scenario.Expect)
		if expect == "" {
			expect = "turn:" + scenario.Outcome
		}
		fmt.Printf("  %-28s issue #%-3d expect %s\n", scenario.Name, scenario.Issue, expect)
	}
	return nil
}

func join(values []string) string {
	if len(values) == 0 {
		return "-"
	}
	out := values[0]
	for _, value := range values[1:] {
		out += " " + value
	}
	return out
}
