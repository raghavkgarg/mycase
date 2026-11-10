package pithistory

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"
)

func TestDeriveShiftDriver(t *testing.T) {
	cases := []struct {
		name       string
		diff       float64
		priceChg   float64
		vcp        float64
		prevVCP    float64
		rs         float64
		prevRS     float64
		deliv      float64
		prevDeliv  float64
		wantSubstr string
	}{
		{
			name:       "Deliv Inflow",
			diff:       5.0,
			priceChg:   2.0,
			vcp:        0.50,
			prevVCP:    0.50,
			rs:         0.20,
			prevRS:     0.20,
			deliv:      0.15,
			prevDeliv:  0.10, // +5.0%
			wantSubstr: "Deliv Inflow",
		},
		{
			name:       "Accum on Dip",
			diff:       4.0,
			priceChg:   -1.5,
			vcp:        0.50,
			prevVCP:    0.50,
			rs:         0.20,
			prevRS:     0.20,
			deliv:      0.15,
			prevDeliv:  0.10, // +5.0% on negative price
			wantSubstr: "Accum on Dip",
		},
		{
			name:       "VCP Tightening",
			diff:       4.0,
			priceChg:   1.0,
			vcp:        0.40,
			prevVCP:    0.60, // -0.20 tightening
			rs:         0.20,
			prevRS:     0.20,
			deliv:      0.05,
			prevDeliv:  0.05,
			wantSubstr: "VCP Tight",
		},
		{
			name:       "Deliv Outflow",
			diff:       -5.0,
			priceChg:   -2.0,
			vcp:        0.50,
			prevVCP:    0.50,
			rs:         0.20,
			prevRS:     0.20,
			deliv:      0.05,
			prevDeliv:  0.10, // -5.0%
			wantSubstr: "Deliv Outflow",
		},
		{
			name:       "VCP Loosening",
			diff:       -4.0,
			priceChg:   -1.0,
			vcp:        0.75,
			prevVCP:    0.50, // +0.25 loosening
			rs:         0.20,
			prevRS:     0.20,
			deliv:      0.05,
			prevDeliv:  0.05,
			wantSubstr: "VCP Loose",
		},
	}

	for _, c := range cases {
		got := deriveShiftDriver(c.diff, c.priceChg, c.vcp, c.prevVCP, c.rs, c.prevRS, c.deliv, c.prevDeliv)
		if !strings.Contains(got, c.wantSubstr) {
			t.Errorf("[%s] deriveShiftDriver() = %q; want substr %q", c.name, got, c.wantSubstr)
		}
	}
}

func TestRenderTrajectoryShiftsReport_Synthetic(t *testing.T) {
	report := &TrajectoryShiftReport{
		AsOfDate:     "2026-08-26",
		PrevAsOfDate: "2026-08-25",
		TotalShifts:  2,
		Gainers: []TrajectoryShiftItem{
			{
				Ticker:        "SURGE1",
				Sector:        "Technology",
				PrevScore:     40.0,
				CurrScore:     46.0,
				ScoreShift:    6.0,
				PriceChange:   3.5,
				VCPRatio:      0.45,
				CompositeRS:   0.30,
				DeliveryDelta: 0.12,
				ShiftDriver:   "Deliv Inflow (+5.0%)",
			},
		},
		Decliners: []TrajectoryShiftItem{
			{
				Ticker:        "DROP1",
				Sector:        "Industrials",
				PrevScore:     45.0,
				CurrScore:     39.0,
				ScoreShift:    -6.0,
				PriceChange:   -2.0,
				VCPRatio:      0.75,
				CompositeRS:   0.15,
				DeliveryDelta: -0.05,
				ShiftDriver:   "Deliv Outflow (-6.0%)",
			},
		},
		DeclinerMap: map[string]bool{"DROP1": true},
	}

	var buf bytes.Buffer
	RenderTrajectoryShiftsReport(&buf, report)
	out := buf.String()

	if !strings.Contains(out, "SIGNIFICANT SCORE SHIFTS") {
		t.Errorf("expected shifts header, got:\n%s", out)
	}
	if !strings.Contains(out, "SURGE1") || !strings.Contains(out, "DROP1") {
		t.Errorf("expected tickers in output, got:\n%s", out)
	}
}

func TestAnalyzeTrajectoryShifts_Database(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "test_trajectory.db")

	db, err := Open(dbPath)
	if err != nil {
		t.Fatalf("failed to open test db: %v", err)
	}
	defer db.Close()

	// Seed prices table
	_, err = db.db.ExecContext(ctx, `
CREATE TABLE IF NOT EXISTS prices (
    date DATE,
    ticker VARCHAR,
    close DOUBLE,
    volume BIGINT
);
INSERT INTO prices (date, ticker, close, volume)
VALUES 
    ('2026-08-25', 'SURGE1', 100.0, 1000),
    ('2026-08-26', 'SURGE1', 105.0, 2000),
    ('2026-08-25', 'DROP_GUARDED', 200.0, 1000),
    ('2026-08-26', 'DROP_GUARDED', 190.0, 2000),
    ('2026-08-25', 'DROP_QUAR', 300.0, 1000),
    ('2026-08-26', 'DROP_QUAR', 285.0, 2000);
`)
	if err != nil {
		t.Fatalf("seeding prices: %v", err)
	}

	// Seed candidate scores for both dates
	// DROP_GUARDED: VCP=0.65 <= 0.75, deliv=0.02 > 0, diff=-6.0 > -10.0 -> Protected by TightCoil guard
	// DROP_QUAR: VCP=0.85 > 0.75, deliv=-0.05 <= 0, diff=-6.0 -> Quarantined in DeclinerMap
	_, err = db.db.ExecContext(ctx, `
INSERT INTO pit_candidate_scores 
    (as_of_date, index_name, method, ticker, sector, passed_stage1, raw_score, effective_score, 
     composite_rs, vcp_ratio, rvol_z_score, decayed_pp, delivery_delta, selected, final_weight)
VALUES 
    ('2026-08-25', 'niftytotalmarket', 'earlymb', 'SURGE1', 'Tech', true, 40.0, 40.0, 0.20, 0.50, 1.0, 1.0, 0.05, false, 0.0),
    ('2026-08-26', 'niftytotalmarket', 'earlymb', 'SURGE1', 'Tech', true, 46.0, 46.0, 0.25, 0.40, 1.5, 1.0, 0.12, true, 0.2),

    ('2026-08-25', 'niftytotalmarket', 'earlymb', 'DROP_GUARDED', 'Ind',  true, 48.0, 48.0, 0.30, 0.45, 1.2, 1.0, 0.08, true, 0.2),
    ('2026-08-26', 'niftytotalmarket', 'earlymb', 'DROP_GUARDED', 'Ind',  true, 42.0, 42.0, 0.20, 0.65, 0.8, 1.0, 0.02, false, 0.0),

    ('2026-08-25', 'niftytotalmarket', 'earlymb', 'DROP_QUAR', 'Ind',  true, 48.0, 48.0, 0.30, 0.45, 1.2, 1.0, 0.08, true, 0.2),
    ('2026-08-26', 'niftytotalmarket', 'earlymb', 'DROP_QUAR', 'Ind',  true, 42.0, 42.0, 0.20, 0.85, 0.8, 1.0, -0.05, false, 0.0);
`)
	if err != nil {
		t.Fatalf("seeding candidate scores: %v", err)
	}

	report, err := db.AnalyzeTrajectoryShifts(ctx, "2026-08-26", "2026-08-25", "niftytotalmarket", "earlymb", false, false)
	if err != nil {
		t.Fatalf("AnalyzeTrajectoryShifts failed: %v", err)
	}

	if len(report.Gainers) != 1 || report.Gainers[0].Ticker != "SURGE1" {
		t.Errorf("expected SURGE1 in gainers, got: %+v", report.Gainers)
	}
	if len(report.Decliners) != 2 {
		t.Fatalf("expected 2 decliners, got: %d", len(report.Decliners))
	}
	if report.DeclinerMap["DROP_GUARDED"] {
		t.Errorf("DROP_GUARDED should be protected by tight-coil guard and NOT in DeclinerMap")
	}
	if !report.DeclinerMap["DROP_QUAR"] {
		t.Errorf("DROP_QUAR should be in DeclinerMap")
	}
}
