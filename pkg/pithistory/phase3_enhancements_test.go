package pithistory

import (
	"context"
	"math"
	"path/filepath"
	"strings"
	"testing"
)

func TestENH23_StopAndExitCalibration(t *testing.T) {
	post33 := 33.2
	postNeg := -4.0
	trades := []StopCalibrationInput{
		{Ticker: "NSE:CUPID", EntryPrice: 280.70, ExitPrice: 258.20, ATR14: 6.0, MFEPct: 1.32, MAEPct: -8.02, RealizedRetPct: -8.02, PostExit10DRet: &post33, ExitReason: "HARD_STOP"},
		{Ticker: "NSE:STAGE1", EntryPrice: 100.0, ExitPrice: 96.0, ATR14: 2.0, MFEPct: 1.0, MAEPct: -4.0, RealizedRetPct: -4.0, PostExit10DRet: &postNeg, ExitReason: "STAGE1_FAIL"},
		{Ticker: "NSE:WIN1", EntryPrice: 100.0, ExitPrice: 102.31, ATR14: 2.0, MFEPct: 2.31, MAEPct: -1.0, RealizedRetPct: 2.31, ExitReason: "BE_LOCK"},
	}
	cal := EvaluateStopCalibration(trades, 3.0)
	if cal.ClosedCount != 3 || cal.Fixed8StopCount != 1 || cal.PostExitRegretCount != 1 || cal.Stage1FailCorrectCount != 1 {
		t.Fatalf("unexpected stop calibration summary: %+v", cal)
	}
	// AvgWin = 2.31, AvgLoss = (8.02+4.0)/2 = 6.01 => break-even = 6.01 / 8.32 = 72.2% (~73% illustrative)
	if cal.IllustrativeBreakEven < 70.0 || cal.IllustrativeBreakEven > 75.0 {
		t.Fatalf("expected ~72-73%% illustrative break-even hit rate, got %.2f%%", cal.IllustrativeBreakEven)
	}
}

func TestENH31_SoleBlockerHardGateLedger(t *testing.T) {
	ctx := context.Background()
	db, err := Open(filepath.Join(t.TempDir(), "test_enh31.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer db.Close()

	// Seed 2 sessions with:
	// - Sole-blocker PROMOTER-LOW (negative excess -> VALIDATES_GATE)
	// - Multi-blocker SMA200-SUB | PROMOTER-LOW (counts in TotalBlockedN for both, NOT SoleBlockerN!)
	// - Survivor for benchmark
	_, err = db.Conn().ExecContext(ctx, `
		INSERT INTO pit_candidate_scores (as_of_date, index_name, method, ticker, passed_stage1, rejection_reason, forward_return_21d) VALUES
		('2026-10-01', 'niftytotalmarket', 'earlymb', 'NSE:SURV1', true, '', 0.05),
		('2026-10-01', 'niftytotalmarket', 'earlymb', 'NSE:PROM1', false, 'Low promoter stake (<25%)', -0.02),
		('2026-10-01', 'niftytotalmarket', 'earlymb', 'NSE:MULTI1', false, 'Below 200-Day SMA | Low promoter stake (<25%)', -0.04),
		('2026-10-02', 'niftytotalmarket', 'earlymb', 'NSE:SURV2', true, '', 0.04),
		('2026-10-02', 'niftytotalmarket', 'earlymb', 'NSE:PROM2', false, 'Low promoter stake (<25%)', -0.01);
	`)
	if err != nil {
		t.Fatalf("seed pit_candidate_scores: %v", err)
	}

	rows, err := db.ComputeAllNamesSoleBlockerLedger(ctx, "niftytotalmarket", "earlymb")
	if err != nil {
		t.Fatalf("ComputeAllNamesSoleBlockerLedger: %v", err)
	}
	var promRow, smaRow *SoleBlockerRow
	for i := range rows {
		if rows[i].Gate == "PROMOTER-LOW" {
			promRow = &rows[i]
		} else if rows[i].Gate == "SMA200-SUB" {
			smaRow = &rows[i]
		}
	}
	if promRow == nil || promRow.TotalBlockedN != 3 || promRow.SoleBlockerN != 2 || promRow.MeanExcessPct >= 0 || !strings.Contains(promRow.Verdict, "VALIDATES_GATE") {
		t.Fatalf("unexpected PROMOTER-LOW sole-blocker row: %+v", promRow)
	}
	if smaRow == nil || smaRow.TotalBlockedN != 1 || smaRow.SoleBlockerN != 0 {
		t.Fatalf("expected SMA200-SUB Total=1, Sole=0 (absorbed in multi-blocker), got %+v", smaRow)
	}
}

func TestENH32_ShadowScoreWithoutP3(t *testing.T) {
	// RawScore=40, P3 contribution=4, P3 weight=0.20 => (40-4)/0.80 = 45.00
	got := ComputeShadowScoreWithoutP3(40.0, 4.0, 0.20)
	if math.Abs(got-45.0) > 1e-6 {
		t.Fatalf("ComputeShadowScoreWithoutP3 = %.2f, want 45.00", got)
	}
}
