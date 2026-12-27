// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package assistant

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Request is the requesting Klipspringer instance's launch context.
type Request struct {
	LaunchFile       string
	ProjectDirectory string
	Config           string
	Report           string
	Options          map[string]json.RawMessage
}

// LoadRequest reads the launch envelope the requesting step wrote. It copies
// only options, never the requesting instance's state or ready path.
func LoadRequest(target Target) (Request, error) {
	launchPath := strings.TrimSpace(target.LaunchFile)
	if launchPath == "" && target.StepDir != "" {
		launchPath = filepath.Join(target.StepDir, "launch.json")
	}
	if !cleanAbsolute(launchPath) {
		return Request{}, fmt.Errorf("%w: requesting launch %q is not a clean absolute path", ErrConfig, launchPath)
	}
	raw, err := os.ReadFile(launchPath)
	if err != nil {
		return Request{}, fmt.Errorf("%w: requesting launch %s: %v", ErrConfig, launchPath, err)
	}
	var envelope struct {
		Version int                        `json:"version"`
		Options map[string]json.RawMessage `json:"options"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return Request{}, fmt.Errorf("%w: requesting launch %s is not JSON: %v", ErrConfig, launchPath, err)
	}
	if envelope.Version != 1 {
		return Request{}, fmt.Errorf("%w: requesting launch %s has version %d, not 1", ErrConfig, launchPath, envelope.Version)
	}
	request := Request{LaunchFile: launchPath, Options: envelope.Options}
	request.Config, err = request.stringOption("config")
	if err != nil {
		return Request{}, err
	}
	request.Report, err = request.stringOption("report")
	if err != nil {
		return Request{}, err
	}
	request.ProjectDirectory, err = request.stringOption("projectDirectory")
	if err != nil {
		return Request{}, err
	}
	if request.ProjectDirectory == "" {
		request.ProjectDirectory, err = request.stringOption("cwd")
		if err != nil {
			return Request{}, err
		}
	}
	if request.ProjectDirectory == "" {
		return Request{}, fmt.Errorf("%w: requesting launch %s names no projectDirectory or cwd", ErrConfig, launchPath)
	}
	if !cleanAbsolute(request.ProjectDirectory) {
		return Request{}, fmt.Errorf("%w: requesting project directory %q is not a clean absolute path", ErrConfig, request.ProjectDirectory)
	}
	for _, name := range []string{"config", "report", "sassaby-root", "storage-root", "registry-leaf", "permissions", "mcp-worktree", "mcp-config", "tmpdir-root"} {
		value, err := request.stringOption(name)
		if err != nil {
			return Request{}, err
		}
		if value != "" && !cleanAbsolute(value) {
			return Request{}, fmt.Errorf("%w: requesting launch %s option %s=%q is not a clean absolute path", ErrConfig, launchPath, name, value)
		}
	}
	if issue, _ := request.stringOption("issue-ref"); strings.TrimSpace(issue) != "" && issue != target.Issue {
		return Request{}, fmt.Errorf("%w: requesting launch names issue %q, not the question's %q", ErrConfig, issue, target.Issue)
	}
	if leaf, _ := request.stringOption("registry-leaf"); leaf == "" {
		return Request{}, fmt.Errorf("%w: requesting launch %s names no registry-leaf", ErrConfig, launchPath)
	}
	return request, nil
}

// BuildOptions creates the assistant's Klipspringer options. The access inputs
// come from the requesting launch; runtime state and prompt paths are new.
func (r Request) BuildOptions(config Config, target Target, assistantDir, instructionsPath, promptPath string) (map[string]any, error) {
	options := map[string]any{}
	copyString := func(name string) error {
		value, err := r.stringOption(name)
		if err != nil {
			return err
		}
		if value != "" {
			options[name] = value
		}
		return nil
	}
	for _, name := range []string{
		"sassaby-root", "storage-root", "registry-leaf", "issue-ref", "tmpdir-root",
		"permissions", "mcp-worktree", "mcp-config", "opencode", "blesbok", "provider-id",
	} {
		if err := copyString(name); err != nil {
			return nil, err
		}
	}
	if r.ProjectDirectory != "" {
		options["projectDirectory"] = r.ProjectDirectory
	}
	if env, err := r.stringsOption("child-environment"); err != nil {
		return nil, err
	} else if len(env) > 0 {
		options["child-environment"] = env
	}
	if capture, err := r.stringsOption("capture-root"); err != nil {
		return nil, err
	} else if len(capture) > 0 {
		options["capture-root"] = capture
	}

	configPath, reportPath := r.Config, r.Report
	if config.Assistant.Agents != "" {
		configPath, reportPath = config.Assistant.Agents, config.Assistant.Report
	}
	if configPath == "" || reportPath == "" {
		return nil, fmt.Errorf("%w: no assistant routing document and validation report are available", ErrConfig)
	}
	if _, err := ValidateRouting(configPath, config.Assistant.Role, config.Assistant.Model, config.Assistant.Effort); err != nil {
		return nil, err
	}
	if err := ValidateReport(reportPath); err != nil {
		return nil, err
	}
	options["config"] = configPath
	options["report"] = reportPath
	options["instructions"] = instructionsPath
	options["state-root"] = filepath.Join(assistantDir, "klipspringer")
	options["state-dir"] = filepath.Join(assistantDir, "state")
	options["log-dir"] = filepath.Join(assistantDir, "telemetry")
	options["ready-file"] = filepath.Join(assistantDir, "ready.json")
	options["prompt-file"] = promptPath
	options["step"] = assistantStep(target)
	options["parent-pid"] = os.Getpid()
	options["agent-observer"] = true
	return options, nil
}

func (r Request) stringOption(name string) (string, error) {
	raw, ok := r.Options[name]
	if !ok || len(raw) == 0 {
		return "", nil
	}
	var value string
	if err := json.Unmarshal(raw, &value); err != nil {
		return "", fmt.Errorf("%w: requesting launch option %s is not a string", ErrConfig, name)
	}
	return strings.TrimSpace(value), nil
}

func (r Request) stringsOption(name string) ([]string, error) {
	raw, ok := r.Options[name]
	if !ok || len(raw) == 0 {
		return nil, nil
	}
	var values []string
	if err := json.Unmarshal(raw, &values); err != nil {
		return nil, fmt.Errorf("%w: requesting launch option %s is not a string array", ErrConfig, name)
	}
	return values, nil
}

func assistantStep(target Target) string {
	base := "oribi-assistant"
	if target.Ticket > 0 {
		base += fmt.Sprintf("-%d", target.Ticket)
	}
	suffix := strings.TrimSpace(target.CorrelationID)
	if suffix == "" {
		suffix = strings.TrimSpace(target.Step)
	}
	if suffix != "" {
		var clean strings.Builder
		for _, character := range suffix {
			switch {
			case character >= 'a' && character <= 'z', character >= 'A' && character <= 'Z', character >= '0' && character <= '9', character == '-':
				clean.WriteRune(character)
			}
		}
		if cleaned := clean.String(); cleaned != "" {
			if len(cleaned) > 40 {
				cleaned = cleaned[:40]
			}
			base += "-" + cleaned
		}
	}
	return base
}
