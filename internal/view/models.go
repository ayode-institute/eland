// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package view

import (
	"sort"
	"strings"
	"unicode"

	"github.com/ayode-institute/eland/internal/view/records"
	"github.com/ayode-institute/eland/internal/view/registry"
	"github.com/ayode-institute/eland/internal/view/render"
)

// catalogModelFor looks up one model's published metadata and per-token prices.
// It is a variable so a test can supply a catalog without network access.
var catalogModelFor = registry.CatalogModelFor

// Models returns the models currently in use by non-terminal live instances,
// sorted alphabetically by display model name. Usage is summed across the live
// instances using each model.
func (s *Service) Models() ([]render.ModelUsage, error) {
	state, _, err := s.liveState()
	if err != nil {
		return []render.ModelUsage{}, err
	}
	rows := state.modelsOf()
	if rows == nil {
		rows = []render.ModelUsage{}
	}
	return rows, nil
}

type modelAccumulator struct {
	provider, modelID, effort string
	instances                 int
	inputTokens               int64
	outputTokens              int64
	cachedTokens              int64
	reasoningTokens           int64
	toolCalls                 int64
	usageKnown                bool
	costSum                   float64
	costSeen                  bool
	costComplete              bool
	costEstimated             bool
}

func (s liveState) modelsOf() []render.ModelUsage {
	accs := map[string]*modelAccumulator{}
	for _, instance := range s.document.Instances {
		if strings.TrimSpace(instance.Model) == "" {
			continue
		}
		if instance.Workflow != nil && instance.Workflow.Status == records.StatusTerminal {
			continue
		}
		provider, modelID, effort := parseModelIdentity(instance.Model)
		key := provider + "\x00" + modelID + "\x00" + effort
		acc := accs[key]
		if acc == nil {
			acc = &modelAccumulator{
				provider: provider, modelID: modelID, effort: effort,
				usageKnown: true, costComplete: true,
			}
			accs[key] = acc
		}
		acc.instances++
		leaf := s.leaves[instance.Key]
		if leaf == nil || strings.TrimSpace(instance.Instance) == "" {
			acc.usageKnown, acc.costComplete = false, false
			continue
		}
		stat, err := leaf.HistoryStat(instance.Instance)
		if err != nil {
			acc.usageKnown, acc.costComplete = false, false
			continue
		}
		acc.inputTokens += stat.InputTokens
		acc.cachedTokens += stat.CachedTokens
		acc.outputTokens += stat.OutputTokens
		acc.reasoningTokens += stat.ReasoningTokens
		acc.toolCalls += int64(stat.ToolCalls)
		if stat.CostUSD != nil {
			acc.costSum += *stat.CostUSD
			acc.costSeen = true
			acc.costEstimated = acc.costEstimated || stat.CostEstimated
		} else if stat.InputTokens+stat.CachedTokens+stat.OutputTokens+stat.ReasoningTokens > 0 {
			acc.costComplete = false
		}
	}

	rows := make([]render.ModelUsage, 0, len(accs))
	for _, acc := range accs {
		info, priced := catalogModelFor(acc.provider, acc.modelID)
		row := render.ModelUsage{
			Provider:        displayProvider(acc.provider),
			Creator:         displayCreator(info.Creator),
			ModelID:         acc.modelID,
			Effort:          displayEffort(acc.effort),
			InputTokens:     acc.inputTokens,
			OutputTokens:    acc.outputTokens,
			CachedTokens:    acc.cachedTokens,
			ReasoningTokens: acc.reasoningTokens,
			ToolCalls:       acc.toolCalls,
			Instances:       acc.instances,
			UsageKnown:      acc.usageKnown,
		}
		if row.Creator == "" {
			row.Creator = displayCreator(creatorFromModelID(acc.modelID))
		}
		row.Model = strings.TrimSpace(info.Name)
		if !priced || row.Model == "" {
			row.Model = fallbackModelName(acc.modelID)
		}
		if priced {
			input := info.InputCost
			cached := info.CachedCost
			output := info.OutputCost
			row.InputCostPerToken = &input
			row.CachedCostPerToken = &cached
			row.OutputCostPerToken = &output
		}
		if acc.costComplete && acc.costSeen {
			total := acc.costSum
			row.CostUSD = &total
			row.CostEstimated = acc.costEstimated
		}
		rows = append(rows, row)
	}
	sort.Slice(rows, func(left, right int) bool {
		leftName, rightName := strings.ToLower(rows[left].Model), strings.ToLower(rows[right].Model)
		if leftName != rightName {
			return leftName < rightName
		}
		if rows[left].Creator != rows[right].Creator {
			return rows[left].Creator < rows[right].Creator
		}
		if rows[left].Provider != rows[right].Provider {
			return rows[left].Provider < rows[right].Provider
		}
		if rows[left].Effort != rows[right].Effort {
			return rows[left].Effort < rows[right].Effort
		}
		return rows[left].ModelID < rows[right].ModelID
	})
	return rows
}

// parseModelIdentity splits the liveness model provenance string
// "<provider>/<model id>[ effort=<effort>]".
func parseModelIdentity(text string) (provider, modelID, effort string) {
	text = strings.TrimSpace(text)
	if at := strings.Index(text, " effort="); at >= 0 {
		effort = strings.TrimSpace(text[at+len(" effort="):])
		text = text[:at]
	}
	if slash := strings.Index(text, "/"); slash > 0 {
		return text[:slash], text[slash+1:], effort
	}
	return "", text, effort
}

func creatorFromModelID(modelID string) string {
	if slash := strings.Index(modelID, "/"); slash > 0 {
		return modelID[:slash]
	}
	return ""
}

func fallbackModelName(modelID string) string {
	if slash := strings.LastIndex(modelID, "/"); slash >= 0 {
		modelID = modelID[slash+1:]
	}
	words := strings.FieldsFunc(modelID, func(r rune) bool { return r == '-' || r == '_' })
	for index, word := range words {
		words[index] = titleWord(word)
	}
	if len(words) == 0 {
		return strings.TrimSpace(modelID)
	}
	return strings.Join(words, " ")
}

func titleWord(text string) string {
	text = strings.TrimSpace(text)
	if text == "" {
		return ""
	}
	runes := []rune(strings.ToLower(text))
	runes[0] = unicode.ToUpper(runes[0])
	return string(runes)
}

func displayProvider(provider string) string {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "openrouter":
		return "OpenRouter"
	case "vercel":
		return "Vercel"
	}
	return titleWord(provider)
}

func displayCreator(creator string) string {
	key := strings.ToLower(strings.TrimSpace(creator))
	switch key {
	case "openai":
		return "OpenAI"
	case "anthropic":
		return "Anthropic"
	case "google":
		return "Google"
	case "deepseek":
		return "DeepSeek"
	case "moonshotai":
		return "MoonshotAI"
	case "meta-llama", "meta":
		return "Meta"
	case "x-ai", "xai":
		return "xAI"
	case "mistralai":
		return "Mistral AI"
	case "alibaba":
		return "Alibaba"
	case "amazon":
		return "Amazon"
	case "cohere":
		return "Cohere"
	case "nvidia":
		return "NVIDIA"
	case "qwen":
		return "Qwen"
	case "z-ai":
		return "Z.ai"
	}
	return titleWord(creator)
}

func displayEffort(effort string) string {
	key := strings.ToLower(strings.TrimSpace(effort))
	if key == "xhigh" {
		return "XHigh"
	}
	return titleWord(effort)
}
