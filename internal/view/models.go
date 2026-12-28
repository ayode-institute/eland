// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package view

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode"

	"github.com/ayode-institute/eland/internal/view/records"
	"github.com/ayode-institute/eland/internal/view/registry"
	"github.com/ayode-institute/eland/internal/view/render"
	"github.com/ayode-institute/eland/internal/view/roles"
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
	issues                    map[string]render.ModelIssue
	roleConfigs               []roleConfigRef
	selections                []*registry.SelectionAudit
}

type roleConfigRef struct {
	role string
	doc  *roles.Document
}

func (s liveState) modelsOf() []render.ModelUsage {
	accs := map[string]*modelAccumulator{}
	configCache := map[string]*roles.Document{}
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
				issues: map[string]render.ModelIssue{},
			}
			accs[key] = acc
		}
		acc.instances++
		if strings.TrimSpace(instance.Issue) != "" {
			acc.issues[instance.Issue] = render.ModelIssue{
				Issue: instance.Issue, Agent: instance.Agent, Step: instance.Step, Verdict: instance.Verdict,
			}
		}
		leaf := s.leaves[instance.Key]
		if leaf != nil && strings.TrimSpace(instance.Agent) != "" {
			if config := roleConfigForLeaf(leaf, configCache); config != nil {
				acc.roleConfigs = append(acc.roleConfigs, roleConfigRef{role: instance.Agent, doc: config})
			}
		}
		if leaf == nil || strings.TrimSpace(instance.Instance) == "" {
			acc.usageKnown, acc.costComplete = false, false
			continue
		}
		if audit, auditErr := leaf.SelectionAudit(instance.Instance); auditErr == nil && audit != nil {
			acc.selections = append(acc.selections, audit)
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
			reasoning := info.ReasoningCost
			if reasoning == 0 {
				reasoning = output
			}
			row.InputCostPerToken = &input
			row.CachedCostPerToken = &cached
			row.OutputCostPerToken = &output
			row.ReasoningCostPerToken = &reasoning
		}
		if acc.costComplete && acc.costSeen {
			total := acc.costSum
			row.CostUSD = &total
			row.CostEstimated = acc.costEstimated
		}
		row.Issues = sortedModelIssues(acc.issues)
		row.SelectionReason, row.Alternatives = modelAlternatives(acc)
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

// roleConfigForLeaf reads the agents configuration that planned a live run,
// caching each configuration path for one models read. The planning receipt
// names the configuration; the run's projected agents document is the fallback.
func roleConfigForLeaf(leaf *registry.Leaf, cache map[string]*roles.Document) *roles.Document {
	if leaf == nil {
		return nil
	}
	session, err := leaf.ReadySession()
	if err != nil || session == nil || session.Storage == nil {
		return nil
	}
	runDir := session.Storage.RunDir
	if runDir == "" {
		runDir = session.Storage.LogDir
	}
	if runDir == "" {
		return nil
	}
	var candidates []string
	var receipt struct {
		ConfigPath string `json:"configPath"`
	}
	if raw, readErr := os.ReadFile(filepath.Join(runDir, "planning.json")); readErr == nil &&
		json.Unmarshal(raw, &receipt) == nil && strings.TrimSpace(receipt.ConfigPath) != "" {
		candidates = append(candidates, receipt.ConfigPath)
	}
	candidates = append(candidates, filepath.Join(runDir, "inputs", "agents.projection.json"))
	for _, path := range candidates {
		if cached, ok := cache[path]; ok {
			return cached
		}
		doc, readErr := roles.ReadDocument(path)
		if readErr != nil {
			continue
		}
		copy := doc
		cache[path] = &copy
		return &copy
	}
	return nil
}

func sortedModelIssues(issues map[string]render.ModelIssue) []render.ModelIssue {
	if len(issues) == 0 {
		return nil
	}
	out := make([]render.ModelIssue, 0, len(issues))
	for _, issue := range issues {
		out = append(out, issue)
	}
	sort.Slice(out, func(left, right int) bool {
		leftIssue, rightIssue := strings.ToLower(out[left].Issue), strings.ToLower(out[right].Issue)
		if leftIssue != rightIssue {
			return leftIssue < rightIssue
		}
		return out[left].Issue < out[right].Issue
	})
	return out
}

// modelAlternatives reads the configured choices for the roles using this model
// and resolves each provider/profile choice to its model id, effort, catalog
// metadata and per-token prices. The selected model identity is marked, and
// the agent selection mode is described as cost, random or preferred.
func modelAlternatives(acc *modelAccumulator) (string, []render.ModelAlternative) {
	if reason, alternatives, ok := alternativesFromSelection(acc); ok {
		return reason, alternatives
	}
	selected := map[string]*render.ModelAlternative{}
	modes := map[string]bool{}
	matched := false
	for _, ref := range acc.roleConfigs {
		agent, ok := ref.doc.Agents[ref.role]
		if !ok {
			continue
		}
		roleMatched := false
		for _, choice := range agent.Choices {
			provider, ok := ref.doc.Providers[choice.Provider]
			if !ok {
				continue
			}
			profile, ok := provider.Models[choice.Model]
			if !ok || strings.TrimSpace(profile.ID) == "" {
				continue
			}
			modelID := strings.TrimSpace(profile.ID)
			effort := strings.TrimSpace(profile.Parameters.Reasoning.Effort)
			isSelected := choice.Provider == acc.provider && modelID == acc.modelID &&
				strings.EqualFold(effort, acc.effort)
			if isSelected {
				roleMatched = true
			}
			key := choice.Provider + "\x00" + modelID + "\x00" + effort
			if existing, seen := selected[key]; seen {
				if isSelected {
					existing.Selected = true
				}
				continue
			}
			selected[key] = modelAlternativeFor(choice.Provider, modelID, effort, isSelected)
		}
		if roleMatched {
			matched = true
			if mode := strings.ToLower(strings.TrimSpace(agent.Selection)); mode != "" {
				modes[mode] = true
			}
		}
	}
	if !matched {
		return "", nil
	}
	reason := selectionReasonText(modes)
	out := make([]render.ModelAlternative, 0, len(selected))
	for _, alternative := range selected {
		if alternative.ReasoningCostPerToken == nil && alternative.OutputCostPerToken != nil {
			reasoning := *alternative.OutputCostPerToken
			alternative.ReasoningCostPerToken = &reasoning
		}
		if alternative.Selected {
			alternative.Reason = reason
		} else {
			alternative.Reason = "not selected"
		}
		out = append(out, *alternative)
	}
	sort.SliceStable(out, func(left, right int) bool {
		if out[left].Selected != out[right].Selected {
			return out[left].Selected
		}
		if out[left].Provider != out[right].Provider {
			return out[left].Provider < out[right].Provider
		}
		return out[left].ModelID < out[right].ModelID
	})
	return reason, out
}

// alternativesFromSelection builds the alternatives from the gateway's
// persisted selection audit when one was recorded. It returns ok=false when no
// audit for this model identity exists, letting the config fallback run.
func alternativesFromSelection(acc *modelAccumulator) (string, []render.ModelAlternative, bool) {
	if len(acc.selections) == 0 {
		return "", nil, false
	}
	selected := map[string]*render.ModelAlternative{}
	modes := map[string]bool{}
	matched := false
	for _, audit := range acc.selections {
		auditMatched := false
		for _, choice := range audit.Choices {
			if strings.TrimSpace(choice.Provider) == "" || strings.TrimSpace(choice.Model) == "" {
				continue
			}
			isSelected := choice.Provider == acc.provider && choice.Model == acc.modelID &&
				strings.EqualFold(strings.TrimSpace(choice.Effort), acc.effort)
			if isSelected {
				auditMatched = true
			}
			key := choice.Provider + "\x00" + choice.Model + "\x00" + choice.Effort
			if existing, seen := selected[key]; seen {
				if isSelected {
					existing.Selected = true
				}
				continue
			}
			selected[key] = modelAlternativeFromSelection(choice, isSelected)
		}
		if auditMatched {
			matched = true
			if mode := strings.ToLower(strings.TrimSpace(audit.Selection)); mode != "" {
				modes[mode] = true
			}
		}
	}
	if !matched {
		return "", nil, false
	}
	reason := selectionReasonText(modes)
	if reason == "" {
		reason = "selected"
	}
	out := make([]render.ModelAlternative, 0, len(selected))
	for _, alternative := range selected {
		if alternative.Selected {
			alternative.Reason = reason
		} else if strings.TrimSpace(alternative.Reason) == "" {
			alternative.Reason = "not selected"
		}
		out = append(out, *alternative)
	}
	sort.SliceStable(out, func(left, right int) bool {
		if out[left].Selected != out[right].Selected {
			return out[left].Selected
		}
		if out[left].Provider != out[right].Provider {
			return out[left].Provider < out[right].Provider
		}
		return out[left].ModelID < out[right].ModelID
	})
	return reason, out, true
}

func modelAlternativeFromSelection(choice registry.SelectionChoice, selected bool) *render.ModelAlternative {
	alternative := modelAlternativeFor(choice.Provider, choice.Model, choice.Effort, selected)
	if choice.Price != nil {
		input := choice.Price.InputPerMillion / 1_000_000
		output := choice.Price.OutputPerMillion / 1_000_000
		alternative.InputCostPerToken = &input
		alternative.OutputCostPerToken = &output
	}
	if alternative.ReasoningCostPerToken == nil && alternative.OutputCostPerToken != nil {
		reasoning := *alternative.OutputCostPerToken
		alternative.ReasoningCostPerToken = &reasoning
	}
	if !selected && strings.TrimSpace(choice.SkipReason) != "" {
		alternative.Reason = strings.TrimSpace(choice.SkipReason)
	}
	return alternative
}

func modelAlternativeFor(provider, modelID, effort string, selected bool) *render.ModelAlternative {
	info, priced := catalogModelFor(provider, modelID)
	alternative := &render.ModelAlternative{
		Provider: displayProvider(provider),
		Creator:  displayCreator(info.Creator),
		ModelID:  modelID,
		Effort:   displayEffort(effort),
		Selected: selected,
	}
	if alternative.Creator == "" {
		alternative.Creator = displayCreator(creatorFromModelID(modelID))
	}
	alternative.Model = strings.TrimSpace(info.Name)
	if !priced || alternative.Model == "" {
		alternative.Model = fallbackModelName(modelID)
	}
	if priced {
		input := info.InputCost
		cached := info.CachedCost
		output := info.OutputCost
		alternative.InputCostPerToken = &input
		alternative.CachedCostPerToken = &cached
		alternative.OutputCostPerToken = &output
		if info.ReasoningCost > 0 {
			reasoning := info.ReasoningCost
			alternative.ReasoningCostPerToken = &reasoning
		}
	}
	return alternative
}

func selectionReasonText(modes map[string]bool) string {
	if len(modes) == 0 {
		return ""
	}
	keys := make([]string, 0, len(modes))
	for mode := range modes {
		keys = append(keys, mode)
	}
	sort.Strings(keys)
	reasons := make([]string, 0, len(keys))
	seen := map[string]bool{}
	for _, mode := range keys {
		reason := mode
		switch mode {
		case "price":
			reason = "cost"
		}
		if reason == "" || seen[reason] {
			continue
		}
		seen[reason] = true
		reasons = append(reasons, reason)
	}
	return strings.Join(reasons, "/")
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
