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
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// OrphanProcess is one verified process identity in a legacy orphan tree.
type OrphanProcess struct {
	PID        int    `json:"pid"`
	StartTicks uint64 `json:"startTicks"`
	BootID     string `json:"bootId"`
}

// OrphanCandidate is one Klipspringer run tree whose launcher parent is gone
// (reparented to PID 1). It is safe to signal only while the live process still
// matches this recorded identity and its run-config path.
type OrphanCandidate struct {
	PID        int             `json:"pid"`
	StartTicks uint64          `json:"startTicks"`
	BootID     string          `json:"bootId"`
	ParentPID  int             `json:"parentPid"`
	RunConfig  string          `json:"runConfig"`
	ReadyFile  string          `json:"readyFile,omitempty"`
	Issue      string          `json:"issue,omitempty"`
	Step       string          `json:"step,omitempty"`
	Reason     string          `json:"reason"`
	Tree       []OrphanProcess `json:"tree,omitempty"`
}

// OrphanCleanupRequest controls one cleanup pass. Without Apply it is a
// read-only listing; Apply signals only verified candidates.
type OrphanCleanupRequest struct {
	Apply bool  `json:"apply,omitempty"`
	Force bool  `json:"force,omitempty"`
	PIDs  []int `json:"pids,omitempty"`
}

// OrphanCleanupResult is the outcome for one candidate or requested PID.
type OrphanCleanupResult struct {
	Orphan  OrphanCandidate `json:"orphan"`
	Outcome string          `json:"outcome"`
	Message string          `json:"message,omitempty"`
}

type procStat struct {
	ppid  int
	state byte
	ticks uint64
}

func readProcStatAt(procRoot string, pid int) (procStat, error) {
	data, err := os.ReadFile(filepath.Join(procRoot, strconv.Itoa(pid), "stat"))
	if err != nil {
		return procStat{}, err
	}
	text := string(data)
	end := strings.LastIndexByte(text, ')')
	if end < 0 {
		return procStat{}, fmt.Errorf("malformed stat for pid %d", pid)
	}
	fields := strings.Fields(text[end+1:])
	if len(fields) < 20 {
		return procStat{}, fmt.Errorf("short stat for pid %d", pid)
	}
	ppid, err := strconv.Atoi(fields[1])
	if err != nil {
		return procStat{}, fmt.Errorf("non-numeric ppid for pid %d", pid)
	}
	ticks, err := strconv.ParseUint(fields[19], 10, 64)
	if err != nil {
		return procStat{}, fmt.Errorf("non-numeric start ticks for pid %d", pid)
	}
	return procStat{ppid: ppid, state: fields[0][0], ticks: ticks}, nil
}

func processArgsAt(procRoot string, pid int) ([]string, error) {
	data, err := os.ReadFile(filepath.Join(procRoot, strconv.Itoa(pid), "cmdline"))
	if err != nil {
		return nil, err
	}
	trimmed := strings.TrimRight(string(data), "\x00")
	if trimmed == "" {
		return nil, nil
	}
	return strings.Split(trimmed, "\x00"), nil
}

// klipspringerRunConfig recognizes `klipspringer run --run-config PATH` and
// refuses the owned-process guardian pseudo-command. The returned path is clean
// and absolute.
func klipspringerRunConfig(args []string) (string, bool) {
	program := -1
	for index, arg := range args {
		if strings.Contains(strings.ToLower(filepath.Base(arg)), "klipspringer") {
			program = index
			break
		}
	}
	if program < 0 || program+1 >= len(args) {
		return "", false
	}
	rest := args[program+1:]
	if len(rest) > 0 && rest[0] == "__guardian" {
		return "", false
	}
	hasRun := false
	for _, arg := range rest {
		if arg == "run" {
			hasRun = true
			break
		}
	}
	if !hasRun {
		return "", false
	}
	runConfig := flagValue(rest, "--run-config")
	if runConfig == "" || !filepath.IsAbs(runConfig) || filepath.Clean(runConfig) != runConfig {
		return "", false
	}
	return runConfig, true
}

type orphanReadyDocument struct {
	PID        int `json:"pid"`
	Supervisor *struct {
		PID            int    `json:"pid"`
		TicksSinceBoot string `json:"ticksSinceBoot"`
		BootID         string `json:"bootId"`
	} `json:"supervisor"`
}

// readyMatchesIdentity verifies the ready file's recorded supervisor identity
// against the process identity. A missing supervisor block or changed identity
// is always a mismatch.
func readyMatchesIdentity(body []byte, identity processIdentity) bool {
	var document orphanReadyDocument
	if json.Unmarshal(body, &document) != nil || document.Supervisor == nil {
		return false
	}
	ticks, err := strconv.ParseUint(strings.TrimSpace(document.Supervisor.TicksSinceBoot), 10, 64)
	if err != nil || ticks == 0 {
		return false
	}
	pid := document.Supervisor.PID
	if pid == 0 {
		pid = document.PID
	}
	if pid != identity.PID {
		return false
	}
	if document.PID != 0 && document.PID != identity.PID {
		return false
	}
	return ticks == identity.StartTicks && strings.TrimSpace(document.Supervisor.BootID) == identity.BootID
}

func descendantProcesses(procRoot string, root int) ([]OrphanProcess, error) {
	entries, err := os.ReadDir(procRoot)
	if err != nil {
		return nil, err
	}
	children := map[int][]int{}
	stats := map[int]procStat{}
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil || pid <= 0 {
			continue
		}
		stat, err := readProcStatAt(procRoot, pid)
		if err != nil {
			continue
		}
		stats[pid] = stat
		children[stat.ppid] = append(children[stat.ppid], pid)
	}
	for parent := range children {
		sort.Ints(children[parent])
	}
	seen := map[int]bool{root: true}
	queue := []int{root}
	out := make([]OrphanProcess, 0)
	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]
		for _, child := range children[current] {
			if seen[child] {
				continue
			}
			seen[child] = true
			queue = append(queue, child)
			if stat, ok := stats[child]; ok {
				switch stat.state {
				case 'Z', 'X', 'x':
					continue
				}
			}
			identity, err := readProcessIdentityFrom(procRoot, child)
			if err != nil {
				continue
			}
			out = append(out, OrphanProcess{PID: identity.PID, StartTicks: identity.StartTicks, BootID: identity.BootID})
		}
	}
	return out, nil
}

// discoverOrphans scans procRoot for legacy Klipspringer run trees whose
// launcher parent is dead (reparented to PID 1). A ready file, when present,
// must record the same supervisor identity; without one the identity captured
// from /proc is the record re-verified before every signal.
func discoverOrphans(procRoot string) ([]OrphanCandidate, error) {
	if strings.TrimSpace(procRoot) == "" {
		procRoot = "/proc"
	}
	entries, err := os.ReadDir(procRoot)
	if err != nil {
		return nil, err
	}
	self := os.Getpid()
	candidates := make([]OrphanCandidate, 0)
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil || pid <= 1 || pid == self {
			continue
		}
		args, err := processArgsAt(procRoot, pid)
		if err != nil || len(args) == 0 {
			continue
		}
		runConfig, ok := klipspringerRunConfig(args)
		if !ok {
			continue
		}
		stat, err := readProcStatAt(procRoot, pid)
		if err != nil || stat.ppid != 1 {
			continue
		}
		switch stat.state {
		case 'Z', 'X', 'x':
			continue
		}
		info, err := os.Stat(runConfig)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		body, err := os.ReadFile(runConfig)
		if err != nil {
			continue
		}
		var envelope struct {
			Options map[string]any `json:"options"`
		}
		if json.Unmarshal(body, &envelope) != nil || envelope.Options == nil {
			continue
		}
		identity, err := readProcessIdentityFrom(procRoot, pid)
		if err != nil {
			continue
		}
		if identity.StartTicks != stat.ticks {
			continue
		}
		issue, _ := envelope.Options["issue-ref"].(string)
		step, _ := envelope.Options["step"].(string)
		readyFile, _ := envelope.Options["ready-file"].(string)
		if strings.TrimSpace(readyFile) == "" {
			readyFile = filepath.Join(filepath.Dir(runConfig), "ready.json")
		}
		if !filepath.IsAbs(readyFile) || filepath.Clean(readyFile) != readyFile {
			continue
		}
		readyBody, readyErr := os.ReadFile(readyFile)
		if readyErr == nil {
			if !readyMatchesIdentity(readyBody, identity) {
				continue
			}
		} else if !errors.Is(readyErr, os.ErrNotExist) {
			continue
		}
		tree, err := descendantProcesses(procRoot, pid)
		if err != nil {
			continue
		}
		candidates = append(candidates, OrphanCandidate{
			PID: pid, StartTicks: identity.StartTicks, BootID: identity.BootID,
			ParentPID: stat.ppid, RunConfig: runConfig, ReadyFile: readyFile,
			Issue: issue, Step: step,
			Reason: "parent Hartebeest is gone (PPID 1) and this Klipspringer run tree is still alive",
			Tree:   tree,
		})
	}
	sort.Slice(candidates, func(left, right int) bool { return candidates[left].PID < candidates[right].PID })
	return candidates, nil
}

func (c *Controller) procRootPath() string {
	if c != nil && strings.TrimSpace(c.procRoot) != "" {
		return c.procRoot
	}
	return "/proc"
}

func (c *Controller) signalPID(pid int, sig syscall.Signal) error {
	if c != nil && c.signalProcess != nil {
		return c.signalProcess(pid, sig)
	}
	return syscall.Kill(pid, sig)
}

func orphanRootIdentity(candidate OrphanCandidate) processIdentity {
	return processIdentity{PID: candidate.PID, StartTicks: candidate.StartTicks, BootID: candidate.BootID}
}

func verifyOrphanAt(procRoot string, candidate OrphanCandidate) bool {
	identity := orphanRootIdentity(candidate)
	if !identity.matchesAt(procRoot) {
		return false
	}
	stat, err := readProcStatAt(procRoot, candidate.PID)
	if err != nil || stat.ppid != 1 || stat.ticks != candidate.StartTicks {
		return false
	}
	args, err := processArgsAt(procRoot, candidate.PID)
	if err != nil {
		return false
	}
	runConfig, ok := klipspringerRunConfig(args)
	if !ok || runConfig != candidate.RunConfig {
		return false
	}
	body, readyErr := os.ReadFile(candidate.ReadyFile)
	if readyErr == nil {
		return readyMatchesIdentity(body, identity)
	}
	return errors.Is(readyErr, os.ErrNotExist)
}

// CleanupOrphans lists or stops legacy orphaned Klipspringer run trees. It
// re-verifies the recorded process identity and dead-parent/run-config state
// before every signal; a recycled PID or live replacement is never signalled.
func (c *Controller) CleanupOrphans(ctx context.Context, request OrphanCleanupRequest) ([]OrphanCleanupResult, error) {
	if c == nil {
		return nil, fmt.Errorf("orphan cleanup needs a controller")
	}
	procRoot := c.procRootPath()
	candidates, err := discoverOrphans(procRoot)
	if err != nil {
		return nil, fmt.Errorf("scan %s: %w", procRoot, err)
	}
	results := make([]OrphanCleanupResult, 0)
	if len(request.PIDs) > 0 {
		byPID := map[int]OrphanCandidate{}
		for _, candidate := range candidates {
			byPID[candidate.PID] = candidate
		}
		seen := map[int]bool{}
		for _, pid := range request.PIDs {
			if seen[pid] {
				continue
			}
			seen[pid] = true
			candidate, ok := byPID[pid]
			if !ok {
				results = append(results, OrphanCleanupResult{
					Orphan: OrphanCandidate{PID: pid}, Outcome: "not-found",
					Message: "pid is not a verified legacy orphan with a dead parent and matching identity",
				})
				continue
			}
			result := c.cleanupOrphan(ctx, procRoot, candidate, request)
			results = append(results, result)
		}
		return results, nil
	}
	for _, candidate := range candidates {
		if ctx.Err() != nil {
			return results, ctx.Err()
		}
		results = append(results, c.cleanupOrphan(ctx, procRoot, candidate, request))
	}
	return results, nil
}

func (c *Controller) cleanupOrphan(ctx context.Context, procRoot string, candidate OrphanCandidate, request OrphanCleanupRequest) OrphanCleanupResult {
	result := OrphanCleanupResult{Orphan: candidate}
	if !request.Apply {
		result.Outcome = "listed"
		result.Message = candidate.Reason
		return result
	}
	if !verifyOrphanAt(procRoot, candidate) {
		result.Outcome = "refused"
		result.Message = "process identity, run config or dead-parent state changed; refusing to signal"
		return result
	}
	root := orphanRootIdentity(candidate)
	processes := map[int]processIdentity{root.PID: root}
	if tree, err := descendantProcesses(procRoot, candidate.PID); err == nil {
		candidate.Tree = tree
	}
	for _, item := range candidate.Tree {
		processes[item.PID] = processIdentity{PID: item.PID, StartTicks: item.StartTicks, BootID: item.BootID}
	}
	alive := func() []processIdentity {
		remaining := make([]processIdentity, 0)
		for _, identity := range processes {
			if identity.matchesAt(procRoot) {
				remaining = append(remaining, identity)
			}
		}
		sort.Slice(remaining, func(left, right int) bool { return remaining[left].PID < remaining[right].PID })
		return remaining
	}
	signalVerified := func(identity processIdentity, sig syscall.Signal) error {
		if !identity.matchesAt(procRoot) {
			return fmt.Errorf("pid %d is no longer the recorded process", identity.PID)
		}
		return c.signalPID(identity.PID, sig)
	}
	if err := signalVerified(root, syscall.SIGTERM); err != nil {
		result.Outcome = "error"
		result.Message = err.Error()
		return result
	}
	timeout := c.stopTimeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			result.Outcome = "error"
			result.Message = ctx.Err().Error()
			return result
		}
		if len(alive()) == 0 {
			result.Outcome = "stopped"
			return result
		}
		time.Sleep(25 * time.Millisecond)
	}
	remaining := alive()
	if len(remaining) == 0 {
		result.Outcome = "stopped"
		return result
	}
	if !request.Force {
		result.Outcome = "timeout"
		result.Message = fmt.Sprintf("verified tree still alive: %v", identityPIDs(remaining))
		return result
	}
	signalErrors := make([]string, 0)
	for _, identity := range remaining {
		if err := signalVerified(identity, syscall.SIGKILL); err != nil {
			signalErrors = append(signalErrors, err.Error())
		}
	}
	killDeadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(killDeadline) {
		if len(alive()) == 0 {
			result.Outcome = "forced"
			if len(signalErrors) > 0 {
				result.Message = strings.Join(signalErrors, "; ")
			}
			return result
		}
		time.Sleep(25 * time.Millisecond)
	}
	result.Outcome = "timeout"
	remaining = alive()
	message := fmt.Sprintf("verified tree still alive after SIGKILL: %v", identityPIDs(remaining))
	if len(signalErrors) > 0 {
		message += " (" + strings.Join(signalErrors, "; ") + ")"
	}
	result.Message = message
	return result
}

func identityPIDs(identities []processIdentity) []int {
	pids := make([]int, 0, len(identities))
	for _, identity := range identities {
		pids = append(pids, identity.PID)
	}
	return pids
}

func renderOrphanCleanup(results []OrphanCleanupResult) string {
	if len(results) == 0 {
		return "No verified legacy orphan processes found."
	}
	var out strings.Builder
	for index, item := range results {
		if index > 0 {
			out.WriteString("\n")
		}
		fmt.Fprintf(&out, "pid %d: %s", item.Orphan.PID, item.Outcome)
		if item.Orphan.Issue != "" {
			fmt.Fprintf(&out, " — %s", item.Orphan.Issue)
		}
		if item.Orphan.Step != "" {
			fmt.Fprintf(&out, " (%s)", item.Orphan.Step)
		}
		if item.Orphan.RunConfig != "" {
			fmt.Fprintf(&out, "\nrun config: %s", item.Orphan.RunConfig)
		}
		if len(item.Orphan.Tree) > 0 {
			entries := make([]string, 0, len(item.Orphan.Tree))
			for _, child := range item.Orphan.Tree {
				entries = append(entries, strconv.Itoa(child.PID))
			}
			fmt.Fprintf(&out, "\ntree pids: %s", strings.Join(entries, ", "))
		}
		if item.Message != "" {
			fmt.Fprintf(&out, "\n%s", item.Message)
		}
	}
	return out.String()
}
