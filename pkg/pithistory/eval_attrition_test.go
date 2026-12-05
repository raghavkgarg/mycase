package pithistory

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"
)

func TestRenderAttritionReport_Synthetic(t *testing.T) {
	report := &AttritionReport{
		AsOfDate:          "2026-08-26",
		TotalConstituents: 100,
		Stage1Survivors:   20,
		EliminatedTotal:   80,
		PassRate:          20.0,
		ElimRate:          80.0,
		NearMissCount:     5,
		MissingDataCount:  2,
		Breakdown: []AttritionItem{
			{
				Category:      "Downtrend (< 200-Day SMA)",
				Count:         50,
				PctEliminated: 62.5,
				PctTotalPool:  50.0,
			},
			{
				Category:      "Data Fetch Failed (Upstream Drop)",
				Count:         2,
				PctEliminated: 2.5,
				PctTotalPool:  2.0,
			},
		},
	}

	var buf bytes.Buffer
	RenderAttritionReport(&buf, report)
	out := buf.String()

	if !strings.Contains(out, "STAGE-1 HARD FILTER ATTRITION & ELIMINATION BOTTLENECKS") {
		t.Errorf("expected attrition header, got:\n%s", out)
	}
	if !strings.Contains(out, "Downtrend (< 200-Day SMA)") {
		t.Errorf("expected downtrend category in output, got:\n%s", out)
	}
	if !strings.Contains(out, "DATA WARNING") {
		t.Errorf("expected data warning for missing data count > 0, got:\n%s", out)
	}
}

func TestAnalyzeAttrition_Database(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "test_attrition.db")

	db, err := Open(dbPath)
	if err != nil {
		t.Fatalf("failed to open test db: %v", err)
	}
	defer db.Close()

	// Seed candidates
	_, err = db.db.ExecContext(ctx, `
INSERT INTO pit_candidate_scores 
    (as_of_date, index_name, method, ticker, sector, passed_stage1, raw_score, effective_score, 
     composite_rs, vcp_ratio, rvol_z_score, decayed_pp, delivery_delta, selected, final_weight, rejection_reason, data_fetch_failed)
VALUES 
    ('2026-08-26', 'niftytotalmarket', 'earlymb', 'SURV1', 'Tech', true, 50.0, 50.0, 0.30, 0.40, 1.5, 1.0, 0.10, true, 0.20, '', false),
    ('2026-08-26', 'niftytotalmarket', 'earlymb', 'ELIM1', 'Ind', false, 0.0, 0.0, 0.10, 0.90, 0.0, 0.0, 0.09, false, 0.0, 'Below 200-Day SMA ratio floor (0.86 < 0.95 limit)', false),
    ('2026-08-26', 'niftytotalmarket', 'earlymb', 'ELIM2', 'Ind', false, 0.0, 0.0, 0.00, 0.90, 0.0, 0.0, 0.00, false, 0.0, 'Low ROCE (< 12%)', false),
    ('2026-08-26', 'niftytotalmarket', 'earlymb', 'DROP1', 'Fin', false, 0.0, 0.0, 0.00, 0.90, 0.0, 0.0, 0.00, false, 0.0, 'DATA_FETCH_FAILED: ticker dropped', true);
`)
	if err != nil {
		t.Fatalf("seeding candidates: %v", err)
	}

	report, err := db.AnalyzeAttrition(ctx, "2026-08-26", "niftytotalmarket", "earlymb", 4, 1)
	if err != nil {
		t.Fatalf("AnalyzeAttrition failed: %v", err)
	}

	if report.TotalConstituents != 4 {
		t.Errorf("expected 4 total, got %d", report.TotalConstituents)
	}
	if report.Stage1Survivors != 1 {
		t.Errorf("expected 1 survivor, got %d", report.Stage1Survivors)
	}
	if report.EliminatedTotal != 3 {
		t.Errorf("expected 3 eliminated, got %d", report.EliminatedTotal)
	}
	if report.NearMissCount != 1 { // ELIM1 has delivery_delta=0.09 >= 0.08 and composite_rs=0.10 >= 0.0
		t.Errorf("expected 1 near miss, got %d", report.NearMissCount)
	}
	if report.MissingDataCount != 1 {
		t.Errorf("expected 1 missing data count, got %d", report.MissingDataCount)
	}
	if len(report.Breakdown) == 0 {
		t.Errorf("expected breakdown categories, got 0")
	}
}

func TestAnalyzeAttrition_REITExemption(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "test_attrition_reit.db")

	db, err := Open(dbPath)
	if err != nil {
		t.Fatalf("failed to open test db: %v", err)
	}
	defer db.Close()

	// Seed candidates: SURV1 passes, NSE:BAGMANE has data_fetch_failed=true, NSE:BIRET and NSE:EMBASSY failed Stage 1
	_, err = db.db.ExecContext(ctx, `
INSERT INTO pit_candidate_scores 
    (as_of_date, index_name, method, ticker, sector, passed_stage1, raw_score, effective_score, 
     composite_rs, vcp_ratio, rvol_z_score, decayed_pp, delivery_delta, selected, final_weight, rejection_reason, data_fetch_failed)
VALUES 
    ('2026-08-26', 'niftytotalmarket', 'earlymb', 'SURV1', 'Tech', true, 50.0, 50.0, 0.30, 0.40, 1.5, 1.0, 0.10, true, 0.20, '', false),
    ('2026-08-26', 'niftytotalmarket', 'earlymb', 'NSE:BAGMANE', 'Real Estate', false, 0.0, 0.0, 0.00, 0.00, 0.0, 0.0, 0.00, false, 0.0, 'DATA_FETCH_FAILED: historical price bars unavailable', true),
    ('2026-08-26', 'niftytotalmarket', 'earlymb', 'NSE:BIRET', 'Real Estate', false, 0.0, 0.0, 0.00, 0.00, 0.0, 0.0, 0.00, false, 0.0, 'Failed Stage-1 safety criteria', false),
    ('2026-08-26', 'niftytotalmarket', 'earlymb', 'NSE:EMBASSY', 'Real Estate', false, 0.0, 0.0, 0.00, 0.00, 0.0, 0.0, 0.00, false, 0.0, 'Failed Stage-1 safety criteria', false),
    ('2026-08-26', 'niftytotalmarket', 'earlymb', 'CASH_RESERVE', 'Cash', false, 0.0, 0.0, 0.00, 0.00, 0.0, 0.0, 0.00, false, 0.0, 'DATA_FETCH_FAILED: historical price bars unavailable', false);
`)
	if err != nil {
		t.Fatalf("seeding candidates: %v", err)
	}

	report, err := db.AnalyzeAttrition(ctx, "2026-08-26", "niftytotalmarket", "earlymb", 5, 1)
	if err != nil {
		t.Fatalf("AnalyzeAttrition failed: %v", err)
	}

	if report.MissingDataCount != 0 {
		t.Errorf("expected 0 missing data count (all 3 REITs exempt), got %d", report.MissingDataCount)
	}

	foundREITCat := false
	for _, item := range report.Breakdown {
		if item.Category == "Structural Exemption (REIT / InvIT)" {
			foundREITCat = true
			if item.Count != 3 {
				t.Errorf("expected 3 in Structural Exemption (REIT / InvIT), got %d", item.Count)
			}
		}
	}
	if !foundREITCat {
		t.Errorf("expected 'Structural Exemption (REIT / InvIT)' category in breakdown")
	}
}
