// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package notify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// ProcessResult summarizes one pass over the notification directory.
type ProcessResult struct {
	Delivered int
	Dropped   int
	Errors    []error
}

// ProcessPending delivers every pending event in dir to the configured session.
// A successfully delivered (or stale/malformed) packet is removed; a failed
// delivery remains for the next pass. Stale packets are those older than the
// current designation or older than maxAge.
func ProcessPending(ctx context.Context, dir string, config Config, client *Client, now time.Time, maxAge time.Duration) ProcessResult {
	var result ProcessResult
	if !config.Enabled || client == nil {
		return result
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return result
		}
		result.Errors = append(result.Errors, fmt.Errorf("read notification directory: %w", err))
		return result
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || strings.HasPrefix(name, ".") || !strings.HasSuffix(name, ".json") {
			continue
		}
		names = append(names, name)
	}
	sort.Strings(names)
	designated, _ := parseTime(config.UpdatedAt)
	for _, name := range names {
		if ctx.Err() != nil {
			return result
		}
		path := filepath.Join(dir, name)
		raw, readErr := os.ReadFile(path)
		if readErr != nil {
			result.Errors = append(result.Errors, fmt.Errorf("read %s: %w", name, readErr))
			continue
		}
		var event Event
		if err := json.Unmarshal(raw, &event); err != nil || event.Validate() != nil {
			if removeErr := os.Remove(path); removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
				result.Errors = append(result.Errors, fmt.Errorf("remove malformed %s: %w", name, removeErr))
			} else {
				result.Dropped++
			}
			continue
		}
		occurred, _ := parseTime(event.OccurredAt)
		if (!designated.IsZero() && occurred.Before(designated)) ||
			(maxAge > 0 && !now.IsZero() && now.Sub(occurred) > maxAge) {
			if removeErr := os.Remove(path); removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
				result.Errors = append(result.Errors, fmt.Errorf("remove stale %s: %w", name, removeErr))
			} else {
				result.Dropped++
			}
			continue
		}
		if err := client.Deliver(ctx, event); err != nil {
			result.Errors = append(result.Errors, fmt.Errorf("deliver %s: %w", name, err))
			continue
		}
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			result.Errors = append(result.Errors, fmt.Errorf("remove delivered %s: %w", name, err))
			continue
		}
		result.Delivered++
	}
	return result
}

// ClearPending removes every pending JSON notification packet in dir. Hidden
// temporary files and non-JSON files are left alone; a missing directory is
// already empty.
func ClearPending(dir string) error {
	if strings.TrimSpace(dir) == "" {
		return fmt.Errorf("notification directory is empty")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("read notification directory: %w", err)
	}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || strings.HasPrefix(name, ".") || !strings.HasSuffix(name, ".json") {
			continue
		}
		path := filepath.Join(dir, name)
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("remove pending %s: %w", name, err)
		}
	}
	return nil
}

func parseTime(value string) (time.Time, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return time.Time{}, nil
	}
	return time.Parse(time.RFC3339Nano, value)
}
