package stockpicker

import (
	"context"
	"testing"
	"time"

	"github.com/raghavkgarg/mycase/pkg/config"
	"github.com/raghavkgarg/mycase/pkg/marketdata"
	"github.com/raghavkgarg/mycase/pkg/selectiontracker"
	"github.com/raghavkgarg/mycase/pkg/yfinance"
)

func TestEvaluatePriceGatesWithCooldown(t *testing.T) {
	// 1. Prior survivor hysteresis: at 83% of 52W high, passes (minProximity=0.82)
	survivor := &CandidatePriceGateMetrics{
		Close:                   83.0,
		High52W:                 100.0,
		SMA200:                  80.0,
		WasSurvivorPriorSession: true,
	}
	passed, reason := EvaluatePriceGatesWithCooldown(survivor)
	if !passed {
		t.Errorf("expected prior survivor to pass at 83%% with hysteresis, failed: %s", reason)
	}

	// 2. New entry below 85%: fails
	newSub85 := &CandidatePriceGateMetrics{
		Close:                   84.5,
		High52W:                 100.0,
		SMA200:                  80.0,
		WasSurvivorPriorSession: false,
	}
	passed, _ = EvaluatePriceGatesWithCooldown(newSub85)
	if passed {
		t.Errorf("expected new candidate below 85%% to fail")
	}

	// 3. Borderline flip with >= 2 crossings and clearance buffer < 150 bps (< 86.5%):
	// Price = 85.5% (clearance buffer = 0.5% < 1.5%): suppressed
	flickering := &CandidatePriceGateMetrics{
		Close:                       85.5,
		High52W:                     100.0,
		SMA200:                      80.0,
		WasSurvivorPriorSession:     false,
		BoundaryCrossingsTrailing5D: 2,
	}
	passed, reason = EvaluatePriceGatesWithCooldown(flickering)
	if passed {
		t.Errorf("expected flickering candidate with < 150 bps buffer to be suppressed")
	}
	if reason != "GATE-COOLDOWN: Suppressed boundary flicker (< 1.5% re-entry buffer)" {
		t.Errorf("unexpected reason: %s", reason)
	}

	// 4. Strong re-entry with clearance buffer >= 150 bps (>= 86.5%): passes
	convictionEntry := &CandidatePriceGateMetrics{
		Close:                       87.0,
		High52W:                     100.0,
		SMA200:                      80.0,
		WasSurvivorPriorSession:     false,
		BoundaryCrossingsTrailing5D: 2,
	}
	passed, reason = EvaluatePriceGatesWithCooldown(convictionEntry)
	if !passed {
		t.Errorf("expected conviction re-entry (>= 86.5%%) to pass, failed: %s", reason)
	}

	// 5. Below 200 SMA (Close < 95% of SMA200): fails
	subSMA := &CandidatePriceGateMetrics{
		Close:                   90.0,
		High52W:                 100.0,
		SMA200:                  100.0, // 90 < 95
		WasSurvivorPriorSession: false,
	}
	passed, _ = EvaluatePriceGatesWithCooldown(subSMA)
	if passed {
		t.Errorf("expected below 200-SMA to fail")
	}
}

func TestApplySectorCFORelief(t *testing.T) {
	asOf := time.Date(2026, 11, 20, 17, 30, 0, 0, time.UTC)
	var delivHistory []marketdata.DeliveryRecord
	baseDate := time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)
	for i := 29; i >= 0; i-- {
		dDate := baseDate.AddDate(0, 0, -i).Format("2006-01-02")
		pct := 40.0
		if i < 5 {
			pct = 50.0 // last 5 days higher delivery
		}
		delivHistory = append(delivHistory, marketdata.DeliveryRecord{
			Date:           dDate,
			DeliveryPct:    pct,
			DeliverableQty: 100000,
		})
	}

	// Candidate in Financial Services with high ROE (15%), RS > 0, tight VCP (0.50), positive delivery delta, but zero CFO
	fFin := yfinance.Fundamentals{
		Sector:            "Financial Services",
		OperatingCashflow: -100, // Negative CFO (would fail standard CFO/PAT)
		NetIncome:         1000,
		ROE:               0.15,
		DeliveryHistory:   delivHistory,
	}

	// Create 50 rising price bars for positive Comp RS and tight VCP
	closes := make([]float64, 50)
	opens := make([]float64, 50)
	for i := 0; i < 50; i++ {
		closes[i] = 100.0 + float64(i)*0.5
		opens[i] = 100.0 + float64(i)*0.5 - 0.2
	}

	// 1. Under active macro expansion (R_eff >= 0.50): live promotion
	passedLive, channelLive, reasonLive := ApplySectorCFORelief(&fFin, closes, opens, "NSE:TOPBANK", 0.65, asOf)
	if !passedLive {
		t.Errorf("expected live relief promotion when R_eff >= 0.50, reason: %s", reasonLive)
	}
	if channelLive != "sector_cfo_relief_live" {
		t.Errorf("expected channel sector_cfo_relief_live, got %s", channelLive)
	}

	// 2. Under defensive contraction regime (R_eff < 0.50): gated in shadow mode
	passedGated, channelGated, _ := ApplySectorCFORelief(&fFin, closes, opens, "NSE:TOPBANK", 0.35, asOf)
	if passedGated {
		t.Errorf("expected candidate to remain gated when R_eff < 0.50")
	}
	if channelGated != "sector_cfo_relief_shadow" {
		t.Errorf("expected channel sector_cfo_relief_shadow, got %s", channelGated)
	}

	// 3. Industrial / Non-Financial sector: does NOT qualify for sector CFO relief
	fCons := yfinance.Fundamentals{
		Sector:            "Industrials",
		OperatingCashflow: -100,
		NetIncome:         1000,
		ROE:               0.15,
	}
	passedNonFin, _, reasonNonFin := ApplySectorCFORelief(&fCons, closes, opens, "NSE:IND", 0.70, asOf)
	if passedNonFin {
		t.Errorf("expected non-financial sector to NOT receive sector CFO relief")
	}
	if reasonNonFin != "NOT-FINANCIAL" {
		t.Errorf("expected NOT-FINANCIAL reason, got %s", reasonNonFin)
	}

	// 4. Asymmetric exit hysteresis: ROE=0.115 fails fresh entry (< 0.12) but stays IN for prior survivor (>= 0.11)
	fBorderROE := fFin
	fBorderROE.ROE = 0.115
	passedFresh, _, reasonFresh := ApplySectorCFOReliefWithHysteresis(&fBorderROE, closes, opens, "NSE:TOPBANK", 0.65, asOf, false, 0)
	if passedFresh || reasonFresh != "ROE-WEAK" {
		t.Errorf("expected fresh ROE=0.115 to fail with ROE-WEAK, got passed=%v reason=%s", passedFresh, reasonFresh)
	}
	passedHyst, chHyst, _ := ApplySectorCFOReliefWithHysteresis(&fBorderROE, closes, opens, "NSE:TOPBANK", 0.65, asOf, true, 0)
	if !passedHyst || chHyst != "sector_cfo_relief_live" {
		t.Errorf("expected prior survivor ROE=0.115 to stay IN via hysteresis, got passed=%v ch=%s", passedHyst, chHyst)
	}

	// 5. Trading-session re-entry cooldown: 1 OUT session after IN -> 2 sessions remaining (blocks re-entry)
	rem := FinancialServicesCooldownRemaining([]bool{true, false}, 3)
	if rem != 2 {
		t.Errorf("expected 2 cooldown sessions remaining, got %d", rem)
	}
	passedCD, chCD, reasonCD := ApplySectorCFOReliefWithHysteresis(&fFin, closes, opens, "NSE:SOUTHBANK", 0.65, asOf, false, rem)
	if passedCD || chCD != "sector_cfo_relief_cooldown" || reasonCD != "FIN-COOLDOWN-2S" {
		t.Errorf("expected FIN-COOLDOWN-2S block, got passed=%v ch=%s reason=%s", passedCD, chCD, reasonCD)
	}
	// After 3 OUT trading sessions, cooldown expires (0 remaining)
	if rem0 := FinancialServicesCooldownRemaining([]bool{true, false, false, false}, 3); rem0 != 0 {
		t.Errorf("expected 0 cooldown sessions remaining after 3 OUT sessions, got %d", rem0)
	}
}

func TestApplySafetyFilters_PriorSurvivorHysteresis(t *testing.T) {
	ctx := context.Background()
	hardFilters := &config.HardFilters{
		MinProximity52WHigh: 0.85,
	}

	fundamentals := map[string]yfinance.Fundamentals{
		"NSE:SURVIVOR": {
			Sector: "Technology",
		},
		"NSE:NEWBIE": {
			Sector: "Technology",
		},
	}

	// 83.5% of 52W high: 52W high = 100.0, current close = 83.5
	closes := make([]float64, 250)
	for i := range closes {
		closes[i] = 70.0
	}
	closes[200] = 100.0 // 52W high
	closes[249] = 83.5  // Current close: 83.5% of high (above 82.0%, below 85.0%)

	fullHistory := map[string]*yfinance.HistoricalData{
		"NSE:SURVIVOR": {Closes: closes},
		"NSE:NEWBIE":   {Closes: closes},
	}

	priorSurvivors := map[string]bool{
		"NSE:SURVIVOR": true,
	}

	tracker := selectiontracker.New()
	activeKeys := []string{"NSE:SURVIVOR", "NSE:NEWBIE"}

	filtered := ApplySafetyFilters(ctx, activeKeys, "earlymb", hardFilters, fundamentals, fullHistory, tracker, nil, priorSurvivors)

	survivorPassed := false
	newbiePassed := false
	for _, k := range filtered {
		if k == "NSE:SURVIVOR" {
			survivorPassed = true
		}
		if k == "NSE:NEWBIE" {
			newbiePassed = true
		}
	}

	if !survivorPassed {
		t.Errorf("expected NSE:SURVIVOR to pass Stage-1 via 82.0%% hysteresis floor")
	}
	if newbiePassed {
		t.Errorf("expected NSE:NEWBIE to fail Stage-1 at 83.5%% (< 85.0%% entry floor)")
	}
}
