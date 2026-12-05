package pithistory

import (
	"context"
	"fmt"
	"math"
	"strings"
	"testing"
)

func TestENH00_ComputeT21TrailStopAndRatchet(t *testing.T) {
	// 2026-12-04 CUPID dry run parameters: Entry=342.85, Peak=439.90, ATR14=7.97, k_atr=3.0
	stopDay21 := computeT21TrailStop(0, 342.85, 439.90, 7.97, 3.0, 0.85)
	if math.Abs(stopDay21-415.99) > 0.02 {
		t.Fatalf("Day 21 Trail_Stop = %.2f, want 415.99", stopDay21)
	}

	// Ratchet: if ATR expands to 12.0 (439.90 - 36.0 = 403.90), Trail_Stop must NOT move down
	stopDay22 := computeT21TrailStop(stopDay21, 342.85, 439.90, 12.0, 3.0, 0.85)
	if stopDay22 != stopDay21 {
		t.Fatalf("Ratchet failed: stop moved from %.2f to %.2f", stopDay21, stopDay22)
	}

	// Ratchet up when Peak_Close rises
	stopDay23 := computeT21TrailStop(stopDay22, 342.85, 455.00, 8.0, 3.0, 0.85)
	if stopDay23 <= stopDay22 {
		t.Fatalf("expected stop to ratchet up from %.2f, got %.2f", stopDay22, stopDay23)
	}
}

func TestENH00_T21TrailOverrideLifecycle_A6AndA7(t *testing.T) {
	ctx := context.Background()
	db := setupPaperLedgerTestDB(t)

	seedSession := func(i int, d string, px, eff, deliv float64, sel bool) {
		if _, err := db.Conn().ExecContext(ctx, `INSERT INTO trading_days (d, seq) VALUES (?, ?) ON CONFLICT DO NOTHING;`, d, i+1); err != nil {
			t.Fatalf("seed trading_days: %v", err)
		}
		if _, err := db.Conn().ExecContext(ctx, `INSERT INTO prices (date, ticker, close, volume) VALUES (?, 'NSE:CUPID', ?, 100000);`, d, px); err != nil {
			t.Fatalf("seed prices: %v", err)
		}
		if _, err := db.Conn().ExecContext(ctx, `
			INSERT INTO pit_runs (as_of_date, index_name, method, regime_multiplier, total_constituents, stage1_survivors, selected_count, hurdle_raw_pts, created_at)
			VALUES (?, 'niftytotalmarket', 'earlymb', 1.0, 100, 20, ?, 30.0, CURRENT_TIMESTAMP);
		`, d, map[bool]int{true: 1, false: 0}[sel]); err != nil {
			t.Fatalf("seed pit_runs: %v", err)
		}
		if _, err := db.Conn().ExecContext(ctx, `
			INSERT INTO pit_candidate_scores (as_of_date, index_name, method, ticker, sector, passed_stage1, raw_score, effective_score, delivery_delta, selected)
			VALUES (?, 'niftytotalmarket', 'earlymb', 'NSE:CUPID', 'Consumer Defensive', true, ?, ?, ?, ?);
		`, d, eff, eff, deliv, sel); err != nil {
			t.Fatalf("seed pit_candidate_scores: %v", err)
		}
	}

	// Seed Day 0 (2026-11-01 signal) -> Day 1 (2026-11-02 fill @ 342.85) -> Day 21 (2026-11-23 @ 439.90, Eff 19.0, Deliv -8.4%)
	var dates []string
	for i := 1; i <= 24; i++ {
		dates = append(dates, fmt.Sprintf("2026-11-%02d", i))
	}
	for i := 0; i <= 22; i++ {
		px := 342.85
		if i >= 2 {
			px = 439.90 // +28.31% gain
			if i%2 == 1 && i < 22 {
				px = 432.90 // ~₹7.00 ATR(14) -> TrailStop = 439.90 - 21.0 = 418.90
			}
		}
		eff := 35.0
		deliv := 0.02
		if i >= 22 {
			eff = 19.0     // below PostHorizonMinScore (20.0) -> would trigger T21_DECAY without override
			deliv = -0.084 // -8.4% -> HELD_DELIV_FLIGHT
		}
		seedSession(i, dates[i], px, eff, deliv, i == 0)
	}

	for _, tc := range []struct {
		name string
		cfg  PaperLedgerConfig
	}{
		{"A6", DefaultPaperLedgerConfig()},
		{"A7", DefaultB2ProbePaperLedgerConfig("earlymb")},
	} {
		// Disable WideTrail so ENH-00 TrailStop governs Day 21-22 cleanly
		tc.cfg.WideTrailTriggerPct = 0
		if err := db.BackfillPaperLedger(ctx, "niftytotalmarket", "earlymb", tc.cfg); err != nil {
			t.Fatalf("%s Day 21 backfill: %v", tc.name, err)
		}
		sum, err := db.AnalyzePaperLedger(ctx, dates[22], "niftytotalmarket", "earlymb")
		if err != nil {
			t.Fatalf("%s Day 21 analyze: %v", tc.name, err)
		}
		if len(sum.OpenPositions) != 1 {
			t.Fatalf("%s Day 21 expected 1 open position (T21_DECAY deferred), got %d", tc.name, len(sum.OpenPositions))
		}
		if len(sum.TodayActions) == 0 || !strings.Contains(sum.TodayActions[0].Reason, "DISCRETIONARY_OVERRIDE") || !strings.Contains(sum.TodayActions[0].Reason, "HELD_DELIV_FLIGHT") {
			t.Fatalf("%s Day 21 expected DISCRETIONARY_OVERRIDE + HELD_DELIV_FLIGHT in TodayActions, got %+v", tc.name, sum.TodayActions)
		}
	}

	// Day 22 (index 23): close 417.00 <= TrailStopPx (~418.90) and > WideTrail (-7% return-pt = 415.91) -> DISCRETIONARY_OVERRIDE exit
	seedSession(23, dates[23], 417.00, 25.0, -0.02, false)
	for _, tc := range []struct {
		name string
		cfg  PaperLedgerConfig
	}{
		{"A6", DefaultPaperLedgerConfig()},
		{"A7", DefaultB2ProbePaperLedgerConfig("earlymb")},
	} {
		tc.cfg.WideTrailTriggerPct = 0
		if err := db.BackfillPaperLedger(ctx, "niftytotalmarket", "earlymb", tc.cfg); err != nil {
			t.Fatalf("%s Day 22 backfill: %v", tc.name, err)
		}
		sum2, err := db.AnalyzePaperLedger(ctx, dates[23], "niftytotalmarket", "earlymb")
		if err != nil {
			t.Fatalf("%s Day 22 analyze: %v", tc.name, err)
		}
		if len(sum2.TodayActions) == 0 || sum2.TodayActions[0].Action != "EXIT_SIGNAL" || !strings.Contains(sum2.TodayActions[0].Reason, "DISCRETIONARY_OVERRIDE") {
			t.Fatalf("%s Day 22 expected DISCRETIONARY_OVERRIDE EXIT_SIGNAL, got %+v", tc.name, sum2.TodayActions)
		}
	}
}
