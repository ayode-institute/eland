// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package eland

import (
	"fmt"
	"strings"
	"time"

	"github.com/ayode-institute/eland/internal/assistant"
)

// renderInstances is the human-readable text an MCP client displays. The same
// data is in structuredContent, but a client that renders only content must
// still see the issue, step, both pids and the health facts.
func renderInstances(instances []InstanceState) string {
	if len(instances) == 0 {
		return "No running Klipspringer instances."
	}
	var out strings.Builder
	for index, instance := range instances {
		if index > 0 {
			out.WriteString("\n")
		}
		fmt.Fprintf(&out, "issue: %s\n", valueOr(instance.Issue, "unknown"))
		fmt.Fprintf(&out, "step: %s\n", valueOr(instance.Step, "unknown"))
		fmt.Fprintf(&out, "agent: %s\n", valueOr(instance.Agent, "unknown"))
		fmt.Fprintf(&out, "instance: %s\n", valueOr(instance.Instance, "unknown"))
		verdict := valueOr(instance.Verdict, "unknown")
		if instance.State != "" {
			verdict += " (" + instance.State + ")"
		}
		fmt.Fprintf(&out, "verdict: %s\n", verdict)
		klipspringerPID := instance.SupervisorPID
		if klipspringerPID == 0 {
			klipspringerPID = instance.TargetPID
		}
		fmt.Fprintf(&out, "klipspringer: pid %d\n", klipspringerPID)
		fmt.Fprintf(&out, "opencode: pid %d", instance.TargetPID)
		if instance.SessionID != "" {
			fmt.Fprintf(&out, " (session %s)", instance.SessionID)
		}
		out.WriteString("\n")
		fmt.Fprintf(&out, "idle: %s\n", durationText(time.Duration(instance.IdleMs)*time.Millisecond))
		if instance.Paused {
			out.WriteString("paused: true\n")
		}
		if instance.ControlState != "" {
			fmt.Fprintf(&out, "control: %s", instance.ControlState)
			if len(instance.ControlPendingOn) > 0 {
				fmt.Fprintf(&out, " (%s)", strings.Join(instance.ControlPendingOn, ", "))
			}
			out.WriteString("\n")
		}
		if instance.RouteState != "" {
			fmt.Fprintf(&out, "route: %s", instance.RouteState)
			if instance.RouteOutcome != "" {
				fmt.Fprintf(&out, " (%s)", instance.RouteOutcome)
			}
			out.WriteString("\n")
		}
		if instance.StatusError != "" {
			fmt.Fprintf(&out, "status error: %s\n", instance.StatusError)
		}
		if instance.StateSource != "" || instance.StateDir != "" {
			source := valueOr(instance.StateSource, "unknown")
			if instance.StateDir != "" {
				fmt.Fprintf(&out, "state: %s (%s)\n", source, instance.StateDir)
			} else {
				fmt.Fprintf(&out, "state: %s\n", source)
			}
		}
		if instance.LastProgress != "" {
			fmt.Fprintf(&out, "last progress: %s\n", instance.LastProgress)
		}
		if instance.Model != nil {
			model := instance.Model.Provider + "/" + instance.Model.Model
			if instance.Model.Effort != "" {
				model += " (" + instance.Model.Effort + ")"
			}
			fmt.Fprintf(&out, "model: %s\n", model)
		}
		if instance.LastAction != "" {
			fmt.Fprintf(&out, "last action: %s", instance.LastAction)
			if instance.LastActionAt != "" {
				fmt.Fprintf(&out, " at %s", instance.LastActionAt)
			}
			out.WriteString("\n")
			if instance.LastMessage != "" {
				fmt.Fprintf(&out, "  %s\n", instance.LastMessage)
			}
		}
		if instance.ReadyFile != "" {
			fmt.Fprintf(&out, "ready: %s\n", instance.ReadyFile)
		}
	}
	return strings.TrimRight(out.String(), "\n")
}

func renderHartebeest(runs []HartebeestRun) string {
	if len(runs) == 0 {
		return "No managed Hartebeest runs."
	}
	var out strings.Builder
	for index, run := range runs {
		if index > 0 {
			out.WriteString("\n")
		}
		if run.Run != "" {
			fmt.Fprintf(&out, "run: %s\n", run.Run)
		}
		if run.Route != "" {
			fmt.Fprintf(&out, "route: %s\n", run.Route)
		}
		fmt.Fprintf(&out, "mode: %s; pid: %d; status: %s\n", run.Mode, run.PID, run.Status)
		if run.Adopted {
			out.WriteString("adopted: yes\n")
		}
		if run.State != "" || run.Step != "" || run.Agent != "" || run.Outcome != "" {
			fmt.Fprintf(&out, "state: %s; step: %s; agent: %s; outcome: %s\n",
				valueOr(run.State, "-"), valueOr(run.Step, "-"),
				valueOr(run.Agent, "-"), valueOr(run.Outcome, "-"))
		}
		if run.Issue != "" || run.Leaf != "" {
			fmt.Fprintf(&out, "issue: %s\n", valueOr(run.Issue, "unknown"))
			if run.Leaf != "" {
				fmt.Fprintf(&out, "leaf: %s\n", run.Leaf)
			}
		}
		if run.RuntimeVersions != nil {
			fmt.Fprintf(&out, "runtime: %s\n", run.RuntimeVersions.Display())
		}
		if run.ExitError != "" {
			fmt.Fprintf(&out, "exit error: %s\n", run.ExitError)
		}
		if run.LogPath != "" {
			fmt.Fprintf(&out, "log: %s\n", run.LogPath)
		}
	}
	return strings.TrimRight(out.String(), "\n")
}

func renderState(state StateSnapshot) string {
	var out strings.Builder
	fmt.Fprintf(&out, "Eland %s\n", state.Version)
	fmt.Fprintf(&out, "sassaby root: %s\n", state.SassabyRoot)
	fmt.Fprintf(&out, "storage root: %s\n", valueOr(state.StorageRoot, "(not configured)"))
	fmt.Fprintf(&out, "scan: %s; stale after: %s; wake cooldown: %s\n",
		durationText(time.Duration(state.IntervalMs)*time.Millisecond),
		durationText(time.Duration(state.StaleAfterMs)*time.Millisecond),
		durationText(time.Duration(state.WakeCooldownMs)*time.Millisecond))
	fmt.Fprintf(&out, "started: %s\n", state.StartedAt)
	if state.LastScanAt != "" {
		fmt.Fprintf(&out, "last scan: %s\n", state.LastScanAt)
	}
	if state.LastScanError != "" {
		fmt.Fprintf(&out, "last scan error: %s\n", state.LastScanError)
	}
	fmt.Fprintf(&out, "\nHartebeest runs: %d\n%s\n", len(state.Hartebeest), renderHartebeest(state.Hartebeest))
	if state.LaunchQueue != nil {
		fmt.Fprintf(&out, "\nQueue tickets: %d\n%s\n", len(state.LaunchQueue.Entries), renderLaunchQueue(*state.LaunchQueue))
		if state.LaunchQueue.LastError != "" {
			fmt.Fprintf(&out, "queue error: %s\n", state.LaunchQueue.LastError)
		}
	}
	fmt.Fprintf(&out, "\nKlipspringer instances: %d\n%s", len(state.Instances), renderInstances(state.Instances))
	return out.String()
}

func renderStart(result HartebeestResult) string {
	var out strings.Builder
	fmt.Fprintf(&out, "Started Hartebeest %s (pid %d)\n", result.Mode, result.PID)
	if result.Run != "" {
		fmt.Fprintf(&out, "run: %s\n", result.Run)
	}
	if result.Route != "" {
		fmt.Fprintf(&out, "route: %s\n", result.Route)
	}
	if result.Issue != "" {
		fmt.Fprintf(&out, "issue: %s\n", result.Issue)
	}
	if result.Leaf != "" {
		fmt.Fprintf(&out, "leaf: %s\n", result.Leaf)
	}
	fmt.Fprintf(&out, "log: %s\n", result.LogPath)
	return strings.TrimRight(out.String(), "\n")
}

func renderKlipspringerStops(results []StopResult) string {
	if len(results) == 0 {
		return "No Klipspringer stop results."
	}
	var out strings.Builder
	for _, result := range results {
		fmt.Fprintf(&out, "klipspringer %s pid %d: %s", valueOr(result.Instance, valueOr(result.LiveKey, "unknown")), result.PID, result.Outcome)
		if result.Message != "" {
			fmt.Fprintf(&out, " — %s", result.Message)
		}
		out.WriteString("\n")
	}
	return strings.TrimRight(out.String(), "\n")
}

func renderPauseResults(results []PauseResult) string {
	if len(results) == 0 {
		return "No Klipspringer pause/resume results."
	}
	var out strings.Builder
	for _, result := range results {
		fmt.Fprintf(&out, "klipspringer %s pid %d: %s", valueOr(result.Instance, valueOr(result.LiveKey, "unknown")), result.PID, result.Outcome)
		if result.Message != "" {
			fmt.Fprintf(&out, " — %s", result.Message)
		}
		out.WriteString("\n")
	}
	return strings.TrimRight(out.String(), "\n")
}

func renderHartebeestStops(results []HartebeestStopResult) string {
	if len(results) == 0 {
		return "No Hartebeest stop results."
	}
	var out strings.Builder
	for _, result := range results {
		target := result.Run
		if target == "" {
			target = result.Route
		}
		fmt.Fprintf(&out, "hartebeest %s pid %d: %s", valueOr(target, "unknown"), result.PID, result.Outcome)
		if result.Message != "" {
			fmt.Fprintf(&out, " — %s", result.Message)
		}
		out.WriteString("\n")
	}
	return strings.TrimRight(out.String(), "\n")
}

func durationText(value time.Duration) string {
	if value <= 0 {
		return "0s"
	}
	return value.Round(time.Second).String()
}

func valueOr(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return value
}

// renderLaunchQueue is the human-readable queue list. The structured content is
// the same rows; the text names why each entry is waiting.
func renderLaunchQueue(status LaunchQueueStatus) string {
	if len(status.Entries) == 0 {
		return "No queue tickets."
	}
	var out strings.Builder
	for index, entry := range status.Entries {
		if index > 0 {
			out.WriteString("\n")
		}
		out.WriteString(renderLaunchEntry(entry))
	}
	return strings.TrimRight(out.String(), "\n")
}

func renderLaunchEntry(entry LaunchEntry) string {
	var out strings.Builder
	fmt.Fprintf(&out, "ticket %d: %s", entry.Ticket, valueOr(entry.Status, "unknown"))
	if entry.Position > 0 {
		fmt.Fprintf(&out, " (position %d)", entry.Position)
	}
	if entry.Issue != "" {
		fmt.Fprintf(&out, " — %s", entry.Issue)
	}
	fmt.Fprintf(&out, "\n%s %s", entry.Kind, entry.Path)
	if entry.State != "" {
		fmt.Fprintf(&out, "\nstate: %s (%s)", entry.State, valueOr(entry.StateKind, "unknown"))
	}
	if entry.Status == LaunchStatusSuspended && entry.Suspension != nil {
		suspension := entry.Suspension
		fmt.Fprintf(&out, "\nsuspended: %s", suspension.Reason)
		if suspension.Since != "" {
			fmt.Fprintf(&out, " since %s", suspension.Since)
		}
		if suspension.Question != "" {
			fmt.Fprintf(&out, "\nquestion: %s", suspension.Question)
		}
		if suspension.Finding != "" {
			fmt.Fprintf(&out, "\nfinding: %s", suspension.Finding)
		}
		if suspension.DecisionRef != "" {
			fmt.Fprintf(&out, "\ndecision: %s", suspension.DecisionRef)
		}
		if suspension.Lease != nil {
			if len(suspension.Lease.Pending) > 0 {
				fmt.Fprintf(&out, "\npending lease: %s", strings.Join(suspension.Lease.Pending, ", "))
			}
			if suspension.Lease.HeldBy != "" {
				fmt.Fprintf(&out, "\nheld by: %s", suspension.Lease.HeldBy)
			}
			if suspension.Lease.ExpiresAt != "" {
				fmt.Fprintf(&out, "\nexpires: %s", suspension.Lease.ExpiresAt)
			}
			if suspension.Lease.RetryCount > 0 {
				fmt.Fprintf(&out, "\nretry count: %d", suspension.Lease.RetryCount)
			}
		}
		if suspension.Dependency != nil {
			fmt.Fprintf(&out, "\nparked on: %s", suspension.Dependency.DependsOn)
			fmt.Fprintf(&out, "\nwake when: %s", suspension.Dependency.WakeWhen)
			if suspension.Dependency.MissingProducer {
				reason := valueOr(suspension.Dependency.MissingProducerReason, "no reachable queue ticket or workflow snapshot")
				fmt.Fprintf(&out, "\nmissing producer: %s", reason)
			}
		}
	}
	if entry.Status == LaunchStatusTerminal && entry.Terminal != nil {
		terminal := entry.Terminal
		fmt.Fprintf(&out, "\noutcome: %s", terminal.Outcome)
		fmt.Fprintf(&out, "\ndelivered: %t", terminal.Delivered)
		if terminal.AuthorizedBy != "" {
			fmt.Fprintf(&out, "\nauthorized by: %s", terminal.AuthorizedBy)
		}
		if terminal.Reason != "" {
			fmt.Fprintf(&out, "\nterminal reason: %s", terminal.Reason)
		}
		if terminal.DecidedAt != "" {
			fmt.Fprintf(&out, "\ndecided at: %s", terminal.DecidedAt)
		}
	}
	if entry.PID > 0 {
		fmt.Fprintf(&out, "\npid: %d", entry.PID)
	}
	if entry.RuntimeVersions != nil {
		fmt.Fprintf(&out, "\nruntime: %s", entry.RuntimeVersions.Display())
	}
	if entry.RuntimeMigration != nil {
		fmt.Fprintf(&out, "\nruntime migration: %s at %s", entry.RuntimeMigration.AuthorizedBy, entry.RuntimeMigration.At)
		if entry.RuntimeMigration.Reason != "" {
			fmt.Fprintf(&out, " (%s)", entry.RuntimeMigration.Reason)
		}
		if entry.RuntimeMigration.From != nil {
			fmt.Fprintf(&out, "\nfrom runtime: %s", entry.RuntimeMigration.From.Display())
		}
	}
	if len(entry.RequiredResources) > 0 {
		fmt.Fprintf(&out, "\nresources: %s", strings.Join(entry.RequiredResources, ", "))
	}
	if entry.Author != nil {
		fmt.Fprintf(&out, "\nauthor issue: %s", valueOr(entry.Author.Issue, "unknown"))
		fmt.Fprintf(&out, "\nprompt: %s", entry.Author.PromptFile)
		fmt.Fprintf(&out, "\ncwd: %s", entry.Author.Cwd)
		fmt.Fprintf(&out, "\nconfig: %s", entry.Author.Config)
		fmt.Fprintf(&out, "\nmachine: %s", entry.Author.Machine)
		fmt.Fprintf(&out, "\nstate root: %s", entry.Author.StateRoot)
	}
	if entry.ProviderID != "" {
		fmt.Fprintf(&out, "\nprovider: %s", entry.ProviderID)
	}
	if entry.Report != "" {
		fmt.Fprintf(&out, "\nreport: %s", entry.Report)
	}
	if entry.MaxDuration != "" {
		fmt.Fprintf(&out, "\nmax duration: %s", entry.MaxDuration)
	}
	if entry.DecisionFile != "" {
		fmt.Fprintf(&out, "\ndecision file: %s", entry.DecisionFile)
	}
	if len(entry.Blockers) > 0 {
		fmt.Fprintf(&out, "\nblocked by: %s", strings.Join(entry.Blockers, ", "))
	}
	if entry.DeferredReason != "" {
		fmt.Fprintf(&out, "\ndeferred: %s", entry.DeferredReason)
	}
	if entry.Attempts > 0 {
		fmt.Fprintf(&out, "\nattempts: %d", entry.Attempts)
	}
	if entry.AutoResumeAttempts > 0 {
		fmt.Fprintf(&out, "\nauto-resume attempts: %d", entry.AutoResumeAttempts)
	}
	if entry.Action == autoResumeExhaustedAction {
		fmt.Fprintf(&out, "\nauto-resume: exhausted")
	}
	if entry.LastError != "" {
		fmt.Fprintf(&out, "\nlast error: %s", entry.LastError)
	}
	if entry.RequestedAt != "" {
		fmt.Fprintf(&out, "\nrequested: %s", entry.RequestedAt)
	}
	return out.String()
}

func renderAssistantStatus(status assistant.Status) string {
	if status.Error != "" {
		return fmt.Sprintf("assistant %s (%s): error: %s", status.SessionID, status.State, status.Error)
	}
	if status.Pending != "" {
		return fmt.Sprintf("assistant %s (%s): %s", status.SessionID, status.State, status.Pending)
	}
	if len(status.Messages) == 0 {
		return fmt.Sprintf("assistant %s (%s): no messages", status.SessionID, status.State)
	}
	last := status.Messages[len(status.Messages)-1]
	return fmt.Sprintf("assistant %s (%s): %s: %s", status.SessionID, status.State, last.Role, last.Text)
}
