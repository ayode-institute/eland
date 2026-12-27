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

func TestDecodeControl(t *testing.T) {
	raw := []byte(`{"v":1,"eventId":"evt-1","ts":"2026-12-27T02:00:00Z","issue":"o/p#1","run":"run-1","host":"h","step":"implemented-1","instance":"inst-1","agent":"implementer","event":"pause-requested","state":"pause-requested","previousState":"running","pendingOn":["tool"],"activeRequests":1,"activeToolCalls":[{"callId":"call-1","tool":"shell","phase":"input","ts":"2026-12-27T01:59:59Z"}],"requestId":"req-1","source":"command","reason":"operator asked"}`)
	row, err := DecodeControl(raw)
	if err != nil {
		t.Fatal(err)
	}
	if row.V != 1 || row.Event != ControlEventPauseRequested ||
		row.State != ControlStatePauseRequested || row.PreviousState != ControlStateRunning ||
		row.Instance != "inst-1" || row.EventID != "evt-1" || row.ActiveRequests != 1 ||
		len(row.ActiveToolCalls) != 1 || row.ActiveToolCalls[0].CallID != "call-1" ||
		row.RequestID != "req-1" || row.Reason != "operator asked" {
		t.Fatalf("row = %+v", row)
	}
}

func TestDecodeControlRefusals(t *testing.T) {
	base := `"ts":"2026-12-27T02:00:00Z","issue":"o/p#1","run":"run-1","host":"h","step":"implemented-1","instance":"inst-1","agent":"implementer"`
	for name, body := range map[string]string{
		"version 0":          `{"v":0,` + base + `,"event":"running","state":"running"}`,
		"version 2":          `{"v":2,` + base + `,"event":"running","state":"running"}`,
		"missing ts":         `{"v":1,"issue":"o/p#1","event":"running","state":"running"}`,
		"invalid ts":         `{"v":1,"ts":"yesterday","event":"running","state":"running"}`,
		"unknown event":      `{"v":1,` + base + `,"event":"stopped","state":"running"}`,
		"unknown state":      `{"v":1,` + base + `,"event":"running","state":"paused"}`,
		"unknown previous":   `{"v":1,` + base + `,"event":"running","state":"running","previousState":"paused"}`,
		"unknown field":      `{"v":1,` + base + `,"event":"running","state":"running","phase":"legacy"}`,
		"missing event":      `{"v":1,` + base + `,"state":"running"}`,
		"active non-integer": `{"v":1,` + base + `,"event":"running","state":"running","activeRequests":"none"}`,
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := DecodeControl([]byte(body)); err == nil {
				t.Fatalf("%s must be refused", name)
			}
		})
	}
	_, err := DecodeControl([]byte(`{"v":1,"ts":"2026-12-27T02:00:00Z","event":"running","state":"running","legacyState":"active"}`))
	if err == nil || !strings.Contains(err.Error(), "legacyState") {
		t.Fatalf("err = %v, want an unknown-field refusal naming legacyState", err)
	}
}
