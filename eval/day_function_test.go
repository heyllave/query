package eval

import (
	"fmt"
	"testing"
	"time"

	"github.com/heyllave/query/ast"
	"github.com/heyllave/query/validate"
)

// A day a function returns names the whole day, as a day written out does
// (issue #18). `createdAt = today()` used to compare the midnight instant, so
// it matched only a record created at exactly midnight — in practice nothing —
// and `!=` matched everything.
//
// These cases are written against the day the test runs, because that is what
// today() means. The rows sit at the edges of it: the first instant, the
// middle, the last second, and the midnights on either side.

var daySchema = []validate.FieldConfig{
	{Name: "created_at", Type: validate.TypeDatetime, AllowedOps: validate.DateOps},
}

// dayRows are the instants a today() comparison has to sort out, named by
// where they fall relative to the day the test runs in.
//
// Built from startOfDay and endOfDay rather than from time.Date arithmetic,
// because a day is not reliably 24 hours and does not reliably begin at
// midnight. Rows written as `start.Add(-24h)` or `time.Date(y, m, d+1, ...)`
// land on the wrong side of a clock change: in New York the day after
// spring forward, and in Santiago on a day with no midnight at all.
func dayRows(t *testing.T) map[string]time.Time {
	t.Helper()
	start := startOfDay(time.Now())
	end := endOfDay(start)
	yesterday := startOfDay(start.Add(-time.Second))
	tomorrow := end
	return map[string]time.Time{
		"start":  start,
		"middle": start.Add(end.Sub(start) / 2),
		"last":   end.Add(-time.Second),
		"next":   tomorrow,
		// Afternoons on either side. A row sitting exactly on a boundary
		// matches under either reading, so these are the rows that tell a
		// day apart from the instant that opens it.
		"next noon": tomorrow.Add(endOfDay(tomorrow).Sub(tomorrow) / 2),
		"yesterday": yesterday.Add(start.Sub(yesterday) / 2),
	}
}

// sameDayThroughout fails the test if the clock crossed midnight while it
// ran, which would mean the rows and the query disagree about which day is
// today through no fault of the code.
func sameDayThroughout(t *testing.T, before time.Time) {
	t.Helper()
	if !startOfDay(time.Now()).Equal(startOfDay(before)) {
		t.Skip("the day changed while the test ran")
	}
}

// matched names the rows a query selects, so a failure says which instants
// moved rather than only that a count changed.
func matched(t *testing.T, query string, rows map[string]time.Time) map[string]bool {
	t.Helper()
	p, err := Compile(query, daySchema)
	if err != nil {
		t.Fatalf("compiling %q: %v", query, err)
	}
	hit := make(map[string]bool, len(rows))
	for name, ts := range rows {
		hit[name] = p.Match(map[string]any{"created_at": ts})
	}
	return hit
}

func TestDayFunction_TodayNamesWholeDay(t *testing.T) {
	began := time.Now()
	rows := dayRows(t)
	defer sameDayThroughout(t, began)
	tests := []struct {
		query string
		want  []string // the rows that must match; every other row must not
	}{
		{"created_at = today()", []string{"start", "middle", "last"}},
		{"created_at != today()", []string{"next", "next noon", "yesterday"}},
		{"created_at <= today()", []string{"start", "middle", "last", "yesterday"}},
		{"created_at < today()", []string{"yesterday"}},
		{"created_at > today()", []string{"next", "next noon"}},
		{"created_at >= today()", []string{"start", "middle", "last", "next", "next noon"}},
	}
	for _, tc := range tests {
		t.Run(tc.query, func(t *testing.T) {
			want := make(map[string]bool, len(rows))
			for _, name := range tc.want {
				if _, real := rows[name]; !real {
					t.Fatalf("the case expects a row named %q, which does not exist", name)
				}
				want[name] = true
			}
			for name, got := range matched(t, tc.query, rows) {
				if got != want[name] {
					t.Errorf("%s on the %s of the day: got %v, want %v", tc.query, name, got, want[name])
				}
			}
		})
	}
}

// Counting in days keeps the day; subtracting a duration does not.
//
// A duration is a fixed span, so `d()-1d` is 24 hours before that day began,
// which across a clock change is an hour either side of midnight and on the
// wrong calendar day. `addDays` counts calendar days, so it is the one that
// answers "the day before".
//
// Anchored on a fixed day in UTC rather than on today(): the rule being
// tested is about days and durations, not about what day it is, and reading
// the clock twice — once for the rows, once inside the query — is how a test
// like this comes to fail at midnight or on a clock change.
func TestDayFunction_OnlyCalendarArithmeticKeepsTheDay(t *testing.T) {
	anchor := time.Date(2026, 9, 28, 0, 0, 0, 0, time.UTC)
	funcs := []Func{{
		Name:  "anchorDay",
		Call:  func(...any) (any, error) { return anchor, nil },
		Arity: Exactly(0),
		Day:   DayWhole,
	}}
	day := func(offset int, hour int) time.Time {
		return anchor.AddDate(0, 0, offset).Add(time.Duration(hour) * time.Hour)
	}
	rows := map[string]time.Time{
		"its start":        day(0, 0),
		"its midday":       day(0, 12),
		"the day before":   day(-1, 9),
		"the day after":    day(1, 12),
		"24h before it":    anchor.Add(-24 * time.Hour),
		"12h before it":    anchor.Add(-12 * time.Hour),
		"the day after it": day(1, 0),
	}
	for _, tc := range []struct {
		query string
		want  []string
	}{
		// Counting in days gives a day: every instant of it matches.
		{"created_at = addDays(anchorDay(), 1)", []string{"the day after", "the day after it"}},
		{"created_at = addDays(anchorDay(), -1)", []string{"the day before", "24h before it", "12h before it"}},
		{"created_at = addBusinessDays(anchorDay(), 0)", []string{"its start", "its midday"}},
		// A duration gives the instant it lands on, so only a row sitting
		// exactly there matches.
		{"created_at = anchorDay()-1d", []string{"24h before it"}},
		{"created_at = anchorDay()-12h", []string{"12h before it"}},
		// now() and daysAgo() carry the clock, so they name instants no row
		// sits on.
		{"created_at = now()", nil},
		{"created_at = daysAgo(1)", nil},
	} {
		t.Run(tc.query, func(t *testing.T) {
			p, err := Compile(tc.query, daySchema, WithFunctions(funcs...))
			if err != nil {
				t.Fatalf("compiling %q: %v", tc.query, err)
			}
			want := make(map[string]bool, len(rows))
			for _, name := range tc.want {
				if _, real := rows[name]; !real {
					t.Fatalf("the case expects a row named %q, which does not exist", name)
				}
				want[name] = true
			}
			for name, ts := range rows {
				if got := p.Match(map[string]any{"created_at": ts}); got != want[name] {
					t.Errorf("%s on %s: got %v, want %v", tc.query, name, got, want[name])
				}
			}
		})
	}
}

// A day a function gives is snapped to its own day's first instant before the
// window is read off it, so a function that lands off midnight still names one
// whole calendar day rather than a span across two.
//
// This is not hypothetical: addBusinessDays walks a day at a time, and a step
// through a clock change in a zone that moves at midnight carries the drift
// forward. The host function here stands in for that, with the drift fixed so
// the test does not depend on today's date.
func TestDayFunction_AnOffMidnightDayIsSnappedToItsOwnDay(t *testing.T) {
	santiago, err := time.LoadLocation("America/Santiago")
	if err != nil {
		t.Skipf("no tzdata for America/Santiago: %v", err)
	}
	// 2026-09-06 is the day Chile moves the clock 00:00 -> 01:00, so that
	// day has no midnight at all: asking time.Date for one lands at 23:00 on
	// the 5th. A function that walks the calendar carries a clock time like
	// the one below, which is on the right day but nowhere near its start.
	if _, _, d := time.Date(2026, 9, 6, 0, 0, 0, 0, santiago).Date(); d != 5 {
		t.Skipf("tzdata does not have Chile's 2026 midnight transition (got day %d)", d)
	}
	drifted := time.Date(2026, 9, 6, 23, 0, 0, 0, santiago)

	funcs := []Func{{
		Name:  "driftedDay",
		Call:  func(...any) (any, error) { return drifted, nil },
		Arity: Exactly(0),
		Day:   DayWhole,
	}}
	p, err := Compile("created_at = driftedDay()", daySchema, WithFunctions(funcs...))
	if err != nil {
		t.Fatalf("compiling: %v", err)
	}

	for _, tc := range []struct {
		name string
		ts   time.Time
		want bool
	}{
		{"late on the 5th, the day before", time.Date(2026, 9, 5, 22, 30, 0, 0, santiago), false},
		{"the 6th's first instant", time.Date(2026, 9, 6, 1, 0, 0, 0, santiago), true},
		{"midday on the 6th", time.Date(2026, 9, 6, 12, 0, 0, 0, santiago), true},
		{"the last second of the 6th", time.Date(2026, 9, 6, 23, 59, 59, 0, santiago), true},
		{"the 7th", time.Date(2026, 9, 7, 12, 0, 0, 0, santiago), false},
	} {
		if got := p.Match(map[string]any{"created_at": tc.ts}); got != tc.want {
			t.Errorf("%s (%s): got %v, want %v", tc.name, tc.ts.Format(time.RFC3339), got, tc.want)
		}
	}
}

// The day before a missing midnight runs right up to the hour the clock
// jumped to. Reaching its end by adding a day to its start lands on an
// instant that does not exist and normalises back inside the day itself,
// which would cut the evening off the window.
func TestDayFunction_ADayEndsWhereTheNextOneBegins(t *testing.T) {
	santiago, err := time.LoadLocation("America/Santiago")
	if err != nil {
		t.Skipf("no tzdata for America/Santiago: %v", err)
	}
	fifth := time.Date(2026, 9, 5, 12, 0, 0, 0, santiago)
	if _, _, d := time.Date(2026, 9, 6, 0, 0, 0, 0, santiago).Date(); d != 5 {
		t.Skip("tzdata does not have Chile's 2026 midnight transition")
	}
	funcs := []Func{{
		Name:  "theFifth",
		Call:  func(...any) (any, error) { return fifth, nil },
		Arity: Exactly(0),
		Day:   DayWhole,
	}}
	p, err := Compile("created_at = theFifth()", daySchema, WithFunctions(funcs...))
	if err != nil {
		t.Fatalf("compiling: %v", err)
	}
	for _, tc := range []struct {
		name string
		ts   time.Time
		want bool
	}{
		{"the evening of the 5th", time.Date(2026, 9, 5, 23, 30, 0, 0, santiago), true},
		{"the 5th's last second", time.Date(2026, 9, 5, 23, 59, 59, 0, santiago), true},
		{"the instant the 6th begins", time.Date(2026, 9, 6, 1, 0, 0, 0, santiago), false},
	} {
		if got := p.Match(map[string]any{"created_at": tc.ts}); got != tc.want {
			t.Errorf("%s (%s): got %v, want %v", tc.name, tc.ts.Format(time.RFC3339), got, tc.want)
		}
	}
}

// A day that gains or loses an hour is 23 or 25 hours long, and the window
// has to be exactly it rather than start plus 24 hours.
func TestDayFunction_ADayIsAsLongAsTheCalendarSaysItIs(t *testing.T) {
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Skipf("no tzdata for America/New_York: %v", err)
	}
	// 2026-03-08 is 23 hours long (spring forward); 2026-11-01 is 25.
	for _, tc := range []struct {
		name  string
		day   time.Time
		hours int
	}{
		{"the short day", time.Date(2026, 3, 8, 0, 0, 0, 0, ny), 23},
		{"the long day", time.Date(2026, 11, 1, 0, 0, 0, 0, ny), 25},
	} {
		start := startOfDay(tc.day)
		if got := endOfDay(tc.day).Sub(start).Hours(); int(got) != tc.hours {
			t.Errorf("%s: the window is %v hours, want %d", tc.name, got, tc.hours)
		}
		funcs := []Func{{
			Name:  "theDay",
			Call:  func(...any) (any, error) { return tc.day, nil },
			Arity: Exactly(0),
			Day:   DayWhole,
		}}
		p, err := Compile("created_at = theDay()", daySchema, WithFunctions(funcs...))
		if err != nil {
			t.Fatalf("compiling: %v", err)
		}
		last := endOfDay(tc.day).Add(-time.Second)
		if !p.Match(map[string]any{"created_at": last}) {
			t.Errorf("%s: its own last second (%s) is not in it", tc.name, last.Format(time.RFC3339))
		}
		if p.Match(map[string]any{"created_at": endOfDay(tc.day)}) {
			t.Errorf("%s: the next day's first instant is in it", tc.name)
		}
	}
}

// What a record holds is an instant, so shifting a field by calendar days
// gives an instant. The CHANGELOG promises this; nothing tested it.
func TestDayFunction_AFieldShiftedByDaysIsStillAnInstant(t *testing.T) {
	fields := []validate.FieldConfig{
		{Name: "created_at", Type: validate.TypeDatetime, AllowedOps: validate.DateOps},
		{Name: "due", Type: validate.TypeDatetime, AllowedOps: validate.DateOps},
	}
	p, err := Compile("due = addDays(created_at, 7)", fields)
	if err != nil {
		t.Fatalf("compiling: %v", err)
	}
	created := time.Date(2026, 9, 1, 9, 30, 0, 0, time.UTC)
	for _, tc := range []struct {
		name string
		due  time.Time
		want bool
	}{
		{"the same clock time seven days on", created.AddDate(0, 0, 7), true},
		{"midnight of that day", time.Date(2026, 9, 8, 0, 0, 0, 0, time.UTC), false},
		{"later that day", time.Date(2026, 9, 8, 18, 0, 0, 0, time.UTC), false},
	} {
		got := p.Match(map[string]any{"created_at": created, "due": tc.due})
		if got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

// A function may be wrong about itself. One that says it gives a day and
// gives something else is left alone rather than marked.
func TestDayFunction_ADeclarationDoesNotChangeANonDate(t *testing.T) {
	funcs := []Func{{
		Name:  "notADate",
		Call:  func(...any) (any, error) { return "2026-09-06", nil },
		Arity: Exactly(0),
		Day:   DayWhole,
	}}
	fields := []validate.FieldConfig{{Name: "name", Type: validate.TypeText, AllowedOps: validate.TextOps}}
	p, err := Compile("name = notADate()", fields, WithFunctions(funcs...))
	if err != nil {
		t.Fatalf("compiling: %v", err)
	}
	if !p.Match(map[string]any{"name": "2026-09-06"}) {
		t.Error("text still compares as text")
	}
	if p.Match(map[string]any{"name": "2026-09-06T12:00:00Z"}) {
		t.Error("a day declaration must not turn a text comparison into a day window")
	}
}

// A day written out is unchanged by any of this: it was already a day, and an
// instant written out is still an instant.
func TestDayFunction_WrittenLiteralsUnchanged(t *testing.T) {
	day := time.Date(2026, 9, 28, 0, 0, 0, 0, time.UTC)
	afternoon := time.Date(2026, 9, 28, 13, 45, 12, 0, time.UTC)
	fields := daySchema
	tests := []struct {
		query string
		rec   time.Time
		want  bool
	}{
		{"created_at=2026-09-28", day, true},
		{"created_at=2026-09-28", afternoon, true},
		{"created_at=2026-09-28T00:00:00Z", afternoon, false},
		{"created_at=2026-09-28T13:45:12Z", afternoon, true},
	}
	for _, tc := range tests {
		t.Run(tc.query, func(t *testing.T) {
			p, err := Compile(tc.query, fields)
			if err != nil {
				t.Fatalf("compiling %q: %v", tc.query, err)
			}
			if got := p.Match(map[string]any{"created_at": tc.rec}); got != tc.want {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}

// A host says what its own function gives. One that says nothing gives an
// instant, which is what every host function did before Day existed, so
// adding this changed none of them.
func TestDayFunction_HostFunctionsDeclareTheirOwn(t *testing.T) {
	rows := dayRows(t)
	start := rows["start"]

	midnight := func(...any) (any, error) { return start, nil }
	hostFuncs := []Func{
		{Name: "silentMidnight", Call: midnight, Arity: Exactly(0)},
		{Name: "wholeDay", Call: midnight, Arity: Exactly(0), Day: DayWhole},
	}

	for _, tc := range []struct {
		query string
		want  []string
	}{
		// Says nothing: the midnight instant, as before.
		{"created_at = silentMidnight()", []string{"start"}},
		// Says it gives a day: the whole day that midnight opens.
		{"created_at = wholeDay()", []string{"start", "middle", "last"}},
	} {
		t.Run(tc.query, func(t *testing.T) {
			p, err := Compile(tc.query, daySchema, WithFunctions(hostFuncs...))
			if err != nil {
				t.Fatalf("compiling %q: %v", tc.query, err)
			}
			want := make(map[string]bool, len(rows))
			for _, name := range tc.want {
				if _, real := rows[name]; !real {
					t.Fatalf("the case expects a row named %q, which does not exist", name)
				}
				want[name] = true
			}
			for name, ts := range rows {
				if got := p.Match(map[string]any{"created_at": ts}); got != want[name] {
					t.Errorf("%s on the %s of the day: got %v, want %v", tc.query, name, got, want[name])
				}
			}
		})
	}
}

// A range reads its ends the way a comparison reads them: a day at the top of
// a range covers that whole day, so a record late in it is still inside.
func TestDayFunction_RangeEndsAreDaysToo(t *testing.T) {
	rows := dayRows(t)
	hit := matched(t, "created_at:today()-1d..today()", rows)
	for _, name := range []string{"yesterday", "start", "middle", "last"} {
		if !hit[name] {
			t.Errorf("the %s of the day should be inside yesterday..today, and is not", name)
		}
	}
	if hit["next"] {
		t.Error("tomorrow's midnight should be past the end of yesterday..today, and is not")
	}
}

// The two helpers the day window is built from, against the zones that make
// them hard. A day does not always begin at midnight and is not always 24
// hours long, and both facts have to hold for the window to name exactly one
// calendar day.
func TestDayFunction_StartAndEndOfDay(t *testing.T) {
	load := func(name string) *time.Location {
		loc, err := time.LoadLocation(name)
		if err != nil {
			t.Skipf("no tzdata for %s: %v", name, err)
		}
		return loc
	}
	santiago, ny := load("America/Santiago"), load("America/New_York")

	for _, tc := range []struct {
		name      string
		at        time.Time
		wantStart string
		wantHours int
	}{
		{
			// Chile moves the clock 00:00 -> 01:00 on 2026-09-06, so that day
			// begins at 01:00 and is 23 hours long.
			"the day Chile has no midnight",
			time.Date(2026, 9, 6, 12, 0, 0, 0, santiago),
			"2026-09-06T01:00:00-03:00", 23,
		},
		{
			// And the day before it ends where that one begins, which is the
			// case start+24h gets wrong.
			"the day before Chile's transition",
			time.Date(2026, 9, 5, 12, 0, 0, 0, santiago),
			"2026-09-05T00:00:00-04:00", 24,
		},
		{
			"a New York day that loses an hour",
			time.Date(2026, 3, 8, 12, 0, 0, 0, ny),
			"2026-03-08T00:00:00-05:00", 23,
		},
		{
			"a New York day that gains one",
			time.Date(2026, 11, 1, 12, 0, 0, 0, ny),
			"2026-11-01T00:00:00-04:00", 25,
		},
		{
			"an ordinary UTC day",
			time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC),
			"2026-06-15T00:00:00Z", 24,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			start := startOfDay(tc.at)
			if got := start.Format(time.RFC3339); got != tc.wantStart {
				t.Errorf("starts at %s, want %s", got, tc.wantStart)
			}
			if y, m, d := start.Date(); (y != tc.at.Year()) || m != tc.at.Month() || d != tc.at.Day() {
				t.Errorf("the start fell into another day: %s", start.Format(time.RFC3339))
			}
			if got := int(endOfDay(tc.at).Sub(start).Hours()); got != tc.wantHours {
				t.Errorf("is %d hours long, want %d", got, tc.wantHours)
			}
			// Nothing of the day may fall outside [start, end).
			if end := endOfDay(tc.at); !end.After(start) {
				t.Errorf("ends at %s, which is not after its start %s", end.Format(time.RFC3339), start.Format(time.RFC3339))
			}
		})
	}
}

// A record holding a date and nothing else names that date, so comparing it
// with a day compares two days — not a UTC midnight against a window
// anchored in another zone, which is off by a day in each direction.
func TestDayFunction_ADateOnlyRecordValueComparesAsADay(t *testing.T) {
	fields := []validate.FieldConfig{{Name: "due", Type: validate.TypeDate, AllowedOps: validate.DateOps}}
	p, err := Compile("due = today()", fields)
	if err != nil {
		t.Fatalf("compiling: %v", err)
	}
	now := time.Now()
	for _, tc := range []struct {
		name string
		due  string
		want bool
	}{
		{"today", now.Format("2006-01-02"), true},
		{"tomorrow", now.AddDate(0, 0, 1).Format("2006-01-02"), false},
		{"yesterday", now.AddDate(0, 0, -1).Format("2006-01-02"), false},
	} {
		if got := p.Match(map[string]any{"due": tc.due}); got != tc.want {
			t.Errorf("due=%q (%s): got %v, want %v", tc.due, tc.name, got, tc.want)
		}
	}
}

// A day in quotes is still a day. The parser types "2026-09-28" as text and
// the date functions parse it at match time, so without that the same date
// spelled two ways answered differently.
func TestDayFunction_AQuotedDayIsStillADay(t *testing.T) {
	midday := time.Date(2026, 9, 29, 12, 0, 0, 0, time.UTC)
	for _, q := range []string{
		"created_at = addDays(2026-09-28, 1)",
		`created_at = addDays("2026-09-28", 1)`,
	} {
		p, err := Compile(q, daySchema)
		if err != nil {
			t.Fatalf("compiling %q: %v", q, err)
		}
		if !p.Match(map[string]any{"created_at": midday}) {
			t.Errorf("%s did not match midday on the day it names", q)
		}
	}
}

// The value domain gets what the function returned, not what a comparison
// would have snapped it to: marking a day must not rewrite the value.
func TestDayFunction_TheValueDomainKeepsTheInstant(t *testing.T) {
	santiago, err := time.LoadLocation("America/Santiago")
	if err != nil {
		t.Skipf("no tzdata: %v", err)
	}
	drifted := time.Date(2026, 9, 6, 23, 0, 0, 0, santiago)
	funcs := []Func{{
		Name:  "driftedDay",
		Call:  func(...any) (any, error) { return drifted, nil },
		Arity: Exactly(0),
		Day:   DayWhole,
	}}
	vp, err := CompileValue("hour(driftedDay())", nil, WithFunctions(funcs...))
	if err != nil {
		t.Fatalf("compiling: %v", err)
	}
	got, err := vp.Eval(map[string]any{})
	if err != nil {
		t.Fatalf("evaluating: %v", err)
	}
	if got != int64(23) {
		t.Errorf("hour(driftedDay()) = %v, want 23 — the mark moved the value", got)
	}
}

// A host that replaces a builtin without saying what it gives inherits what
// the builtin said. Pinning the clock for today() is the common case, and
// silently reverting it to an instant would leave that host on the old
// behaviour while the docs described the new one.
func TestDayFunction_AnOverrideInheritsTheBuiltinsDay(t *testing.T) {
	fixed := time.Date(2026, 9, 28, 0, 0, 0, 0, time.UTC)
	override := []Func{{
		Name:  "today",
		Call:  func(...any) (any, error) { return fixed, nil },
		Arity: Exactly(0),
	}}
	p, err := Compile("created_at = today()", daySchema, WithFunctions(override...))
	if err != nil {
		t.Fatalf("compiling: %v", err)
	}
	afternoon := time.Date(2026, 9, 28, 13, 0, 0, 0, time.UTC)
	if !p.Match(map[string]any{"created_at": afternoon}) {
		t.Error("an overridden today() lost the day the builtin declared")
	}

	// Inheriting is only for builtins. A host function of its own name that
	// says nothing still gives an instant.
	own := []Func{{
		Name:  "pinned",
		Call:  func(...any) (any, error) { return fixed, nil },
		Arity: Exactly(0),
	}}
	q, err := Compile("created_at = pinned()", daySchema, WithFunctions(own...))
	if err != nil {
		t.Fatalf("compiling: %v", err)
	}
	if q.Match(map[string]any{"created_at": afternoon}) {
		t.Error("a host function that said nothing was given a day anyway")
	}
}

// Comparing two days compares the days, for every operator and in any zone
// the process happens to run in.
//
// Pinned to a zone of its own rather than to time.Now(), because the two
// readings — comparing calendar dates, and testing an instant against a
// window — agree under UTC by construction. A test that reads the local
// clock therefore proves nothing wherever CI runs, which is UTC.
func TestDayFunction_TwoDaysCompareAsDaysInAnyZone(t *testing.T) {
	santiago, err := time.LoadLocation("America/Santiago")
	if err != nil {
		t.Skipf("no tzdata: %v", err)
	}
	// A day far from UTC, so a window built from it spans two UTC dates.
	anchor := time.Date(2026, 6, 15, 0, 0, 0, 0, santiago)
	funcs := []Func{{
		Name:  "anchorDay",
		Call:  func(...any) (any, error) { return anchor, nil },
		Arity: Exactly(0),
		Day:   DayWhole,
	}}
	fields := []validate.FieldConfig{{Name: "due", Type: validate.TypeDate, AllowedOps: validate.DateOps}}

	for _, tc := range []struct {
		op   string
		due  string
		want bool
	}{
		{"=", "2026-06-15", true},
		{"=", "2026-06-14", false},
		{"=", "2026-06-16", false},
		{"!=", "2026-06-15", false},
		{"!=", "2026-06-16", true},
		{"<", "2026-06-14", true},
		{"<", "2026-06-15", false},
		{"<=", "2026-06-15", true},
		{"<=", "2026-06-16", false},
		{">", "2026-06-16", true},
		{">", "2026-06-15", false},
		{">=", "2026-06-15", true},
		{">=", "2026-06-14", false},
	} {
		q := "due " + tc.op + " anchorDay()"
		t.Run(q+" vs "+tc.due, func(t *testing.T) {
			p, err := Compile(q, fields, WithFunctions(funcs...))
			if err != nil {
				t.Fatalf("compiling %q: %v", q, err)
			}
			if got := p.Match(map[string]any{"due": tc.due}); got != tc.want {
				t.Errorf("due=%q: got %v, want %v", tc.due, got, tc.want)
			}
		})
	}
}

// A DATE column decodes to a time.Time at UTC midnight, and an instant cannot
// say it names a day. The schema can: the field is declared TypeDate. Without
// that, `due = today()` tested the stored midnight against a window anchored
// in the server's zone and was a full day out in each direction — and wrong in
// the direction that matters, since it returned rows rather than none.
//
// The zone here is the function's rather than the process's, so the case holds
// whatever TZ the suite runs under.
func TestDayFunction_ADateFieldIsADayHoweverItIsStored(t *testing.T) {
	santiago, err := time.LoadLocation("America/Santiago")
	if err != nil {
		t.Skipf("no tzdata: %v", err)
	}
	anchor := time.Date(2026, 6, 15, 0, 0, 0, 0, santiago)
	funcs := []Func{{
		Name:  "anchorDay",
		Call:  func(...any) (any, error) { return anchor, nil },
		Arity: Exactly(0),
		Day:   DayWhole,
	}}
	utcMidnight := func(y int, m time.Month, d int) time.Time {
		return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
	}

	// Declared a date: the stored instant names the day it falls in, so the
	// three spellings of the 15th all answer the same.
	dateField := []validate.FieldConfig{{Name: "due", Type: validate.TypeDate, AllowedOps: validate.DateOps}}
	for _, tc := range []struct {
		name string
		due  any
		want bool
	}{
		{"the day as text", "2026-06-15", true},
		{"the day as a UTC midnight", utcMidnight(2026, 6, 15), true},
		{"the day with a time on it", time.Date(2026, 6, 15, 17, 30, 0, 0, time.UTC), true},
		{"the day before", utcMidnight(2026, 6, 14), false},
		{"the day after", utcMidnight(2026, 6, 16), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, cerr := Compile("due = anchorDay()", dateField, WithFunctions(funcs...))
			if cerr != nil {
				t.Fatalf("compiling: %v", cerr)
			}
			if got := p.Match(map[string]any{"due": tc.due}); got != tc.want {
				t.Errorf("due=%v: got %v, want %v", tc.due, got, tc.want)
			}
		})
	}

	// Declared a datetime: an instant, and meant to be one. It still compares
	// against the day's window, so 17:30 on the 15th is in it and the UTC
	// midnight of the 15th — 21:00 on the 14th in Santiago — is not.
	timeField := []validate.FieldConfig{{Name: "due", Type: validate.TypeDatetime, AllowedOps: validate.DateOps}}
	p, err := Compile("due = anchorDay()", timeField, WithFunctions(funcs...))
	if err != nil {
		t.Fatalf("compiling: %v", err)
	}
	if !p.Match(map[string]any{"due": time.Date(2026, 6, 15, 17, 30, 0, 0, santiago)}) {
		t.Error("a datetime inside the day did not match")
	}
	if p.Match(map[string]any{"due": utcMidnight(2026, 6, 15)}) {
		t.Error("a datetime before the day began matched; TypeDatetime must stay an instant")
	}
}

// The schema describes the field, not what a function makes of it. Once the
// left side is a call, the declared type no longer says what the value is, so
// the day reading has to stop there.
func TestDayFunction_AFieldFunctionIsNotADayField(t *testing.T) {
	fields := []validate.FieldConfig{{Name: "due", Type: validate.TypeDate, AllowedOps: validate.DateOps}}
	p, err := Compile("addDays(due, 1) = 2026-06-16", fields)
	if err != nil {
		t.Fatalf("compiling: %v", err)
	}
	// Shifted off the 15th, this lands at 00:00 on the 16th, inside the day
	// the literal names either way — what must not happen is a calendar-day
	// comparison reading the 16th off a value the function moved.
	if !p.Match(map[string]any{"due": time.Date(2026, 6, 15, 0, 0, 0, 0, time.UTC)}) {
		t.Error("addDays(due, 1) did not reach the day after")
	}
	if p.Match(map[string]any{"due": time.Date(2026, 6, 16, 0, 0, 0, 0, time.UTC)}) {
		t.Error("addDays(due, 1) matched the day it was given, not the day after")
	}
}

// Adding a day has to arrive on the day it was asked for, even when that day
// has no midnight. Chile moves its clock forward at midnight on the first
// Sunday of September, so 2026-09-06 begins at 01:00 and AddDate, asked for
// its 00:00, normalises back to 23:00 on the 5th — which made
// `addDays(theFifth(), 1)` name the 5th.
func TestDayFunction_AddDaysLandsOnADayWithNoMidnight(t *testing.T) {
	santiago, err := time.LoadLocation("America/Santiago")
	if err != nil {
		t.Skipf("no tzdata: %v", err)
	}
	fifth := time.Date(2026, 9, 5, 0, 0, 0, 0, santiago)
	if h := fifth.Hour(); h != 0 {
		t.Fatalf("the 5th starts at %02d:00, so this is not the case under test", h)
	}
	// The premise: the 6th has no 00:00 in this zone.
	if got := time.Date(2026, 9, 6, 0, 0, 0, 0, santiago); got.Day() != 6 {
		t.Logf("confirmed: 2026-09-06 00:00 in Santiago resolves to %s", got)
	} else {
		t.Skip("this zone's 2026-09-06 has a midnight; nothing to regress")
	}

	funcs := []Func{{
		Name:  "theFifth",
		Call:  func(...any) (any, error) { return fifth, nil },
		Arity: Exactly(0),
		Day:   DayWhole,
	}}
	p, err := Compile("created_at = addDays(theFifth(), 1)", daySchema, WithFunctions(funcs...))
	if err != nil {
		t.Fatalf("compiling: %v", err)
	}
	if p.Match(map[string]any{"created_at": time.Date(2026, 9, 5, 12, 0, 0, 0, santiago)}) {
		t.Error("addDays(theFifth(), 1) matched noon on the 5th; it names the 6th")
	}
	if !p.Match(map[string]any{"created_at": time.Date(2026, 9, 6, 12, 0, 0, 0, santiago)}) {
		t.Error("addDays(theFifth(), 1) did not match noon on the 6th")
	}
}

// addBusinessDays walks the same way, a day at a time, so it steps through
// the missing midnight too. Its date comes out right either way — the day
// Chile skips is a Sunday, and a step that falls back onto the Saturday is
// not a business day either — but the instant does not: the walk keeps the
// 23:00 it was normalised to and carries it to the end, so what the function
// gives is the last hour of the day it names rather than the first. That is
// invisible to a day comparison, which snaps, and plain to anything that
// reads the value.
func TestDayFunction_AddBusinessDaysDoesNotDriftToTheEndOfTheDay(t *testing.T) {
	santiago, err := time.LoadLocation("America/Santiago")
	if err != nil {
		t.Skipf("no tzdata: %v", err)
	}
	// Friday the 4th, one business day on: Monday the 7th, reached through
	// the 6th, whose midnight does not exist.
	friday := time.Date(2026, 9, 4, 0, 0, 0, 0, santiago)
	got, err := fnAddBusinessDays(friday, 1)
	if err != nil {
		t.Fatalf("addBusinessDays: %v", err)
	}
	at, ok := got.(time.Time)
	if !ok {
		t.Fatalf("got %T, want time.Time", got)
	}
	if day := at.Format("2006-01-02"); day != "2026-09-07" {
		t.Errorf("landed on %s, want 2026-09-07", day)
	}
	// It began at midnight, so it ends at one. Before the fix this was 23:00
	// — the right date, 23 hours into it.
	want := time.Date(2026, 9, 7, 0, 0, 0, 0, santiago)
	if !at.Equal(want) {
		t.Errorf("landed at %s, want %s", at, want)
	}
}

// A day can have two midnights as well as none. Amman put its clock back to
// 00:00 on 2021-10-29, so that day's first hour ran twice, and time.Date —
// asked for a wall clock that happened twice — may answer with either. It
// answered with the second, which left the day's own first hour sitting in
// the day before it.
func TestDayFunction_ADayWhoseFirstHourRunsTwiceBeginsAtItsFirstOne(t *testing.T) {
	loc, err := time.LoadLocation("Asia/Amman")
	if err != nil {
		t.Skipf("no tzdata: %v", err)
	}
	// The second pass through 00:30 is the one time.Date names; the first is
	// an hour earlier in absolute time, with the same wall clock.
	secondPass := time.Date(2021, 10, 29, 0, 30, 0, 0, loc)
	firstPass := secondPass.Add(-time.Hour)
	if firstPass.Format("15:04") != secondPass.Format("15:04") {
		t.Skipf("this zone's 2021-10-29 does not repeat its first hour (%s vs %s); nothing to regress",
			firstPass, secondPass)
	}

	day := func(name string, d int) Func {
		return Func{
			Name:  name,
			Call:  func(...any) (any, error) { return time.Date(2021, 10, d, 12, 0, 0, 0, loc), nil },
			Arity: Exactly(0),
			Day:   DayWhole,
		}
	}
	funcs := []Func{day("the28th", 28), day("the29th", 29)}

	for _, tc := range []struct {
		query string
		want  bool
	}{
		{"created_at = the28th()", false},
		{"created_at = the29th()", true},
	} {
		t.Run(tc.query, func(t *testing.T) {
			p, err := Compile(tc.query, daySchema, WithFunctions(funcs...))
			if err != nil {
				t.Fatalf("compiling: %v", err)
			}
			if got := p.Match(map[string]any{"created_at": firstPass}); got != tc.want {
				t.Errorf("%s on the first pass through 00:30 (%s): got %v, want %v",
					tc.query, firstPass, got, tc.want)
			}
		})
	}

	// Both passes belong to the 29th, which is what "the day begins where it
	// first begins" means.
	if s := startOfDay(secondPass); !s.Equal(firstPass.Add(-30 * time.Minute)) {
		t.Errorf("the day begins at %s, want the first 00:00 (%s)", s, firstPass.Add(-30*time.Minute))
	}
}

// A selector's condition names an element's fields, which the validator
// resolves from the list's Elements and not from the record. The day reading
// has to follow that split, or it answers out of the wrong namespace in both
// directions: an element's own date field gets no day reading, and a record
// field of the same name lends its day reading to an element field the schema
// calls an instant — applying calendar-day semantics to a declared instant,
// which returns rows rather than none.
func TestDayFunction_ADayFieldIsResolvedInItsOwnScope(t *testing.T) {
	santiago, err := time.LoadLocation("America/Santiago")
	if err != nil {
		t.Skipf("no tzdata: %v", err)
	}
	anchor := time.Date(2026, 6, 15, 0, 0, 0, 0, santiago)
	funcs := []Func{{
		Name:  "anchorDay",
		Call:  func(...any) (any, error) { return anchor, nil },
		Arity: Exactly(0),
		Day:   DayWhole,
	}}
	// A DATE column's usual decoding, which in Santiago is 20:00 on the 14th.
	stored := time.Date(2026, 6, 15, 0, 0, 0, 0, time.UTC)
	record := map[string]any{"orders": []any{map[string]any{"due": stored}}}

	list := func(elementType validate.FieldValueType, extra ...validate.FieldConfig) []validate.FieldConfig {
		return append(extra, validate.FieldConfig{
			Name:       "orders",
			Type:       validate.TypeList,
			AllowedOps: validate.ListOps,
			Selectors:  []string{ast.SelectorAny, ast.SelectorAll, ast.SelectorNone, ""},
			Elements: []validate.FieldConfig{
				{Name: "due", Type: elementType, AllowedOps: validate.DateOps},
			},
		})
	}

	for _, tc := range []struct {
		name   string
		fields []validate.FieldConfig
		want   bool
	}{
		{
			// The element field is the date, so the day reading applies.
			name:   "an element's own date field is a day",
			fields: list(validate.TypeDate),
			want:   true,
		},
		{
			// The element field is an instant and the record field of the
			// same name is a date. The record's declaration must not reach in.
			name: "a record field of the same name does not lend its day",
			fields: list(validate.TypeDatetime,
				validate.FieldConfig{Name: "due", Type: validate.TypeDate, AllowedOps: validate.DateOps}),
			want: false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, err := Compile("orders@(due = anchorDay())", tc.fields, WithFunctions(funcs...))
			if err != nil {
				t.Fatalf("compiling: %v", err)
			}
			if got := p.Match(record); got != tc.want {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}

// Every operator reads a date field as a day, not only `=`. Each of these
// flips when the flag is dropped, so the fix is pinned at each site it
// reaches: the comparison path, the range path and the negation.
func TestDayFunction_ADateFieldIsADayUnderEveryOperator(t *testing.T) {
	santiago, err := time.LoadLocation("America/Santiago")
	if err != nil {
		t.Skipf("no tzdata: %v", err)
	}
	anchor := time.Date(2026, 6, 15, 0, 0, 0, 0, santiago)
	funcs := []Func{{
		Name:  "anchorDay",
		Call:  func(...any) (any, error) { return anchor, nil },
		Arity: Exactly(0),
		Day:   DayWhole,
	}}
	fields := []validate.FieldConfig{{Name: "due", Type: validate.TypeDate, AllowedOps: validate.DateOps}}
	// The 16th as a DATE column decodes it: a UTC midnight, which in Santiago
	// is 20:00 on the 15th. Read as an instant it falls inside the 15th; read
	// as the day it names it is the 16th, and every operator below turns on
	// that difference.
	stored := time.Date(2026, 6, 16, 0, 0, 0, 0, time.UTC)

	for _, tc := range []struct {
		query string
		want  bool
	}{
		{"due = anchorDay()", false},
		{"due != anchorDay()", true},
		{"due <= anchorDay()", false},
		{"due < anchorDay()", false},
		{"due > anchorDay()", true},
		{"due >= anchorDay()", true},
		{"due:anchorDay()..anchorDay()", false},
		{"NOT due = anchorDay()", true},
	} {
		t.Run(tc.query, func(t *testing.T) {
			p, err := Compile(tc.query, fields, WithFunctions(funcs...))
			if err != nil {
				t.Fatalf("compiling: %v", err)
			}
			if got := p.Match(map[string]any{"due": stored}); got != tc.want {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}

// FieldsFromStruct types a time.Time as a datetime, and the difference is
// behavioural rather than a label: typed as a date, every timestamp in every
// struct would compare by the day it falls in. The table in extra_test pins
// the name; this pins what the name does.
func TestDayFunction_AStructTimeIsAnInstantNotADay(t *testing.T) {
	santiago, err := time.LoadLocation("America/Santiago")
	if err != nil {
		t.Skipf("no tzdata: %v", err)
	}
	anchor := time.Date(2026, 6, 15, 0, 0, 0, 0, santiago)
	funcs := []Func{{
		Name:  "anchorDay",
		Call:  func(...any) (any, error) { return anchor, nil },
		Arity: Exactly(0),
		Day:   DayWhole,
	}}
	type row struct {
		Due time.Time `query:"due"`
	}
	p, err := Compile("due = anchorDay()", FieldsFromStruct(row{}), WithFunctions(funcs...))
	if err != nil {
		t.Fatalf("compiling: %v", err)
	}
	// A UTC midnight on the 15th is 20:00 on the 14th in Santiago, so as an
	// instant it precedes the day. Were the field typed a date it would be
	// read as the 15th and match.
	utcMidnight := row{Due: time.Date(2026, 6, 15, 0, 0, 0, 0, time.UTC)}
	if p.MatchFunc(StructAccessor(utcMidnight)) {
		t.Error("a struct time.Time was read as a calendar day; it is an instant")
	}
	// An instant genuinely inside the day still matches, so this is not
	// simply refusing everything.
	inside := row{Due: time.Date(2026, 6, 15, 12, 0, 0, 0, santiago)}
	if !p.MatchFunc(StructAccessor(inside)) {
		t.Error("an instant inside the day did not match")
	}
}

// A list can be selected on twice. The scope is keyed by the list's name, so
// the second selector's elements replaced the first's, and the first
// condition then compiled against a scope that knew nothing about days — the
// same two conditions answering differently depending on which came first.
func TestDayFunction_TwoSelectorsOnOneListKeepBothScopes(t *testing.T) {
	santiago, err := time.LoadLocation("America/Santiago")
	if err != nil {
		t.Skipf("no tzdata: %v", err)
	}
	// Anchored off UTC on purpose: the record's UTC midnight sits inside this
	// day only when it is read as a day. Anchored in UTC the two readings
	// agree, and the case cannot tell them apart.
	anchor := time.Date(2026, 12, 15, 0, 0, 0, 0, santiago)
	funcs := []Func{{
		Name:  "anchorDay",
		Call:  func(...any) (any, error) { return anchor, nil },
		Arity: Exactly(0),
		Day:   DayWhole,
	}}
	fields := []validate.FieldConfig{{
		Name:       "orders",
		Type:       validate.TypeList,
		AllowedOps: validate.ListOps,
		Selectors:  []string{ast.SelectorAny, ast.SelectorAll, ast.SelectorNone, ""},
		Elements: []validate.FieldConfig{
			{Name: "due", Type: validate.TypeDate, AllowedOps: validate.DateOps},
			{Name: "name", Type: validate.TypeText, AllowedOps: validate.TextOps},
		},
	}}
	record := map[string]any{"orders": []any{map[string]any{
		"due":  time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC),
		"name": "x",
	}}}

	// Both orders of the same two conditions must answer the same.
	for _, q := range []string{
		"orders@(due = anchorDay()) AND orders@(name = x)",
		"orders@(name = x) AND orders@(due = anchorDay())",
	} {
		t.Run(q, func(t *testing.T) {
			p, err := Compile(q, fields, WithFunctions(funcs...))
			if err != nil {
				t.Fatalf("compiling: %v", err)
			}
			if !p.Match(record) {
				t.Error("did not match; the day scope was lost to the other selector")
			}
		})
	}
}

// When a list declares no Elements, the validator reads the condition inside
// a selector in the record's own scope. The day set is collected that way
// too, so the selector has to look it up there — handing it an empty element
// scope collected a name in one namespace and looked it up in another.
func TestDayFunction_ASelectorWithoutElementsReadsTheEnclosingScope(t *testing.T) {
	santiago, err := time.LoadLocation("America/Santiago")
	if err != nil {
		t.Skipf("no tzdata: %v", err)
	}
	anchor := time.Date(2026, 12, 15, 0, 0, 0, 0, santiago)
	funcs := []Func{{
		Name:  "anchorDay",
		Call:  func(...any) (any, error) { return anchor, nil },
		Arity: Exactly(0),
		Day:   DayWhole,
	}}
	fields := []validate.FieldConfig{
		{Name: "orders", Type: validate.TypeList, AllowedOps: validate.ListOps,
			Selectors: []string{ast.SelectorAny, ast.SelectorAll, ast.SelectorNone, ""}},
		{Name: "due", Type: validate.TypeDate, AllowedOps: validate.DateOps},
	}
	p, cerr := Compile("orders@(due = anchorDay())", fields, WithFunctions(funcs...))
	if cerr != nil {
		t.Fatalf("compiling: %v", cerr)
	}
	record := map[string]any{"orders": []any{map[string]any{
		"due": time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC),
	}}}
	if !p.Match(record) {
		t.Error("did not match; the day reading was lost where the schema said least")
	}
}

// `due < now()` — the overdue question. The day was tested as its stored UTC
// midnight against the instant, so west of UTC it answered a day out for the
// hours each evening when UTC has already turned over: a due date of
// tomorrow read as overdue.
func TestDayFunction_ADayComparedWithAnInstantIsReadWhereItIsAsked(t *testing.T) {
	santiago, err := time.LoadLocation("America/Santiago")
	if err != nil {
		t.Skipf("no tzdata: %v", err)
	}
	// 22:00 on the 28th locally is already 01:00 on the 29th at UTC.
	now := time.Date(2026, 9, 28, 22, 0, 0, 0, santiago)
	funcs := []Func{{
		Name:  "clock",
		Call:  func(...any) (any, error) { return now, nil },
		Arity: Exactly(0),
		Day:   DayInstant,
	}}
	fields := []validate.FieldConfig{{Name: "due", Type: validate.TypeDate, AllowedOps: validate.DateOps}}

	for _, tc := range []struct {
		query string
		due   any
		want  bool
	}{
		// The 29th has not begun where the question is being asked from.
		{"due < clock()", "2026-09-29", false},
		{"due <= clock()", "2026-09-29", false},
		{"due > clock()", "2026-09-29", true},
		{"due >= clock()", "2026-09-29", true},
		// The 28th is the day the instant falls in.
		{"due = clock()", "2026-09-28", true},
		{"due != clock()", "2026-09-28", false},
		{"due < clock()", "2026-09-27", true},
		{"due > clock()", "2026-09-27", false},
		// Stored as a DATE column would decode it, same answers.
		{"due < clock()", time.Date(2026, 9, 29, 0, 0, 0, 0, time.UTC), false},
		{"due > clock()", time.Date(2026, 9, 29, 0, 0, 0, 0, time.UTC), true},
	} {
		t.Run(fmt.Sprintf("%s due=%v", tc.query, tc.due), func(t *testing.T) {
			p, err := Compile(tc.query, fields, WithFunctions(funcs...))
			if err != nil {
				t.Fatalf("compiling: %v", err)
			}
			if got := p.Match(map[string]any{"due": tc.due}); got != tc.want {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}
