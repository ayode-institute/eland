// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

// Command eland supervises the Klipspringer instances that currently hold a
// Sassaby live claim. It reads only <sassaby-root>/_live and the leaves those
// links name; it wakes a stalled instance through `hartebeest steer`, records
// every action in <leaf>/@interventions, owns the optional assistant session
// API for Oribi, and serves the same state over MCP.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/ayode-institute/eland/internal/eland"
	"github.com/ayode-institute/eland/internal/jobs"
	"github.com/ayode-institute/eland/internal/notify"
	"github.com/ayode-institute/eland/internal/view"
)

func stripOpenCodeEnvironment() {
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		if name == "OPENCODE" || strings.HasPrefix(name, "OPENCODE_") {
			_ = os.Unsetenv(name)
		}
	}
}

func resolveNotifyBinary(configured string) string {
	if value := strings.TrimSpace(configured); value != "" {
		return value
	}
	if executable, err := os.Executable(); err == nil {
		candidate := filepath.Join(filepath.Dir(executable), "eland-notify")
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
			return candidate
		}
	}
	return "eland-notify"
}

func main() {
	log.SetFlags(log.LstdFlags | log.LUTC)
	if len(os.Args) > 1 && os.Args[1] == "verify" {
		os.Exit(view.VerifyCLI(os.Args[2:], os.Stdout, os.Stderr))
	}
	os.Exit(run())
}

func run() int {
	stripOpenCodeEnvironment()
	root := flag.String("sassaby-root", "", "Sassaby mount root containing _live (required)")
	storageRoot := flag.String("storage-root", defaultStorageRoot(), "storage root for local liveness.json and supervision.json; empty disables the derived path")
	notificationDir := flag.String("notification-dir", "", "directory for best-effort issue notification packets (default <storage-root>/daemon-notification; empty storage-root disables)")
	notifyBinary := flag.String("notify-binary", "", "eland-notify executable (default sibling of this Eland binary, else eland-notify on PATH)")
	notifyConfig := flag.String("notify-config", "", "eland-notify designation config (default ~/.config/eland/opencode/config.json)")
	listen := flag.String("listen", "127.0.0.1:18090", "loopback address for the MCP HTTP server; empty disables MCP")
	interval := flag.Duration("interval", 30*time.Second, "how often to scan _live")
	staleAfter := flag.Duration("stale-after", 40*time.Second, "age after which a liveness or supervision row is unobservable")
	progressStaleAfter := flag.Duration("progress-stale-after", eland.DefaultProgressStaleAfter, "age of lastProgressAt after which a working liveness record is classified stalled")
	stopStaleAfter := flag.Duration("stop-stale-after", eland.DefaultStopStaleAfter, "age of semantic progress after which the monitor stops the live step and suspends its ticket")
	cooldown := flag.Duration("wake-cooldown", 10*time.Minute, "minimum interval between wakes for one stuck instance")
	commandTimeout := flag.Duration("command-timeout", 15*time.Second, "timeout for one Hartebeest steer or pause/resume command")
	startGrace := flag.Duration("start-grace", 2*time.Second, "how long start_instance waits before reporting the Hartebeest process started")
	stopTimeout := flag.Duration("stop-timeout", 30*time.Second, "how long a stop waits after SIGINT")
	hartebeest := flag.String("hartebeest", "hartebeest", "hartebeest executable used for plan, run, resume, steer, pause, resume, status and stop")
	assistantDefault, assistantDefaultErr := eland.DefaultAssistantConfigPath()
	if assistantDefaultErr != nil {
		log.Printf("eland: assistant config path: %v", assistantDefaultErr)
		return 2
	}
	assistantConfigPath := flag.String("assistant-config", assistantDefault, "assistant session configuration path; empty disables")
	jobsDefault, jobsDefaultErr := jobs.DefaultConfigPath()
	if jobsDefaultErr != nil {
		log.Printf("eland: jobs config path: %v", jobsDefaultErr)
		return 2
	}
	jobsConfigPath := flag.String("jobs-config", jobsDefault, "scheduled jobs configuration path; empty disables")
	serverLimitsDefault, serverLimitsDefaultErr := eland.DefaultServerLimitsPath()
	if serverLimitsDefaultErr != nil {
		log.Printf("eland: server limits config path: %v", serverLimitsDefaultErr)
		return 2
	}
	serverLimitsPath := flag.String("server-limits", serverLimitsDefault, "optional server-limits configuration path; empty disables")
	wakeText := flag.String("wake-text", "", "literal wake text; empty uses the built-in progress prompt")
	registryConfigPath := flag.String("registry-config", eland.DefaultRegistryConfigPath(), "registry mount configuration path")
	launchQueue := flag.Bool("launch-queue", false, "enable the recoverable pending-launch queue")
	launchInterval := flag.Duration("launch-interval", 10*time.Second, "how often the pending-launch queue checks Kudu and starts an eligible entry")
	launchMaxAttempts := flag.Int("launch-max-attempts", 5, "attempts before a queued launch is marked failed")
	launchRetryBackoff := flag.Duration("launch-retry-backoff", 30*time.Second, "base backoff after a failed queued launch")
	autoResumeAttempts := flag.Int("auto-resume-attempts", 3, "maximum automatic resumes of a transient infrastructure stop at one state/step (0 disables)")
	autoResumeBackoff := flag.Duration("auto-resume-backoff", 15*time.Second, "base backoff before an automatic resume; each attempt multiplies it by 4")
	leaseStoreRoot := flag.String("lease-store-root", "", "Kudu lease store root (default <sassaby-root>/fleet)")
	once := flag.Bool("once", false, "scan once and exit")
	flag.CommandLine.SetOutput(os.Stderr)
	flag.Parse()

	if flag.NArg() != 0 {
		log.Printf("eland: unexpected arguments: %v", flag.Args())
		return 2
	}
	serverLimits, serverLimitsErr := eland.LoadServerLimits(*serverLimitsPath)
	if serverLimitsErr != nil {
		log.Printf("eland: %v", serverLimitsErr)
		return 2
	}
	if serverLimits.Enabled() {
		log.Printf("eland: server limits loaded from %s", *serverLimitsPath)
	}
	if eland.HostMemoryLimitsConfigured(serverLimits) && os.Getenv(eland.HostScopeActiveEnv) != "1" {
		executable, err := os.Executable()
		if err != nil {
			log.Printf("eland: resolve executable for host scope: %v", err)
			return 2
		}
		systemdRun, err := eland.ResolveSystemdRun()
		if err != nil {
			log.Printf("eland: host limits are configured but systemd-run is unavailable: %v", err)
			return 2
		}
		argv := append([]string{systemdRun}, eland.SelfScopeArgs(executable, os.Args[1:], serverLimits)...)
		env := append(os.Environ(), eland.HostScopeActiveEnv+"=1")
		log.Printf("eland: entering %s with host memory limits via %s", eland.HostSliceName, systemdRun)
		if err := syscall.Exec(systemdRun, argv, env); err != nil {
			log.Printf("eland: enter %s host scope: %v", eland.HostSliceName, err)
			return 2
		}
		return 2
	}
	if eland.HostMemoryLimitsConfigured(serverLimits) {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		err := eland.ConfigureHostSlice(ctx, serverLimits, nil)
		cancel()
		if err != nil {
			log.Printf("eland: %v", err)
			return 2
		}
		log.Printf("eland: applied host memory limits to %s", eland.HostSliceName)
	}
	registryConfig, registryConfigErr := eland.LoadRegistryConfig(*registryConfigPath)
	if registryConfigErr != nil {
		log.Printf("eland: %v", registryConfigErr)
		return 2
	}
	if *root == "" {
		*root = registryConfig.RegistryDirectory
	}
	if *root == "" {
		log.Printf("eland: --sassaby-root is required (or registryDirectory in %s)", *registryConfigPath)
		return 2
	}
	if !filepath.IsAbs(*root) || filepath.Clean(*root) != *root {
		log.Printf("eland: --sassaby-root %q must be a clean absolute path", *root)
		return 2
	}
	if *storageRoot != "" && (!filepath.IsAbs(*storageRoot) || filepath.Clean(*storageRoot) != *storageRoot) {
		log.Printf("eland: --storage-root %q must be a clean absolute path", *storageRoot)
		return 2
	}
	if *listen != "" {
		if err := loopbackAddress(*listen); err != nil {
			log.Printf("eland: --listen %q: %v", *listen, err)
			return 2
		}
	}

	if registryConfig.RegistryDirectory == "" {
		registryConfig.RegistryDirectory = *root
	}
	if registryConfig.StorageRoot == "" {
		registryConfig.StorageRoot = *storageRoot
	}
	if err := eland.EnsureRegistryMount(registryConfig, log.Default()); err != nil {
		log.Printf("eland: %v", err)
		return 2
	}
	// The queue runs on the same mount, so it is ensured after it: Sassaby first,
	// then Nyala over it, and each step refuses rather than degrading.
	if err := eland.EnsureQueueWorker(registryConfig, log.Default()); err != nil {
		log.Printf("eland: %v", err)
		return 2
	}

	host, _ := os.Hostname()
	started := time.Now().UTC()
	var ensureNotify func()
	cfg := eland.Config{
		Root:               *root,
		StorageRoot:        *storageRoot,
		Interval:           *interval,
		StaleAfter:         *staleAfter,
		ProgressStaleAfter: *progressStaleAfter,
		StopStaleAfter:     *stopStaleAfter,
		Cooldown:           *cooldown,
		Steer:              eland.HartebeestSteerer{Binary: *hartebeest, Timeout: *commandTimeout},
		Registry:           eland.SassabyRegistry{},
		Host:               host,
		Run: fmt.Sprintf("%s/%s/%s-%d-eland",
			host, started.Format("20060102"), started.Format("150405.000000"), os.Getpid()),
		Logger: log.Default(),
		// The queue worker is re-asserted on every scan, not only at startup: a
		// worker that dies must come back without an operator restarting Eland.
		OnTick: func() {
			if err := eland.EnsureQueueWorker(registryConfig, log.Default()); err != nil {
				log.Printf("eland: %v", err)
			}
			if ensureNotify != nil {
				ensureNotify()
			}
		},
	}
	if *wakeText != "" {
		cfg.WakeText = func(string, time.Duration) string { return *wakeText }
	}
	monitor, err := eland.New(cfg)
	if err != nil {
		log.Printf("eland: %v", err)
		return 2
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var jobsScheduler *jobs.Scheduler
	if !*once && strings.TrimSpace(*jobsConfigPath) != "" {
		var jobsErr error
		jobsScheduler, jobsErr = jobs.NewScheduler(jobs.Options{
			ConfigPath: *jobsConfigPath,
			Logger:     log.Default(),
		})
		if jobsErr != nil {
			log.Printf("eland: %v", jobsErr)
			return 2
		}
		jobsScheduler.Tick(ctx)
		go jobsScheduler.Run(ctx)
	}
	leaseRoot := *leaseStoreRoot
	if leaseRoot == "" {
		leaseRoot = filepath.Join(*root, "fleet")
	}
	leaseInspector := eland.KuduLeases{Root: leaseRoot, HistoryDir: eland.KuduHistoryDir(leaseRoot)}
	controller := eland.NewController(monitor, eland.SassabyRegistry{}, host, cfg.Run, *stopTimeout, log.Default())
	controller.SetLeaseInspector(leaseInspector)
	controller.SetStepStopper(eland.HartebeestStopper{Binary: *hartebeest, Timeout: *stopTimeout})
	controller.SetStepPauser(eland.HartebeestPauser{Binary: *hartebeest, Timeout: *commandTimeout})
	controller.SetStatusReporter(eland.HartebeestStatusReporter{Binary: *hartebeest, Timeout: *commandTimeout})
	hartebeestController := eland.NewHartebeestController(monitor, eland.SassabyRegistry{},
		*hartebeest, host, cfg.Run, *startGrace, *stopTimeout, log.Default())
	hartebeestController.SetLeaseInspector(*storageRoot, leaseInspector)
	hartebeestController.SetRegistryRoot(*root)
	hartebeestController.SetServerLimits(serverLimits)
	if adopted, adoptErr := hartebeestController.Adopt(); adoptErr != nil {
		log.Printf("eland: adopt Hartebeest runs: %v", adoptErr)
	} else if len(adopted) > 0 {
		log.Printf("eland: adopted %d running Hartebeest run(s)", len(adopted))
	}
	var queue *eland.LaunchQueue
	var scheduler *eland.LaunchScheduler
	if *launchQueue {
		if *storageRoot == "" {
			log.Printf("eland: --launch-queue needs --storage-root so the lease snapshot can be read")
			return 2
		}
		queue, err = eland.OpenLaunchQueue(*root, *storageRoot, time.Now, log.Default())
		if err != nil {
			log.Printf("eland: launch queue: %v", err)
			return 2
		}
		queue.SetAttempts(eland.SassabyAttempts{})
		queue.SetIssue(eland.SassabyIssue{})
		socket := eland.RegistryControlSocket(registryConfig)
		queue.SetTransfer(socket, registryConfig.Mount.Sassaby)
		if socket == "" {
			log.Printf("eland: terminal queue transfers disabled: no Sassaby control socket configured")
		} else {
			log.Printf("eland: terminal queue transfers via %s", socket)
		}
		queue.TransferTerminal()
		scheduler, err = eland.NewLaunchScheduler(queue, leaseInspector, hartebeestController,
			*launchInterval, *launchMaxAttempts, *launchRetryBackoff, *startGrace, time.Now, log.Default())
		if err != nil {
			log.Printf("eland: launch scheduler: %v", err)
			return 2
		}
		scheduler.SetAutoResumePolicy(*autoResumeAttempts, *autoResumeBackoff)
		scheduler.SetServerLimits(serverLimits)
		dir := strings.TrimSpace(*notificationDir)
		if dir == "" && *storageRoot != "" {
			dir = filepath.Join(*storageRoot, "daemon-notification")
		}
		if dir != "" {
			if err := queue.SetNotificationDir(dir); err != nil {
				log.Printf("eland: notification dir: %v", err)
				return 2
			}
			log.Printf("eland: notification packets at %s", dir)
			if !*once {
				configPath := strings.TrimSpace(*notifyConfig)
				if configPath == "" {
					configPath, err = notify.DefaultConfigPath()
					if err != nil {
						log.Printf("eland: notify config path: %v", err)
						return 2
					}
				}
				options := eland.NotifySupervisorOptions{
					Binary: resolveNotifyBinary(*notifyBinary), NotificationDir: dir,
					ConfigPath: configPath, StorageRoot: *storageRoot, Wait: 2 * time.Second,
				}
				ensureNotify = func() {
					if err := eland.EnsureNotify(options, log.Default()); err != nil {
						log.Printf("eland: notify relay: %v", err)
					}
				}
				ensureNotify()
			}
		}
		if !*once {
			go scheduler.Run(ctx)
		}
		log.Printf("eland: launch queue enabled at %s", queue.Path())
	}
	if queue != nil {
		monitor.SetWatchdog(eland.NewQueueWatchdog(queue, eland.HartebeestStopper{Binary: *hartebeest, Timeout: *stopTimeout}, time.Now, log.Default()))
	}
	// Populate the first snapshot after the watchdog is wired, before the MCP
	// listener accepts a request; the monitor ticker then continues from it.
	if err := monitor.Scan(ctx); err != nil {
		log.Printf("eland: initial scan: %v", err)
	}
	if *once {
		if queue != nil && scheduler != nil {
			if err := scheduler.Reconcile(ctx); err != nil {
				log.Printf("eland: launch queue: %v", err)
				return 1
			}
			queue.TransferTerminal()
		}
		return 0
	}

	var assistantService *eland.AssistantService
	assistantConfig, assistantErr := eland.LoadAssistantConfig(*assistantConfigPath)
	if assistantErr != nil {
		log.Printf("eland: %v", assistantErr)
		return 2
	}
	if assistantConfig.Assistant.Enabled {
		if *storageRoot == "" {
			log.Printf("eland: assistant sessions need --storage-root")
			return 2
		}
		assistantService, assistantErr = eland.NewAssistantService(assistantConfig, *storageRoot, queue,
			eland.SassabyRegistry{}, monitor, *root, host, cfg.Run, log.Default())
		if assistantErr != nil {
			log.Printf("eland: assistant: %v", assistantErr)
			return 2
		}
		defer assistantService.Close()
		log.Printf("eland: assistant sessions enabled from %s", *assistantConfigPath)
	}

	var server *http.Server
	serverErr := make(chan error, 1)
	if *listen != "" {
		listener, listenErr := net.Listen("tcp", *listen)
		if listenErr != nil {
			log.Printf("eland: listen %q: %v", *listen, listenErr)
			return 2
		}
		queueInspector := eland.NewQueueInspector(registryConfig, time.Now)
		server = &http.Server{
			Handler:           eland.NewMCPHandlerWithQueuesAndLimits(controller, hartebeestController, queue, assistantService, jobsScheduler, queueInspector, serverLimits, *serverLimitsPath),
			ReadHeaderTimeout: 15 * time.Second,
		}
		go func() {
			if serveErr := server.Serve(listener); serveErr != nil && serveErr != http.ErrServerClosed {
				serverErr <- serveErr
				stop()
			}
		}()
		log.Printf("eland: mcp listening on http://%s/mcp", listener.Addr())
	}

	runErr := monitor.Run(ctx)
	if server != nil {
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		_ = server.Shutdown(shutdown)
		cancel()
	}
	select {
	case serveErr := <-serverErr:
		log.Printf("eland: mcp: %v", serveErr)
		return 1
	default:
	}
	if runErr != nil {
		log.Printf("eland: %v", runErr)
		return 1
	}
	return 0
}

// defaultStorageRoot is the fleet storage root, ~/eland. A host without a home
// directory leaves the derived local-state path disabled; @session.storage and
// the legacy Sassaby rows still work.
func defaultStorageRoot() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, "eland")
}

// loopbackAddress refuses a listener that would accept non-local MCP clients.
// The server has no authentication and can start or stop Klipspringer, so a
// non-loopback bind is a host-wide command surface, not a convenience.
func loopbackAddress(address string) error {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	if host == "" {
		return fmt.Errorf("a loopback host is required")
	}
	if port == "" {
		return fmt.Errorf("a port is required")
	}
	if host == "localhost" {
		return nil
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return fmt.Errorf("%q is not a loopback address", host)
	}
	return nil
}
