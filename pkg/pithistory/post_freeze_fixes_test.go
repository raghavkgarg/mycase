package pithistory

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/raghavkgarg/mycase/pkg/stockpicker"
)

func TestFIX01_AvoidBlocksBuyAndSectorSplitAndLogsShadow(t *testing.T) {
	db := setupPaperLedgerTestDB(t)
	ctx := context.Background()

	// Seed 2 consecutive runs:
	// Day 1: NSE:CUPID enters at ₹20,000 in Consumer Discretionary.
	// Day 2: NSE:GODREJAGRO (same sector) is Selected with ScoreAccel at 100th pct (>= 90th => Avoid CHASE).
	//        Must NOT queue BUY_SIGNAL, must NOT trigger SECTOR_SPLIT on NSE:CUPID, and must log AVOID_SHADOW.
	_, err := db.db.ExecContext(ctx, `
		INSERT INTO pit_runs (as_of_date, index_name, method, regime_multiplier, total_constituents, stage1_survivors, selected_count, hurdle_raw_pts, created_at) VALUES
		('2026-12-07', 'niftytotalmarket', 'earlymb', 0.90, 100, 10, 1, 30.0, CURRENT_TIMESTAMP),
		('2026-12-08', 'niftytotalmarket', 'earlymb', 0.90, 100, 10, 1, 30.0, CURRENT_TIMESTAMP);
	`)
	if err != nil {
		t.Fatalf("insert runs: %v", err)
	}
	_, err = db.db.ExecContext(ctx, `
		INSERT INTO prices (ticker, date, close) VALUES
		('NSE:CUPID', '2026-12-07', 400.0),
		('NSE:CUPID', '2026-12-08', 420.0),
		('NSE:GODREJAGRO', '2026-12-08', 584.90),
		('NSE:OTHER1', '2026-12-08', 100.0);
	`)
	if err != nil {
		t.Fatalf("insert prices: %v", err)
	}
	_, err = db.db.ExecContext(ctx, `
		INSERT INTO pit_candidate_scores (as_of_date, index_name, method, ticker, sector, passed_stage1, raw_score, effective_score, vcp_ratio, delivery_delta, score_accel, selected) VALUES
		('2026-12-07', 'niftytotalmarket', 'earlymb', 'NSE:CUPID', 'Consumer', true, 42.0, 38.0, 0.50, 0.05, 0.20, true),
		('2026-12-08', 'niftytotalmarket', 'earlymb', 'NSE:CUPID', 'Consumer', true, 41.0, 37.5, 0.50, 0.04, 0.10, false),
		('2026-12-08', 'niftytotalmarket', 'earlymb', 'NSE:OTHER1', 'Tech', true, 31.0, 28.0, 0.60, 0.02, 0.05, false),
		('2026-12-08', 'niftytotalmarket', 'earlymb', 'NSE:GODREJAGRO', 'Consumer', true, 45.0, 39.0, 0.55, 0.06, 1.40, true);
	`)
	if err != nil {
		t.Fatalf("insert candidates: %v", err)
	}

	cfg := DefaultPaperLedgerConfig()
	if err := db.BackfillPaperLedger(ctx, "niftytotalmarket", "earlymb", cfg); err != nil {
		t.Fatalf("backfill failed: %v", err)
	}
	summary, err := db.AnalyzePaperLedger(ctx, "2026-12-08", "niftytotalmarket", "earlymb")
	if err != nil {
		t.Fatalf("analyze failed: %v", err)
	}

	if len(summary.OpenPositions) != 1 || summary.OpenPositions[0].Ticker != "NSE:CUPID" {
		t.Fatalf("expected only NSE:CUPID open, got %+v", summary.OpenPositions)
	}
	if summary.OpenPositions[0].DilutePending || summary.OpenPositions[0].AllocatedCapital != 20000.0 {
		t.Fatalf("expected NSE:CUPID undiluted at 20000, got %+v", summary.OpenPositions[0])
	}

	var foundAvoid bool
	for _, a := range summary.TodayActions {
		if a.Ticker == "NSE:GODREJAGRO" {
			if a.Action != "AVOID_SHADOW" || !strings.Contains(a.Reason, "Shadow1x=true") {
				t.Fatalf("expected GODREJAGRO AVOID_SHADOW with Shadow1x=true, got %+v", a)
			}
			foundAvoid = true
		}
	}
	if !foundAvoid {
		t.Fatalf("expected NSE:GODREJAGRO AVOID_SHADOW event in TodayActions: %+v", summary.TodayActions)
	}
}

func TestFIX02_DeduplicateSameDayDiluteAndHold(t *testing.T) {
	db := setupPaperLedgerTestDB(t)
	ctx := context.Background()

	_, err := db.db.ExecContext(ctx, `
		INSERT INTO paper_ledger_daily (as_of_date, index_name, method, base_capital, fresh_cash_added, cash_balance, invested_market_value, total_equity, realized_pnl, unrealized_pnl, open_count, pending_count, logic_sig)
		VALUES ('2026-12-09', 'niftytotalmarket', 'earlymb', 200000, 0, 190000, 10000, 200000, 0, 0, 1, 0, 'sig');
		INSERT INTO paper_ledger_positions (position_id, index_name, method, ticker, sector, status, signal_date, entry_date, entry_price, allocated_capital, initial_capital, shares, curr_price, curr_eff_score)
		VALUES ('pos1', 'niftytotalmarket', 'earlymb', 'NSE:CUPID', 'Consumer', 'OPEN', '2026-11-10', '2026-11-11', 300.0, 10000.0, 20000.0, 33.33, 469.50, 35.0);
		INSERT INTO paper_ledger_events (event_id, position_id, as_of_date, index_name, method, ticker, action, price, eff_score, reason) VALUES
		('ev1', 'pos1', '2026-12-09', 'niftytotalmarket', 'earlymb', 'NSE:CUPID', 'DILUTE_TRIM', 469.50, 35.0, 'Sector split (Consumer 20% -> 10%)'),
		('ev2', 'pos1', '2026-12-09', 'niftytotalmarket', 'earlymb', 'NSE:CUPID', 'HOLD', 469.50, 35.0, 'DISCRETIONARY_OVERRIDE (Day 21 | Trail ₹439.67 | CF T21_DECAY @ ₹469.50)');
	`)
	if err != nil {
		t.Fatalf("seed: %v", err)
	}

	summary, err := db.AnalyzePaperLedger(ctx, "2026-12-09", "niftytotalmarket", "earlymb")
	if err != nil {
		t.Fatalf("analyze failed: %v", err)
	}
	if len(summary.TodayActions) != 1 {
		t.Fatalf("expected 1 deduplicated row for NSE:CUPID, got %d: %+v", len(summary.TodayActions), summary.TodayActions)
	}
	row := summary.TodayActions[0]
	if row.Action != "DILUTE_TRIM" || row.FillNote != "Filled today" {
		t.Fatalf("expected DILUTE_TRIM Filled today, got %+v", row)
	}
	if !strings.Contains(row.Reason, "Remaining ₹10,000 HELD:") || !strings.Contains(row.Reason, "DISCRETIONARY_OVERRIDE") || !strings.Contains(row.Reason, "CF T21_DECAY") {
		t.Fatalf("expected merged HOLD audit text in DILUTE_TRIM reason, got: %s", row.Reason)
	}
}

func TestFIX03_FIX05_SectionE4TapeGradingAndE5RegimeValidation(t *testing.T) {
	if got := ClassifyTapeZ(1.28); got != "BALANCED_PARTICIPATION" {
		t.Fatalf("ClassifyTapeZ(1.28) = %s, want BALANCED_PARTICIPATION", got)
	}
	if got := ClassifyTapeZ(1.75); got != "ELEVATED_TAIL_BETA" {
		t.Fatalf("ClassifyTapeZ(1.75) = %s, want ELEVATED_TAIL_BETA", got)
	}
	if got := ClassifyTapeZ(2.20); got != "MAXIMUM_SEVERITY_BETA_BOUNCE" {
		t.Fatalf("ClassifyTapeZ(2.20) = %s, want MAXIMUM_SEVERITY_BETA_BOUNCE", got)
	}

	facts := &SynthesisPayload{
		AsOf:                     "2026-12-09",
		DeploymentStatus:         "MAINTAIN_ACTIVE",
		SectorDistributionAlerts: []string{"Consumer Cyclical"},
		TopCandidate: SynthesisTopCandidate{
			Ticker:                 "NSE:APOLLO",
			ValuationMosVsUniverse: 12.5,
		},
		ValPctMap: map[string]float64{
			"NSE:APOLLO": 80.0,
		},
		TapeSeverity: "MAXIMUM_SEVERITY_BETA_BOUNCE", // stale legacy label should be overridden by TapeZOK + TapeZ
		TapeZ:        1.28,
		TapeZOK:      true,
		Regime: SynthesisRegime{
			REff:                              0.95,
			BinaryMaturedExpDates:             1,
			BinaryExpansionBlocksFullyMatured: 0,
			RegimePolicySupported:             false,
		},
	}
	var buf bytes.Buffer
	RenderSectionE(&buf, facts)
	out := buf.String()

	if strings.Contains(out, "0 deployed; sector exposure suppressed in 100% cash") {
		t.Fatalf("expected E3 Correlated Beta Drag not to claim 0 deployed when MAINTAIN_ACTIVE, got:\n%s", out)
	}
	if !strings.Contains(out, "NSE:APOLLO (Within-Pool ValPct: 80th [display-only]") {
		t.Fatalf("expected E7 Top Candidate MOS to fall back to ValPctMap (80th) when held, got:\n%s", out)
	}

	if !strings.Contains(out, "Tape Grading         : BALANCED_PARTICIPATION (z=+1.28") {
		t.Fatalf("expected E4 Tape Grading to use BALANCED_PARTICIPATION, got:\n%s", out)
	}
	if !strings.Contains(out, "Regime Validation    : UNVALIDATED (Binary Exp Dates=1, Fully-Matured 21d Blocks=0/8; regime_policy_supported=false)") {
		t.Fatalf("expected E5 Regime Validation to match ENH-1.2 counters, got:\n%s", out)
	}
}

func TestFIX07_DirtyGuardStampsDirtyCaptureMode(t *testing.T) {
	db := setupPaperLedgerTestDB(t)
	ctx := context.Background()

	err := db.SaveRunSnapshot(ctx, &stockpicker.PITRunSnapshot{
		AsOfDate:          "2026-12-09",
		IndexName:         "niftytotalmarket",
		Method:            "earlymb",
		RegimeMultiplier:  0.90,
		TotalConstituents: 750,
		EngineCommit:      "6d53413+dirty",
		ConfigSHA:         "277462bc22a4b600",
		CaptureMode:       "LIVE", // must be overridden to DIRTY
	})
	if err != nil {
		t.Fatalf("RecordSnapshot failed: %v", err)
	}

	var mode string
	if err := db.db.QueryRowContext(ctx, `SELECT capture_mode FROM pit_runs WHERE as_of_date = '2026-12-09' AND index_name = 'niftytotalmarket' AND method = 'earlymb';`).Scan(&mode); err != nil {
		t.Fatalf("query capture_mode: %v", err)
	}
	if mode != "DIRTY" {
		t.Fatalf("expected capture_mode=DIRTY when +dirty commit, got %s", mode)
	}
}
