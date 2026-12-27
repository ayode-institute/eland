// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package view

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"

	"github.com/ayode-institute/eland/internal/view/verify"
)

// VerifyCLI runs the writer-invariant verification formerly provided by
// `oribi verify`. It is Eland's own command because Eland owns the data and the
// registry contract. Exit codes: 0 pass, 1 findings, 2 usage/indeterminate.
func VerifyCLI(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("eland verify", flag.ContinueOnError)
	flags.SetOutput(stderr)
	rootPath := flags.String("sassaby-root", "", "Sassaby registry root (absolute; required)")
	storageRoot := flags.String("storage-root", "", "storage root holding <project>/<issue>/state (absolute; optional)")
	jsonFlag := flags.Bool("json", false, "print a JSON document")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if flags.NArg() != 0 {
		fmt.Fprintf(stderr, "eland verify: unexpected argument %q\n", flags.Arg(0))
		return 2
	}
	root, err := openRoot(*rootPath, *storageRoot)
	if err != nil {
		fmt.Fprintf(stderr, "eland verify: %v\n", err)
		return 2
	}
	report, err := verify.RunWith(root, verify.Options{})
	if err != nil {
		fmt.Fprintf(stderr, "eland verify: %v\n", err)
		return 2
	}
	worst, anyFinding := report.Worst()
	document := map[string]any{
		"root": report.Root, "readAt": stamp(), "leaves": report.Leaves,
		"worst": string(worst), "anyFinding": anyFinding, "findings": report.Findings,
	}
	if *jsonFlag {
		encoder := json.NewEncoder(stdout)
		encoder.SetIndent("", "  ")
		if err := encoder.Encode(document); err != nil {
			fmt.Fprintf(stderr, "eland verify: %v\n", err)
			return 2
		}
	} else {
		fmt.Fprintf(stdout, "root %s · leaves %d · worst %s\n", report.Root, report.Leaves, worst)
		for _, finding := range report.Findings {
			line := fmt.Sprintf("  %-7s %-28s", finding.Status, finding.Invariant)
			if finding.Leaf != "" {
				line += " " + finding.Leaf
			}
			if finding.Detail != "" {
				line += " — " + finding.Detail
			}
			fmt.Fprintln(stdout, line)
		}
	}
	switch worst {
	case verify.Fail:
		return 1
	case verify.Indeterminate:
		return 2
	}
	return 0
}
