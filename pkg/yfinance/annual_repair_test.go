package yfinance

import (
	"math"
	"testing"
)

func TestBackfillAnnualRevenueFromEarnings_AlignmentAndSort(t *testing.T) {
	// Intentionally unsorted earnings + a non-positive revenue row to skip.
	earnings := []AnnualFinancial{
		{Year: 2026, Revenue: 115060300000},
		{Year: 2024, Revenue: 86760900000},
		{Year: 2023, Revenue: 0}, // must be skipped
		{Year: 2025, Revenue: 102744200000},
		{Year: 2022, Revenue: -500}, // must be skipped
	}
	ar := []AnnualMetric{
		{Date: "2024-03-31", Value: 14757500000},
		{Date: "2025-03-31", Value: 16172100000},
		{Date: "2026-03-31", Value: 23432000000},
	}

	got := backfillAnnualRevenueFromEarnings("NSE:DEEPAKFERT", earnings, ar)
	if len(got) != 3 {
		t.Fatalf("expected 3 backfilled entries, got %d: %+v", len(got), got)
	}
	// Must be sorted ascending (oldest -> newest).
	wantDates := []string{"2024-03-31", "2025-03-31", "2026-03-31"}
	for i, wd := range wantDates {
		if got[i].Date != wd {
			t.Fatalf("idx %d: got date %s, want %s", i, got[i].Date, wd)
		}
	}

	f := &Fundamentals{
		AnnualRevenue:            got,
		AnnualAccountsReceivable: ar,
	}
	passed, dsoPrev, dsoLatest := CalculateDSO(f)
	if passed {
		t.Fatalf("expected DSO deterioration (passed=false) for DEEPAKFERT, got true")
	}
	dsoDelta := ((dsoLatest - dsoPrev) / dsoPrev) * 100.0
	if math.Abs(dsoDelta-29.38) > 0.5 {
		t.Fatalf("expected DSO delta ~+29.4%%, got %+.2f%% (prev=%.2f, latest=%.2f)", dsoDelta, dsoPrev, dsoLatest)
	}
}

func TestBackfillAnnualRevenueFromEarnings_DuplicateFiscalYearEndPicksLatest(t *testing.T) {
	earnings := []AnnualFinancial{
		{Year: 2024, Revenue: 1000},
		{Year: 2025, Revenue: 1200},
	}
	// Transitional 15-month fiscal year-end produces two dates in 2025.
	sibling := []AnnualMetric{
		{Date: "2024-12-31", Value: 100},
		{Date: "2025-03-31", Value: 110},
		{Date: "2025-12-31", Value: 120},
	}

	got := backfillAnnualRevenueFromEarnings("NSE:ABB", earnings, sibling)
	if len(got) != 2 {
		t.Fatalf("expected 2 entries, got %d: %+v", len(got), got)
	}
	if got[0].Date != "2024-12-31" || got[1].Date != "2025-12-31" {
		t.Fatalf("expected latest date per year [2024-12-31, 2025-12-31], got [%s, %s]", got[0].Date, got[1].Date)
	}
}

func TestCalculateDSO_YearPrefixFallback(t *testing.T) {
	f := &Fundamentals{
		AnnualRevenue: []AnnualMetric{
			{Date: "2025", Value: 1000},
			{Date: "2026", Value: 1000},
		},
		AnnualAccountsReceivable: []AnnualMetric{
			{Date: "2025-03-31", Value: 100},
			{Date: "2026-03-31", Value: 130},
		},
	}
	passed, dsoPrev, dsoLatest := CalculateDSO(f)
	if passed {
		t.Fatalf("expected DSO deterioration via year-prefix fallback")
	}
	if dsoPrev <= 0 || dsoLatest <= dsoPrev {
		t.Fatalf("unexpected DSO values: prev=%.2f latest=%.2f", dsoPrev, dsoLatest)
	}
}

func TestMergeAnnualSeriesCarryForward(t *testing.T) {
	cached := &Fundamentals{
		AnnualRevenue:            []AnnualMetric{{Date: "2026-03-31", Value: 1}},
		AnnualGrossProfit:        []AnnualMetric{{Date: "2026-03-31", Value: 2}},
		AnnualNetPPE:             []AnnualMetric{{Date: "2026-03-31", Value: 3}},
		AnnualAccountsReceivable: []AnnualMetric{{Date: "2026-03-31", Value: 4}},
		AnnualCapEx:              []AnnualMetric{{Date: "2026-03-31", Value: 5}},
		AnnualOperatingIncome:    []AnnualMetric{{Date: "2026-03-31", Value: 6}},
		AnnualTotalAssets:        []AnnualMetric{{Date: "2026-03-31", Value: 7}},
		AnnualCurrentLiabilities: []AnnualMetric{{Date: "2026-03-31", Value: 8}},
		AnnualInterestExpense:    []AnnualMetric{{Date: "2026-03-31", Value: 9}},
		AnnualOperatingCashFlow:  []AnnualMetric{{Date: "2026-03-31", Value: 10}},
		AnnualFreeCashFlow:       []AnnualMetric{{Date: "2026-03-31", Value: 11}},
	}
	fresh := &Fundamentals{
		// Keep one fresh series to verify it is NOT overwritten.
		AnnualOperatingIncome: []AnnualMetric{{Date: "2026-03-31", Value: 999}},
	}

	carried := mergeAnnualSeriesCarryForward(fresh, cached)
	if len(carried) != 10 {
		t.Fatalf("expected 10 carried-forward series, got %d: %v", len(carried), carried)
	}
	if fresh.AnnualOperatingIncome[0].Value != 999 {
		t.Fatalf("expected fresh AnnualOperatingIncome=999 preserved, got %v", fresh.AnnualOperatingIncome[0].Value)
	}
	if len(fresh.AnnualRevenue) != 1 || fresh.AnnualRevenue[0].Value != 1 {
		t.Fatalf("expected cached AnnualRevenue carried forward, got %+v", fresh.AnnualRevenue)
	}
	if len(fresh.AnnualTotalAssets) != 1 || fresh.AnnualTotalAssets[0].Value != 7 {
		t.Fatalf("expected cached AnnualTotalAssets carried forward, got %+v", fresh.AnnualTotalAssets)
	}
	if len(fresh.AnnualFreeCashFlow) != 1 || fresh.AnnualFreeCashFlow[0].Value != 11 {
		t.Fatalf("expected cached AnnualFreeCashFlow carried forward, got %+v", fresh.AnnualFreeCashFlow)
	}
}

func TestCalculateDSO_NearZeroBaseFloor(t *testing.T) {
	// Near-zero base-year DSO (~0.2 days, like ANANDRATHI) must be skipped cleanly.
	nearZero := &Fundamentals{
		AnnualRevenue: []AnnualMetric{
			{Date: "2025-03-31", Value: 10000},
			{Date: "2026-03-31", Value: 10000},
		},
		AnnualAccountsReceivable: []AnnualMetric{
			{Date: "2025-03-31", Value: 5.5}, // ~0.20 days DSO
			{Date: "2026-03-31", Value: 2700},
		},
	}
	if passed, dsoPrev, dsoLatest := CalculateDSO(nearZero); passed || dsoPrev != 0 || dsoLatest != 0 {
		t.Fatalf("expected near-zero base DSO skipped (false, 0, 0), got (%v, %.2f, %.2f)", passed, dsoPrev, dsoLatest)
	}

	// Normal base-year DSO (~23.4 days, like HONASA) must still be evaluated.
	normal := &Fundamentals{
		AnnualRevenue: []AnnualMetric{
			{Date: "2025-03-31", Value: 10000},
			{Date: "2026-03-31", Value: 10000},
		},
		AnnualAccountsReceivable: []AnnualMetric{
			{Date: "2025-03-31", Value: 640}, // ~23.36 days DSO
			{Date: "2026-03-31", Value: 829}, // ~30.26 days DSO (+29.5%)
		},
	}
	passed, dsoPrev, dsoLatest := CalculateDSO(normal)
	if passed {
		t.Fatalf("expected HONASA-style DSO spike to return passed=false")
	}
	if dsoPrev < 20.0 || dsoLatest <= dsoPrev {
		t.Fatalf("unexpected normal DSO values: prev=%.2f latest=%.2f", dsoPrev, dsoLatest)
	}
}
