// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package eland

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type fakeLeaseInspector struct {
	status *LeaseStatus
	err    error
	asked  string
}

func (f *fakeLeaseInspector) Lease(_ context.Context, id string) (*LeaseStatus, error) {
	f.asked = id
	return f.status, f.err
}

func heldSnapshot() launchLeaseSnapshot {
	return launchLeaseSnapshot{
		State: "held", LeaseID: "lse_427",
		Keys:      []string{"build:global", "stack:development/x/blue"},
		ExpiresAt: "2026-12-18T20:01:33Z",
	}
}

func TestVerifyStopLeaseReportsStaleHold(t *testing.T) {
	inspector := &fakeLeaseInspector{status: &LeaseStatus{LeaseID: "lse_427", Valid: true}}
	got := verifyStopLease(context.Background(), inspector, heldSnapshot(), "stopped")
	if got == nil || got.Outcome != "lease-release-timeout" {
		t.Fatalf("result = %+v, want lease-release-timeout", got)
	}
	if inspector.asked != "lse_427" {
		t.Fatalf("asked for lease %q, want lse_427", inspector.asked)
	}
	if len(got.Resources) != 2 || got.ExpiresAt == "" {
		t.Fatalf("result does not carry the lease detail: %+v", got)
	}
}

func TestVerifyStopLeaseAcceptsAReleasedOrExpiredLease(t *testing.T) {
	for name, status := range map[string]*LeaseStatus{
		"absent":  nil,
		"expired": {LeaseID: "lse_427", Valid: false},
	} {
		t.Run(name, func(t *testing.T) {
			got := verifyStopLease(context.Background(), &fakeLeaseInspector{status: status}, heldSnapshot(), "stopped")
			if got == nil || got.Outcome != "released" {
				t.Fatalf("result = %+v, want released", got)
			}
		})
	}
}

func TestVerifyStopLeaseNamesBypassedAndUnverified(t *testing.T) {
	bypassed := verifyStopLease(context.Background(), &fakeLeaseInspector{}, heldSnapshot(), "forced")
	if bypassed == nil || bypassed.Outcome != "lease-release-bypassed" {
		t.Fatalf("bypassed = %+v", bypassed)
	}
	unverified := verifyStopLease(context.Background(), nil, heldSnapshot(), "stopped")
	if unverified == nil || unverified.Outcome != "lease-release-unverified" {
		t.Fatalf("unverified = %+v", unverified)
	}
	failed := verifyStopLease(context.Background(), &fakeLeaseInspector{err: errors.New("store unreadable")}, heldSnapshot(), "stopped")
	if failed == nil || failed.Outcome != "lease-release-unverified" || !strings.Contains(failed.Error, "store unreadable") {
		t.Fatalf("failed = %+v", failed)
	}
}

func TestVerifyStopLeaseLeavesALiveProcessAlone(t *testing.T) {
	got := verifyStopLease(context.Background(), &fakeLeaseInspector{}, heldSnapshot(), "timeout")
	if got == nil || got.Outcome != "lease-held" {
		t.Fatalf("result = %+v, want lease-held", got)
	}
}

func TestApplyLeaseResultMakesAStaleHoldNonSuccess(t *testing.T) {
	lease := &LeaseStopResult{
		Outcome: "lease-release-timeout", LeaseID: "lse_427",
		Resources: []string{"build:global"}, ExpiresAt: "2026-12-18T20:01:33Z",
	}
	outcome, message := applyLeaseResult("stopped", "Stopped Hartebeest", lease)
	if outcome != "lease-release-timeout" {
		t.Fatalf("outcome = %q, want lease-release-timeout", outcome)
	}
	for _, want := range []string{"lse_427", "build:global", "20:01:33Z", "still held"} {
		if !strings.Contains(message, want) {
			t.Errorf("message = %q, want %q", message, want)
		}
	}
	outcome, message = applyLeaseResult("stopped", "Stopped Hartebeest", &LeaseStopResult{Outcome: "released"})
	if outcome != "stopped" || message != "Stopped Hartebeest" {
		t.Fatalf("a released lease changed the stop result: %q %q", outcome, message)
	}
}

func TestReadLeaseSnapshotFile(t *testing.T) {
	stateDir := t.TempDir()
	body := `{"v":1,"state":"held","leaseId":"lse_427","keys":["build:global"],"expiresAt":"2026-12-18T20:01:33Z"}`
	if err := os.WriteFile(filepath.Join(stateDir, "lease.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	snapshot, ok := readLeaseSnapshotFile(stateDir)
	if !ok || snapshot.LeaseID != "lse_427" || snapshot.State != "held" || len(snapshot.Keys) != 1 {
		t.Fatalf("snapshot = %+v ok=%t", snapshot, ok)
	}
	if _, ok := readLeaseSnapshotFile(filepath.Join(stateDir, "missing")); ok {
		t.Fatal("a missing state directory produced a snapshot")
	}
}
