// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package eland

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// DecideRequest is one operator action on a bare decision suspension. It is the
// writer side of Oribi's actions panel: Eland validates authority, writes the
// authorised decision record or route-authoring prompt, and performs the queue
// transition. Oribi never supplies paths, launch envelopes or writer vocabulary.
type DecideRequest struct {
	Action       string `json:"action"`
	AuthorizedBy string `json:"authorizedBy,omitempty"`
	Reason       string `json:"reason,omitempty"`
	DecidedAt    string `json:"decidedAt,omitempty"`
	Outcome      string `json:"outcome,omitempty"`
	Instructions string `json:"instructions,omitempty"`
}

// DecideQueueEntry acts on a bare decision suspension. A ticket with an
// escalation record is refused here and directed to answer_queue_entry.
func (q *LaunchQueue) DecideQueueEntry(ticket uint64, request DecideRequest) (LaunchEntry, error) {
	action := strings.TrimSpace(request.Action)
	switch action {
	case "accept", "abandon":
		return q.decideWithRecord(ticket, action, request)
	case "cut":
		return q.cutQueueEntry(ticket, request)
	default:
		return LaunchEntry{}, fmt.Errorf("action %q must be accept, cut or abandon", request.Action)
	}
}

func (q *LaunchQueue) decideWithRecord(ticket uint64, action string, request DecideRequest) (LaunchEntry, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	defer q.projectLocked()
	entry, err := q.bareDecisionEntryLocked(ticket)
	if err != nil {
		return entry, err
	}
	actor, reason, decidedAt, err := q.decisionAuthority(request)
	if err != nil {
		return entry, err
	}
	decision := answerDecision{
		V: 1, Issue: entry.Issue, AuthorizedBy: actor, Reason: reason, DecidedAt: decidedAt,
	}
	tagInput := action + ":" + decidedAt
	switch action {
	case "accept":
		decision.Decision = "authorize"
		decision.Checks = []string{"route-cycle-budget"}
	case "abandon":
		outcome := strings.TrimSpace(request.Outcome)
		if !validOutcome(outcome) || outcome == OutcomeDelivered {
			return entry, fmt.Errorf("abandon needs a non-delivery outcome")
		}
		decision.Decision = "disposition"
		decision.Outcome = outcome
		tagInput += ":" + outcome
	}
	storageRoot := strings.TrimSpace(q.storageRoot)
	if storageRoot == "" {
		return entry, fmt.Errorf("deciding ticket %d needs a storage root for the decision record", ticket)
	}
	sum := sha256.Sum256([]byte(tagInput))
	decisionFile, err := writeQueueDecisionFile(storageRoot, entry, hex.EncodeToString(sum[:6]), decision)
	if err != nil {
		return entry, err
	}
	resumed, _, err := q.resumeSuspendedLocked(entry, decisionFile)
	return resumed, err
}

func (q *LaunchQueue) cutQueueEntry(ticket uint64, request DecideRequest) (LaunchEntry, error) {
	instructions := strings.TrimSpace(request.Instructions)
	if instructions == "" {
		return LaunchEntry{}, fmt.Errorf("cut needs new route instructions")
	}
	q.mu.Lock()
	entry, err := q.bareDecisionEntryLocked(ticket)
	if err != nil {
		q.mu.Unlock()
		return entry, err
	}
	actor, reason, decidedAt, err := q.decisionAuthority(request)
	if err != nil {
		q.mu.Unlock()
		return entry, err
	}
	runDir := strings.TrimSpace(entry.RunDir)
	if runDir == "" {
		q.mu.Unlock()
		return entry, fmt.Errorf("ticket %d records no run directory for route authoring", ticket)
	}
	storageRoot := strings.TrimSpace(q.storageRoot)
	q.mu.Unlock()
	if storageRoot == "" {
		return LaunchEntry{}, fmt.Errorf("cutting ticket %d needs a storage root", ticket)
	}
	planning, err := readCutPlanning(runDir, entry.Issue)
	if err != nil {
		return LaunchEntry{}, err
	}
	promptPath, err := writeCutPrompt(storageRoot, entry, actor, reason, decidedAt, instructions)
	if err != nil {
		return LaunchEntry{}, err
	}
	title, description := "", ""
	if entry.Author != nil {
		title, description = entry.Author.Title, entry.Author.Description
	}
	created, _, err := q.Enqueue(LaunchRequest{
		Kind: LaunchKindAuthor, Path: planning.Cwd, Issue: entry.Issue,
		Author: &AuthorRequest{
			Issue: entry.Issue, Title: title, Description: description,
			PromptFile: promptPath, Cwd: planning.Cwd,
			Config: planning.ConfigPath, Machine: planning.MachinePath, StateRoot: planning.StateRoot,
			ProviderID: entry.ProviderID, Report: entry.Report, MaxDuration: entry.MaxDuration,
		},
		ProviderID: entry.ProviderID, Report: entry.Report, MaxDuration: entry.MaxDuration,
		Priority: entry.Priority, NewAttempt: true,
	})
	return created, err
}

func (q *LaunchQueue) bareDecisionEntryLocked(ticket uint64) (LaunchEntry, error) {
	entry, ok := q.entries[ticket]
	if !ok {
		return LaunchEntry{}, fmt.Errorf("no queue entry for ticket %d", ticket)
	}
	if terminalLaunchStatus(entry.Status) {
		return entry, fmt.Errorf("ticket %d is already terminal", ticket)
	}
	if entry.PID > 0 {
		return entry, fmt.Errorf("ticket %d is owned by a live Hartebeest process (pid %d); stop it first", ticket, entry.PID)
	}
	if entry.Status != LaunchStatusSuspended || entry.Suspension == nil {
		return entry, fmt.Errorf("ticket %d is %s, not suspended for a human decision", ticket, entry.Status)
	}
	if strings.TrimSpace(entry.Suspension.DecisionRef) != "" {
		return entry, fmt.Errorf("ticket %d has an escalation record; use answer_queue_entry", ticket)
	}
	if entry.Suspension.Reason != SuspensionDecision {
		return entry, fmt.Errorf("ticket %d suspension reason %q is not a decision", ticket, entry.Suspension.Reason)
	}
	return entry, nil
}

func (q *LaunchQueue) decisionAuthority(request DecideRequest) (actor, reason, decidedAt string, err error) {
	actor = strings.TrimSpace(request.AuthorizedBy)
	reason = strings.TrimSpace(request.Reason)
	decidedAt = strings.TrimSpace(request.DecidedAt)
	if decidedAt == "" {
		decidedAt = q.now().UTC().Format(time.RFC3339)
	}
	if err := validateTerminalAuthority(actor, reason, decidedAt); err != nil {
		return "", "", "", err
	}
	return actor, reason, decidedAt, nil
}

type cutPlanning struct {
	ConfigPath  string `json:"configPath"`
	MachinePath string `json:"machinePath"`
	Cwd         string `json:"cwd"`
	StateRoot   string `json:"stateRoot"`
	IssueRef    string `json:"issueRef"`
}

func readCutPlanning(runDir, issue string) (cutPlanning, error) {
	raw, err := os.ReadFile(filepath.Join(runDir, "planning.json"))
	if err != nil {
		return cutPlanning{}, fmt.Errorf("read planning record for %s: %w", runDir, err)
	}
	var planning cutPlanning
	if err := json.Unmarshal(raw, &planning); err != nil {
		return cutPlanning{}, fmt.Errorf("decode planning record for %s: %w", runDir, err)
	}
	if planning.IssueRef != "" && planning.IssueRef != issue {
		return cutPlanning{}, fmt.Errorf("planning record names issue %s, not %s", planning.IssueRef, issue)
	}
	if strings.TrimSpace(planning.Cwd) == "" || strings.TrimSpace(planning.ConfigPath) == "" ||
		strings.TrimSpace(planning.MachinePath) == "" || strings.TrimSpace(planning.StateRoot) == "" {
		return cutPlanning{}, fmt.Errorf("planning record for %s lacks cwd, config, machine or state root", runDir)
	}
	if !filepath.IsAbs(planning.Cwd) || filepath.Clean(planning.Cwd) != planning.Cwd {
		return cutPlanning{}, fmt.Errorf("planning cwd %q is not a clean absolute path", planning.Cwd)
	}
	return planning, nil
}

func writeCutPrompt(storageRoot string, entry LaunchEntry, actor, reason, decidedAt, instructions string) (string, error) {
	project, number, ok := splitIssueRef(entry.Issue)
	if !ok {
		return "", fmt.Errorf("cut needs a canonical issue, got %q", entry.Issue)
	}
	dir := filepath.Join(storageRoot, project, number, "prompts")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("create prompt directory %s: %w", dir, err)
	}
	sum := sha256.Sum256([]byte(entry.Issue + ":" + decidedAt + ":" + instructions))
	target := filepath.Join(dir, fmt.Sprintf("cut-ticket-%d-%s.md", entry.Ticket, hex.EncodeToString(sum[:6])))
	body := fmt.Sprintf("# Operator cut instructions\n\nIssue: %s\nAuthorised by: %s\nReason: %s\nDecided at: %s\nPrevious ticket: %d\nPrevious route: %s\n\n%s\n",
		entry.Issue, actor, reason, decidedAt, entry.Ticket, entry.Path, strings.TrimSpace(instructions))
	return target, writeAtomicFile(target, []byte(body))
}

func writeAtomicFile(target string, body []byte) error {
	dir := filepath.Dir(target)
	temporary, err := os.CreateTemp(dir, ".write-*")
	if err != nil {
		return fmt.Errorf("create temporary file: %w", err)
	}
	temporaryName := temporary.Name()
	cleanup := func() {
		temporary.Close()
		os.Remove(temporaryName)
	}
	if err := temporary.Chmod(0o600); err != nil {
		cleanup()
		return err
	}
	if _, err := temporary.Write(body); err != nil {
		cleanup()
		return err
	}
	if err := temporary.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := temporary.Close(); err != nil {
		os.Remove(temporaryName)
		return err
	}
	if err := os.Rename(temporaryName, target); err != nil {
		os.Remove(temporaryName)
		return err
	}
	return nil
}
