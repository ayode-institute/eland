// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

// Command eland supervises the Klipspringer instances that currently hold a
// Sassaby live claim. It reads only <sassaby-root>/_live and the leaves those
// links name; it wakes a stalled instance through `klipspringer steer`, records
// every action in <leaf>/@interventions, and serves the same state over MCP.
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
	"syscall"
	"time"

	"github.com/ayode-institute/eland/internal/eland"
)

func main() {
	log.SetFlags(log.LstdFlags | log.LUTC)
	os.Exit(run())
}

func run() int {
	root := flag.String("sassaby-root", "", "Sassaby mount root containing _live (required)")
	storageRoot := flag.String("storage-root", defaultStorageRoot(), "storage root for local liveness.json and supervision.json; empty disables the derived path")
	listen := flag.String("listen", "127.0.0.1:18090", "loopback address for the MCP HTTP server; empty disables MCP")
	interval := flag.Duration("interval", 30*time.Second, "how often to scan _live")
	staleAfter := flag.Duration("stale-after", 40*time.Second, "age after which a liveness or supervision row is unobservable")
	cooldown := flag.Duration("wake-cooldown", 10*time.Minute, "minimum interval between wakes for one stuck instance")
	commandTimeout := flag.Duration("command-timeout", 15*time.Second, "timeout for one klipspringer steer")
	startGrace := flag.Duration("start-grace", 2*time.Second, "how long start_instance waits before reporting the Hartebeest process started")
	stopTimeout := flag.Duration("stop-timeout", 30*time.Second, "how long a stop waits after SIGINT")
	hartebeest := flag.String("hartebeest", "hartebeest", "hartebeest executable used for run and resume")
	klipspringer := flag.String("klipspringer", "klipspringer", "klipspringer executable used for steer and by Hartebeest")
	wakeText := flag.String("wake-text", "", "literal wake text; empty uses the built-in progress prompt")
	mcpServersPath := flag.String("mcp-servers", "", "JSON list of MCP servers Eland starts, owns, and registers in Sassaby")
	registryConfigPath := flag.String("registry-config", eland.DefaultRegistryConfigPath(), "registry mount configuration path")
	once := flag.Bool("once", false, "scan once and exit")
	flag.CommandLine.SetOutput(os.Stderr)
	flag.Parse()

	if flag.NArg() != 0 {
		log.Printf("eland: unexpected arguments: %v", flag.Args())
		return 2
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
	if err := eland.EnsureRegistryMount(registryConfig, log.Default()); err != nil {
		log.Printf("eland: %v", err)
		return 2
	}

	host, _ := os.Hostname()
	started := time.Now().UTC()
	// The servers start before the monitor exists: every scan publishes this
	// instance's registry to the live leaves, and the first scan must be able to.
	var mcpServers *eland.MCPServers
	if *mcpServersPath != "" && !*once {
		var err error
		if mcpServers, err = eland.StartMCPServers(*mcpServersPath, host, log.Default()); err != nil {
			log.Printf("eland: %v", err)
			return 2
		}
		defer mcpServers.Stop()
	}
	cfg := eland.Config{
		Root:        *root,
		StorageRoot: *storageRoot,
		Interval:    *interval,
		StaleAfter:  *staleAfter,
		Cooldown:    *cooldown,
		Steer:       eland.CommandSteerer{Binary: *klipspringer, Timeout: *commandTimeout},
		Registry:    eland.SassabyRegistry{},
		MCP:         mcpServers,
		Host:        host,
		Run: fmt.Sprintf("%s/%s/%s-%d-eland",
			host, started.Format("20060102"), started.Format("150405.000000"), os.Getpid()),
		Logger: log.Default(),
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
	if *once {
		if err := monitor.Scan(ctx); err != nil {
			log.Printf("eland: scan: %v", err)
			return 1
		}
		return 0
	}

	// Populate the first snapshot before the MCP listener accepts a request; the
	// monitor ticker then continues from the same state.
	if err := monitor.Scan(ctx); err != nil {
		log.Printf("eland: initial scan: %v", err)
	}
	controller := eland.NewController(monitor, eland.SassabyRegistry{}, host, cfg.Run, *stopTimeout, log.Default())
	hartebeestController := eland.NewHartebeestController(monitor, eland.SassabyRegistry{},
		*hartebeest, *klipspringer, host, cfg.Run, *startGrace, *stopTimeout, log.Default())
	if mcpServers != nil {
		hartebeestController.SetMCPPublisher(mcpServers.PublishTo)
		go mcpServers.RunHealth(ctx, *interval)
	}
	if adopted, adoptErr := hartebeestController.Adopt(); adoptErr != nil {
		log.Printf("eland: adopt Hartebeest runs: %v", adoptErr)
	} else if len(adopted) > 0 {
		log.Printf("eland: adopted %d running Hartebeest run(s)", len(adopted))
	}

	var server *http.Server
	serverErr := make(chan error, 1)
	if *listen != "" {
		listener, listenErr := net.Listen("tcp", *listen)
		if listenErr != nil {
			log.Printf("eland: listen %q: %v", *listen, listenErr)
			return 2
		}
		server = &http.Server{
			Handler:           eland.NewMCPHandler(controller, hartebeestController),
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
