package stockpicker

import (
	"testing"
	"time"

	"github.com/raghavkgarg/mycase/pkg/yfinance"
)

func TestSliceHistoryAsOf_ZeroFutureLeakage(t *testing.T) {
	utc := time.UTC
	mkTS := func(d string) int64 {
		parsed, err := time.Parse("2006-01-02", d)
		if err != nil {
			t.Fatalf("parse date: %v", err)
		}
		return parsed.Add(9 * time.Hour).Unix()
	}

	fullHistory := map[string]*yfinance.HistoricalData{
		"NSE:ALPHA": {
			Timestamps: []int64{mkTS("2026-10-01"), mkTS("2026-10-05"), mkTS("2026-10-06")},
			Opens:      []float64{100, 105, 500},
			Closes:     []float64{101, 106, 510},
			Volumes:    []float64{1000, 1100, 99999},
		},
		"NSE:IPOONLY": {
			Timestamps: []int64{mkTS("2026-10-05"), mkTS("2026-10-06")},
			Opens:      []float64{50, 55},
			Closes:     []float64{51, 56},
			Volumes:    []float64{500, 600},
		},
	}

	active, failed := sliceHistoryMapAsOf(fullHistory, []string{"NSE:ALPHA", "NSE:IPOONLY"}, nil, "2026-10-05", utc)
	if len(active) != 1 || active[0] != "NSE:ALPHA" {
		t.Fatalf("expected only NSE:ALPHA active <= 2026-10-05, got active=%v failed=%v", active, failed)
	}
	if len(failed) != 1 || failed[0] != "NSE:IPOONLY" {
		t.Errorf("expected NSE:IPOONLY dropped with <2 bars on 2026-10-05, got failed=%v", failed)
	}
	alpha := fullHistory["NSE:ALPHA"]
	if len(alpha.Closes) != 2 || alpha.Closes[len(alpha.Closes)-1] != 106 {
		t.Errorf("expected NSE:ALPHA truncated at 2026-10-05 close=106, got %v", alpha.Closes)
	}
}

func TestEffectiveHistoryRange(t *testing.T) {
	now := time.Date(2026, 11, 11, 12, 0, 0, 0, time.UTC)
	if got := effectiveHistoryRange("1y", "2026-11-09", now); got != "1y" {
		t.Errorf("recent date should keep 1y, got %s", got)
	}
	if got := effectiveHistoryRange("1y", "2026-10-15", now); got != "2y" {
		t.Errorf("older historical AsOfDate (>7d) should widen 1y -> 2y, got %s", got)
	}
	if got := effectiveHistoryRange("5y", "2026-01-01", now); got != "5y" {
		t.Errorf("explicit 5y must remain unchanged, got %s", got)
	}
}

