package pithistory

import (
	"context"
	"fmt"
	"math"
	"strings"
	"testing"
)

func TestComputeRanksWithTies(t *testing.T) {
	vals := []float64{10.0, 20.0, 20.0, 30.0}
	expected := []float64{1.0, 2.5, 2.5, 4.0}

	ranks := computeRanks(vals)
	if len(ranks) != len(expected) {
		t.Fatalf("length mismatch: got %d, want %d", len(ranks), len(expected))
	}
	for i := range expected {
		if math.Abs(ranks[i]-expected[i]) > 1e-6 {
			t.Errorf("rank[%d]: got %f, want %f", i, ranks[i], expected[i])
		}
	}
}

func TestComputeSpearmanCorrelation(t *testing.T) {
	// Perfect monotonic relationship
	x := []float64{1, 2, 3, 4, 5}
	y := []float64{10, 20, 30, 40, 50}
	rho := ComputeSpearmanCorrelation(x, y)
	if math.Abs(rho-1.0) > 1e-6 {
		t.Fatalf("expected rho=1.0, got %f", rho)
	}

	// Perfect inverse monotonic relationship
	yInv := []float64{50, 40, 30, 20, 10}
	rhoInv := ComputeSpearmanCorrelation(x, yInv)
	if math.Abs(rhoInv-(-1.0)) > 1e-6 {
		t.Fatalf("expected rho=-1.0, got %f", rhoInv)
	}

	// Non-linear monotonic relationship
	yNonlinear := []float64{1, 8, 27, 64, 125}
	rhoNL := ComputeSpearmanCorrelation(x, yNonlinear)
	if math.Abs(rhoNL-1.0) > 1e-6 {
		t.Fatalf("expected rho=1.0 for non-linear monotonic, got %f", rhoNL)
	}
}

func TestHorizonRankICExecution(t *testing.T) {
	ctx := context.Background()
	db, err := Open("")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()

	sumT5, err := db.ComputeHorizonRankIC(ctx, "niftytotalmarket", "earlymb", 5, true)
	if err != nil {
		t.Fatalf("ComputeHorizonRankIC T+5: %v", err)
	}
	if sumT5.DatesEvaluated == 0 {
		t.Logf("T+5 has no evaluated dates: %s", sumT5.Status)
	} else {
		t.Logf("T+5 Rank IC: Dates=%d, MeanRho=%.4f, t-stat=%.2f, Status=%s",
			sumT5.DatesEvaluated, sumT5.MeanRho, sumT5.TStatistic, sumT5.Status)
	}

	// T+21: verify execution without asserting exact date count (cohorts may have matured)
	sumT21, err := db.ComputeHorizonRankIC(ctx, "niftytotalmarket", "earlymb", 21, true)
	if err != nil {
		t.Fatalf("ComputeHorizonRankIC T+21: %v", err)
	}
	t.Logf("T+21 Rank IC: Dates=%d, MeanRho=%.4f, Status=%s",
		sumT21.DatesEvaluated, sumT21.MeanRho, sumT21.Status)
	if sumT21.Status == "" {
		t.Errorf("expected non-empty status string for T+21")
	}

	// Panel B (Full Universe): verify it runs and produces distinct results from Panel A
	sumT5Univ, err := db.ComputeHorizonRankIC(ctx, "niftytotalmarket", "earlymb", 5, false)
	if err != nil {
		t.Fatalf("ComputeHorizonRankIC T+5 Universe: %v", err)
	}
	if sumT5Univ.DatesEvaluated > 0 && sumT5.DatesEvaluated > 0 {
		if len(sumT5Univ.DailyICs) > 0 && len(sumT5.DailyICs) > 0 {
			if sumT5Univ.DailyICs[0].SampleN == sumT5.DailyICs[0].SampleN {
				t.Errorf("Panel B sample size (%d) should differ from Panel A (%d) — universe must include zero-score rejects",
					sumT5Univ.DailyICs[0].SampleN, sumT5.DailyICs[0].SampleN)
			}
			t.Logf("Panel A sample N=%d, Panel B sample N=%d (universe includes zero-score rejects)",
				sumT5.DailyICs[0].SampleN, sumT5Univ.DailyICs[0].SampleN)
		}
	}

	// Pillar Rank IC decomposition at T+21
	pillars, err := db.ComputePillarRankIC(ctx, "niftytotalmarket", "earlymb", 21)
	if err != nil {
		t.Fatalf("ComputePillarRankIC T+21: %v", err)
	}
	if len(pillars) < 5 {
		t.Errorf("expected at least 5 pillars, got %d", len(pillars))
	}
	for _, pil := range pillars {
		t.Logf("Pillar: %s, Dates: %d, MeanRho: %.4f, t-stat: %.2f, HitRate: %.1f%%",
			pil.PillarName, pil.DatesEvaluated, pil.MeanRho, pil.TStatistic, pil.PositiveHitPct)
	}

	// ScoreAccel Rank IC (Univariate and Residualized orthogonal alpha)
	accelReport, aErr := db.ComputeScoreAccelRankIC(ctx, "niftytotalmarket", "earlymb", 21)
	if aErr != nil {
		t.Fatalf("ComputeScoreAccelRankIC T+21: %v", aErr)
	}
	if accelReport != nil {
		t.Logf("ScoreAccel Univariate: Dates=%d, MeanRho=%.4f, t-stat=%.2f",
			accelReport.DatesEvaluated, accelReport.Univariate.MeanRho, accelReport.Univariate.TStatistic)
		t.Logf("ScoreAccel Residualized: Dates=%d, MeanRho=%.4f, t-stat=%.2f",
			accelReport.DatesEvaluated, accelReport.Residualized.MeanRho, accelReport.Residualized.TStatistic)
	}

	// Verify Section 12 execution with benchmark and guardrail
	err = db.PrintRegimeConditionalReturns(ctx, "niftytotalmarket", "earlymb")
	if err != nil {
		t.Fatalf("PrintRegimeConditionalReturns: %v", err)
	}
}

func TestEvaluatePillar4Conditioning(t *testing.T) {
	ctx := context.Background()
	db, err := Open("")
	if err != nil {
		t.Fatalf("opening DB: %v", err)
	}
	defer db.Close()

	dateQuery := `
WITH calendar_pairs AS (
    SELECT 
        d0.d::VARCHAR AS start_date,
        dh.d::VARCHAR AS exit_date
    FROM trading_days d0
    JOIN trading_days dh ON dh.seq = d0.seq + 21
)
SELECT DISTINCT strftime(s.as_of_date, '%Y-%m-%d') as dt, cp.exit_date
FROM v_pit_candidate_scores s
JOIN calendar_pairs cp ON strftime(s.as_of_date, '%Y-%m-%d') = cp.start_date
WHERE s.index_name = 'niftytotalmarket' AND s.method = 'earlymb'
ORDER BY dt ASC;
`
	rows, err := db.Conn().QueryContext(ctx, dateQuery)
	if err != nil {
		t.Fatalf("date query: %v", err)
	}
	defer rows.Close()

	type pair struct {
		start, exit string
	}
	var pairs []pair
	for rows.Next() {
		var p pair
		if err := rows.Scan(&p.start, &p.exit); err == nil {
			pairs = append(pairs, p)
		}
	}
	if len(pairs) == 0 {
		t.Skip("no pairs available")
	}

	candQ := `
SELECT 
    s.delivery_delta,
    COALESCE(s.rdm_10, 1.0) AS rdm_10,
    s.vcp_ratio,
    (ph.close - p0.close) / p0.close AS fwd_return
FROM v_pit_candidate_scores s
JOIN prices p0 ON s.ticker = p0.ticker AND p0.date = ?
JOIN prices ph ON s.ticker = ph.ticker AND ph.date = ?
WHERE s.as_of_date = ?
  AND s.index_name = 'niftytotalmarket'
  AND s.method = 'earlymb'
  AND s.passed_stage1 = true
  AND (s.data_fetch_failed = false OR s.data_fetch_failed IS NULL)
  AND s.raw_score > 0.0
  AND p0.close > 0 AND ph.close > 0;
`
	var rhos1D, rhosRDMRaw, rhosRDMCond, rhosBlend8020Raw, rhosBlend8020Cond []float64

	for _, dp := range pairs {
		cRows, err := db.Conn().QueryContext(ctx, candQ, dp.start, dp.exit, dp.start)
		if err != nil {
			continue
		}

		var deliv1D, rdmRaw, rdmCond, blendRaw, blendCond, fwdReturns []float64
		var sumRet float64

		for cRows.Next() {
			var d1D, rdm, vcp, ret float64
			if err := cRows.Scan(&d1D, &rdm, &vcp, &ret); err == nil {
				// Normalize 1D into [0, 25]
				frac1D := (d1D - (-0.10)) / 0.25
				if frac1D < 0 {
					frac1D = 0
				} else if frac1D > 1 {
					frac1D = 1
				}
				p1D := 25.0 * frac1D

				// Raw RDM [0, 25]
				fracRDM := rdm / 3.0
				if fracRDM < 0 {
					fracRDM = 0
				} else if fracRDM > 1 {
					fracRDM = 1
				}
				pRDMRaw := 25.0 * fracRDM

				// VCP-conditioned RDM: reward multi-week accumulation ONLY if coiling (VCP <= 0.75)
				// otherwise neutral 1.0 (8.33 pts)
				rdmC := rdm
				if vcp > 0.75 {
					rdmC = 1.0
				}
				fracRDMCond := rdmC / 3.0
				if fracRDMCond < 0 {
					fracRDMCond = 0
				} else if fracRDMCond > 1 {
					fracRDMCond = 1
				}
				pRDMCond := 25.0 * fracRDMCond

				// Blends (80/20)
				bRaw := 0.80*p1D + 0.20*pRDMRaw
				bCond := 0.80*p1D + 0.20*pRDMCond

				deliv1D = append(deliv1D, p1D)
				rdmRaw = append(rdmRaw, pRDMRaw)
				rdmCond = append(rdmCond, pRDMCond)
				blendRaw = append(blendRaw, bRaw)
				blendCond = append(blendCond, bCond)
				fwdReturns = append(fwdReturns, ret)
				sumRet += ret
			}
		}
		cRows.Close()

		n := len(fwdReturns)
		if n < 5 {
			continue
		}
		meanRet := sumRet / float64(n)
		excess := make([]float64, n)
		for i, r := range fwdReturns {
			excess[i] = r - meanRet
		}

		rhos1D = append(rhos1D, ComputeSpearmanCorrelation(deliv1D, excess))
		rhosRDMRaw = append(rhosRDMRaw, ComputeSpearmanCorrelation(rdmRaw, excess))
		rhosRDMCond = append(rhosRDMCond, ComputeSpearmanCorrelation(rdmCond, excess))
		rhosBlend8020Raw = append(rhosBlend8020Raw, ComputeSpearmanCorrelation(blendRaw, excess))
		rhosBlend8020Cond = append(rhosBlend8020Cond, ComputeSpearmanCorrelation(blendCond, excess))
	}

	t.Logf("Dates evaluated: %d", len(rhos1D))
	sumStats := func(rhos []float64, name string) {
		sum := summarizePillarRhos(rhos, 21, name, "")
		t.Logf("%-38s | Mean IC: %+.4f | StdDev: %.4f | t-stat: %+.2f | HitRate: %.1f%%",
			name, sum.MeanRho, sum.StdDevRho, sum.TStatistic, sum.PositiveHitPct)
	}
	sumStats(rhos1D, "1. 1D Delivery Delta (Baseline)")
	sumStats(rhosRDMRaw, "2. RDM_10 (Unconditioned Raw)")
	sumStats(rhosRDMCond, "3. RDM_10 (Conditioned VCP <= 0.75)")
	sumStats(rhosBlend8020Raw, "4. Blend 80/20 (1D + Raw RDM)")
	sumStats(rhosBlend8020Cond, "5. Blend 80/20 (1D + VCP-Cond RDM)")
}

func TestEvaluateRDMOutsideStage1(t *testing.T) {
	ctx := context.Background()
	db, err := Open("")
	if err != nil {
		t.Fatalf("opening DB: %v", err)
	}
	defer db.Close()

	dateQuery := `
WITH calendar_pairs AS (
    SELECT 
        d0.d::VARCHAR AS start_date,
        dh.d::VARCHAR AS exit_date
    FROM trading_days d0
    JOIN trading_days dh ON dh.seq = d0.seq + 21
)
SELECT DISTINCT strftime(s.as_of_date, '%Y-%m-%d') as dt, cp.exit_date
FROM v_pit_candidate_scores s
JOIN calendar_pairs cp ON strftime(s.as_of_date, '%Y-%m-%d') = cp.start_date
WHERE s.index_name = 'niftytotalmarket' AND s.method = 'earlymb'
ORDER BY dt ASC;
`
	rows, err := db.Conn().QueryContext(ctx, dateQuery)
	if err != nil {
		t.Fatalf("date query: %v", err)
	}
	defer rows.Close()

	type pair struct {
		start, exit string
	}
	var pairs []pair
	for rows.Next() {
		var p pair
		if err := rows.Scan(&p.start, &p.exit); err == nil {
			pairs = append(pairs, p)
		}
	}

	candQ := `
SELECT 
    s.delivery_delta,
    COALESCE(s.rdm_10, 1.0) AS rdm_10,
    s.rejection_reason,
    (ph.close - p0.close) / p0.close AS fwd_return
FROM v_pit_candidate_scores s
JOIN prices p0 ON s.ticker = p0.ticker AND p0.date = ?
JOIN prices ph ON s.ticker = ph.ticker AND ph.date = ?
WHERE s.as_of_date = ?
  AND s.index_name = 'niftytotalmarket'
  AND s.method = 'earlymb'
  AND s.passed_stage1 = false
  AND (s.data_fetch_failed = false OR s.data_fetch_failed IS NULL)
  AND p0.close > 0 AND ph.close > 0;
`

	var rhosAllFailedRDMRaw, rhosAllFailed1D, rhosNearMissRDMRaw, rhosNearMiss1D []float64

	for _, dp := range pairs {
		cRows, err := db.Conn().QueryContext(ctx, candQ, dp.start, dp.exit, dp.start)
		if err != nil {
			continue
		}

		var all1D, allRDM, allFwd []float64
		var nm1D, nmRDM, nmFwd []float64
		var allRetSum, nmRetSum float64

		for cRows.Next() {
			var d1D, rdm float64
			var reason string
			var ret float64
			if err := cRows.Scan(&d1D, &rdm, &reason, &ret); err == nil {
				all1D = append(all1D, d1D)
				allRDM = append(allRDM, rdm)
				allFwd = append(allFwd, ret)
				allRetSum += ret

				// Near-miss filter: fundamental or proximity gating (not in structural downtrend)
				isNearMiss := strings.Contains(reason, "ROCE") || 
					strings.Contains(reason, "52W") || 
					strings.Contains(reason, "High") || 
					strings.Contains(reason, "Proximity") ||
					strings.Contains(reason, "Debt")
				if isNearMiss {
					nm1D = append(nm1D, d1D)
					nmRDM = append(nmRDM, rdm)
					nmFwd = append(nmFwd, ret)
					nmRetSum += ret
				}
			}
		}
		cRows.Close()

		if len(allFwd) >= 10 {
			mean := allRetSum / float64(len(allFwd))
			excess := make([]float64, len(allFwd))
			for i, r := range allFwd {
				excess[i] = r - mean
			}
			rhosAllFailed1D = append(rhosAllFailed1D, ComputeSpearmanCorrelation(all1D, excess))
			rhosAllFailedRDMRaw = append(rhosAllFailedRDMRaw, ComputeSpearmanCorrelation(allRDM, excess))
		}

		if len(nmFwd) >= 5 {
			mean := nmRetSum / float64(len(nmFwd))
			excess := make([]float64, len(nmFwd))
			for i, r := range nmFwd {
				excess[i] = r - mean
			}
			rhosNearMiss1D = append(rhosNearMiss1D, ComputeSpearmanCorrelation(nm1D, excess))
			rhosNearMissRDMRaw = append(rhosNearMissRDMRaw, ComputeSpearmanCorrelation(nmRDM, excess))
		}
	}

	sumStats := func(rhos []float64, name string) {
		sum := summarizePillarRhos(rhos, 21, name, "")
		t.Logf("%-38s | Dates: %2d | Mean IC: %+.4f | StdDev: %.4f | t-stat: %+.2f | HitRate: %.1f%%",
			name, sum.DatesEvaluated, sum.MeanRho, sum.StdDevRho, sum.TStatistic, sum.PositiveHitPct)
	}
	t.Logf("\n--- FACTOR PREDICTABILITY OUTSIDE STAGE-1 (NON-SURVIVORS) ---")
	sumStats(rhosAllFailed1D, "All Rejects: 1D Delivery Delta")
	sumStats(rhosAllFailedRDMRaw, "All Rejects: RDM_10 Raw")
	sumStats(rhosNearMiss1D, "Near-Miss Rejects: 1D Delivery Delta")
	sumStats(rhosNearMissRDMRaw, "Near-Miss Rejects: RDM_10 Raw")
}

func TestDeliveryDeltaPercentiles(t *testing.T) {
	ctx := context.Background()
	db, err := Open("")
	if err != nil {
		t.Fatalf("opening DB: %v", err)
	}
	defer db.Close()

	q := `
SELECT 
    COUNT(*) as count,
    ROUND(PERCENTILE_CONT(0.50) WITHIN GROUP (ORDER BY delivery_delta), 4) as p50,
    ROUND(PERCENTILE_CONT(0.75) WITHIN GROUP (ORDER BY delivery_delta), 4) as p75,
    ROUND(PERCENTILE_CONT(0.85) WITHIN GROUP (ORDER BY delivery_delta), 4) as p85,
    ROUND(PERCENTILE_CONT(0.90) WITHIN GROUP (ORDER BY delivery_delta), 4) as p90,
    ROUND(PERCENTILE_CONT(0.95) WITHIN GROUP (ORDER BY delivery_delta), 4) as p95
FROM pit_candidate_scores
WHERE passed_stage1 = false AND (data_fetch_failed = false OR data_fetch_failed IS NULL);
`
	var cnt int
	var p50, p75, p85, p90, p95 float64
	_ = db.Conn().QueryRowContext(ctx, q).Scan(&cnt, &p50, &p75, &p85, &p90, &p95)
	t.Logf("All Rejects (N=%d): P50=%.4f (%.2f%%), P75=%.4f (%.2f%%), P85=%.4f (%.2f%%), P90=%.4f (%.2f%%), P95=%.4f (%.2f%%)",
		cnt, p50, p50*100, p75, p75*100, p85, p85*100, p90, p90*100, p95, p95*100)

	qNM := `
SELECT 
    COUNT(*) as count,
    ROUND(PERCENTILE_CONT(0.50) WITHIN GROUP (ORDER BY delivery_delta), 4) as p50,
    ROUND(PERCENTILE_CONT(0.75) WITHIN GROUP (ORDER BY delivery_delta), 4) as p75,
    ROUND(PERCENTILE_CONT(0.85) WITHIN GROUP (ORDER BY delivery_delta), 4) as p85,
    ROUND(PERCENTILE_CONT(0.90) WITHIN GROUP (ORDER BY delivery_delta), 4) as p90,
    ROUND(PERCENTILE_CONT(0.95) WITHIN GROUP (ORDER BY delivery_delta), 4) as p95
FROM pit_candidate_scores
WHERE passed_stage1 = false AND composite_rs >= 0.0 AND (data_fetch_failed = false OR data_fetch_failed IS NULL);
`
	_ = db.Conn().QueryRowContext(ctx, qNM).Scan(&cnt, &p50, &p75, &p85, &p90, &p95)
	t.Logf("Near-Miss RS>=0 (N=%d): P50=%.4f (%.2f%%), P75=%.4f (%.2f%%), P85=%.4f (%.2f%%), P90=%.4f (%.2f%%), P95=%.4f (%.2f%%)",
		cnt, p50, p50*100, p75, p75*100, p85, p85*100, p90, p90*100, p95, p95*100)

	qTest := `
SELECT 
    ticker,
    sector,
    ROUND(delivery_delta * 100.0, 1) as deliv_pct,
    ROUND(composite_rs * 100.0, 1) as rs_pct,
    ROUND(vcp_ratio, 2) as vcp,
    rejection_reason
FROM pit_candidate_scores
WHERE as_of_date = '2026-11-09'
  AND index_name = 'niftytotalmarket'
  AND method = 'earlymb'
  AND passed_stage1 = false
  AND (data_fetch_failed = false OR data_fetch_failed IS NULL)
  AND (delivery_delta >= 0.06 OR (delivery_delta >= 0.04 AND vcp_ratio <= 0.85))
  AND composite_rs >= 0.0
ORDER BY delivery_delta DESC;
`
	rows, err := db.Conn().QueryContext(ctx, qTest)
	if err == nil {
		defer rows.Close()
		t.Logf("\n--- RADAR CANDIDATES ON 2026-11-09 UNDER DUAL TRIGGER ---")
		for rows.Next() {
			var ticker, sec, reason string
			var deliv, rs, vcp float64
			if err := rows.Scan(&ticker, &sec, &deliv, &rs, &vcp, &reason); err == nil {
				t.Logf("%-15s | %-12s | Deliv: %+5.1f%% | RS: %+5.1f%% | VCP: %4.2f | Reason: %s",
					ticker, sec, deliv, rs, vcp, reason)
			}
		}
	}
}

func TestRadarTierStratification(t *testing.T) {
	ctx := context.Background()
	db, err := Open("")
	if err != nil {
		t.Fatalf("opening DB: %v", err)
	}
	defer db.Close()

	q := `
WITH calendar_pairs AS (
    SELECT 
        d0.d::VARCHAR AS start_date,
        dh.d::VARCHAR AS exit_date
    FROM trading_days d0
    JOIN trading_days dh ON dh.seq = d0.seq + 21
),
radar_candidates AS (
    SELECT 
        s.as_of_date,
        s.ticker,
        s.delivery_delta,
        s.vcp_ratio,
        CASE 
            WHEN s.delivery_delta >= 0.08 THEN '1. SPRING-P95'
            WHEN s.delivery_delta >= 0.06 THEN '2. COIL-P90'
            WHEN s.vcp_ratio <= 0.85 AND s.delivery_delta >= 0.04 THEN '3. BASE-P80'
            ELSE 'OTHER'
        END AS tier,
        (ph.close - p0.close) / p0.close AS fwd_21d,
        AVG((ph.close - p0.close) / p0.close) OVER (PARTITION BY cp.start_date) AS mean_fwd_21d
    FROM v_pit_candidate_scores s
    JOIN calendar_pairs cp ON strftime(s.as_of_date, '%Y-%m-%d') = cp.start_date
    JOIN prices p0 ON s.ticker = p0.ticker AND p0.date = cp.start_date
    JOIN prices ph ON s.ticker = ph.ticker AND ph.date = cp.exit_date
    WHERE s.index_name = 'niftytotalmarket'
      AND s.method = 'earlymb'
      AND s.passed_stage1 = false
      AND (s.data_fetch_failed = false OR s.data_fetch_failed IS NULL)
      AND s.composite_rs >= 0.0
      AND p0.close > 0 AND ph.close > 0
)
SELECT 
    tier,
    COUNT(*) as n,
    ROUND(AVG(fwd_21d) * 100.0, 2) as avg_ret,
    ROUND(AVG(fwd_21d - mean_fwd_21d) * 100.0, 2) as avg_excess,
    ROUND(COUNT(CASE WHEN fwd_21d > mean_fwd_21d THEN 1 END) * 100.0 / COUNT(*), 1) as win_rate
FROM radar_candidates
WHERE tier != 'OTHER'
GROUP BY tier
ORDER BY tier;
`
	rows, err := db.Conn().QueryContext(ctx, q)
	if err != nil {
		t.Fatalf("querying tier stratification: %v", err)
	}
	defer rows.Close()

	t.Logf("\n--- HISTORICAL FORWARD PERFORMANCE BY RADAR TIER (T+21 Excess Return vs NiftyTotalMarket) ---")
	t.Logf("%-15s | %-6s | %-10s | %-11s | %-8s", "Tier", "Count", "Mean Ret", "Mean Excess", "Win Rate")
	t.Logf("-------------------------------------------------------------")
	for rows.Next() {
		var tier string
		var n int
		var avgRet, avgExcess, winRate float64
		if err := rows.Scan(&tier, &n, &avgRet, &avgExcess, &winRate); err == nil {
			t.Logf("%-15s | %6d | %+9.2f%% | %+10.2f%% | %7.1f%%",
				tier, n, avgRet, avgExcess, winRate)
		}
	}

	// 1. Test PEAD overlap alpha within Radar
	qPEADAlpha := `
WITH calendar_pairs AS (
    SELECT 
        d0.d::VARCHAR AS start_date,
        dh.d::VARCHAR AS exit_date
    FROM trading_days d0
    JOIN trading_days dh ON dh.seq = d0.seq + 21
),
radar_entries AS (
    SELECT 
        s.as_of_date,
        s.ticker,
        CASE WHEN pe.ticker IS NOT NULL THEN 'TIER·PEAD' ELSE 'TIER·PLAIN' END AS pead_status,
        (ph.close - p0.close) / p0.close AS fwd_21d,
        AVG((ph.close - p0.close) / p0.close) OVER (PARTITION BY cp.start_date) AS mean_fwd_21d
    FROM v_pit_candidate_scores s
    JOIN calendar_pairs cp ON strftime(s.as_of_date, '%Y-%m-%d') = cp.start_date
    JOIN prices p0 ON s.ticker = p0.ticker AND p0.date = cp.start_date
    JOIN prices ph ON s.ticker = ph.ticker AND ph.date = cp.exit_date
    LEFT JOIN pead_episodes pe ON s.ticker = pe.ticker 
        AND pe.entry_date <= s.as_of_date 
        AND pe.status = 'TRACKING'
    WHERE s.index_name = 'niftytotalmarket'
      AND s.method = 'earlymb'
      AND s.passed_stage1 = false
      AND (s.data_fetch_failed = false OR s.data_fetch_failed IS NULL)
      AND (s.delivery_delta >= 0.06 OR (s.delivery_delta >= 0.04 AND s.vcp_ratio <= 0.85))
      AND s.composite_rs >= 0.0
      AND p0.close > 0 AND ph.close > 0
)
SELECT 
    pead_status,
    COUNT(*) as n,
    ROUND(AVG(fwd_21d) * 100.0, 2) as avg_ret,
    ROUND(AVG(fwd_21d - mean_fwd_21d) * 100.0, 2) as avg_excess,
    ROUND(COUNT(CASE WHEN fwd_21d > mean_fwd_21d THEN 1 END) * 100.0 / COUNT(*), 1) as win_rate
FROM radar_entries
GROUP BY pead_status;
`
	pRows, err := db.Conn().QueryContext(ctx, qPEADAlpha)
	if err == nil {
		defer pRows.Close()
		t.Logf("\n--- DUAL-CATALYST VALIDATION: RADAR ALONE vs RADAR·PEAD (T+21 Excess Return) ---")
		t.Logf("%-15s | %-6s | %-10s | %-11s | %-8s", "Category", "Count", "Mean Ret", "Mean Excess", "Win Rate")
		t.Logf("-------------------------------------------------------------")
		for pRows.Next() {
			var cat string
			var n int
			var avgRet, avgExcess, winRate float64
			if err := pRows.Scan(&cat, &n, &avgRet, &avgExcess, &winRate); err == nil {
				t.Logf("%-15s | %6d | %+9.2f%% | %+10.2f%% | %7.1f%%",
					cat, n, avgRet, avgExcess, winRate)
			}
		}
	}

	// 2. Test BASE-P80 persistence: Day 1 vs Day 3+
	qBasePersistence := `
WITH calendar_pairs AS (
    SELECT 
        d0.d::VARCHAR AS start_date,
        dh.d::VARCHAR AS exit_date
    FROM trading_days d0
    JOIN trading_days dh ON dh.seq = d0.seq + 21
),
prior_streak AS (
    SELECT 
        ticker,
        as_of_date,
        COUNT(*) OVER (
            PARTITION BY ticker 
            ORDER BY as_of_date 
            ROWS BETWEEN 4 PRECEDING AND CURRENT ROW
        ) as streak_count
    FROM v_pit_candidate_scores
    WHERE (delivery_delta >= 0.06 OR (delivery_delta >= 0.04 AND vcp_ratio <= 0.85))
      AND composite_rs >= 0.0
      AND passed_stage1 = false
),
base_entries AS (
    SELECT 
        s.as_of_date,
        s.ticker,
        CASE WHEN ps.streak_count >= 3 THEN 'BASE-P80 (Streak >= 3d)' ELSE 'BASE-P80 (Day 1-2 Transient)' END AS persistence,
        (ph.close - p0.close) / p0.close AS fwd_21d,
        AVG((ph.close - p0.close) / p0.close) OVER (PARTITION BY cp.start_date) AS mean_fwd_21d
    FROM v_pit_candidate_scores s
    JOIN calendar_pairs cp ON strftime(s.as_of_date, '%Y-%m-%d') = cp.start_date
    JOIN prices p0 ON s.ticker = p0.ticker AND p0.date = cp.start_date
    JOIN prices ph ON s.ticker = ph.ticker AND ph.date = cp.exit_date
    LEFT JOIN prior_streak ps ON s.ticker = ps.ticker AND s.as_of_date = ps.as_of_date
    WHERE s.index_name = 'niftytotalmarket'
      AND s.method = 'earlymb'
      AND s.passed_stage1 = false
      AND (s.data_fetch_failed = false OR s.data_fetch_failed IS NULL)
      AND s.delivery_delta < 0.06 AND s.delivery_delta >= 0.04 AND s.vcp_ratio <= 0.85
      AND s.composite_rs >= 0.0
      AND p0.close > 0 AND ph.close > 0
)
SELECT 
    persistence,
    COUNT(*) as n,
    ROUND(AVG(fwd_21d) * 100.0, 2) as avg_ret,
    ROUND(AVG(fwd_21d - mean_fwd_21d) * 100.0, 2) as avg_excess,
    ROUND(COUNT(CASE WHEN fwd_21d > mean_fwd_21d THEN 1 END) * 100.0 / COUNT(*), 1) as win_rate
FROM base_entries
GROUP BY persistence;
`
	bRows, err := db.Conn().QueryContext(ctx, qBasePersistence)
	if err == nil {
		defer bRows.Close()
		t.Logf("\n--- BASE-P80 PERSISTENCE FILTER: TRANSIENT (1-2d) vs PERSISTENT (3d+) ---")
		t.Logf("%-30s | %-6s | %-10s | %-11s | %-8s", "Persistence", "Count", "Mean Ret", "Mean Excess", "Win Rate")
		t.Logf("---------------------------------------------------------------------------------")
		for bRows.Next() {
			var pers string
			var n int
			var avgRet, avgExcess, winRate float64
			if err := bRows.Scan(&pers, &n, &avgRet, &avgExcess, &winRate); err == nil {
				t.Logf("%-30s | %6d | %+9.2f%% | %+10.2f%% | %7.1f%%",
					pers, n, avgRet, avgExcess, winRate)
			}
		}
	}

	// 3. Test Gap-Tolerant Streak Calculation on 2026-11-09
	qStreakTest := `
SELECT s.ticker, t.seq, s.as_of_date::VARCHAR
FROM v_pit_candidate_scores s
JOIN trading_days t ON s.as_of_date = t.d
WHERE s.index_name = 'niftytotalmarket' AND s.method = 'earlymb'
  AND s.passed_stage1 = false
  AND (s.delivery_delta >= 0.06 OR (s.delivery_delta >= 0.04 AND s.vcp_ratio <= 0.85))
  AND s.composite_rs >= 0.0
  AND (s.data_fetch_failed = false OR s.data_fetch_failed IS NULL)
  AND s.as_of_date <= '2026-11-09'
ORDER BY s.ticker, t.seq DESC;
`
	sRows, err := db.Conn().QueryContext(ctx, qStreakTest)
	if err == nil {
		defer sRows.Close()
		tickerSeqs := make(map[string][]int)
		for sRows.Next() {
			var ticker, dt string
			var seq int
			if err := sRows.Scan(&ticker, &seq, &dt); err == nil {
				tickerSeqs[ticker] = append(tickerSeqs[ticker], seq)
			}
		}

		t.Logf("\n--- GAP-TOLERANT ACTIVE RADAR STREAKS ON 2026-11-09 ---")
		for ticker, seqs := range tickerSeqs {
			if len(seqs) == 0 {
				continue
			}
			streak := 1
			curr := seqs[0]
			for _, s := range seqs[1:] {
				if curr-s <= 2 {
					streak++
					curr = s
				} else {
					break
				}
			}
			if streak >= 2 || strings.Contains(ticker, "SMLMAH") || strings.Contains(ticker, "BBOX") {
				t.Logf("%-15s | Total Sightings: %2d | Active Gap-Tolerant Streak: %2d days",
					ticker, len(seqs), streak)
			}
		}
	}
}

func TestStationaryBlockBootstrap_FDR_OLS(t *testing.T) {
	// 1. Stationary block bootstrap determinism and positive signal detection
	series := []float64{0.10, 0.12, 0.08, 0.11, 0.09, 0.13, 0.07, 0.10, 0.12, 0.11, 0.09, 0.10}
	bt1, lo1, hi1, p1 := ComputeStationaryBlockBootstrap(series, 3, 1000, 42)
	bt2, lo2, hi2, p2 := ComputeStationaryBlockBootstrap(series, 3, 1000, 42)
	if bt1 != bt2 || lo1 != lo2 || hi1 != hi2 || p1 != p2 {
		t.Fatalf("expected deterministic bootstrap output for identical seed")
	}
	if bt1 <= 2.0 || lo1 <= 0 || p1 >= 0.05 {
		t.Errorf("expected strong positive signal in bootstrap, got bootT=%.2f CI=[%.4f,%.4f] p=%.4f", bt1, lo1, hi1, p1)
	}

	// 2. BH FDR step-up monotonicity
	q := ComputeBenjaminiHochbergFDR([]float64{0.001, 0.04, 0.50})
	if len(q) != 3 || q[0] > 0.004 || q[1] > 0.07 || q[2] != 0.50 {
		t.Errorf("unexpected BH FDR q-values: %v", q)
	}

	// 3. Median bootstrap CI bounds
	medLo, medHi := BootstrapMedianCI([]float64{1, 2, 3, 4, 5, 6, 7}, 500, 42)
	if medLo > 4.0 || medHi < 4.0 {
		t.Errorf("expected median CI to bracket 4.0, got [%.2f, %.2f]", medLo, medHi)
	}

	// 4. 5-factor OLS solver sanity check
	var feats [5][]float64
	target := make([]float64, 20)
	for i := 0; i < 20; i++ {
		x0 := float64(i)
		x1 := float64((i * 3) % 7)
		x2 := float64((i * 5) % 11)
		x3 := float64((i * 7) % 13)
		x4 := float64((i * 2) % 5)
		feats[0] = append(feats[0], x0)
		feats[1] = append(feats[1], x1)
		feats[2] = append(feats[2], x2)
		feats[3] = append(feats[3], x3)
		feats[4] = append(feats[4], x4)
		target[i] = 2.0*x0 - 1.0*x1 + 0.5*x2
	}
	b, ok := fitOLS5(feats, target)
	if !ok {
		t.Fatalf("expected fitOLS5 to succeed")
	}
	if b[0] <= 0 || b[1] >= 0 || b[2] <= 0 {
		t.Errorf("unexpected OLS signs: %v", b)
	}
}

func TestComputeRVOLShadowAblation(t *testing.T) {
	db := setupPaperLedgerTestDB(t)
	ctx := context.Background()
	sqlDB := db.db

	// Seed 2 trading days (start + exit, horizon=1)
	if _, err := sqlDB.ExecContext(ctx, `
		INSERT INTO trading_days (seq, d) VALUES (1, '2026-11-20'), (2, '2026-11-21');
		INSERT INTO pit_runs (as_of_date, index_name, method, regime_multiplier, total_constituents, stage1_survivors, selected_count, hurdle_raw_pts, created_at)
		VALUES ('2026-11-20', 'niftytotalmarket', 'earlymb', 0.80, 100, 16, 1, 30.0, CURRENT_TIMESTAMP);
	`); err != nil {
		t.Fatalf("seed trading_days/pit_runs: %v", err)
	}

	for i := 1; i <= 16; i++ {
		tk := fmt.Sprintf("NSE:STK%02d", i)
		score := float64(10 + i*2)
		rvolZ := 0.2
		ret := 0.01 * float64(i)
		if i > 12 {
			// Exhaustion spike candidates (Z > 0.5) with negative returns
			rvolZ = 1.8
			ret = -0.05
		}
		if _, err := sqlDB.ExecContext(ctx, `INSERT INTO prices (ticker, date, close) VALUES (?, '2026-11-20', 100.0), (?, '2026-11-21', ?)`, tk, tk, 100.0*(1.0+ret)); err != nil {
			t.Fatalf("insert price %s: %v", tk, err)
		}
		if _, err := sqlDB.ExecContext(ctx, `
			INSERT INTO pit_candidate_scores (as_of_date, index_name, method, ticker, sector, passed_stage1, raw_score, smoothed_score, effective_score, rvol_z_score)
			VALUES ('2026-11-20', 'niftytotalmarket', 'earlymb', ?, 'Industrials', true, ?, ?, ?, ?)
		`, tk, score, score, score, rvolZ); err != nil {
			t.Fatalf("insert cand %s: %v", tk, err)
		}
	}

	rep, err := db.ComputeRVOLShadowAblation(ctx, "niftytotalmarket", "earlymb", 1)
	if err != nil {
		t.Fatalf("ComputeRVOLShadowAblation failed: %v", err)
	}
	if rep == nil || rep.DatesEvaluated != 1 {
		t.Fatalf("expected 1 evaluated date, got %+v", rep)
	}
	if rep.VetoedIC <= rep.BaselineIC || rep.AvgRetVetoedPct <= rep.AvgRetAllPct {
		t.Errorf("expected RVOL Z<=0.50 exhaustion veto to improve IC and AvgRet, got %+v", rep)
	}
}
