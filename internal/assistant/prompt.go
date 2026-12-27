// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package assistant

import (
	"fmt"
	"strings"
)

// BuildPrompt is the per-question task. The role document carries the standing
// behaviour; this document carries the question and the response contract.
func BuildPrompt(target Target) string {
	var builder strings.Builder
	builder.WriteString("You are the operator's AI Assistant. A route step asked a question and the route is suspended waiting for a human decision.\n")
	builder.WriteString("Your job is to understand the question from the recorded evidence, explain the real choice, and propose concrete options the operator can submit as the answer. You do not submit anything and you do not have the owner's authority.\n\n")
	fmt.Fprintf(&builder, "Issue: %s\n", target.Issue)
	if target.Ticket > 0 {
		fmt.Fprintf(&builder, "Ticket: %d\n", target.Ticket)
	}
	if target.Step != "" {
		fmt.Fprintf(&builder, "Step: %s\n", target.Step)
	}
	if target.State != "" {
		fmt.Fprintf(&builder, "State: %s\n", target.State)
	}
	if target.CorrelationID != "" {
		fmt.Fprintf(&builder, "Correlation: %s\n", target.CorrelationID)
	}
	if target.QuestionRecord != "" {
		fmt.Fprintf(&builder, "Question record: %s\n", target.QuestionRecord)
	}
	if target.DecisionRef != "" {
		fmt.Fprintf(&builder, "Escalation record: %s\n", target.DecisionRef)
	}
	if target.ResponseRecord != "" {
		fmt.Fprintf(&builder, "Response record: %s\n", target.ResponseRecord)
	}
	builder.WriteString("\nThe question, as recorded:\n\n")
	builder.WriteString(target.Question)
	builder.WriteString("\n\n")
	if target.Finding != "" {
		builder.WriteString("Recorded finding:\n\n")
		builder.WriteString(target.Finding)
		builder.WriteString("\n\n")
	}
	builder.WriteString("Answer with exactly one JSON object and no surrounding prose:\n")
	builder.WriteString("{\"message\":\"your explanation and the trade-offs\",\"options\":[{\"label\":\"short option name\",\"answer\":\"the exact text to submit as the route answer\",\"rationale\":\"why this option is appropriate\"}]}\n\n")
	builder.WriteString("Rules:\n")
	builder.WriteString("- The `answer` field is submitted verbatim to the requesting instance; make it a complete, self-contained answer.\n")
	builder.WriteString("- Propose at most nine options. If the evidence does not support a responsible choice, say so in `message` and return no options rather than guessing.\n")
	builder.WriteString("- Read the records and the project as needed. Do not write, edit, delete, run commands, or use MCP tools to change anything; this is an advisory conversation.\n")
	builder.WriteString("- Do not ask the route's question tool. If the operator needs more evidence, explain what is missing in `message`.\n")
	return builder.String()
}
