// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package records

import (
	"strings"
	"testing"
)

// TestRouteStateDecodesTheContractRow pins the v2 `@state` shape, including the
// fields that keep route vocabulary apart from liveness vocabulary.
func TestRouteStateDecodesTheContractRow(t *testing.T) {
	row := `{"v":1,"seq":7,"ts":"2026-12-08T03:18:45.695Z","issue":"example-org/example-project#4979",` +
		`"run":"20261207T051450Z-4eeba38bc902119e","host":"apollo-development-green-supervisor",` +
		`"step":"feature-reviewed-5","agent":"reviewer",` +
		`"instance":"000315s703402Z-251317-reviewer",` +
		`"agentRun":"apollo-development-green-supervisor/20261208/000315s703402Z-251317-reviewer",` +
		`"from":"feature-reviewed","to":"fixing","outcome":"completed",` +
		`"decision":"request_changes","reason":"feature-review.verdict=request_changes",` +
		`"durationMs":123456,"evidence":[".../feature-review.verdict"],"terminal":false}`
	decoded, err := DecodeRouteState([]byte(row))
	if err != nil {
		t.Fatal(err)
	}
	if decoded.Seq != 7 || decoded.From != "feature-reviewed" || decoded.To != "fixing" {
		t.Fatalf("decoded = %+v", decoded)
	}
	if decoded.Outcome != RouteCompleted || decoded.Decision != "request_changes" {
		t.Fatalf("decoded = %+v", decoded)
	}
	if decoded.AgentRun == "" || len(decoded.Evidence) != 1 || decoded.Terminal {
		t.Fatalf("decoded = %+v", decoded)
	}
}

// TestStoppedRouteVisitMustNotMove pins the stopped-visit rule: from == to, and
// the reason is mandatory.
func TestStoppedRouteVisitMustNotMove(t *testing.T) {
	base := `{"v":1,"seq":2,"ts":"2026-12-08T03:18:45Z","issue":"o/r#1","run":"r","host":"h",` +
		`"step":"s","agent":"a","instance":"i","from":"fixing","to":"fixing","outcome":"stopped","reason":"operator stop"}`
	if _, err := DecodeRouteState([]byte(base)); err != nil {
		t.Fatalf("a stopped visit that does not move must decode: %v", err)
	}
	moved := strings.Replace(base, `"to":"fixing"`, `"to":"done"`, 1)
	if _, err := DecodeRouteState([]byte(moved)); err == nil {
		t.Fatal("a stopped visit that moved must be refused")
	}
	reasonless := strings.Replace(base, `,"reason":"operator stop"`, "", 1)
	if _, err := DecodeRouteState([]byte(reasonless)); err == nil {
		t.Fatal("a stopped visit without a reason must be refused")
	}
}

// TestRouteStateRefusesUnusableRows pins the fields a reader cannot invent: a
// sequence, both route states, and a known outcome.
func TestRouteStateRefusesUnusableRows(t *testing.T) {
	base := `{"v":1,"seq":1,"ts":"2026-12-08T03:18:45Z","issue":"o/r#1","run":"r","host":"h",` +
		`"step":"s","agent":"a","instance":"i","from":"a","to":"b","outcome":"completed"}`
	if _, err := DecodeRouteState([]byte(base)); err != nil {
		t.Fatalf("the valid row must decode: %v", err)
	}
	for _, tc := range []struct{ name, row string }{
		{"zero seq", strings.Replace(base, `"seq":1`, `"seq":0`, 1)},
		{"no from", strings.Replace(base, `"from":"a"`, `"from":""`, 1)},
		{"no to", strings.Replace(base, `"to":"b"`, `"to":""`, 1)},
		{"unknown outcome", strings.Replace(base, `"outcome":"completed"`, `"outcome":"paused"`, 1)},
		{"no timestamp", `{"v":1,"seq":1,"issue":"o/r#1","from":"a","to":"b","outcome":"completed"}`},
	} {
		if _, err := DecodeRouteState([]byte(tc.row)); err == nil {
			t.Errorf("%s must be refused", tc.name)
		}
	}
}
