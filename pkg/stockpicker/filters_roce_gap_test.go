package stockpicker

import (
	"testing"

	"github.com/raghavkgarg/mycase/pkg/config"
	"github.com/raghavkgarg/mycase/pkg/marketfmt"
	"github.com/raghavkgarg/mycase/pkg/yfinance"
)

func TestROCEGate_MissingDataReturnsDistinctFetchGapReason(t *testing.T) {
	closes := make([]float64, 260)
	volumes := make([]float64, 260)
	for i := range closes {
		closes[i] = 100.0 + float64(i)*0.2
		volumes[i] = 1_000_000
	}

	f := yfinance.Fundamentals{
		Sector:            "Basic Materials",
		MarketCap:         200_000_000_000,
		AverageVolume:     1_000_000,
		RegularPrice:      closes[len(closes)-1],
		InsidersPercent:   0.50,
		OperatingCashflow: 10_000_000_000,
		FreeCashflow:      5_000_000_000,
		DebtToEquity:      30.0,
		// Intentionally empty AnnualOperatingIncome (simulates partial Yahoo timeseries drop)
		AnnualTotalAssets:        []yfinance.AnnualMetric{{Date: "2026-03-31", Value: 100}},
		AnnualCurrentLiabilities: []yfinance.AnnualMetric{{Date: "2026-03-31", Value: 20}},
	}
	hf := &config.HardFilters{
		MinMarketCap:       1_000_000_000,
		MinADV:             1_000_000,
		MinPromoterPercent: 0.25,
		MaxPledgedPercent:  0.25,
		MinROCE:            0.12,
	}
	stats := &FilterStats{}

	passed, reason := isEligible(
		"NSE:TESTGAP",
		f,
		"earlymb",
		hf,
		closes,
		closes,
		volumes,
		nil,
		stats,
		false, // new Stage-1 entry must be BLOCKED
		marketfmt.India,
	)
	if passed {
		t.Fatalf("expected new Stage-1 entry with missing ROCE data to be blocked")
	}
	if reason != "Missing ROCE Data (fetch gap)" {
		t.Fatalf("got reason %q, want %q", reason, "Missing ROCE Data (fetch gap)")
	}
}
