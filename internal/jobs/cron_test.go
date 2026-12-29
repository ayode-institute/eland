// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package jobs

import (
	"strings"
	"testing"
	"time"
)

func at(year int, month time.Month, day, hour, minute int) time.Time {
	return time.Date(year, month, day, hour, minute, 0, 0, time.UTC)
}

func TestScheduleMatchesCrontabExpressions(t *testing.T) {
	for _, tc := range []struct {
		name       string
		expression string
		matches    []time.Time
		misses     []time.Time
	}{
		{
			name:       "step minutes",
			expression: "*/5 * * * *",
			matches:    []time.Time{at(2027, 1, 1, 10, 0), at(2027, 1, 1, 10, 5), at(2027, 1, 1, 10, 55)},
			misses:     []time.Time{at(2027, 1, 1, 10, 1), at(2027, 1, 1, 10, 8)},
		},
		{
			name:       "weekday range",
			expression: "0 9 * * 1-5",
			matches:    []time.Time{at(2026, 12, 29, 9, 0), at(2027, 1, 1, 9, 0)},
			misses:     []time.Time{at(2027, 1, 2, 9, 0), at(2027, 1, 3, 9, 0), at(2026, 12, 29, 10, 0)},
		},
		{
			name:       "lists and hour range",
			expression: "15,45 10-12 * * *",
			matches:    []time.Time{at(2027, 1, 1, 10, 15), at(2027, 1, 1, 12, 45)},
			misses:     []time.Time{at(2027, 1, 1, 9, 15), at(2027, 1, 1, 11, 30)},
		},
		{
			name:       "month name and day",
			expression: "0 0 1 JAN *",
			matches:    []time.Time{at(2027, 1, 1, 0, 0)},
			misses:     []time.Time{at(2027, 1, 2, 0, 0), at(2027, 2, 1, 0, 0)},
		},
		{
			name:       "weekday name",
			expression: "0 0 * * SUN",
			matches:    []time.Time{at(2027, 1, 3, 0, 0)},
			misses:     []time.Time{at(2027, 1, 4, 0, 0)},
		},
		{
			name:       "day-of-month or day-of-week",
			expression: "0 0 13 * 5",
			matches:    []time.Time{at(2027, 1, 13, 0, 0), at(2027, 1, 8, 0, 0)},
			misses:     []time.Time{at(2027, 1, 14, 0, 0)},
		},
		{
			name:       "sunday as seven",
			expression: "0 0 * * 7",
			matches:    []time.Time{at(2027, 1, 3, 0, 0)},
			misses:     []time.Time{at(2027, 1, 4, 0, 0)},
		},
		{
			name:       "value with step",
			expression: "5/15 * * * *",
			matches:    []time.Time{at(2027, 1, 1, 10, 5), at(2027, 1, 1, 10, 20), at(2027, 1, 1, 10, 35), at(2027, 1, 1, 10, 50)},
			misses:     []time.Time{at(2027, 1, 1, 10, 10), at(2027, 1, 1, 10, 36)},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			schedule, err := ParseSchedule(tc.expression)
			if err != nil {
				t.Fatalf("ParseSchedule(%q) = %v", tc.expression, err)
			}
			for _, instant := range tc.matches {
				if !schedule.Matches(instant) {
					t.Errorf("%q did not match %s", tc.expression, instant.Format(time.RFC3339))
				}
			}
			for _, instant := range tc.misses {
				if schedule.Matches(instant) {
					t.Errorf("%q matched %s", tc.expression, instant.Format(time.RFC3339))
				}
			}
		})
	}
}

func TestParseScheduleRefusesInvalidExpressions(t *testing.T) {
	for _, tc := range []struct {
		expression string
		want       string
	}{
		{"* * * *", "5 fields"},
		{"* * * * * *", "5 fields"},
		{"60 * * * *", "minute"},
		{"* 24 * * *", "hour"},
		{"* * 0 * *", "day-of-month"},
		{"* * * 13 *", "month"},
		{"* * * * 8", "day-of-week"},
		{"*/0 * * * *", "step"},
		{"10-5 * * * *", "descending"},
		{"* * * JAN-FOO *", "month"},
		{"1,,2 * * * *", "empty list item"},
		{"1/2/3 * * * *", "more than one step"},
		{"a * * * *", "not a number"},
	} {
		if _, err := ParseSchedule(tc.expression); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("ParseSchedule(%q) = %v, want error containing %q", tc.expression, err, tc.want)
		}
	}
}
