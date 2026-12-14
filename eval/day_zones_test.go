package eval

import (
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"
	"time"
	_ "time/tzdata" // so LoadLocation works where the OS ships no zone files
)

// midnightZones are zones that have moved their clock at midnight. They are
// the fallback when the machine has no zone directory to read — Windows —
// so the sweep below still has something to sweep there.
var midnightZones = []string{
	"America/Araguaina", "America/Argentina/Buenos_Aires", "America/Asuncion",
	"America/Bahia", "America/Campo_Grande", "America/Cuiaba", "America/Havana",
	"America/Santiago", "America/Sao_Paulo", "Africa/Cairo", "Asia/Amman",
	"Asia/Beirut", "Asia/Damascus", "Asia/Gaza", "Asia/Hebron", "Asia/Tehran",
	"America/Lima", "America/Managua", "Pacific/Pitcairn",
}

// knownZones lists every zone this machine can name, falling back to the ones
// known to move at midnight.
func knownZones(t *testing.T) []string {
	t.Helper()
	var root string
	for _, r := range []string{"/usr/share/zoneinfo", "/var/db/timezone/zoneinfo"} {
		if resolved, err := filepath.EvalSymlinks(r); err == nil {
			root = resolved
			break
		}
	}
	if root == "" {
		return midnightZones
	}
	zones := zonesUnder(root, "")
	if len(zones) < len(midnightZones) {
		return midnightZones
	}
	return zones
}

// zonesUnder reads a zone directory, skipping what it cannot read: a
// directory this process has no rights to is some zones missing from the
// sweep, which the caller's count check catches, and not a reason to fail.
//
// posix/ and right/ are alternate readings of the same zones (right/ counts
// leap seconds). A name nested under them, such as right/Pacific/Apia, does
// not have prefix "right", so the skip has to cover the whole tree or the
// sweep treats leap-second time as a calendar and fails every shift that
// crosses one.
func zonesUnder(root, prefix string) []string {
	if prefix == "posix" || prefix == "right" ||
		strings.HasPrefix(prefix, "posix/") || strings.HasPrefix(prefix, "right/") {
		return nil
	}
	entries, err := os.ReadDir(filepath.Join(root, prefix))
	if err != nil {
		return nil
	}
	var zones []string
	for _, e := range entries {
		name := path.Join(prefix, e.Name())
		if e.IsDir() {
			zones = append(zones, zonesUnder(root, name)...)
			continue
		}
		if strings.ContainsRune(e.Name(), '.') {
			continue
		}
		if _, err := time.LoadLocation(name); err == nil {
			zones = append(zones, name)
		}
	}
	return zones
}

// oddMidnights are the days of a zone whose midnight misbehaves: the days
// that have none, and the days that have two. They are the only days a shift
// that steps with the wall clock can get wrong, and there are a few hundred
// of them rather than ten million.
func oddMidnights(loc *time.Location, from, to int) []time.Time {
	var odd []time.Time
	for y := from; y <= to; y++ {
		for mo := time.January; mo <= time.December; mo++ {
			for d := 1; d <= 31; d++ {
				noon := time.Date(y, mo, d, 12, 0, 0, 0, loc)
				if ny, nm, nd := noon.Date(); ny != y || nm != mo || nd != d {
					continue // not a date this calendar has
				}
				mid := time.Date(y, mo, d, 0, 0, 0, 0, loc)
				my, mm, md := mid.Date()
				missing := my != y || mm != mo || md != d
				twice := false
				if !missing {
					b := mid.Add(-time.Nanosecond)
					by, bm, bd := b.Date()
					twice = by == y && bm == mo && bd == d
				}
				if missing || twice {
					odd = append(odd, noon)
				}
			}
		}
	}
	return odd
}

// nthBusinessDay is an independent oracle: it counts calendar dates from a
// noon anchor, which no clock change can disturb, and never touches the code
// under test.
func nthBusinessDay(from time.Time, n int) time.Time {
	step, left := 1, n
	if n < 0 {
		step, left = -1, -n
	}
	at := from
	for left > 0 {
		y, m, d := at.Date()
		at = time.Date(y, m, d+step, 12, 0, 0, 0, at.Location())
		if w := at.Weekday(); w != time.Saturday && w != time.Sunday {
			left--
		}
	}
	return at
}

// A business-day shift lands on the date it counted to, in every zone, across
// every day whose midnight misbehaves.
//
// This exists because the claim it replaces was wrong. The first fix here
// left addBusinessDays stepping with time.Time.AddDate on the reasoning that
// the days losing their midnight are Sundays, so a step that normalises back
// onto the Saturday is not a business day either and the count comes out the
// same. That holds in Chile. It does not hold in Brazil, which sprang forward
// at midnight on a Tuesday in 2004, and the sweep below finds 383 wrong dates
// without the fix — some of them off by three days.
func TestDayFunction_BusinessDaysLandOnTheirDateInEveryZone(t *testing.T) {
	zones := knownZones(t)
	if len(zones) < len(midnightZones) {
		t.Fatalf("only %d zones available; the sweep would prove nothing", len(zones))
	}

	odd, checked := 0, 0
	for _, z := range zones {
		loc, err := time.LoadLocation(z)
		if err != nil {
			continue
		}
		for _, day := range oddMidnights(loc, 1990, 2040) {
			odd++
			y, m, d := day.Date()
			// Start either side of the odd day as well as on it, so the walk
			// steps through it rather than only from it.
			for offset := -8; offset <= 2; offset++ {
				from := startOfDay(time.Date(y, m, d+offset, 12, 0, 0, 0, loc))
				for _, n := range []int{1, 2, 3, 6, 10, -1, -2, -6} {
					got, err := fnAddBusinessDays(from, n)
					if err != nil {
						t.Fatalf("%s %s n=%d: %v", z, from.Format("2006-01-02"), n, err)
					}
					at, ok := got.(time.Time)
					if !ok {
						t.Fatalf("%s: got %T, want time.Time", z, got)
					}
					checked++
					want := nthBusinessDay(from, n)
					if at.Format("2006-01-02") != want.Format("2006-01-02") {
						t.Errorf("%s from %s, %d business days: landed on %s, want %s",
							z, from.Format("2006-01-02"), n,
							at.Format("2006-01-02"), want.Format("2006-01-02"))
					}
				}
			}
		}
	}
	if odd == 0 {
		t.Fatal("no day with an odd midnight found; the sweep proved nothing")
	}
	t.Logf("%d zones, %d days with an odd midnight, %d shifts checked", len(zones), odd, checked)
}
