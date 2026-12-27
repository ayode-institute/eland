// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package tui

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/ayode-institute/eland/internal/view/textwidth"
)

// openQuestions switches the body to the question list. It is a view, not a
// pane: the board's rows and records are left untouched and return on Escape.
// Opening from the board puts the cursor on the current list; opening from the
// tab layer leaves the cursor on the tab.
func (m *Model) openQuestions() {
	m.orderQuestionsLikeWorkflows()
	m.QuestionsOpen = true
	m.QuestionNotice = ""
	if len(m.QuestionHistory) == 0 && len(m.Questions) > 0 {
		// A caller that supplied no history callback still gets the current
		// records in the pane: they are the newest entries in that history.
		m.QuestionHistory = append([]Question(nil), m.Questions...)
	}
	m.sortQuestionHistory()
	m.clampQuestionCursor()
	m.ensureQuestionVisible()
	m.syncHistorySelectionToCurrent()
	m.clampQuestionHistoryCursor()
	m.ensureQuestionHistoryVisible()
	if m.Focus != FocusTabs {
		m.setQuestionFocus(FocusQuestionList)
	}
}

// closeQuestions leaves the Escalations view and returns the cursor to the
// board when it was inside one of the Escalations panes.
func (m *Model) closeQuestions() {
	m.QuestionsOpen = false
	if m.isQuestionPaneFocus() {
		m.Focus = FocusJobs
	}
}

func (m *Model) isQuestionPaneFocus() bool {
	switch m.Focus {
	case FocusQuestionList, FocusQuestionHistory, FocusQuestionDetail:
		return true
	}
	return false
}

// questionFocusOrder is the Tab cycle in the Escalations view: tab layer, then
// the current list, the history list and the detail pane.
func (m *Model) questionFocusOrder() []int {
	return []int{FocusTabs, FocusQuestionList, FocusQuestionHistory, FocusQuestionDetail}
}

// cycleQuestionFocus moves the cursor to the next or previous pane in the
// Escalations view.
func (m *Model) cycleQuestionFocus(delta int) {
	order := m.questionFocusOrder()
	at := -1
	for index, focus := range order {
		if focus == m.Focus {
			at = index
			break
		}
	}
	if at < 0 {
		at = 1
		if delta < 0 {
			at = 0
		}
	}
	next := (at + delta) % len(order)
	if next < 0 {
		next += len(order)
	}
	m.setQuestionFocus(order[next])
}

// setQuestionFocus puts the Escalations cursor on one pane. The detail source
// follows the list pane it last showed; moving to the detail pane keeps that
// source.
func (m *Model) setQuestionFocus(focus int) {
	m.Focus = focus
	switch focus {
	case FocusQuestionList:
		m.QuestionHistoryFocus = false
		m.clampQuestionCursor()
		m.ensureQuestionVisible()
	case FocusQuestionHistory:
		m.QuestionHistoryFocus = true
		m.clampQuestionHistoryCursor()
		m.ensureQuestionHistoryVisible()
	case FocusQuestionDetail:
		m.clampQuestionDetailCursor()
		m.ensureQuestionDetailVisible()
	}
}

// toggleQuestions opens or closes the question list.
func (m *Model) toggleQuestions() {
	if m.QuestionsOpen {
		m.closeQuestions()
		return
	}
	m.openQuestions()
}

// openQuestionsForSelectedJob jumps from the Workflows job list into the
// Escalations view for the selected issue: it selects that issue's line in the
// current list, selects the first open history row for it, and puts the cursor
// on the detail pane's options line.
func (m *Model) openQuestionsForSelectedJob() {
	row, rowOK := m.selectedRow()
	m.openQuestions()
	if rowOK {
		issue := strings.TrimSpace(row.Issue)
		selected := -1
		if issue != "" {
			for index, question := range m.Questions {
				if strings.TrimSpace(question.Issue) == issue {
					selected = index
					break
				}
			}
		}
		if selected < 0 && row.Key != "" {
			for index, question := range m.Questions {
				if question.Key == row.Key {
					selected = index
					break
				}
			}
		}
		if selected >= 0 {
			m.QuestionSelected = selected
			m.clampQuestionCursor()
			m.ensureQuestionVisible()
			m.syncHistorySelectionToCurrent()
			m.clampQuestionHistoryCursor()
			m.ensureQuestionHistoryVisible()
		}
	}
	history := m.questionHistoryView()
	chosen := -1
	for index, question := range history {
		if questionOpen(question) && len(m.questionOptions(question)) > 0 {
			chosen = index
			break
		}
	}
	if chosen < 0 {
		for index, question := range history {
			if questionOpen(question) {
				chosen = index
				break
			}
		}
	}
	if chosen >= 0 {
		m.QuestionHistorySelected = chosen
		m.QuestionHistoryFocus = true
		m.clampQuestionHistoryCursor()
		m.ensureQuestionHistoryVisible()
	} else {
		m.QuestionHistoryFocus = false
	}
	m.Focus = FocusQuestionDetail
	m.questionDetailOptions = true
}

// questionOptionsLine returns the first detail line carrying the options label.
func questionOptionsLine(lines []string) int {
	for index, line := range lines {
		if strings.HasPrefix(line, "options") {
			return index
		}
	}
	return -1
}

// questionsKey applies one keystroke while the question list is open. Each pane
// has its cursor; Enter returns to the issue or opens decision actions, and a
// opens the same answer prompt the board uses.
func (m *Model) questionsKey(pressed string) bool {
	switch pressed {
	case "quit":
		return false
	case "escape", "escalations":
		m.closeQuestions()
	case "tab":
		m.cycleQuestionFocus(1)
	case "back-tab":
		m.cycleQuestionFocus(-1)
	case "left":
		m.setQuestionHistoryFocus(false)
	case "right":
		m.setQuestionHistoryFocus(true)
	case "up":
		m.moveFocusedQuestion(-1)
	case "down":
		m.moveFocusedQuestion(1)
	case "page-up":
		m.moveFocusedQuestionPage(-1)
	case "page-down":
		m.moveFocusedQuestionPage(1)
	case "home":
		m.setFocusedQuestionEdge(false)
	case "end":
		m.setFocusedQuestionEdge(true)
	case "enter":
		question, ok := m.detailQuestion()
		if !ok {
			return true
		}
		if questionIsDecision(question) && questionDecisionOpen(question) && m.Decide != nil {
			m.openDecisionActions(question)
			return true
		}
		if index := m.rowIndexForQuestion(question); index >= 0 {
			m.Selected = index
			m.Focus = FocusJobs
			m.QuestionsOpen = false
			return true
		}
		// A history row can name an issue the live board has already finished.
		// Say so rather than closing on a selection that went nowhere.
		m.QuestionNotice = "no live issue is recorded for this question"
	case "answer":
		if question, ok := m.detailQuestion(); ok && m.questionCanAnswer(question) {
			m.AnswerPrompt = &AnswerPrompt{
				Ticket: question.Ticket, CorrelationID: question.CorrelationID,
				Question: question.Question,
			}
			m.QuestionsOpen = false
			m.Focus = FocusJobs
		}
	case "assistant":
		if !m.startAssistant() {
			m.QuestionNotice = "assistant is available only for an open escalation"
		}
	case "actions":
		if question, ok := m.detailQuestion(); ok && questionIsDecision(question) && questionDecisionOpen(question) {
			if m.Decide == nil {
				m.QuestionNotice = "decision actions are unavailable"
				return true
			}
			m.openDecisionActions(question)
		}
	}
	return true
}

// clampQuestionCursor keeps the question cursor inside the list.
func (m *Model) clampQuestionCursor() {
	if len(m.Questions) == 0 {
		m.QuestionSelected, m.QuestionOffset = 0, 0
		return
	}
	if m.QuestionSelected < 0 {
		m.QuestionSelected = 0
	}
	if m.QuestionSelected >= len(m.Questions) {
		m.QuestionSelected = len(m.Questions) - 1
	}
	if m.QuestionOffset < 0 {
		m.QuestionOffset = 0
	}
	if m.QuestionOffset >= len(m.Questions) {
		m.QuestionOffset = len(m.Questions) - 1
	}
}

// moveQuestion moves the question cursor and keeps it visible.
func (m *Model) moveQuestion(delta int) {
	if len(m.Questions) == 0 {
		return
	}
	m.QuestionSelected += delta
	m.clampQuestionCursor()
	m.ensureQuestionVisible()
	m.syncHistorySelectionToCurrent()
	m.ensureQuestionHistoryVisible()
}

// setQuestion puts the question cursor on one row.
func (m *Model) setQuestion(index int) {
	if len(m.Questions) == 0 {
		return
	}
	m.QuestionSelected = index
	m.clampQuestionCursor()
	m.ensureQuestionVisible()
	m.syncHistorySelectionToCurrent()
	m.ensureQuestionHistoryVisible()
}

// ensureQuestionVisible scrolls the list so the selected question is in its
// last frame's window.
func (m *Model) ensureQuestionVisible() {
	rows := m.questionListRows
	if rows < 1 {
		rows = 1
	}
	if m.QuestionSelected < m.QuestionOffset {
		m.QuestionOffset = m.QuestionSelected
	}
	if m.QuestionSelected >= m.QuestionOffset+rows {
		m.QuestionOffset = m.QuestionSelected - rows + 1
	}
	if maxOffset := len(m.Questions) - rows; m.QuestionOffset > maxOffset {
		if maxOffset < 0 {
			maxOffset = 0
		}
		m.QuestionOffset = maxOffset
	}
	m.clampQuestionCursor()
}

// detailListRows is the window of the list the detail block follows.
func (m *Model) detailListRows() int {
	rows := m.questionListRows
	if m.QuestionHistoryFocus {
		rows = m.questionHistoryRows
	}
	if rows < 1 {
		return 1
	}
	return rows
}

// detailQuestionCount is the number of rows in the list the detail block follows.
func (m *Model) detailQuestionCount() int {
	if m.QuestionHistoryFocus {
		return len(m.questionHistoryView())
	}
	return len(m.Questions)
}

// moveDetailQuestion moves the cursor of the list the detail block follows.
func (m *Model) moveDetailQuestion(delta int) {
	if m.QuestionHistoryFocus {
		m.moveQuestionHistory(delta)
		return
	}
	m.moveQuestion(delta)
}

// setDetailQuestion puts the cursor of the list the detail block follows on one
// row.
func (m *Model) setDetailQuestion(index int) {
	if m.QuestionHistoryFocus {
		m.setQuestionHistory(index)
		return
	}
	m.setQuestion(index)
}

// setQuestionHistoryFocus moves between the current list and the history list.
// Switching back to the current list keeps the cursor on the same record when
// the history row is still a live question.
func (m *Model) setQuestionHistoryFocus(history bool) {
	if history && len(m.questionHistoryView()) == 0 {
		return
	}
	if history {
		m.setQuestionFocus(FocusQuestionHistory)
		return
	}
	if m.Focus == FocusQuestionHistory {
		if selected, ok := m.selectedQuestionHistory(); ok {
			if index := m.currentIndexForQuestion(selected); index >= 0 {
				m.QuestionSelected = index
			}
		}
	}
	m.setQuestionFocus(FocusQuestionList)
}

// clampQuestionHistoryCursor keeps the history cursor inside the list.
func (m *Model) clampQuestionHistoryCursor() {
	rows := m.questionHistoryView()
	if len(rows) == 0 {
		m.QuestionHistorySelected, m.QuestionHistoryOffset = 0, 0
		return
	}
	if m.QuestionHistorySelected < 0 {
		m.QuestionHistorySelected = 0
	}
	if m.QuestionHistorySelected >= len(rows) {
		m.QuestionHistorySelected = len(rows) - 1
	}
	if m.QuestionHistoryOffset < 0 {
		m.QuestionHistoryOffset = 0
	}
	if m.QuestionHistoryOffset >= len(rows) {
		m.QuestionHistoryOffset = len(rows) - 1
	}
}

// moveQuestionHistory moves the history cursor and keeps it visible.
func (m *Model) moveQuestionHistory(delta int) {
	if len(m.questionHistoryView()) == 0 {
		return
	}
	m.QuestionHistorySelected += delta
	m.clampQuestionHistoryCursor()
	m.ensureQuestionHistoryVisible()
}

// setQuestionHistory puts the history cursor on one row.
func (m *Model) setQuestionHistory(index int) {
	if len(m.questionHistoryView()) == 0 {
		return
	}
	m.QuestionHistorySelected = index
	m.clampQuestionHistoryCursor()
	m.ensureQuestionHistoryVisible()
}

// ensureQuestionHistoryVisible scrolls the history list so the selected row is
// in the last frame's window.
func (m *Model) ensureQuestionHistoryVisible() {
	rows := m.questionHistoryRows
	if rows < 1 {
		rows = 1
	}
	if m.QuestionHistorySelected < m.QuestionHistoryOffset {
		m.QuestionHistoryOffset = m.QuestionHistorySelected
	}
	if m.QuestionHistorySelected >= m.QuestionHistoryOffset+rows {
		m.QuestionHistoryOffset = m.QuestionHistorySelected - rows + 1
	}
	if maxOffset := len(m.questionHistoryView()) - rows; m.QuestionHistoryOffset > maxOffset {
		if maxOffset < 0 {
			maxOffset = 0
		}
		m.QuestionHistoryOffset = maxOffset
	}
	m.clampQuestionHistoryCursor()
}

// selectedCurrentIssue is the issue the selected current-list row names; the
// history pane shows only that issue's records.
func (m *Model) selectedCurrentIssue() string {
	if question, ok := m.selectedQuestion(); ok {
		return strings.TrimSpace(question.Issue)
	}
	return ""
}

// questionHistoryView is the history pane's rows: the full storage history
// filtered to the issue selected in the top pane.
func (m *Model) questionHistoryView() []Question {
	issue := m.selectedCurrentIssue()
	if issue == "" {
		return nil
	}
	view := make([]Question, 0, len(m.QuestionHistory))
	for _, question := range m.QuestionHistory {
		if strings.TrimSpace(question.Issue) == issue {
			view = append(view, question)
		}
	}
	return view
}

// selectedQuestion is the question under the current list's cursor.
func (m *Model) selectedQuestion() (Question, bool) {
	if m.QuestionSelected < 0 || m.QuestionSelected >= len(m.Questions) {
		return Question{}, false
	}
	return m.Questions[m.QuestionSelected], true
}

// selectedQuestionHistory is the history row under the history cursor.
func (m *Model) selectedQuestionHistory() (Question, bool) {
	rows := m.questionHistoryView()
	if m.QuestionHistorySelected < 0 || m.QuestionHistorySelected >= len(rows) {
		return Question{}, false
	}
	return rows[m.QuestionHistorySelected], true
}

// detailQuestion is the row the detail block describes: the history row while
// the history pane is the detail source, the current row otherwise.
func (m *Model) detailQuestion() (Question, bool) {
	if m.QuestionHistoryFocus {
		return m.selectedQuestionHistory()
	}
	return m.selectedQuestion()
}

// moveFocusedQuestion moves the cursor of the pane holding focus.
func (m *Model) moveFocusedQuestion(delta int) {
	switch m.Focus {
	case FocusQuestionHistory:
		m.QuestionHistoryFocus = true
		m.moveQuestionHistory(delta)
	case FocusQuestionDetail:
		m.moveQuestionDetailCursor(delta)
	case FocusQuestionList:
		m.QuestionHistoryFocus = false
		m.moveQuestion(delta)
	default:
		m.moveDetailQuestion(delta)
	}
}

// moveFocusedQuestionPage pages the pane holding focus.
func (m *Model) moveFocusedQuestionPage(delta int) {
	if m.Focus == FocusQuestionDetail {
		m.moveQuestionDetailCursor(delta * m.detailBodyRows())
		return
	}
	if m.Focus == FocusQuestionHistory {
		m.QuestionHistoryFocus = true
		m.moveQuestionHistory(delta * m.detailListRows())
		return
	}
	if m.Focus == FocusQuestionList {
		m.QuestionHistoryFocus = false
		m.moveQuestion(delta * m.detailListRows())
		return
	}
	m.moveDetailQuestion(delta * m.detailListRows())
}

// setFocusedQuestionEdge moves the cursor of the focused pane to its first or
// last row.
func (m *Model) setFocusedQuestionEdge(end bool) {
	index := 0
	if end {
		index = -1
	}
	switch m.Focus {
	case FocusQuestionHistory:
		m.QuestionHistoryFocus = true
		if end {
			index = len(m.questionHistoryView()) - 1
		}
		m.setQuestionHistory(index)
	case FocusQuestionDetail:
		if end {
			index = m.questionDetailCount - 1
		}
		m.setQuestionDetailCursor(index)
	case FocusQuestionList:
		m.QuestionHistoryFocus = false
		if end {
			index = len(m.Questions) - 1
		}
		m.setQuestion(index)
	default:
		m.setDetailQuestion(index)
	}
}

// detailBodyRows is the visible height of the detail pane.
func (m *Model) detailBodyRows() int {
	if m.questionDetailRows < 1 {
		return 1
	}
	return m.questionDetailRows
}

// moveQuestionDetailCursor moves the detail pane's line cursor and scrolls.
func (m *Model) moveQuestionDetailCursor(delta int) {
	if m.questionDetailCount <= 0 {
		return
	}
	m.QuestionDetailCursor += delta
	m.clampQuestionDetailCursor()
	m.ensureQuestionDetailVisible()
}

// setQuestionDetailCursor puts the detail pane's cursor on a line.
func (m *Model) setQuestionDetailCursor(index int) {
	if m.questionDetailCount <= 0 {
		m.QuestionDetailCursor, m.QuestionDetailOffset = 0, 0
		return
	}
	m.QuestionDetailCursor = index
	m.clampQuestionDetailCursor()
	m.ensureQuestionDetailVisible()
}

func (m *Model) clampQuestionDetailCursor() {
	if m.questionDetailCount <= 0 {
		m.QuestionDetailCursor, m.QuestionDetailOffset = 0, 0
		return
	}
	if m.QuestionDetailCursor < 0 {
		m.QuestionDetailCursor = 0
	}
	if m.QuestionDetailCursor >= m.questionDetailCount {
		m.QuestionDetailCursor = m.questionDetailCount - 1
	}
	if m.QuestionDetailOffset < 0 {
		m.QuestionDetailOffset = 0
	}
	if m.QuestionDetailOffset >= m.questionDetailCount {
		m.QuestionDetailOffset = m.questionDetailCount - 1
	}
}

func (m *Model) ensureQuestionDetailVisible() {
	if m.questionDetailCount <= 0 {
		return
	}
	rows := m.detailBodyRows()
	if m.QuestionDetailCursor < m.QuestionDetailOffset {
		m.QuestionDetailOffset = m.QuestionDetailCursor
	}
	if m.QuestionDetailCursor >= m.QuestionDetailOffset+rows {
		m.QuestionDetailOffset = m.QuestionDetailCursor - rows + 1
	}
	if maxOffset := m.questionDetailCount - rows; m.QuestionDetailOffset > maxOffset {
		if maxOffset < 0 {
			maxOffset = 0
		}
		m.QuestionDetailOffset = maxOffset
	}
	m.clampQuestionDetailCursor()
}

// syncHistorySelectionToCurrent points the history cursor at the current row
// when that row is recorded in the filtered history too. Moving to another
// current issue resets the history window to the top of that issue's list.
func (m *Model) syncHistorySelectionToCurrent() {
	issue := m.selectedCurrentIssue()
	if issue != m.questionHistoryIssue {
		m.questionHistoryIssue = issue
		m.QuestionHistorySelected, m.QuestionHistoryOffset = 0, 0
	}
	selected, ok := m.selectedQuestion()
	if !ok {
		m.clampQuestionHistoryCursor()
		return
	}
	if index := m.historyIndexForQuestion(selected); index >= 0 {
		m.QuestionHistorySelected = index
	}
	m.clampQuestionHistoryCursor()
}

// historyIndexForQuestion finds the filtered history row that is the same
// record as a current row. The list order is newest first, so the first match
// is the one the current list would show.
func (m *Model) historyIndexForQuestion(question Question) int {
	key := questionIdentity(question)
	rows := m.questionHistoryView()
	for index := range rows {
		if questionIdentity(rows[index]) == key {
			return index
		}
	}
	return -1
}

// currentIndexForQuestion finds the current row that is the same record as a
// history row.
func (m *Model) currentIndexForQuestion(question Question) int {
	key := questionIdentity(question)
	for index := range m.Questions {
		if questionIdentity(m.Questions[index]) == key {
			return index
		}
	}
	return -1
}

// questionIdentity is the identity the queue, the run records and the history
// pane share: the issue and the correlation when one was recorded, and the
// issue and the record path otherwise.
func questionIdentity(question Question) string {
	if question.CorrelationID != "" {
		return question.Issue + "\x00" + question.CorrelationID
	}
	if question.Record != "" {
		return question.Issue + "\x00" + question.Record
	}
	return question.Issue + "\x00" + question.Step + "\x00" + question.At + "\x00" + question.Question
}

// adoptQuestionHistory replaces the history pane's data and keeps its cursor on
// the row it was on when that row survives the refresh. On the first read it
// follows the current selection, so the pane opens on the current question.
func (m *Model) adoptQuestionHistory(rows []Question) {
	previous := ""
	if selected, ok := m.selectedQuestionHistory(); ok {
		previous = questionIdentity(selected)
	}
	m.QuestionHistory = append([]Question(nil), rows...)
	m.sortQuestionHistory()
	view := m.questionHistoryView()
	if len(view) == 0 {
		m.QuestionHistoryFocus = false
		if m.Focus == FocusQuestionHistory {
			m.Focus = FocusQuestionList
		}
	}
	m.QuestionHistorySelected = 0
	foundPrevious := false
	if previous != "" {
		for index := range view {
			if questionIdentity(view[index]) == previous {
				m.QuestionHistorySelected = index
				foundPrevious = true
				break
			}
		}
	}
	if !foundPrevious {
		m.syncHistorySelectionToCurrent()
	}
	m.clampQuestionHistoryCursor()
	m.ensureQuestionHistoryVisible()
}

// sortQuestionHistory orders the history newest first. The current question is
// the newest record, so it is the top row. Records with no readable instant
// follow the timestamped ones, and an open record sorts before a closed record
// of the same instant.
func (m *Model) sortQuestionHistory() {
	sort.SliceStable(m.QuestionHistory, func(left, right int) bool {
		leftAt, leftOK := questionInstant(m.QuestionHistory[left].At)
		rightAt, rightOK := questionInstant(m.QuestionHistory[right].At)
		if leftOK && rightOK && !leftAt.Equal(rightAt) {
			return leftAt.After(rightAt)
		}
		if leftOK != rightOK {
			return leftOK
		}
		if m.QuestionHistory[left].Open != m.QuestionHistory[right].Open {
			return m.QuestionHistory[left].Open
		}
		if m.QuestionHistory[left].Issue != m.QuestionHistory[right].Issue {
			return m.QuestionHistory[left].Issue < m.QuestionHistory[right].Issue
		}
		return m.QuestionHistory[left].Record < m.QuestionHistory[right].Record
	})
}

// questionCanAnswer reports whether the selected question is an open human
// escalation the answer callback can resume.
func (m *Model) questionCanAnswer(question Question) bool {
	return m.Answer != nil && question.Answerable &&
		question.Ticket > 0 && question.CorrelationID != ""
}

// rowIndexForQuestion finds the board row a question belongs to. The run key is
// the first choice; the issue is the fallback for a synthetic queue row.
func (m *Model) rowIndexForQuestion(question Question) int {
	find := func(match func(Row) bool) int {
		for index := range m.Rows {
			if match(m.Rows[index]) {
				return index
			}
		}
		return -1
	}
	rowIndex := -1
	if question.Key != "" {
		rowIndex = find(func(row Row) bool { return row.Key == question.Key })
	}
	if rowIndex < 0 && question.Issue != "" {
		rowIndex = find(func(row Row) bool { return row.Issue == question.Issue })
	}
	if rowIndex < 0 {
		return -1
	}
	key := m.Rows[rowIndex].Key
	for index := range m.entries {
		if m.entries[index].selectable() && m.entries[index].key == key {
			return index
		}
	}
	return rowIndex
}

// questionHintBar says what the question view accepts.
func (m *Model) questionHintBar() string {
	answer := ""
	enter := "Enter open issue"
	if question, ok := m.detailQuestion(); ok {
		if questionIsDecision(question) && questionDecisionOpen(question) {
			enter = "Enter actions"
			if m.Decide != nil {
				answer = " · o)actions"
			}
		} else if m.questionCanAnswer(question) {
			answer = " · a)nswer"
			if m.AssistantPort != nil {
				answer += " · A)ssistant"
			}
		}
	}
	notice := ""
	if m.QuestionNotice != "" {
		notice = " · " + m.QuestionNotice
	}
	if m.AnswerNotice != "" {
		notice = " · " + m.AnswerNotice
	}
	if m.DecisionNotice != "" {
		notice += " · " + m.DecisionNotice
	}
	pane := "current"
	next := "history"
	switch m.Focus {
	case FocusQuestionHistory:
		pane = "history"
		next = "detail"
	case FocusQuestionDetail:
		pane = "detail"
		next = "tabs"
	}
	return "questions · " + pane + " | ↑/↓ · PgUp/Dn · Home/End · ←/→ pane · Tab→" + next + " · " + enter + answer + " · Esc close · R refresh · q quit" + notice
}

// orderQuestionsLikeWorkflows orders the current list the way the Workflows
// pane draws its rows: open rows in their displayed order, then completed rows.
// The selected row keeps its identity across the reorder. Rows with no
// Workflows line keep their relative order after the keyed rows.
func (m *Model) orderQuestionsLikeWorkflows() {
	if len(m.Questions) < 2 || len(m.Rows) == 0 {
		return
	}
	position := make(map[string]int, len(m.Rows))
	next := 0
	for _, row := range m.Rows {
		if row.Completed() {
			continue
		}
		if _, known := position[row.Key]; !known {
			position[row.Key] = next
			next++
		}
	}
	for _, row := range m.Rows {
		if !row.Completed() {
			continue
		}
		if _, known := position[row.Key]; !known {
			position[row.Key] = next
			next++
		}
	}
	selected, identity := -1, ""
	if m.QuestionSelected >= 0 && m.QuestionSelected < len(m.Questions) {
		selected = m.QuestionSelected
		identity = questionIdentity(m.Questions[selected])
	}
	sort.SliceStable(m.Questions, func(left, right int) bool {
		leftAt, leftOK := position[m.Questions[left].Key]
		rightAt, rightOK := position[m.Questions[right].Key]
		if leftOK != rightOK {
			return leftOK
		}
		if leftOK && leftAt != rightAt {
			return leftAt < rightAt
		}
		return false
	})
	if selected >= 0 {
		for index := range m.Questions {
			if questionIdentity(m.Questions[index]) == identity {
				m.QuestionSelected = index
				break
			}
		}
	}
}

// questionsBody renders the full-body question view. It returns exactly rows
// lines: the current list, the history pane below it (newest first), and the
// selected row's full text. The history pane is omitted when the screen is too
// short for a second list, because a pane squeezed to no rows is not a pane.
func (m *Model) questionsBody(width, rows int, now time.Time, colour bool) []string {
	if rows < 1 {
		return nil
	}
	m.orderQuestionsLikeWorkflows()
	// The history callback may hand the model a fresh order; sorting here keeps
	// the pane's promise even when a caller set the data directly.
	m.sortQuestionHistory()
	history := m.questionHistoryView()
	counts := questionCounts(m.Questions)
	title := fmt.Sprintf("QUESTIONS · %d %s pending · %d %s pending · %d %s pending · %d resolved · %d recorded",
		counts.PendingQuestions, plural(counts.PendingQuestions, "question"),
		counts.PendingEscalations, plural(counts.PendingEscalations, "escalation"),
		counts.PendingDecisions, plural(counts.PendingDecisions, "decision"),
		counts.Resolved, len(m.Questions))
	lines := []string{bar(title, width, colour)}
	if rows == 1 {
		return lines
	}

	// The history pane needs its own bar and column heading. Below ten body rows
	// those fixed lines would leave neither list a row, so the current list and
	// the detail block keep the screen.
	showHistory := rows >= 9
	currentRows, historyRows := 1, 0
	if showHistory {
		// Five fixed lines sit above the detail block (the title, the two
		// headings, the history bar and the detail bar). The rest is split
		// between the two lists and the detail text; the detail keeps at least
		// ten lines when the screen can spare them, because the detail and its
		// options are the reason the pane exists.
		listBudget := rows - 5
		detailBudget := listBudget / 2
		if detailBudget < 10 {
			detailBudget = 10
		}
		if detailBudget > 16 {
			detailBudget = 16
		}
		if detailBudget > listBudget-2 {
			detailBudget = listBudget - 2
		}
		if detailBudget < 1 {
			detailBudget = 1
		}
		listRows := listBudget - detailBudget
		if listRows < 2 {
			listRows = 2
		}
		currentRows = listRows / 2
		historyRows = listRows - currentRows
		if currentRows < 1 {
			currentRows = 1
		}
		if historyRows < 1 {
			historyRows = 1
		}
	} else {
		currentRows = rows - 4
		if currentRows < 1 {
			currentRows = 1
		}
	}
	m.questionListRows = currentRows
	if showHistory {
		m.questionHistoryRows = historyRows
	} else {
		m.questionHistoryRows = 1
		m.QuestionHistoryFocus = false
		// The pane is not on screen, so the cursor cannot be in it.
		if m.Focus == FocusQuestionHistory {
			m.Focus = FocusQuestionList
		}
	}
	m.ensureQuestionVisible()
	m.ensureQuestionHistoryVisible()

	// Each list pane scrolls with its cursor and shows a scrollbar in the last
	// cell when the rows outgrow the window, so rows below the fold are
	// visibly reachable rather than silently missing.
	currentScrollbar := len(m.Questions) > currentRows
	currentWidth := width
	currentBarStart, currentBarSize := 0, 0
	if currentScrollbar {
		currentWidth = width - 1
		currentBarStart, currentBarSize = scrollThumb(currentRows, len(m.Questions), m.QuestionOffset)
	}
	historyScrollbar := showHistory && len(history) > historyRows
	historyWidth := width
	historyBarStart, historyBarSize := 0, 0
	if historyScrollbar {
		historyWidth = width - 1
		historyBarStart, historyBarSize = scrollThumb(historyRows, len(history), m.QuestionHistoryOffset)
	}

	lines = append(lines, style(line(m.questionColumns(" ", "STATUS", "ACTOR", "ISSUE", "TICKET", "STEP", "AGE", "QUESTION"), width), boldStyle, colour))
	if len(m.Questions) == 0 {
		// The title already says zero; this is the statement that the live rows
		// recorded no question, not an empty table.
		lines = append(lines, line("no questions recorded for the live rows", width))
		for len(lines) < 2+currentRows {
			lines = append(lines, line("", width))
		}
	} else {
		for slot := 0; slot < currentRows; slot++ {
			index := m.QuestionOffset + slot
			if index >= len(m.Questions) {
				row := line("", currentWidth)
				if currentScrollbar {
					row += scrollbarCell(slot, currentBarStart, currentBarSize)
				}
				lines = append(lines, row)
				continue
			}
			question := m.Questions[index]
			selected := index == m.QuestionSelected
			row := m.questionRow(question, selected, selected && m.Focus == FocusQuestionList, currentWidth, now, colour)
			if currentScrollbar {
				row += scrollbarCell(slot, currentBarStart, currentBarSize)
			}
			lines = append(lines, row)
		}
	}

	if showHistory {
		historyTitle := fmt.Sprintf("QUESTION HISTORY · %d recorded · newest first", len(history))
		if issue := m.selectedCurrentIssue(); issue != "" {
			historyTitle = fmt.Sprintf("QUESTION HISTORY · %s · %d recorded · newest first", issue, len(history))
		}
		lines = append(lines, bar(historyTitle, width, colour))
		lines = append(lines, style(line(m.questionColumns(" ", "STATUS", "ACTOR", "ISSUE", "TICKET", "STEP", "AGE", "QUESTION"), width), boldStyle, colour))
		if len(history) == 0 {
			message := "no question history recorded for this issue"
			if m.selectedCurrentIssue() == "" {
				message = "select a question in the current list to see its history"
			}
			lines = append(lines, line(message, width))
			for len(lines) < 2+currentRows+2+historyRows {
				lines = append(lines, line("", width))
			}
		} else {
			for slot := 0; slot < historyRows; slot++ {
				index := m.QuestionHistoryOffset + slot
				if index >= len(history) {
					row := line("", historyWidth)
					if historyScrollbar {
						row += scrollbarCell(slot, historyBarStart, historyBarSize)
					}
					lines = append(lines, row)
					continue
				}
				question := history[index]
				selected := index == m.QuestionHistorySelected
				row := m.questionRow(question, selected, selected && m.Focus == FocusQuestionHistory, historyWidth, now, colour)
				if historyScrollbar {
					row += scrollbarCell(slot, historyBarStart, historyBarSize)
				}
				lines = append(lines, row)
			}
		}
	}

	detailTitle := "QUESTION DETAIL"
	if m.QuestionHistoryFocus {
		detailTitle = "QUESTION HISTORY DETAIL"
	}
	if selected, ok := m.detailQuestion(); ok && questionIsDecision(selected) {
		detailTitle = "DECISION DETAIL"
		if m.QuestionHistoryFocus {
			detailTitle = "DECISION HISTORY DETAIL"
		}
	}
	lines = append(lines, bar(detailTitle, width, colour))
	detailRows := rows - len(lines)
	detailKey := ""
	if selected, ok := m.detailQuestion(); ok {
		detailKey = questionIdentity(selected)
	}
	if detailKey != m.questionDetailKey {
		m.questionDetailKey = detailKey
		m.QuestionDetailCursor, m.QuestionDetailOffset = 0, 0
	}
	detailScrollbar := false
	detailWidth := width
	var detailBarStart, detailBarSize int
	// Measure at the full width first; when the bar is needed, wrap one column
	// narrower. The narrower width can only add lines, so the decision stands.
	detail := m.questionDetailLines(width - 1)
	if len(detail) > detailRows {
		detailScrollbar = true
		detailWidth = width - 1
		detail = m.questionDetailLines(detailWidth - 1)
	}
	if len(detail) == 0 {
		detail = []string{"no question selected"}
	}
	if m.questionDetailOptions {
		m.questionDetailOptions = false
		if at := questionOptionsLine(detail); at >= 0 {
			m.QuestionDetailCursor = at
		}
	}
	m.questionDetailRows = detailRows
	m.questionDetailCount = len(detail)
	m.clampQuestionDetailCursor()
	m.ensureQuestionDetailVisible()
	if detailScrollbar {
		detailBarStart, detailBarSize = scrollThumb(detailRows, len(detail), m.QuestionDetailOffset)
	}
	for index := 0; index < detailRows; index++ {
		at := m.QuestionDetailOffset + index
		if at < len(detail) {
			row := detail[at]
			selected := at == m.QuestionDetailCursor
			plain := textwidth.StripANSI(row)
			if selected {
				row = bracketLine(plain, detailWidth)
			} else {
				row = line(plain, detailWidth)
				if colour && strings.HasPrefix(plain, "response") {
					row = style(row, cyanStyle, colour)
				}
			}
			switch {
			case selected && m.Focus == FocusQuestionDetail:
				row = style(row, selectStyle, colour)
			case selected:
				row = style(row, selectionStyle, colour)
			}
			if detailScrollbar {
				row += scrollbarCell(index, detailBarStart, detailBarSize)
			}
			lines = append(lines, row)
		} else {
			row := line("", detailWidth)
			if detailScrollbar {
				row += scrollbarCell(index, detailBarStart, detailBarSize)
			}
			lines = append(lines, row)
		}
	}
	// The list and detail rows can overrun on a very short screen; the frame's
	// height is a contract, so trim or pad to it.
	for len(lines) < rows {
		lines = append(lines, line("", width))
	}
	if len(lines) > rows {
		lines = lines[:rows]
	}
	return lines
}

// questionRow renders one current/history row. A selected row is bracketed
// whether or not its pane holds the cursor: inverse is only the cursor, the
// brackets keep the selection visible in the downstream panes.
func (m *Model) questionRow(question Question, selected, focused bool, width int, now time.Time, colour bool) string {
	marker := " "
	if selected {
		marker = "["
	}
	raw := m.questionColumns(marker, questionStatus(question), questionActor(question), question.Issue, questionTicket(question), questionStep(question), questionAge(question.At, now), questionSummary(question))
	var row string
	if selected {
		content := strings.TrimRight(line(raw, width-1), " ")
		if content == "" {
			content = "["
		}
		row = line(content+"]", width)
	} else {
		row = line(raw, width)
	}
	switch {
	case selected && focused:
		return style(row, selectStyle, colour)
	case selected:
		return style(row, selectionStyle, colour)
	}
	return row
}

// bracketLine brackets one detail line without changing the frame width.
func bracketLine(text string, width int) string {
	if width < 2 {
		return line(text, width)
	}
	content := strings.TrimRight(line(text, width-2), " ")
	if content == "" {
		return line("[]", width)
	}
	return line("["+content+"]", width)
}

// questionColumns lays out the question list's fixed cells. The QUESTION cell
// takes the rest of the width; a narrow screen truncates it, never the identity.
func (m *Model) questionColumns(marker, status, actor, issue, ticket, step, age, question string) string {
	const statusWidth = 10
	const issueWidth = 38
	const ticketWidth = 6
	const stepWidth = 18
	const ageWidth = 8
	const actorWidth = 9
	return strings.Join([]string{
		line(marker, 1),
		line(status, statusWidth),
		line(actor, actorWidth),
		padEllipsisTail(clean(issue), issueWidth),
		fmt.Sprintf("%*s", ticketWidth, line(ticket, ticketWidth)),
		line(step, stepWidth),
		line(age, ageWidth),
		question,
	}, " ")
}

// questionAge is the list's age cell. It is display-only: the full recorded
// instant is in the detail block, and an absent or invalid instant is shown as
// recorded rather than converted into a guess.
func questionAge(value string, now time.Time) string {
	instant, ok := questionInstant(value)
	if !ok {
		return value
	}
	d := now.Sub(instant)
	if d < 0 {
		d = 0
	}
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh%02dm", int(d.Hours()), int(d.Minutes())%60)
	default:
		return fmt.Sprintf("%dd", int(d.Hours()/24))
	}
}

func questionInstant(value string) (time.Time, bool) {
	if strings.TrimSpace(value) == "" {
		return time.Time{}, false
	}
	instant, err := time.Parse(time.RFC3339, strings.TrimSpace(value))
	if err != nil {
		return time.Time{}, false
	}
	return instant, true
}

// questionStep is the step id when the run recorded one. The queue row can
// only name the workflow state, so the state is the fallback rather than a
// guessed step.
func questionStep(question Question) string {
	if strings.TrimSpace(question.Step) != "" {
		return question.Step
	}
	return question.State
}

func questionStatus(question Question) string {
	switch question.Status {
	case "open", "decision":
		return "OPEN"
	case "answered":
		return "resolved"
	case "asked", "arbiter":
		return "waiting"
	case "OPEN", "waiting", "resolved", "unresolved", "expired", "unknown", "unreadable":
		return question.Status
	}
	if question.Open {
		return "OPEN"
	}
	if question.Status == "" {
		return "unknown"
	}
	return question.Status
}

// questionActor is the party responsible for the row's status: who must act,
// who is awaited, or who resolved it. Unresolved/unknown/unreadable rows have
// no actor.
func questionActor(question Question) string {
	switch questionStatus(question) {
	case "OPEN":
		if strings.TrimSpace(question.Actor) != "" {
			return question.Actor
		}
		return "human"
	case "waiting":
		if strings.TrimSpace(question.Actor) != "" {
			return question.Actor
		}
		return "arbiter"
	case "resolved":
		if strings.TrimSpace(question.Actor) != "" {
			return question.Actor
		}
		value := strings.TrimSpace(question.AuthorizedBy)
		switch {
		case strings.HasPrefix(value, "human:"):
			return "human"
		case strings.HasPrefix(value, "policy:"):
			return "policy"
		}
		if questionIsDecision(question) {
			return "human"
		}
		return "arbiter"
	}
	return ""
}

func questionTicket(question Question) string {
	if question.Ticket == 0 {
		return "-"
	}
	return fmt.Sprint(question.Ticket)
}

// questionSummary is the one-line list cell: the question when it was recorded,
// the decision when only a decision survives, and otherwise a statement that
// the row has no question text. It never invents a question.
func questionSummary(question Question) string {
	if questionIsDecision(question) {
		if strings.TrimSpace(question.Finding) != "" {
			return strings.TrimSpace(question.Finding)
		}
		if strings.TrimSpace(question.Question) != "" {
			return strings.TrimSpace(question.Question)
		}
		if strings.TrimSpace(question.Decision) != "" {
			if strings.TrimSpace(question.Reason) != "" {
				return strings.TrimSpace(question.Decision) + " · " + strings.TrimSpace(question.Reason)
			}
			return strings.TrimSpace(question.Decision)
		}
		if strings.TrimSpace(question.Reason) != "" {
			return strings.TrimSpace(question.Reason)
		}
		return "(no decision finding recorded)"
	}
	switch {
	case strings.TrimSpace(question.Question) != "":
		return strings.TrimSpace(question.Question)
	case questionStatus(question) == "waiting" && strings.TrimSpace(question.Question) == "":
		return "(arbiter decision in progress)"
	case strings.TrimSpace(question.Decision) != "":
		return question.Decision
	default:
		return "(no question text recorded)"
	}
}

// questionDetailLines states the selected question and its recorded response.
// It returns plain lines; the caller applies colour and the selection style.
func (m *Model) questionDetailLines(width int) []string {
	question, ok := m.detailQuestion()
	if !ok {
		return nil
	}
	lines := []string{}
	add := func(label, text string) {
		if strings.TrimSpace(text) == "" {
			return
		}
		wrapped := wrapWords(text, width-10)
		if len(wrapped) == 0 {
			return
		}
		lines = append(lines, fmt.Sprintf("%-9s %s", label, wrapped[0]))
		for _, row := range wrapped[1:] {
			lines = append(lines, "          "+row)
		}
	}
	add("issue", question.Issue)
	if question.Ticket > 0 {
		add("ticket", fmt.Sprint(question.Ticket))
	}
	if questionIsDecision(question) {
		add("kind", "decision")
	}
	add("question", question.Question)
	add("at", question.At)
	add("finding", question.Finding)
	add("decision", question.Decision)
	add("reason", question.Reason)
	switch {
	case question.Answer != "":
		label := "answer"
		if question.Decision == "revise" {
			label = "revise"
		}
		add("response", label+": "+question.Answer)
	case questionOpen(question) || questionStatus(question) == "unresolved" || questionStatus(question) == "expired":
		add("response", "not recorded")
	case question.Decision == "repair" || question.Decision == "disposition":
		add("response", question.Decision+": "+question.Reason)
	}
	if options := m.questionOptions(question); len(options) > 0 {
		add("options", strings.Join(options, " · "))
	}
	if len(question.Artifacts) > 0 {
		add("artifacts", strings.Join(question.Artifacts, ", "))
	}
	add("outcome", question.Outcome)
	add("authorized", question.AuthorizedBy)
	add("owner", question.Owner)
	add("decided", question.DecidedAt)
	add("qRecord", question.QuestionRecord)
	add("escalation", question.DecisionRef)
	add("respRecord", question.ResponseRecord)
	add("decisionFile", question.DecisionFile)
	add("error", question.Error)
	if len(lines) == 0 {
		lines = append(lines, "no detail recorded for this question")
	}
	return lines
}

// questionCountsValue are the four counters the header and title state:
// pending questions, pending answerable escalations, pending decisions and
// resolved records. A resolved record is one a writer recorded as answered,
// including answered decisions.
type questionCountsValue struct {
	PendingQuestions   int
	PendingEscalations int
	PendingDecisions   int
	Resolved           int
}

func questionCounts(questions []Question) questionCountsValue {
	var counts questionCountsValue
	for _, question := range questions {
		if questionIsDecision(question) {
			switch questionStatus(question) {
			case "OPEN":
				counts.PendingDecisions++
			case "resolved":
				counts.Resolved++
			}
			continue
		}
		if questionOpen(question) {
			counts.PendingQuestions++
			if question.Answerable {
				counts.PendingEscalations++
			}
		}
		if questionStatus(question) == "resolved" {
			counts.Resolved++
		}
	}
	return counts
}

// questionOptions names the actions available for an open row in the detail
// pane: the decision actions for an open decision, and answer (plus assistant
// when the port is present) for an answerable escalation.
func (m *Model) questionOptions(question Question) []string {
	if questionIsDecision(question) {
		if !questionDecisionOpen(question) {
			return nil
		}
		items := decisionActionItems()
		options := make([]string, 0, len(items))
		for _, item := range items {
			options = append(options, item.Label)
		}
		return options
	}
	if !question.Answerable || question.Ticket == 0 || question.CorrelationID == "" {
		return nil
	}
	options := []string{"answer"}
	if m.AssistantPort != nil {
		options = append(options, "assistant")
	}
	return options
}

// tallyPart is one segment of the question tally; alert marks a counter that
// requires a human (a pending escalation or decision).
type tallyPart struct {
	text  string
	alert bool
}

// questionTallyParts lays out the tally in its full or compact form.
func questionTallyParts(counts questionCountsValue, compact bool) []tallyPart {
	if compact {
		return []tallyPart{
			{text: fmt.Sprintf("%dq", counts.PendingQuestions)},
			{text: "  "},
			{text: fmt.Sprintf("%de", counts.PendingEscalations), alert: counts.PendingEscalations > 0},
			{text: "  "},
			{text: fmt.Sprintf("%dd", counts.PendingDecisions), alert: counts.PendingDecisions > 0},
			{text: fmt.Sprintf("  pending  %d resolved", counts.Resolved)},
		}
	}
	return []tallyPart{
		{text: fmt.Sprintf("%d %s pending", counts.PendingQuestions, plural(counts.PendingQuestions, "question"))},
		{text: "  "},
		{text: fmt.Sprintf("%d %s pending", counts.PendingEscalations, plural(counts.PendingEscalations, "escalation")), alert: counts.PendingEscalations > 0},
		{text: "  "},
		{text: fmt.Sprintf("%d %s pending", counts.PendingDecisions, plural(counts.PendingDecisions, "decision")), alert: counts.PendingDecisions > 0},
		{text: "  "},
		{text: fmt.Sprintf("%d resolved", counts.Resolved)},
	}
}

// questionTally is the top-right status: pending questions, pending
// escalations, pending decisions and resolved records. Green means nothing is
// pending; yellow means questions are pending; a positive escalation or decision
// counter requires a human and carries the alert style.
func (m *Model) questionTally(maxWidth int) (string, string) {
	counts := questionCounts(m.Questions)
	plain := joinTallyParts(questionTallyParts(counts, false))
	if maxWidth > 0 && displayWidth(plain) > maxWidth {
		plain = joinTallyParts(questionTallyParts(counts, true))
	}
	if counts.PendingEscalations > 0 || counts.PendingDecisions > 0 {
		return plain, alertStyle
	}
	if counts.PendingQuestions > 0 {
		return plain, yellowStyle
	}
	return plain, greenStyle
}

func joinTallyParts(parts []tallyPart) string {
	var out strings.Builder
	for _, part := range parts {
		out.WriteString(part.text)
	}
	return out.String()
}

// questionTallyCell renders the right-aligned tally cell. Pending escalations
// and decisions get the alert style across both their number and their label,
// while the rest of the tally keeps the normal pending/nothing-pending colour.
func (m *Model) questionTallyCell(maxWidth int, colour bool) string {
	counts := questionCounts(m.Questions)
	parts := questionTallyParts(counts, false)
	plain := joinTallyParts(parts)
	if maxWidth > 0 && displayWidth(plain) > maxWidth {
		parts = questionTallyParts(counts, true)
		plain = joinTallyParts(parts)
	}
	base := greenStyle
	if counts.PendingQuestions > 0 || counts.PendingEscalations > 0 || counts.PendingDecisions > 0 {
		base = yellowStyle
	}
	var out strings.Builder
	if pad := maxWidth - displayWidth(plain); pad > 0 {
		out.WriteString(strings.Repeat(" ", pad))
	}
	for _, part := range parts {
		switch {
		case !colour:
			out.WriteString(part.text)
		case part.alert:
			out.WriteString(style(part.text, alertStyle, true))
		default:
			out.WriteString(style(part.text, base, true))
		}
	}
	return out.String()
}

func plural(count int, word string) string {
	if count == 1 {
		return word
	}
	return word + "s"
}

func questionIsDecision(question Question) bool { return question.Kind == "decision" }

func questionDecisionOpen(question Question) bool {
	return questionIsDecision(question) && questionStatus(question) == "OPEN"
}

// questionOpen reports a pending question: a live human-actionable suspension
// or a question/arbiter record waiting for a response.
func questionOpen(question Question) bool {
	switch questionStatus(question) {
	case "OPEN", "waiting":
		return true
	}
	return false
}
