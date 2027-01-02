// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package eland

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// HartebeestStart selects a Hartebeest run to launch. Exactly one of Run
// (resume an existing route), Route (start a new run) and Plan (author a route
// for an issue) is required.
type HartebeestStart struct {
	Run          string         `json:"run,omitempty"`
	Route        string         `json:"route,omitempty"`
	Plan         *AuthorRequest `json:"plan,omitempty"`
	LogPath      string         `json:"log_path,omitempty"`
	ProviderID   string         `json:"provider_id,omitempty"`
	Report       string         `json:"report,omitempty"`
	MaxDuration  string         `json:"max_duration,omitempty"`
	DecisionFile string         `json:"decision_file,omitempty"`
}

// HartebeestResult is the successful start response.
type HartebeestResult struct {
	PID             int              `json:"pid"`
	Mode            string           `json:"mode"`
	Run             string           `json:"run,omitempty"`
	Route           string           `json:"route,omitempty"`
	LogPath         string           `json:"logPath"`
	StartedAt       string           `json:"startedAt"`
	Issue           string           `json:"issue,omitempty"`
	Leaf            string           `json:"leaf,omitempty"`
	RuntimeVersions *RuntimeVersions `json:"runtimeVersions,omitempty"`
}

// HartebeestRun is one managed Hartebeest process in list_state.
type HartebeestRun struct {
	Run             string           `json:"run,omitempty"`
	Route           string           `json:"route,omitempty"`
	Mode            string           `json:"mode"`
	PID             int              `json:"pid"`
	LogPath         string           `json:"logPath"`
	StartedAt       string           `json:"startedAt"`
	Status          string           `json:"status"`
	ExitError       string           `json:"exitError,omitempty"`
	State           string           `json:"state,omitempty"`
	Step            string           `json:"step,omitempty"`
	Agent           string           `json:"agent,omitempty"`
	Outcome         string           `json:"outcome,omitempty"`
	Issue           string           `json:"issue,omitempty"`
	Leaf            string           `json:"leaf,omitempty"`
	Adopted         bool             `json:"adopted,omitempty"`
	RuntimeVersions *RuntimeVersions `json:"runtimeVersions,omitempty"`
}

// HartebeestStopRequest selects managed runs to stop.
type HartebeestStopRequest struct {
	Runs  []string `json:"runs,omitempty"`
	All   bool     `json:"all,omitempty"`
	Force bool     `json:"force,omitempty"`
}

// HartebeestStopResult is one target's outcome.
type HartebeestStopResult struct {
	Run     string `json:"run,omitempty"`
	Route   string `json:"route,omitempty"`
	PID     int    `json:"pid,omitempty"`
	Outcome string `json:"outcome"`
	// ProcessOutcome preserves the signal/process result when the overall
	// outcome is a lease problem (lease-release-timeout, ...).
	ProcessOutcome string           `json:"processOutcome,omitempty"`
	Message        string           `json:"message,omitempty"`
	Lease          *LeaseStopResult `json:"lease,omitempty"`
}

type managedHartebeest struct {
	key        string
	mode       string
	run        string
	route      string
	logPath    string
	pid        int
	identity   processIdentity
	versionsMu sync.Mutex
	versions   RuntimeVersions
	startedAt  time.Time
	leaf       string
	issue      string
	command    *exec.Cmd
	done       chan struct{}
	exitErr    error
	adopted    bool
}

// HartebeestController owns the Hartebeest runs Eland started. Hartebeest owns
// the Klipspringer steps; Eland observes those steps through the Sassaby _live
// claims, not by launching Klipspringer directly.
type HartebeestController struct {
	monitor      *Monitor
	registry     Registry
	binary       string
	host         string
	run          string
	startGrace   time.Duration
	stopTimeout  time.Duration
	logger       *log.Logger
	storageRoot  string
	registryRoot string
	leases       LeaseInspector
	limits       *ServerLimits
	// systemdRunLookup resolves the systemd-run executable when step cgroup
	// limits are configured. Tests replace it with a fake or a failure.
	systemdRunLookup func() (string, error)
	// versionOf resolves one executable path to its module version; tests
	// replace it so they do not rely on host-installed binaries.
	versionOf func(string) string
	mu        sync.Mutex
	runs      map[string]*managedHartebeest
}

// NewHartebeestController returns the controller for the configured binaries.
func NewHartebeestController(monitor *Monitor, registry Registry, binary, host, run string, startGrace, stopTimeout time.Duration, logger *log.Logger) *HartebeestController {
	if logger == nil {
		logger = log.Default()
	}
	return &HartebeestController{
		monitor: monitor, registry: registry, binary: binary,
		host: host, run: run, startGrace: startGrace, stopTimeout: stopTimeout,
		logger: logger, runs: map[string]*managedHartebeest{},
		systemdRunLookup: func() (string, error) { return exec.LookPath("systemd-run") },
		versionOf:        binaryModuleVersion,
	}
}

// SetServerLimits attaches the optional server-limits configuration. When step
// cgroup limits are configured, every launch is wrapped in a systemd-run user
// scope so the Hartebeest process itself is tracked with the configured limits.
func (c *HartebeestController) SetServerLimits(limits *ServerLimits) {
	c.limits = limits
}

// SetSystemdRunLookup replaces the systemd-run executable resolver. It is the
// test seam for faking or disabling systemd-run; a nil lookup restores the
// default exec.LookPath("systemd-run").
func (c *HartebeestController) SetSystemdRunLookup(lookup func() (string, error)) {
	if lookup == nil {
		lookup = func() (string, error) { return exec.LookPath("systemd-run") }
	}
	c.systemdRunLookup = lookup
}

// SetLeaseInspector attaches the store that answers whether a stopped run's
// lease was actually released. storageRoot resolves a run whose planning record
// carries no state directory.
func (c *HartebeestController) SetLeaseInspector(storageRoot string, inspector LeaseInspector) {
	c.storageRoot = storageRoot
	c.leases = inspector
}

// SetRegistryRoot names the Sassaby registry Eland derives issue leaves from
// and passes to Hartebeest's route author.
func (c *HartebeestController) SetRegistryRoot(root string) {
	c.registryRoot = root
}

// Start launches one Hartebeest run and returns after the short startup grace.
// The process is not tied to the MCP request and survives an Eland exit.
func (c *HartebeestController) Start(ctx context.Context, request HartebeestStart) (HartebeestResult, error) {
	hasRun := strings.TrimSpace(request.Run) != ""
	hasRoute := strings.TrimSpace(request.Route) != ""
	hasPlan := request.Plan != nil
	if hasRun && hasRoute || hasRun && hasPlan || hasRoute && hasPlan || !hasRun && !hasRoute && !hasPlan {
		return HartebeestResult{}, fmt.Errorf("start_instance takes exactly one of run, route or plan")
	}
	decisionFile := ""
	if strings.TrimSpace(request.DecisionFile) != "" {
		if !hasRun && !hasRoute {
			return HartebeestResult{}, fmt.Errorf("a decision file applies to a run or route resume")
		}
		clean, err := cleanAbsolute(strings.TrimSpace(request.DecisionFile), "decision file")
		if err != nil {
			return HartebeestResult{}, err
		}
		info, err := os.Stat(clean)
		if err != nil || !info.Mode().IsRegular() {
			return HartebeestResult{}, fmt.Errorf("decision file %q is not a regular file", clean)
		}
		decisionFile = clean
	}
	mode := "run"
	target := ""
	runDir := ""
	routePath := ""
	issue, leaf := "", ""
	var args []string
	switch {
	case hasPlan:
		mode = "plan"
		planArgs, err := c.planArgs(request.Plan)
		if err != nil {
			return HartebeestResult{}, err
		}
		target = request.Plan.Cwd
		runDir = target
		issue = request.Plan.Issue
		leaf = derivedRegistryLeaf(c.registryRoot, issue)
		args = planArgs
	case hasRun:
		mode = "resume"
		cleanRun, err := cleanAbsolute(request.Run, "run")
		if err != nil {
			return HartebeestResult{}, err
		}
		info, err := os.Stat(cleanRun)
		if err != nil || !info.IsDir() {
			return HartebeestResult{}, fmt.Errorf("run %q is not a directory", cleanRun)
		}
		runDir = cleanRun
		target = cleanRun
	case hasRoute:
		route, err := cleanAbsolute(request.Route, "route")
		if err != nil {
			return HartebeestResult{}, err
		}
		info, err := os.Stat(route)
		if err != nil || !info.Mode().IsRegular() {
			return HartebeestResult{}, fmt.Errorf("route %q is not a regular file", route)
		}
		target = route
		routePath = route
		runDir = filepath.Dir(route)
	}
	if !hasPlan {
		issue, leaf = readHartebeestLeaf(runDir)
	}
	logPath := request.LogPath
	if logPath == "" {
		switch {
		case hasPlan:
			logPath = filepath.Join(runDir, ".eland-plan.log")
		case hasRun:
			logPath = filepath.Join(runDir, "eland-hartebeest.log")
		default:
			logPath = target + ".eland.log"
		}
	}
	logPath, err := cleanAbsolute(logPath, "log_path")
	if err != nil {
		return HartebeestResult{}, err
	}

	c.mu.Lock()
	for _, existing := range c.runs {
		if existing.running() && (existing.run == target || existing.route == target || existing.key == target) {
			c.mu.Unlock()
			return HartebeestResult{}, fmt.Errorf("a Hartebeest run for %q is already running", target)
		}
	}
	c.mu.Unlock()

	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return HartebeestResult{}, fmt.Errorf("open log %q: %w", logPath, err)
	}
	if !hasPlan {
		args = []string{mode}
		if hasRun {
			args = append(args, "--run", runDir)
		} else {
			args = append(args, "--route", target)
		}
		args = append(args, "--accept", "evidence")
		if strings.TrimSpace(request.ProviderID) != "" {
			args = append(args, "--provider-id", request.ProviderID)
		}
		if strings.TrimSpace(request.Report) != "" {
			args = append(args, "--report", request.Report)
		}
		if strings.TrimSpace(request.MaxDuration) != "" {
			args = append(args, "--max-duration", request.MaxDuration)
		}
		if decisionFile != "" {
			args = append(args, "--decision-file", decisionFile)
		}
	}
	commandLine := c.binary
	argv := args
	wrappedInScope := false
	if c.limits != nil {
		cgroup, cgroupErr := c.launchCgroup(hasPlan, runDir, routePath, issue)
		if cgroupErr != nil {
			logFile.Close()
			return HartebeestResult{}, cgroupErr
		}
		if cgroup.HasLimits() {
			systemdRun, lookupErr := c.systemdRunLookup()
			if lookupErr != nil || strings.TrimSpace(systemdRun) == "" {
				logFile.Close()
				if lookupErr == nil {
					lookupErr = fmt.Errorf("executable was not found")
				}
				return HartebeestResult{}, fmt.Errorf("server limits are configured but systemd-run is unavailable: %v", lookupErr)
			}
			unit := newHartebeestSystemdUnit(mode, target, time.Now())
			slice := ""
			if HostMemoryLimitsConfigured(c.limits) {
				slice = HostSliceName
			}
			commandLine, argv = wrapCgroupCommand(systemdRun, c.binary, args, cgroup, unit, slice)
			wrappedInScope = true
		}
	}
	command := exec.Command(commandLine, argv...)
	if wrappedInScope {
		// The route already runs inside its bounded scope; nested stack-build
		// isolation must exec inside it instead of creating a sibling scope that
		// would escape the route's memory/CPU limits.
		command.Env = append(os.Environ(), "AYODE_BUILD_ISOLATION_ACTIVE=1")
	}
	if hasPlan {
		command.Dir = request.Plan.Cwd
	}
	command.Stdout = logFile
	command.Stderr = logFile
	if err := command.Start(); err != nil {
		logFile.Close()
		return HartebeestResult{}, fmt.Errorf("start Hartebeest: %w", err)
	}
	identity, identityErr := readProcessIdentity(command.Process.Pid)
	if identityErr != nil {
		_ = command.Process.Kill()
		_, _ = command.Process.Wait()
		logFile.Close()
		return HartebeestResult{}, fmt.Errorf("record Hartebeest process identity: %w", identityErr)
	}
	_ = logFile.Close()

	managed := &managedHartebeest{
		key: target, mode: mode, run: runDir, route: func() string {
			if hasRun || hasPlan {
				return ""
			}
			return target
		}(),
		logPath: logPath, pid: command.Process.Pid, identity: identity, startedAt: time.Now().UTC(),
		leaf: leaf, issue: issue, command: command, done: make(chan struct{}),
	}
	c.mu.Lock()
	c.runs[target] = managed
	c.mu.Unlock()
	go c.wait(managed)

	select {
	case <-managed.done:
		if mode == "plan" {
			// A refusal or a usage exit is a plan result, not a failed launch:
			// the scheduler reads the log and settles the ticket from it.
			return HartebeestResult{
				PID: managed.pid, Mode: mode, Run: target, LogPath: logPath,
				StartedAt: formatInstant(managed.startedAt), Issue: issue, Leaf: leaf,
				RuntimeVersions: managedVersions(managed),
			}, nil
		}
		reason := c.exitReason(managed, "Hartebeest exited during startup")
		c.failed(managed, reason)
		return HartebeestResult{}, fmt.Errorf("%s", reason)
	case <-ctx.Done():
		c.stopChild(managed, true)
		c.failed(managed, "start canceled: "+ctx.Err().Error())
		return HartebeestResult{}, ctx.Err()
	case <-time.After(c.startGrace):
	}

	message := fmt.Sprintf("Started Hartebeest %s for %s (pid %d)", mode, target, managed.pid)
	if managed.issue != "" {
		message = fmt.Sprintf("Started Hartebeest %s for issue %s (pid %d)", mode, managed.issue, managed.pid)
	}
	if managed.leaf != "" {
		row := InterventionRow{
			V: 1, TS: formatInstant(time.Now()),
			Issue: managed.issue, Run: c.run, Host: c.host,
			Action: "start-issued", Outcome: "issued", Message: message,
			TargetRun: managed.run, TargetPID: managed.pid, Source: "mcp",
			Reason: fmt.Sprintf("%s %s", mode, target),
		}
		if err := c.registry.Append(managed.leaf, row); err != nil {
			c.logger.Printf("eland: append @interventions Hartebeest start for %s: %v", managed.leaf, err)
		}
	}
	// Hartebeest starts a Klipspringer step; refresh the _live view shortly.
	if c.monitor != nil {
		go func() {
			timer := time.NewTimer(2 * time.Second)
			defer timer.Stop()
			select {
			case <-timer.C:
				if err := c.monitor.Scan(context.Background()); err != nil {
					c.logger.Printf("eland: post-Hartebeest-start scan: %v", err)
				}
			case <-managed.done:
			}
		}()
	}
	return HartebeestResult{
		PID: managed.pid, Mode: mode, Run: managed.run, Route: managed.route,
		LogPath: managed.logPath, StartedAt: formatInstant(managed.startedAt),
		Issue: managed.issue, Leaf: managed.leaf,
		RuntimeVersions: managedVersions(managed),
	}, nil
}

// launchCgroup selects the cgroup profile for one Hartebeest launch from the
// machine-declared workloadCGroup on the current or entry state. A plan launch
// uses the default profile. A missing configured profile fails closed.
func (c *HartebeestController) launchCgroup(hasPlan bool, runDir, routePath, issue string) (CgroupLimits, error) {
	if c == nil || c.limits == nil || len(c.limits.WorkloadCGroups) == 0 {
		return CgroupLimits{}, nil
	}
	profile := DefaultWorkloadCGroup
	if !hasPlan {
		route := strings.TrimSpace(routePath)
		if route == "" && strings.TrimSpace(runDir) != "" {
			route = filepath.Join(runDir, "route.accepted.json")
		}
		if workload, _ := readDeclaredWorkloadControls(runDir, route, issue, c.storageRoot, ""); strings.TrimSpace(workload) != "" {
			profile = strings.TrimSpace(workload)
		}
	}
	cgroup, ok := c.limits.WorkloadCGroups[profile]
	if !ok {
		return CgroupLimits{}, fmt.Errorf("server-limits: workloadCGroup %q is not configured", profile)
	}
	return cgroup, nil
}

// wrapCgroupCommand builds the systemd-run --user --scope invocation that
// executes binary in place with the configured cgroup properties. --scope
// execs the command rather than forking a daemon, so exec.Cmd's PID remains the
// Hartebeest PID; stdout/stderr, working directory, environment and arguments
// are preserved.
func wrapCgroupCommand(systemdRun, binary string, args []string, cgroup CgroupLimits, unit, slice string) (string, []string) {
	argv := []string{"--user", "--scope", "--quiet"}
	if value := strings.TrimSpace(slice); value != "" {
		argv = append(argv, "--slice="+value)
	}
	if name := strings.TrimSpace(unit); name != "" {
		argv = append(argv, "--unit="+name)
	}
	for _, property := range cgroupProperties(cgroup) {
		argv = append(argv, "--property="+property)
	}
	argv = append(argv, "--", binary)
	argv = append(argv, args...)
	return systemdRun, argv
}

func cgroupProperties(cgroup CgroupLimits) []string {
	properties := make([]string, 0, 5)
	if value := strings.TrimSpace(cgroup.MemoryHigh); value != "" {
		properties = append(properties, "MemoryHigh="+value)
	}
	if value := strings.TrimSpace(cgroup.MemoryMax); value != "" {
		properties = append(properties, "MemoryMax="+value)
	}
	if value := strings.TrimSpace(cgroup.MemorySwapMax); value != "" {
		properties = append(properties, "MemorySwapMax="+value)
	}
	if cgroup.CPUQuotaPercent > 0 {
		properties = append(properties, fmt.Sprintf("CPUQuota=%d%%", cgroup.CPUQuotaPercent))
	}
	if cgroup.TasksMax > 0 {
		properties = append(properties, fmt.Sprintf("TasksMax=%d", cgroup.TasksMax))
	}
	return properties
}

// newHartebeestSystemdUnit returns a sanitized, collision-resistant scope unit
// name for one launch.
func newHartebeestSystemdUnit(mode, target string, at time.Time) string {
	return fmt.Sprintf("eland-hartebeest-%s-%s-%d-%d",
		systemdUnitComponent(mode), systemdUnitComponent(filepath.Base(target)), os.Getpid(), at.UnixNano())
}

func systemdUnitComponent(value string) string {
	var builder strings.Builder
	for _, character := range strings.ToLower(strings.TrimSpace(value)) {
		switch {
		case character >= 'a' && character <= 'z',
			character >= '0' && character <= '9',
			character == '-', character == '_', character == '.':
			builder.WriteRune(character)
		default:
			builder.WriteByte('-')
		}
	}
	component := strings.Trim(builder.String(), "-.")
	if len(component) > 32 {
		component = component[:32]
	}
	if component == "" {
		return "launch"
	}
	return component
}

// planArgs validates one authoring request and builds the Hartebeest plan
// invocation. Relative config, machine and optional input paths resolve against
// the authoring working directory; the recorded path is stored as given.
func (c *HartebeestController) planArgs(plan *AuthorRequest) ([]string, error) {
	if plan == nil {
		return nil, fmt.Errorf("plan request is required")
	}
	if strings.TrimSpace(c.registryRoot) == "" {
		return nil, fmt.Errorf("route authoring needs a Sassaby registry root")
	}
	if strings.TrimSpace(c.storageRoot) == "" {
		return nil, fmt.Errorf("route authoring needs a storage root")
	}
	cwd, err := cleanAbsolute(plan.Cwd, "authoring working directory")
	if err != nil {
		return nil, err
	}
	if info, err := os.Stat(cwd); err != nil || !info.IsDir() {
		return nil, fmt.Errorf("authoring working directory %q is not a directory", cwd)
	}
	issue := strings.TrimSpace(plan.Issue)
	if issue == "" {
		return nil, fmt.Errorf("route authoring needs an issue")
	}
	config, err := planInput(plan.Config, cwd, "config", true)
	if err != nil {
		return nil, err
	}
	machine, err := planInput(plan.Machine, cwd, "machine", true)
	if err != nil {
		return nil, err
	}
	promptPath, err := planInput(plan.PromptFile, cwd, "prompt file", true)
	if err != nil {
		return nil, err
	}
	prompt, err := os.ReadFile(promptPath)
	if err != nil {
		return nil, fmt.Errorf("read authoring prompt %q: %w", promptPath, err)
	}
	if len(prompt) > 2<<20 {
		return nil, fmt.Errorf("authoring prompt exceeds 2 MiB")
	}
	stateRoot, err := cleanAbsolute(plan.StateRoot, "state root")
	if err != nil {
		return nil, err
	}
	args := []string{
		"plan", "--config", config, "--machine", machine,
		"--cwd", cwd, "--state-root", stateRoot,
		"--sassaby-root", c.registryRoot, "--storage-root", c.storageRoot,
		"--planning-issue", issue, "--prompt", string(prompt),
	}
	if strings.TrimSpace(c.registryRoot) != "" {
		args = append(args, "--registry-root", c.registryRoot)
	}
	for _, optional := range []struct {
		value string
		flag  string
	}{
		{plan.ContextFile, "--context"},
		{plan.SurfaceManifest, "--surface-manifest"},
	} {
		if strings.TrimSpace(optional.value) == "" {
			continue
		}
		path, err := planInput(optional.value, cwd, optional.flag, false)
		if err != nil {
			return nil, err
		}
		args = append(args, optional.flag, path)
	}
	provider := strings.TrimSpace(plan.ProviderID)
	if provider != "" && provider != "blesbok" && provider != "modelrouter" {
		return nil, fmt.Errorf("provider %q must be blesbok or modelrouter", provider)
	}
	if provider != "" {
		args = append(args, "--provider-id", provider)
	}
	if strings.TrimSpace(plan.Report) != "" {
		report, err := planInput(plan.Report, cwd, "model-validation report", false)
		if err != nil {
			return nil, err
		}
		args = append(args, "--report", report)
	}
	if strings.TrimSpace(plan.MaxDuration) != "" {
		if _, err := time.ParseDuration(plan.MaxDuration); err != nil {
			return nil, fmt.Errorf("max duration %q: %w", plan.MaxDuration, err)
		}
		args = append(args, "--max-duration", plan.MaxDuration)
	}
	return args, nil
}

func planInput(value, cwd, name string, required bool) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		if required {
			return "", fmt.Errorf("route authoring needs a %s", name)
		}
		return "", nil
	}
	path := value
	if !filepath.IsAbs(path) {
		path = filepath.Join(cwd, path)
	}
	path = filepath.Clean(path)
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return "", fmt.Errorf("%s %q is not a regular file", name, path)
	}
	return path, nil
}

// planOutcome is what Hartebeest's plan command recorded on its log.
type planOutcome struct {
	RunDir  string
	Route   string
	Refusal string
	Reason  string
}

// readPlanOutcome reads the plan command's own log. The acceptance or refusal
// line is the authority, not the process exit code: a refusal exits non-zero and
// is still a first-class plan result.
func readPlanOutcome(logPath string) (planOutcome, error) {
	if strings.TrimSpace(logPath) == "" {
		return planOutcome{}, fmt.Errorf("no plan log path")
	}
	body, err := os.ReadFile(logPath)
	if err != nil {
		return planOutcome{}, err
	}
	if len(body) > 1<<20 {
		body = body[:1<<20]
	}
	var outcome planOutcome
	for _, raw := range strings.Split(string(body), "\n") {
		line := strings.TrimSpace(raw)
		switch {
		case strings.HasPrefix(line, "run "):
			outcome.RunDir = strings.TrimSpace(strings.TrimPrefix(line, "run "))
		case strings.HasPrefix(line, "route accepted "):
			outcome.Route = strings.TrimSpace(strings.TrimPrefix(line, "route accepted "))
		case strings.HasPrefix(line, "route refused "):
			outcome.Refusal = strings.TrimSpace(strings.TrimPrefix(line, "route refused "))
		case strings.HasPrefix(line, "reason "):
			outcome.Reason = strings.TrimSpace(strings.TrimPrefix(line, "reason "))
		}
	}
	return outcome, nil
}

func planLogTail(logPath string) string {
	tail := strings.TrimSpace(readTail(logPath, logTailBytes))
	if tail == "" {
		return "no plan log output"
	}
	return tail
}

// derivedRegistryLeaf names the Sassaby leaf for an issue in the fleet layout:
// the eight-digit issue number is split into four two-digit shards and the leaf
// is <project>-<eight digits>.
func derivedRegistryLeaf(registryRoot, issue string) string {
	registryRoot = strings.TrimSpace(registryRoot)
	if registryRoot == "" {
		return ""
	}
	project, number, ok := splitIssueRef(issue)
	if !ok {
		return ""
	}
	value, err := strconv.Atoi(number)
	if err != nil || value < 0 {
		return ""
	}
	padded := fmt.Sprintf("%08d", value)
	leaf := project + "-" + padded
	return filepath.Join(registryRoot, project, padded[0:2], padded[2:4], padded[4:6], padded[6:8], leaf)
}

// State lists the managed Hartebeest runs and their latest journal position.
func (c *HartebeestController) State() []HartebeestRun {
	c.mu.Lock()
	defer c.mu.Unlock()
	runs := make([]HartebeestRun, 0, len(c.runs))
	for _, managed := range c.runs {
		runs = append(runs, c.summary(managed))
	}
	sort.Slice(runs, func(left, right int) bool { return runs[left].Run < runs[right].Run })
	return runs
}

// RetireExited forgets the exact exited managed run after its ticket settles.
// A live entry or a replacement process at the same run directory is retained.
func (c *HartebeestController) RetireExited(run string, pid int) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	for key, managed := range c.runs {
		if managed.run != run || managed.pid != pid || managed.running() {
			continue
		}
		delete(c.runs, key)
		return true
	}
	return false
}

func (c *HartebeestController) summary(managed *managedHartebeest) HartebeestRun {
	status := "running"
	exitError := ""
	if !managed.running() {
		status = "exited"
		if managed.exitErr != nil {
			exitError = managed.exitErr.Error()
		}
	}
	startedAt := ""
	if !managed.startedAt.IsZero() {
		startedAt = formatInstant(managed.startedAt)
	}
	state, step, agent, outcome := "", "", "", ""
	if managed.mode != "plan" {
		state, step, agent, outcome = latestHartebeestState(managed.run)
	}
	return HartebeestRun{
		Run: managed.run, Route: managed.route, Mode: managed.mode,
		PID: managed.pid, LogPath: managed.logPath, StartedAt: startedAt,
		Status: status, ExitError: exitError, State: state, Step: step,
		Agent: agent, Outcome: outcome, Issue: managed.issue, Leaf: managed.leaf,
		Adopted: managed.adopted, RuntimeVersions: managedVersions(managed),
	}
}

// Adopt discovers Hartebeest run/resume processes that already own a run under
// the configured Sassaby root and brings them under Eland's control without
// restarting them. A run directory comes from --run when it is present, or from
// the journal lock the process holds for a route-started run.
func (c *HartebeestController) Adopt() ([]HartebeestRun, error) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, fmt.Errorf("read /proc: %w", err)
	}
	adopted := []HartebeestRun{}
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil || pid == os.Getpid() {
			continue
		}
		args, err := processArgs(pid)
		if err != nil || !isHartebeestInvocation(args) {
			continue
		}
		mode, runDir, route := hartebeestTarget(args, pid)
		if mode == "" || runDir == "" {
			continue
		}
		info, err := os.Stat(runDir)
		if err != nil || !info.IsDir() {
			continue
		}
		issue, leaf := "", ""
		if mode == "plan" {
			planRoot := flagValue(args, "--registry-root")
			if planRoot == "" {
				planRoot = flagValue(args, "--sassaby-root")
			}
			if planRoot == "" || !pathUnder(c.registryRoot, planRoot) {
				continue
			}
			issue = flagValue(args, "--planning-issue")
			leaf = derivedRegistryLeaf(planRoot, issue)
		} else {
			issue, leaf = readHartebeestLeaf(runDir)
		}
		if leaf == "" || c.monitor == nil || !pathUnder(c.monitor.cfg.Root, leaf) {
			continue
		}
		identity, identityErr := readProcessIdentity(pid)
		if identityErr != nil {
			continue
		}
		managed := &managedHartebeest{
			key: runDir, mode: mode, run: runDir, route: route,
			logPath: processStdout(pid), pid: pid, identity: identity,
			versions: runtimeVersionsFromArgs(args, c.versionOf),
			leaf:     leaf, issue: issue, done: make(chan struct{}), adopted: true,
		}
		if route == "" && mode == "run" {
			managed.route = flagValue(args, "--route")
		}
		c.mu.Lock()
		duplicate := false
		for _, existing := range c.runs {
			if existing.pid == pid || existing.key == runDir {
				duplicate = true
				break
			}
		}
		if !duplicate {
			c.runs[runDir] = managed
		}
		c.mu.Unlock()
		if duplicate {
			continue
		}
		go c.watchAdopted(managed)
		message := fmt.Sprintf("Adopted running Hartebeest %s for issue %s (pid %d)", mode, issue, pid)
		if err := c.registry.Append(leaf, InterventionRow{
			V: 1, TS: formatInstant(time.Now()),
			Issue: issue, Run: c.run, Host: c.host,
			Action: "adopted", Outcome: "observed", Message: message,
			TargetRun: runDir, TargetPID: pid, Source: "startup",
			Reason: mode + " " + runDir,
		}); err != nil {
			c.logger.Printf("eland: append @interventions Hartebeest adoption for %s: %v", leaf, err)
		}
		adopted = append(adopted, c.summary(managed))
	}
	return adopted, nil
}

func (c *HartebeestController) watchAdopted(managed *managedHartebeest) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for range ticker.C {
		if managed.identity.matches() {
			continue
		}
		c.mu.Lock()
		select {
		case <-managed.done:
		default:
			close(managed.done)
		}
		c.mu.Unlock()
		return
	}
}

// Stop stops managed Hartebeest processes. Hartebeest drains its own
// Klipspringer tree on SIGINT.
func (c *HartebeestController) Stop(ctx context.Context, request HartebeestStopRequest) ([]HartebeestStopResult, error) {
	if request.All && len(request.Runs) > 0 {
		return nil, fmt.Errorf("stop_runs takes either all or explicit runs, not both")
	}
	if !request.All && len(request.Runs) == 0 {
		return nil, fmt.Errorf("stop_runs needs runs or all")
	}
	c.mu.Lock()
	targets := []*managedHartebeest{}
	if request.All {
		for _, managed := range c.runs {
			targets = append(targets, managed)
		}
	} else {
		for _, requested := range request.Runs {
			found := (*managedHartebeest)(nil)
			for _, managed := range c.runs {
				if managed.key == requested || managed.run == requested || managed.route == requested {
					found = managed
					break
				}
			}
			if found == nil {
				c.mu.Unlock()
				return nil, fmt.Errorf("no managed Hartebeest run for %q", requested)
			}
			targets = append(targets, found)
		}
	}
	c.mu.Unlock()
	sort.Slice(targets, func(left, right int) bool { return targets[left].key < targets[right].key })
	results := make([]HartebeestStopResult, 0, len(targets))
	for _, managed := range targets {
		if ctx.Err() != nil {
			return results, ctx.Err()
		}
		results = append(results, c.stopOne(ctx, managed, request.Force))
	}
	return results, nil
}

func (c *HartebeestController) stopOne(ctx context.Context, managed *managedHartebeest, force bool) HartebeestStopResult {
	result := HartebeestStopResult{Run: managed.run, Route: managed.route, PID: managed.pid}
	snapshot, _ := readLaunchLeaseSnapshot(managed.run, managed.issue, c.storageRoot)
	processOutcome, message := "", ""
	switch {
	case managed.identity.PID > 0 && processRunning(managed.pid) && !managed.identity.matches():
		processOutcome, message = "refused", fmt.Sprintf("pid %d is not the recorded Hartebeest process", managed.pid)
	case !managed.running():
		processOutcome, message = "not-running", "Hartebeest is already stopped"
	case !managed.identity.matches():
		processOutcome, message = "refused", fmt.Sprintf("pid %d is not the recorded Hartebeest process", managed.pid)
	case !hartebeestProcess(managed.pid):
		processOutcome, message = "refused", fmt.Sprintf("pid %d is not a running Hartebeest process", managed.pid)
	default:
		c.logStop(managed, "stop-issued", "issued",
			fmt.Sprintf("Stopping Hartebeest for %s (pid %d)", managed.key, managed.pid))
		processOutcome, message = signalProcessAndWait(managed.identity, c.stopTimeout, force)
	}
	lease := verifyStopLease(ctx, c.leases, snapshot, processOutcome)
	result.Lease = lease
	result.ProcessOutcome = processOutcome
	result.Outcome, result.Message = applyLeaseResult(processOutcome, message, lease)
	if result.Outcome == processOutcome {
		result.ProcessOutcome = ""
	}
	if processOutcome == "stopped" || processOutcome == "forced" {
		c.logStop(managed, "stop-succeeded", processOutcome,
			fmt.Sprintf("Stopped Hartebeest for %s (pid %d, %s)", managed.key, managed.pid, processOutcome))
	} else {
		c.logStop(managed, "stop-failed", processOutcome,
			fmt.Sprintf("Could not stop Hartebeest for %s (pid %d): %s", managed.key, managed.pid, message))
	}
	if lease != nil {
		c.logStop(managed, leaseAction(lease.Outcome), lease.Outcome, leaseMessage(lease))
	}
	return result
}

func (c *HartebeestController) logStop(managed *managedHartebeest, action, outcome, message string) {
	if managed.leaf == "" {
		return
	}
	row := InterventionRow{
		V: 1, TS: formatInstant(time.Now()),
		Issue: managed.issue, Run: c.run, Host: c.host,
		Action: action, Outcome: outcome, Message: message,
		TargetRun: managed.run, TargetPID: managed.pid, Source: "mcp",
		Reason: fmt.Sprintf("%s %s", managed.mode, managed.key),
	}
	if err := c.registry.Append(managed.leaf, row); err != nil {
		c.logger.Printf("eland: append @interventions Hartebeest %s for %s: %v", action, managed.leaf, err)
	}
}

func (c *HartebeestController) failed(managed *managedHartebeest, reason string) {
	message := fmt.Sprintf("Failed to start Hartebeest %s for %s: %s", managed.mode, managed.key, reason)
	if managed.leaf != "" {
		_ = c.registry.Append(managed.leaf, InterventionRow{
			V: 1, TS: formatInstant(time.Now()),
			Issue: managed.issue, Run: c.run, Host: c.host,
			Action: "start-failed", Outcome: "failed", Message: message,
			TargetRun: managed.run, TargetPID: managed.pid, Source: "mcp", Reason: reason,
		})
	}
	c.mu.Lock()
	if current := c.runs[managed.key]; current == managed {
		delete(c.runs, managed.key)
	}
	c.mu.Unlock()
}

func (c *HartebeestController) wait(managed *managedHartebeest) {
	exited := make(chan struct{})
	captured := make(chan struct{})
	go func() {
		defer close(captured)
		deadline := time.Now().Add(2 * time.Second)
		for {
			if versions := c.processRuntimeVersions(managed.pid); !versions.Empty() {
				managed.versionsMu.Lock()
				managed.versions = versions
				managed.versionsMu.Unlock()
				return
			}
			select {
			case <-exited:
				return
			case <-time.After(10 * time.Millisecond):
			}
			if time.Now().After(deadline) {
				return
			}
		}
	}()
	err := managed.command.Wait()
	close(exited)
	<-captured
	c.mu.Lock()
	managed.exitErr = err
	close(managed.done)
	c.mu.Unlock()
}

// processRuntimeVersions reads the running Hartebeest command line and resolves
// its own binary plus the --blesbok and --klipspringer paths it was given.
func (c *HartebeestController) processRuntimeVersions(pid int) RuntimeVersions {
	args, err := processArgs(pid)
	if err != nil || len(args) == 0 {
		return RuntimeVersions{}
	}
	lookup := c.versionOf
	if lookup == nil {
		lookup = binaryModuleVersion
	}
	return runtimeVersionsFromArgs(args, lookup)
}

func managedVersions(managed *managedHartebeest) *RuntimeVersions {
	if managed == nil {
		return nil
	}
	managed.versionsMu.Lock()
	defer managed.versionsMu.Unlock()
	return cloneRuntimeVersions(&managed.versions)
}

func (c *HartebeestController) exitReason(managed *managedHartebeest, prefix string) string {
	c.mu.Lock()
	err := managed.exitErr
	c.mu.Unlock()
	tail := readTail(managed.logPath, logTailBytes)
	if err != nil {
		return fmt.Sprintf("%s: %v\n%s", prefix, err, tail)
	}
	if strings.TrimSpace(tail) != "" {
		return fmt.Sprintf("%s\n%s", prefix, tail)
	}
	return prefix
}

func (c *HartebeestController) stopChild(managed *managedHartebeest, force bool) {
	if managed == nil || managed.pid <= 0 {
		return
	}
	_, _ = signalProcessAndWait(managed.identity, c.stopTimeout, force)
}

func (m *managedHartebeest) running() bool {
	select {
	case <-m.done:
		return false
	default:
	}
	if m.identity.PID > 0 {
		return m.identity.matches()
	}
	return processRunning(m.pid)
}

func hartebeestProcess(pid int) bool {
	args, err := processArgs(pid)
	return err == nil && isHartebeestInvocation(args)
}

func processArgs(pid int) ([]string, error) {
	body, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
	if err != nil {
		return nil, err
	}
	if len(body) == 0 {
		return nil, nil
	}
	return strings.Split(strings.TrimRight(string(body), "\x00"), "\x00"), nil
}

func isHartebeestInvocation(args []string) bool {
	_, _, ok := hartebeestInvocation(args)
	return ok
}

// hartebeestInvocation finds the Hartebeest binary and its run/resume
// subcommand. A compiled binary is args[0]; a script is the second argument to
// its interpreter. The returned rest starts at the subcommand's flags.
func hartebeestInvocation(args []string) (mode string, rest []string, ok bool) {
	binaryIndex := -1
	for index, arg := range args {
		if strings.Contains(strings.ToLower(filepath.Base(arg)), "hartebeest") {
			binaryIndex = index
			break
		}
	}
	if binaryIndex < 0 {
		return "", nil, false
	}
	for index := binaryIndex + 1; index < len(args); index++ {
		if args[index] == "run" || args[index] == "resume" || args[index] == "plan" {
			return args[index], args[index+1:], true
		}
	}
	return "", nil, false
}

func hartebeestTarget(args []string, pid int) (mode, runDir, route string) {
	mode, rest, ok := hartebeestInvocation(args)
	if !ok {
		return "", "", ""
	}
	if mode == "plan" {
		runDir = flagValue(rest, "--cwd")
		return mode, runDir, ""
	}
	runDir = flagValue(rest, "--run")
	route = flagValue(rest, "--route")
	if runDir == "" {
		runDir = heldRunDir(pid)
	}
	return mode, runDir, route
}

func flagValue(args []string, name string) string {
	for index, arg := range args {
		if arg == name && index+1 < len(args) {
			return args[index+1]
		}
		if strings.HasPrefix(arg, name+"=") {
			return strings.TrimPrefix(arg, name+"=")
		}
	}
	return ""
}

func heldRunDir(pid int) string {
	directory := fmt.Sprintf("/proc/%d/fd", pid)
	entries, err := os.ReadDir(directory)
	if err != nil {
		return ""
	}
	for _, entry := range entries {
		target, err := os.Readlink(filepath.Join(directory, entry.Name()))
		if err != nil {
			continue
		}
		switch filepath.Base(target) {
		case "journal.jsonl", "journal.jsonl.lock":
			return filepath.Dir(target)
		}
	}
	return ""
}

func processStdout(pid int) string {
	target, err := os.Readlink(fmt.Sprintf("/proc/%d/fd/1", pid))
	if err != nil || !filepath.IsAbs(target) {
		return ""
	}
	return target
}

func pathUnder(root, path string) bool {
	relative, err := filepath.Rel(root, path)
	if err != nil {
		return false
	}
	return relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator))
}

// readHartebeestLeaf reads the run's leaf record. A version 2 record carries the
// canonical ref; an older record is joined with the selection artifact.
func readHartebeestLeaf(runDir string) (string, string) {
	// A planned run carries the leaf in planning.json from the moment the
	// planner returns; registry-leaf.json appears only once a step writes it.
	// Publishing the MCP registry happens BEFORE the run starts, so the
	// planning receipt is the source that always exists at that point.
	if body, err := os.ReadFile(filepath.Join(runDir, "planning.json")); err == nil {
		var planning struct {
			RegistryLeaf string `json:"registryLeaf"`
			IssueRef     string `json:"issueRef"`
		}
		if json.Unmarshal(body, &planning) == nil && planning.RegistryLeaf != "" {
			return planning.IssueRef, planning.RegistryLeaf
		}
	}
	body, err := os.ReadFile(filepath.Join(runDir, "registry-leaf.json"))
	if err != nil {
		return "", ""
	}
	var record struct {
		Version int    `json:"version"`
		Project string `json:"project"`
		Issue   int    `json:"issue"`
		Ref     string `json:"ref"`
		Leaf    string `json:"leaf"`
	}
	if json.Unmarshal(body, &record) != nil || record.Leaf == "" {
		return "", ""
	}
	if record.Ref != "" {
		return record.Ref, record.Leaf
	}
	repository := ""
	number := 0
	matches, _ := filepath.Glob(filepath.Join(runDir, "steps", "*", "issue.selected.json"))
	sort.Strings(matches)
	for _, match := range matches {
		selectedRepository, selectedNumber, err := readSelection(match)
		if err == nil {
			repository, number = selectedRepository, selectedNumber
			break
		}
	}
	if repository == "" || number == 0 {
		return "", record.Leaf
	}
	return fmt.Sprintf("%s#%d", repository, number), record.Leaf
}

type selectionFile struct {
	Repository string `json:"repository"`
	Issues     []struct {
		Number   int  `json:"number"`
		Selected bool `json:"selected"`
	} `json:"issues"`
}

func readSelection(path string) (string, int, error) {
	body, err := os.ReadFile(path)
	if err != nil {
		return "", 0, err
	}
	var selection selectionFile
	if err := json.Unmarshal(body, &selection); err != nil {
		return "", 0, err
	}
	for _, issue := range selection.Issues {
		if issue.Selected {
			return selection.Repository, issue.Number, nil
		}
	}
	return "", 0, fmt.Errorf("selection names no issue")
}

func latestHartebeestState(runDir string) (state, step, agent, outcome string) {
	lines := tailLines(filepath.Join(runDir, "journal.jsonl"), recordWindow)
	for index := len(lines) - 1; index >= 0; index-- {
		var row struct {
			State   string `json:"state"`
			StepID  string `json:"stepId"`
			Agent   string `json:"agent"`
			Outcome string `json:"outcome"`
		}
		if json.Unmarshal([]byte(lines[index]), &row) != nil {
			continue
		}
		if row.State == "" && row.StepID == "" {
			continue
		}
		return row.State, row.StepID, row.Agent, row.Outcome
	}
	return "", "", "", ""
}
