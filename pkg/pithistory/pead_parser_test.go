package pithistory

import (
	"testing"
	"time"
)

func TestParseEarningsDates(t *testing.T) {
	tests := []struct {
		name         string
		raw          string
		wantPast     string
		wantUpcoming string
	}{
		{
			name:         "empty string",
			raw:          "",
			wantPast:     "",
			wantUpcoming: "",
		},
		{
			name:         "N/A string",
			raw:          "N/A",
			wantPast:     "",
			wantUpcoming: "",
		},
		{
			name:         "dash string",
			raw:          "-",
			wantPast:     "",
			wantUpcoming: "",
		},
		{
			name:         "single date 2-digit year",
			raw:          "05-11-26",
			wantPast:     "2026-11-05",
			wantUpcoming: "",
		},
		{
			name:         "single date 4-digit year",
			raw:          "05-11-2026",
			wantPast:     "2026-11-05",
			wantUpcoming: "",
		},
		{
			name:         "range with N/A upcoming",
			raw:          "05-11-26 -> N/A",
			wantPast:     "2026-11-05",
			wantUpcoming: "",
		},
		{
			name:         "range with both dates",
			raw:          "28-07-26 -> 06-11-26",
			wantPast:     "2026-07-28",
			wantUpcoming: "2026-11-06",
		},
		{
			name:         "range with 4-digit upcoming",
			raw:          "03-11-26 -> 21-01-2027",
			wantPast:     "2026-11-03",
			wantUpcoming: "2027-01-21",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p, u, err := ParseEarningsDates(tc.raw)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			var pStr, uStr string
			if p != nil {
				pStr = p.Format("2006-01-02")
			}
			if u != nil {
				uStr = u.Format("2006-01-02")
			}
			if pStr != tc.wantPast {
				t.Errorf("pastDate: got %q, want %q", pStr, tc.wantPast)
			}
			if uStr != tc.wantUpcoming {
				t.Errorf("upcomingDate: got %q, want %q", uStr, tc.wantUpcoming)
			}
		})
	}
}

func TestIsEarningsEvent(t *testing.T) {
	asOf, _ := time.Parse("2006-01-02", "2026-11-06")

	// Friday is 2026-11-06, Monday is 2026-11-09
	mondayAsOf, _ := time.Parse("2006-01-02", "2026-11-09")

	tests := []struct {
		name     string
		earnInfo string
		asOf     time.Time
		want     bool
	}{
		{
			name:     "same day announcement",
			earnInfo: "28-07-26 -> 06-11-26",
			asOf:     asOf,
			want:     true,
		},
		{
			name:     "previous evening announcement (T-1)",
			earnInfo: "05-11-26 -> N/A",
			asOf:     asOf,
			want:     true,
		},
		{
			name:     "next day scheduled announcement (T+1)",
			earnInfo: "07-11-26",
			asOf:     asOf,
			want:     true,
		},
		{
			name:     "Friday post-market checked on Monday (3-day diff)",
			earnInfo: "06-11-26",
			asOf:     mondayAsOf,
			want:     true,
		},
		{
			name:     "stale date (10 days ago)",
			earnInfo: "26-10-26",
			asOf:     asOf,
			want:     false,
		},
		{
			name:     "far future date",
			earnInfo: "03-11-26 -> 21-01-27",
			asOf:     asOf, // 2026-11-06 vs past 2026-11-03 (3 days ago)
			want:     true, // 3 days ago is within [-1, +3]!
		},
		{
			name:     "too old past date (5 days ago)",
			earnInfo: "01-11-26 -> 21-01-27",
			asOf:     asOf, // 2026-11-06 vs past 2026-11-01 (5 days)
			want:     false,
		},
		{
			name:     "empty info",
			earnInfo: "",
			asOf:     asOf,
			want:     false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := IsEarningsEvent(tc.earnInfo, tc.asOf)
			if got != tc.want {
				t.Errorf("IsEarningsEvent(%q, %s) = %v, want %v", tc.earnInfo, tc.asOf.Format("2006-01-02"), got, tc.want)
			}
		})
	}
}

