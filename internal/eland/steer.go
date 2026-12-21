// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package eland

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const (
	// commandDetail bounds what a failed steer command contributes to the
	// @interventions row. It is a diagnostic, not a transcript.
	commandDetail = 512
)

// Steerer delivers one wake. The production implementation invokes Hartebeest's
// steer, which recovers the run from the ready file and owns Klipspringer; tests
// substitute a recorder.
type Steerer interface {
	Steer(ctx context.Context, readyFile, text string) (string, error)
}

// HartebeestSteerer runs `hartebeest steer --ready-file <path> --text <text>`.
// Eland names Hartebeest only: the run, the Klipspringer binary and the recorded
// launch are Hartebeest's to resolve.
type HartebeestSteerer struct {
	Binary  string
	Timeout time.Duration
}

// Steer delivers one text to the instance named by readyFile.
func (s HartebeestSteerer) Steer(ctx context.Context, readyFile, text string) (string, error) {
	if strings.TrimSpace(readyFile) == "" {
		return "", errors.New("no readyFile recorded in @session")
	}
	if !filepath.IsAbs(readyFile) || filepath.Clean(readyFile) != readyFile {
		return "", fmt.Errorf("readyFile %q is not a clean absolute path", readyFile)
	}
	binary := s.Binary
	if strings.TrimSpace(binary) == "" {
		binary = "hartebeest"
	}
	timeout := s.Timeout
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	commandCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	command := exec.CommandContext(commandCtx, binary, "steer", "--ready-file", readyFile, "--text", text)
	output, err := command.CombinedOutput()
	if err != nil {
		return bounded(string(output), commandDetail), err
	}
	return bounded(string(output), commandDetail), nil
}

// bounded trims one diagnostic string to a fixed, safe size.
func bounded(value string, limit int) string {
	value = strings.TrimSpace(value)
	if len(value) <= limit {
		return value
	}
	return value[:limit] + "…"
}
