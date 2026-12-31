// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package eland

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// DefaultProgressStaleAfter is the default age of the last model/tool progress
// after which a fresh working liveness heartbeat is classified stalled.
const DefaultProgressStaleAfter = 20 * time.Minute

// Config is the complete Eland configuration. There is deliberately no run-tree
// or ready-file discovery: the Sassaby root and the optional storage root are the
// only inputs.
type Config struct {
	Root               string
	StorageRoot        string
	Interval           time.Duration
	StaleAfter         time.Duration
	ProgressStaleAfter time.Duration
	Cooldown           time.Duration
	Steer              Steerer
	Registry           Registry
	Clock              func() time.Time
	Host               string
	Run                string
	WakeText           func(step string, idle time.Duration) string
	Logger             *log.Logger
	// OnTick runs after each scan, for host work that must be re-asserted rather
	// than started once: the queue worker must be brought back if it dies, and a
	// startup-only ensure would leave a host that looks healthy with nothing
	// draining. A failure is logged by the callback and never aborts the monitor.
	OnTick func()
}

type instanceState struct {
	liveKey    string
	leaf       string
	session    SessionRow
	verdict    Verdict
	idle       time.Duration
	lastAction string
	actionAt   time.Time
	outcome    string
	message    string

	state           string
	sessionID       string
	model           *ModelRef
	lastProgressAt  string
	livenessTS      string
	supervisionTS   string
	stateDir        string
	stateSource     string
	targetRun       string
	targetHost      string
	targetPID       int
	targetSessionID string
	controlState    string
	controlPending  []string

	lastVerdict Verdict
	lastWake    time.Time
}

// InstanceState is one instance in a monitor snapshot.
type InstanceState struct {
	LiveKey          string                  `json:"liveKey,omitempty"`
	Leaf             string                  `json:"leaf"`
	Issue            string                  `json:"issue"`
	Step             string                  `json:"step"`
	Instance         string                  `json:"instance"`
	Agent            string                  `json:"agent"`
	ReadyFile        string                  `json:"readyFile,omitempty"`
	TargetRun        string                  `json:"targetRun,omitempty"`
	TargetHost       string                  `json:"targetHost,omitempty"`
	TargetPID        int                     `json:"targetPid,omitempty"`
	SupervisorPID    int                     `json:"supervisorPid,omitempty"`
	State            string                  `json:"state,omitempty"`
	SessionID        string                  `json:"sessionId,omitempty"`
	Model            *ModelRef               `json:"model,omitempty"`
	Verdict          string                  `json:"verdict"`
	IdleMs           int64                   `json:"idleMs"`
	LastProgress     string                  `json:"lastProgressAt,omitempty"`
	LivenessTS       string                  `json:"livenessTs,omitempty"`
	Supervision      string                  `json:"supervisionTs,omitempty"`
	StateDir         string                  `json:"stateDir,omitempty"`
	StateSource      string                  `json:"stateSource,omitempty"`
	LastAction       string                  `json:"lastAction,omitempty"`
	LastActionAt     string                  `json:"lastActionAt,omitempty"`
	LastOutcome      string                  `json:"lastOutcome,omitempty"`
	LastMessage      string                  `json:"lastMessage,omitempty"`
	CooldownMs       int64                   `json:"cooldownRemainingMs"`
	Paused           bool                    `json:"paused,omitempty"`
	ControlState     string                  `json:"controlState,omitempty"`
	ControlPendingOn []string                `json:"controlPendingOn,omitempty"`
	RouteState       string                  `json:"routeState,omitempty"`
	RouteOutcome     string                  `json:"routeOutcome,omitempty"`
	Status           *ReportedInstanceStatus `json:"status,omitempty"`
	StatusError      string                  `json:"statusError,omitempty"`
}

// StateSnapshot is the full monitor view returned by list_state.
type StateSnapshot struct {
	Version        string          `json:"version"`
	SassabyRoot    string          `json:"sassabyRoot"`
	StorageRoot    string          `json:"storageRoot,omitempty"`
	IntervalMs     int64           `json:"intervalMs"`
	StaleAfterMs   int64           `json:"staleAfterMs"`
	WakeCooldownMs int64           `json:"wakeCooldownMs"`
	StartedAt      string          `json:"startedAt"`
	LastScanAt     string          `json:"lastScanAt,omitempty"`
	LastScanError  string          `json:"lastScanError,omitempty"`
	Instances      []InstanceState `json:"instances"`
	Hartebeest     []HartebeestRun `json:"hartebeest,omitempty"`
	// LaunchQueue is the recoverable pending-launch queue, when enabled.
	LaunchQueue *LaunchQueueStatus `json:"launchQueue,omitempty"`
}

// Monitor is one Eland process's view of the instances that currently hold a
// Sassaby live claim.
type Monitor struct {
	cfg Config

	scanMu        sync.Mutex
	mu            sync.Mutex
	states        map[string]*instanceState
	startedAt     time.Time
	lastScan      time.Time
	lastScanError string
	suppressed    map[string]time.Time
}

// New validates the daemon's inputs and returns an empty monitor.
func New(cfg Config) (*Monitor, error) {
	if !filepath.IsAbs(cfg.Root) || filepath.Clean(cfg.Root) != cfg.Root {
		return nil, fmt.Errorf("sassaby root must be a clean absolute path")
	}
	info, err := os.Stat(cfg.Root)
	if err != nil || !info.IsDir() {
		return nil, fmt.Errorf("sassaby root %q is not a readable directory", cfg.Root)
	}
	if cfg.StorageRoot != "" {
		if !filepath.IsAbs(cfg.StorageRoot) || filepath.Clean(cfg.StorageRoot) != cfg.StorageRoot {
			return nil, fmt.Errorf("storage root must be a clean absolute path")
		}
	}
	if cfg.Interval <= 0 {
		return nil, fmt.Errorf("interval must be greater than zero")
	}
	if cfg.StaleAfter <= 0 {
		return nil, fmt.Errorf("stale-after must be greater than zero")
	}
	if cfg.ProgressStaleAfter == 0 {
		cfg.ProgressStaleAfter = DefaultProgressStaleAfter
	}
	if cfg.ProgressStaleAfter < 0 {
		return nil, fmt.Errorf("progress-stale-after cannot be negative")
	}
	if cfg.Cooldown < 0 {
		return nil, fmt.Errorf("wake-cooldown cannot be negative")
	}
	if cfg.Steer == nil || cfg.Registry == nil {
		return nil, fmt.Errorf("a steerer and a registry are required")
	}
	if cfg.Clock == nil {
		cfg.Clock = time.Now
	}
	if cfg.Logger == nil {
		cfg.Logger = log.Default()
	}
	if cfg.Host == "" {
		cfg.Host, _ = os.Hostname()
	}
	if cfg.Run == "" {
		cfg.Run = fmt.Sprintf("%s/eland/%d", cfg.Host, os.Getpid())
	}
	if cfg.WakeText == nil {
		cfg.WakeText = defaultWakeText
	}
	return &Monitor{
		cfg:        cfg,
		states:     map[string]*instanceState{},
		startedAt:  cfg.Clock(),
		suppressed: map[string]time.Time{},
	}, nil
}

// Run scans immediately, then on the configured interval until ctx ends.
func (m *Monitor) Run(ctx context.Context) error {
	if err := m.Scan(ctx); err != nil && ctx.Err() == nil {
		m.cfg.Logger.Printf("eland: scan: %v", err)
	}
	ticker := time.NewTicker(m.cfg.Interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			if err := m.Scan(ctx); err != nil && ctx.Err() == nil {
				m.cfg.Logger.Printf("eland: scan: %v", err)
			}
			m.tick()
		}
	}
}

// tick runs the host's per-scan work.
func (m *Monitor) tick() {
	if m.cfg.OnTick == nil {
		return
	}
	m.cfg.OnTick()
}

// Scan reads one snapshot of _live and the leaves it names.
func (m *Monitor) Scan(ctx context.Context) error {
	m.scanMu.Lock()
	defer m.scanMu.Unlock()
	now := m.now()
	links, err := discoverLive(m.cfg.Root)
	if err != nil {
		m.setScanError(err)
		return fmt.Errorf("discover _live: %w", err)
	}
	seen := map[string]bool{}
	for _, link := range links {
		if ctx.Err() != nil {
			return nil
		}
		session, ok := readSession(link.Leaf, link.Key)
		if !ok {
			m.cfg.Logger.Printf("eland: %s: no @session ready row for this live key", link.Key)
			continue
		}
		if session.Issue == "" || session.Step == "" {
			m.cfg.Logger.Printf("eland: %s: @session ready row has no issue or step", link.Key)
			continue
		}
		key := link.Leaf + "\x00" + session.Instance
		seen[key] = true
		if m.isSuppressed(session.ReadyFile, now) {
			continue
		}
		stateDir := resolveStateDir(session, m.cfg.StorageRoot)
		live, liveOrigin := readLivenessSnapshot(link.Leaf, stateDir, session.Instance)
		supervision, supervisionOrigin := readSupervisionSnapshot(link.Leaf, stateDir, session.Instance)
		control, _ := readLatestControl(link.Leaf, session.Instance)
		verdict, reason := assess(now, live, supervision, m.cfg.StaleAfter, m.cfg.ProgressStaleAfter)
		source := combineStateSource(liveOrigin, supervisionOrigin)
		m.handle(ctx, key, link.Leaf, stateDir, source, session, live, supervision, control, verdict, reason)
	}
	m.finishScan(seen, now)
	return nil
}

// Suppress skips an instance until the given instant. Stop calls it before
// signalling so a scan cannot wake an instance that is already shutting down.
func (m *Monitor) Suppress(readyFile string, until time.Time) {
	if strings.TrimSpace(readyFile) == "" {
		return
	}
	m.mu.Lock()
	m.suppressed[readyFile] = until
	m.mu.Unlock()
}

// Snapshot copies the current monitor state for list_state/list_instances.
func (m *Monitor) Snapshot() StateSnapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	snapshot := StateSnapshot{
		Version:        Version,
		SassabyRoot:    m.cfg.Root,
		StorageRoot:    m.cfg.StorageRoot,
		IntervalMs:     m.cfg.Interval.Milliseconds(),
		StaleAfterMs:   m.cfg.StaleAfter.Milliseconds(),
		WakeCooldownMs: m.cfg.Cooldown.Milliseconds(),
		StartedAt:      formatInstant(m.startedAt),
		LastScanAt:     instantOrEmpty(m.lastScan),
		LastScanError:  m.lastScanError,
		Instances:      make([]InstanceState, 0, len(m.states)),
	}
	for _, state := range m.states {
		snapshot.Instances = append(snapshot.Instances, m.snapshotInstance(state, now))
	}
	sort.Slice(snapshot.Instances, func(left, right int) bool {
		a, b := snapshot.Instances[left], snapshot.Instances[right]
		if a.Issue != b.Issue {
			return a.Issue < b.Issue
		}
		if a.Step != b.Step {
			return a.Step < b.Step
		}
		return a.Instance < b.Instance
	})
	return snapshot
}

// Instances is the lightweight instance list.
func (m *Monitor) Instances() []InstanceState {
	return m.Snapshot().Instances
}

func (m *Monitor) snapshotInstance(state *instanceState, now time.Time) InstanceState {
	instance := InstanceState{
		LiveKey: state.liveKey, Leaf: state.leaf,
		Issue: state.session.Issue, Step: state.session.Step,
		Instance: state.session.Instance, Agent: state.session.Agent,
		ReadyFile: state.session.ReadyFile,
		TargetRun: state.targetRun, TargetHost: state.targetHost, TargetPID: state.targetPID,
		State: state.state, SessionID: state.sessionID, Model: state.model,
		Verdict: string(state.verdict), IdleMs: state.idle.Milliseconds(),
		LastProgress: state.lastProgressAt, LivenessTS: state.livenessTS, Supervision: state.supervisionTS,
		StateDir: state.stateDir, StateSource: state.stateSource,
		ControlState: state.controlState, ControlPendingOn: append([]string(nil), state.controlPending...),
		LastAction: state.lastAction, LastActionAt: instantOrEmpty(state.actionAt),
		LastOutcome: state.outcome, LastMessage: state.message,
	}
	if state.verdict == Stalled && !state.lastWake.IsZero() {
		remaining := m.cfg.Cooldown - now.Sub(state.lastWake)
		if remaining > 0 {
			instance.CooldownMs = remaining.Milliseconds()
		}
	}
	return instance
}

// handle turns one verdict into at most one action or transition record.
func (m *Monitor) handle(ctx context.Context, key, leaf, stateDir, stateSource string, session SessionRow, live *LivenessRow, supervision *SupervisionRow, control *ControlRow, verdict Verdict, reason string) {
	state, created := m.stateFor(key)
	if created {
		m.restore(leaf, session.Instance, state)
	}
	lastVerdict, lastWake := m.verdictAndWake(state)
	now := m.now()
	idle := time.Duration(0)
	lastProgress := ""
	pid := session.PID
	if live != nil {
		if measured, ok := progressIdle(now, live); ok {
			idle = measured
		} else {
			idle = time.Duration(live.IdleMs) * time.Millisecond
		}
		lastProgress = live.LastProgressAt
		if live.PID > 0 {
			pid = live.PID
		}
	} else if supervision != nil && supervision.PID > 0 {
		pid = supervision.PID
	}
	m.updateState(state, leaf, stateDir, stateSource, session, live, supervision, control, verdict, idle, lastProgress)
	switch verdict {
	case Healthy:
		if lastVerdict == Stalled || lastVerdict == Paused || lastVerdict == Unobservable {
			message := fmt.Sprintf("Klipspringer for issue %s recovered at %s", session.Issue, session.Step)
			m.record(leaf, recordInput{
				session: session, live: live, supervision: supervision, pid: pid,
				action: "recovered", verdict: verdict, idle: idle, lastProgress: lastProgress,
				message: message, reason: reason,
			})
			m.remember(state, "recovered", now, "", message)
		}
		m.setWake(state, time.Time{})
	case Paused:
		m.setWake(state, time.Time{})
	case Stalled:
		if now.Sub(lastWake) >= m.cfg.Cooldown {
			action, outcome, message := m.wake(ctx, leaf, session, live, supervision, idle, lastProgress, pid)
			if action != "" {
				m.remember(state, action, now, outcome, message)
				m.setWake(state, now)
			}
		}
	case Dead:
		if lastVerdict != Dead {
			message := fmt.Sprintf("Klipspringer for issue %s is dead at %s; no wake", session.Issue, session.Step)
			m.record(leaf, recordInput{
				session: session, live: live, supervision: supervision, pid: pid,
				action: "dead", verdict: verdict, idle: idle, lastProgress: lastProgress,
				message: message, reason: reason,
			})
			m.remember(state, "dead", now, "", message)
		}
	case Unobservable:
		if lastVerdict != Unobservable {
			message := fmt.Sprintf("Klipspringer for issue %s is unobservable at %s: %s", session.Issue, session.Step, reason)
			m.record(leaf, recordInput{
				session: session, live: live, supervision: supervision, pid: pid,
				action: "unobservable", verdict: verdict, idle: idle, lastProgress: lastProgress,
				message: message, reason: reason,
			})
			m.remember(state, "unobservable", now, "", message)
		}
	}
	m.setVerdict(state, verdict)
}

// wake issues the configured text and records the outcome. A refusal is a
// record, not a retry storm: the cooldown is consumed either way.
func (m *Monitor) wake(ctx context.Context, leaf string, session SessionRow, live *LivenessRow, supervision *SupervisionRow, idle time.Duration, lastProgress string, pid int) (string, string, string) {
	text := m.cfg.WakeText(session.Step, idle)
	input := recordInput{
		session: session, live: live, supervision: supervision, pid: pid,
		verdict: Stalled, idle: idle, lastProgress: lastProgress, wakeText: text,
	}
	if strings.TrimSpace(session.ReadyFile) == "" {
		input.action = "wake-refused"
		input.outcome = "refused"
		input.reason = "no readyFile recorded in @session"
		input.message = stuckMessage(session, idle, "wake refused: "+input.reason)
		m.record(leaf, input)
		return input.action, input.outcome, input.message
	}
	output, err := m.cfg.Steer.Steer(ctx, session.ReadyFile, text)
	if ctx.Err() != nil {
		return "", "", ""
	}
	if err != nil {
		input.action = "wake-refused"
		input.outcome = "refused"
		input.reason = failureDetail(err, output)
		input.message = stuckMessage(session, idle, "wake refused: "+input.reason)
		m.record(leaf, input)
		return input.action, input.outcome, input.message
	}
	input.action = "wake-issued"
	input.outcome = "issued"
	input.message = stuckMessage(session, idle, "issued wake")
	m.record(leaf, input)
	return input.action, input.outcome, input.message
}

type recordInput struct {
	session      SessionRow
	live         *LivenessRow
	supervision  *SupervisionRow
	pid          int
	action       string
	verdict      Verdict
	idle         time.Duration
	lastProgress string
	wakeText     string
	outcome      string
	reason       string
	message      string
}

// record appends one @interventions row. A write failure is a daemon diagnostic,
// not a reason to stop supervising the other instances.
func (m *Monitor) record(leaf string, input recordInput) {
	targetRun, targetHost := input.session.Run, input.session.Host
	sessionID := ""
	if input.live != nil {
		sessionID = input.live.SessionID
	}
	if input.supervision != nil {
		if input.supervision.Run != "" {
			targetRun = input.supervision.Run
		}
		if input.supervision.Host != "" {
			targetHost = input.supervision.Host
		}
	}
	row := InterventionRow{
		V: 1, TS: formatInstant(m.now()),
		Issue: input.session.Issue, Run: m.cfg.Run, Host: m.cfg.Host,
		Step: input.session.Step, Instance: input.session.Instance, Agent: input.session.Agent,
		Action: input.action, Verdict: string(input.verdict),
		IdleMs: input.idle.Milliseconds(), LastProgressAt: input.lastProgress,
		TargetRun: targetRun, TargetHost: targetHost, TargetPID: input.pid, TargetSessionID: sessionID,
		ReadyFile: input.session.ReadyFile,
		Outcome:   input.outcome, Message: input.message, WakeText: input.wakeText,
		Reason: input.reason, Source: "@liveness+@supervision",
	}
	if err := m.cfg.Registry.Append(leaf, row); err != nil {
		m.cfg.Logger.Printf("eland: append @interventions for %s: %v", input.session.Instance, err)
	}
}

// restore reads the newest intervention for an instance so a restart inside the
// cooldown does not wake the same stuck instance again.
func (m *Monitor) restore(leaf, instance string, state *instanceState) {
	row, ok := readLatestIntervention(leaf, instance)
	if !ok {
		return
	}
	published, ok := parseInstant(row.TS)
	if !ok {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	switch row.Action {
	case "wake-issued", "wake-refused":
		state.lastVerdict = Stalled
		if m.now().Sub(published) < m.cfg.Cooldown {
			state.lastWake = published
		}
	case "recovered":
		state.lastVerdict = Healthy
	case "dead":
		state.lastVerdict = Dead
	case "unobservable":
		state.lastVerdict = Unobservable
	}
}

func (m *Monitor) stateFor(key string) (*instanceState, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	state := m.states[key]
	if state == nil {
		state = &instanceState{}
		m.states[key] = state
		return state, true
	}
	return state, false
}

func (m *Monitor) verdictAndWake(state *instanceState) (Verdict, time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return state.lastVerdict, state.lastWake
}

func (m *Monitor) updateState(state *instanceState, leaf, stateDir, stateSource string, session SessionRow, live *LivenessRow, supervision *SupervisionRow, control *ControlRow, verdict Verdict, idle time.Duration, lastProgress string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	state.liveKey = session.LiveKey
	state.leaf = leaf
	state.session = session
	state.verdict = verdict
	state.idle = idle
	state.state = ""
	state.sessionID = ""
	state.model = nil
	state.lastProgressAt = lastProgress
	state.livenessTS = ""
	state.supervisionTS = ""
	state.stateDir = stateDir
	state.stateSource = stateSource
	state.targetRun, state.targetHost, state.targetPID = session.Run, session.Host, session.PID
	state.targetSessionID = ""
	state.controlState = ""
	state.controlPending = nil
	if control != nil {
		state.controlState = control.State
		state.controlPending = append([]string(nil), control.PendingOn...)
	}
	if live != nil {
		state.state = live.State
		state.sessionID = live.SessionID
		if live.Model != nil {
			value := *live.Model
			state.model = &value
		}
		state.livenessTS = live.TS
		if live.PID > 0 {
			state.targetPID = live.PID
		}
		state.targetSessionID = live.SessionID
	}
	if supervision != nil {
		state.supervisionTS = supervision.TS
		if supervision.Run != "" {
			state.targetRun = supervision.Run
		}
		if supervision.Host != "" {
			state.targetHost = supervision.Host
		}
		if state.targetPID == 0 {
			state.targetPID = supervision.PID
		}
	}
}

func (m *Monitor) setVerdict(state *instanceState, verdict Verdict) {
	m.mu.Lock()
	state.lastVerdict = verdict
	m.mu.Unlock()
}

func (m *Monitor) setWake(state *instanceState, at time.Time) {
	m.mu.Lock()
	state.lastWake = at
	m.mu.Unlock()
}

func (m *Monitor) remember(state *instanceState, action string, at time.Time, outcome, message string) {
	m.mu.Lock()
	state.lastAction = action
	state.actionAt = at
	state.outcome = outcome
	state.message = message
	m.mu.Unlock()
}

func (m *Monitor) setScanError(err error) {
	m.mu.Lock()
	m.lastScanError = err.Error()
	m.mu.Unlock()
}

func (m *Monitor) finishScan(seen map[string]bool, now time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.lastScan = now
	m.lastScanError = ""
	for key := range m.states {
		if !seen[key] {
			delete(m.states, key)
		}
	}
	for readyFile, until := range m.suppressed {
		if !now.Before(until) {
			delete(m.suppressed, readyFile)
		}
	}
}

func (m *Monitor) isSuppressed(readyFile string, now time.Time) bool {
	if strings.TrimSpace(readyFile) == "" {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	until, ok := m.suppressed[readyFile]
	if !ok {
		return false
	}
	if !now.Before(until) {
		delete(m.suppressed, readyFile)
		return false
	}
	return true
}

func (m *Monitor) now() time.Time {
	return m.cfg.Clock()
}

func instantOrEmpty(at time.Time) string {
	if at.IsZero() {
		return ""
	}
	return formatInstant(at)
}

// assess is the one health rule. The liveness verdict is authoritative for
// working/stalled; a fresh supervision row can only add the independent death
// answer. Missing or stale records are unobservable, never dead.
func assess(now time.Time, live *LivenessRow, supervision *SupervisionRow, staleAfter, progressStaleAfter time.Duration) (Verdict, string) {
	if supervision != nil && fresh(now, supervision.TS, staleAfter) && !supervision.Alive {
		return Dead, "the supervisor reports the process is not alive"
	}
	if live == nil {
		return Unobservable, "no liveness record for the instance"
	}
	if !fresh(now, live.TS, staleAfter) {
		return Unobservable, "the liveness record is stale"
	}
	switch live.Verdict {
	case "working":
		// A fresh liveness row is only the process heartbeat. The writer updates
		// lastProgressAt on model and tool activity; a claimed working verdict
		// whose progress timestamp is older than the configured threshold is
		// stalled even while heartbeats continue.
		if progressStaleAfter > 0 {
			if idle, ok := progressIdle(now, live); ok && idle > progressStaleAfter {
				return Stalled, fmt.Sprintf("no agent progress for %s (lastProgressAt %s exceeds progress-stale-after %s); liveness heartbeat is fresh",
					idle.Round(time.Second), live.LastProgressAt, progressStaleAfter)
			}
		}
		return Healthy, ""
	case "paused":
		return Paused, ""
	case "stalled":
		return Stalled, ""
	case "dead":
		return Dead, "the liveness verdict is dead"
	default:
		return Unobservable, fmt.Sprintf("unknown liveness verdict %q", live.Verdict)
	}
}

// progressIdle measures the time since the last model/tool progress recorded on
// a liveness row. LastProgressAt is authoritative; IdleMs is the writer's
// measured duration and is the fallback for a row without a usable timestamp.
func progressIdle(now time.Time, live *LivenessRow) (time.Duration, bool) {
	if live == nil {
		return 0, false
	}
	if at, ok := parseInstant(live.LastProgressAt); ok {
		age := now.Sub(at)
		if age < 0 {
			age = 0
		}
		return age, true
	}
	if live.IdleMs > 0 {
		return time.Duration(live.IdleMs) * time.Millisecond, true
	}
	return 0, false
}

func defaultWakeText(step string, idle time.Duration) string {
	return fmt.Sprintf(
		"You appear stalled at step %s (no progress for %s). If you are still working, report the current activity. If you are blocked, state the blocker and the smallest next action. Continue the step.",
		step, idle.Round(time.Second),
	)
}

func stuckMessage(session SessionRow, idle time.Duration, suffix string) string {
	return fmt.Sprintf("Klipspringer for issue %s stuck at %s (idle %s); %s",
		session.Issue, session.Step, idle.Round(time.Second), suffix)
}

func failureDetail(err error, output string) string {
	detail := strings.TrimSpace(output)
	if detail == "" {
		detail = err.Error()
	}
	return bounded(detail, commandDetail)
}
