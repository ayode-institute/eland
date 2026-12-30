// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

// Package view is Eland's domain read model for the fleet registry and storage
// tree. It owns the Sassaby/registry/storage layout, classification rules and
// verification that were formerly read directly by Oribi. Eland serves these
// models over MCP as structured content.
package view

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/ayode-institute/eland/internal/view/address"
	"github.com/ayode-institute/eland/internal/view/decide"
	"github.com/ayode-institute/eland/internal/view/records"
	"github.com/ayode-institute/eland/internal/view/registry"
	"github.com/ayode-institute/eland/internal/view/render"
	"github.com/ayode-institute/eland/internal/view/tui"
	"github.com/ayode-institute/eland/internal/view/verify"
)

// Service reads one registry root and storage root on behalf of an Eland daemon.
type Service struct {
	RootPath    string
	StorageRoot string

	mu          sync.Mutex
	transitions *transitions
}

func NewService(root, storageRoot string) *Service {
	return &Service{RootPath: root, StorageRoot: storageRoot}
}

func (s *Service) open() (*registry.Root, error) {
	return openRoot(s.RootPath, s.StorageRoot)
}

// liveState reads the live view and applies the reader's short-lived
// transitioning memory, mirroring the former in-process Oribi reader.
func (s *Service) liveState() (liveState, *registry.Root, error) {
	root, err := s.open()
	if err != nil {
		return liveState{}, nil, err
	}
	state := readLive(root)
	if state.err != nil {
		return state, root, state.err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	path := transitionStorePath(root)
	now := time.Now().UTC()
	if s.transitions == nil {
		s.transitions = loadTransitions(path, transitionWindow, now)
	}
	state = s.transitions.apply(state, now)
	s.transitions.save(path)
	return state, root, nil
}

// LivePayload is the structured document for oribi live/TUI.
type LivePayload struct {
	Document  render.Live       `json:"document"`
	Rows      []tui.Row         `json:"rows"`
	Questions []render.Question `json:"questions"`
}

func (s *Service) LivePayload() (LivePayload, error) {
	state, _, err := s.liveState()
	if err != nil {
		return LivePayload{}, err
	}
	rows := state.rowsOf()
	if rows == nil {
		rows = []tui.Row{}
	}
	questions := state.questionsOf()
	if questions == nil {
		questions = []render.Question{}
	}
	if state.document.Instances == nil {
		state.document.Instances = []render.Instance{}
	}
	return LivePayload{
		Document:  state.document,
		Rows:      rows,
		Questions: questions,
	}, nil
}

func (s *Service) Live() (render.Live, error) {
	payload, err := s.LivePayload()
	return payload.Document, err
}

func (s *Service) QuestionHistory() ([]render.Question, error) {
	state, root, err := s.liveState()
	if err != nil {
		return nil, err
	}
	rows := state.questionHistory(root.StorageRoot())
	if rows == nil {
		rows = []render.Question{}
	}
	return rows, nil
}

func (s *Service) Questions() ([]render.Question, error) {
	state, _, err := s.liveState()
	if err != nil {
		return nil, err
	}
	rows := state.questionsOf()
	if rows == nil {
		rows = []render.Question{}
	}
	return rows, nil
}

// Show builds one issue's full leaf document. It mirrors the former Oribi show
// document so the human interface keeps its vocabulary while the storage layout
// stays in Eland.
func (s *Service) Show(issueText string) (render.Show, error) {
	issue, err := address.Parse(issueText)
	if err != nil {
		return render.Show{}, err
	}
	root, err := s.open()
	if err != nil {
		return render.Show{}, err
	}
	document := render.Show{Root: root.Path(), ReadAt: stamp(), Issue: issue.String()}
	if pending, queueErr := root.PendingLeases(); queueErr != nil {
		document.QueueError = queueErr.Error()
	} else {
		document.Queue = pendingLeaseForIssue(pending, issue.String())
	}
	leaf, found, err := root.Leaf(issue)
	if err != nil {
		return document, err
	}
	document.Found = found
	if !found {
		return document, nil
	}
	document.Leaf = leaf.Rel
	document.Via = leaf.Via
	decision, current, err := concludeLeaf(leaf)
	if err != nil {
		return document, err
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
		if resolved.State.PreviousWorkflow != nil {
			applyBucketWorkflow(&instance)
		}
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
		return document, err
	}
	if len(document.State) > 0 {
		document.Route = &document.State[0]
	}
	if document.Session, err = leaf.Session(); err != nil {
		return document, err
	}
	telemetry, err := leaf.CurrentTelemetry()
	if err != nil {
		return document, err
	}
	document.TelemetryDir = telemetry.Dir
	document.Tools, document.Summary = telemetry.Tools, telemetry.Summary
	document.Supervision = current.Supervision
	document.Interventions, document.InterventionsRecorded, err = leaf.Interventions()
	if err != nil {
		return document, err
	}
	if document.Collections, err = leaf.Collections(); err != nil {
		return document, err
	}
	if finish := telemetry.Provider; finish != nil {
		outcome, basis, err := records.ClassifyTurn(*finish)
		if err != nil {
			return document, err
		}
		document.Turn = &render.Turn{Outcome: string(outcome), Basis: basis, Request: finish.ReqID}
	}
	return document, nil
}

type CheckResult struct {
	Found   bool   `json:"found"`
	Verdict string `json:"verdict,omitempty"`
	Refusal string `json:"refusal,omitempty"`
	Summary string `json:"summary,omitempty"`
}

func (s *Service) Check(issueText string) (CheckResult, error) {
	issue, err := address.Parse(issueText)
	if err != nil {
		return CheckResult{}, err
	}
	root, err := s.open()
	if err != nil {
		return CheckResult{}, err
	}
	leaf, found, err := root.Leaf(issue)
	if err != nil {
		return CheckResult{}, err
	}
	if !found {
		return CheckResult{Found: false}, nil
	}
	decision, err := conclude(leaf)
	if err != nil {
		return CheckResult{}, err
	}
	return CheckResult{
		Found: true, Verdict: string(decision.Verdict), Refusal: decision.Refusal,
		Summary: render.VerdictSummary(decision),
	}, nil
}

func (s *Service) Agents() (render.Index, error) {
	root, err := s.open()
	if err != nil {
		return render.Index{}, err
	}
	rows, err := root.Agents()
	if err != nil {
		return render.Index{}, err
	}
	document := render.Index{Root: root.Path(), ReadAt: stamp(), Name: "_index/@agents", Rows: [][]string{}}
	for _, row := range rows {
		name := row.Agent
		if name == "" {
			name = row.Role
		}
		document.Rows = append(document.Rows, []string{name, row.Run, row.Step, row.Instance, row.Leaf})
	}
	return document, nil
}

func (s *Service) Runs() (render.Index, error) {
	root, err := s.open()
	if err != nil {
		return render.Index{}, err
	}
	rows, err := root.Runs()
	if err != nil {
		return render.Index{}, err
	}
	document := render.Index{Root: root.Path(), ReadAt: stamp(), Name: "_index/@runs", Rows: [][]string{}}
	for _, row := range rows {
		document.Rows = append(document.Rows, []string{row.Run, row.Host, fmt.Sprint(len(row.Leaves)), join(row.Leaves)})
	}
	return document, nil
}

func (s *Service) Interventions(issueText string, limit int) (render.Interventions, error) {
	issue, err := address.Parse(issueText)
	if err != nil {
		return render.Interventions{}, err
	}
	root, err := s.open()
	if err != nil {
		return render.Interventions{}, err
	}
	leaf, found, err := root.Leaf(issue)
	if err != nil {
		return render.Interventions{}, err
	}
	if !found {
		return render.Interventions{}, fmt.Errorf("%s: no data for this issue", issue)
	}
	rows, recorded, err := leaf.Interventions()
	if err != nil {
		return render.Interventions{}, err
	}
	newest := records.NewestHelp(rows)
	if limit > 0 && len(rows) > limit {
		rows = rows[len(rows)-limit:]
	}
	if rows == nil {
		rows = []records.InterventionLog{}
	}
	return render.Interventions{
		Root: root.Path(), ReadAt: stamp(), Issue: issue.String(), Leaf: leaf.Rel,
		Count: len(rows), Rows: rows, Recorded: recorded, Newest: newest,
	}, nil
}

// leafForKey resolves the leaf behind a board key from the live or indexed state.
func (s *Service) leafForKey(key, issue string) (*registry.Leaf, render.Instance, error) {
	state, root, err := s.liveState()
	if err != nil {
		return nil, render.Instance{}, err
	}
	if leaf := state.leaves[key]; leaf != nil {
		return leaf, state.instances[key], nil
	}
	if strings.TrimSpace(issue) != "" {
		parsed, parseErr := address.Parse(issue)
		if parseErr == nil {
			if leaf, found, leafErr := root.Leaf(parsed); leafErr == nil && found {
				instance := state.instances[key]
				if instance.Issue == "" {
					instance.Issue = parsed.String()
				}
				return leaf, instance, nil
			}
		}
	}
	return nil, render.Instance{}, fmt.Errorf("no leaf for key %q", key)
}

func (s *Service) Record(key, issue string) (tui.Record, error) {
	state, _, err := s.liveState()
	if err != nil {
		return tui.Record{}, err
	}
	if key == "" {
		return tui.Record{}, errors.New("record requires key")
	}
	if _, known := state.instances[key]; !known {
		// Records for a leaf that is not currently a board row are still served
		// when the leaf resolves by issue.
		if _, _, leafErr := s.leafForKey(key, issue); leafErr != nil {
			return tui.Record{}, nil
		}
	}
	record := state.recordsOf(key)
	if record.Whole == nil {
		record.Whole = []string{}
	}
	if record.Collections == nil {
		record.Collections = []string{}
	}
	if record.HistoryLogs == nil {
		record.HistoryLogs = []string{}
	}
	if record.History == nil {
		record.History = []tui.HistoryEntry{}
	}
	if record.RoleDescriptions == nil {
		record.RoleDescriptions = map[string]string{}
	}
	if record.Workflow == nil {
		record.Workflow = []string{}
	}
	return record, nil
}

func (s *Service) LogLines(key, issue, collection string) ([]string, error) {
	state, _, err := s.liveState()
	if err != nil {
		return nil, err
	}
	if state.leaves[key] == nil {
		if _, _, leafErr := s.leafForKey(key, issue); leafErr != nil {
			return nil, leafErr
		}
	}
	lines := state.logsOf(key, collection)
	if lines == nil {
		lines = []string{}
	}
	return lines, nil
}

func (s *Service) HistoryStat(key, issue, instance string) (tui.HistoryStat, error) {
	leaf, _, err := s.leafForKey(key, issue)
	if err != nil {
		return tui.HistoryStat{Err: err.Error()}, nil
	}
	stat, err := leaf.HistoryStat(instance)
	if err != nil {
		return tui.HistoryStat{Err: err.Error()}, nil
	}
	return tui.HistoryStat{
		Start: stat.Start, End: stat.End, Running: stat.Running, Wall: stat.Wall,
		CostUSD: stat.CostUSD, CostEstimated: stat.CostEstimated,
		InputTokens: stat.InputTokens, CachedTokens: stat.CachedTokens,
		OutputTokens: stat.OutputTokens, ReasoningTokens: stat.ReasoningTokens,
		ToolCalls: stat.ToolCalls,
	}, nil
}

func (s *Service) JournalEntry(key, issue, instance, callID string) ([]string, error) {
	leaf, _, err := s.leafForKey(key, issue)
	if err != nil {
		return nil, err
	}
	lines, err := leaf.JournalEntry(instance, callID)
	if lines == nil {
		lines = []string{}
	}
	return lines, err
}

func (s *Service) Analysis(key, issue string) ([]tui.AnalysisLine, error) {
	state, _, err := s.liveState()
	if err != nil {
		return nil, err
	}
	leaf := state.leaves[key]
	instance := state.instances[key]
	if leaf == nil {
		leaf, instance, err = s.leafForKey(key, issue)
		if err != nil {
			if instance.Queue != nil {
				return append([]tui.AnalysisLine{plain("QUEUE")}, queueAnalysis(instance.Queue)...), nil
			}
			return nil, err
		}
	}
	lines := analyseIssue(leaf, key, instance.Issue, instance)
	if lines == nil {
		lines = []tui.AnalysisLine{}
	}
	return lines, nil
}

func (s *Service) Graph(key, issue string, width int) ([]tui.AnalysisLine, error) {
	state, _, err := s.liveState()
	if err != nil {
		return nil, err
	}
	leaf := state.leaves[key]
	instance := state.instances[key]
	if leaf == nil {
		leaf, instance, err = s.leafForKey(key, issue)
		if err != nil {
			return nil, err
		}
	}
	if width <= 0 {
		width = 80
	}
	lines := graphIssue(leaf, instance, width, time.Now())
	if lines == nil {
		lines = []tui.AnalysisLine{}
	}
	return lines, nil
}

func (s *Service) MCPServers(key, issue, step string) ([]string, error) {
	leaf, _, err := s.leafForKey(key, issue)
	if err != nil {
		return nil, err
	}
	servers := declaredForLeaf(leaf, step)
	if servers == nil {
		servers = []string{}
	}
	return servers, nil
}

type AnswerContext struct {
	Entry      records.PendingLease `json:"entry"`
	Escalation *records.Escalation  `json:"escalation,omitempty"`
	Reference  string               `json:"reference,omitempty"`
}

func (s *Service) AnswerContext(ticket uint64, issueText string) (AnswerContext, error) {
	root, err := s.open()
	if err != nil {
		return AnswerContext{}, err
	}
	rows, err := root.PendingLeases()
	if err != nil {
		return AnswerContext{}, fmt.Errorf("read the launch queue: %w", err)
	}
	var entry records.PendingLease
	found := false
	if ticket != 0 {
		for _, row := range rows {
			if row.Ticket == ticket {
				entry, found = row, true
				break
			}
		}
		if !found {
			return AnswerContext{}, fmt.Errorf("no queue entry for ticket %d", ticket)
		}
	} else {
		issue, parseErr := address.Parse(issueText)
		if parseErr != nil {
			return AnswerContext{}, parseErr
		}
		matches := make([]records.PendingLease, 0, 1)
		for _, row := range rows {
			if row.Issue == issue.String() && row.Status == records.StatusSuspended {
				matches = append(matches, row)
			}
		}
		switch len(matches) {
		case 0:
			return AnswerContext{}, fmt.Errorf("no suspended ticket for %s", issue)
		case 1:
			entry = matches[0]
		default:
			tickets := make([]string, 0, len(matches))
			for _, row := range matches {
				tickets = append(tickets, fmt.Sprint(row.Ticket))
			}
			return AnswerContext{}, fmt.Errorf("%s has %d suspended tickets (%s); name one with --ticket",
				issue, len(matches), strings.Join(tickets, ", "))
		}
	}
	if entry.Status != records.StatusSuspended || entry.Suspension == nil {
		return AnswerContext{}, fmt.Errorf("ticket %d is %s, not suspended for a human decision", entry.Ticket, entry.Status)
	}
	escalation, reference, err := escalationFor(workflowFromPendingLease(entry))
	if err != nil {
		return AnswerContext{}, fmt.Errorf("ticket %d escalation: %w", entry.Ticket, err)
	}
	if escalation == nil {
		return AnswerContext{}, fmt.Errorf("ticket %d is suspended for %s, not a human escalation", entry.Ticket, entry.Suspension.Reason)
	}
	return AnswerContext{Entry: entry, Escalation: escalation, Reference: reference}, nil
}

func (s *Service) RemoveTerminalLink(bucket, key string) error {
	root, err := s.open()
	if err != nil {
		return err
	}
	var remove func(string) error
	switch bucket {
	case registry.SucceededDirectory, "succeeded":
		remove = root.RemoveSucceeded
	case registry.ClosedDirectory, "closed":
		remove = root.RemoveClosed
	default:
		return fmt.Errorf("remove: unknown terminal index %q", bucket)
	}
	err = remove(key)
	if err == nil {
		return nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	// A queue cancellation can mark the current attempt terminal while the
	// run writer's link still sits in a suspended index. That link is stale,
	// and the completed row cannot leave the board until it is acknowledged.
	// Clear it only when the leaf's current writer record is terminal.
	leaf, findErr := linkedSuspendedLeaf(root, key)
	if findErr != nil {
		return findErr
	}
	if leaf == nil {
		return err
	}
	terminal, terminalErr := terminalLeaf(leaf)
	if terminalErr != nil || !terminal {
		return err
	}
	removed, removeErr := root.RemoveStaleSuspendedLink(key)
	if removeErr != nil {
		return removeErr
	}
	if removed == "" {
		return err
	}
	return nil
}

// linkedSuspendedLeaf returns the leaf named by key in _attention or _waiting,
// or nil when neither index carries a readable link for it.
func linkedSuspendedLeaf(root *registry.Root, key string) (*registry.Leaf, error) {
	for _, links := range []func() ([]registry.Live, error){root.AttentionLinks, root.WaitingLinks} {
		entries, err := links()
		if err != nil {
			return nil, err
		}
		for _, link := range entries {
			if link.Key == key && link.Err == nil && link.Leaf != nil {
				return link.Leaf, nil
			}
		}
	}
	return nil, nil
}

// terminalLeaf reports whether the leaf's current writer record is a terminal
// workflow, preferring the newer @attempts projection over a stale snapshot.
func terminalLeaf(leaf *registry.Leaf) (bool, error) {
	current, err := leaf.Current()
	if err != nil {
		return false, err
	}
	attempt, err := leaf.CurrentAttempt()
	if err != nil {
		return false, err
	}
	workflow := resolveCurrentState(current.Workflow, nil, attempt).Workflow
	return workflow != nil && workflow.Status == records.StatusTerminal && workflow.Terminal != nil, nil
}

type VerifyResult struct {
	Document render.Verify `json:"document"`
	Worst    string        `json:"worst"`
	Findings bool          `json:"findings"`
}

func (s *Service) Verify() (VerifyResult, error) {
	root, err := s.open()
	if err != nil {
		return VerifyResult{}, err
	}
	report, err := verify.RunWith(root, verify.Options{})
	if err != nil {
		return VerifyResult{}, err
	}
	worst, any := report.Worst()
	document := render.Verify{
		Root: report.Root, ReadAt: stamp(), Leaves: report.Leaves,
		Worst: string(worst), AnyFinding: any, Findings: report.Findings,
	}
	return VerifyResult{Document: document, Worst: string(worst), Findings: any}, nil
}

// Escape guard: filepath is used by a few helpers carried over in copied main.
var _ = filepath.Join
var _ = decide.Decide
