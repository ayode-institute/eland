// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package jobs

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Schedule is one parsed five-field crontab expression:
// minute hour day-of-month month day-of-week.
type Schedule struct {
	expression  string
	minute      uint64
	hour        uint64
	day         uint64
	month       uint64
	weekday     uint64
	dayStar     bool
	weekdayStar bool
}

// ParseSchedule parses a standard five-field crontab expression. It supports
// wildcards, comma lists, inclusive ranges, steps, and month/weekday names.
func ParseSchedule(expression string) (Schedule, error) {
	trimmed := strings.TrimSpace(expression)
	fields := strings.Fields(trimmed)
	if len(fields) != 5 {
		return Schedule{}, fmt.Errorf("crontab expression %q must have 5 fields", trimmed)
	}
	schedule := Schedule{expression: trimmed}
	var err error
	if schedule.minute, _, err = parseField("minute", fields[0], 0, 59, nil); err != nil {
		return Schedule{}, err
	}
	if schedule.hour, _, err = parseField("hour", fields[1], 0, 23, nil); err != nil {
		return Schedule{}, err
	}
	if schedule.day, schedule.dayStar, err = parseField("day-of-month", fields[2], 1, 31, nil); err != nil {
		return Schedule{}, err
	}
	if schedule.month, _, err = parseField("month", fields[3], 1, 12, monthNames); err != nil {
		return Schedule{}, err
	}
	if schedule.weekday, schedule.weekdayStar, err = parseField("day-of-week", fields[4], 0, 7, weekdayNames); err != nil {
		return Schedule{}, err
	}
	// Day-of-week accepts 7 as Sunday; normalize it to 0.
	if schedule.weekday&(1<<7) != 0 {
		schedule.weekday = (schedule.weekday | 1) &^ (1 << 7)
	}
	return schedule, nil
}

func (s Schedule) String() string {
	return s.expression
}

// Matches reports whether t falls on this schedule. It compares the minute,
// hour, month, day-of-month and day-of-week fields in t's own location. When
// both day fields are restricted, standard crontab semantics apply: either day
// may match.
func (s Schedule) Matches(t time.Time) bool {
	if s.minute&(1<<uint(t.Minute())) == 0 {
		return false
	}
	if s.hour&(1<<uint(t.Hour())) == 0 {
		return false
	}
	if s.month&(1<<uint(int(t.Month()))) == 0 {
		return false
	}
	dayMatches := s.day&(1<<uint(t.Day())) != 0
	weekdayMatches := s.weekday&(1<<uint(int(t.Weekday()))) != 0
	switch {
	case s.dayStar && s.weekdayStar:
		return dayMatches && weekdayMatches
	case s.dayStar:
		return weekdayMatches
	case s.weekdayStar:
		return dayMatches
	default:
		return dayMatches || weekdayMatches
	}
}

// Next returns the earliest matching minute strictly after after. The schedule
// is evaluated in after's location, the same location the daemon uses for its
// matching. A schedule that cannot match within five years returns the zero
// time.
func (s Schedule) Next(after time.Time) time.Time {
	location := after.Location()
	current := time.Date(after.Year(), after.Month(), after.Day(), after.Hour(), after.Minute(), 0, 0, location).Add(time.Minute)
	limit := current.AddDate(5, 0, 0)
	for !current.After(limit) {
		if s.Matches(current) {
			return current
		}
		current = current.Add(time.Minute)
	}
	return time.Time{}
}

var monthNames = map[string]int{
	"JAN": 1, "FEB": 2, "MAR": 3, "APR": 4, "MAY": 5, "JUN": 6,
	"JUL": 7, "AUG": 8, "SEP": 9, "OCT": 10, "NOV": 11, "DEC": 12,
}

var weekdayNames = map[string]int{
	"SUN": 0, "MON": 1, "TUE": 2, "WED": 3, "THU": 4, "FRI": 5, "SAT": 6,
}

func parseField(name, field string, min, max int, names map[string]int) (uint64, bool, error) {
	field = strings.TrimSpace(field)
	if field == "" {
		return 0, false, fmt.Errorf("%s field is empty", name)
	}
	star := strings.HasPrefix(field, "*")
	var bits uint64
	for _, item := range strings.Split(field, ",") {
		if item == "" {
			return 0, false, fmt.Errorf("%s field %q has an empty list item", name, field)
		}
		itemBits, err := parseItem(name, item, min, max, names)
		if err != nil {
			return 0, false, err
		}
		bits |= itemBits
	}
	if bits == 0 {
		return 0, false, fmt.Errorf("%s field %q matches no values", name, field)
	}
	return bits, star, nil
}

func parseItem(name, item string, min, max int, names map[string]int) (uint64, error) {
	base, stepText, hasStep := strings.Cut(item, "/")
	if strings.Contains(stepText, "/") {
		return 0, fmt.Errorf("%s field %q has more than one step", name, item)
	}
	step := 1
	if hasStep {
		if stepText == "" {
			return 0, fmt.Errorf("%s field %q has an empty step", name, item)
		}
		parsed, err := strconv.Atoi(stepText)
		if err != nil || parsed <= 0 {
			return 0, fmt.Errorf("%s field %q has invalid step %q", name, item, stepText)
		}
		step = parsed
	}
	start, end := min, max
	switch {
	case base == "*":
	case strings.Contains(base, "-"):
		parts := strings.Split(base, "-")
		if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
			return 0, fmt.Errorf("%s field %q has invalid range %q", name, item, base)
		}
		first, err := parseValue(name, parts[0], min, max, names)
		if err != nil {
			return 0, err
		}
		last, err := parseValue(name, parts[1], min, max, names)
		if err != nil {
			return 0, err
		}
		if first > last {
			return 0, fmt.Errorf("%s field %q has descending range %q", name, item, base)
		}
		start, end = first, last
	case base == "":
		return 0, fmt.Errorf("%s field %q has no value before step", name, item)
	default:
		value, err := parseValue(name, base, min, max, names)
		if err != nil {
			return 0, err
		}
		start = value
		if !hasStep {
			end = value
		}
	}
	var bits uint64
	for value := start; value <= end; value += step {
		bits |= 1 << uint(value)
	}
	return bits, nil
}

func parseValue(name, value string, min, max int, names map[string]int) (int, error) {
	if names != nil {
		if resolved, ok := names[strings.ToUpper(value)]; ok {
			if resolved < min || resolved > max {
				return 0, fmt.Errorf("%s value %q is outside %d-%d", name, value, min, max)
			}
			return resolved, nil
		}
	}
	parsed, err := strconv.Atoi(value)
	if err != nil {
		return 0, fmt.Errorf("%s value %q is not a number", name, value)
	}
	if parsed < min || parsed > max {
		return 0, fmt.Errorf("%s value %d is outside %d-%d", name, parsed, min, max)
	}
	return parsed, nil
}
