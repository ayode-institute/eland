// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package render

// ModelIssue is one issue currently handled by a live model identity.
type ModelIssue struct {
	Issue   string `json:"issue"`
	Agent   string `json:"agent,omitempty"`
	Step    string `json:"step,omitempty"`
	Verdict string `json:"verdict,omitempty"`
}

// ModelAlternative is one candidate model considered for an agent, with its
// catalog pricing and whether it was the selected identity.
type ModelAlternative struct {
	Provider              string   `json:"provider"`
	Creator               string   `json:"creator,omitempty"`
	Model                 string   `json:"model"`
	ModelID               string   `json:"modelId,omitempty"`
	Effort                string   `json:"effort,omitempty"`
	InputCostPerToken     *float64 `json:"inputCostPerToken,omitempty"`
	CachedCostPerToken    *float64 `json:"cachedCostPerToken,omitempty"`
	OutputCostPerToken    *float64 `json:"outputCostPerToken,omitempty"`
	ReasoningCostPerToken *float64 `json:"reasoningCostPerToken,omitempty"`
	Selected              bool     `json:"selected"`
	Reason                string   `json:"reason,omitempty"`
}

// ModelUsage is one model currently in use, with its catalog identity, per-token
// prices, the usage measured across the live instances using it, the issues
// those instances handle, and the alternatives considered for the agent.
type ModelUsage struct {
	Provider              string             `json:"provider"`
	Creator               string             `json:"creator,omitempty"`
	Model                 string             `json:"model"`
	ModelID               string             `json:"modelId,omitempty"`
	Effort                string             `json:"effort,omitempty"`
	InputCostPerToken     *float64           `json:"inputCostPerToken,omitempty"`
	CachedCostPerToken    *float64           `json:"cachedCostPerToken,omitempty"`
	OutputCostPerToken    *float64           `json:"outputCostPerToken,omitempty"`
	ReasoningCostPerToken *float64           `json:"reasoningCostPerToken,omitempty"`
	InputTokens           int64              `json:"inputTokens"`
	OutputTokens          int64              `json:"outputTokens"`
	CachedTokens          int64              `json:"cachedTokens"`
	ReasoningTokens       int64              `json:"reasoningTokens"`
	ToolCalls             int64              `json:"toolCalls"`
	CostUSD               *float64           `json:"costUSD,omitempty"`
	CostEstimated         bool               `json:"costEstimated,omitempty"`
	Instances             int                `json:"instances"`
	UsageKnown            bool               `json:"usageKnown"`
	SelectionReason       string             `json:"selectionReason,omitempty"`
	Issues                []ModelIssue       `json:"issues,omitempty"`
	Alternatives          []ModelAlternative `json:"alternatives,omitempty"`
}
