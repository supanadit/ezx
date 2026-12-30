// Package cron parses and evaluates 5-field cron expressions.
package cron

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// cronField is one parsed 5-field cron slot, holding its allowed values as a
// bitset so matching is a single lookup.
type cronField struct {
	min, max int
	allowed  [64]bool
}

func (f cronField) matches(v int) bool {
	return v >= f.min && v <= f.max && f.allowed[v]
}

func (f *cronField) addRange(lo, hi, step int) {
	for v := lo; v <= hi; v += step {
		f.allowed[v] = true
	}
}

// Cron is a parsed 5-field cron expression: minute hour day-of-month month
// weekday.
type Cron struct {
	minute, hour, dom, month, wday cronField
	expr                           string
}

// ParseCron parses a 5-field cron expression. Any syntax or range error is
// returned; the empty string is invalid.
func ParseCron(expr string) (*Cron, error) {
	fields := strings.Fields(expr)
	if len(fields) != 5 {
		return nil, fmt.Errorf("cron %q: expected 5 fields, got %d", expr, len(fields))
	}
	ranges := []struct {
		min, max int
	}{
		{0, 59}, // minute
		{0, 23}, // hour
		{1, 31}, // day of month
		{1, 12}, // month
		{0, 6},  // weekday (0=Sunday)
	}
	var c Cron
	parsed := [5]cronField{}
	for i, f := range fields {
		fd, err := parseCronField(f, ranges[i].min, ranges[i].max)
		if err != nil {
			return nil, fmt.Errorf("cron %q field %d: %w", expr, i+1, err)
		}
		parsed[i] = fd
	}
	c.minute, c.hour, c.dom, c.month, c.wday = parsed[0], parsed[1], parsed[2], parsed[3], parsed[4]
	c.expr = expr
	return &c, nil
}

// parseCronField parses a single field with the given value range: the grammar
// is "*", "*/N", "N", "N-M", "N,M,K", and "N-M/S".
func parseCronField(f string, min, max int) (cronField, error) {
	parts := []string{f}
	if strings.Contains(f, ",") {
		parts = strings.Split(f, ",")
		for _, p := range parts {
			if p == "" {
				return cronField{}, fmt.Errorf("empty list element in %q", f)
			}
		}
	}
	fd := cronField{min: min, max: max}
	for _, p := range parts {
		if err := addCronAtom(&fd, p, min, max); err != nil {
			return cronField{}, err
		}
	}
	return fd, nil
}

// addCronAtom marks the values matched by one comma-free atom.
func addCronAtom(fd *cronField, atom string, min, max int) error {
	// bare "*" matches every value in the field's range.
	if atom == "*" {
		fd.addRange(min, max, 1)
		return nil
	}
	// step form: "N-M/S" or "*/S"
	if stepIdx := strings.Index(atom, "/"); stepIdx >= 0 {
		base := atom[:stepIdx]
		step, err := strconv.Atoi(atom[stepIdx+1:])
		if err != nil || step <= 0 {
			return fmt.Errorf("invalid step in %q", atom)
		}
		if base == "*" {
			for v := min; v <= max; v++ {
				if v%step == 0 {
					fd.allowed[v] = true
				}
			}
			return nil
		}
		lo, hi, err := parseRange(base, min, max)
		if err != nil {
			return err
		}
		fd.addRange(lo, hi, step)
		return nil
	}
	// range form: "N-M" (including single value N)
	lo, hi, err := parseRange(atom, min, max)
	if err != nil {
		return err
	}
	fd.addRange(lo, hi, 1)
	return nil
}

// parseRange parses "N" (single) or "N-M" and validates bounds.
func parseRange(s string, min, max int) (int, int, error) {
	var lo, hi int
	var err error
	if idx := strings.Index(s, "-"); idx >= 0 {
		lo, err = strconv.Atoi(s[:idx])
		if err != nil {
			return 0, 0, fmt.Errorf("invalid value %q", s[:idx])
		}
		hi, err = strconv.Atoi(s[idx+1:])
		if err != nil {
			return 0, 0, fmt.Errorf("invalid value %q", s[idx+1:])
		}
	} else {
		lo, err = strconv.Atoi(s)
		if err != nil {
			return 0, 0, fmt.Errorf("invalid value %q", s)
		}
		hi = lo
	}
	if lo > hi {
		return 0, 0, fmt.Errorf("range %q is reversed", s)
	}
	if lo < min || hi > max {
		return 0, 0, fmt.Errorf("value in %q out of range %d-%d", s, min, max)
	}
	return lo, hi, nil
}

// Match reports whether t matches the cron expression. The weekday check is
// applied in addition to the day-of-month check, matching standard cron and
// the shell scheduler's behavior.
func (c *Cron) Match(t time.Time) bool {
	return c.minute.matches(t.Minute()) &&
		c.hour.matches(t.Hour()) &&
		c.dom.matches(t.Day()) &&
		c.month.matches(int(t.Month())) &&
		c.wday.matches(int(t.Weekday()))
}

// Next returns the next time strictly after t that matches, searching up to a
// window of 5 years. It steps minute → hour → day → month, so the work is
// bounded by the calendar fields rather than the minutes in the window.
func (c *Cron) Next(t time.Time) time.Time {
	limit := t.Add(5 * 365 * 24 * time.Hour)
	cur := t.Truncate(time.Minute).Add(time.Minute)
	for cur.Before(limit) {
		if !c.month.matches(int(cur.Month())) {
			cur = time.Date(cur.Year(), cur.Month()+1, 1, 0, 0, 0, 0, cur.Location())
			continue
		}
		if !c.dom.matches(cur.Day()) || !c.wday.matches(int(cur.Weekday())) {
			cur = time.Date(cur.Year(), cur.Month(), cur.Day()+1, 0, 0, 0, 0, cur.Location())
			continue
		}
		if !c.hour.matches(cur.Hour()) {
			cur = time.Date(cur.Year(), cur.Month(), cur.Day(), cur.Hour()+1, 0, 0, 0, cur.Location())
			continue
		}
		if !c.minute.matches(cur.Minute()) {
			cur = cur.Add(time.Minute)
			continue
		}
		return cur
	}
	return t // unreachable for valid expressions within the window
}
