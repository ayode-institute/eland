// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package view

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/ayode-institute/eland/internal/view/records"
	"github.com/ayode-institute/eland/internal/view/render"
)

// questionsCommand prints every question, escalation and response the live rows
// and their current runs record.
func questionsCommand(args []string) error {
	flags := flag.NewFlagSet("questions", flag.ExitOnError)
	rootPath := rootFlag(flags)
	storageRoot := storageRootFlag(flags)
	jsonFlag := flags.Bool("json", false, "print a JSON document")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if err := noArgs(flags); err != nil {
		return err
	}
	root, err := openRoot(*rootPath, *storageRoot)
	if err != nil {
		return err
	}
	state := readLive(root)
	if state.err != nil {
		return state.err
	}
	rows := state.questionsOf()
	document := questionsDocument(root.Path(), stamp(), rows)
	if *jsonFlag {
		return render.WriteJSON(os.Stdout, document)
	}
	render.WriteQuestions(os.Stdout, document)
	return nil
}

// questionsDocument builds the command's document and its pending/resolved
// counters. Questions, escalations and decisions are pending counts; resolved
// includes answered questions and answered decisions.
func questionsDocument(root, readAt string, rows []render.Question) render.Questions {
	document := render.Questions{Root: root, ReadAt: readAt, Count: len(rows), Rows: rows}
	for _, row := range rows {
		if row.Kind == "decision" {
			switch row.Status {
			case "OPEN":
				document.Decisions++
			case "resolved":
				document.Resolved++
			}
			continue
		}
		if row.Status == "OPEN" || row.Status == "waiting" {
			document.Open++
			if row.Answerable {
				document.Escalations++
			}
		}
		if row.Status == "resolved" {
			document.Answered++
			document.Resolved++
		}
	}
	return document
}

// questionsOf builds the visible question list: one row per active issue in
// the Workflow pane, plus the synthetic queue/storage error rows. An active
// issue with no current question record still gets a row (status unknown), so
// its history can be reviewed by selecting it.
func (s liveState) questionsOf() []render.Question {
	return s.questionsOfWith(true)
}

// questionsOfWith builds the current rows. With includePlaceholders false the
// history walk receives only records that actually exist, not the empty active
// issue markers.
func (s liveState) questionsOfWith(includePlaceholders bool) []render.Question {
	collector := newQuestionCollector()
	add := collector.add

	if s.document.QueueError != "" {
		add(render.Question{
			Issue: "queue", Status: "unreadable", Record: "_index/@pendingLeases",
			Error: s.document.QueueError,
		})
	}

	active := map[string]render.Instance{}
	var order []string
	for _, instance := range s.document.Instances {
		issue := questionInstanceIssue(instance)
		if issue == "" || !activeQuestionInstance(instance) {
			continue
		}
		if existing, ok := active[issue]; !ok {
			active[issue] = instance
			order = append(order, issue)
		} else if preferActiveInstance(instance, existing) {
			active[issue] = instance
		}
	}

	for _, issue := range order {
		instance := active[issue]
		base := render.Question{
			Key: instance.Key, Issue: issue,
			State: questionInstanceState(instance),
			Step:  questionInstanceStep(instance),
			At:    questionInstanceAt(instance),
		}
		addedSuspension := false
		if instance.Queue != nil {
			queue := *instance.Queue
			base.Ticket = queue.Ticket
			if strings.TrimSpace(queue.State) != "" {
				base.State = queue.State
			}
			base.RunDir = queue.RunDir

			if queue.Suspension != nil && humanSuspensionReason(queue.Suspension.Reason) {
				add(questionFromSuspension(base, workflowFromPendingLease(queue), queue.Suspension))
				addedSuspension = true
			}

			if queue.DecisionFile != "" {
				question := base
				question.DecisionFile = queue.DecisionFile
				question.Record = queue.DecisionFile
				if !cleanAbsolute(queue.DecisionFile) {
					question.Status = "unreadable"
					question.Error = fmt.Sprintf("decision file %q must be a clean absolute path", queue.DecisionFile)
				} else if raw, err := os.ReadFile(queue.DecisionFile); err != nil {
					question.Status = "unreadable"
					if os.IsNotExist(err) {
						question.Status = "unknown"
					}
					question.Error = err.Error()
				} else if decision, err := records.DecodeDecision(raw); err != nil {
					// An accepted/cut/abandoned decision ticket has no correlation:
					// it answers a route disposition, not a question. It is still a
					// decision row, and its resolution must not be lost as an
					// unreadable question.
					if ticket, ticketErr := decodeHumanDecision(raw); ticketErr == nil &&
						strings.TrimSpace(ticket.CorrelationID) == "" {
						question.Kind = "decision"
						question.Question = ticket.Question
						question.Decision = ticket.Decision
						question.Answer = ticket.Answer
						question.Outcome = ticket.Outcome
						question.AuthorizedBy = ticket.AuthorizedBy
						question.Actor = actorForAuthority(ticket.AuthorizedBy, "human")
						question.Reason = ticket.Reason
						question.DecidedAt = ticket.DecidedAt
						question.At = ticket.DecidedAt
						question.Status = "resolved"
						if strings.TrimSpace(ticket.Issue) != "" {
							question.Issue = ticket.Issue
						}
					} else {
						question.Status = "unreadable"
						question.Error = err.Error()
					}
				} else {
					question.CorrelationID = decision.CorrelationID
					question.Question = decision.Question
					question.Decision = decision.Decision
					question.Answer = decision.Answer
					question.Outcome = decision.Outcome
					question.AuthorizedBy = decision.AuthorizedBy
					question.Actor = actorForAuthority(decision.AuthorizedBy, "human")
					question.Reason = decision.Reason
					question.DecidedAt = decision.DecidedAt
					question.Status = "resolved"
				}
				add(question)
			}
		} else if instance.Attempt != nil {
			base.Ticket = instance.Attempt.Ticket
		}

		// The queue row is not the only writer record that can suspend for a
		// human. A workflow snapshot or current-attempt projection with a human
		// suspension still makes the Workflows row require attention, so it must
		// produce the same question/decision row even when the queue row has no
		// suspension yet.
		if !addedSuspension {
			switch {
			case instance.Workflow != nil && instance.Workflow.Status == records.StatusSuspended &&
				instance.Workflow.Suspension != nil && humanSuspensionReason(instance.Workflow.Suspension.Reason):
				add(questionFromSuspension(base, instance.Workflow, instance.Workflow.Suspension))
			case instance.Attempt != nil && instance.Attempt.Status == records.StatusSuspended &&
				instance.Attempt.Suspension != nil && humanSuspensionReason(instance.Attempt.Suspension.Reason):
				workflow := workflowFromAttempt(*instance.Attempt)
				add(questionFromSuspension(base, workflow, instance.Attempt.Suspension))
			}
		}

		runDir := base.RunDir
		if runDir == "" && s.leaves[instance.Key] != nil {
			if storage, err := s.leaves[instance.Key].StorageRefs(); err == nil && storage != nil {
				runDir = storage.RunDir
			}
		}
		if runDir != "" {
			if cleanAbsolute(runDir) {
				addRunQuestions(runDir, issue, instance.Key, base, false, add)
			} else {
				question := base
				question.Record = runDir
				question.Status = "unreadable"
				question.Error = fmt.Sprintf("run directory %q must be a clean absolute path", runDir)
				add(question)
			}
		}
	}

	if includePlaceholders {
		present := map[string]bool{}
		for _, entry := range collector.entries {
			if _, ok := active[entry.Issue]; ok {
				present[entry.Issue] = true
			}
		}
		for _, issue := range order {
			if !present[issue] {
				collector.add(questionPlaceholder(active[issue], issue))
			}
		}
	}

	rows := collector.rows()
	if !includePlaceholders {
		return rows
	}
	chosen := map[string]render.Question{}
	var extras []render.Question
	for _, row := range rows {
		if _, ok := active[row.Issue]; !ok {
			extras = append(extras, row)
			continue
		}
		if existing, ok := chosen[row.Issue]; !ok || betterQuestionRow(row, existing) {
			chosen[row.Issue] = row
		}
	}
	out := make([]render.Question, 0, len(extras)+len(order))
	out = append(out, extras...)
	for _, issue := range order {
		if row, ok := chosen[issue]; ok {
			out = append(out, row)
		}
	}
	sortQuestionsByWorkflows(out, s.document.Instances)
	return out
}

// sortQuestionsByWorkflows orders the current list by the live Workflows pane
// order: open rows by instance key, then completed rows by instance key. A row
// without a Workflows line (a queue or storage error) follows the keyed rows,
// keeping its existing relative order.
func sortQuestionsByWorkflows(rows []render.Question, instances []render.Instance) {
	ordered := append([]render.Instance(nil), instances...)
	sort.SliceStable(ordered, func(left, right int) bool {
		leftClosed := ordered[left].Workflow != nil && ordered[left].Workflow.Status == records.StatusTerminal
		rightClosed := ordered[right].Workflow != nil && ordered[right].Workflow.Status == records.StatusTerminal
		if leftClosed != rightClosed {
			return !leftClosed
		}
		return ordered[left].Key < ordered[right].Key
	})
	position := make(map[string]int, len(ordered))
	for index, instance := range ordered {
		if _, known := position[instance.Key]; !known {
			position[instance.Key] = index
		}
	}
	sort.SliceStable(rows, func(left, right int) bool {
		leftAt, leftOK := position[rows[left].Key]
		rightAt, rightOK := position[rows[right].Key]
		if leftOK != rightOK {
			return leftOK
		}
		if leftOK && leftAt != rightAt {
			return leftAt < rightAt
		}
		return false
	})
}

func questionInstanceIssue(instance render.Instance) string {
	if strings.TrimSpace(instance.Issue) != "" {
		return strings.TrimSpace(instance.Issue)
	}
	if instance.Queue != nil {
		return strings.TrimSpace(instance.Queue.Issue)
	}
	return ""
}

// activeQuestionInstance excludes routes the Workflow pane records as finished.
func activeQuestionInstance(instance render.Instance) bool {
	if instance.Workflow != nil && instance.Workflow.Status == records.StatusTerminal {
		return false
	}
	switch instance.Verdict {
	case render.SucceededVerdict, render.ClosedVerdict:
		return false
	}
	return true
}

func instanceHasHumanSuspension(instance render.Instance) bool {
	return instance.Queue != nil && instance.Queue.Suspension != nil &&
		(instance.Queue.Suspension.Reason == records.ReasonQuestion || instance.Queue.Suspension.Reason == records.ReasonDecision)
}

func preferActiveInstance(candidate, current render.Instance) bool {
	if instanceHasHumanSuspension(candidate) != instanceHasHumanSuspension(current) {
		return instanceHasHumanSuspension(candidate)
	}
	if (candidate.Queue != nil) != (current.Queue != nil) {
		return candidate.Queue != nil
	}
	return false
}

func questionInstanceState(instance render.Instance) string {
	if instance.Workflow != nil && strings.TrimSpace(instance.Workflow.State) != "" {
		return instance.Workflow.State
	}
	return instance.State
}

func questionInstanceStep(instance render.Instance) string {
	if strings.TrimSpace(instance.Step) != "" {
		return instance.Step
	}
	if instance.Workflow != nil {
		return instance.Workflow.Step
	}
	return ""
}

func questionInstanceAt(instance render.Instance) string {
	if instance.Workflow != nil && strings.TrimSpace(instance.Workflow.TS) != "" {
		return instance.Workflow.TS
	}
	if instance.Queue != nil {
		if strings.TrimSpace(instance.Queue.UpdatedAt) != "" {
			return instance.Queue.UpdatedAt
		}
		if strings.TrimSpace(instance.Queue.RequestedAt) != "" {
			return instance.Queue.RequestedAt
		}
	}
	if instance.Attempt != nil {
		return instance.Attempt.TS
	}
	return ""
}

func humanSuspensionReason(reason records.SuspensionReason) bool {
	return reason == records.ReasonQuestion || reason == records.ReasonDecision
}

// questionFromSuspension builds the current question/decision row for one
// recorded human suspension, using the escalation record its decisionRef names
// when readable.
func questionFromSuspension(base render.Question, workflow *records.Workflow, suspension *records.Suspension) render.Question {
	question := base
	question.Kind = "question"
	question.Open = true
	question.Actor = "human"
	question.Answerable = question.Ticket > 0
	question.Question = suspension.Question
	question.Finding = suspension.Finding
	question.DecisionRef = suspension.DecisionRef
	question.Record = suspension.DecisionRef
	question.At = suspension.Since
	escalation, reference, err := escalationFor(workflow)
	switch {
	case err != nil:
		question.Error = err.Error()
		if reference != "" {
			question.Record = reference
			question.DecisionRef = reference
		}
	case escalation != nil:
		question.CorrelationID = escalation.CorrelationID
		question.At = escalation.At
		question.Question = escalation.Question
		question.Decision = escalation.Decision
		question.Reason = escalation.Reason
		question.Owner = escalation.Owner
		question.Record = reference
		question.DecisionRef = reference
	}
	if suspension.Reason == records.ReasonDecision && escalation == nil {
		question.Kind = "decision"
		question.Answerable = false
	}
	return question
}

func questionPlaceholder(instance render.Instance, issue string) render.Question {
	base := render.Question{
		Key: instance.Key, Issue: issue,
		State: questionInstanceState(instance),
		Step:  questionInstanceStep(instance),
		At:    questionInstanceAt(instance),
	}
	if instance.Queue != nil {
		base.Ticket = instance.Queue.Ticket
		base.RunDir = instance.Queue.RunDir
	} else if instance.Attempt != nil {
		base.Ticket = instance.Attempt.Ticket
	}
	return base
}

// betterQuestionRow chooses the row that represents an active issue in the
// current list: live human action first, then waiting, resolved, unresolved,
// unreadable and unknown; newest wins within the same state.
func betterQuestionRow(candidate, current render.Question) bool {
	rank := func(question render.Question) int {
		switch question.Status {
		case "OPEN":
			return 5
		case "waiting":
			return 4
		case "resolved":
			return 3
		case "unresolved":
			return 2
		case "unreadable":
			return 1
		default:
			return 0
		}
	}
	if rank(candidate) != rank(current) {
		return rank(candidate) > rank(current)
	}
	if candidate.At != current.At {
		candidateAt, candidateOK := questionInstant(candidate.At)
		currentAt, currentOK := questionInstant(current.At)
		if candidateOK && currentOK {
			return candidateAt.After(currentAt)
		}
		return candidateOK && !currentOK
	}
	return candidate.Ticket > current.Ticket
}

// questionCollector merges records of one correlation into one row. The first
// record decides the row's order; later records fill the fields the first could
// not record.
type questionCollector struct {
	entries map[string]*render.Question
	order   []string
}

func newQuestionCollector() *questionCollector {
	return &questionCollector{entries: map[string]*render.Question{}}
}

func (c *questionCollector) add(question render.Question) {
	key := questionKey(question)
	if existing, known := c.entries[key]; known {
		mergeQuestion(existing, question)
		return
	}
	copy := question
	c.entries[key] = &copy
	c.order = append(c.order, key)
}

func (c *questionCollector) rows() []render.Question {
	rows := make([]render.Question, 0, len(c.order))
	for _, key := range c.order {
		question := *c.entries[key]
		finishQuestion(&question)
		rows = append(rows, question)
	}
	sortQuestionsNewest(rows)
	return rows
}

// sortQuestionsNewest orders the question history newest first, with the
// current question at the top. The current list uses the Workflows pane order
// instead (sortQuestionsByWorkflows).
func sortQuestionsNewest(rows []render.Question) {
	sort.SliceStable(rows, func(left, right int) bool {
		leftAt, leftOK := questionInstant(rows[left].At)
		rightAt, rightOK := questionInstant(rows[right].At)
		if leftOK && rightOK && !leftAt.Equal(rightAt) {
			return leftAt.After(rightAt)
		}
		if leftOK != rightOK {
			return leftOK
		}
		if rows[left].Open != rows[right].Open {
			return rows[left].Open
		}
		if rows[left].Issue != rows[right].Issue {
			return rows[left].Issue < rows[right].Issue
		}
		return rows[left].Ticket > rows[right].Ticket
	})
}

// questionHistory returns every question, escalation, decision and response
// the storage tree records, newest first. The live rows' current records are the
// first source, because the queue is the authority for a ticket's present state;
// the storage walk adds the runs the queue no longer names. One correlation is
// one row, exactly as in the current list.
func (s liveState) questionHistory(storageRoot string) []render.Question {
	collector := newQuestionCollector()
	add := collector.add
	latestRuns := map[string]string{}
	noteRun := func(issue, runDir string) {
		issue = strings.TrimSpace(issue)
		runDir = strings.TrimSpace(runDir)
		if issue == "" || runDir == "" {
			return
		}
		if latestRuns[issue] == "" || questionRunName(runDir) > questionRunName(latestRuns[issue]) {
			latestRuns[issue] = filepath.Clean(runDir)
		}
	}
	for _, question := range s.questionsOfWith(false) {
		add(question)
		noteRun(question.Issue, question.RunDir)
	}

	known := map[string]string{}
	dirsSet := map[string]bool{}
	var dirs []string
	addDir := func(dir, issue string) {
		if strings.TrimSpace(dir) == "" {
			return
		}
		dir = filepath.Clean(dir)
		if !cleanAbsolute(dir) {
			add(render.Question{
				Issue: issueOrStorage(issue), Record: dir, Status: "unreadable",
				Error: fmt.Sprintf("storage directory %q must be a clean absolute path", dir),
			})
			return
		}
		if strings.TrimSpace(issue) != "" {
			known[dir] = issue
		}
		if !dirsSet[dir] {
			dirsSet[dir] = true
			dirs = append(dirs, dir)
		}
	}

	// Writer-published storage references take precedence over the derived
	// layout. Read them in key order so the reported rows stay deterministic.
	keys := make([]string, 0, len(s.leaves))
	for key := range s.leaves {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	type referencedRun struct {
		dir   string
		issue string
	}
	var referencedRuns []referencedRun
	seenRun := map[string]bool{}
	for _, key := range keys {
		leaf := s.leaves[key]
		if leaf == nil {
			continue
		}
		instance, ok := s.instances[key]
		if !ok || strings.TrimSpace(instance.Issue) == "" {
			continue
		}
		issue := instance.Issue
		if instance.Queue != nil {
			noteRun(issue, instance.Queue.RunDir)
		}
		if dir, ok := leaf.DerivedIssueDir(); ok {
			addDir(dir, issue)
		}
		storage, err := leaf.StorageRefs()
		if err != nil {
			add(render.Question{
				Issue: issue, Record: leaf.Path, Status: "unreadable",
				Error: fmt.Sprintf("read @session storage references: %v", err),
			})
			continue
		}
		if storage == nil {
			continue
		}
		issueDir, err := storageIssueDir(storage)
		if err != nil {
			add(render.Question{
				Issue: issue, Record: leaf.Path, Status: "unreadable", Error: err.Error(),
			})
		} else if issueDir != "" {
			addDir(issueDir, issue)
		}
		if runDir := strings.TrimSpace(storage.RunDir); runDir != "" {
			runDir = filepath.Clean(runDir)
			if !cleanAbsolute(runDir) {
				add(render.Question{
					Issue: issue, Record: runDir, Status: "unreadable",
					Error: fmt.Sprintf("run directory %q must be a clean absolute path", runDir),
				})
				continue
			}
			noteRun(issue, runDir)
			if issueDir == "" || !withinDir(runDir, filepath.Join(issueDir, "logs")) {
				if !seenRun[runDir] {
					seenRun[runDir] = true
					referencedRuns = append(referencedRuns, referencedRun{dir: runDir, issue: issue})
				}
			}
		}
	}

	for _, dir := range issueHistoryDirs(storageRoot, add) {
		if !dirsSet[filepath.Clean(dir)] {
			dirsSet[filepath.Clean(dir)] = true
			dirs = append(dirs, filepath.Clean(dir))
		}
	}
	sort.Strings(dirs)
	for _, dir := range dirs {
		issue := issueRefForDir(dir, known[dir])
		if issue == "" {
			add(render.Question{
				Issue: "storage", Record: dir, Status: "unknown",
				Error: "no writer-recorded issue identity is readable for this storage directory",
			})
			continue
		}
		noteRun(issue, addIssueHistory(dir, issue, add))
	}
	for _, run := range referencedRuns {
		addRunQuestions(run.dir, run.issue, "", render.Question{Issue: run.issue}, true, add)
		noteRun(run.issue, run.dir)
	}
	rows := collector.rows()
	for index := range rows {
		if rows[index].Status != "unresolved" || rows[index].RunDir == "" {
			continue
		}
		latest := latestRuns[rows[index].Issue]
		if latest != "" && questionRunName(latest) != questionRunName(rows[index].RunDir) {
			rows[index].Status = "expired"
		}
	}
	return rows
}

func questionRunName(runDir string) string {
	return filepath.Base(filepath.Clean(runDir))
}

func issueOrStorage(issue string) string {
	if strings.TrimSpace(issue) == "" {
		return "storage"
	}
	return issue
}

// storageIssueDir resolves the issue storage directory from the writer's
// @session.storage object. The explicit issueDir is preferred; the other
// recorded directories supply it when issueDir is absent.
func storageIssueDir(storage *records.Storage) (string, error) {
	check := func(value, label string) (string, error) {
		value = strings.TrimSpace(value)
		if value == "" {
			return "", nil
		}
		if !cleanAbsolute(value) {
			return "", fmt.Errorf("@session.storage.%s %q must be a clean absolute path", label, value)
		}
		return filepath.Clean(value), nil
	}
	if dir, err := check(storage.IssueDir, "issueDir"); dir != "" || err != nil {
		return dir, err
	}
	for _, candidate := range []struct {
		value string
		base  string
		label string
	}{
		{storage.StateDir, "state", "stateDir"},
		{storage.LogDir, "logs", "logDir"},
	} {
		dir, err := check(candidate.value, candidate.label)
		if dir != "" || err != nil {
			if err != nil {
				return "", err
			}
			if filepath.Base(dir) == candidate.base {
				return filepath.Dir(dir), nil
			}
		}
	}
	if runDir, err := check(storage.RunDir, "runDir"); err != nil {
		return "", err
	} else if runDir != "" {
		parent := filepath.Dir(runDir)
		if filepath.Base(parent) == "logs" {
			return filepath.Dir(parent), nil
		}
	}
	return "", nil
}

func withinDir(path, dir string) bool {
	path = filepath.Clean(path)
	dir = filepath.Clean(dir)
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// issueHistoryDirs lists the issue storage directories below a storage root.
// The layout is <storage-root>/<project>/<issue>. Only a decimal issue directory
// that carries logs or decisions is read, so the registry's sharded leaf
// directories and the other trees beside them are not mistaken for issues. A
// directory that cannot be read is reported as an unreadable history row.
func issueHistoryDirs(storageRoot string, add func(render.Question)) []string {
	if strings.TrimSpace(storageRoot) == "" {
		return nil
	}
	projects, err := os.ReadDir(storageRoot)
	if err != nil {
		add(render.Question{
			Issue: "storage", Status: "unreadable", Record: storageRoot, Error: err.Error(),
		})
		return nil
	}
	dirs := []string{}
	for _, project := range projects {
		if !project.IsDir() || strings.HasPrefix(project.Name(), ".") {
			continue
		}
		projectDir := filepath.Join(storageRoot, project.Name())
		issues, err := os.ReadDir(projectDir)
		if err != nil {
			add(render.Question{
				Issue: "storage", Record: projectDir, Status: "unreadable", Error: err.Error(),
			})
			continue
		}
		for _, issue := range issues {
			if !issue.IsDir() || !decimalName(issue.Name()) {
				continue
			}
			issueDir := filepath.Join(projectDir, issue.Name())
			has, err := hasHistory(issueDir)
			if err != nil {
				add(render.Question{
					Issue: "storage", Record: issueDir, Status: "unreadable", Error: err.Error(),
				})
				continue
			}
			if !has {
				continue
			}
			dirs = append(dirs, issueDir)
		}
	}
	sort.Strings(dirs)
	return dirs
}

func decimalName(value string) bool {
	if value == "" {
		return false
	}
	for _, digit := range value {
		if digit < '0' || digit > '9' {
			return false
		}
	}
	number, err := strconv.Atoi(value)
	return err == nil && number > 0
}

// hasHistory reports whether an issue directory carries the two trees history
// is read from. A state-only directory has no question records to show. An I/O
// error other than absence is returned for the caller to report.
func hasHistory(issueDir string) (bool, error) {
	found := false
	for _, name := range []string{"logs", "decisions"} {
		path := filepath.Join(issueDir, name)
		info, err := os.Stat(path)
		switch {
		case err == nil:
			if info.IsDir() {
				found = true
			}
		case os.IsNotExist(err):
			continue
		default:
			return false, fmt.Errorf("stat %s: %w", path, err)
		}
	}
	return found, nil
}

// issueRefForDir reads the issue identity a writer recorded. The state snapshot
// is the cheapest source; a run's issue.json is the fallback. A directory whose
// records name no issue is reported by the caller, never guessed.
func issueRefForDir(issueDir, fallback string) string {
	for _, name := range []string{"workflow.json", "lease.json", "liveness.json"} {
		raw, err := os.ReadFile(filepath.Join(issueDir, "state", name))
		if err != nil {
			continue
		}
		var row struct {
			Issue string `json:"issue"`
		}
		if json.Unmarshal(raw, &row) == nil {
			if issue := strings.TrimSpace(row.Issue); issue != "" {
				return issue
			}
		}
	}
	runs, err := os.ReadDir(filepath.Join(issueDir, "logs"))
	if err == nil {
		for _, run := range runs {
			if !run.IsDir() {
				continue
			}
			raw, err := os.ReadFile(filepath.Join(issueDir, "logs", run.Name(), "issue.json"))
			if err != nil {
				continue
			}
			var row struct {
				IssueRef string `json:"issueRef"`
			}
			if json.Unmarshal(raw, &row) == nil {
				if issue := strings.TrimSpace(row.IssueRef); issue != "" {
					return issue
				}
			}
		}
	}
	return strings.TrimSpace(fallback)
}

// addIssueHistory reads every run under one issue's logs and the decisions
// Eland wrote for it. A missing logs or decisions tree is no records, not a
// failure.
func addIssueHistory(issueDir, issue string, add func(render.Question)) string {
	logsDir := filepath.Join(issueDir, "logs")
	latest := ""
	runs, err := os.ReadDir(logsDir)
	if err != nil {
		if !os.IsNotExist(err) {
			add(render.Question{Issue: issue, Record: logsDir, Status: "unreadable", Error: err.Error()})
		}
	} else {
		for _, run := range runs {
			if !run.IsDir() {
				continue
			}
			runDir := filepath.Join(logsDir, run.Name())
			if latest == "" || questionRunName(runDir) > questionRunName(latest) {
				latest = runDir
			}
			addRunQuestions(runDir, issue, "", render.Question{Issue: issue}, true, add)
		}
	}
	addIssueDecisions(filepath.Join(issueDir, "decisions"), issue, add)
	return latest
}

// humanDecision is the shape Eland writes for a human answer or a ticket
// disposition. The question decoder is strict about the fields a question
// answer needs; this shape is read for the decisions that have no correlation,
// where a route was accepted, cut or abandoned.
type humanDecision struct {
	V             int    `json:"v"`
	CorrelationID string `json:"correlationId"`
	Route         string `json:"route,omitempty"`
	Issue         string `json:"issue,omitempty"`
	Decision      string `json:"decision"`
	Question      string `json:"question,omitempty"`
	Answer        string `json:"answer,omitempty"`
	Outcome       string `json:"outcome,omitempty"`
	AuthorizedBy  string `json:"authorizedBy,omitempty"`
	Reason        string `json:"reason,omitempty"`
	DecidedAt     string `json:"decidedAt,omitempty"`
	SupersededBy  string `json:"supersededBy,omitempty"`
	IssueStatus   string `json:"issueStatus,omitempty"`
}

// decodeHumanDecision reads the fields both decision shapes share. It refuses a
// version it does not know, an unknown field, an unknown decision and a record
// with no decision; it does not demand a correlation, because a ticket
// disposition has none.
func decodeHumanDecision(raw []byte) (humanDecision, error) {
	var record humanDecision
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&record); err != nil {
		return humanDecision{}, err
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		if err == nil {
			return humanDecision{}, fmt.Errorf("decision has trailing JSON")
		}
		return humanDecision{}, err
	}
	if record.V != 1 {
		return humanDecision{}, fmt.Errorf("decision version %d is not 1", record.V)
	}
	switch strings.TrimSpace(record.Decision) {
	case "answer", "revise", "repair", "disposition", "authorize", "accept", "cut", "abandon":
	default:
		return humanDecision{}, fmt.Errorf("decision %q is not recognized", record.Decision)
	}
	if value := strings.TrimSpace(record.DecidedAt); value != "" {
		if _, err := time.Parse(time.RFC3339, value); err != nil {
			return humanDecision{}, fmt.Errorf("decidedAt %q is not RFC3339: %v", value, err)
		}
	}
	if value := strings.TrimSpace(record.AuthorizedBy); value != "" &&
		!strings.HasPrefix(value, "human:") && !strings.HasPrefix(value, "policy:") {
		return humanDecision{}, fmt.Errorf("authorizedBy %q must be human:<identity> or policy:<name>", value)
	}
	return record, nil
}

// addIssueDecisions reads Eland's human answers. A decision with a correlation
// answers a question; a decision without one answers a ticket disposition, and
// is shown as a decision row so the history does not lose the operator's
// resolution. A decision that cannot be read is reported.
func addIssueDecisions(decisionsDir, issue string, add func(render.Question)) {
	entries, err := os.ReadDir(decisionsDir)
	if err != nil {
		if !os.IsNotExist(err) {
			add(render.Question{Issue: issue, Record: decisionsDir, Status: "unreadable", Error: err.Error()})
		}
		return
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		path := filepath.Join(decisionsDir, entry.Name())
		raw, err := os.ReadFile(path)
		if err != nil {
			status := "unreadable"
			if os.IsNotExist(err) {
				status = "unknown"
			}
			add(render.Question{Issue: issue, Record: path, Status: status, Error: err.Error()})
			continue
		}
		record, err := decodeHumanDecision(raw)
		if err != nil {
			add(render.Question{Issue: issue, Record: path, Status: "unreadable", Error: err.Error()})
			continue
		}
		row := render.Question{
			Issue: issue, CorrelationID: record.CorrelationID,
			Ticket: decisionTicket(path), At: record.DecidedAt,
			Question: record.Question, Decision: record.Decision,
			Answer: record.Answer, Outcome: record.Outcome,
			AuthorizedBy: record.AuthorizedBy, Reason: record.Reason,
			DecidedAt: record.DecidedAt, Record: path,
			ResponseRecord: path, DecisionFile: path,
		}
		if strings.TrimSpace(record.Issue) != "" {
			row.Issue = record.Issue
		}
		if strings.TrimSpace(record.CorrelationID) == "" {
			// A bare decision ticket is the answer to a route disposition, not a
			// question, but it is still an escalation this history must show.
			row.Kind = "decision"
			row.Status = "resolved"
			row.Actor = actorForAuthority(record.AuthorizedBy, "human")
			add(row)
			continue
		}
		decision, err := records.DecodeDecision(raw)
		if err != nil {
			add(render.Question{Issue: row.Issue, Record: path, Status: "unreadable", Error: err.Error()})
			continue
		}
		row.CorrelationID = decision.CorrelationID
		row.Question = decision.Question
		row.Decision = decision.Decision
		row.Answer = decision.Answer
		row.Outcome = decision.Outcome
		row.AuthorizedBy = decision.AuthorizedBy
		row.Actor = actorForAuthority(decision.AuthorizedBy, "human")
		row.Reason = decision.Reason
		row.DecidedAt = decision.DecidedAt
		row.At = decision.DecidedAt
		if strings.TrimSpace(decision.Issue) != "" {
			row.Issue = decision.Issue
		}
		add(row)
	}
}

// decisionTicket reads the ticket number Eland puts in the decision filename:
// ticket-<number>-<hash>.json. A name that does not carry one leaves the ticket
// unrecorded rather than guessing.
func decisionTicket(path string) uint64 {
	base := filepath.Base(path)
	if !strings.HasPrefix(base, "ticket-") {
		return 0
	}
	rest := strings.TrimPrefix(base, "ticket-")
	numberText := rest
	if dash := strings.IndexByte(rest, '-'); dash >= 0 {
		numberText = rest[:dash]
	}
	number, err := strconv.ParseUint(numberText, 10, 64)
	if err != nil {
		return 0
	}
	return number
}

// addRunQuestions reads one run's step records. The run is the queue row's run
// for the current list; the history walk calls it for every archived run too.
func addRunQuestions(runDir, issue, key string, base render.Question, lenient bool, add func(render.Question)) {
	if _, err := os.Stat(filepath.Join(runDir, "steps")); err != nil {
		if !os.IsNotExist(err) {
			question := base
			question.Record = runDir
			question.Status = "unreadable"
			question.Error = err.Error()
			add(question)
		}
		return
	}
	// A step directory is interesting only when it wrote a question, a response
	// or an arbiter record. Glob those files rather than reading every step in
	// the run: a run can carry dozens of agent steps with no question at all.
	stepDirs := map[string]bool{}
	for _, name := range []string{"question.json", "query.response.json", "escalation.json"} {
		paths, _ := filepath.Glob(filepath.Join(runDir, "steps", "*", name))
		for _, path := range paths {
			stepDirs[filepath.Dir(path)] = true
		}
	}
	arbiterPaths, _ := filepath.Glob(filepath.Join(runDir, "steps", "*", "arbiter", "*", "decision.json"))
	for _, path := range arbiterPaths {
		// .../steps/<step>/arbiter/<id>/decision.json
		stepDirs[filepath.Dir(filepath.Dir(filepath.Dir(path)))] = true
	}
	// An arbiter directory with no decision yet is a question still in progress.
	arbiterDirs, _ := filepath.Glob(filepath.Join(runDir, "steps", "*", "arbiter"))
	for _, path := range arbiterDirs {
		stepDirs[filepath.Dir(path)] = true
	}
	for stepDir := range stepDirs {
		stepBase := base
		stepBase.Step = filepath.Base(stepDir)
		stepBase.RunDir = runDir
		stepBase.StepDir = stepDir
		stepBase.LaunchFile = filepath.Join(stepDir, "launch.json")
		stepEntryName := filepath.Base(stepDir)

		questionPath := filepath.Join(stepDir, "question.json")
		if raw, err := os.ReadFile(questionPath); err == nil {
			if question, text, err := decodeQuestionRecord(raw, lenient); err != nil {
				bad := stepBase
				bad.Record = questionPath
				bad.Status = "unreadable"
				bad.Error = err.Error()
				add(bad)
			} else {
				row := stepBase
				row.CorrelationID = question.CorrelationID
				row.At = question.At
				if strings.TrimSpace(question.Step) != "" {
					row.Step = question.Step
				}
				if text == "" {
					text = question.Text()
				}
				row.Question = text
				row.QuestionRecord = questionPath
				row.Record = questionPath
				row.Status = "waiting"
				row.Actor = "arbiter"
				add(row)
			}
		} else if !os.IsNotExist(err) {
			bad := stepBase
			bad.Record = questionPath
			bad.Status = "unreadable"
			bad.Error = err.Error()
			add(bad)
		}

		responsePath := filepath.Join(stepDir, "query.response.json")
		if raw, err := os.ReadFile(responsePath); err == nil {
			if response, text, err := decodeQueryResponseRecord(raw, lenient); err != nil {
				bad := stepBase
				bad.Record = responsePath
				bad.ResponseRecord = responsePath
				bad.Status = "unreadable"
				bad.Error = err.Error()
				add(bad)
			} else {
				row := stepBase
				row.CorrelationID = response.CorrelationID
				if text == "" {
					text = records.QuestionText(response.Request)
				}
				if strings.TrimSpace(response.Step) != "" {
					row.Step = response.Step
				}
				row.Question = text
				row.Decision = response.Response.Decision
				row.Answer = response.Response.Answer
				row.Artifacts = response.Response.Artifacts
				row.Reason = response.Response.Reason
				row.Owner = response.Response.Owner
				row.DecidedAt = response.At
				row.ResponseRecord = responsePath
				row.Actor = "arbiter"
				add(row)
			}
		} else if !os.IsNotExist(err) {
			bad := stepBase
			bad.Record = responsePath
			bad.Status = "unreadable"
			bad.Error = err.Error()
			add(bad)
		}

		escalationPath := filepath.Join(stepDir, "escalation.json")
		if raw, err := os.ReadFile(escalationPath); err == nil {
			if escalation, err := records.DecodeEscalation(raw); err != nil {
				bad := stepBase
				bad.Record = escalationPath
				bad.Status = "unreadable"
				bad.Error = err.Error()
				add(bad)
			} else {
				row := stepBase
				row.CorrelationID = escalation.CorrelationID
				row.At = escalation.At
				row.Question = escalation.Question
				row.Decision = escalation.Decision
				row.Reason = escalation.Reason
				row.Owner = escalation.Owner
				row.Record = escalationPath
				row.DecisionRef = escalationPath
				add(row)
			}
		} else if !os.IsNotExist(err) {
			bad := stepBase
			bad.Record = escalationPath
			bad.Status = "unreadable"
			bad.Error = err.Error()
			add(bad)
		}

		arbiter, err := readArbiterRecords(runDir, stepEntryName)
		if err != nil {
			bad := stepBase
			bad.Record = filepath.Join(stepDir, "arbiter")
			bad.Status = "unreadable"
			bad.Error = err.Error()
			add(bad)
			continue
		}
		for _, record := range arbiter {
			if record.inFlight != "" {
				row := stepBase
				row.CorrelationID = record.inFlight
				row.Record = filepath.Join(stepDir, "arbiter", record.inFlight)
				row.Status = "waiting"
				row.Actor = "arbiter"
				if strings.Contains(record.inFlight, "unreadable") {
					row.Status = "unreadable"
					row.Actor = ""
					row.Error = record.inFlight
				}
				add(row)
				continue
			}
			decision := record.decision
			row := stepBase
			row.CorrelationID = decision.QuestionID
			row.At = decision.At
			row.Question = arbiterPromptQuestion(filepath.Join(stepDir, "arbiter", decision.QuestionID, "prompt.txt"))
			row.Decision = decision.Decision
			row.Answer = decision.Answer
			row.Artifacts = decision.Artifacts
			row.Reason = decision.Reason
			row.Owner = decision.Owner
			row.DecidedAt = decision.At
			row.Record = record.path
			row.ResponseRecord = record.path
			row.Actor = "arbiter"
			add(row)
		}
	}
}

// hasCorrelation reports whether a record carries the versioned contract's
// correlationId. A record without one predates the correlation and is read by
// the history walk with the legacy decoder; a record with one is held to the
// strict decoder, because an unknown field there is a version the reader does
// not understand, not an older shape.
func hasCorrelation(raw []byte) bool {
	var header struct {
		CorrelationID string `json:"correlationId"`
	}
	return json.Unmarshal(raw, &header) == nil && strings.TrimSpace(header.CorrelationID) != ""
}

// decodeQuestionRecord reads one question record. The current list uses the
// strict decoder. The history walk also reads legacy records, which carry the
// question and step but no correlationId (and can carry fields a later writer
// added); those are parsed for what they say, never repaired.
func decodeQuestionRecord(raw []byte, lenient bool) (records.QuestionRecord, string, error) {
	if !lenient || hasCorrelation(raw) {
		question, err := records.DecodeQuestion(raw)
		return question, "", err
	}
	var legacy struct {
		Version  int             `json:"version"`
		At       string          `json:"at,omitempty"`
		Step     string          `json:"step,omitempty"`
		Question json.RawMessage `json:"question"`
	}
	if err := json.Unmarshal(raw, &legacy); err != nil {
		return records.QuestionRecord{}, "", err
	}
	if legacy.Version != 1 {
		return records.QuestionRecord{}, "", fmt.Errorf("question version %d is not 1", legacy.Version)
	}
	if value := strings.TrimSpace(legacy.At); value != "" {
		if _, err := time.Parse(time.RFC3339, value); err != nil {
			return records.QuestionRecord{}, "", fmt.Errorf("question at %q is not RFC3339: %v", legacy.At, err)
		}
	}
	text := records.QuestionText(legacy.Question)
	if strings.TrimSpace(text) == "" {
		return records.QuestionRecord{}, "", fmt.Errorf("question is absent")
	}
	return records.QuestionRecord{
		Version: legacy.Version, At: legacy.At, Step: legacy.Step, Question: legacy.Question,
	}, text, nil
}

// decodeQueryResponseRecord reads one arbiter response. The legacy shape names
// the model and has no correlationId; the response body is the same, so the
// history walk reads it without inventing a decision the record did not state.
func decodeQueryResponseRecord(raw []byte, lenient bool) (records.QueryResponse, string, error) {
	if !lenient || hasCorrelation(raw) {
		response, err := records.DecodeQueryResponse(raw)
		return response, "", err
	}
	var legacy struct {
		Version  int             `json:"version"`
		At       string          `json:"at,omitempty"`
		Step     string          `json:"step,omitempty"`
		Request  json.RawMessage `json:"request"`
		Response struct {
			Decision  string   `json:"decision"`
			Answer    string   `json:"answer,omitempty"`
			Artifacts []string `json:"artifacts,omitempty"`
			Reason    string   `json:"reason,omitempty"`
			Owner     string   `json:"owner,omitempty"`
		} `json:"response"`
	}
	if err := json.Unmarshal(raw, &legacy); err != nil {
		return records.QueryResponse{}, "", err
	}
	if legacy.Version != 1 {
		return records.QueryResponse{}, "", fmt.Errorf("query response version %d is not 1", legacy.Version)
	}
	if value := strings.TrimSpace(legacy.At); value != "" {
		if _, err := time.Parse(time.RFC3339, value); err != nil {
			return records.QueryResponse{}, "", fmt.Errorf("query response at %q is not RFC3339: %v", legacy.At, err)
		}
	}
	switch legacy.Response.Decision {
	case "answer", "escalate", "stop":
	default:
		return records.QueryResponse{}, "", fmt.Errorf("query response decision %q is not answer, escalate or stop", legacy.Response.Decision)
	}
	response := records.QueryResponse{
		Version: legacy.Version, At: legacy.At, Step: legacy.Step, Request: legacy.Request,
	}
	response.Response.Decision = legacy.Response.Decision
	response.Response.Answer = legacy.Response.Answer
	response.Response.Artifacts = legacy.Response.Artifacts
	response.Response.Reason = legacy.Response.Reason
	response.Response.Owner = legacy.Response.Owner
	return response, records.QuestionText(legacy.Request), nil
}

// arbiterPromptQuestion reads the question Hartebeest rendered into an
// arbiter's prompt. The decision record names the answer but not the question;
// the prompt is the writer's only copy of what was asked. A prompt without the
// question block returns "", never a guess.
func arbiterPromptQuestion(path string) string {
	raw, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	text := string(raw)
	const marker = "## The question"
	start := strings.Index(text, marker)
	if start < 0 {
		return ""
	}
	text = text[start+len(marker):]
	open := strings.Index(text, "```json")
	if open < 0 {
		return ""
	}
	text = text[open+len("```json"):]
	if close := strings.Index(text, "```"); close >= 0 {
		text = text[:close]
	}
	var request struct {
		Questions []struct {
			Question string `json:"question"`
		} `json:"questions"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(text)), &request); err != nil {
		return ""
	}
	parts := []string{}
	for _, question := range request.Questions {
		if value := strings.TrimSpace(question.Question); value != "" {
			parts = append(parts, value)
		}
	}
	return strings.Join(parts, " ")
}

// cleanAbsolute reports whether a writer-supplied path is absolute and already
// clean. A relative path would be resolved against the reader's working
// directory, which is not the tree the writer recorded.
func cleanAbsolute(path string) bool {
	return filepath.IsAbs(path) && filepath.Clean(path) == path
}

// questionKey is the correlation when one is recorded. A legacy step record has
// no correlation, so its run and step are the identity its question and
// response records share. A record with neither falls back to its path; that
// keeps two bare decisions in one run from merging into one row.
func questionKey(question render.Question) string {
	if question.CorrelationID != "" {
		return question.Issue + "\x00" + question.CorrelationID
	}
	if question.RunDir != "" && question.Step != "" {
		return question.Issue + "\x00run\x00" + question.RunDir + "\x00" + question.Step
	}
	if question.Record != "" {
		return question.Issue + "\x00" + question.Record
	}
	return question.Issue + "\x00" + question.Step + "\x00" + question.At + "\x00" + question.Question
}

// mergeQuestion fills the fields the queue row could not record and keeps the
// queue's ticket, open state and answerability.
func mergeQuestion(target *render.Question, source render.Question) {
	if target.Key == "" {
		target.Key = source.Key
	}
	if target.Issue == "" {
		target.Issue = source.Issue
	}
	if target.Ticket == 0 {
		target.Ticket = source.Ticket
	}
	if target.Step == "" {
		target.Step = source.Step
	}
	if target.State == "" {
		target.State = source.State
	}
	if target.CorrelationID == "" {
		target.CorrelationID = source.CorrelationID
	}
	if target.At == "" {
		target.At = source.At
	}
	if target.Owner == "" {
		target.Owner = source.Owner
	}
	if target.Actor == "" {
		target.Actor = source.Actor
	}
	if target.Question == "" {
		target.Question = source.Question
	}
	if target.Finding == "" {
		target.Finding = source.Finding
	}
	if target.Decision == "" {
		target.Decision = source.Decision
	}
	if target.Answer == "" {
		target.Answer = source.Answer
	}
	if target.Outcome == "" {
		target.Outcome = source.Outcome
	}
	if len(target.Artifacts) == 0 {
		target.Artifacts = source.Artifacts
	}
	if target.Reason == "" {
		target.Reason = source.Reason
	}
	if target.AuthorizedBy == "" {
		target.AuthorizedBy = source.AuthorizedBy
	}
	if target.DecidedAt == "" {
		target.DecidedAt = source.DecidedAt
	}
	if target.Record == "" {
		target.Record = source.Record
	}
	if target.QuestionRecord == "" {
		target.QuestionRecord = source.QuestionRecord
	}
	if target.ResponseRecord == "" {
		target.ResponseRecord = source.ResponseRecord
	}
	if target.RunDir == "" {
		target.RunDir = source.RunDir
	}
	if target.StepDir == "" {
		target.StepDir = source.StepDir
	}
	if target.LaunchFile == "" {
		target.LaunchFile = source.LaunchFile
	}
	if target.DecisionRef == "" {
		target.DecisionRef = source.DecisionRef
	}
	if target.DecisionFile == "" {
		target.DecisionFile = source.DecisionFile
	}
	if target.Error == "" {
		target.Error = source.Error
	}
	target.Open = target.Open || source.Open
	target.Answerable = target.Answerable || source.Answerable
}

// actorForAuthority maps a recorded authority to the list's actor column.
func actorForAuthority(value, fallback string) string {
	value = strings.TrimSpace(value)
	switch {
	case strings.HasPrefix(value, "human:"):
		return "human"
	case strings.HasPrefix(value, "policy:"):
		return "policy"
	}
	return fallback
}

// decisionResolved reports whether a recorded decision answers or disposes the
// question rather than leaving it for a human.
func decisionResolved(decision string) bool {
	switch decision {
	case "answer", "revise", "repair", "disposition", "authorize", "accept", "cut", "abandon":
		return true
	}
	return false
}

// finishQuestion derives the status and actor from the recorded fields. OPEN is
// reserved for a live queue suspension a human must address; historical
// escalate/stop/unavailable records are unresolved, not OPEN.
func finishQuestion(question *render.Question) {
	if question.Kind == "" {
		question.Kind = "question"
	}
	if question.Status == "unreadable" || question.Status == "unknown" {
		question.Actor = ""
		question.Open = false
		question.Answerable = false
		return
	}
	switch {
	case question.Answer != "" || decisionResolved(question.Decision):
		question.Status = "resolved"
		question.Open = false
		if question.Actor == "" {
			fallback := "arbiter"
			if question.Kind == "decision" {
				fallback = "human"
			}
			question.Actor = actorForAuthority(question.AuthorizedBy, fallback)
		}
	case question.Open:
		question.Status = "OPEN"
		question.Actor = "human"
	case question.Decision == "escalate" || question.Decision == "stop" || question.Decision == "unavailable":
		question.Status = "unresolved"
		question.Actor = ""
	case question.Error != "" && question.Question == "":
		question.Status = "unreadable"
		question.Actor = ""
	case question.Question != "" || question.Status == "waiting" || question.Status == "asked" || question.Status == "arbiter":
		question.Status = "waiting"
		if question.Actor == "" {
			question.Actor = "arbiter"
		}
	default:
		question.Status = "unknown"
		question.Actor = ""
	}
	if question.Kind == "decision" {
		question.Answerable = false
	}
	if question.Status != "OPEN" || question.CorrelationID == "" || question.DecisionRef == "" {
		question.Answerable = false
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
