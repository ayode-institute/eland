// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package eland

import (
	"debug/buildinfo"
	"path/filepath"
	"strings"
)

// RuntimeVersions is the resolved executable identity of the three tools one
// Hartebeest route actually runs. A missing member means this writer could not
// resolve it (for example a wrapper script whose process had not yet exec'd),
// never a guessed version.
type RuntimeVersions struct {
	Hartebeest   string `json:"hartebeest,omitempty"`
	Blesbok      string `json:"blesbok,omitempty"`
	Klipspringer string `json:"klipspringer,omitempty"`
}

// Empty reports whether no binary version was resolved.
func (v RuntimeVersions) Empty() bool {
	return strings.TrimSpace(v.Hartebeest) == "" &&
		strings.TrimSpace(v.Blesbok) == "" &&
		strings.TrimSpace(v.Klipspringer) == ""
}

// Display names the resolved versions compactly for text rendering.
func (v RuntimeVersions) Display() string {
	parts := make([]string, 0, 3)
	for _, item := range []struct{ name, value string }{
		{"hartebeest", v.Hartebeest}, {"blesbok", v.Blesbok}, {"klipspringer", v.Klipspringer},
	} {
		if strings.TrimSpace(item.value) != "" {
			parts = append(parts, item.name+" "+strings.TrimSpace(item.value))
		}
	}
	return strings.Join(parts, ", ")
}

func cloneRuntimeVersions(v *RuntimeVersions) *RuntimeVersions {
	if v == nil || v.Empty() {
		return nil
	}
	copy := *v
	return &copy
}

func sameRuntimeVersions(left, right *RuntimeVersions) bool {
	if left == nil || right == nil {
		return left == nil && right == nil
	}
	return left.Hartebeest == right.Hartebeest &&
		left.Blesbok == right.Blesbok &&
		left.Klipspringer == right.Klipspringer
}

// RuntimeMigration records the authorised runtime migration that requeued a
// ticket, including the version set the ticket had before the relaunch.
type RuntimeMigration struct {
	AuthorizedBy string           `json:"authorizedBy"`
	Reason       string           `json:"reason"`
	At           string           `json:"at"`
	From         *RuntimeVersions `json:"from,omitempty"`
}

// binaryModuleVersion resolves the module version embedded in a Go binary via
// debug/buildinfo. A script, a missing binary or a devel build yields "".
func binaryModuleVersion(path string) string {
	path = strings.TrimSpace(path)
	if path == "" {
		return ""
	}
	info, err := buildinfo.ReadFile(path)
	if err != nil {
		return ""
	}
	version := strings.TrimSpace(info.Main.Version)
	if version == "" {
		return ""
	}
	return version
}

// runtimeVersionsFromArgs reads the resolved binary paths from a Hartebeest
// command line (the launcher wrapper execs into the real Hartebeest binary and
// passes --blesbok and --klipspringer through to step launches).
func runtimeVersionsFromArgs(args []string, lookup func(string) string) RuntimeVersions {
	if lookup == nil {
		lookup = binaryModuleVersion
	}
	var versions RuntimeVersions
	if path := hartebeestProgramPath(args); path != "" {
		versions.Hartebeest = lookup(path)
	}
	if path := flagValue(args, "--blesbok"); path != "" {
		versions.Blesbok = lookup(path)
	}
	if path := flagValue(args, "--klipspringer"); path != "" {
		versions.Klipspringer = lookup(path)
	}
	return versions
}

func hartebeestProgramPath(args []string) string {
	for _, arg := range args {
		if strings.Contains(strings.ToLower(filepath.Base(arg)), "hartebeest") {
			return arg
		}
	}
	return ""
}
