// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package assistant

// Target is the recorded question Eland resolved for one assistant session.
// Eland derives every field from its queue row, escalation record and the
// requesting step's launch envelope; Oribi supplies only the ticket identity.
type Target struct {
	Issue          string
	Ticket         uint64
	Step           string
	State          string
	CorrelationID  string
	Question       string
	Finding        string
	QuestionRecord string
	DecisionRef    string
	ResponseRecord string
	StepDir        string
	LaunchFile     string
}
