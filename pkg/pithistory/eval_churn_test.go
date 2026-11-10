package pithistory

import (
	"context"
	"path/filepath"
	"testing"
)

func TestPrintGateChurnReport_Database(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "test_churn.db")

	db, err := Open(dbPath)
	if err != nil {
		t.Fatalf("failed to open test db: %v", err)
	}
	defer db.Close()

	// 1. With empty history, should return nil without error
	err = db.PrintGateChurnReport(ctx, "niftytotalmarket", "earlymb", 5)
	if err != nil {
		t.Errorf("expected nil error on empty history, got: %v", err)
	}

	// 2. Seed pit_runs for 3 dates
	_, err = db.db.ExecContext(ctx, `
INSERT INTO pit_runs (as_of_date, index_name, method, regime_multiplier, total_constituents, stage1_survivors, selected_count)
VALUES 
    ('2026-08-24', 'niftytotalmarket', 'earlymb', 1.0, 5, 2, 1),
    ('2026-08-25', 'niftytotalmarket', 'earlymb', 1.0, 5, 3, 1),
    ('2026-08-26', 'niftytotalmarket', 'earlymb', 1.0, 5, 2, 1);
`)
	if err != nil {
		t.Fatalf("seeding pit_runs: %v", err)
	}

	// 3. Seed candidate scores across the 3 dates to simulate entrants, exits, and a flicker
	// FLICKER: T1 passed on 08-24, failed on 08-25, passed on 08-26 (2 gate crossings)
	_, err = db.db.ExecContext(ctx, `
INSERT INTO pit_candidate_scores 
    (as_of_date, index_name, method, ticker, sector, passed_stage1, raw_score, effective_score, 
     composite_rs, vcp_ratio, rvol_z_score, decayed_pp, delivery_delta, selected, final_weight, rejection_reason)
VALUES 
    ('2026-08-24', 'niftytotalmarket', 'earlymb', 'FLICKER', 'Tech', true, 40.0, 40.0, 0.20, 0.50, 1.0, 1.0, 0.05, false, 0.0, ''),
    ('2026-08-24', 'niftytotalmarket', 'earlymb', 'STABLE',  'Tech', true, 50.0, 50.0, 0.30, 0.40, 1.5, 1.0, 0.10, true, 0.2, ''),
    
    ('2026-08-25', 'niftytotalmarket', 'earlymb', 'FLICKER', 'Tech', false, 0.0, 0.0, 0.10, 0.90, 0.0, 0.0, 0.00, false, 0.0, 'Low ROCE (< 12%)'),
    ('2026-08-25', 'niftytotalmarket', 'earlymb', 'STABLE',  'Tech', true, 52.0, 52.0, 0.32, 0.38, 1.6, 1.0, 0.12, true, 0.2, ''),
    ('2026-08-25', 'niftytotalmarket', 'earlymb', 'NEWBIE',  'Ind',  true, 42.0, 42.0, 0.22, 0.48, 1.1, 1.0, 0.06, false, 0.0, ''),

    ('2026-08-26', 'niftytotalmarket', 'earlymb', 'FLICKER', 'Tech', true, 41.0, 41.0, 0.21, 0.49, 1.0, 1.0, 0.05, false, 0.0, ''),
    ('2026-08-26', 'niftytotalmarket', 'earlymb', 'STABLE',  'Tech', true, 54.0, 54.0, 0.35, 0.36, 1.7, 1.0, 0.14, true, 0.2, ''),
    ('2026-08-26', 'niftytotalmarket', 'earlymb', 'NEWBIE',  'Ind',  false, 0.0, 0.0, 0.00, 0.90, 0.0, 0.0, 0.00, false, 0.0, 'Far from 52-Week High (80.0%)');
`)
	if err != nil {
		t.Fatalf("seeding pit_candidate_scores: %v", err)
	}

	err = db.PrintGateChurnReport(ctx, "niftytotalmarket", "earlymb", 5)
	if err != nil {
		t.Fatalf("PrintGateChurnReport returned error: %v", err)
	}
}
