package pithistory

import (
	"context"
	"path/filepath"
	"testing"
)

func TestPrintRegimeConditionalReturns_Database(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "test_strat.db")

	db, err := Open(dbPath)
	if err != nil {
		t.Fatalf("failed to open test db: %v", err)
	}
	defer db.Close()

	// 1. Empty case
	err = db.PrintRegimeConditionalReturns(ctx, "niftytotalmarket", "earlymb")
	if err != nil {
		t.Errorf("expected nil error on empty history, got: %v", err)
	}

	// 2. Seed trading_days
	_, err = db.db.ExecContext(ctx, `
CREATE TABLE IF NOT EXISTS trading_days (
    d DATE PRIMARY KEY,
    seq INTEGER
);
INSERT INTO trading_days (d, seq)
VALUES 
    ('2026-08-01', 1),
    ('2026-08-25', 20),
    ('2026-08-26', 21);
`)
	if err != nil {
		t.Fatalf("seeding trading_days: %v", err)
	}

	// 3. Seed pit_runs across 2 regime states: Expansion (1.0) and Contraction (0.20)
	_, err = db.db.ExecContext(ctx, `
INSERT INTO pit_runs (as_of_date, index_name, method, regime_multiplier, total_constituents, stage1_survivors, selected_count)
VALUES 
    ('2026-08-01', 'niftytotalmarket', 'earlymb', 1.0, 10, 5, 2),
    ('2026-08-25', 'niftytotalmarket', 'earlymb', 0.20, 10, 2, 0);
`)
	if err != nil {
		t.Fatalf("seeding pit_runs: %v", err)
	}

	// 4. Seed candidate scores with forward_return_21d
	_, err = db.db.ExecContext(ctx, `
INSERT INTO pit_candidate_scores 
    (as_of_date, index_name, method, ticker, sector, passed_stage1, raw_score, effective_score, 
     composite_rs, vcp_ratio, rvol_z_score, decayed_pp, delivery_delta, selected, final_weight, forward_return_21d)
VALUES 
    ('2026-08-01', 'niftytotalmarket', 'earlymb', 'STOCK_EXP1', 'Tech', true, 45.0, 45.0, 0.25, 0.45, 1.2, 1.0, 0.10, true, 0.2, 0.15),
    ('2026-08-01', 'niftytotalmarket', 'earlymb', 'STOCK_EXP2', 'Ind',  true, 40.0, 40.0, 0.20, 0.50, 1.0, 1.0, 0.05, true, 0.2, 0.05),
    ('2026-08-25', 'niftytotalmarket', 'earlymb', 'STOCK_CON1', 'Fin',  true, 30.0, 30.0, 0.10, 0.70, 0.5, 1.0, 0.01, false, 0.0, -0.05);
`)
	if err != nil {
		t.Fatalf("seeding candidate scores: %v", err)
	}

	err = db.PrintRegimeConditionalReturns(ctx, "niftytotalmarket", "earlymb")
	if err != nil {
		t.Fatalf("PrintRegimeConditionalReturns returned error: %v", err)
	}
}
