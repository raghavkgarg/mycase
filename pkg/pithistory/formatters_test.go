package pithistory

import (
	"testing"
)

func TestFormatCompactSector(t *testing.T) {
	cases := []struct {
		input string
		want  string
	}{
		{"Consumer Defensive", "Cons Def"},
		{"Cons Defensive", "Cons Def"},
		{"Consumer Cyclical", "Cons Cyc"},
		{"Cons Cyclical", "Cons Cyc"},
		{"Financial Services", "Fin Serv"},
		{"Financial Serv", "Fin Serv"},
		{"Financial", "Fin Serv"},
		{"Communication Services", "Comm"},
		{"Communication", "Comm"},
		{"Basic Materials", "Basic"},
		{"Basic Mat", "Basic"},
		{"Healthcare", "Health"},
		{"Industrials", "Indust"},
		{"Technology", "Tech"},
		{"Real Estate", "Real Est"},
		{"Energy", "Energy"},
		{"Utilities", "Util"},
		{"SomethingVeryLong", "Somethi."},
	}

	for _, c := range cases {
		got := formatCompactSector(c.input)
		if got != c.want {
			t.Errorf("formatCompactSector(%q) = %q; want %q", c.input, got, c.want)
		}
		if len(got) > 8 {
			t.Errorf("formatCompactSector(%q) exceeded 8 chars: length %d (%q)", c.input, len(got), got)
		}
	}
}

func TestFormatConciseBottleneck_EdgeCases(t *testing.T) {
	cases := []struct {
		input string
		want  string
	}{
		{"", "Stage-1 Qualified"},
		{"Stage-1 Qualified", "Stage-1 Qualified"},
		{"Some Random Unhandled Rejection Reason That Is Longer Than Twenty Eight Characters", "Some Random Unhandled Rej..."},
		{"Base duration too short (3 weeks < 4 weeks required base)", "Base: 3w < 4w"},
		{"Cash Flow Quality (CFO < 0.25 × PAT)", "Weak Cash Flow (CFO < 0.25 × PAT)"},
		{"High Debt/Equity (1.80 >= 1.50 cap)", "High Debt/Eq (1.80 >= 1.5)"},
		{"Financial ROE (8.5% < 12.0%)", "Low Financial ROE (< 12%)"},
	}

	for _, c := range cases {
		got := formatConciseBottleneck(c.input)
		if got != c.want {
			t.Errorf("formatConciseBottleneck(%q) = %q; want %q", c.input, got, c.want)
		}
		if len(got) > 35 { // Most are <= 28, Cash Flow exception is 34
			t.Errorf("formatConciseBottleneck(%q) length too large: %d", c.input, len(got))
		}
	}
}
