package pithistory

import (
	"strings"
	"time"
)

// ParseEarningsDates extracts past and upcoming announcement dates from a ResultPrevComing string.
// Formats handled: "05-11-26", "28-07-26 -> 06-11-26", "06-11-2026", "2026-11-06".
func ParseEarningsDates(raw string) (pastDate, upcomingDate *time.Time, err error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "N/A" || raw == "-" {
		return nil, nil, nil
	}

	parts := strings.Split(raw, "->")
	if len(parts) == 2 {
		if p, ok := parseDateStr(parts[0]); ok {
			pastDate = &p
		}
		if u, ok := parseDateStr(parts[1]); ok {
			upcomingDate = &u
		}
	} else if len(parts) == 1 {
		if p, ok := parseDateStr(parts[0]); ok {
			pastDate = &p
		}
	}
	return pastDate, upcomingDate, nil
}

func parseDateStr(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	if s == "" || s == "N/A" || s == "-" {
		return time.Time{}, false
	}
	layouts := []string{"02-01-06", "02-01-2006", "2006-01-02", "02/01/2006", "02/01/06"}
	for _, l := range layouts {
		if t, err := time.Parse(l, s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// IsEarningsEvent checks if an earnings announcement falls within [-1, +3] calendar days of asOf.
// The +3 ceiling accommodates Friday post-market announcements evaluated during Monday PIT runs.
func IsEarningsEvent(earnInfo string, asOf time.Time) bool {
	past, upcoming, err := ParseEarningsDates(earnInfo)
	if err != nil {
		return false
	}

	checkProximity := func(t *time.Time) bool {
		if t == nil {
			return false
		}
		diffHours := asOf.Sub(*t).Hours()
		diffDays := int(diffHours / 24.0)
		return diffDays >= -1 && diffDays <= 3
	}

	return checkProximity(past) || checkProximity(upcoming)
}

