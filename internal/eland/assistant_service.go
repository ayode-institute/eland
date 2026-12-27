// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package eland

import (
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ayode-institute/eland/internal/assistant"
)

// DefaultAssistantConfigPath names Eland's optional assistant configuration.
func DefaultAssistantConfigPath() (string, error) {
	return assistant.DefaultPath()
}

// LoadAssistantConfig reads the optional assistant configuration. An absent
// file is disabled, not an error; an unreadable or invalid file is refused.
func LoadAssistantConfig(path string) (assistant.Config, error) {
	if strings.TrimSpace(path) == "" {
		return assistant.Config{}, nil
	}
	clean, err := cleanAbsolute(path, "assistant config")
	if err != nil {
		return assistant.Config{}, err
	}
	config, err := assistant.Load(clean)
	if errors.Is(err, os.ErrNotExist) {
		return assistant.Config{}, nil
	}
	if err != nil {
		return assistant.Config{}, err
	}
	return config, nil
}

// AssistantService resolves an answerable question from Eland's own queue and
// escalation records and owns the Klipspringer assistant session. Oribi calls
// this service over MCP; it never supplies paths, launch envelopes or model
// configuration.
type AssistantService struct {
	manager      *assistant.Manager
	queue        *LaunchQueue
	registry     Registry
	monitor      *Monitor
	registryRoot string
	host         string
	run          string
	logger       *log.Logger
	now          func() time.Time
}

// NewAssistantService creates the service for one Eland process. The launch
// queue may be nil; Start then refuses because it cannot resolve a ticket.
func NewAssistantService(config assistant.Config, storageRoot string, queue *LaunchQueue, registry Registry, monitor *Monitor, registryRoot, host, run string, logger *log.Logger) (*AssistantService, error) {
	if logger == nil {
		logger = log.Default()
	}
	manager, err := assistant.NewManager(config, storageRoot, logger)
	if err != nil {
		return nil, err
	}
	return &AssistantService{
		manager: manager, queue: queue, registry: registry, monitor: monitor,
		registryRoot: registryRoot, host: host, run: run, logger: logger, now: time.Now,
	}, nil
}

// Close stops every assistant session Eland owns.
func (s *AssistantService) Close() {
	if s != nil && s.manager != nil {
		s.manager.Close()
	}
}

// Start resolves one answerable ticket and starts or reopens its assistant.
func (s *AssistantService) Start(ticket uint64, correlationID, issue string) (assistant.Status, error) {
	if s == nil || s.manager == nil {
		return assistant.Status{}, errors.New("assistant is disabled")
	}
	target, err := s.resolveTarget(ticket, correlationID, issue)
	if err != nil {
		return assistant.Status{}, err
	}
	status, err := s.manager.Start(target)
	if err != nil {
		return assistant.Status{}, err
	}
	s.audit("assistant-start", "issued", fmt.Sprintf("Started assistant %s for ticket %d", status.SessionID, ticket), status)
	return status, nil
}

// Send delivers one operator message to an assistant session.
func (s *AssistantService) Send(sessionID, text string) (assistant.Status, error) {
	if s == nil || s.manager == nil {
		return assistant.Status{}, errors.New("assistant is disabled")
	}
	status, err := s.manager.Send(sessionID, text)
	if err != nil {
		return status, err
	}
	s.audit("assistant-send", "issued", "Sent operator message to assistant "+sessionID, status)
	return status, nil
}

// Stop terminates one assistant session.
func (s *AssistantService) Stop(sessionID string) (assistant.Status, error) {
	if s == nil || s.manager == nil {
		return assistant.Status{}, errors.New("assistant is disabled")
	}
	status, err := s.manager.Stop(sessionID)
	if err != nil {
		return status, err
	}
	s.audit("assistant-stop", "stopped", "Stopped assistant "+sessionID, status)
	return status, nil
}

// Status returns one assistant session snapshot.
func (s *AssistantService) Status(sessionID string) (assistant.Status, error) {
	if s == nil || s.manager == nil {
		return assistant.Status{}, errors.New("assistant is disabled")
	}
	return s.manager.Status(sessionID)
}

// Select records the option the operator chose before submitting its answer.
func (s *AssistantService) Select(sessionID, label, answer string) error {
	if s == nil || s.manager == nil {
		return errors.New("assistant is disabled")
	}
	if err := s.manager.Select(sessionID, label, answer); err != nil {
		return err
	}
	if status, err := s.manager.Status(sessionID); err == nil {
		s.audit("assistant-select", "selected", "Operator selected an assistant option in "+sessionID, status)
	}
	return nil
}

// resolveTarget derives the assistant target from Eland's queue row and the
// versioned escalation record the writer already published. A bare decision
// suspension, a lease wait, or a ticket with a live process is refused here.
func (s *AssistantService) resolveTarget(ticket uint64, correlationID, issue string) (assistant.Target, error) {
	if ticket == 0 {
		return assistant.Target{}, errors.New("ticket is required")
	}
	if s.queue == nil {
		return assistant.Target{}, errors.New("launch queue is disabled")
	}
	entry, ok := s.queue.Lookup(fmt.Sprintf("ticket:%d", ticket))
	if !ok {
		return assistant.Target{}, fmt.Errorf("no queue entry for ticket %d", ticket)
	}
	if supplied := strings.TrimSpace(issue); supplied != "" && supplied != entry.Issue {
		return assistant.Target{}, fmt.Errorf("ticket %d belongs to issue %s, not %s", ticket, entry.Issue, supplied)
	}
	if terminalLaunchStatus(entry.Status) {
		return assistant.Target{}, fmt.Errorf("ticket %d is already terminal", ticket)
	}
	if entry.PID > 0 {
		return assistant.Target{}, fmt.Errorf("ticket %d is owned by a live Hartebeest process (pid %d); stop it first", ticket, entry.PID)
	}
	if entry.Status != LaunchStatusSuspended || entry.Suspension == nil {
		return assistant.Target{}, fmt.Errorf("ticket %d is %s, not suspended for a human decision", ticket, entry.Status)
	}
	escalation, err := readAnswerEscalation(entry.Suspension)
	if err != nil {
		return assistant.Target{}, fmt.Errorf("ticket %d is not an answerable question: %v", ticket, err)
	}
	if supplied := strings.TrimSpace(correlationID); supplied != "" && supplied != escalation.CorrelationID {
		return assistant.Target{}, fmt.Errorf("correlationId %q does not match the escalation %q", supplied, escalation.CorrelationID)
	}
	reference := strings.TrimSpace(entry.Suspension.DecisionRef)
	stepDir := filepath.Dir(reference)
	launchFile := filepath.Join(stepDir, "launch.json")
	if _, err := os.Stat(launchFile); err != nil {
		return assistant.Target{}, fmt.Errorf("requesting step launch %s: %v", launchFile, err)
	}
	step := strings.TrimSpace(escalation.Step)
	if step == "" {
		step = filepath.Base(stepDir)
	}
	target := assistant.Target{
		Issue: entry.Issue, Ticket: entry.Ticket, Step: step, State: entry.State,
		CorrelationID: escalation.CorrelationID, Question: escalation.Question,
		Finding: entry.Suspension.Finding, DecisionRef: reference,
		StepDir: stepDir, LaunchFile: launchFile,
	}
	if existingFile(filepath.Join(stepDir, "question.json")) {
		target.QuestionRecord = filepath.Join(stepDir, "question.json")
	}
	if existingFile(filepath.Join(stepDir, "query.response.json")) {
		target.ResponseRecord = filepath.Join(stepDir, "query.response.json")
	}
	return target, nil
}

func existingFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

func (s *AssistantService) audit(action, outcome, message string, status assistant.Status) {
	if s.registry == nil || s.registryRoot == "" || status.Issue == "" {
		return
	}
	leaf := derivedRegistryLeaf(s.registryRoot, status.Issue)
	if leaf == "" {
		return
	}
	row := InterventionRow{
		V: 1, TS: formatInstant(s.now()), Issue: status.Issue, Run: s.run, Host: s.host,
		Step: status.Step, Action: action, Outcome: outcome, Message: message,
		TargetSessionID: status.SessionID, TargetPID: status.PID, Source: "mcp",
		Reason: fmt.Sprintf("ticket %d", status.Ticket),
	}
	if err := s.registry.Append(leaf, row); err != nil {
		s.logger.Printf("eland: append @interventions %s for %s: %v", action, leaf, err)
	}
}
