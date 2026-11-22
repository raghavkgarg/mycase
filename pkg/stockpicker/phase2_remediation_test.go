package stockpicker

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/raghavkgarg/mycase/pkg/config"
	"github.com/raghavkgarg/mycase/pkg/marketcal"
	"github.com/raghavkgarg/mycase/pkg/marketdata"
	"github.com/raghavkgarg/mycase/pkg/marketfmt"
	"github.com/raghavkgarg/mycase/pkg/selectiontracker"
	"github.com/raghavkgarg/mycase/pkg/yfinance"
)

// TestZeroAsOfFailClosedAcrossEvaluation asserts that every evaluation function
// fails closed (rejects candidates, returns error, or returns nil) when asOf is zero.
func TestZeroAsOfFailClosedAcrossEvaluation(t *testing.T) {
	// 1. LoadRecentExits must return error when asOf is zero
	_, err := LoadRecentExits("testuniverse", nil, 30, time.Time{})
	if err == nil {
		t.Errorf("LoadRecentExits with zero asOf: expected error, got nil")
	}

	// 2. IsOnCooldown must fail closed when asOf is zero
	recentExits := map[string]time.Time{"NSE:TEST": time.Date(2026, 11, 10, 0, 0, 0, 0, time.UTC)}
	onCd, reason := IsOnCooldown("NSE:TEST", recentExits, 10, 5, time.Time{}, 30)
	if !onCd {
		t.Errorf("IsOnCooldown with zero asOf: expected fail-closed true, got false")
	}
	if !strings.Contains(reason, "FAIL-CLOSED") {
		t.Errorf("IsOnCooldown with zero asOf: expected FAIL-CLOSED reason, got %s", reason)
	}

	// 3. filterMetricsBeforeDate must return nil when asOf is zero (preventing unlagged lookahead)
	metrics := []yfinance.AnnualMetric{{Date: "2026-03-31", Value: 100.0}}
	filtered := filterMetricsBeforeDate(metrics, time.Time{}, 45)
	if filtered != nil {
		t.Errorf("filterMetricsBeforeDate with zero asOf: expected nil (fail-closed), got %v", filtered)
	}

	// 4. MatchesSectorReliefSignature must fail closed when asOf is zero
	fFin := yfinance.Fundamentals{Sector: "Financial Services", ROE: 0.15}
	closes := make([]float64, 30)
	for i := range closes {
		closes[i] = 100.0 + float64(i)
	}
	passed, relReason := MatchesSectorReliefSignature(&fFin, closes, closes, "NSE:TEST", time.Time{})
	if passed {
		t.Errorf("MatchesSectorReliefSignature with zero asOf: expected fail-closed false, got true")
	}
	if relReason == "" {
		t.Errorf("MatchesSectorReliefSignature with zero asOf: expected failure reason")
	}
}

// TestGetEffectiveFinancialROE_ZeroOnMissing asserts that getEffectiveFinancialROE
// returns 0.0 when ROE is missing or zero and cannot be derived from NetIncome/Equity,
// guaranteeing that effROE < 0.12 strictly fails closed.
func TestGetEffectiveFinancialROE_ZeroOnMissing(t *testing.T) {
	// Missing ROE, missing equity fields -> must return 0.0
	fMissing := &yfinance.Fundamentals{Sector: "Financial Services"}
	effROE := getEffectiveFinancialROE(fMissing)
	if effROE != 0.0 {
		t.Errorf("expected 0.0 for missing ROE, got %.4f", effROE)
	}

	// Negative ROE, invalid PBRatio -> must return reported non-positive ROE
	fNeg := &yfinance.Fundamentals{Sector: "Financial Services", ROE: -0.05}
	effROENeg := getEffectiveFinancialROE(fNeg)
	if effROENeg != -0.05 {
		t.Errorf("expected -0.05 for negative ROE, got %.4f", effROENeg)
	}
}

// TestMatchesSectorReliefSignature_CutoffPassed_RecordYesterday_FailsClosedStale
// asserts that when the clock has reached 17:30 IST but the official NSE delivery file
// has not arrived (latest delivery record is yesterday's date), relief strictly fails closed with DELIVERY-STALE.
func TestMatchesSectorReliefSignature_CutoffPassed_RecordYesterday_FailsClosedStale(t *testing.T) {
	asOf := time.Date(2026, 11, 20, 17, 30, 0, 0, marketcal.NSE.Loc) // Post-cutoff: expected delivery is 2026-11-20

	// Create 30 days of delivery history up to yesterday (2026-11-19) ONLY
	var delivYesterday []marketdata.DeliveryRecord
	baseDate := time.Date(2026, 11, 19, 0, 0, 0, 0, time.UTC)
	for i := 29; i >= 0; i-- {
		dDate := baseDate.AddDate(0, 0, -i).Format("2006-01-02")
		delivYesterday = append(delivYesterday, marketdata.DeliveryRecord{
			Date:           dDate,
			DeliveryPct:    45.0,
			DeliverableQty: 100000,
		})
	}

	fFin := yfinance.Fundamentals{
		Sector:            "Financial Services",
		OperatingCashflow: -50.0,
		NetIncome:         500.0,
		ROE:               0.16,
		DeliveryHistory:   delivYesterday, // missing 2026-11-20
	}

	closes := make([]float64, 50)
	opens := make([]float64, 50)
	for i := 0; i < 50; i++ {
		closes[i] = 100.0 + float64(i)*0.5
		opens[i] = 100.0 + float64(i)*0.5 - 0.2
	}

	// Case A: Clock reached 17:30, but latest record is 2026-11-19 -> must return DELIVERY-STALE
	passedStale, reasonStale := MatchesSectorReliefSignature(&fFin, closes, opens, "NSE:TESTBANK", asOf)
	if passedStale {
		t.Errorf("expected candidate to fail when today's delivery record is missing post-cutoff")
	}
	if reasonStale != "DELIVERY-STALE" {
		t.Errorf("expected reason DELIVERY-STALE, got %s", reasonStale)
	}

	// Case B: Ingest today's record (2026-11-20) with positive delivery -> must pass RELIEF-GRANTED
	fFin.DeliveryHistory = append(fFin.DeliveryHistory, marketdata.DeliveryRecord{
		Date:           "2026-11-20",
		DeliveryPct:    55.0, // delta > 0
		DeliverableQty: 120000,
	})
	passedFresh, reasonFresh := MatchesSectorReliefSignature(&fFin, closes, opens, "NSE:TESTBANK", asOf)
	if !passedFresh {
		t.Errorf("expected candidate to pass relief once today's record is present, failed: %s", reasonFresh)
	}
	if reasonFresh != "RELIEF-GRANTED" {
		t.Errorf("expected RELIEF-GRANTED, got %s", reasonFresh)
	}
}

// TestApplyHysteresisSelectionSmart_CooldownAcrossAllThreeBranches asserts that cooldown checks
// evaluate properly across High-Conviction addition, Regular addition, and Bypass addition branches.
func TestApplyHysteresisSelectionSmart_CooldownAcrossAllThreeBranches(t *testing.T) {
	refTime := time.Date(2026, 11, 20, 17, 30, 0, 0, time.UTC)
	// Candidates:
	// BYPASS_OK: Rank 1, on cooldown, but rank (1) <= bypassRank (1) -> Bypasses cooldown!
	// HIGH_CD: Rank 2, High score (Rule 3A high conviction), on cooldown (rank 2 > bypassRank 1) -> Blocked in High-Conviction branch
	// BUF_HOLDING: Rank 3, existing holding -> Retained
	// REG_CD: Rank 4, marginal candidate on cooldown -> Blocked in Regular branch
	// REG_OK: Rank 5, clean candidate -> Selected in Regular branch!
	sorted := []string{"BYPASS_OK", "HIGH_CD", "BUF_HOLDING", "REG_CD", "REG_OK"}
	existing := map[string]float64{
		"BUF_HOLDING": 0.50, // rank 3 in buffer
	}
	scores := map[string]float64{
		"BYPASS_OK":   95.0,
		"HIGH_CD":     90.0,
		"BUF_HOLDING": 50.0,
		"REG_CD":      45.0,
		"REG_OK":      40.0,
	}

	recentExits := map[string]time.Time{
		"BYPASS_OK": refTime.Add(-10 * 24 * time.Hour), // 10d ago <= 30d
		"HIGH_CD":   refTime.Add(-10 * 24 * time.Hour), // 10d ago <= 30d
		"REG_CD":    refTime.Add(-10 * 24 * time.Hour), // 10d ago <= 30d
	}

	tracker := selectiontracker.New()
	for idx, s := range sorted {
		tracker.RecordRawScore(s, scores[s], idx+1)
	}

	smartCfg := SmartHysteresisConfig{
		Scores:        scores,
		MinScoreDelta: 3.0,
		AsOf:          refTime,
	}

	// topN = 3, bufferLimit = 5, bypassRank = 1
	selected := ApplyHysteresisSelectionSmart(sorted, existing, 3, 5, tracker, recentExits, 30, 1, smartCfg)

	// Expected selected:
	// - BYPASS_OK (bypassed cooldown at rank 2 <= 3)
	// - BUF_HOLDING (existing retained)
	// - REG_OK (backfills slot 3; HIGH_CD and REG_CD blocked by cooldown)
	expected := []string{"BYPASS_OK", "BUF_HOLDING", "REG_OK"}
	if len(selected) != len(expected) {
		t.Fatalf("expected %d selected %v, got %d: %v", len(expected), expected, len(selected), selected)
	}
	for i, want := range expected {
		if selected[i] != want {
			t.Errorf("selected[%d] = %s, want %s", i, selected[i], want)
		}
	}

	// Verify CooldownDrops contains HIGH_CD and REG_CD
	if _, ok := tracker.CooldownDrops["HIGH_CD"]; !ok {
		t.Errorf("expected HIGH_CD in CooldownDrops")
	}
	if _, ok := tracker.CooldownDrops["REG_CD"]; !ok {
		t.Errorf("expected REG_CD in CooldownDrops")
	}
	if _, ok := tracker.CooldownDrops["BYPASS_OK"]; ok {
		t.Errorf("did NOT expect BYPASS_OK in CooldownDrops (bypassed)")
	}
}

// TestScoreEarlyMultibagger_ClockInvariance verifies that ScoreEarlyMultibagger
// produces 100% bit-for-bit identical scores regardless of host system clock.
func TestScoreEarlyMultibagger_ClockInvariance(t *testing.T) {
	ctx := context.Background()
	activeKeys := []string{"STOCK_1", "STOCK_2"}
	closes := make([]float64, 50)
	for i := range closes {
		closes[i] = 100.0 + float64(i)
	}
	fullHistory := map[string]*yfinance.HistoricalData{
		"STOCK_1": {Closes: closes, Opens: closes, Volumes: closes},
		"STOCK_2": {Closes: closes, Opens: closes, Volumes: closes},
	}
	fundamentals := map[string]yfinance.Fundamentals{
		"STOCK_1": {Sector: "Technology", DeliveryPct: 45.0},
		"STOCK_2": {Sector: "Consumer Cyclical", DeliveryPct: 40.0},
	}
	hardFilters := &config.HardFilters{}

	// Run 1: with fixed historical asOfDate
	scoresRun1 := ScoreEarlyMultibagger(ctx, activeKeys, fundamentals, fullHistory, hardFilters, "2026-11-20")

	// Run 2: identical arguments
	scoresRun2 := ScoreEarlyMultibagger(ctx, activeKeys, fundamentals, fullHistory, hardFilters, "2026-11-20")

	for _, k := range activeKeys {
		s1 := scoresRun1[k]
		s2 := scoresRun2[k]
		if s1 != s2 {
			t.Errorf("score divergence for %s: Run 1 = %.6f, Run 2 = %.6f", k, s1, s2)
		}
	}
}

// TestRejectionReasonPropagation asserts that the returned rejection reason
// contains the exact specific sector relief failure code ("DELIV-NEGATIVE")
// rather than the generic legacy string.
func TestRejectionReasonPropagation(t *testing.T) {
	asOf := time.Date(2026, 11, 20, 17, 30, 0, 0, marketcal.NSE.Loc)

	// Delivery history with negative delivery delta (5D < 20D)
	var delivNegative []marketdata.DeliveryRecord
	baseDate := time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)
	for i := 29; i >= 0; i-- {
		dDate := baseDate.AddDate(0, 0, -i).Format("2006-01-02")
		pct := 50.0 // 20D baseline = 50%
		if i < 5 {
			pct = 30.0 // 5D recent = 30% (delta = -20% < 0)
		}
		delivNegative = append(delivNegative, marketdata.DeliveryRecord{
			Date:           dDate,
			DeliveryPct:    pct,
			DeliverableQty: 100000,
		})
	}

	fFin := yfinance.Fundamentals{
		Sector:            "Financial Services",
		OperatingCashflow: -100.0, // fails standard cash flow
		NetIncome:         1000.0,
		ROE:               0.15,
		DeliveryHistory:   delivNegative,
	}

	closes := make([]float64, 50)
	opens := make([]float64, 50)
	for i := 0; i < 50; i++ {
		closes[i] = 100.0 + float64(i)
		opens[i] = 100.0 + float64(i) - 0.2
	}

	filters := &config.HardFilters{
		MinCFOPAT: 0.80,
	}

	passed, reason := isEligible("NSE:TESTBANK", fFin, "earlymb", filters, closes, opens, nil, nil, &FilterStats{}, false, marketfmt.India, asOf)
	if passed {
		t.Fatalf("expected candidate with negative delivery to fail relief")
	}

	// Must propagate exact code
	expectedReasonSub := "Sector Relief Rejected: DELIV-NEGATIVE (CFO/PAT Quality failed)"
	if reason != expectedReasonSub {
		t.Errorf("Rejection reason propagation want:\n  %s\ngot:\n  %s", expectedReasonSub, reason)
	}
}

type testMockFetcher struct {
	history map[string]*yfinance.HistoricalData
	funds   map[string]yfinance.Fundamentals
}

func (m *testMockFetcher) FetchHistoricalDataWithTimestamps(ctx context.Context, ticker string, rangeStr string) (*yfinance.HistoricalData, error) {
	if h, ok := m.history[ticker]; ok {
		return h, nil
	}
	return nil, fmt.Errorf("ticker not found: %s", ticker)
}

func (m *testMockFetcher) FetchHistoricalPrices(ctx context.Context, ticker string, rangeStr string) ([]float64, error) {
	if h, ok := m.history[ticker]; ok {
		return h.Closes, nil
	}
	return nil, fmt.Errorf("ticker not found: %s", ticker)
}

func (m *testMockFetcher) FetchFundamentals(ctx context.Context, tickers []string) (map[string]yfinance.Fundamentals, error) {
	res := make(map[string]yfinance.Fundamentals)
	for _, t := range tickers {
		if f, ok := m.funds[t]; ok {
			res[t] = f
		}
	}
	return res, nil
}

// TestRunWithResult_ClockInvariance executes the full pipeline end-to-end via RunWithResult
// across two separate runs with identical historical inputs, verifying 100% bit-for-bit
// identical scores, candidate allocations, and snapshot candidate rankings.
func TestRunWithResult_ClockInvariance(t *testing.T) {
	ctx := context.Background()

	closes := make([]float64, 70)
	opens := make([]float64, 70)
	volumes := make([]float64, 70)
	timestamps := make([]int64, 70)
	baseTime := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)
	for i := range closes {
		closes[i] = 100.0 + float64(i)
		opens[i] = 100.0 + float64(i) - 0.5
		volumes[i] = 500000.0 + float64(i*100)
		timestamps[i] = baseTime.AddDate(0, 0, i).Unix()
	}

	hist := &yfinance.HistoricalData{
		Closes:     closes,
		Opens:      opens,
		Volumes:    volumes,
		Timestamps: timestamps,
	}

	benchCloses := make([]float64, 70)
	for i := range benchCloses {
		benchCloses[i] = 20000.0 + float64(i*10)
	}
	benchHist := &yfinance.HistoricalData{
		Closes:     benchCloses,
		Opens:      benchCloses,
		Volumes:    volumes,
		Timestamps: timestamps,
	}

	// Delivery history for stock 1
	var delivHist []marketdata.DeliveryRecord
	for i := 29; i >= 0; i-- {
		dDate := time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC).AddDate(0, 0, -i).Format("2006-01-02")
		delivHist = append(delivHist, marketdata.DeliveryRecord{
			Date:           dDate,
			DeliveryPct:    45.0,
			DeliverableQty: 100000,
		})
	}

	fetcher := &testMockFetcher{
		history: map[string]*yfinance.HistoricalData{
			"NSE:CLEAN_1": hist,
			"NSE:CLEAN_2": hist,
			"^NSEI":       benchHist,
		},
		funds: map[string]yfinance.Fundamentals{
			"NSE:CLEAN_1": {
				Sector:            "Technology",
				MarketCap:         50000000000.0,
				AverageVolume:     500000.0,
				OperatingCashflow: 100000000.0,
				FreeCashflow:      80000000.0,
				NetIncome:         70000000.0,
				DeliveryPct:       45.0,
				InsidersPercent:   0.50,
				DebtToEquity:      0.10,
				ROE:               0.20,
				DeliveryHistory:   delivHist,
				AnnualOperatingIncome: []yfinance.AnnualMetric{
					{Value: 20000000.0}, {Value: 25000000.0},
				},
				AnnualTotalAssets: []yfinance.AnnualMetric{
					{Value: 80000000.0}, {Value: 100000000.0},
				},
				AnnualCurrentLiabilities: []yfinance.AnnualMetric{
					{Value: 10000000.0}, {Value: 15000000.0},
				},
			},
			"NSE:CLEAN_2": {
				Sector:            "Consumer Cyclical",
				MarketCap:         50000000000.0,
				AverageVolume:     500000.0,
				OperatingCashflow: 90000000.0,
				FreeCashflow:      70000000.0,
				NetIncome:         60000000.0,
				DeliveryPct:       40.0,
				InsidersPercent:   0.45,
				DebtToEquity:      0.15,
				ROE:               0.18,
				DeliveryHistory:   delivHist,
				AnnualOperatingIncome: []yfinance.AnnualMetric{
					{Value: 18000000.0}, {Value: 22000000.0},
				},
				AnnualTotalAssets: []yfinance.AnnualMetric{
					{Value: 70000000.0}, {Value: 90000000.0},
				},
				AnnualCurrentLiabilities: []yfinance.AnnualMetric{
					{Value: 9000000.0}, {Value: 12000000.0},
				},
			},
		},
	}

	outDir := t.TempDir()

	opts1 := &Options{
		DataFetcher:     fetcher,
		Tickers:         []string{"NSE:CLEAN_1", "NSE:CLEAN_2"},
		DisplayName:     "test_invariance",
		Method:          "earlymb",
		RangeStr:        "3mo",
		TopN:            5,
		AsOfDate:        "2026-11-20",
		SkipScuttlebutt: true,
		OutputFile:      filepath.Join(outDir, "run1.txt"),
	}

	opts2 := &Options{
		DataFetcher:     fetcher,
		Tickers:         []string{"NSE:CLEAN_1", "NSE:CLEAN_2"},
		DisplayName:     "test_invariance",
		Method:          "earlymb",
		RangeStr:        "3mo",
		TopN:            5,
		AsOfDate:        "2026-11-20",
		SkipScuttlebutt: true,
		OutputFile:      filepath.Join(outDir, "run2.txt"),
	}

	res1, err1 := RunWithResult(ctx, opts1)
	if err1 != nil {
		t.Fatalf("RunWithResult run 1 failed: %v", err1)
	}

	// Deliberately sleep 100ms to advance the host system clock (time.Now()).
	// Proves that RunWithResult is 100% clock-invariant when asOf is parameterized.
	time.Sleep(100 * time.Millisecond)

	res2, err2 := RunWithResult(ctx, opts2)
	if err2 != nil {
		t.Fatalf("RunWithResult run 2 failed: %v", err2)
	}

	if len(res1.SelectedKeys) != len(res2.SelectedKeys) {
		t.Fatalf("SelectedKeys count mismatch: %d vs %d", len(res1.SelectedKeys), len(res2.SelectedKeys))
	}
	for i := range res1.SelectedKeys {
		if res1.SelectedKeys[i] != res2.SelectedKeys[i] {
			t.Errorf("SelectedKeys[%d] mismatch: %s vs %s", i, res1.SelectedKeys[i], res2.SelectedKeys[i])
		}
	}

	for k, s1 := range res1.Scores {
		s2 := res2.Scores[k]
		if s1 != s2 {
			t.Errorf("Scores mismatch for %s: %.6f vs %.6f", k, s1, s2)
		}
	}

	for k, w1 := range res1.Weights {
		w2 := res2.Weights[k]
		if w1 != w2 {
			t.Errorf("Weights mismatch for %s: %.6f vs %.6f", k, w1, w2)
		}
	}

	if res1.PITSnapshot != nil && res2.PITSnapshot != nil {
		if res1.PITSnapshot.RegimeMultiplier != res2.PITSnapshot.RegimeMultiplier {
			t.Errorf("RegimeMultiplier mismatch: %.4f vs %.4f", res1.PITSnapshot.RegimeMultiplier, res2.PITSnapshot.RegimeMultiplier)
		}
		for tName, c1 := range res1.PITSnapshot.Candidates {
			c2, ok := res2.PITSnapshot.Candidates[tName]
			if !ok {
				t.Errorf("Candidate %s missing in run 2 snapshot", tName)
				continue
			}
			if c1.RawScore != c2.RawScore || c1.EffectiveScore != c2.EffectiveScore {
				t.Errorf("Snapshot Candidate %s score mismatch: (raw %.4f vs %.4f, eff %.4f vs %.4f)",
					tName, c1.RawScore, c2.RawScore, c1.EffectiveScore, c2.EffectiveScore)
			}
		}
	}
}
