// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package render

// ModelUsage is one model currently in use, with its catalog identity, per-token
// prices and the usage measured across the live instances using it.
type ModelUsage struct {
	Provider           string   `json:"provider"`
	Creator            string   `json:"creator,omitempty"`
	Model              string   `json:"model"`
	ModelID            string   `json:"modelId,omitempty"`
	Effort             string   `json:"effort,omitempty"`
	InputCostPerToken  *float64 `json:"inputCostPerToken,omitempty"`
	CachedCostPerToken *float64 `json:"cachedCostPerToken,omitempty"`
	OutputCostPerToken *float64 `json:"outputCostPerToken,omitempty"`
	InputTokens        int64    `json:"inputTokens"`
	OutputTokens       int64    `json:"outputTokens"`
	CachedTokens       int64    `json:"cachedTokens"`
	ReasoningTokens    int64    `json:"reasoningTokens"`
	ToolCalls          int64    `json:"toolCalls"`
	CostUSD            *float64 `json:"costUSD,omitempty"`
	CostEstimated      bool     `json:"costEstimated,omitempty"`
	Instances          int      `json:"instances"`
	UsageKnown         bool     `json:"usageKnown"`
}
