package main

import (
	"fmt"
	"regexp"
	"strconv"
	"testing"
)

// queries covering every shape the sample claims to lower, used both for the
// day assertions below and for the binding invariant that applies to all of
// them.
var queries = []string{
	"state=draft",
	"state!=draft",
	"name=John*",
	"name!=*son",
	"state=draft AND total>50000",
	"(state=draft OR state=issued) AND name=John*",
	"NOT state=draft",
	"orders",
	"labels.team=payments",
	"total>=50000*1.1",
	"created_at>=now()-7d",
	"created_at=2026-09-28",
	"created_at!=2026-09-28",
	"created_at<2026-09-28",
	"created_at<=2026-09-28",
	"created_at>2026-09-28",
	"created_at>=2026-09-28",
	"created_at=today()",
	"created_at!=today()",
	"created_at<today()",
	"created_at<=today()",
	"created_at>today()",
	"created_at>=today()",
	"created_at:2026-01-01..2026-03-31",
	"created_at:2026-01-01..today()",
	"orders@(status=shipped)",
	"orders@all(status=shipped)",
	"orders@none(status=cancelled)",
}

var placeholder = regexp.MustCompile(`\$(\d+)`)

// A statement must reference every parameter it binds, exactly once through
// $1..$n with no gaps. Postgres refuses one that does not, so a lowering that
// binds a bound it then does not use is not merely untidy — it produces a
// statement the database will not accept. `created_at<=2026-09-28` bound two
// timestamps and referenced the second alone.
func TestToSQL_BindsExactlyWhatItReferences(t *testing.T) {
	for _, q := range queries {
		t.Run(q, func(t *testing.T) {
			where, params, err := toSQL(q)
			if err != nil {
				t.Fatalf("toSQL(%q): %v", q, err)
			}
			seen := make(map[int]bool)
			for _, m := range placeholder.FindAllStringSubmatch(where, -1) {
				n, err := strconv.Atoi(m[1])
				if err != nil {
					t.Fatalf("unreadable placeholder %q", m[0])
				}
				if n < 1 || n > len(params) {
					t.Fatalf("%s references $%d, but %d parameters are bound\nWHERE: %s",
						q, n, len(params), where)
				}
				seen[n] = true
			}
			for n := 1; n <= len(params); n++ {
				if !seen[n] {
					t.Errorf("$%d is bound (%v) but never referenced\nWHERE: %s",
						n, params[n-1], where)
				}
			}
		})
	}
}

// The day lowerings, written out. A day is a half-open interval over the
// whole day, and that holds whether the day was written or came from a call —
// including at the end of a range, where stopping at the day's start would
// leave out everything that happened during it.
func TestToSQL_ADayIsTheWholeDay(t *testing.T) {
	const (
		col  = "invoices.created_at"
		day  = "CURRENT_DATE"
		next = "CURRENT_DATE + INTERVAL '1 day'"
	)
	for _, tc := range []struct{ query, want string }{
		{"created_at=2026-09-28", fmt.Sprintf("(%s >= $1 AND %s < $2)", col, col)},
		{"created_at!=2026-09-28", fmt.Sprintf("(%s < $1 OR %s >= $2)", col, col)},
		{"created_at<2026-09-28", col + " < $1"},
		{"created_at<=2026-09-28", col + " < $1"},
		{"created_at>2026-09-28", col + " >= $1"},
		{"created_at>=2026-09-28", col + " >= $1"},

		{"created_at=today()", fmt.Sprintf("(%s >= %s AND %s < %s)", col, day, col, next)},
		{"created_at!=today()", fmt.Sprintf("(%s < %s OR %s >= %s)", col, day, col, next)},
		{"created_at<=today()", col + " < " + next},
		{"created_at>today()", col + " >= " + next},

		{"created_at:2026-01-01..2026-03-31", fmt.Sprintf("(%s >= $1 AND %s < $2)", col, col)},
		{"created_at:2026-01-01..today()", fmt.Sprintf("(%s >= $1 AND %s < %s)", col, col, next)},
	} {
		t.Run(tc.query, func(t *testing.T) {
			where, _, err := toSQL(tc.query)
			if err != nil {
				t.Fatalf("toSQL(%q): %v", tc.query, err)
			}
			if where != tc.want {
				t.Errorf("\n got: %s\nwant: %s", where, tc.want)
			}
		})
	}
}

// The bounds a day literal binds, in the order the placeholders name them.
func TestToSQL_ADayBindsItsOwnBounds(t *testing.T) {
	for _, tc := range []struct {
		query string
		want  []string
	}{
		{"created_at=2026-09-28", []string{"2026-09-28", "2026-09-29"}},
		{"created_at<=2026-09-28", []string{"2026-09-29"}},
		{"created_at>2026-09-28", []string{"2026-09-29"}},
		{"created_at<2026-09-28", []string{"2026-09-28"}},
		{"created_at>=2026-09-28", []string{"2026-09-28"}},
		{"created_at:2026-01-01..2026-03-31", []string{"2026-01-01", "2026-04-01"}},
	} {
		t.Run(tc.query, func(t *testing.T) {
			_, params, err := toSQL(tc.query)
			if err != nil {
				t.Fatalf("toSQL(%q): %v", tc.query, err)
			}
			if len(params) != len(tc.want) {
				t.Fatalf("bound %d parameters %v, want %d", len(params), params, len(tc.want))
			}
			for i, want := range tc.want {
				if got := fmt.Sprintf("%v", params[i]); got[:len(want)] != want {
					t.Errorf("$%d = %v, want %s", i+1, params[i], want)
				}
			}
		})
	}
}

// A query the schema does not allow is refused, never interpolated.
func TestToSQL_RefusesWhatTheSchemaDoesNotAllow(t *testing.T) {
	for _, q := range []string{
		"secret=1",
		"state=draft AND password=x",
		"unknownFunc(name)=x",
	} {
		t.Run(q, func(t *testing.T) {
			where, _, err := toSQL(q)
			if err == nil {
				t.Fatalf("accepted %q and produced %q", q, where)
			}
		})
	}
}
