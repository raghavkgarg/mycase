package stockpicker_test

import (
	"testing"
	"time"

	"github.com/raghavkgarg/mycase/pkg/config"
	"github.com/raghavkgarg/mycase/pkg/marketdata"
	"github.com/raghavkgarg/mycase/pkg/selectiontracker"
	"github.com/raghavkgarg/mycase/pkg/stockpicker"
	"github.com/raghavkgarg/mycase/pkg/yfinance"
)

func ptr(v float64) *float64 {
	return &v
}

func TestEvaluateQuarantineDeltas(t *testing.T) {
	tests := []struct {
		name        string
		delta1D     *float64
		delta3D     *float64
		vcpRatio    float64
		delivDelta  float64
		expectedQ   bool
		description string
	}{
		{
			name:        "clean_candidate",
			delta1D:     ptr(2.5),
			delta3D:     ptr(4.0),
			vcpRatio:    0.65,
			delivDelta:  0.05,
			expectedQ:   false,
			description: "Normal healthy candidate should not be quarantined",
		},
		{
			name:        "1d_collapse_unprotected",
			delta1D:     ptr(-4.5),
			delta3D:     ptr(0.0),
			vcpRatio:    0.85,
			delivDelta:  0.02,
			expectedQ:   false,
			description: "1D score drop without delivery flight should not be quarantined",
		},
		{
			name:        "tight_coil_guard_protects_1d_drop",
			delta1D:     ptr(-5.5),
			delta3D:     ptr(0.0),
			vcpRatio:    0.65,
			delivDelta:  0.04,
			expectedQ:   false,
			description: "1D score drop with positive delivery should not be quarantined",
		},
		{
			name:        "extreme_1d_drop_bypasses_tight_coil",
			delta1D:     ptr(-11.0),
			delta3D:     ptr(-11.0),
			vcpRatio:    0.65,
			delivDelta:  0.04,
			expectedQ:   false,
			description: "Score drop alone without delivery flight should not be quarantined",
		},
		{
			name:        "3d_bleed_unprotected",
			delta1D:     ptr(-1.0),
			delta3D:     ptr(-8.5),
			vcpRatio:    0.65,
			delivDelta:  0.03,
			expectedQ:   false,
			description: "3D score bleed without delivery flight should not be quarantined",
		},
		{
			name:        "rebound_guard_protects_3d_bleed",
			delta1D:     ptr(3.5),
			delta3D:     ptr(-9.0),
			vcpRatio:    0.70,
			delivDelta:  0.02,
			expectedQ:   false,
			description: "Rebound Guard (1D >= +3.0pt, VCP <= 0.75, Deliv > 0) protects recovering candidate",
		},
		{
			name:        "heavy_delivery_outflow",
			delta1D:     ptr(1.0),
			delta3D:     ptr(2.0),
			vcpRatio:    0.50,
			delivDelta:  -0.085,
			expectedQ:   true,
			description: "Institutional delivery outflow <= -8.0% triggers quarantine regardless of score",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := stockpicker.EvaluateQuarantineDeltas(tc.delta1D, tc.delta3D, tc.vcpRatio, tc.delivDelta)
			if got != tc.expectedQ {
				t.Errorf("%s: got %v, want %v (desc: %s)", tc.name, got, tc.expectedQ, tc.description)
			}
		})
	}
}

func TestIsCandidateQuarantined(t *testing.T) {
	cal := []string{"2026-11-20", "2026-11-19", "2026-11-18", "2026-11-17"}

	t.Run("delivery_flight_trigger", func(t *testing.T) {
		status := stockpicker.IsCandidateQuarantined(
			45.0,
			-0.09, // <= -0.08
			cal,
			map[string]float64{"2026-11-19": 45.0, "2026-11-17": 45.0},
			0.55,
			1.0,
			1.0,
		)
		if status.Verdict != stockpicker.VerdictQuarantined {
			t.Fatalf("expected QUARANTINED, got %s", status.Verdict)
		}
		if status.Reason != "DELIVERY_FLIGHT (D0: -9.0% <= -8.0%)" {
			t.Errorf("unexpected reason: %s", status.Reason)
		}
	})

	t.Run("insufficient_calendar_history_clear_without_deliv_flight", func(t *testing.T) {
		shortCal := []string{"2026-11-20"}
		status := stockpicker.IsCandidateQuarantined(
			45.0,
			0.02,
			shortCal,
			map[string]float64{},
			0.60,
			1.0,
			1.0,
		)
		if status.Verdict != stockpicker.VerdictClear {
			t.Fatalf("expected CLEAR, got %s", status.Verdict)
		}
	})

	t.Run("missing_t1_premult_score_clear_without_deliv_flight", func(t *testing.T) {
		status := stockpicker.IsCandidateQuarantined(
			45.0,
			0.02,
			cal,
			map[string]float64{"2026-11-17": 45.0}, // missing 2026-11-19
			0.60,
			1.0,
			1.0,
		)
		if status.Verdict != stockpicker.VerdictClear {
			t.Fatalf("expected CLEAR, got %s", status.Verdict)
		}
	})

	t.Run("factor_drop_1d_clear_without_deliv_flight", func(t *testing.T) {
		status := stockpicker.IsCandidateQuarantined(
			40.0, // T0: 40.0, T-1: 45.0 -> Delta = -5.0 pt (no delivery flight)
			0.02,
			cal,
			map[string]float64{"2026-11-19": 45.0, "2026-11-17": 46.0},
			0.85,
			1.0,
			1.0,
		)
		if status.Verdict != stockpicker.VerdictClear {
			t.Fatalf("expected CLEAR, got %s", status.Verdict)
		}
	})

	t.Run("tight_coil_guard_exempts_moderate_1d_drop", func(t *testing.T) {
		status := stockpicker.IsCandidateQuarantined(
			40.0, // Delta = -5.0 pt
			0.02,
			cal,
			map[string]float64{"2026-11-19": 45.0, "2026-11-17": 42.0},
			0.60, // VCP <= 0.75 (tight coil)
			1.0,
			1.0,
		)
		if status.Verdict != stockpicker.VerdictClear {
			t.Fatalf("expected CLEAR, got %s (%s)", status.Verdict, status.Reason)
		}
	})

	t.Run("factor_bleed_3d_clear_without_deliv_flight", func(t *testing.T) {
		status := stockpicker.IsCandidateQuarantined(
			40.0, // T0: 40.0, T-1: 41.0, T-3: 50.0 (3D delta = -10.0, no delivery flight)
			0.02,
			cal,
			map[string]float64{"2026-11-19": 41.0, "2026-11-17": 50.0},
			0.80,
			1.0,
			1.0,
		)
		if status.Verdict != stockpicker.VerdictClear {
			t.Fatalf("expected CLEAR, got %s", status.Verdict)
		}
	})

	t.Run("rebound_guard_exempts_3d_bleed", func(t *testing.T) {
		status := stockpicker.IsCandidateQuarantined(
			42.0, // T0: 42.0, T-1: 38.0 (1D delta = +4.0 >= 3.0), T-3: 51.0 (3D delta = -9.0 <= -8.0)
			0.03,
			cal,
			map[string]float64{"2026-11-19": 38.0, "2026-11-17": 51.0},
			0.65, // VCP <= 0.75
			1.0,
			1.0,
		)
		if status.Verdict != stockpicker.VerdictClear {
			t.Fatalf("expected CLEAR (exempted by rebound), got %s (%s)", status.Verdict, status.Reason)
		}
	})
}

func TestSelectTopNEarlyMultibagger_QuarantineWiring(t *testing.T) {
	activeKeys := []string{"NSE:CLEAN", "NSE:QUAR_NEW", "NSE:QUAR_HOLDING"}
	scores := map[string]float64{
		"NSE:CLEAN":        40.0,
		"NSE:QUAR_NEW":     42.0,
		"NSE:QUAR_HOLDING": 41.0,
	}
	rawScores := map[string]float64{
		"NSE:CLEAN":        40.0,
		"NSE:QUAR_NEW":     42.0,
		"NSE:QUAR_HOLDING": 41.0,
	}
	preMultHistories := map[string]map[string]float64{
		"NSE:CLEAN":        {"2026-11-19": 39.0, "2026-11-17": 38.0},
		"NSE:QUAR_NEW":     {"2026-11-19": 48.0, "2026-11-17": 49.0}, // 1D drop: -6.0 pt (<= -4.0 pt) -> Quarantined
		"NSE:QUAR_HOLDING": {"2026-11-19": 48.0, "2026-11-17": 49.0}, // 1D drop: -7.0 pt, but holding is exempt
	}
	cal := []string{"2026-11-20", "2026-11-19", "2026-11-18", "2026-11-17"}

	asOf, _ := time.Parse("2006-01-02", "2026-11-20")
	var flightRecords []marketdata.DeliveryRecord
	for i := 24; i >= 0; i-- {
		dStr := asOf.AddDate(0, 0, -i).Format("2006-01-02")
		pct := 50.0
		if i < 5 {
			pct = 40.0 // 5D avg 40% vs 20D baseline 50% => -10.0% DelivΔ (<= -8.0%)
		}
		flightRecords = append(flightRecords, marketdata.DeliveryRecord{Date: dStr, DeliveryPct: pct})
	}
	funds := map[string]yfinance.Fundamentals{
		"NSE:CLEAN":        {Sector: "Industrials", MarketCap: 1e11},
		"NSE:QUAR_NEW":     {Sector: "Industrials", MarketCap: 1e11, DeliveryHistory: flightRecords},
		"NSE:QUAR_HOLDING": {Sector: "Industrials", MarketCap: 1e11, DeliveryHistory: flightRecords},
	}
	tightCloses := make([]float64, 60)
	tightOpens := make([]float64, 60)
	for i := 0; i < 50; i++ {
		if i%2 == 0 {
			tightCloses[i] = 104.0
			tightOpens[i] = 96.0
		} else {
			tightCloses[i] = 96.0
			tightOpens[i] = 104.0
		}
	}
	for i := 50; i < 60; i++ {
		tightCloses[i] = 100.0
		tightOpens[i] = 100.0
	}
	hist := map[string]*yfinance.HistoricalData{
		"NSE:CLEAN":        {Closes: tightCloses, Opens: tightOpens},
		"NSE:QUAR_NEW":     {Closes: tightCloses, Opens: tightOpens},
		"NSE:QUAR_HOLDING": {Closes: tightCloses, Opens: tightOpens},
	}
	existingHoldings := map[string]float64{
		"NSE:QUAR_HOLDING": 0.20,
	}

	tracker := selectiontracker.New()
	smartCfg := stockpicker.SmartHysteresisConfig{
		Scores:                scores,
		RawScores:             rawScores,
		PreMultScores:         rawScores,
		AsOfDate:              "2026-11-20",
		TradingCalendarDesc:   cal,
		PreMultHistories:      preMultHistories,
		RegimeMultiplier:      1.0,
		AllowMissingRawScores: true,
	}

	selected := stockpicker.SelectTopNEarlyMultibaggerWithCooldown(
		activeKeys,
		scores,
		funds,
		hist,
		&config.HardFilters{MaxStocksPerSector: 5},
		5,
		existingHoldings,
		2,
		tracker,
		nil,
		0,
		0,
		smartCfg,
	)

	selMap := make(map[string]bool)
	for _, s := range selected {
		selMap[s] = true
	}

	t.Logf("Selected: %v", selected)
	for ticker, drop := range tracker.ScoreThresholdDrops {
		t.Logf("ScoreDrop %s: %s", ticker, drop)
	}
	for ticker, drop := range tracker.CooldownDrops {
		t.Logf("CooldownDrop %s: %s", ticker, drop)
	}

	if selMap["NSE:QUAR_NEW"] {
		t.Errorf("NSE:QUAR_NEW should be quarantined and dropped from new selection, but was selected")
	}
	if !selMap["NSE:QUAR_HOLDING"] {
		t.Errorf("NSE:QUAR_HOLDING is an existing portfolio holding and must remain exempt from quarantine, but was dropped")
	}
	if !selMap["NSE:CLEAN"] {
		t.Errorf("NSE:CLEAN should be selected, but was not")
	}
}
