package pithistory

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

func setupPaperLedgerTestDB(t *testing.T) *DB {
	t.Helper()
	db, err := Open(":memory:")
	if err != nil {
		t.Fatalf("open in-memory db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	ctx := context.Background()
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS prices (date DATE, ticker VARCHAR, close DOUBLE, volume BIGINT);`,
	}
	for _, s := range stmts {
		if _, err := db.db.ExecContext(ctx, s); err != nil {
			t.Fatalf("exec %s: %v", s, err)
		}
	}
	return db
}

func TestPaperLedger_CoherentLifecycleAndSectorDilution(t *testing.T) {
	db := setupPaperLedgerTestDB(t)
	ctx := context.Background()
	sqlDB := db.db

	// Seed 4 trading days:
	// Day 1 (2026-11-24): SHRIPISTON selected (BUY_SIGNAL)
	// Day 2 (2026-11-25): SHRIPISTON fills at ₹100.00, then drops to EffScore 22.0 (< 30.0) -> EXIT_SIGNAL
	// Day 3 (2026-11-26): SHRIPISTON exits at ₹95.00 (-5.0%), ZYDUSLIFE selected (BUY_SIGNAL)
	// Day 4 (2026-11-27): ZYDUSLIFE fills at ₹500.00, and second Healthcare stock DRREDDY selected -> triggers sector split (10%/10%)
	dates := []string{"2026-11-24", "2026-11-25", "2026-11-26", "2026-11-27"}
	for _, d := range dates {
		_, err := sqlDB.ExecContext(ctx, `
			INSERT INTO pit_runs (as_of_date, index_name, method, regime_multiplier, total_constituents, stage1_survivors, selected_count, hurdle_raw_pts, created_at)
			VALUES (?, 'niftytotalmarket', 'earlymb', 0.90, 100, 20, 1, 30.0, CURRENT_TIMESTAMP);
		`, d)
		if err != nil {
			t.Fatalf("insert pit_run %s: %v", d, err)
		}
	}

	priceRows := []struct {
		date, ticker string
		close        float64
	}{
		{"2026-11-24", "NSE:SHRIPISTON", 98.0},
		{"2026-11-25", "NSE:SHRIPISTON", 100.0},
		{"2026-11-26", "NSE:SHRIPISTON", 95.0},
		{"2026-11-27", "NSE:SHRIPISTON", 92.0},
		{"2026-11-26", "NSE:ZYDUSLIFE", 495.0},
		{"2026-11-27", "NSE:ZYDUSLIFE", 500.0},
		{"2026-11-27", "NSE:DRREDDY", 1200.0},
	}
	for _, pr := range priceRows {
		if _, err := sqlDB.ExecContext(ctx, `INSERT INTO prices (date, ticker, close, volume) VALUES (?, ?, ?, 10000);`, pr.date, pr.ticker, pr.close); err != nil {
			t.Fatalf("insert price: %v", err)
		}
	}

	candRows := []struct {
		date, ticker, sector string
		passed               bool
		raw, eff             float64
		selected             bool
	}{
		{"2026-11-24", "NSE:SHRIPISTON", "Cons Cyclical", true, 42.0, 37.8, true},
		{"2026-11-25", "NSE:SHRIPISTON", "Cons Cyclical", false, 24.6, 22.1, false},
		{"2026-11-26", "NSE:SHRIPISTON", "Cons Cyclical", false, 15.1, 13.6, false},
		{"2026-11-26", "NSE:ZYDUSLIFE", "Healthcare", true, 40.0, 36.0, true},
		{"2026-11-27", "NSE:ZYDUSLIFE", "Healthcare", true, 41.0, 36.9, false},
		{"2026-11-27", "NSE:DRREDDY", "Healthcare", true, 39.0, 35.1, true},
	}
	for _, cr := range candRows {
		_, err := sqlDB.ExecContext(ctx, `
			INSERT INTO pit_candidate_scores (as_of_date, index_name, method, ticker, sector, passed_stage1, raw_score, effective_score, selected)
			VALUES (?, 'niftytotalmarket', 'earlymb', ?, ?, ?, ?, ?, ?);
		`, cr.date, cr.ticker, cr.sector, cr.passed, cr.raw, cr.eff, cr.selected)
		if err != nil {
			t.Fatalf("insert candidate: %v", err)
		}
	}

	if err := db.BackfillPaperLedger(ctx, "niftytotalmarket", "earlymb", DefaultPaperLedgerConfig()); err != nil {
		t.Fatalf("backfill failed: %v", err)
	}

	summary, err := db.AnalyzePaperLedger(ctx, "2026-11-27", "niftytotalmarket", "earlymb")
	if err != nil {
		t.Fatalf("analyze failed: %v", err)
	}

	if summary.ClosedTrades != 1 {
		t.Fatalf("expected 1 closed trade (SHRIPISTON), got %d", summary.ClosedTrades)
	}
	closed := summary.RecentClosed[0]
	if closed.Ticker != "NSE:SHRIPISTON" || closed.EntryDate != "2026-11-25" || closed.ExitDate != "2026-11-26" {
		t.Fatalf("unexpected closed trade: %+v", closed)
	}
	if closed.RealizedPnLINR != -1000.0 {
		t.Fatalf("expected -₹1,000 realized PnL on ₹20,000 (100 -> 95), got %.2f", closed.RealizedPnLINR)
	}

	// On 2026-11-27: ZYDUSLIFE is OPEN (with dilute_pending=true) and DRREDDY is OPEN_PENDING (₹10,000)
	if len(summary.OpenPositions) != 2 {
		t.Fatalf("expected 2 open/pending positions, got %d", len(summary.OpenPositions))
	}
	var foundDrReddy bool
	for _, op := range summary.OpenPositions {
		if op.Ticker == "NSE:DRREDDY" {
			foundDrReddy = true
			if op.Status != PaperStatusOpenPending || op.AllocatedCapital != 10000.0 {
				t.Fatalf("expected DRREDDY OPEN_PENDING at ₹10,000 (sector split), got status=%s cap=%.0f", op.Status, op.AllocatedCapital)
			}
		}
	}
	if !foundDrReddy {
		t.Fatalf("expected NSE:DRREDDY in open positions")
	}

	// Render check
	var buf bytes.Buffer
	RenderPaperLedgerSection(&buf, summary)
	out := buf.String()
	if !strings.Contains(out, "MODEL PAPER PORTFOLIO LEDGER") || !strings.Contains(out, "NSE:SHRIPISTON") || !strings.Contains(out, "NSE:DRREDDY") {
		t.Fatalf("unexpected rendered output:\n%s", out)
	}
}

func TestPaperLedger_BreakdownOverrideCompoundGuard(t *testing.T) {
	db := setupPaperLedgerTestDB(t)
	ctx := context.Background()
	sqlDB := db.db

	// 5 trading days:
	// 11-23: ZYDUSLIFE (loser), REBOUND (CUPID 11-11 rebound-lag), WINNER (CUPID winner) selected
	// 11-24: All 3 fill at ₹100.00
	// 11-25: Scores drop sharply (sets up 3D lag for REBOUND)
	// 11-26: Scores stabilize/drop
	// 11-27:
	//   - ZYDUSLIFE: px=₹93.60 (-6.40% <= -5%), raw drops 38 -> 22 (d1=-16, quar=true) -> MUST EXIT (BREAKDOWN_OVERRIDE)
	//   - REBOUND:   px=₹94.00 (-6.00% <= -5%), raw 45(11-24) -> 20(11-25) -> 22(11-26) -> 36.8(11-27): d1=+14.8 > 0, d3=-8.2 <= -8 (quar=true) -> MUST HOLD
	//   - WINNER:    px=₹110.00 (+10.0% > 0%), raw drops 45 -> 30 (d1=-15, quar=true) -> MUST HOLD
	dates := []string{"2026-11-23", "2026-11-24", "2026-11-25", "2026-11-26", "2026-11-27"}
	for _, d := range dates {
		_, err := sqlDB.ExecContext(ctx, `
			INSERT INTO pit_runs (as_of_date, index_name, method, regime_multiplier, total_constituents, stage1_survivors, selected_count, hurdle_raw_pts, created_at)
			VALUES (?, 'niftytotalmarket', 'earlymb', 0.90, 100, 20, 3, 30.0, CURRENT_TIMESTAMP);
		`, d)
		if err != nil {
			t.Fatalf("insert pit_run %s: %v", d, err)
		}
	}

	priceRows := []struct {
		date, ticker string
		close        float64
	}{
		{"2026-11-23", "NSE:ZYDUSLIFE", 99.0},
		{"2026-11-24", "NSE:ZYDUSLIFE", 100.0},
		{"2026-11-25", "NSE:ZYDUSLIFE", 98.0},
		{"2026-11-26", "NSE:ZYDUSLIFE", 97.0},
		{"2026-11-27", "NSE:ZYDUSLIFE", 93.6},

		{"2026-11-23", "NSE:REBOUND", 99.0},
		{"2026-11-24", "NSE:REBOUND", 100.0},
		{"2026-11-25", "NSE:REBOUND", 96.0},
		{"2026-11-26", "NSE:REBOUND", 96.0},
		{"2026-11-27", "NSE:REBOUND", 94.0},

		{"2026-11-23", "NSE:WINNER", 99.0},
		{"2026-11-24", "NSE:WINNER", 100.0},
		{"2026-11-25", "NSE:WINNER", 104.0},
		{"2026-11-26", "NSE:WINNER", 108.0},
		{"2026-11-27", "NSE:WINNER", 110.0},
	}
	for _, pr := range priceRows {
		if _, err := sqlDB.ExecContext(ctx, `INSERT INTO prices (date, ticker, close, volume) VALUES (?, ?, ?, 10000);`, pr.date, pr.ticker, pr.close); err != nil {
			t.Fatalf("insert price: %v", err)
		}
	}

	candRows := []struct {
		date, ticker, sector string
		raw, eff, vcp, deliv float64
		selected             bool
	}{
		{"2026-11-23", "NSE:ZYDUSLIFE", "Healthcare", 40.0, 36.0, 0.90, 0.02, true},
		{"2026-11-24", "NSE:ZYDUSLIFE", "Healthcare", 40.0, 36.0, 0.90, 0.02, false},
		{"2026-11-25", "NSE:ZYDUSLIFE", "Healthcare", 39.0, 35.1, 0.90, 0.02, false},
		{"2026-11-26", "NSE:ZYDUSLIFE", "Healthcare", 38.0, 34.2, 0.90, 0.01, false},
		{"2026-11-27", "NSE:ZYDUSLIFE", "Healthcare", 22.0, 28.6, 0.98, -0.085, false},

		{"2026-11-23", "NSE:REBOUND", "Consumer Defensive", 45.0, 40.5, 0.80, 0.02, true},
		{"2026-11-24", "NSE:REBOUND", "Consumer Defensive", 45.0, 40.5, 0.80, 0.02, false},
		{"2026-11-25", "NSE:REBOUND", "Consumer Defensive", 30.0, 32.0, 0.80, 0.02, false},
		{"2026-11-26", "NSE:REBOUND", "Consumer Defensive", 22.0, 26.0, 0.80, 0.01, false},
		{"2026-11-27", "NSE:REBOUND", "Consumer Defensive", 36.8, 28.0, 0.80, 0.015, false},

		{"2026-11-23", "NSE:WINNER", "Industrials", 45.0, 40.5, 0.70, 0.05, true},
		{"2026-11-24", "NSE:WINNER", "Industrials", 45.0, 40.5, 0.70, 0.05, false},
		{"2026-11-25", "NSE:WINNER", "Industrials", 45.0, 40.5, 0.70, 0.05, false},
		{"2026-11-26", "NSE:WINNER", "Industrials", 45.0, 40.5, 0.70, 0.05, false},
		{"2026-11-27", "NSE:WINNER", "Industrials", 30.0, 32.0, 0.80, 0.04, false},
	}
	for _, cr := range candRows {
		_, err := sqlDB.ExecContext(ctx, `
			INSERT INTO pit_candidate_scores (as_of_date, index_name, method, ticker, sector, passed_stage1, raw_score, effective_score, vcp_ratio, delivery_delta, selected)
			VALUES (?, 'niftytotalmarket', 'earlymb', ?, ?, true, ?, ?, ?, ?, ?);
		`, cr.date, cr.ticker, cr.sector, cr.raw, cr.eff, cr.vcp, cr.deliv, cr.selected)
		if err != nil {
			t.Fatalf("insert candidate: %v", err)
		}
	}

	if err := db.BackfillPaperLedger(ctx, "niftytotalmarket", "earlymb", DefaultPaperLedgerConfig()); err != nil {
		t.Fatalf("backfill failed: %v", err)
	}

	summary, err := db.AnalyzePaperLedger(ctx, "2026-11-27", "niftytotalmarket", "earlymb")
	if err != nil {
		t.Fatalf("analyze failed: %v", err)
	}

	actions := make(map[string]PaperActionItem)
	for _, a := range summary.TodayActions {
		actions[a.Ticker] = a
	}

	if a, ok := actions["NSE:ZYDUSLIFE"]; !ok || a.Action != "EXIT_SIGNAL" || !strings.HasPrefix(a.Reason, "BREAKDOWN_OVERRIDE") {
		t.Fatalf("expected NSE:ZYDUSLIFE EXIT_SIGNAL via BREAKDOWN_OVERRIDE, got %+v", a)
	}
	if a, ok := actions["NSE:REBOUND"]; !ok || a.Action != "HOLD" {
		t.Fatalf("expected NSE:REBOUND to HOLD (d1 > 0 rebound-lag guard), got %+v", a)
	}
	if a, ok := actions["NSE:WINNER"]; !ok || a.Action != "HOLD" {
		t.Fatalf("expected NSE:WINNER to HOLD (positive return guard), got %+v", a)
	}
}

func TestPaperLedger_MissingFundamentalFreezeAndNoDuplicateBuyFillHold(t *testing.T) {
	db := setupPaperLedgerTestDB(t)
	ctx := context.Background()
	sqlDB := db.db

	// 3 trading days:
	// 09-15: CUPID selected
	// 09-16: CUPID fills (BUY_FILL) AND SHREEJISPG selected -> CUPID must have only 1 action (BUY_FILL, no duplicate HOLD)
	// 09-17: CUPID has passed_stage1=false, data_fetch_failed=false, rejection_reason='Missing fundamental data' -> must HOLD, not STAGE1_FAIL
	//        SHREEJISPG fills (BUY_FILL) and stays intact -> must have only 1 action (BUY_FILL, no duplicate HOLD)
	dates := []string{"2026-09-15", "2026-09-16", "2026-09-17"}
	for _, d := range dates {
		_, err := sqlDB.ExecContext(ctx, `
			INSERT INTO pit_runs (as_of_date, index_name, method, regime_multiplier, total_constituents, stage1_survivors, selected_count, hurdle_raw_pts, created_at)
			VALUES (?, 'niftytotalmarket', 'earlymb', 0.90, 100, 20, 1, 30.0, CURRENT_TIMESTAMP);
		`, d)
		if err != nil {
			t.Fatalf("insert pit_run %s: %v", d, err)
		}
	}

	priceRows := []struct {
		date, ticker string
		close        float64
	}{
		{"2026-09-15", "NSE:CUPID", 280.0},
		{"2026-09-16", "NSE:CUPID", 281.0},
		{"2026-09-17", "NSE:CUPID", 279.0},
		{"2026-09-16", "NSE:SHREEJISPG", 920.0},
		{"2026-09-17", "NSE:SHREEJISPG", 923.7},
	}
	for _, pr := range priceRows {
		if _, err := sqlDB.ExecContext(ctx, `INSERT INTO prices (date, ticker, close, volume) VALUES (?, ?, ?, 10000);`, pr.date, pr.ticker, pr.close); err != nil {
			t.Fatalf("insert price: %v", err)
		}
	}

	candRows := []struct {
		date, ticker, sector string
		passed               bool
		rej                  string
		raw, eff             float64
		selected             bool
	}{
		{"2026-09-15", "NSE:CUPID", "Consumer Defensive", true, "", 40.0, 36.0, true},
		{"2026-09-16", "NSE:CUPID", "Consumer Defensive", true, "", 40.0, 36.0, false},
		{"2026-09-17", "NSE:CUPID", "Consumer Defensive", false, "Missing fundamental data", 0.0, 0.0, false},
		{"2026-09-16", "NSE:SHREEJISPG", "Industrials", true, "", 38.0, 34.2, true},
		{"2026-09-17", "NSE:SHREEJISPG", "Industrials", true, "", 39.0, 35.1, false},
	}
	for _, cr := range candRows {
		_, err := sqlDB.ExecContext(ctx, `
			INSERT INTO pit_candidate_scores (as_of_date, index_name, method, ticker, sector, passed_stage1, data_fetch_failed, rejection_reason, raw_score, effective_score, selected)
			VALUES (?, 'niftytotalmarket', 'earlymb', ?, ?, ?, false, ?, ?, ?, ?);
		`, cr.date, cr.ticker, cr.sector, cr.passed, cr.rej, cr.raw, cr.eff, cr.selected)
		if err != nil {
			t.Fatalf("insert candidate: %v", err)
		}
	}

	if err := db.BackfillPaperLedger(ctx, "niftytotalmarket", "earlymb", DefaultPaperLedgerConfig()); err != nil {
		t.Fatalf("backfill failed: %v", err)
	}

	summary, err := db.AnalyzePaperLedger(ctx, "2026-09-17", "niftytotalmarket", "earlymb")
	if err != nil {
		t.Fatalf("analyze failed: %v", err)
	}

	if summary.ClosedTrades != 0 {
		t.Fatalf("expected 0 closed trades (Missing fundamental data must freeze/hold, not liquidate), got %d", summary.ClosedTrades)
	}

	shreeCount := 0
	var cupidAction, shreeAction string
	for _, a := range summary.TodayActions {
		if a.Ticker == "NSE:CUPID" {
			cupidAction = a.Action
		}
		if a.Ticker == "NSE:SHREEJISPG" {
			shreeCount++
			shreeAction = a.Action
		}
	}
	if cupidAction != "HOLD" {
		t.Fatalf("expected NSE:CUPID action=HOLD on missing fundamental data, got %q", cupidAction)
	}
	if shreeCount != 1 || shreeAction != "BUY_FILL" {
		t.Fatalf("expected exactly 1 BUY_FILL action for NSE:SHREEJISPG on fill day (no duplicate HOLD), got count=%d action=%q", shreeCount, shreeAction)
	}

	// Verify SyncPaperLedger auto-replays when logic_sig is stale even if maxDate >= latestDate.
	if _, err := sqlDB.ExecContext(ctx, `UPDATE paper_ledger_daily SET logic_sig = 'v1_stale' WHERE index_name = 'niftytotalmarket' AND method = 'earlymb';`); err != nil {
		t.Fatalf("mark logic_sig stale: %v", err)
	}
	if err := db.SyncPaperLedger(ctx, "niftytotalmarket", "earlymb", "2026-09-17", DefaultPaperLedgerConfig()); err != nil {
		t.Fatalf("SyncPaperLedger auto-replay failed: %v", err)
	}
	var gotSig string
	if err := sqlDB.QueryRowContext(ctx, `SELECT MIN(COALESCE(logic_sig, '')) FROM paper_ledger_daily WHERE index_name = 'niftytotalmarket' AND method = 'earlymb';`).Scan(&gotSig); err != nil {
		t.Fatalf("query logic_sig: %v", err)
	}
	if gotSig != paperLedgerSignature(DefaultPaperLedgerConfig()) {
		t.Fatalf("expected SyncPaperLedger to refresh stale logic_sig to %q, got %q", paperLedgerSignature(DefaultPaperLedgerConfig()), gotSig)
	}
}

func TestDataIntegrityGate_BlocksBuysAllowsHoldsAndSyncsA1E8(t *testing.T) {
	db := setupPaperLedgerTestDB(t)
	ctx := context.Background()
	sqlDB := db.db

	// Day 1 (2026-11-26): HELDSTOCK is selected & queued
	if _, err := sqlDB.ExecContext(ctx, `
		INSERT INTO pit_runs (as_of_date, index_name, method, regime_multiplier, total_constituents, stage1_survivors, selected_count, hurdle_raw_pts, created_at)
		VALUES ('2026-11-26', 'niftytotalmarket', 'earlymb', 0.90, 100, 20, 1, 30.0, CURRENT_TIMESTAMP);
	`); err != nil {
		t.Fatalf("insert pit_run 2026-11-26: %v", err)
	}
	for _, q := range []string{
		`INSERT INTO prices VALUES ('2026-11-26', 'NSE:HELDSTOCK', 100.0, 10000), ('2026-11-27', 'NSE:HELDSTOCK', 102.0, 10000), ('2026-11-27', 'NSE:NEWPICK', 200.0, 10000);`,
		`INSERT INTO pit_candidate_scores (as_of_date, index_name, method, ticker, sector, passed_stage1, raw_score, smoothed_score, effective_score, selected, outcome) VALUES
			('2026-11-26', 'niftytotalmarket', 'earlymb', 'NSE:HELDSTOCK', 'Industrials', true, 40.0, 36.0, 36.0, true, 'SELECTED');`,
	} {
		if _, err := sqlDB.ExecContext(ctx, q); err != nil {
			t.Fatalf("seed day 1 failed: %v", err)
		}
	}

	if err := db.SyncPaperLedger(ctx, "niftytotalmarket", "earlymb", "2026-11-26", DefaultPaperLedgerConfig()); err != nil {
		t.Fatalf("sync day 1: %v", err)
	}

	// Day 2 (2026-11-27): HELDSTOCK remains intact, NEWPICK is selected, but pit_data_health has prices_stale_count=10 -> hard data integrity gate!
	for _, q := range []string{
		`INSERT INTO pit_runs (as_of_date, index_name, method, regime_multiplier, total_constituents, stage1_survivors, selected_count, hurdle_raw_pts, created_at)
			VALUES ('2026-11-27', 'niftytotalmarket', 'earlymb', 0.90, 100, 20, 1, 30.0, CURRENT_TIMESTAMP);`,
		`INSERT INTO pit_candidate_scores (as_of_date, index_name, method, ticker, sector, passed_stage1, raw_score, smoothed_score, effective_score, selected, outcome) VALUES
			('2026-11-27', 'niftytotalmarket', 'earlymb', 'NSE:HELDSTOCK', 'Industrials', true, 38.0, 35.0, 35.0, false, 'HOLD'),
			('2026-11-27', 'niftytotalmarket', 'earlymb', 'NSE:NEWPICK', 'Autos', true, 45.0, 34.0, 34.0, true, 'SELECTED');`,
		`INSERT INTO pit_data_health (as_of_date, index_name, method, total_candidates, prices_stale_count, delivery_stale_count, dropped_holdings_count, health_status)
			VALUES ('2026-11-27', 'niftytotalmarket', 'earlymb', 100, 10, 0, 0, 'DEGRADED');`,
	} {
		if _, err := sqlDB.ExecContext(ctx, q); err != nil {
			t.Fatalf("seed day 2 failed: %v", err)
		}
	}

	latestRun := &RunSummaryRow{AsOfDate: "2026-11-27", RegimeMultiplier: 0.90, RRaw: 0.90}
	execReport := &ExecutiveSummaryReport{
		AsOfDate:           "2026-11-27",
		ActiveHoldingCount: 1,
	}
	execReport.Decision.ExecutionDirective = "DEPLOY"
	facts := db.BuildSynthesisFacts(ctx, "niftytotalmarket", "earlymb", latestRun, nil, []RunSummaryRow{*latestRun}, execReport, nil, nil, nil, nil, nil, nil, nil, nil, nil, AnalysisOptions{})
	if facts.DeploymentStatus != "DEPLOYMENT_GATED_DATA_INTEGRITY" {
		t.Fatalf("expected DEPLOYMENT_GATED_DATA_INTEGRITY, got %s", facts.DeploymentStatus)
	}

	if facts.DeploymentStatus == "DEPLOYMENT_GATED_DATA_INTEGRITY" {
		execReport.Decision.ExecutionDirective = "HOLD / DO NOT DEPLOY — DATA INTEGRITY GATE (" + strings.Join(facts.DataIntegrityFlags, ", ") + ")"
	}

	cfg := DefaultPaperLedgerConfig()
	cfg.DataIntegrityGated = facts.DeploymentStatus == "DEPLOYMENT_GATED_DATA_INTEGRITY"
	if err := db.SyncPaperLedger(ctx, "niftytotalmarket", "earlymb", "2026-11-27", cfg); err != nil {
		t.Fatalf("sync day 2: %v", err)
	}

	var newPickCount, heldOpenCount int
	_ = sqlDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM paper_ledger_positions WHERE ticker = 'NSE:NEWPICK'`).Scan(&newPickCount)
	_ = sqlDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM paper_ledger_positions WHERE ticker = 'NSE:HELDSTOCK' AND status = 'OPEN'`).Scan(&heldOpenCount)
	if newPickCount != 0 {
		t.Errorf("expected NEWPICK to be blocked by gate, got %d positions", newPickCount)
	}
	if heldOpenCount != 1 {
		t.Errorf("expected HELDSTOCK to fill and stay OPEN, got %d", heldOpenCount)
	}

	var a1Buf, e8Buf bytes.Buffer
	RenderSectionA1(&a1Buf, execReport)
	RenderSectionE(&e8Buf, facts)
	if !strings.Contains(a1Buf.String(), "HOLD / DO NOT DEPLOY") {
		t.Errorf("expected A1 to print HOLD / DO NOT DEPLOY, got:\n%s", a1Buf.String())
	}
	if !strings.Contains(e8Buf.String(), "HOLD / DO NOT DEPLOY") {
		t.Errorf("expected E8 to print HOLD / DO NOT DEPLOY, got:\n%s", e8Buf.String())
	}
}

func TestPaperLedger_EnforceCashCap_HardSkip(t *testing.T) {
	db := setupPaperLedgerTestDB(t)
	ctx := context.Background()
	sqlDB := db.db

	if _, err := sqlDB.ExecContext(ctx, `
		INSERT INTO pit_runs (as_of_date, index_name, method, regime_multiplier, total_constituents, stage1_survivors, selected_count, hurdle_raw_pts, created_at)
		VALUES ('2026-11-26', 'niftytotalmarket', 'earlymb', 0.90, 100, 20, 2, 30.0, CURRENT_TIMESTAMP);
	`); err != nil {
		t.Fatalf("insert pit_run: %v", err)
	}
	for _, q := range []string{
		`INSERT INTO prices VALUES ('2026-11-26', 'NSE:STOCKA', 100.0, 10000), ('2026-11-26', 'NSE:STOCKB', 200.0, 10000);`,
		`INSERT INTO pit_candidate_scores (as_of_date, index_name, method, ticker, sector, passed_stage1, raw_score, smoothed_score, effective_score, selected, outcome) VALUES
			('2026-11-26', 'niftytotalmarket', 'earlymb', 'NSE:STOCKA', 'Industrials', true, 45.0, 42.0, 42.0, true, 'SELECTED'),
			('2026-11-26', 'niftytotalmarket', 'earlymb', 'NSE:STOCKB', 'Healthcare', true, 40.0, 38.0, 38.0, true, 'SELECTED');`,
	} {
		if _, err := sqlDB.ExecContext(ctx, q); err != nil {
			t.Fatalf("seed failed: %v", err)
		}
	}

	cfg := DefaultPaperLedgerConfig()
	cfg.BaseCapital = 25000.0
	cfg.SlotCapital = 20000.0
	cfg.EnforceCashCap = true
	if err := db.SyncPaperLedger(ctx, "niftytotalmarket", "earlymb", "2026-11-26", cfg); err != nil {
		t.Fatalf("sync failed: %v", err)
	}

	summary, err := db.AnalyzePaperLedger(ctx, "2026-11-26", "niftytotalmarket", "earlymb")
	if err != nil {
		t.Fatalf("analyze failed: %v", err)
	}
	if summary.FreshCashAdded != 0 {
		t.Fatalf("expected FreshCashAdded=0 under EnforceCashCap, got %.2f", summary.FreshCashAdded)
	}
	if summary.PendingCount != 1 {
		t.Fatalf("expected 1 OPEN_PENDING position (STOCKA), got %d", summary.PendingCount)
	}

	var actionA, actionB, reasonB string
	for _, a := range summary.TodayActions {
		if a.Ticker == "NSE:STOCKA" {
			actionA = a.Action
		}
		if a.Ticker == "NSE:STOCKB" {
			actionB = a.Action
			reasonB = a.Reason
		}
	}
	if actionA != "BUY_SIGNAL" {
		t.Errorf("expected NSE:STOCKA BUY_SIGNAL, got %q", actionA)
	}
	if actionB != "CASH_SKIP" || !strings.Contains(reasonB, "INSUFFICIENT_CASH") {
		t.Errorf("expected NSE:STOCKB CASH_SKIP with INSUFFICIENT_CASH, got action=%q reason=%q", actionB, reasonB)
	}
}

func TestPaperLedger_BreakdownOverride_RequiresNegDeliv_And_ScoreAccelDefer(t *testing.T) {
	db := setupPaperLedgerTestDB(t)
	ctx := context.Background()
	sqlDB := db.db

	dates := []string{"2026-11-23", "2026-11-24", "2026-11-25"}
	for _, d := range dates {
		if _, err := sqlDB.ExecContext(ctx, `
			INSERT INTO pit_runs (as_of_date, index_name, method, regime_multiplier, total_constituents, stage1_survivors, selected_count, hurdle_raw_pts, created_at)
			VALUES (?, 'niftytotalmarket', 'earlymb', 0.90, 100, 20, 1, 30.0, CURRENT_TIMESTAMP);
		`, d); err != nil {
			t.Fatalf("insert pit_run %s: %v", d, err)
		}
	}

	// SHAKEOUT: -5.6% price drop + quarantined, but positive delivery (+2.4%) -> MUST HOLD under BreakdownRequireNegDeliv=true
	// SPIKE: high ScoreAccel (2.10 > 1.50) -> MUST DEFER new entry
	// NEWDAY1: NULL score_accel -> MUST scan as 0.0 and BUY_SIGNAL cleanly
	for _, pr := range []struct {
		d, tk string
		px    float64
	}{
		{"2026-11-23", "NSE:SHAKEOUT", 100.0},
		{"2026-11-24", "NSE:SHAKEOUT", 100.0},
		{"2026-11-25", "NSE:SHAKEOUT", 94.4},
		{"2026-11-25", "NSE:SPIKE", 50.0},
		{"2026-11-25", "NSE:NEWDAY1", 75.0},
	} {
		if _, err := sqlDB.ExecContext(ctx, `INSERT INTO prices (ticker, date, close) VALUES (?, ?, ?)`, pr.tk, pr.d, pr.px); err != nil {
			t.Fatalf("insert price: %v", err)
		}
	}

	if _, err := sqlDB.ExecContext(ctx, `
		INSERT INTO pit_candidate_scores (as_of_date, index_name, method, ticker, sector, passed_stage1, raw_score, effective_score, vcp_ratio, delivery_delta, score_accel, selected)
		VALUES
			('2026-11-23', 'niftytotalmarket', 'earlymb', 'NSE:SHAKEOUT', 'Consumer Defensive', true, 42.0, 38.0, 0.70, 0.03, 0.50, true),
			('2026-11-24', 'niftytotalmarket', 'earlymb', 'NSE:SHAKEOUT', 'Consumer Defensive', true, 40.0, 37.0, 0.72, 0.02, 0.20, false),
			('2026-11-25', 'niftytotalmarket', 'earlymb', 'NSE:SHAKEOUT', 'Consumer Defensive', true, 22.0, 29.0, 0.90, 0.024, -0.50, false),
			('2026-11-25', 'niftytotalmarket', 'earlymb', 'NSE:SPIKE', 'Industrials', true, 45.0, 36.0, 0.65, 0.08, 2.10, true),
			('2026-11-25', 'niftytotalmarket', 'earlymb', 'NSE:NEWDAY1', 'Healthcare', true, 38.0, 34.0, 0.68, 0.06, NULL, true);
	`); err != nil {
		t.Fatalf("insert candidates: %v", err)
	}

	cfg := DefaultPaperLedgerConfig()
	if err := db.BackfillPaperLedger(ctx, "niftytotalmarket", "earlymb", cfg); err != nil {
		t.Fatalf("backfill failed: %v", err)
	}
	summary, err := db.AnalyzePaperLedger(ctx, "2026-11-25", "niftytotalmarket", "earlymb")
	if err != nil {
		t.Fatalf("analyze failed: %v", err)
	}

	actions := make(map[string]PaperActionItem)
	for _, a := range summary.TodayActions {
		actions[a.Ticker] = a
	}
	if a, ok := actions["NSE:SHAKEOUT"]; !ok || a.Action != "HOLD" {
		t.Fatalf("expected NSE:SHAKEOUT to HOLD when DeliveryDelta > 0, got %+v", a)
	}
	if _, spiked := actions["NSE:SPIKE"]; spiked {
		t.Fatalf("expected NSE:SPIKE (ScoreAccel 2.10 > 1.50) to be deferred, got %+v", actions["NSE:SPIKE"])
	}
	if a, ok := actions["NSE:NEWDAY1"]; !ok || a.Action != "BUY_SIGNAL" {
		t.Fatalf("expected NSE:NEWDAY1 (NULL score_accel) to emit BUY_SIGNAL, got %+v", a)
	}

	// Verify Beta-Bounce starter sizing overlay (10% = ₹10,000 instead of 20% = ₹20,000)
	dbBeta := setupPaperLedgerTestDB(t)
	if _, err := dbBeta.db.ExecContext(ctx, `INSERT INTO pit_runs (as_of_date, index_name, method, regime_multiplier, total_constituents, stage1_survivors, selected_count, hurdle_raw_pts, created_at) VALUES ('2026-11-25', 'niftytotalmarket', 'earlymb', 0.90, 100, 20, 1, 30.0, CURRENT_TIMESTAMP);`); err != nil {
		t.Fatalf("insert pit_run: %v", err)
	}
	if _, err := dbBeta.db.ExecContext(ctx, `INSERT INTO prices (ticker, date, close) VALUES ('NSE:STARTER', '2026-11-25', 100.0);`); err != nil {
		t.Fatalf("insert price: %v", err)
	}
	if _, err := dbBeta.db.ExecContext(ctx, `INSERT INTO pit_candidate_scores (as_of_date, index_name, method, ticker, sector, passed_stage1, raw_score, effective_score, vcp_ratio, delivery_delta, score_accel, selected) VALUES ('2026-11-25', 'niftytotalmarket', 'earlymb', 'NSE:STARTER', 'Industrials', true, 40.0, 36.0, 0.65, 0.06, 0.50, true);`); err != nil {
		t.Fatalf("insert cand: %v", err)
	}
	betaCfg := DefaultPaperLedgerConfig()
	betaCfg.IsBetaBounceTape = true
	if err := dbBeta.SyncPaperLedger(ctx, "niftytotalmarket", "earlymb", "2026-11-25", betaCfg); err != nil {
		t.Fatalf("sync beta bounce: %v", err)
	}
	betaSum, err := dbBeta.AnalyzePaperLedger(ctx, "2026-11-25", "niftytotalmarket", "earlymb")
	if err != nil {
		t.Fatalf("analyze beta bounce: %v", err)
	}
	if len(betaSum.TodayActions) != 1 || betaSum.TodayActions[0].Capital != 10000.0 || !strings.Contains(betaSum.TodayActions[0].Reason, "BETA_BOUNCE_STARTER") {
		t.Fatalf("expected 10%% starter ₹10,000 with BETA_BOUNCE_STARTER, got %+v", betaSum.TodayActions)
	}

	// Verify MaxOpenPositions cap (e.g., 2 slots max blocks 3rd qualified candidate)
	dbCap := setupPaperLedgerTestDB(t)
	if _, err := dbCap.db.ExecContext(ctx, `INSERT INTO pit_runs (as_of_date, index_name, method, regime_multiplier, total_constituents, stage1_survivors, selected_count, hurdle_raw_pts, created_at) VALUES ('2026-11-25', 'niftytotalmarket', 'earlymb', 0.90, 100, 20, 3, 30.0, CURRENT_TIMESTAMP);`); err != nil {
		t.Fatalf("insert pit_run: %v", err)
	}
	for i, tk := range []string{"NSE:CAP1", "NSE:CAP2", "NSE:CAP3"} {
		sec := []string{"Industrials", "Healthcare", "Technology"}[i]
		if _, err := dbCap.db.ExecContext(ctx, `INSERT INTO prices (ticker, date, close) VALUES (?, '2026-11-25', 100.0)`, tk); err != nil {
			t.Fatalf("insert price: %v", err)
		}
		if _, err := dbCap.db.ExecContext(ctx, `INSERT INTO pit_candidate_scores (as_of_date, index_name, method, ticker, sector, passed_stage1, raw_score, effective_score, vcp_ratio, delivery_delta, score_accel, selected) VALUES ('2026-11-25', 'niftytotalmarket', 'earlymb', ?, ?, true, 40.0, ?, 0.65, 0.06, 0.50, true)`, tk, sec, 38.0-float64(i)); err != nil {
			t.Fatalf("insert cand: %v", err)
		}
	}
	capCfg := DefaultPaperLedgerConfig()
	capCfg.MaxOpenPositions = 2
	if err := dbCap.SyncPaperLedger(ctx, "niftytotalmarket", "earlymb", "2026-11-25", capCfg); err != nil {
		t.Fatalf("sync cap: %v", err)
	}
	capSum, err := dbCap.AnalyzePaperLedger(ctx, "2026-11-25", "niftytotalmarket", "earlymb")
	if err != nil {
		t.Fatalf("analyze cap: %v", err)
	}
	if capSum.PendingCount != 2 {
		t.Fatalf("expected MaxOpenPositions=2 to cap pending buys at 2, got %d", capSum.PendingCount)
	}
}
