// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package tui

import (
	"fmt"
	"strings"

	"github.com/ayode-institute/eland/internal/view/assistant"
)

// AssistantPort is the running assistant for the view. The caller owns the
// process; the view only asks it to start, send, stop and report events.
type AssistantPort interface {
	Start(Question) error
	Send(Question, string) error
	Stop(Question)
	RecordSelection(Question, assistant.Option)
	Events() <-chan assistant.Event
}

// AssistantView is one open assistant conversation.
type AssistantView struct {
	Question Question
	Messages []assistant.Message
	Options  []assistant.Option
	Selected int
	Input    string
	// Focus is 0 for the message input and 1 for the options list.
	Focus   int
	Pending string
	Error   string
	Confirm bool
	Scroll  int
	// OptionOffset is the first visible option when there are more than the
	// current window. optionRows is that window's size.
	OptionOffset int
	optionRows   int
	// ShowAnswer replaces the conversation with the selected option's exact
	// answer text, which is what Enter submits.
	ShowAnswer bool
}

// startAssistant opens the assistant for the selected question.
func (m *Model) startAssistant() bool {
	question, ok := m.detailQuestion()
	if !ok || !question.Answerable || m.AssistantPort == nil || m.Answer == nil {
		return false
	}
	m.QuestionNotice = ""
	m.Assistant = &AssistantView{Question: question, Pending: "starting"}
	if err := m.AssistantPort.Start(question); err != nil {
		m.Assistant.Error = err.Error()
	}
	return true
}

// applyAssistant folds one manager event into the open view.
func (m *Model) applyAssistant(event assistant.Event) {
	view := m.Assistant
	if view == nil || event.Key != assistantKey(view.Question) {
		return
	}
	if event.Pending != "" {
		view.Pending = event.Pending
		return
	}
	if event.Err != "" {
		view.Error = event.Err
		view.Pending = ""
		return
	}
	if event.Message.Role == "" {
		return
	}
	duplicate := false
	if event.Message.ID != "" && len(view.Messages) > 0 && view.Messages[len(view.Messages)-1].ID == event.Message.ID {
		duplicate = true
	}
	if !duplicate {
		view.Messages = append(view.Messages, event.Message)
	}
	view.Options = event.Message.Options
	view.Selected, view.Scroll, view.OptionOffset = 0, 0, 0
	view.ShowAnswer = false
	view.Pending = ""
	view.Error = ""
	if len(view.Options) > 0 {
		view.Focus = 1
	} else {
		view.Focus = 0
	}
}

// AssistantWantsText reports whether printable keys belong to the assistant's
// message input rather than the view's bindings.
func (m *Model) AssistantWantsText() bool {
	return m.Assistant != nil && !m.Assistant.Confirm && m.Assistant.Focus == 0 && m.Assistant.Pending == "" && m.Assistant.Error == ""
}

// assistantKey applies one keystroke while the assistant view is open.
func (m *Model) assistantKey(pressed string) bool {
	view := m.Assistant
	if view == nil {
		return true
	}
	if view.Confirm {
		switch pressed {
		case "quit":
			return false
		case "y", "yes":
			if view.Selected >= 0 && view.Selected < len(view.Options) {
				option := view.Options[view.Selected]
				m.AssistantPort.RecordSelection(view.Question, option)
				m.pendingAnswer = &AnswerRequest{
					Ticket: view.Question.Ticket, CorrelationID: view.Question.CorrelationID,
					Question: view.Question.Question, Answer: option.Answer,
				}
				m.AnswerNotice = "answering…"
				m.Assistant = nil
				m.QuestionsOpen = true
			}
		case "n", "no", "escape":
			view.Confirm = false
		}
		return true
	}
	switch pressed {
	case "quit":
		return false
	case "escape":
		m.Assistant = nil
	case "x", "X":
		m.AssistantPort.Stop(view.Question)
		m.Assistant = nil
	case "tab":
		if len(view.Options) > 0 {
			if view.Focus == 0 {
				view.Focus = 1
			} else {
				view.Focus = 0
				view.ShowAnswer = false
			}
		}
	case "up":
		if view.Focus == 1 {
			if view.Selected > 0 {
				view.Selected--
				view.ShowAnswer = false
				ensureAssistantOption(view)
			}
		} else {
			view.Scroll++
		}
	case "down":
		if view.Focus == 1 {
			if view.Selected < len(view.Options)-1 {
				view.Selected++
				view.ShowAnswer = false
				ensureAssistantOption(view)
			}
		} else if view.Scroll > 0 {
			view.Scroll--
		}
	case "page-up":
		view.Scroll += 5
	case "page-down":
		if view.Scroll > 5 {
			view.Scroll -= 5
		} else {
			view.Scroll = 0
		}
	case "home":
		view.Scroll = 1 << 20
		if view.Focus == 1 {
			view.Selected = 0
		}
	case "end":
		view.Scroll = 0
		if view.Focus == 1 {
			view.Selected = len(view.Options) - 1
		}
	case "v", "V":
		if view.Focus == 1 && view.Selected >= 0 && view.Selected < len(view.Options) {
			view.ShowAnswer = !view.ShowAnswer
			view.Scroll = 0
		}
	case "enter":
		switch view.Focus {
		case 1:
			if view.Selected >= 0 && view.Selected < len(view.Options) {
				view.Confirm = true
			}
		default:
			text := strings.TrimSpace(view.Input)
			if text == "" || view.Pending != "" || view.Error != "" {
				return true
			}
			view.Messages = append(view.Messages, assistant.Message{Role: "user", Text: text})
			view.Input = ""
			view.Pending = "assistant is thinking…"
			view.Error = ""
			if err := m.AssistantPort.Send(view.Question, text); err != nil {
				view.Pending = ""
				view.Error = err.Error()
			}
		}
	case "backspace":
		if view.Focus == 0 {
			runes := []rune(view.Input)
			if len(runes) > 0 {
				view.Input = string(runes[:len(runes)-1])
			}
		}
	default:
		if view.Focus == 0 && strings.HasPrefix(pressed, "text:") {
			view.Input += strings.TrimPrefix(pressed, "text:")
		}
	}
	return true
}

// ensureAssistantOption keeps the selected option inside the five-row window.
func ensureAssistantOption(view *AssistantView) {
	limit := view.optionRows
	if limit < 1 {
		limit = 5
	}
	if view.Selected < view.OptionOffset {
		view.OptionOffset = view.Selected
	}
	if view.Selected >= view.OptionOffset+limit {
		view.OptionOffset = view.Selected - limit + 1
	}
}

// assistantHintBar says what the assistant view accepts.
func (m *Model) assistantHintBar() string {
	if m.Assistant != nil && m.Assistant.Confirm {
		return "answer ticket with the selected option? · y confirm · n cancel · Esc cancel · q quit"
	}
	hint := "assistant | ↑/↓ · PgUp/Dn conversation · Tab input/options · Enter send/select · Esc back · x stop · q quit"
	if m.Assistant != nil && m.Assistant.Focus == 1 {
		hint = "assistant | ↑/↓ options · v view answer · PgUp/Dn answer/conversation · Tab input · Enter select · Esc back · x stop · q quit"
	}
	return hint
}

// assistantKeyForView is the manager's session key.
func assistantKey(question Question) string {
	if question.CorrelationID != "" {
		return question.Issue + "\x00" + question.CorrelationID
	}
	if question.QuestionRecord != "" {
		return question.Issue + "\x00" + question.QuestionRecord
	}
	return question.Issue + "\x00" + question.Step + "\x00" + question.At
}

// assistantBody renders the full conversation, options and input line.
func (m *Model) assistantBody(width, rows int, colour bool) []string {
	if rows < 1 || m.Assistant == nil {
		return nil
	}
	view := m.Assistant
	lines := []string{bar(fmt.Sprintf("AI ASSISTANT · %s · ticket %d · %s", view.Question.Issue, view.Question.Ticket, questionStep(view.Question)), width, colour)}
	if rows == 1 {
		return lines
	}

	optionLimit := 5
	if rows < 14 {
		optionLimit = 1
	}
	optionRows := 0
	if len(view.Options) > 0 {
		optionRows = len(view.Options)
		if optionRows > optionLimit {
			optionRows = optionLimit
		}
		optionRows++ // heading
		if rows >= 10 {
			optionRows++ // rationale line
		}
	}
	if rows < 10 {
		optionRows = 0
	}
	view.optionRows = optionLimit
	statusRows := 1
	inputRows := 1
	conversationRows := rows - 1 - optionRows - statusRows - inputRows
	if conversationRows < 3 {
		conversationRows = 3
	}
	conversation := assistantConversationLines(view.Messages, width-1)
	if view.ShowAnswer && view.Selected >= 0 && view.Selected < len(view.Options) {
		conversation = append([]string{fmt.Sprintf("OPTION %d · exact answer", view.Selected+1)}, assistantAnswerLines(view.Options[view.Selected].Answer, width-1)...)
	}
	if view.Scroll > len(conversation)-conversationRows {
		view.Scroll = len(conversation) - conversationRows
	}
	if view.Scroll < 0 {
		view.Scroll = 0
	}
	end := len(conversation) - view.Scroll
	start := end - conversationRows
	if start < 0 {
		start = 0
	}
	if end > len(conversation) {
		end = len(conversation)
	}
	for index := 0; index < conversationRows; index++ {
		if start+index < end {
			lines = append(lines, line(conversation[start+index], width))
		} else {
			lines = append(lines, line("", width))
		}
	}

	if len(view.Options) > 0 && optionRows > 0 {
		lines = append(lines, style(line("OPTIONS", width), boldStyle, colour))
		visible := len(view.Options)
		if visible > optionLimit {
			visible = optionLimit
		}
		for slot := 0; slot < visible; slot++ {
			index := view.OptionOffset + slot
			if index >= len(view.Options) {
				lines = append(lines, line("", width))
				continue
			}
			option := view.Options[index]
			marker := "  "
			if index == view.Selected && view.Focus == 1 {
				marker = "> "
			}
			row := fmt.Sprintf("%s%d. %s", marker, index+1, option.Label)
			if index == view.Selected {
				row = style(line(row, width), selectStyle, colour)
			} else {
				row = line(row, width)
			}
			lines = append(lines, row)
		}
		if rows >= 10 {
			if view.Selected >= 0 && view.Selected < len(view.Options) && view.Options[view.Selected].Rationale != "" {
				lines = append(lines, line("   "+wrapWords(view.Options[view.Selected].Rationale, width-4)[0], width))
			} else {
				lines = append(lines, line("", width))
			}
		}
	}

	if view.Confirm && view.Selected >= 0 && view.Selected < len(view.Options) {
		lines = append(lines, style(line(fmt.Sprintf("Answer ticket %d with option %d? y/n", view.Question.Ticket, view.Selected+1), width), selectStyle, colour))
	} else {
		cursor := ""
		if view.Focus == 0 {
			cursor = "▌"
		}
		lines = append(lines, line("> "+view.Input+cursor, width))
	}
	status := view.Pending
	if view.Error != "" {
		status = "error: " + view.Error
	}
	lines = append(lines, line(status, width))

	for len(lines) < rows {
		lines = append(lines, line("", width))
	}
	if len(lines) > rows {
		lines = lines[:rows]
	}
	return lines
}

func assistantAnswerLines(answer string, width int) []string {
	wrapped := wrapWords(answer, width)
	if len(wrapped) == 0 {
		return []string{"no answer text recorded"}
	}
	return wrapped
}

func assistantConversationLines(messages []assistant.Message, width int) []string {
	lines := []string{}
	for _, message := range messages {
		label := "you       "
		if message.Role == "assistant" {
			label = "assistant "
		}
		wrapped := wrapWords(message.Text, width-10)
		if len(wrapped) == 0 {
			wrapped = []string{""}
		}
		lines = append(lines, label+wrapped[0])
		for _, row := range wrapped[1:] {
			lines = append(lines, "          "+row)
		}
	}
	return lines
}
