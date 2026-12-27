// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package tui

import (
	"fmt"
	"strings"
)

type decisionItem struct {
	ID          string
	Label       string
	Description string
}

func decisionActionItems() []decisionItem {
	return []decisionItem{
		{ID: "accept", Label: "Accept the work", Description: "Authorise the route to proceed past route-cycle-budget with its approved plan and current head."},
		{ID: "cut", Label: "Cut a new route", Description: "Supersede this ticket and enqueue route authoring with new instructions."},
		{ID: "abandon", Label: "Abandon", Description: "Close the route as an authorised non-delivery outcome."},
	}
}

func decisionOutcomeItems() []decisionItem {
	return []decisionItem{
		{ID: "withdrawn", Label: "withdrawn", Description: "The work is no longer wanted."},
		{ID: "rejected", Label: "rejected", Description: "The work was rejected."},
		{ID: "superseded", Label: "superseded", Description: "Another route or change superseded it."},
		{ID: "cancelled", Label: "cancelled", Description: "The work was cancelled."},
		{ID: "duplicate", Label: "duplicate", Description: "A duplicate of another issue."},
		{ID: "not-reproducible", Label: "not-reproducible", Description: "The issue was not reproducible."},
	}
}

func decisionItems(mode string) []decisionItem {
	if mode == "outcomes" {
		return decisionOutcomeItems()
	}
	return decisionActionItems()
}

func (m *Model) openDecisionActions(question Question) {
	m.DecisionActions = &DecisionActions{Question: question, Mode: "actions"}
	m.DecisionNotice = ""
}

func (m *Model) selectedDecisionItem() (decisionItem, bool) {
	if m.DecisionActions == nil {
		return decisionItem{}, false
	}
	items := decisionItems(m.DecisionActions.Mode)
	if m.DecisionActions.Selected < 0 || m.DecisionActions.Selected >= len(items) {
		return decisionItem{}, false
	}
	return items[m.DecisionActions.Selected], true
}

func (m *Model) decisionActor() string {
	if strings.TrimSpace(m.Actor) != "" {
		return strings.TrimSpace(m.Actor)
	}
	return "human:operator"
}

func (m *Model) decisionActionsKey(pressed string) bool {
	actions := m.DecisionActions
	if actions == nil {
		return true
	}
	items := decisionItems(actions.Mode)
	switch pressed {
	case "quit":
		return false
	case "escape":
		if actions.Mode == "outcomes" {
			actions.Mode = "actions"
			actions.Selected = 0
			return true
		}
		m.DecisionActions = nil
	case "up":
		if actions.Selected > 0 {
			actions.Selected--
		}
	case "down":
		if actions.Selected < len(items)-1 {
			actions.Selected++
		}
	case "home":
		actions.Selected = 0
	case "end":
		actions.Selected = len(items) - 1
	case "enter":
		item, ok := m.selectedDecisionItem()
		if !ok {
			return true
		}
		if actions.Mode == "outcomes" {
			m.DecisionPrompt = &DecisionPrompt{
				Question: actions.Question, Action: "abandon", Outcome: item.ID,
				Stage: "reason", AuthorizedBy: m.decisionActor(),
			}
			m.DecisionActions = nil
			return true
		}
		switch item.ID {
		case "accept":
			m.DecisionPrompt = &DecisionPrompt{
				Question: actions.Question, Action: "accept",
				Stage: "reason", AuthorizedBy: m.decisionActor(),
			}
			m.DecisionActions = nil
		case "cut":
			m.DecisionPrompt = &DecisionPrompt{
				Question: actions.Question, Action: "cut",
				Stage: "reason", AuthorizedBy: m.decisionActor(),
			}
			m.DecisionActions = nil
		case "abandon":
			actions.Mode = "outcomes"
			actions.Selected = 0
		}
	}
	return true
}

// decisionWantsText reports whether printable keys belong to the decision prompt.
func (m *Model) decisionWantsText() bool { return m.DecisionPrompt != nil }

func (m *Model) decisionPromptKey(pressed string) bool {
	prompt := m.DecisionPrompt
	if prompt == nil {
		return true
	}
	switch {
	case pressed == "quit":
		return false
	case pressed == "escape":
		m.DecisionPrompt = nil
		m.DecisionNotice = "decision cancelled"
	case pressed == "enter":
		text := strings.TrimSpace(prompt.Text)
		if text == "" {
			m.DecisionNotice = "text is empty"
			return true
		}
		if prompt.Action == "cut" && prompt.Stage == "reason" {
			prompt.Reason = text
			prompt.Stage = "instructions"
			prompt.Text = ""
			return true
		}
		if m.Decide == nil {
			m.DecisionNotice = "decision unavailable"
			return true
		}
		request := DecisionRequest{
			Question: prompt.Question, Ticket: prompt.Question.Ticket, Issue: prompt.Question.Issue,
			Action: prompt.Action, AuthorizedBy: prompt.AuthorizedBy, Outcome: prompt.Outcome,
		}
		if prompt.Action == "cut" {
			request.Reason = prompt.Reason
			request.Instructions = text
		} else {
			request.Reason = text
		}
		m.DecisionPrompt = nil
		m.pendingDecision = &request
		m.DecisionNotice = "submitting…"
	case pressed == "backspace":
		runes := []rune(prompt.Text)
		if len(runes) > 0 {
			prompt.Text = string(runes[:len(runes)-1])
		}
	case strings.HasPrefix(pressed, "text:"):
		prompt.Text += strings.TrimPrefix(pressed, "text:")
	}
	return true
}

func (m *Model) takePendingDecision() *DecisionRequest {
	request := m.pendingDecision
	m.pendingDecision = nil
	return request
}

// decisionMsg is one completed decision call.
type decisionMsg struct {
	request DecisionRequest
	summary string
	err     error
}

func (m *Model) applyDecision(result decisionMsg) {
	if result.err != nil {
		m.DecisionNotice = "decision failed: " + result.err.Error()
		prompt := &DecisionPrompt{
			Question: result.request.Question, Action: result.request.Action,
			Outcome: result.request.Outcome, AuthorizedBy: result.request.AuthorizedBy,
		}
		if result.request.Action == "cut" && result.request.Instructions != "" {
			prompt.Stage = "instructions"
			prompt.Reason = result.request.Reason
			prompt.Text = result.request.Instructions
		} else {
			prompt.Stage = "reason"
			prompt.Text = result.request.Reason
		}
		m.DecisionPrompt = prompt
		return
	}
	m.DecisionNotice = result.summary
	if m.DecisionNotice == "" {
		m.DecisionNotice = fmt.Sprintf("decision submitted for ticket %d", result.request.Ticket)
	}
	m.DecisionRequested = true
}

func (m *Model) decisionActionsHintBar() string {
	if m.DecisionActions != nil && m.DecisionActions.Mode == "outcomes" {
		return "decision outcomes | ↑/↓ · Enter select · Esc back · q quit"
	}
	return "decision actions | ↑/↓ · Enter select · Esc back · q quit"
}

func (m *Model) decisionPromptHintBar() string {
	if m.DecisionPrompt == nil {
		return ""
	}
	prompt := m.DecisionPrompt
	label := "reason"
	if prompt.Action == "cut" && prompt.Stage == "instructions" {
		label = "new route instructions"
	}
	return fmt.Sprintf("decision ticket %d · %s: %s▌ · Enter submit · Esc cancel", prompt.Question.Ticket, label, prompt.Text)
}

func (m *Model) decisionActionsBody(width, rows int, colour bool) []string {
	if rows < 1 || m.DecisionActions == nil {
		return nil
	}
	actions := m.DecisionActions
	question := actions.Question
	title := fmt.Sprintf("ACTIONS · %s · ticket %d · decision", question.Issue, question.Ticket)
	lines := []string{bar(title, width, colour)}
	if rows == 1 {
		return lines
	}
	subtitle := fmt.Sprintf("ticket %d · %s · decision", question.Ticket, valueOrText(question.State, "decision"))
	lines = append(lines, line(subtitle, width))
	if strings.TrimSpace(question.Finding) != "" {
		for _, wrapped := range wrapWords(question.Finding, width-2) {
			lines = append(lines, line("  "+wrapped, width))
		}
	}
	if len(lines) > rows-2 {
		lines = lines[:rows-2]
	}
	lines = append(lines, line("", width))
	items := decisionItems(actions.Mode)
	for index, item := range items {
		if len(lines) >= rows-1 {
			break
		}
		marker := "  "
		if index == actions.Selected {
			marker = "> "
		}
		row := fmt.Sprintf("%s%s", marker, item.Label)
		if index == actions.Selected {
			row = style(line(row, width), selectStyle, colour)
		} else {
			row = line(row, width)
		}
		lines = append(lines, row)
	}
	if selected, ok := m.selectedDecisionItem(); ok && len(lines) < rows {
		lines = append(lines, line("  "+selected.Description, width))
	}
	for len(lines) < rows {
		lines = append(lines, line("", width))
	}
	if len(lines) > rows {
		lines = lines[:rows]
	}
	return lines
}

func (m *Model) decisionPromptBody(width, rows int, colour bool) []string {
	if rows < 1 || m.DecisionPrompt == nil {
		return nil
	}
	prompt := m.DecisionPrompt
	question := prompt.Question
	title := fmt.Sprintf("DECISION · %s · ticket %d · %s", question.Issue, question.Ticket, prompt.Action)
	lines := []string{bar(title, width, colour)}
	if rows == 1 {
		return lines
	}
	if strings.TrimSpace(question.Finding) != "" {
		for _, wrapped := range wrapWords(question.Finding, width-2) {
			lines = append(lines, line("  "+wrapped, width))
		}
	}
	label := "reason"
	if prompt.Action == "cut" && prompt.Stage == "instructions" {
		label = "new route instructions"
	}
	if len(lines) < rows-3 {
		lines = append(lines, line("", width))
		lines = append(lines, line(label+":", width))
		lines = append(lines, line("> "+prompt.Text+"▌", width))
	}
	status := fmt.Sprintf("actor %s", prompt.AuthorizedBy)
	if m.DecisionNotice != "" {
		status += " · " + m.DecisionNotice
	}
	if len(lines) < rows {
		lines = append(lines, line(status, width))
	}
	for len(lines) < rows {
		lines = append(lines, line("", width))
	}
	if len(lines) > rows {
		lines = lines[:rows]
	}
	return lines
}

func valueOrText(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return value
}
