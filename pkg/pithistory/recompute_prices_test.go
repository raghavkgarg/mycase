package pithistory

import (
	"context"
	"math"
	"path/filepath"
	"testing"
	"time"
)

func TestRecomputePriceDerivedMetrics_StrictAsOfDate(t *testing.T) {
	ctx := context.Background()
	db, err := Open(filepath.Join(t.TempDir(), "test_recompute.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()

	_, err = db.db.ExecContext(ctx, `
INSERT INTO pit_runs (as_of_date, index_name, method, regime_multiplier, total_constituents, stage1_survivors, selected_count)
VALUES ('2026-08-26', 'niftytotalmarket', 'earlymb', 0.60, 1, 1, 0);
CREATE TABLE IF NOT EXISTS prices (date DATE, ts BIGINT, ticker VARCHAR, open DOUBLE, close DOUBLE, volume DOUBLE);
INSERT INTO pit_candidate_scores
    (as_of_date, index_name, method, ticker, sector, passed_stage1, raw_score, effective_score,
     composite_rs, vcp_ratio, rvol_z_score, decayed_pp, delivery_delta, selected, final_weight)
VALUES
    ('2026-08-26', 'niftytotalmarket', 'earlymb', 'NSE:ALPHACOIL', 'Industrials', true, 10.0, 6.0, 0.0, 0.90, 1.0, 0.0, 0.05, false, 0.0);
`)
	if err != nil {
		t.Fatalf("seed db: %v", err)
	}

	// Seed 260 trading days before 2026-08-26 AND inject a massive 5x future split/spike AFTER 2026-08-26
	// to prove RecomputePriceDerivedMetrics strictly excludes future bars (date > as_of_date).
	base := time.Date(2025, 11, 15, 0, 0, 0, 0, time.UTC)
	tx, _ := db.db.BeginTx(ctx, nil)
	for i := range 270 {
		dt := base.AddDate(0, 0, i).Format("2006-01-02")
		if i == 259 {
			dt = "2026-08-26"
		} else if i > 259 {
			dt = time.Date(2026, 8, 26, 0, 0, 0, 0, time.UTC).AddDate(0, 0, i-259).Format("2006-01-02")
		}
		benchCl := 100.0 + float64(i)*0.02
		// ALPHACOIL rises steadily while trailing 10 days tighten volatility (VCP < 0.60), then explodes 500% after 2026-08-26.
		op := 100.0 + float64(i)*0.20 - 1.5
		cl := 100.0 + float64(i)*0.20 + 1.5
		if i >= 249 && i <= 259 {
			op = cl - 0.2
		}
		if i > 259 {
			cl = 9000.0
			op = 9000.0
		}
		ts := base.AddDate(0, 0, i).Unix()
		_, _ = tx.ExecContext(ctx, `INSERT INTO prices (date, ts, ticker, open, close, volume) VALUES (?, ?, '^NSEI', ?, ?, 100000), (?, ?, 'NSE:ALPHACOIL', ?, ?, 50000)`,
			dt, ts, benchCl, benchCl, dt, ts, op, cl)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit prices: %v", err)
	}

	res, err := db.RecomputePriceDerivedMetrics(ctx, "niftytotalmarket", "earlymb", "^NSEI", "", false)
	if err != nil {
		t.Fatalf("RecomputePriceDerivedMetrics: %v", err)
	}
	if res.ScannedRows != 1 || res.UpdatedMetrics != 1 {
		t.Fatalf("expected 1 scanned and 1 updated row, got %+v", res)
	}

	var gotRS, gotVCP, gotRaw, gotEff float64
	if err := db.db.QueryRowContext(ctx, `
		SELECT composite_rs, vcp_ratio, raw_score, effective_score
		FROM pit_candidate_scores
		WHERE ticker = 'NSE:ALPHACOIL' AND as_of_date = '2026-08-26'
	`).Scan(&gotRS, &gotVCP, &gotRaw, &gotEff); err != nil {
		t.Fatalf("query updated score: %v", err)
	}

	if gotRS > 1.0 || gotRS <= 0.1 {
		t.Errorf("expected realistic date-aligned CompRS (not future 9000 spike), got %.4f", gotRS)
	}
	if gotVCP >= 0.70 || gotVCP <= 0 {
		t.Errorf("expected tight coil VCP < 0.70 untouched by future bars, got %.4f", gotVCP)
	}
	if math.Abs(gotEff-(math.Round(gotRaw*0.60*10.0)/10.0)) > 0.15 {
		t.Errorf("expected effective_score (~raw*0.60), got raw=%.1f eff=%.1f", gotRaw, gotEff)
	}
}

func TestSyncSmoothedAndAccelScores_NoEMACompoundingAndTrailingStats(t *testing.T) {
	ctx := context.Background()
	db, err := Open(filepath.Join(t.TempDir(), "test_smooth_sync.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()

	// Seed 4 consecutive PIT dates: trailing 3 days spot raw_score = [40, 40, 40], day 4 spot = 70.
	// Expected day 4 smoothed = 0.30*70 + 0.70*40 = 49.0 (NOT recursive EMA), effective = 49.0*0.60 = 29.4.
	_, err = db.db.ExecContext(ctx, `
INSERT INTO pit_runs (as_of_date, index_name, method, regime_multiplier, total_constituents, stage1_survivors, selected_count)
VALUES
  ('2026-10-01', 'niftytotalmarket', 'earlymb', 0.60, 3, 3, 0),
  ('2026-10-02', 'niftytotalmarket', 'earlymb', 0.60, 3, 3, 0),
  ('2026-10-05', 'niftytotalmarket', 'earlymb', 0.60, 3, 3, 0),
  ('2026-10-06', 'niftytotalmarket', 'earlymb', 0.60, 3, 3, 0);

INSERT INTO pit_candidate_scores
  (as_of_date, index_name, method, ticker, sector, passed_stage1, raw_score, effective_score, selected, final_weight)
VALUES
  ('2026-10-01', 'niftytotalmarket', 'earlymb', 'NSE:A', 'Tech', true, 40.0, 24.0, false, 0.0),
  ('2026-10-02', 'niftytotalmarket', 'earlymb', 'NSE:A', 'Tech', true, 40.0, 24.0, false, 0.0),
  ('2026-10-05', 'niftytotalmarket', 'earlymb', 'NSE:A', 'Tech', true, 40.0, 24.0, false, 0.0),
  ('2026-10-06', 'niftytotalmarket', 'earlymb', 'NSE:A', 'Tech', true, 70.0, 42.0, false, 0.0),
  ('2026-10-01', 'niftytotalmarket', 'earlymb', 'NSE:B', 'Tech', true, 20.0, 12.0, false, 0.0),
  ('2026-10-02', 'niftytotalmarket', 'earlymb', 'NSE:B', 'Tech', true, 20.0, 12.0, false, 0.0),
  ('2026-10-05', 'niftytotalmarket', 'earlymb', 'NSE:B', 'Tech', true, 20.0, 12.0, false, 0.0),
  ('2026-10-06', 'niftytotalmarket', 'earlymb', 'NSE:B', 'Tech', true, 20.0, 12.0, false, 0.0),
  ('2026-10-06', 'niftytotalmarket', 'earlymb', 'NSE:C', 'Tech', true, 50.0, 30.0, false, 0.0);
`)
	if err != nil {
		t.Fatalf("seed db: %v", err)
	}

	if _, err := db.SyncSmoothedAndAccelScores(ctx); err != nil {
		t.Fatalf("SyncSmoothedAndAccelScores: %v", err)
	}
	// Run twice to verify idempotency and zero EMA compounding.
	if _, err := db.SyncSmoothedAndAccelScores(ctx); err != nil {
		t.Fatalf("SyncSmoothedAndAccelScores second pass: %v", err)
	}

	var gotRaw, gotSmoothed, gotEff, gotAvg5D float64
	if err := db.db.QueryRowContext(ctx, `
		SELECT raw_score, smoothed_score, effective_score, score_5d_avg
		FROM pit_candidate_scores
		WHERE as_of_date = '2026-10-06' AND ticker = 'NSE:A'
	`).Scan(&gotRaw, &gotSmoothed, &gotEff, &gotAvg5D); err != nil {
		t.Fatalf("query smoothed row: %v", err)
	}
	if math.Abs(gotRaw-70.0) > 1e-6 || math.Abs(gotAvg5D-40.0) > 1e-6 {
		t.Errorf("expected spot raw=70 and avg5d=40 preserved, got raw=%.2f avg=%.2f", gotRaw, gotAvg5D)
	}
	if math.Abs(gotSmoothed-49.0) > 1e-6 || math.Abs(gotEff-29.4) > 1e-6 {
		t.Errorf("expected smoothed=49.0 eff=29.4 (below 30 hurdle), got smoothed=%.2f eff=%.2f", gotSmoothed, gotEff)
	}

	// Verify brand-new entrant NSE:C falls back to spot raw_score 50.0.
	var cSmoothed float64
	_ = db.db.QueryRowContext(ctx, `SELECT smoothed_score FROM pit_candidate_scores WHERE as_of_date='2026-10-06' AND ticker='NSE:C'`).Scan(&cSmoothed)
	if math.Abs(cSmoothed-50.0) > 1e-6 {
		t.Errorf("expected NSE:C fallback smoothed=50.0, got %.2f", cSmoothed)
	}

	// Verify live query GetTrailingStage1Scores for '2026-10-07' sees spot raw_scores (70 + 40*3)/4 = 47.5 over 4 sessions.
	tr, err := db.GetTrailingStage1Scores(ctx, "niftytotalmarket", "earlymb", "2026-10-07")
	if err != nil {
		t.Fatalf("GetTrailingStage1Scores: %v", err)
	}
	stA, ok := tr["NSE:A"]
	if !ok || stA.Count != 4 || math.Abs(stA.Avg5D-47.5) > 1e-6 {
		t.Errorf("expected NSE:A trailing Avg5D=47.5 Count=4, got %+v (ok=%v)", stA, ok)
	}
}

