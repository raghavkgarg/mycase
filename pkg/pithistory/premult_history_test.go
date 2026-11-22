package pithistory

import (
	"context"
	"math"
	"path/filepath"
	"testing"
)

func TestBuildPreMultiplierHistory(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "test_premult.db")

	db, err := Open(dbPath)
	if err != nil {
		t.Fatalf("failed to open test db: %v", err)
	}
	defer db.Close()

	// Insert test runs and candidate scores across the 11-12 scale break
	_, err = db.db.ExecContext(ctx, `
		INSERT INTO pit_runs (as_of_date, index_name, method, regime_multiplier, total_constituents, stage1_survivors, selected_count)
		VALUES 
			('2026-11-11', 'niftytotalmarket', 'earlymb', 1.0, 10, 10, 0),
			('2026-11-12', 'niftytotalmarket', 'earlymb', 1.0, 10, 10, 0);

		-- 2026-11-11: Pre-11-12 scale break (raw_score is un-multiplied single-decimal base value)
		INSERT INTO pit_candidate_scores 
			(as_of_date, index_name, method, ticker, sector, passed_stage1, raw_score, effective_score, vcp_ratio, delivery_delta)
		VALUES 
			('2026-11-11', 'niftytotalmarket', 'earlymb', 'NSE:SKYGOLD', 'Consumer Cyclical', true, 24.5, 24.5, 0.50, 0.05),
			('2026-11-11', 'niftytotalmarket', 'earlymb', 'NSE:CAPLIPOINT', 'Healthcare', true, 12.0, 12.0, 0.60, 0.02);

		-- 2026-11-12: Post-11-12 scale break (raw_score has multipliers applied)
		-- SKYGOLD: base raw = 23.3, base_mult = 0.50 -> raw_score = 11.65
		-- CAPLIPOINT: base raw = 11.3, base_mult = 0.50, dso = 0.90 (0.45x) -> raw_score = 5.085
		INSERT INTO pit_candidate_scores 
			(as_of_date, index_name, method, ticker, sector, passed_stage1, raw_score, effective_score, vcp_ratio, delivery_delta)
		VALUES 
			('2026-11-12', 'niftytotalmarket', 'earlymb', 'NSE:SKYGOLD', 'Consumer Cyclical', true, 11.65, 11.65, 0.50, 0.05),
			('2026-11-12', 'niftytotalmarket', 'earlymb', 'NSE:CAPLIPOINT', 'Healthcare', true, 5.085, 5.085, 0.60, 0.02);

		INSERT INTO stage1_shadow_results
			(as_of_date, index_name, method, ticker, sector, legacy_stage1_pass, shadow_stage1_pass, shadow_base_mult)
		VALUES
			('2026-11-12', 'niftytotalmarket', 'earlymb', 'NSE:SKYGOLD', 'Consumer Cyclical', true, true, 0.50),
			('2026-11-12', 'niftytotalmarket', 'earlymb', 'NSE:CAPLIPOINT', 'Healthcare', true, true, 0.50);
	`)
	if err != nil {
		t.Fatalf("setup test data: %v", err)
	}

	tickers := []string{"NSE:SKYGOLD", "NSE:CAPLIPOINT"}
	cal := []string{"2026-11-12", "2026-11-11"}

	history, err := db.BuildPreMultiplierHistory(ctx, "2026-11-12", tickers, cal)
	if err != nil {
		t.Fatalf("BuildPreMultiplierHistory failed: %v", err)
	}

	// Verify 2026-11-11 un-multiplied scores
	if score, ok := history["NSE:SKYGOLD"]["2026-11-11"]; !ok || math.Abs(score-24.5) > 1e-6 {
		t.Errorf("expected SKYGOLD 11-11 score 24.5, got %v", score)
	}
	if score, ok := history["NSE:CAPLIPOINT"]["2026-11-11"]; !ok || math.Abs(score-12.0) > 1e-6 {
		t.Errorf("expected CAPLIPOINT 11-11 score 12.0, got %v", score)
	}

	// Verify 2026-11-12 reconstructed scores
	// SKYGOLD: 11.65 / 0.50 = 23.3
	if score, ok := history["NSE:SKYGOLD"]["2026-11-12"]; !ok || math.Abs(score-23.3) > 1e-6 {
		t.Errorf("expected SKYGOLD 11-12 reconstructed score 23.3, got %v", score)
	}
	// CAPLIPOINT: 5.085 / 0.45 = 11.3
	if score, ok := history["NSE:CAPLIPOINT"]["2026-11-12"]; !ok || math.Abs(score-11.3) > 1e-6 {
		t.Errorf("expected CAPLIPOINT 11-12 reconstructed score 11.3, got %v", score)
	}
}
