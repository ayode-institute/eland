// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package records

import (
	"encoding/json"
	"fmt"
)

// DeltaClass is the `@provider` delta class. There is deliberately no "other"
// bucket: a character that cannot be classified as model output is not counted,
// so no keep-alive can hide in one.
type DeltaClass string

const (
	ClassReasoning DeltaClass = "reasoning"
	ClassContent   DeltaClass = "content"
	ClassToolArgs  DeltaClass = "tool_args"
)

// Known reports whether c is a delta class this contract defines.
func (c DeltaClass) Known() bool {
	switch c {
	case ClassReasoning, ClassContent, ClassToolArgs:
		return true
	}
	return false
}

// ProviderKind is the discriminator on a `@provider` row.
type ProviderKind string

const (
	ProviderAttempt ProviderKind = "attempt"
	ProviderDelta   ProviderKind = "delta"
	ProviderFinish  ProviderKind = "finish"
)

// Counts is the `chars` / `cumulative` triple.
type Counts struct {
	Reasoning int64 `json:"reasoning"`
	Content   int64 `json:"content"`
	ToolArgs  int64 `json:"toolArgs"`
}

// Terminal is the finish row's authoritative classification of how a turn
// ended.
//
// A reader classifies from this, never from `failure` or `outcome` alone. The
// two summary fields are the writer's own view and may lag the frame; a measured
// turn carried `failure:"partial_stream"`, `error.kind:"parent_canceled"` and
// `terminal:"none"` while the upstream frame said `finish_reason:"error"`. All
// three summary fields were misleading.
type Terminal struct {
	Kind     string `json:"kind"`
	Source   string `json:"source"`
	FrameID  string `json:"frameId"`
	Provider string `json:"provider"`
	Model    string `json:"model"`
}

// Provider is one `@provider` row. One type carries all three kinds because the
// collection carries all three, and the discriminator is `kind`.
//
// `chars` is an integer on a delta row and an object on a finish row, so it is
// held raw and interpreted per kind. A single typed field would silently accept
// one shape and drop the other.
type Provider struct {
	Common
	Kind ProviderKind `json:"kind"`

	// attempt
	Attempt             int64  `json:"attempt"`
	ProviderName        string `json:"provider"`
	Route               string `json:"route"`
	ModelName           string `json:"model"`
	Profile             string `json:"profile"`
	Effort              string `json:"effort"`
	ReqID               string `json:"reqId"`
	PromptTokens        int64  `json:"promptTokens"`
	MaxCompletionTokens int64  `json:"maxCompletionTokens"`

	// delta
	WindowMs    int64           `json:"windowMs"`
	Class       DeltaClass      `json:"class"`
	CharsRaw    json.RawMessage `json:"chars"`
	Cumulative  *Counts         `json:"cumulative"`
	FirstByteMs int64           `json:"firstByteMs"`
	GapMs       int64           `json:"gapMs"`

	// finish
	Outcome      string    `json:"outcome"`
	FinishReason string    `json:"finishReason"`
	Failure      string    `json:"failure"`
	DurationMs   int64     `json:"durationMs"`
	Deduped      int64     `json:"deduped"`
	Terminal     *Terminal `json:"terminal"`
}

// DecodeProvider decodes one `@provider` row.
func DecodeProvider(raw []byte) (Provider, error) {
	var row Provider
	if err := strict(raw, &row); err != nil {
		return Provider{}, fmt.Errorf("decode @provider: %w", err)
	}
	switch row.Kind {
	case ProviderAttempt, ProviderDelta, ProviderFinish:
	default:
		return Provider{}, fmt.Errorf("decode @provider: unrecognized kind %q", row.Kind)
	}
	return row, nil
}

// DeltaChars returns the integer character count of a delta row.
func (p Provider) DeltaChars() (int64, error) {
	if p.Kind != ProviderDelta {
		return 0, fmt.Errorf("delta chars requested from a %s row", p.Kind)
	}
	var n int64
	if err := json.Unmarshal(p.CharsRaw, &n); err != nil {
		return 0, fmt.Errorf("delta chars is not an integer: %w", err)
	}
	return n, nil
}

// FinishChars returns the per-class character totals of a finish row.
func (p Provider) FinishChars() (Counts, error) {
	if p.Kind != ProviderFinish {
		return Counts{}, fmt.Errorf("finish chars requested from a %s row", p.Kind)
	}
	var counts Counts
	if err := json.Unmarshal(p.CharsRaw, &counts); err != nil {
		return Counts{}, fmt.Errorf("finish chars is not a class triple: %w", err)
	}
	return counts, nil
}

// Outcome is how a turn ended, classified from the terminal frame.
type Outcome string

const (
	// OutcomeFinalAnswer is success/stop: a final answer was produced.
	OutcomeFinalAnswer Outcome = "final-answer"
	// OutcomeTurnBoundary is success/tool_calls: a turn boundary, work continues.
	OutcomeTurnBoundary Outcome = "turn-boundary"
	// OutcomeTruncated is success/length: the step did not finish.
	OutcomeTruncated Outcome = "truncated"
	// OutcomeProviderFailure is an upstream terminal error. It is not a stall and
	// not the caller's failure, and waiting cannot fix it.
	OutcomeProviderFailure Outcome = "provider-failure"
	// OutcomeCallerCancellation is a turn that ended with no upstream terminal
	// frame because the caller left.
	OutcomeCallerCancellation Outcome = "caller-cancellation"
	// OutcomeUnrecognized is a row this contract does not classify. It is
	// reported, never forced into another outcome.
	OutcomeUnrecognized Outcome = "unrecognized"
)

// ClassifyTurn classifies a finish row from its terminal frame.
//
// The terminal frame has precedence over every summary field. A turn whose
// terminal is an upstream error is a provider failure even when the writer's
// `failure` names a cancellation; a turn whose terminal is absent is a caller
// cancellation even when the writer's `failure` names the provider.
//
// Two writers describe the terminal differently. The contract's finish row pairs
// a `terminal` with an `outcome`/`finishReason` summary; the gateway writes only
// the `terminal`, whose `kind` IS the provider's finish reason. So the terminal
// kind is read directly and only an unrecognized kind falls through to the
// summary — which is why a gateway turn that ended in `stop` is a final answer
// rather than "unrecognized".
//
// The reason string always names the record the conclusion came from, so a
// report can cite it.
func ClassifyTurn(p Provider) (Outcome, string, error) {
	if p.Kind != ProviderFinish {
		return OutcomeUnrecognized, "", fmt.Errorf("turn classification requires a finish row, got %s", p.Kind)
	}
	if terminal := p.Terminal; terminal != nil {
		switch terminal.Kind {
		case "error":
			if terminal.Source == "upstream" {
				return OutcomeProviderFailure, fmt.Sprintf(
					"terminal{kind:error, source:upstream} frame %s provider %s model %s",
					quoteOr(terminal.FrameID, "unrecorded"), quoteOr(terminal.Provider, "unrecorded"), quoteOr(terminal.Model, "unrecorded"),
				), nil
			}
			return OutcomeUnrecognized, fmt.Sprintf(
				"terminal{kind:error, source:%s} is not a classification this contract defines",
				quoteOr(terminal.Source, "unrecorded"),
			), nil
		case "none":
			return OutcomeCallerCancellation, "terminal{kind:none}: no upstream terminal frame arrived", nil
		case "stop", "done":
			return OutcomeFinalAnswer, fmt.Sprintf("terminal{kind:%s, source:%s}", terminal.Kind, quoteOr(terminal.Source, "unrecorded")), nil
		case "tool_calls", "tool_use":
			return OutcomeTurnBoundary, fmt.Sprintf("terminal{kind:%s, source:%s}: a turn boundary, so the work continues", terminal.Kind, quoteOr(terminal.Source, "unrecorded")), nil
		case "length", "truncated", "response_limit":
			return OutcomeTruncated, fmt.Sprintf("terminal{kind:%s, source:%s}: the output was cut short, so the step did not finish", terminal.Kind, quoteOr(terminal.Source, "unrecorded")), nil
		}
	}
	switch {
	case p.Outcome == "success" && p.FinishReason == "stop":
		return OutcomeFinalAnswer, "outcome:success finishReason:stop", nil
	case p.Outcome == "success" && p.FinishReason == "tool_calls":
		return OutcomeTurnBoundary, "outcome:success finishReason:tool_calls", nil
	case p.Outcome == "success" && p.FinishReason == "length":
		return OutcomeTruncated, "outcome:success finishReason:length", nil
	}
	if p.Terminal != nil {
		return OutcomeUnrecognized, fmt.Sprintf("terminal{kind:%s} is not a classification this contract defines", quoteOr(p.Terminal.Kind, "absent")), nil
	}
	return OutcomeUnrecognized, fmt.Sprintf("outcome:%s finishReason:%s is not a classification this contract defines",
		quoteOr(p.Outcome, "absent"), quoteOr(p.FinishReason, "absent")), nil
}

func quoteOr(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}
