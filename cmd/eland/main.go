// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

// Command eland supervises the Klipspringer instances that currently hold a
// Sassaby live claim. It reads only <sassaby-root>/_live and the leaves those
// links name; it wakes a stalled instance through `klipspringer steer` and
// records every action in <leaf>/@interventions.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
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
	interval := flag.Duration("interval", 30*time.Second, "how often to scan _live")
	staleAfter := flag.Duration("stale-after", 40*time.Second, "age after which a liveness or supervision row is unobservable")
	cooldown := flag.Duration("wake-cooldown", 10*time.Minute, "minimum interval between wakes for one stuck instance")
	commandTimeout := flag.Duration("command-timeout", 15*time.Second, "timeout for one klipspringer steer")
	klipspringer := flag.String("klipspringer", "klipspringer", "klipspringer executable used for steer")
	wakeText := flag.String("wake-text", "", "literal wake text; empty uses the built-in progress prompt")
	once := flag.Bool("once", false, "scan once and exit")
	flag.CommandLine.SetOutput(os.Stderr)
	flag.Parse()

	if flag.NArg() != 0 {
		log.Printf("eland: unexpected arguments: %v", flag.Args())
		return 2
	}
	if *root == "" {
		log.Printf("eland: --sassaby-root is required")
		return 2
	}
	if !filepath.IsAbs(*root) || filepath.Clean(*root) != *root {
		log.Printf("eland: --sassaby-root %q must be a clean absolute path", *root)
		return 2
	}

	host, _ := os.Hostname()
	started := time.Now().UTC()
	cfg := eland.Config{
		Root:       *root,
		Interval:   *interval,
		StaleAfter: *staleAfter,
		Cooldown:   *cooldown,
		Steer:      eland.CommandSteerer{Binary: *klipspringer, Timeout: *commandTimeout},
		Registry:   eland.SassabyRegistry{},
		Host:       host,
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
	if err := monitor.Run(ctx); err != nil {
		log.Printf("eland: %v", err)
		return 1
	}
	return 0
}
