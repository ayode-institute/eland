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
	"strings"
	"time"
)

// Config is the complete Eland configuration. There is deliberately no run-tree
// or ready-file discovery: the Sassaby root is the only input.
type Config struct {
	Root       string
	Interval   time.Duration
	StaleAfter time.Duration
	Cooldown   time.Duration
	Steer      Steerer
	Registry   Registry
	Clock      func() time.Time
	Host       string
	Run        string
	WakeText   func(step string, idle time.Duration) string
	Logger     *log.Logger
}

type instanceState struct {
	lastVerdict Verdict
	lastWake    time.Time
}

// Monitor is one Eland process's view of the instances that currently hold a
// Sassaby live claim.
type Monitor struct {
	cfg    Config
	states map[string]*instanceState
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
	if cfg.Interval <= 0 {
		return nil, fmt.Errorf("interval must be greater than zero")
	}
	if cfg.StaleAfter <= 0 {
		return nil, fmt.Errorf("stale-after must be greater than zero")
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
	return &Monitor{cfg: cfg, states: map[string]*instanceState{}}, nil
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
		}
	}
}

// Scan reads one snapshot of _live and the leaves it names.
func (m *Monitor) Scan(ctx context.Context) error {
	links, err := discoverLive(m.cfg.Root)
	if err != nil {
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
		live, _ := readLiveness(link.Leaf, session.Instance)
		supervision, _ := readSupervision(link.Leaf, session.Instance)
		verdict, reason := assess(m.now(), live, supervision, m.cfg.StaleAfter)
		key := link.Leaf + "\x00" + session.Instance
		seen[key] = true
		m.handle(ctx, key, link.Leaf, session, live, supervision, verdict, reason)
	}
	for key := range m.states {
		if !seen[key] {
			delete(m.states, key)
		}
	}
	return nil
}

// handle turns one verdict into at most one action or transition record.
func (m *Monitor) handle(ctx context.Context, key, leaf string, session SessionRow, live *LivenessRow, supervision *SupervisionRow, verdict Verdict, reason string) {
	state := m.states[key]
	if state == nil {
		state = &instanceState{}
		m.restore(leaf, session.Instance, state)
		m.states[key] = state
	}
	now := m.now()
	idle := time.Duration(0)
	lastProgress := ""
	pid := session.PID
	if live != nil {
		idle = time.Duration(live.IdleMs) * time.Millisecond
		lastProgress = live.LastProgressAt
		if live.PID > 0 {
			pid = live.PID
		}
	} else if supervision != nil && supervision.PID > 0 {
		pid = supervision.PID
	}
	switch verdict {
	case Healthy:
		if state.lastVerdict == Stalled || state.lastVerdict == Unobservable {
			m.record(leaf, recordInput{
				session: session, live: live, supervision: supervision, pid: pid,
				action: "recovered", verdict: verdict, idle: idle, lastProgress: lastProgress,
				message: fmt.Sprintf("Klipspringer for issue %s recovered at %s", session.Issue, session.Step),
				reason:  reason,
			})
		}
		state.lastWake = time.Time{}
	case Stalled:
		if now.Sub(state.lastWake) >= m.cfg.Cooldown {
			m.wake(ctx, leaf, session, live, supervision, idle, lastProgress, pid)
			state.lastWake = now
		}
	case Dead:
		if state.lastVerdict != Dead {
			m.record(leaf, recordInput{
				session: session, live: live, supervision: supervision, pid: pid,
				action: "dead", verdict: verdict, idle: idle, lastProgress: lastProgress,
				message: fmt.Sprintf("Klipspringer for issue %s is dead at %s; no wake", session.Issue, session.Step),
				reason:  reason,
			})
		}
	case Unobservable:
		if state.lastVerdict != Unobservable {
			m.record(leaf, recordInput{
				session: session, live: live, supervision: supervision, pid: pid,
				action: "unobservable", verdict: verdict, idle: idle, lastProgress: lastProgress,
				message: fmt.Sprintf("Klipspringer for issue %s is unobservable at %s: %s", session.Issue, session.Step, reason),
				reason:  reason,
			})
		}
	}
	state.lastVerdict = verdict
}

// wake issues the configured text and records the outcome. A refusal is a
// record, not a retry storm: the cooldown is consumed either way.
func (m *Monitor) wake(ctx context.Context, leaf string, session SessionRow, live *LivenessRow, supervision *SupervisionRow, idle time.Duration, lastProgress string, pid int) {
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
		return
	}
	output, err := m.cfg.Steer.Steer(ctx, session.ReadyFile, text)
	if ctx.Err() != nil {
		return
	}
	if err != nil {
		input.action = "wake-refused"
		input.outcome = "refused"
		input.reason = failureDetail(err, output)
		input.message = stuckMessage(session, idle, "wake refused: "+input.reason)
		m.record(leaf, input)
		return
	}
	input.action = "wake-issued"
	input.outcome = "issued"
	input.message = stuckMessage(session, idle, "issued wake")
	m.record(leaf, input)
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
		Outcome: input.outcome, Message: input.message, WakeText: input.wakeText,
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

func (m *Monitor) now() time.Time {
	return m.cfg.Clock()
}

// assess is the one health rule. The liveness verdict is authoritative for
// working/stalled; a fresh supervision row can only add the independent death
// answer. Missing or stale records are unobservable, never dead.
func assess(now time.Time, live *LivenessRow, supervision *SupervisionRow, staleAfter time.Duration) (Verdict, string) {
	if supervision != nil && fresh(now, supervision.TS, staleAfter) && !supervision.Alive {
		return Dead, "the supervisor reports the process is not alive"
	}
	if live == nil {
		return Unobservable, "no @liveness row for the instance"
	}
	if !fresh(now, live.TS, staleAfter) {
		return Unobservable, "the @liveness row is stale"
	}
	switch live.Verdict {
	case "working":
		return Healthy, ""
	case "stalled":
		return Stalled, ""
	case "dead":
		return Dead, "the liveness verdict is dead"
	default:
		return Unobservable, fmt.Sprintf("unknown liveness verdict %q", live.Verdict)
	}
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
