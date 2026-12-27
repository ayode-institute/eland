// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package records

import "testing"

// TestCPUTimeRendersSeconds pins the unit conversion and the precision: ticks are
// USER_HZ (ten milliseconds each), so the answer is seconds to the millisecond, and
// an absent reading is a dash rather than a zero the supervisor never took.
func TestCPUTimeRendersSeconds(t *testing.T) {
	for _, tc := range []struct {
		ticks int64
		want  string
	}{
		{0, "-"},
		{-1, "-"},
		{1, "0.010s"},
		{42, "0.420s"},
		{100, "1.000s"},
		{39104, "391.040s"},
		{39105, "391.050s"},
		{360000, "3600.000s"},
	} {
		if got := CPUTime(tc.ticks); got != tc.want {
			t.Errorf("CPUTime(%d) = %q, want %q", tc.ticks, got, tc.want)
		}
	}
}

// TestMebibytesRendersTheSharedUnit pins the memory format both panes use: the
// unit is binary, a tenth of a MiB is the resolution, and an absent reading is a
// dash rather than a zero.
func TestMebibytesRendersTheSharedUnit(t *testing.T) {
	for _, tc := range []struct {
		bytes int64
		want  string
	}{
		{0, "-"},
		{-1, "-"},
		{1048576, "1.0MiB"},
		{311328768, "296.9MiB"},
		{315858944, "301.2MiB"},
		{400109568, "381.6MiB"},
	} {
		if got := Mebibytes(tc.bytes); got != tc.want {
			t.Errorf("Mebibytes(%d) = %q, want %q", tc.bytes, got, tc.want)
		}
	}
}
