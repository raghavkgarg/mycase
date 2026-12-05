package pithistory

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"
)

func TestRenderDailyGainersReport_Synthetic(t *testing.T) {
	cfRank1 := 1
	cfRank2 := 0
	d1 := 3.0
	d3 := 6.0
	d1Zero := 0.0
	d3Two := 2.0

	report := &DailyGainersReport{
		AsOfDate:         "2026-08-26",
		PrevDate:         "2026-08-25",
		IndexName:        "niftytotalmarket",
		BroadPoolAvgGain: 1.25,
		QualifiedGainers: []DailyG1Row{
			{
				Ticker:      "NSE:TRENT",
				Sector:      "Consumer Cyclical",
				CurrClose:   5000.0,
				PrevClose:   4750.0,
				PctGain:     5.26,
				RVOLZ:       2.5,
				VCPRatio:    0.45,
				DelivDelta:  0.12,
				RawScore:    45.0,
				PoolRank:    1,
				TotalPool:   10,
				Delta1D:     &d1,
				Delta3D:     &d3,
				LPStateT1:   "LAUNCHPAD-ARMED",
				CFRank:      &cfRank1,
				RadarDays:   3,
			},
			{
				Ticker:      "NSE:BEL",
				Sector:      "Industrials",
				CurrClose:   310.0,
				PrevClose:   300.0,
				PctGain:     3.33,
				RVOLZ:       1.2,
				VCPRatio:    0.65,
				DelivDelta:  0.05,
				RawScore:    38.0,
				PoolRank:    2,
				TotalPool:   10,
				Delta1D:     &d1Zero,
				Delta3D:     &d3Two,
				LPStateT1:   "BASE-ACCUM",
				CFRank:      &cfRank2,
				RadarDays:   0,
			},
		},
		UniversalGainers: []DailyG2Row{
			{
				Ticker:       "NSE:BLOCKED1",
				CurrClose:    150.0,
				PrevClose:    135.0,
				PctGain:      11.11,
				GateCode:     "[P] 52W High",
				BotDetail:    "Far from 52W High (84.1%)",
				ProxDeltaStr: "-0.9% to 85.0% floor",
				IsNearMiss:   true,
				NearMissMsg:  "NSE:BLOCKED1 (+11.11%): [P] 52W High (-0.9% to 85.0% floor)",
				IsImproving:  true,
				ImprovingMsg: "NSE:BLOCKED1 (+11.11%): [P] 52W High (+11.1% gain reduced gap)",
			},
		},
	}

	var buf bytes.Buffer
	RenderDailyGainersReport(&buf, report, "₹")
	out := buf.String()

	if !strings.Contains(out, "9. DAILY TOP PRICE GAINERS") {
		t.Errorf("expected Section 9 header, got:\n%s", out)
	}
	if !strings.Contains(out, "NSE:TRENT") || !strings.Contains(out, "NSE:BEL") {
		t.Errorf("expected qualified tickers in report, got:\n%s", out)
	}
	if !strings.Contains(out, "NSE:BLOCKED1") {
		t.Errorf("expected blocked universe ticker in report, got:\n%s", out)
	}
	if !strings.Contains(out, "Model Attribution & Predictive Readout") {
		t.Errorf("expected readout section, got:\n%s", out)
	}
	if !strings.Contains(out, "CF#1·B5") {
		t.Errorf("expected CF#1·B5 attribution for Trent, got:\n%s", out)
	}
	if strings.Contains(out, "8A-") || strings.Contains(out, "·8A") {
		t.Errorf("did not expect legacy 8A radar label in report, got:\n%s", out)
	}

	var a4Buf bytes.Buffer
	RenderDailyGainersReportA4(&a4Buf, report, "₹")
	a4Out := a4Buf.String()
	if !strings.Contains(a4Out, "CF#1·B5") {
		t.Errorf("expected CF#1·B5 attribution in A4 report, got:\n%s", a4Out)
	}
	if !strings.Contains(a4Out, "B5-Nd = cumulative historical days on radar") {
		t.Errorf("expected B5-Nd footnote in A4 report, got:\n%s", a4Out)
	}
	if strings.Contains(a4Out, "8A-") || strings.Contains(a4Out, "·8A") {
		t.Errorf("did not expect legacy 8A radar label in A4 report, got:\n%s", a4Out)
	}
}

func TestAnalyzeDailyGainers_Database(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "test_gainers.db")

	db, err := Open(dbPath)
	if err != nil {
		t.Fatalf("failed to open test db: %v", err)
	}
	defer db.Close()

	// Seed pit_runs
	_, err = db.db.ExecContext(ctx, `
INSERT INTO pit_runs (as_of_date, index_name, method, regime_multiplier, total_constituents, stage1_survivors, selected_count)
VALUES 
    ('2026-08-25', 'niftytotalmarket', 'earlymb', 1.0, 10, 5, 2),
    ('2026-08-26', 'niftytotalmarket', 'earlymb', 1.0, 10, 5, 2);
`)
	if err != nil {
		t.Fatalf("seeding pit_runs: %v", err)
	}

	// Seed prices
	_, err = db.db.ExecContext(ctx, `
CREATE TABLE IF NOT EXISTS prices (
    date DATE,
    ticker VARCHAR,
    close DOUBLE,
    volume BIGINT
);
CREATE TABLE IF NOT EXISTS fundamentals (
    ticker VARCHAR,
    raw_json VARCHAR
);
INSERT INTO prices (date, ticker, close, volume)
VALUES 
    ('2026-08-25', 'STOCK_Q', 100.0, 1000),
    ('2026-08-26', 'STOCK_Q', 110.0, 2000),
    ('2026-08-25', 'STOCK_U', 50.0, 500),
    ('2026-08-26', 'STOCK_U', 60.0, 1500);
`)
	if err != nil {
		t.Fatalf("seeding prices: %v", err)
	}

	// Seed candidate scores for both dates
	_, err = db.db.ExecContext(ctx, `
INSERT INTO pit_candidate_scores 
    (as_of_date, index_name, method, ticker, sector, passed_stage1, raw_score, effective_score, 
     composite_rs, vcp_ratio, rvol_z_score, decayed_pp, delivery_delta, selected, final_weight, rejection_reason)
VALUES 
    ('2026-08-25', 'niftytotalmarket', 'earlymb', 'STOCK_Q', 'Technology', true, 40.0, 40.0, 0.20, 0.50, 1.2, 1.0, 0.10, true, 0.5, ''),
    ('2026-08-26', 'niftytotalmarket', 'earlymb', 'STOCK_Q', 'Technology', true, 44.0, 44.0, 0.25, 0.45, 2.0, 1.0, 0.12, true, 0.5, ''),
    ('2026-08-25', 'niftytotalmarket', 'earlymb', 'STOCK_U', 'Healthcare', false, 0.0, 0.0, 0.0, 0.90, 0.0, 0.0, 0.0, false, 0.0, 'Far from 52-Week High (84.0% of 52W high < 85.0% floor)'),
    ('2026-08-26', 'niftytotalmarket', 'earlymb', 'STOCK_U', 'Healthcare', false, 0.0, 0.0, 0.0, 0.85, 0.0, 0.0, 0.0, false, 0.0, 'Far from 52-Week High (84.5% of 52W high < 85.0% floor)');
`)
	if err != nil {
		t.Fatalf("seeding pit_candidate_scores: %v", err)
	}

	radarMap := map[string]bool{"STOCK_U": true}
	report, err := db.AnalyzeDailyGainers(ctx, "2026-08-26", "2026-08-25", "niftytotalmarket", "earlymb", radarMap)
	if err != nil {
		t.Fatalf("AnalyzeDailyGainers failed: %v", err)
	}

	if len(report.QualifiedGainers) == 0 {
		t.Fatalf("expected at least 1 qualified gainer, got 0")
	}
	if report.QualifiedGainers[0].Ticker != "STOCK_Q" {
		t.Errorf("expected STOCK_Q as top qualified gainer, got %s", report.QualifiedGainers[0].Ticker)
	}
	if report.QualifiedGainers[0].PctGain < 9.9 || report.QualifiedGainers[0].PctGain > 10.1 {
		t.Errorf("expected ~10%% gain, got %.2f%%", report.QualifiedGainers[0].PctGain)
	}

	var buf bytes.Buffer
	RenderDailyGainersReport(&buf, report, "₹")
	if buf.Len() == 0 {
		t.Errorf("expected non-empty rendered report")
	}
}

func TestAnalyzeDailyGainers_UsesCanonicalLaunchpadGate(t *testing.T) {
	ctx := context.Background()
	db, err := Open(filepath.Join(t.TempDir(), "test_gainers_lp.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()

	_, err = db.db.ExecContext(ctx, `
INSERT INTO pit_runs (as_of_date, index_name, method, regime_multiplier, total_constituents, stage1_survivors, selected_count)
VALUES
    ('2026-08-24', 'niftytotalmarket', 'earlymb', 1.0, 10, 2, 0),
    ('2026-08-25', 'niftytotalmarket', 'earlymb', 1.0, 10, 2, 0),
    ('2026-08-26', 'niftytotalmarket', 'earlymb', 1.0, 10, 2, 0);
CREATE TABLE IF NOT EXISTS prices (date DATE, ticker VARCHAR, close DOUBLE, volume BIGINT);
CREATE TABLE IF NOT EXISTS fundamentals (ticker VARCHAR, raw_json VARCHAR);
INSERT INTO prices (date, ticker, close, volume) VALUES
    ('2026-08-25', 'NSE:LEGACYONLY', 100.0, 1000),
    ('2026-08-26', 'NSE:LEGACYONLY', 110.0, 2000),
    ('2026-08-25', 'NSE:CANONARMED', 100.0, 1000),
    ('2026-08-26', 'NSE:CANONARMED', 108.0, 2000);
INSERT INTO pit_candidate_scores
    (as_of_date, index_name, method, ticker, sector, passed_stage1, raw_score, effective_score,
     composite_rs, vcp_ratio, rvol_z_score, decayed_pp, delivery_delta, selected, final_weight)
VALUES
    ('2026-08-24', 'niftytotalmarket', 'earlymb', 'NSE:LEGACYONLY', 'Industrials', true, 30.0, 30.0, 0.25, 0.68, 1.0, 0.0, 0.07, false, 0.0),
    ('2026-08-25', 'niftytotalmarket', 'earlymb', 'NSE:LEGACYONLY', 'Industrials', true, 34.0, 34.0, 0.25, 0.68, 1.0, 0.0, 0.07, false, 0.0),
    ('2026-08-26', 'niftytotalmarket', 'earlymb', 'NSE:LEGACYONLY', 'Industrials', true, 36.0, 36.0, 0.25, 0.68, 1.0, 0.0, 0.07, false, 0.0),
    ('2026-08-24', 'niftytotalmarket', 'earlymb', 'NSE:CANONARMED', 'Industrials', true, 30.0, 30.0, 0.25, 0.55, 1.0, 0.0, 0.07, false, 0.0),
    ('2026-08-25', 'niftytotalmarket', 'earlymb', 'NSE:CANONARMED', 'Industrials', true, 34.0, 34.0, 0.25, 0.55, 1.0, 0.0, 0.07, false, 0.0),
    ('2026-08-26', 'niftytotalmarket', 'earlymb', 'NSE:CANONARMED', 'Industrials', true, 36.0, 36.0, 0.25, 0.55, 1.0, 0.0, 0.07, false, 0.0);
`)
	if err != nil {
		t.Fatalf("seed db: %v", err)
	}

	report, err := db.AnalyzeDailyGainers(ctx, "2026-08-26", "2026-08-25", "niftytotalmarket", "earlymb", nil)
	if err != nil {
		t.Fatalf("AnalyzeDailyGainers: %v", err)
	}
	lpStates := make(map[string]string)
	for _, r := range report.QualifiedGainers {
		lpStates[r.Ticker] = r.LPStateT1
	}
	if lpStates["NSE:LEGACYONLY"] == StateLaunchpadArmed {
		t.Errorf("legacy VCP=0.68 Deliv=7%% must not classify as LAUNCHPAD-ARMED")
	}
	if lpStates["NSE:CANONARMED"] != StateLaunchpadArmed {
		t.Errorf("canonical Lane 1 VCP=0.55 Deliv=7%% RS=25%% (+4pt 1D) must classify as LAUNCHPAD-ARMED, got %q", lpStates["NSE:CANONARMED"])
	}
}
