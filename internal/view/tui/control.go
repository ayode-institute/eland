// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package tui

import (
	"strings"

	"github.com/ayode-institute/eland/internal/view/records"
)

// ControlRequest is one pause/resume action the interactive view forwards to
// Eland for the selected Workflows job. Action is "pause" or "resume"; LiveKey
// is the Sassaby _live claim key and Instance is the liveness instance id.
type ControlRequest struct {
	Action   string
	LiveKey  string
	Instance string
}

// CanPause reports whether the job-list cursor is on an open issue whose newest
// Sassaby @control state is running, and the control callback is configured.
func (m *Model) CanPause() bool {
	return m.canControl("pause")
}

// CanResume reports whether the job-list cursor is on an open issue whose newest
// Sassaby @control state is pause-effective, and the control callback is
// configured.
func (m *Model) CanResume() bool {
	return m.canControl("resume")
}

func (m *Model) canControl(action string) bool {
	if m.Control == nil || m.Focus != FocusJobs || m.Selected < 0 || m.Selected >= len(m.entries) {
		return false
	}
	row, ok := m.selectedRow()
	if !ok || row.Completed() {
		return false
	}
	switch action {
	case "pause":
		return row.ControlState == string(records.ControlStateRunning)
	case "resume":
		return row.ControlState == string(records.ControlStatePauseEffective)
	}
	return false
}

// prepareControl captures the selected live target for the runner to send to
// Eland off the event loop. An unavailable action is reported and not sent.
func (m *Model) prepareControl(action string) {
	if m.Focus != FocusJobs {
		return
	}
	if m.Control == nil {
		m.ControlNotice = action + " unavailable"
		return
	}
	row, ok := m.selectedRow()
	if !ok {
		return
	}
	if (action == "pause" && !m.CanPause()) || (action == "resume" && !m.CanResume()) {
		m.ControlNotice = controlRefusal(action, row)
		return
	}
	m.pendingControl = &ControlRequest{Action: action, LiveKey: row.Key, Instance: row.Instance}
	if action == "pause" {
		m.ControlNotice = "pausing…"
	} else {
		m.ControlNotice = "resuming…"
	}
}

// controlRefusal names why an action is unavailable for a row without sending
// any request.
func controlRefusal(action string, row Row) string {
	if row.Completed() {
		return action + " unavailable: the issue is closed"
	}
	if strings.TrimSpace(row.ControlState) == "" {
		return action + " unavailable: no @control state"
	}
	return action + " unavailable: control state is " + row.ControlState
}

// takePendingControl returns the request the key captured and clears it, so the
// runner launches exactly one call.
func (m *Model) takePendingControl() *ControlRequest {
	request := m.pendingControl
	m.pendingControl = nil
	return request
}

// controlMsg is one completed pause/resume call.
type controlMsg struct {
	request ControlRequest
	summary string
	err     error
}

// applyControl paints the result of one pause/resume call. A failure reports
// without hiding the row or asking for a refresh; success reports the summary
// and asks the runner to re-read the registry.
func (m *Model) applyControl(result controlMsg) {
	if result.err != nil {
		m.ControlNotice = result.request.Action + " failed: " + result.err.Error()
		return
	}
	m.ControlNotice = strings.TrimSpace(result.summary)
	if m.ControlNotice == "" {
		done := "paused"
		if result.request.Action == "resume" {
			done = "resumed"
		}
		target := result.request.LiveKey
		if target == "" {
			target = result.request.Instance
		}
		m.ControlNotice = strings.TrimSpace(done + " " + target)
	}
	m.ControlRequested = true
}
