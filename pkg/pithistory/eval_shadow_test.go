package pithistory

import (
	"bytes"
	"context"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func captureStdout(t *testing.T, fn func() error) string {
	t.Helper()
	orig := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}
	os.Stdout = w
	fnErr := fn()
	_ = w.Close()
	os.Stdout = orig
	var buf bytes.Buffer
	_, _ = io.Copy(&buf, r)
	_ = r.Close()
	if fnErr != nil {
		t.Fatalf("captured fn error: %v", fnErr)
	}
	return buf.String()
}

func TestPrintShadowDivergence_Database(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "test_shadow.db")

	db, err := Open(dbPath)
	if err != nil {
		t.Fatalf("failed to open test db: %v", err)
	}
	defer db.Close()

	// 1. Seed pit_runs (R_eff = 0.60 >= 0.50 -> LIVE RELIEF ACTIVE) and R_eff = 0.35 < 0.50 -> SHADOW MODE ACTIVE
	_, err = db.db.ExecContext(ctx, `
CREATE TABLE IF NOT EXISTS fundamentals (
    ticker VARCHAR PRIMARY KEY,
    fetched_at BIGINT,
    raw_json VARCHAR,
    source VARCHAR
);

INSERT INTO pit_runs (as_of_date, index_name, method, regime_multiplier, total_constituents, stage1_survivors, selected_count, r_eff)
VALUES
    ('2026-08-26', 'niftytotalmarket', 'earlymb', 0.60, 10, 5, 2, 0.60),
    ('2026-08-25', 'niftytotalmarket', 'earlymb', 0.35, 10, 5, 0, 0.35);
`)
	if err != nil {
		t.Fatalf("seeding pit_runs: %v", err)
	}

	// 2. Seed stage1_shadow_results
	_, err = db.db.ExecContext(ctx, `
INSERT INTO stage1_shadow_results (
    as_of_date, index_name, method, ticker, sector,
    divergence_type, shadow_relief_channel, delivery_delta, composite_rs,
    vcp_ratio, shadow_base_mult, legacy_rejection_cause
) VALUES
    ('2026-08-26', 'niftytotalmarket', 'earlymb', 'RESCUED_TICKER', 'Tech',
     'RESCUED', 'ROCE_RELIEF', 0.12, 0.25, 0.45, 1.25, 'Low Capital Efficiency (ROCE < 12.0%)'),
    ('2026-08-25', 'niftytotalmarket', 'earlymb', 'RESCUED_TICKER', 'Tech',
     'RESCUED', 'ROCE_RELIEF', 0.12, 0.25, 0.45, 1.25, 'Low Capital Efficiency (ROCE < 12.0%)');
`)
	if err != nil {
		t.Fatalf("seeding stage1_shadow_results: %v", err)
	}

	liveOut := captureStdout(t, func() error {
		return db.PrintShadowDivergence(ctx, "2026-08-26", "niftytotalmarket", "earlymb")
	})
	if !strings.Contains(liveOut, "LIVE RELIEF ACTIVE [R_eff = 0.60 >= 0.50]:") {
		t.Fatalf("expected LIVE RELIEF ACTIVE header, got:\n%s", liveOut)
	}
	if !strings.Contains(liveOut, "Operational Mode         : LIVE RELIEF ACTIVE") {
		t.Errorf("expected Operational Mode footer to reflect LIVE RELIEF ACTIVE when R_eff >= 0.50, got:\n%s", liveOut)
	}

	shadowOut := captureStdout(t, func() error {
		return db.PrintShadowDivergence(ctx, "2026-08-25", "niftytotalmarket", "earlymb")
	})
	if !strings.Contains(shadowOut, "SHADOW MODE ACTIVE [R_eff = 0.35 < 0.50") {
		t.Fatalf("expected SHADOW MODE ACTIVE header, got:\n%s", shadowOut)
	}
	if !strings.Contains(shadowOut, "Operational Mode         : SHADOW MODE ACTIVE") {
		t.Errorf("expected Operational Mode footer to reflect SHADOW MODE ACTIVE when R_eff < 0.50, got:\n%s", shadowOut)
	}
}

func TestComputeShadowAdaptiveHurdle(t *testing.T) {
	tests := []struct {
		name string
		rEff float64
		p90  float64
		want float64
	}{
		{"Contraction locks at 30.0", 0.35, 22.0, 30.0},
		{"Boundary below 0.50 locks at 30.0", 0.499, 25.5, 30.0},
		{"Expansion compressed P90=25.5", 0.91, 25.5, 30.0 * (25.5 / 33.0)},
		{"Expansion washout clamped at 22.0 floor", 0.70, 18.0, 22.0},
		{"Expansion normal P90=38.0 capped at 30.0", 0.65, 38.0, 30.0},
		{"Invalid P90=0 falls back to 30.0", 0.80, 0.0, 30.0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := ComputeShadowAdaptiveHurdle(tc.rEff, tc.p90)
			if math.Abs(got-tc.want) > 1e-6 {
				t.Errorf("ComputeShadowAdaptiveHurdle(%.3f, %.2f) = %.6f, want %.6f", tc.rEff, tc.p90, got, tc.want)
			}
		})
	}
}

func TestSyncShadowResults_TieredROCEBorder(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "test_roce_border.db")
	db, err := Open(dbPath)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()

	_, err = db.db.ExecContext(ctx, `
CREATE TABLE IF NOT EXISTS fundamentals (
    ticker VARCHAR PRIMARY KEY,
    fetched_at BIGINT,
    raw_json VARCHAR,
    source VARCHAR
);

INSERT INTO pit_runs (as_of_date, index_name, method, regime_multiplier, total_constituents, stage1_survivors, selected_count, r_eff)
VALUES ('2026-11-27', 'niftytotalmarket', 'earlymb', 0.91, 4, 1, 1, 0.91);

INSERT INTO fundamentals (ticker, fetched_at, raw_json, source) VALUES
('NSE:AEGISLOG', 1, '{"AnnualOperatingIncome":[{"Value":117.0}],"AnnualTotalAssets":[{"Value":1200.0}],"AnnualCurrentLiabilities":[{"Value":200.0}]}', 'test'),
('NSE:WEAK8',    1, '{"AnnualOperatingIncome":[{"Value":80.0}],"AnnualTotalAssets":[{"Value":1200.0}],"AnnualCurrentLiabilities":[{"Value":200.0}]}', 'test'),
('NSE:WEAK8_HI', 1, '{"AnnualOperatingIncome":[{"Value":80.0}],"AnnualTotalAssets":[{"Value":1200.0}],"AnnualCurrentLiabilities":[{"Value":200.0}]}', 'test');

INSERT INTO pit_candidate_scores (
    as_of_date, index_name, method, ticker, sector, passed_stage1, data_fetch_failed,
    rejection_reason, raw_score, smoothed_score, effective_score,
    composite_rs, vcp_ratio, rvol_z_score, decayed_pp, delivery_delta, selected, final_weight
) VALUES
('2026-11-27', 'niftytotalmarket', 'earlymb', 'NSE:AEGISLOG', 'Energy', false, false, 'Low Capital Efficiency (ROCE < 12.0%)', 28.0, 26.0, 25.0, 0.18, 0.90, 0.2, 0.0, 0.088, false, 0.0),
('2026-11-27', 'niftytotalmarket', 'earlymb', 'NSE:WEAK8',    'Energy', false, false, 'Low Capital Efficiency (ROCE < 12.0%)', 28.0, 26.0, 25.0, 0.18, 0.90, 0.2, 0.0, 0.088, false, 0.0),
('2026-11-27', 'niftytotalmarket', 'earlymb', 'NSE:WEAK8_HI', 'Energy', false, false, 'Low Capital Efficiency (ROCE < 12.0%)', 28.0, 26.0, 25.0, 0.18, 0.90, 0.2, 0.0, 0.095, false, 0.0),
('2026-11-27', 'niftytotalmarket', 'earlymb', 'NSE:SURV1',    'Indust', true,  false, '',                                    25.5, 29.2, 29.2, 0.20, 0.80, 0.1, 0.0, 0.050, false, 0.0);
`)
	if err != nil {
		t.Fatalf("seed db: %v", err)
	}

	if err := db.SyncShadowResults(ctx, "2026-11-27", "niftytotalmarket", "earlymb"); err != nil {
		t.Fatalf("SyncShadowResults: %v", err)
	}

	check := func(ticker, wantDiv, wantChan string) {
		t.Helper()
		var div, ch string
		if err := db.db.QueryRowContext(ctx, `
			SELECT divergence_type, shadow_relief_channel
			FROM stage1_shadow_results
			WHERE as_of_date = '2026-11-27' AND ticker = ?
		`, ticker).Scan(&div, &ch); err != nil {
			t.Fatalf("query %s: %v", ticker, err)
		}
		if div != wantDiv || ch != wantChan {
			t.Errorf("%s: got (%s, %s), want (%s, %s)", ticker, div, ch, wantDiv, wantChan)
		}
	}

	check("NSE:AEGISLOG", "RESCUED", "delivery_override")
	check("NSE:WEAK8", "ALIGNED_FAIL", "blocked")
	check("NSE:WEAK8_HI", "RESCUED", "delivery_override")

	var b4Buf bytes.Buffer
	if err := db.PrintShadowPromotionsB4(ctx, "2026-11-27", "niftytotalmarket", "earlymb", &b4Buf); err != nil {
		t.Fatalf("PrintShadowPromotionsB4: %v", err)
	}
	b4Out := b4Buf.String()
	if !strings.Contains(b4Out, "Shadow P90-Adaptive Hurdle [R_EFF_GATED_ACTIVE]") || !strings.Contains(b4Out, "NSE:SURV1") {
		t.Errorf("expected Shadow P90-Adaptive Hurdle unlocked NSE:SURV1 in B4 output, got:\n%s", b4Out)
	}
}

func TestEvaluateShadowAdaptiveHurdle_Guards(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "test_shadow_guards.db")
	db, err := Open(dbPath)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()

	_, err = db.db.ExecContext(ctx, `
INSERT INTO pit_runs (as_of_date, index_name, method, regime_multiplier, total_constituents, stage1_survivors, selected_count, r_eff) VALUES
('2026-11-25', 'niftytotalmarket', 'earlymb', 0.85, 6, 6, 1, 0.85),
('2026-11-26', 'niftytotalmarket', 'earlymb', 0.88, 6, 6, 1, 0.88),
('2026-11-27', 'niftytotalmarket', 'earlymb', 0.91, 6, 6, 1, 0.91);

INSERT INTO pit_candidate_scores (
    as_of_date, index_name, method, ticker, sector, passed_stage1, data_fetch_failed,
    rejection_reason, raw_score, smoothed_score, effective_score,
    composite_rs, vcp_ratio, rvol_z_score, decayed_pp, delivery_delta, selected, final_weight
) VALUES
-- T-2 (2026-11-25) baseline for ACUTAAS prior quarantine drop
('2026-11-25', 'niftytotalmarket', 'earlymb', 'NSE:ACUTAAS', 'Health', true, false, '', 48.1, 35.0, 34.0, 0.20, 0.70, 0.1, 0.0, 0.020, false, 0.0),

-- T-1 (2026-11-26): ACUTAAS suffers -9.0% delivery flight -> active QUARANTINE cooldown on 11-27
('2026-11-26', 'niftytotalmarket', 'earlymb', 'NSE:ACUTAAS',    'Health', true, false, '', 33.5, 34.0, 33.0, 0.20, 0.70, 0.1, 0.0, -0.090, false, 0.0),
('2026-11-26', 'niftytotalmarket', 'earlymb', 'NSE:THELEELA',   'Cons',   true, false, '', 50.6, 33.0, 32.0, 0.25, 0.65, 0.2, 0.0, 0.040, true,  0.2),
('2026-11-26', 'niftytotalmarket', 'earlymb', 'NSE:BOSCHLTD',   'Auto',   true, false, '', 41.9, 28.0, 27.0, 0.18, 0.72, 0.1, 0.0, 0.030, false, 0.0),
('2026-11-26', 'niftytotalmarket', 'earlymb', 'NSE:ZYDUSLIFE',  'Health', true, false, '', 28.3, 30.0, 29.0, 0.10, 0.80, 0.1, 0.0, 0.010, false, 0.0),
('2026-11-26', 'niftytotalmarket', 'earlymb', 'NSE:SHREEJISPG', 'Indust', true, false, '', 36.3, 25.0, 24.0, 0.12, 0.85, 0.1, 0.0, 0.010, false, 0.0),
('2026-11-26', 'niftytotalmarket', 'earlymb', 'NSE:SPOTFAIL',   'Tech',   true, false, '', 25.0, 27.0, 26.5, 0.10, 0.80, 0.1, 0.0, 0.010, false, 0.0),

-- T0 (2026-11-27)
('2026-11-27', 'niftytotalmarket', 'earlymb', 'NSE:THELEELA',   'Cons',   true, false, '', 44.9, 32.0, 31.2, 0.25, 0.65, 0.2, 0.0, 0.044, true,  0.2),
('2026-11-27', 'niftytotalmarket', 'earlymb', 'NSE:BOSCHLTD',   'Auto',   true, false, '', 42.5, 29.5, 29.2, 0.18, 0.72, 0.1, 0.0, 0.041, false, 0.0),
('2026-11-27', 'niftytotalmarket', 'earlymb', 'NSE:ACUTAAS',    'Health', true, false, '', 31.8, 32.5, 32.3, 0.20, 0.70, 0.1, 0.0, 0.024, false, 0.0),
('2026-11-27', 'niftytotalmarket', 'earlymb', 'NSE:ZYDUSLIFE',  'Health', true, false, '', 12.5, 28.8, 28.6, 0.10, 0.80, 0.1, 0.0, 0.012, false, 0.0),
('2026-11-27', 'niftytotalmarket', 'earlymb', 'NSE:SHREEJISPG', 'Indust', true, false, '', 28.3, 23.5, 23.2, 0.12, 0.85, 0.1, 0.0, 0.006, false, 0.0),
('2026-11-27', 'niftytotalmarket', 'earlymb', 'NSE:SPOTFAIL',   'Tech',   true, false, '', 24.0, 26.5, 26.0, 0.10, 0.80, 0.1, 0.0, 0.010, false, 0.0),
('2026-11-27', 'niftytotalmarket', 'earlymb', 'NSE:TAIL1',      'Tech',   true, false, '', 10.0, 10.0, 10.0, 0.05, 0.90, 0.0, 0.0, 0.000, false, 0.0),
('2026-11-27', 'niftytotalmarket', 'earlymb', 'NSE:TAIL2',      'Tech',   true, false, '', 10.0, 10.0, 10.0, 0.05, 0.90, 0.0, 0.0, 0.000, false, 0.0),
('2026-11-27', 'niftytotalmarket', 'earlymb', 'NSE:TAIL3',      'Tech',   true, false, '', 10.0, 10.0, 10.0, 0.05, 0.90, 0.0, 0.0, 0.000, false, 0.0),
('2026-11-27', 'niftytotalmarket', 'earlymb', 'NSE:TAIL4',      'Tech',   true, false, '', 10.0, 10.0, 10.0, 0.05, 0.90, 0.0, 0.0, 0.000, false, 0.0),
('2026-11-27', 'niftytotalmarket', 'earlymb', 'NSE:TAIL5',      'Tech',   true, false, '', 10.0, 10.0, 10.0, 0.05, 0.90, 0.0, 0.0, 0.000, false, 0.0),
('2026-11-27', 'niftytotalmarket', 'earlymb', 'NSE:TAIL6',      'Tech',   true, false, '', 10.0, 10.0, 10.0, 0.05, 0.90, 0.0, 0.0, 0.000, false, 0.0),
('2026-11-27', 'niftytotalmarket', 'earlymb', 'NSE:TAIL7',      'Tech',   true, false, '', 10.0, 10.0, 10.0, 0.05, 0.90, 0.0, 0.0, 0.000, false, 0.0),
('2026-11-27', 'niftytotalmarket', 'earlymb', 'NSE:TAIL8',      'Tech',   true, false, '', 10.0, 10.0, 10.0, 0.05, 0.90, 0.0, 0.0, 0.000, false, 0.0),
('2026-11-27', 'niftytotalmarket', 'earlymb', 'NSE:TAIL9',      'Tech',   true, false, '', 10.0, 10.0, 10.0, 0.05, 0.90, 0.0, 0.0, 0.000, false, 0.0),
('2026-11-27', 'niftytotalmarket', 'earlymb', 'NSE:TAIL10',     'Tech',   true, false, '', 10.0, 10.0, 10.0, 0.05, 0.90, 0.0, 0.0, 0.000, false, 0.0),
('2026-11-27', 'niftytotalmarket', 'earlymb', 'NSE:TAIL11',     'Tech',   true, false, '', 10.0, 10.0, 10.0, 0.05, 0.90, 0.0, 0.0, 0.000, false, 0.0),
('2026-11-27', 'niftytotalmarket', 'earlymb', 'NSE:TAIL12',     'Tech',   true, false, '', 10.0, 10.0, 10.0, 0.05, 0.90, 0.0, 0.0, 0.000, false, 0.0),
('2026-11-27', 'niftytotalmarket', 'earlymb', 'NSE:TAIL13',     'Tech',   true, false, '', 10.0, 10.0, 10.0, 0.05, 0.90, 0.0, 0.0, 0.000, false, 0.0),
('2026-11-27', 'niftytotalmarket', 'earlymb', 'NSE:TAIL14',     'Tech',   true, false, '', 10.0, 10.0, 10.0, 0.05, 0.90, 0.0, 0.0, 0.000, false, 0.0),
('2026-11-27', 'niftytotalmarket', 'earlymb', 'NSE:TAIL15',     'Tech',   true, false, '', 10.0, 10.0, 10.0, 0.05, 0.90, 0.0, 0.0, 0.000, false, 0.0),
('2026-11-27', 'niftytotalmarket', 'earlymb', 'NSE:TAIL16',     'Tech',   true, false, '', 10.0, 10.0, 10.0, 0.05, 0.90, 0.0, 0.0, 0.000, false, 0.0),
('2026-11-27', 'niftytotalmarket', 'earlymb', 'NSE:TAIL17',     'Tech',   true, false, '', 10.0, 10.0, 10.0, 0.05, 0.90, 0.0, 0.0, 0.000, false, 0.0),
('2026-11-27', 'niftytotalmarket', 'earlymb', 'NSE:TAIL18',     'Tech',   true, false, '', 10.0, 10.0, 10.0, 0.05, 0.90, 0.0, 0.0, 0.000, false, 0.0);
`)
	if err != nil {
		t.Fatalf("seed db: %v", err)
	}

	g := db.EvaluateShadowAdaptiveHurdle(ctx, "2026-11-27", "niftytotalmarket", "earlymb", 0.91)
	if !g.Active {
		t.Errorf("expected Active=true at R_eff=0.91")
	}
	if g.StaticCleared != 1 {
		t.Errorf("expected StaticCleared=1 (THELEELA only, ACUTAAS quarantined), got %d", g.StaticCleared)
	}
	if g.ShadowCleared != 2 {
		t.Errorf("expected ShadowCleared=2 (THELEELA + BOSCHLTD), got %d (unlocked=%v)", g.ShadowCleared, g.UnlockedTickers)
	}
	if len(g.UnlockedTickers) != 1 || g.UnlockedTickers[0] != "NSE:BOSCHLTD" {
		t.Errorf("expected UnlockedTickers=[NSE:BOSCHLTD], got %v", g.UnlockedTickers)
	}
}

func TestEvaluateShadowROCEPromotion(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "test_roce_promo.db")
	db, err := Open(dbPath)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()

	_, err = db.db.ExecContext(ctx, `
CREATE TABLE IF NOT EXISTS prices (ticker VARCHAR, date DATE, close DOUBLE);
`)
	if err != nil {
		t.Fatalf("create prices: %v", err)
	}

	// Use SQL generate_series for clean 22 trading days (seq 1..22)
	_, err = db.db.ExecContext(ctx, `
INSERT INTO trading_days (d, seq)
SELECT DATE '2026-10-01' + (i * INTERVAL '1 day'), i
FROM range(0, 25) t(i);

INSERT INTO pit_runs (as_of_date, index_name, method, regime_multiplier, total_constituents, stage1_survivors, selected_count, r_eff)
VALUES ('2026-10-01', 'niftytotalmarket', 'earlymb', 0.60, 31, 1, 1, 0.60);

-- ALIGNED_PASS: -5% at T+10 and T+21
INSERT INTO prices VALUES
('NSE:PASS1', '2026-10-01', 100.0),
('NSE:PASS1', '2026-10-11', 95.0),
('NSE:PASS1', '2026-10-22', 95.0);

INSERT INTO stage1_shadow_results (
    as_of_date, index_name, method, ticker, sector,
    divergence_type, shadow_relief_channel, delivery_delta, composite_rs, vcp_ratio, shadow_base_mult, legacy_rejection_cause
) VALUES ('2026-10-01', 'niftytotalmarket', 'earlymb', 'NSE:PASS1', 'Tech', 'ALIGNED_PASS', 'legacy_pass', 0.02, 0.20, 0.80, 1.0, '');

-- 30 RESCUED tickers: +4% at T+10 and +6% at T+21
INSERT INTO prices
SELECT 'NSE:RESC' || CAST(i AS VARCHAR), DATE '2026-10-01', 100.0 FROM range(1, 31) t(i)
UNION ALL
SELECT 'NSE:RESC' || CAST(i AS VARCHAR), DATE '2026-10-11', 104.0 FROM range(1, 31) t(i)
UNION ALL
SELECT 'NSE:RESC' || CAST(i AS VARCHAR), DATE '2026-10-22', 106.0 FROM range(1, 31) t(i);

INSERT INTO stage1_shadow_results (
    as_of_date, index_name, method, ticker, sector,
    divergence_type, shadow_relief_channel, delivery_delta, composite_rs, vcp_ratio, shadow_base_mult, legacy_rejection_cause
)
SELECT '2026-10-01', 'niftytotalmarket', 'earlymb', 'NSE:RESC' || CAST(i AS VARCHAR), 'Energy',
       'RESCUED', 'delivery_override', 0.088, 0.18, 0.71, 1.0, 'Low Capital Efficiency (ROCE < 12.0%)'
FROM range(1, 31) t(i);
`)
	if err != nil {
		t.Fatalf("seed db: %v", err)
	}

	// With nEffDates = 3 (< 5), ready_for_live must be false
	notReady := db.EvaluateShadowROCEPromotion(ctx, "niftytotalmarket", "earlymb", 3)
	if notReady.ReadyForLive {
		t.Errorf("expected ReadyForLive=false when nEffDates=3 < 5")
	}
	if notReady.T21Samples != 30 || notReady.T10Samples != 30 {
		t.Errorf("expected T21Samples=30, T10Samples=30, got (%d, %d)", notReady.T21Samples, notReady.T10Samples)
	}

	// With nEffDates = 5 (>= 5), all conditions clear -> ready_for_live must be true
	ready := db.EvaluateShadowROCEPromotion(ctx, "niftytotalmarket", "earlymb", 5)
	if !ready.ReadyForLive {
		t.Errorf("expected ReadyForLive=true when nEffDates=5 and T+10/T+21 beats ALIGNED_PASS, got %+v", ready)
	}
	if ready.RescuedT21Median != 6.0 || ready.AlignedPassT21Median != -5.0 {
		t.Errorf("unexpected medians: rescued=%.2f aligned=%.2f", ready.RescuedT21Median, ready.AlignedPassT21Median)
	}
}
