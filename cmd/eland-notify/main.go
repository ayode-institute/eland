// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

// Command eland-notify delivers Eland's best-effort notification packets to the
// OpenCode session designated in ~/.config/eland/opencode/config.json.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/ayode-institute/eland/internal/notify"
)

func main() {
	log.SetFlags(log.LstdFlags | log.LUTC)
	os.Exit(run())
}

func defaultNotificationDir() string {
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return ""
	}
	return filepath.Join(home, "eland", "daemon-notification")
}

func run() int {
	configDefault, _ := notify.DefaultConfigPath()
	notificationDir := flag.String("notification-dir", defaultNotificationDir(), "directory containing Eland event packets")
	configPath := flag.String("config", configDefault, "designated OpenCode session config")
	interval := flag.Duration("interval", 250*time.Millisecond, "local directory scan interval")
	maxAge := flag.Duration("max-age", time.Hour, "drop undelivered packets older than this; zero keeps them until the designation changes")
	once := flag.Bool("once", false, "process currently pending packets and exit")
	flag.Parse()
	if flag.NArg() != 0 {
		log.Printf("eland-notify: unexpected arguments: %v", flag.Args())
		return 2
	}
	dir := strings.TrimSpace(*notificationDir)
	if dir == "" || !filepath.IsAbs(dir) || filepath.Clean(dir) != dir {
		log.Printf("eland-notify: notification directory %q must be a clean absolute path", *notificationDir)
		return 2
	}
	if *interval <= 0 {
		*interval = 250 * time.Millisecond
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if *once {
		if err := processOnce(ctx, dir, *configPath, *maxAge, true); err != nil {
			log.Printf("eland-notify: %v", err)
			return 1
		}
		return 0
	}
	lastError := ""
	lastMissing := false
	for {
		err := processOnce(ctx, dir, *configPath, *maxAge, false)
		delay := *interval
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				if !lastMissing {
					log.Printf("eland-notify: waiting for %s: %v", *configPath, err)
					lastMissing = true
				}
			} else if err.Error() != lastError {
				log.Printf("eland-notify: %v", err)
				lastError = err.Error()
				delay = 2 * time.Second
			} else {
				delay = 2 * time.Second
			}
		} else {
			lastError = ""
			lastMissing = false
		}
		select {
		case <-ctx.Done():
			return 0
		case <-time.After(delay):
		}
	}
}

func processOnce(ctx context.Context, dir, configPath string, maxAge time.Duration, logErrors bool) error {
	config, err := notify.LoadConfig(configPath)
	if err != nil {
		return err
	}
	if !config.Enabled {
		return nil
	}
	client, err := notify.NewClient(config)
	if err != nil {
		return err
	}
	result := notify.ProcessPending(ctx, dir, config, client, time.Now(), maxAge)
	if result.Delivered > 0 || result.Dropped > 0 {
		log.Printf("eland-notify: delivered=%d dropped=%d", result.Delivered, result.Dropped)
	}
	if len(result.Errors) > 0 {
		messages := make([]string, 0, len(result.Errors))
		for _, item := range result.Errors {
			messages = append(messages, item.Error())
			if logErrors {
				log.Printf("eland-notify: %v", item)
			}
		}
		return fmt.Errorf("%d attempt(s) failed: %s", len(result.Errors), strings.Join(messages, "; "))
	}
	return nil
}
