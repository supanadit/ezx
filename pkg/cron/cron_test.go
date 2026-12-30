package cron

import (
	"testing"
	"time"
)

func TestCronMatch(t *testing.T) {
	tests := []struct {
		name string
		expr string
		now  time.Time
		want bool
	}{
		// Exact values.
		{"exact minute", "0 * * * *", time.Date(2024, 1, 1, 2, 0, 0, 0, time.UTC), true},
		{"exact minute no match", "0 * * * *", time.Date(2024, 1, 1, 2, 1, 0, 0, time.UTC), false},
		{"exact hour/day", "0 2 * * *", time.Date(2024, 1, 1, 2, 0, 0, 0, time.UTC), true},
		{"exact hour no match", "0 2 * * *", time.Date(2024, 1, 1, 3, 0, 0, 0, time.UTC), false},
		// Asterisk.
		{"all minutes", "* * * * *", time.Date(2024, 1, 1, 2, 37, 0, 0, time.UTC), true},
		{"all hours", "0 * * * *", time.Date(2024, 1, 1, 13, 0, 0, 0, time.UTC), true},
		// Step values (*/N).
		{"step minutes", "*/15 * * * *", time.Date(2024, 1, 1, 2, 0, 0, 0, time.UTC), true},
		{"step minutes on boundary", "*/15 * * * *", time.Date(2024, 1, 1, 2, 15, 0, 0, time.UTC), true},
		{"step minutes off boundary", "*/15 * * * *", time.Date(2024, 1, 1, 2, 7, 0, 0, time.UTC), false},
		// Comma lists (e.g. DIFF_CRON default "20 2,8,14,20 * * *").
		{"comma hours match", "20 2,8,14,20 * * *", time.Date(2024, 1, 1, 8, 20, 0, 0, time.UTC), true},
		{"comma hours other", "20 2,8,14,20 * * *", time.Date(2024, 1, 1, 8, 21, 0, 0, time.UTC), false},
		{"comma hours no match", "20 2,8,14,20 * * *", time.Date(2024, 1, 1, 5, 20, 0, 0, time.UTC), false},
		// Ranges (N-M).
		{"range minutes", "0-5 * * * *", time.Date(2024, 1, 1, 2, 3, 0, 0, time.UTC), true},
		{"range minutes off", "0-5 * * * *", time.Date(2024, 1, 1, 2, 6, 0, 0, time.UTC), false},
		// Step within range (N-M/S).
		{"range step minutes", "1-10/2 * * * *", time.Date(2024, 1, 1, 2, 1, 0, 0, time.UTC), true},
		{"range step minutes mid", "1-10/2 * * * *", time.Date(2024, 1, 1, 2, 5, 0, 0, time.UTC), true},
		{"range step minutes off", "1-10/2 * * * *", time.Date(2024, 1, 1, 2, 6, 0, 0, time.UTC), false},
		{"range step minutes below", "1-10/2 * * * *", time.Date(2024, 1, 1, 2, 0, 0, 0, time.UTC), false},
		// Month and weekday.
		{"month match", "0 0 1 6 *", time.Date(2024, 6, 1, 0, 0, 0, 0, time.UTC), true},
		{"month no match", "0 0 1 6 *", time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC), false},
		{"weekday match", "0 0 * * 1", time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC), true}, // 2024-01-01 is a Monday
		{"weekday no match", "0 0 * * 1", time.Date(2024, 1, 2, 0, 0, 0, 0, time.UTC), false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, err := ParseCron(tt.expr)
			if err != nil {
				t.Fatalf("ParseCron(%q) error: %v", tt.expr, err)
			}
			if got := c.Match(tt.now); got != tt.want {
				t.Errorf("Match(%q, %v) = %v, want %v", tt.expr, tt.now, got, tt.want)
			}
		})
	}
}

func TestCronParseErrors(t *testing.T) {
	tests := []string{
		"",
		"0 2 * *",       // 4 fields
		"0 2 * * * *",   // 6 fields
		"* * * *",       // 4 fields
		"60 * * * *",    // minute out of range
		"* 24 * * *",    // hour out of range
		"* * 32 * *",    // day out of range
		"* * * 13 *",    // month out of range
		"* * * * 7",     // weekday out of range
		"*/0 * * * *",   // zero step
		"a * * * *",     // non-numeric
		"1-2-3 * * * *", // malformed range
		"*/x * * * *",   // non-numeric step
		"1, * * * *",    // empty list element
	}
	for _, expr := range tests {
		t.Run(expr, func(t *testing.T) {
			if _, err := ParseCron(expr); err == nil {
				t.Errorf("ParseCron(%q) expected error, got nil", expr)
			}
		})
	}
}

func TestCronNext(t *testing.T) {
	c, err := ParseCron("0 2 * * *")
	if err != nil {
		t.Fatal(err)
	}
	// 2024-01-01 00:00 should yield 2024-01-01 02:00.
	next := c.Next(time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC))
	want := time.Date(2024, 1, 1, 2, 0, 0, 0, time.UTC)
	if !next.Equal(want) {
		t.Errorf("Next = %v, want %v", next, want)
	}
}

// bruteNext is the original minute-by-minute scan, kept as the reference for
// the field-stepping Next.
func bruteNext(c *Cron, t time.Time, window time.Duration) time.Time {
	limit := t.Add(window)
	cand := t.Truncate(time.Minute).Add(time.Minute)
	for cand.Before(limit) {
		if c.Match(cand) {
			return cand
		}
		cand = cand.Add(time.Minute)
	}
	return t
}

func TestCronNextMatchesBruteForceScan(t *testing.T) {
	start := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	exprs := []string{
		"0 2 * * *",
		"*/15 * * * *",
		"20 2,8,14,20 * * *",
		"1-10/2 * * * *",
		"0 0 1 6 *",
		"0 0 * * 1",
		"30 23 31 12 *",
		"0 12 * * 0",
	}
	for _, expr := range exprs {
		c, err := ParseCron(expr)
		if err != nil {
			t.Fatalf("ParseCron(%q): %v", expr, err)
		}
		cur := start
		for i := 0; i < 5; i++ {
			want := bruteNext(c, cur, 400*24*time.Hour)
			got := c.Next(cur)
			if !got.Equal(want) {
				t.Fatalf("%s iteration %d: Next = %v, scan = %v", expr, i, got, want)
			}
			if !got.After(cur) {
				t.Fatalf("%s iteration %d: Next %v not after %v", expr, i, got, cur)
			}
			cur = got
		}
	}
}

func TestCronNextImpossibleReturnsStart(t *testing.T) {
	c, err := ParseCron("0 0 31 2 *")
	if err != nil {
		t.Fatalf("ParseCron: %v", err)
	}
	start := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	if got := c.Next(start); !got.Equal(start) {
		t.Fatalf("Next(impossible) = %v, want start %v", got, start)
	}
}
