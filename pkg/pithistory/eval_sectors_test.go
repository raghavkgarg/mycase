package pithistory

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"
)

func TestRenderQuantilesAndSectorDefense_Synthetic(t *testing.T) {
	qReport := &QuantilesReport{
		Historical: []QuantileAverages{
			{
				AsOfDate: "2026-08-26",
				P90:      45.0,
				P75:      38.0,
				P50:      30.0,
				P40:      26.0,
				P25:      20.0,
				AvgRS:    0.25,
				AvgVCP:   0.55,
				AvgRVOL:  1.20,
				AvgDeliv: 0.08,
			},
		},
	}

	var qBuf bytes.Buffer
	RenderQuantilesReport(&qBuf, qReport)
	qOut := qBuf.String()
	if !strings.Contains(qOut, "CROSS-SECTIONAL SCORE QUANTILES") {
		t.Errorf("expected quantiles header, got:\n%s", qOut)
	}
	if !strings.Contains(qOut, "45.0") || !strings.Contains(qOut, "+25.0%") {
		t.Errorf("expected quantile values in output, got:\n%s", qOut)
	}

	sReport := &SectorDefenseReport{
		AsOfDate:         "2026-08-26",
		SelectedCount:    2,
		CashPreservation: false,
		RegimeMultiplier: 1.0,
		Hurdle:           30.0,
		Stage1Survivors:  10,
		Sectors: []SectorDefenseItem{
			{
				Sector:        "Technology",
				Stage1Count:   4,
				SelectedCount: 1,
				TotalWeight:   20.0,
				CapState:      "Within Limits",
			},
			{
				Sector:        "Industrials",
				Stage1Count:   6,
				SelectedCount: 1,
				TotalWeight:   20.0,
				CapState:      "Within Limits",
			},
		},
		CounterfactualTop5: []CounterfactualCandidate{
			{
				Rank:           1,
				Ticker:         "TECH1",
				Sector:         "Technology",
				RawScore:       45.0,
				EffectiveScore: 45.0,
				HypoWeight:     20.0,
			},
		},
	}

	var sBuf bytes.Buffer
	RenderSectorDefenseReport(&sBuf, sReport)
	sOut := sBuf.String()
	if !strings.Contains(sOut, "SECTOR CONCENTRATION & SECTOR CAP DEFENSE") {
		t.Errorf("expected sector defense header, got:\n%s", sOut)
	}
	if !strings.Contains(sOut, "Technology") || !strings.Contains(sOut, "Industrials") {
		t.Errorf("expected sector names, got:\n%s", sOut)
	}
}

func TestAnalyzeQuantilesAndSectorDefense_Database(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "test_sectors.db")

	db, err := Open(dbPath)
	if err != nil {
		t.Fatalf("failed to open test db: %v", err)
	}
	defer db.Close()

	// Seed pit_runs
	_, err = db.db.ExecContext(ctx, `
INSERT INTO pit_runs (as_of_date, index_name, method, regime_multiplier, total_constituents, stage1_survivors, selected_count)
VALUES ('2026-08-26', 'niftytotalmarket', 'earlymb', 1.0, 5, 4, 2);
`)
	if err != nil {
		t.Fatalf("seeding pit_runs: %v", err)
	}

	// Seed candidates across 2 sectors
	_, err = db.db.ExecContext(ctx, `
INSERT INTO pit_candidate_scores 
    (as_of_date, index_name, method, ticker, sector, passed_stage1, raw_score, effective_score, 
     composite_rs, vcp_ratio, rvol_z_score, decayed_pp, delivery_delta, selected, final_weight)
VALUES 
    ('2026-08-26', 'niftytotalmarket', 'earlymb', 'T1', 'Technology', true, 50.0, 50.0, 0.30, 0.40, 1.5, 1.0, 0.10, true, 0.20),
    ('2026-08-26', 'niftytotalmarket', 'earlymb', 'T2', 'Technology', true, 40.0, 40.0, 0.20, 0.50, 1.0, 1.0, 0.05, false, 0.0),
    ('2026-08-26', 'niftytotalmarket', 'earlymb', 'I1', 'Industrials', true, 45.0, 45.0, 0.25, 0.45, 1.2, 1.0, 0.08, true, 0.20),
    ('2026-08-26', 'niftytotalmarket', 'earlymb', 'I2', 'Industrials', true, 35.0, 35.0, 0.15, 0.60, 0.8, 1.0, 0.02, false, 0.0),
    ('2026-08-26', 'niftytotalmarket', 'earlymb', 'F1', 'Finance', false, 10.0, 10.0, 0.00, 0.90, 0.0, 0.0, 0.00, false, 0.0);
`)
	if err != nil {
		t.Fatalf("seeding candidates: %v", err)
	}

	runs := []RunSummaryRow{
		{AsOfDate: "2026-08-26", IndexName: "niftytotalmarket", Method: "earlymb", Stage1Survivors: 4, SelectedCount: 2, RegimeMultiplier: 1.0},
	}

	qReport, err := db.AnalyzeQuantiles(ctx, "niftytotalmarket", "earlymb", runs)
	if err != nil {
		t.Fatalf("AnalyzeQuantiles failed: %v", err)
	}
	if len(qReport.Historical) != 1 {
		t.Fatalf("expected 1 historical row, got %d", len(qReport.Historical))
	}
	// P50 should be between 40.0 and 45.0 for {35, 40, 45, 50}
	if qReport.Historical[0].P50 < 40.0 || qReport.Historical[0].P50 > 45.0 {
		t.Errorf("unexpected median: %f", qReport.Historical[0].P50)
	}

	sReport, err := db.AnalyzeSectorDefense(ctx, "niftytotalmarket", "earlymb", &runs[0])
	if err != nil {
		t.Fatalf("AnalyzeSectorDefense failed: %v", err)
	}
	if len(sReport.Sectors) != 2 {
		t.Fatalf("expected 2 sectors among survivors, got %d", len(sReport.Sectors))
	}
	if sReport.CashPreservation {
		t.Errorf("expected CashPreservation=false")
	}
}
