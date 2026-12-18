// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package eland

import (
	"context"
	"strings"
	"time"
)

// LeaseStopResult is the lease half of a stop result. It is separate from the
// process outcome: a stopped process whose lease is still held is not a clean
// stop, and a process that is still running may legitimately still hold one.
type LeaseStopResult struct {
	Outcome   string   `json:"outcome"`
	LeaseID   string   `json:"leaseId,omitempty"`
	Resources []string `json:"resources,omitempty"`
	ExpiresAt string   `json:"expiresAt,omitempty"`
	Error     string   `json:"error,omitempty"`
}

// verifyStopLease checks the consequence of a stop against the writer's lease
// snapshot and Kudu. It never claims a release from process exit alone: the
// lease must be absent or expired in the store, or the result says otherwise.
func verifyStopLease(ctx context.Context, inspector LeaseInspector, snapshot launchLeaseSnapshot, processOutcome string) *LeaseStopResult {
	if snapshot.State != "held" || strings.TrimSpace(snapshot.LeaseID) == "" {
		return nil
	}
	result := &LeaseStopResult{
		LeaseID: snapshot.LeaseID, Resources: append([]string(nil), snapshot.Keys...),
		ExpiresAt: snapshot.ExpiresAt,
	}
	switch processOutcome {
	case "forced":
		// SIGKILL cannot run the writer's release path. The TTL is the only
		// fallback, and the operator must see that it is now in force.
		result.Outcome = "lease-release-bypassed"
		return result
	case "stopped", "not-running":
	default:
		// The process is still running, or was never ours to stop. The lease is
		// not necessarily stale, so report it as still held rather than as a
		// release timeout.
		result.Outcome = "lease-held"
		return result
	}
	if inspector == nil {
		result.Outcome = "lease-release-unverified"
		result.Error = "no lease inspector configured"
		return result
	}
	queryCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	status, err := inspector.Lease(queryCtx, snapshot.LeaseID)
	if err != nil {
		result.Outcome = "lease-release-unverified"
		result.Error = err.Error()
		return result
	}
	if status != nil && status.Valid {
		result.Outcome = "lease-release-timeout"
		return result
	}
	result.Outcome = "released"
	return result
}

// applyLeaseResult folds the lease answer into the stop result. A clean release
// leaves the process outcome and message alone; every other lease outcome is
// named in both, so the caller cannot report plain success.
func applyLeaseResult(processOutcome, message string, lease *LeaseStopResult) (string, string) {
	if lease == nil || lease.Outcome == "released" {
		return processOutcome, message
	}
	detail := leaseMessage(lease)
	if strings.TrimSpace(message) == "" {
		message = detail
	} else {
		message += "; " + detail
	}
	switch lease.Outcome {
	case "lease-release-timeout", "lease-release-bypassed", "lease-release-unverified":
		return lease.Outcome, message
	case "lease-held":
		if processOutcome == "not-running" {
			return "lease-held", message
		}
	}
	return processOutcome, message
}

// leaseAction is the intervention action that records one lease outcome. The
// outcome vocabulary already names the lease where it needs to; `released` is
// the one that needs the prefix.
func leaseAction(outcome string) string {
	if strings.HasPrefix(outcome, "lease-") {
		return outcome
	}
	return "lease-" + outcome
}

func leaseMessage(lease *LeaseStopResult) string {
	if lease == nil {
		return ""
	}
	text := "lease " + valueOr(lease.LeaseID, "unknown")
	if len(lease.Resources) > 0 {
		text += " (" + strings.Join(lease.Resources, ", ") + ")"
	}
	switch lease.Outcome {
	case "lease-release-timeout":
		text += " is still held after the stop"
	case "lease-release-bypassed":
		text += " was not released because SIGKILL bypassed the writer"
	case "lease-release-unverified":
		text += " release could not be verified"
	case "lease-held":
		text += " is still held"
	default:
		text += " " + lease.Outcome
	}
	if lease.ExpiresAt != "" {
		text += ", expires " + lease.ExpiresAt
	}
	if lease.Error != "" {
		text += ": " + lease.Error
	}
	return text
}
