package pithistory

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"
)

func TestRenderPEADReport_Synthetic(t *testing.T) {
	report := &PEADReport{
		AsOfDate:  "2026-11-06",
		PrevDate:  "2026-11-05",
		IndexName: "niftytotalmarket",
		Method:    "earlymb",
		CurrSym:   "₹",
		Graduations: []PEADEpisodeRow{
			{
				Ticker:        "NSE:TTKPRESTIG",
				EntryDate:     "11-06",
				GapPct:        10.47,
				VCPRatio:      0.74,
				DeliveryDelta: 0.042,
			},
		},
		Episodes: []PEADEpisodeRow{
			{
				Ticker:         "NSE:TTKPRESTIG",
				Sector:         "Consumer Cyclical",
				EntryDate:      "11-06",
				GapPct:         10.47,
				DaysElapsed:    1,
				Status:         "GRADUATED",
				VCPRatio:       0.74,
				DeliveryDelta:  0.042,
				PrevClose:      551.05,
				CurrClose:      608.75,
				CompositeRS:    -0.01,
				SMA200:         580.0,
				VsSMA200:       4.96,
				DigestionStage: "Coil-Ready",
			},
			{
				Ticker:         "NSE:SAILIFE",
				Sector:         "Healthcare",
				EntryDate:      "11-06",
				GapPct:         11.95,
				DaysElapsed:    1,
				Status:         "TRACKING",
				VCPRatio:       1.75,
				DeliveryDelta:  -0.076,
				PrevClose:      1594.50,
				CurrClose:      1785.10,
				CompositeRS:    0.375,
				SMA200:         1600.0,
				VsSMA200:       11.57,
				DigestionStage: "Distributing",
			},
		},
	}

	var buf bytes.Buffer
	RenderPEADReport(&buf, report)
	out := buf.String()

	if !strings.Contains(out, "8C. POST-EARNINGS FAST-TRACK WATCHLIST") {
		t.Errorf("expected Section 8C header, got:\n%s", out)
	}
	if !strings.Contains(out, "PEAD GRADUATION: NSE:TTKPRESTIG") {
		t.Errorf("expected graduation banner, got:\n%s", out)
	}
	if !strings.Contains(out, "Cons Cyc") {
		t.Errorf("expected compact sector 'Cons Cyc', got:\n%s", out)
	}
	if !strings.Contains(out, "Health") {
		t.Errorf("expected compact sector 'Health', got:\n%s", out)
	}
	if !strings.Contains(out, "NSE:SAILIFE") || !strings.Contains(out, "Distributing") {
		t.Errorf("expected SAILIFE row with Distributing stage, got:\n%s", out)
	}
}

func TestAnalyzePEADWatchlist_Database(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "test_pead_db.db")

	db, err := Open(dbPath)
	if err != nil {
		t.Fatalf("failed to open test db: %v", err)
	}
	defer db.Close()

	// Seed pead_episodes
	_, err = db.db.ExecContext(ctx, `
		INSERT INTO pead_episodes (
			ticker, entry_date, gap_pct, entry_price, sma200_at_entry, sma200_cross, earn_info, status
		) VALUES 
			('NSE:STOCK1', '2026-11-05', 12.5, 100.0, 90.0, true, '05-11-26', 'TRACKING');

		CREATE TABLE IF NOT EXISTS prices (
			date DATE,
			ticker VARCHAR,
			close DOUBLE,
			volume BIGINT
		);
		INSERT INTO prices (date, ticker, close, volume) VALUES
			('2026-11-05', 'NSE:STOCK1', 95.0, 4000),
			('2026-11-06', 'NSE:STOCK1', 105.0, 5000);
	`)
	if err != nil {
		t.Fatalf("seeding: %v", err)
	}

	report, err := db.AnalyzePEADWatchlist(ctx, "2026-11-06", "2026-11-05", "niftytotalmarket", "earlymb")
	if err != nil {
		t.Fatalf("AnalyzePEADWatchlist failed: %v", err)
	}

	if len(report.Episodes) != 1 {
		t.Fatalf("expected 1 episode, got %d", len(report.Episodes))
	}
	if report.Episodes[0].Ticker != "NSE:STOCK1" {
		t.Errorf("expected NSE:STOCK1, got %s", report.Episodes[0].Ticker)
	}
	if report.Episodes[0].PrevClose != 95.0 {
		t.Errorf("expected PrevClose 95.0, got %f", report.Episodes[0].PrevClose)
	}
	if report.Episodes[0].CurrClose != 105.0 {
		t.Errorf("expected CurrClose 105.0, got %f", report.Episodes[0].CurrClose)
	}
}

func TestPEADAlphaAudit_Synthetic(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "test_pead_alpha.db")

	db, err := Open(dbPath)
	if err != nil {
		t.Fatalf("failed to open test db: %v", err)
	}
	defer db.Close()

	// 1. Seed trading days 1 to 25
	_, err = db.db.ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS trading_days (
			d DATE PRIMARY KEY,
			seq INTEGER NOT NULL
		);
		INSERT INTO trading_days (d, seq) VALUES 
			('2026-10-01', 1), ('2026-10-02', 2), ('2026-10-05', 3), ('2026-10-06', 4),
			('2026-10-07', 5), ('2026-10-08', 6), ('2026-10-09', 7), ('2026-10-12', 8),
			('2026-10-13', 9), ('2026-10-14', 10), ('2026-10-15', 11), ('2026-10-16', 12),
			('2026-10-19', 13), ('2026-10-20', 14), ('2026-10-21', 15), ('2026-10-22', 16),
			('2026-10-23', 17), ('2026-10-26', 18), ('2026-10-27', 19), ('2026-10-28', 20),
			('2026-10-29', 21), ('2026-10-30', 22), ('2026-11-02', 23), ('2026-11-03', 24),
			('2026-11-04', 25);
	`)
	if err != nil {
		t.Fatalf("seeding trading days: %v", err)
	}

	// 2. Seed pead_episodes
	_, err = db.db.ExecContext(ctx, `
		INSERT INTO pead_episodes (
			ticker, entry_date, gap_pct, entry_price, sma200_at_entry, sma200_cross, earn_info, status, graduated_date
		) VALUES 
			('NSE:WINNER', '2026-10-01', 10.5, 100.0, 90.0, false, '01-10-26', 'GRADUATED', '2026-10-07'),
			('NSE:LOSER', '2026-10-01', 8.2, 50.0, 48.0, false, '01-10-26', 'TRACKING', NULL);
	`)
	if err != nil {
		t.Fatalf("seeding pead_episodes: %v", err)
	}

	// 3. Seed prices
	// T0 = 2026-10-01 (seq 1), T+5 = seq 6 = 2026-10-08, T+10 = seq 11 = 2026-10-15
	_, err = db.db.ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS prices (
			date DATE,
			ticker VARCHAR,
			open DOUBLE,
			close DOUBLE,
			volume BIGINT
		);
		INSERT INTO prices (date, ticker, open, close, volume) VALUES
			('2026-10-01', 'NSE:WINNER', 100.0, 100.0, 10000),
			('2026-10-08', 'NSE:WINNER', 110.0, 112.0, 12000),
			('2026-10-15', 'NSE:WINNER', 115.0, 120.0, 15000),
			('2026-10-01', 'NSE:LOSER', 50.0, 50.0, 8000),
			('2026-10-08', 'NSE:LOSER', 48.0, 46.0, 6000),
			('2026-10-15', 'NSE:LOSER', 45.0, 44.0, 5000),
			-- Benchmark representative stock
			('2026-10-01', 'NSE:BENCH', 200.0, 200.0, 20000),
			('2026-10-08', 'NSE:BENCH', 201.0, 202.0, 21000),
			('2026-10-15', 'NSE:BENCH', 203.0, 204.0, 22000);
	`)
	if err != nil {
		t.Fatalf("seeding prices: %v", err)
	}

	// 4. Seed pit_candidate_scores for benchmark and state at horizon
	_, err = db.db.ExecContext(ctx, `
		INSERT INTO pit_candidate_scores (as_of_date, index_name, method, ticker, sector, vcp_ratio, delivery_delta) VALUES
			('2026-10-01', 'niftytotalmarket', 'earlymb', 'NSE:BENCH', 'Financials', 1.0, 0.0),
			('2026-10-08', 'niftytotalmarket', 'earlymb', 'NSE:WINNER', 'Technology', 0.75, 0.05),
			('2026-10-08', 'niftytotalmarket', 'earlymb', 'NSE:LOSER', 'Industrials', 1.6, -0.05);
	`)
	if err != nil {
		t.Fatalf("seeding scores: %v", err)
	}

	// 5. Run EvaluatePEADHorizonReturns
	count, err := db.EvaluatePEADHorizonReturns(ctx, "niftytotalmarket", "earlymb")
	if err != nil {
		t.Fatalf("EvaluatePEADHorizonReturns failed: %v", err)
	}
	if count < 2 {
		t.Errorf("expected at least 2 evaluated horizons, got %d", count)
	}

	// 6. Render PrintPEADAlphaAudit
	var buf bytes.Buffer
	err = db.PrintPEADAlphaAudit(ctx, "niftytotalmarket", "earlymb", &buf)
	if err != nil {
		t.Fatalf("PrintPEADAlphaAudit failed: %v", err)
	}

	out := buf.String()
	if !strings.Contains(out, "8D. LONGITUDINAL PEAD ALPHA AUDIT") {
		t.Errorf("expected Section 8D header, got:\n%s", out)
	}
	if !strings.Contains(out, "T+5") || !strings.Contains(out, "T+10") {
		t.Errorf("expected T+5 and T+10 rows, got:\n%s", out)
	}
	if !strings.Contains(out, "Stratification by Post-Gap Digestion Stage") {
		t.Errorf("expected Digestion Stage stratification, got:\n%s", out)
	}
	if !strings.Contains(out, "Stratification by Initial Earnings Gap Size") {
		t.Errorf("expected Gap Size stratification, got:\n%s", out)
	}
}

