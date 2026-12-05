package pithistory

import (
	"context"
	"path/filepath"
	"testing"
)

func TestPEADTracker_Lifecycle(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "test_pead.db")

	db, err := Open(dbPath)
	if err != nil {
		t.Fatalf("failed to open test db: %v", err)
	}
	defer db.Close()

	// 1. Seed trading_days
	_, err = db.db.ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS trading_days (
			d DATE PRIMARY KEY,
			seq INTEGER NOT NULL
		);
		INSERT INTO trading_days (d, seq) VALUES 
			('2026-11-06', 100),
			('2026-11-09', 101),
			('2026-11-10', 102),
			('2026-12-10', 125);
	`)
	if err != nil {
		t.Fatalf("seeding trading_days: %v", err)
	}

	// 2. Seed prices for SMA200 (need enough bars so SMA200 is computed)
	_, err = db.db.ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS prices (
			date DATE,
			ticker VARCHAR,
			close DOUBLE,
			volume BIGINT
		);
		-- TTKPRESTIG: price 600, SMA200 = 550
		INSERT INTO prices (date, ticker, close, volume) VALUES
			('2026-11-06', 'NSE:TTKPRESTIG', 600.0, 10000),
			('2026-11-05', 'NSE:TTKPRESTIG', 550.0, 5000),
			('2026-11-04', 'NSE:TTKPRESTIG', 550.0, 5000);

		-- SAILIFE: price 1700, SMA200 = 1600
		INSERT INTO prices (date, ticker, close, volume) VALUES
			('2026-11-06', 'NSE:SAILIFE', 1700.0, 10000),
			('2026-11-05', 'NSE:SAILIFE', 1600.0, 5000);

		-- MODEST_DELIV: price 200, SMA200 = 180
		INSERT INTO prices (date, ticker, close, volume) VALUES
			('2026-11-06', 'NSE:MODEST_DELIV', 200.0, 10000),
			('2026-11-05', 'NSE:MODEST_DELIV', 180.0, 5000);

		-- BELOW_SMA: price 100, SMA200 = 120
		INSERT INTO prices (date, ticker, close, volume) VALUES
			('2026-11-06', 'NSE:BELOW_SMA', 100.0, 10000),
			('2026-11-05', 'NSE:BELOW_SMA', 140.0, 5000);
	`)
	if err != nil {
		t.Fatalf("seeding prices: %v", err)
	}

	// 3. Test UpsertPEADEntries
	candidates := []PEADCandidate{
		{
			Ticker:    "NSE:TTKPRESTIG",
			PrevClose: 540.0,
			CurrClose: 600.0,
			GainPct:   11.11, // >= 8%
			EarnInfo:  "06-11-26",
		},
		{
			Ticker:    "NSE:SAILIFE",
			PrevClose: 1520.0,
			CurrClose: 1700.0,
			GainPct:   11.84, // >= 8%
			EarnInfo:  "05-11-26 -> N/A",
		},
		{
			Ticker:    "NSE:MODEST_DELIV",
			PrevClose: 180.0,
			CurrClose: 200.0,
			GainPct:   11.11, // >= 8%
			EarnInfo:  "06-11-26",
		},
		{
			Ticker:    "NSE:LOW_GAP",
			PrevClose: 100.0,
			CurrClose: 105.0,
			GainPct:   5.0, // < 8%, should be rejected
			EarnInfo:  "06-11-26",
		},
		{
			Ticker:    "NSE:BELOW_SMA",
			PrevClose: 90.0,
			CurrClose: 100.0,
			GainPct:   11.11, // >= 8%, but CurrClose (100) < SMA200 (120), rejected
			EarnInfo:  "06-11-26",
		},
	}

	err = db.UpsertPEADEntries(ctx, "2026-11-06", candidates)
	if err != nil {
		t.Fatalf("UpsertPEADEntries failed: %v", err)
	}

	// Verify TTKPRESTIG, SAILIFE, and MODEST_DELIV entered
	var count int
	_ = db.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM pead_episodes WHERE status = 'TRACKING'").Scan(&count)
	if count != 3 {
		t.Fatalf("expected 3 TRACKING episodes, got %d", count)
	}

	// 4. Test Invalidation & Graduation on Next Session ('2026-11-09')
	// Let's say SAILIFE drops to 1400 (< SMA200 1600) on 2026-11-09
	_, _ = db.db.ExecContext(ctx, `
		INSERT INTO prices (date, ticker, close, volume) VALUES
			('2026-11-09', 'NSE:SAILIFE', 1400.0, 5000),
			('2026-11-09', 'NSE:TTKPRESTIG', 620.0, 8000),
			('2026-11-09', 'NSE:MODEST_DELIV', 205.0, 6000);
	`)

	// TTKPRESTIG has VCP=0.62, Deliv=0.04 (qualifies for tightened graduation at VCP<=0.65 & Deliv>=+4.0%!)
	// MODEST_DELIV has VCP=0.60, Deliv=0.035 (+3.5% fails +4.0% hurdle, stays TRACKING)
	_, _ = db.db.ExecContext(ctx, `
		INSERT INTO pit_candidate_scores 
			(as_of_date, index_name, method, ticker, sector, passed_stage1, raw_score, effective_score, 
			 composite_rs, vcp_ratio, rvol_z_score, decayed_pp, delivery_delta, selected, final_weight, rejection_reason)
		VALUES 
			('2026-11-09', 'niftytotalmarket', 'earlymb', 'NSE:TTKPRESTIG', 'Consumer', true, 42.5, 42.5, 0.25, 0.62, 1.5, 0.0, 0.04, false, 0.0, ''),
			('2026-11-09', 'niftytotalmarket', 'earlymb', 'NSE:MODEST_DELIV', 'Consumer', true, 40.0, 40.0, 0.20, 0.60, 1.2, 0.0, 0.035, false, 0.0, '');
	`)

	err = db.AdvancePEADEpisodes(ctx, "2026-11-09", "niftytotalmarket", "earlymb")
	if err != nil {
		t.Fatalf("AdvancePEADEpisodes failed: %v", err)
	}

	// Check SAILIFE is INVALIDATED
	var saiStatus string
	_ = db.db.QueryRowContext(ctx, "SELECT status FROM pead_episodes WHERE ticker = 'NSE:SAILIFE'").Scan(&saiStatus)
	if saiStatus != "INVALIDATED" {
		t.Errorf("expected SAILIFE status INVALIDATED, got %s", saiStatus)
	}

	// Check MODEST_DELIV (DelivΔ +3.5%) is still TRACKING under +4.0% hurdle
	var modestStatus string
	_ = db.db.QueryRowContext(ctx, "SELECT status FROM pead_episodes WHERE ticker = 'NSE:MODEST_DELIV'").Scan(&modestStatus)
	if modestStatus != "TRACKING" {
		t.Errorf("expected MODEST_DELIV status TRACKING under +4.0%% hurdle, got %s", modestStatus)
	}

	// Check TTKPRESTIG is GRADUATED
	var ttkStatus string
	var ttkScore float64
	_ = db.db.QueryRowContext(ctx, "SELECT status, graduated_score FROM pead_episodes WHERE ticker = 'NSE:TTKPRESTIG'").Scan(&ttkStatus, &ttkScore)
	if ttkStatus != "GRADUATED" {
		t.Errorf("expected TTKPRESTIG status GRADUATED, got %s", ttkStatus)
	}
	if ttkScore != 42.5 {
		t.Errorf("expected TTKPRESTIG graduated_score 42.5, got %f", ttkScore)
	}

	// 5. Test Expiration on Day 25 ('2026-12-10')
	// Insert an active episode for NSE:EXPIRE_TEST entered on 2026-11-06
	_, _ = db.db.ExecContext(ctx, `
		INSERT INTO pead_episodes (
			ticker, entry_date, gap_pct, entry_price, sma200_at_entry, sma200_cross, earn_info, status
		) VALUES ('NSE:EXPIRE_TEST', '2026-11-06', 10.0, 500.0, 450.0, true, '06-11-26', 'TRACKING');

		INSERT INTO prices (date, ticker, close, volume) VALUES
			('2026-12-10', 'NSE:EXPIRE_TEST', 510.0, 2000),
			('2026-11-06', 'NSE:EXPIRE_TEST', 500.0, 2000);
	`)

	err = db.AdvancePEADEpisodes(ctx, "2026-12-10", "niftytotalmarket", "earlymb")
	if err != nil {
		t.Fatalf("AdvancePEADEpisodes expiration step failed: %v", err)
	}

	var expStatus string
	_ = db.db.QueryRowContext(ctx, "SELECT status FROM pead_episodes WHERE ticker = 'NSE:EXPIRE_TEST'").Scan(&expStatus)
	if expStatus != "EXPIRED" {
		t.Errorf("expected EXPIRE_TEST status EXPIRED, got %s", expStatus)
	}
}

