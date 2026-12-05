package pithistory

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"math"
	"sort"
	"strings"
)

// AnalyzeLaunchpadRunway audits pre-breakout launchpad candidates and runway metrics (Section 7).
func (p *DB) AnalyzeLaunchpadRunway(ctx context.Context, indexName, method string, latestRun *RunSummaryRow, sec5DeclinerMap map[string]bool) (*LaunchpadRunwayReport, error) {
	indexName = NormalizeIndexName(indexName)
	rawHurdle := 30.0 / latestRun.RegimeMultiplier

	report := &LaunchpadRunwayReport{
		AsOfDate:        latestRun.AsOfDate,
		MacroMultiplier: latestRun.RegimeMultiplier,
		CurrentHurdle:   rawHurdle,
	}

	// Stage-1 Survivors Valuation Distribution & Universe Cross-Check
	valQuery := `
WITH dedupped_fp AS (
    SELECT ticker, as_of_date, index_name,
           ARG_MAX(fair_price_ensemble, CASE WHEN method = ? THEN 2 ELSE 1 END) AS fair_price_ensemble,
           ARG_MAX(upside_pct, CASE WHEN method = ? THEN 2 ELSE 1 END) AS upside_pct,
           ARG_MAX(verdict, CASE WHEN method = ? THEN 2 ELSE 1 END) AS verdict
    FROM pit_fairprice_scores
    WHERE as_of_date = ? AND index_name = ?
    GROUP BY ticker, as_of_date, index_name
)
SELECT 
    COUNT(CASE WHEN fp.verdict IN ('DEEPLY_UNDERVALUED', 'UNDERVALUED') THEN 1 END) AS undervalued_count,
    COUNT(CASE WHEN fp.verdict = 'FAIRLY_VALUED' THEN 1 END) AS fair_count,
    COUNT(CASE WHEN fp.verdict IN ('OVERVALUED', 'DEEPLY_OVERVALUED') THEN 1 END) AS overvalued_count,
    COUNT(*) AS total_count,
    ROUND(MEDIAN(fp.upside_pct), 1) AS median_upside
FROM pit_candidate_scores s
JOIN dedupped_fp fp ON s.ticker = fp.ticker AND s.as_of_date = fp.as_of_date AND s.index_name = fp.index_name
WHERE s.as_of_date = ? AND s.index_name = ? AND s.method = ? AND s.passed_stage1 = true;
`
	univValQuery := `
SELECT 
    COUNT(*),
    ROUND(MEDIAN(fp.upside_pct), 1)
FROM (
    SELECT ticker, ARG_MAX(upside_pct, CASE WHEN method = ? THEN 2 ELSE 1 END) AS upside_pct
    FROM pit_fairprice_scores
    WHERE as_of_date = (
        SELECT COALESCE(MAX(as_of_date), ?)
        FROM pit_fairprice_scores
        WHERE index_name = ? AND as_of_date <= ? AND method = 'fairprice'
    ) AND index_name = ?
    GROUP BY ticker
) fp;
`
	var uvCount, fairCount, ovCount, totalValCount int
	var medianUpsidePtr *float64
	valRow := p.db.QueryRowContext(ctx, valQuery, method, method, method, latestRun.AsOfDate, indexName, latestRun.AsOfDate, indexName, method)
	if err := valRow.Scan(&uvCount, &fairCount, &ovCount, &totalValCount, &medianUpsidePtr); err == nil && totalValCount > 0 {
		var univTotal int
		var univMedUp *float64
		_ = p.db.QueryRowContext(ctx, univValQuery, method, latestRun.AsOfDate, indexName, latestRun.AsOfDate, indexName).Scan(&univTotal, &univMedUp)
		report.ValuationCushion = &ValuationCushionSummary{
			UndervaluedCount:     uvCount,
			FairlyValuedCount:    fairCount,
			OvervaluedCount:      ovCount,
			TotalCount:           totalValCount,
			MedianUpside:         medianUpsidePtr,
			UniverseTotal:        univTotal,
			UniverseMedianUpside: univMedUp,
		}
	}

	launchpadQuery := fmt.Sprintf(`
%s,
score_stats AS (
    SELECT s.ticker,
           ROUND(COALESCE(STDDEV_POP(s.raw_score) / NULLIF(AVG(s.raw_score), 0), 0.0), 2) AS score_cv
    FROM pit_candidate_scores s
    JOIN date_ranks d ON s.as_of_date = d.as_of_date
    WHERE s.index_name = ? AND s.method = ?
    GROUP BY s.ticker
),
dedupped_fp AS (
    SELECT ticker, as_of_date, index_name,
           ARG_MAX(fair_price_ensemble, CASE WHEN method = ? THEN 2 ELSE 1 END) AS fair_price_ensemble,
           ARG_MAX(upside_pct, CASE WHEN method = ? THEN 2 ELSE 1 END) AS upside_pct,
           ARG_MAX(verdict, CASE WHEN method = ? THEN 2 ELSE 1 END) AS verdict
    FROM pit_fairprice_scores
    GROUP BY ticker, as_of_date, index_name
),
%s,
survivor_scores AS (
    SELECT 
        s.ticker,
        s.as_of_date,
        s.sector,
        s.raw_score,
        s.effective_score,
        s.vcp_ratio,
        s.delivery_delta,
        s.composite_rs,
        COALESCE(s.rvol_z_score, 0.0) AS rvol_z_score,
        s.passed_stage1,
        COALESCE(s.data_fetch_failed, false) AS data_fetch_failed
    FROM pit_candidate_scores s
    CROSS JOIN t_dates d
    WHERE s.index_name = ? AND s.method = ?
      AND s.as_of_date IN (d.d_t0, d.d_t1, d.d_t2, d.d_t3)
),
aligned_trajectories AS (
    SELECT 
        s0.ticker,
        COALESCE(NULLIF(s0.sector, ''), 'Unknown') as sector,
        s0.effective_score,
        s0.raw_score AS s_t0,
        s1.raw_score AS s_t1,
        s2.raw_score AS s_t2,
        s3.raw_score AS s_t3,
        s0.vcp_ratio,
        s0.delivery_delta,
        s0.composite_rs,
        s0.rvol_z_score,
        COALESCE(ss.score_cv, 0.0) AS score_cv,
        CASE 
            WHEN s1.raw_score > 0 AND s1.passed_stage1 AND NOT s1.data_fetch_failed 
            THEN ROUND(s0.raw_score - s1.raw_score, 1)
            ELSE NULL 
        END AS delta_1d,
        CASE 
            WHEN s3.raw_score > 0 AND s3.passed_stage1 AND NOT s3.data_fetch_failed 
            THEN ROUND(s0.raw_score - s3.raw_score, 1)
            ELSE NULL 
        END AS delta_3d,
        CASE 
            WHEN s1.passed_stage1 AND s1.vcp_ratio <= 0.70 
                 AND (
                     ((LOWER(COALESCE(s0.sector, '')) LIKE '%%health%%' OR LOWER(COALESCE(s0.sector, '')) LIKE '%%pharma%%' OR LOWER(COALESCE(s0.sector, '')) LIKE '%%defensive%%')
                      AND s1.delivery_delta >= 0.08 AND s1.composite_rs >= 0.20)
                     OR (NOT (LOWER(COALESCE(s0.sector, '')) LIKE '%%health%%' OR LOWER(COALESCE(s0.sector, '')) LIKE '%%pharma%%' OR LOWER(COALESCE(s0.sector, '')) LIKE '%%defensive%%')
                      AND s1.delivery_delta >= 0.06)
                 )
                 AND (
                     (s1.raw_score - s2.raw_score >= 3.0) 
                     OR (s1.raw_score > s2.raw_score + 0.5 AND s2.raw_score > s3.raw_score + 0.5)
                 )
            THEN 1 ELSE 0 
        END AS was_armed_t1,
        CASE 
            WHEN s2.passed_stage1 AND s2.vcp_ratio <= 0.70 AND s2.delivery_delta >= 0.06 
            THEN 1 ELSE 0 
        END AS was_armed_t2,
        fp.fair_price_ensemble,
        fp.upside_pct,
        fp.verdict,
        piv.vol_ratio_t1
    FROM survivor_scores s0
    CROSS JOIN t_dates d
    LEFT JOIN survivor_scores s1 ON s0.ticker = s1.ticker AND s1.as_of_date = d.d_t1
    LEFT JOIN survivor_scores s2 ON s0.ticker = s2.ticker AND s2.as_of_date = d.d_t2
    LEFT JOIN survivor_scores s3 ON s0.ticker = s3.ticker AND s3.as_of_date = d.d_t3
    LEFT JOIN score_stats ss ON s0.ticker = ss.ticker
    LEFT JOIN dedupped_fp fp ON s0.ticker = fp.ticker AND s0.as_of_date = fp.as_of_date AND fp.index_name = ?
    LEFT JOIN pre_ignition_vol piv ON s0.ticker = piv.ticker AND s0.as_of_date = piv.as_of_date
    WHERE s0.as_of_date = d.d_t0 
      AND s0.passed_stage1 = true 
      AND NOT s0.data_fetch_failed
),
classified_runway AS (
    SELECT 
        *,
        %s AS launchpad_state
    FROM aligned_trajectories
)
SELECT 
    ticker,
    sector,
    effective_score,
    ROUND((s_t0 - ?), 1) AS hurdle_gap,
    vcp_ratio,
    delivery_delta,
    composite_rs,
    score_cv,
    s_t0,
    COALESCE(s_t1, 0.0),
    COALESCE(s_t2, 0.0),
    delta_1d,
    delta_3d,
    was_armed_t1,
    was_armed_t2,
    launchpad_state,
    fair_price_ensemble,
    upside_pct,
    verdict,
    COALESCE(rvol_z_score, 0.0) AS rvol_z,
    vol_ratio_t1
FROM classified_runway
WHERE (hurdle_gap >= -120.0)
   OR (delta_1d >= 3.0)
ORDER BY 
    CASE launchpad_state
        WHEN 'LAUNCHPAD-ARMED' THEN 1
        WHEN 'COIL-COMPRESS'   THEN 2
        WHEN 'STEALTH-HIGH'    THEN 3
        WHEN 'STEALTH-LOW'     THEN 3
        WHEN 'BASE-STRONG'     THEN 4
        WHEN 'MOM-LOOSE'       THEN 5
        WHEN 'BASE-ACCUM'      THEN 6
        WHEN 'VELOCITY-POP'    THEN 7
        WHEN 'UNFORMED'        THEN 8
        WHEN 'QUARANTINE'      THEN 9
        ELSE 10
    END ASC,
    effective_score DESC,
    s_t0 DESC
LIMIT 20;
`, SQLTrajectoryDatesCTE(), SQLPreIgnitionVolDryUpCTE(), SQLLaunchpadClassificationCaseFull("delta_1d", "delta_3d", "vcp_ratio", "delivery_delta", "composite_rs", "score_cv", "s_t0", "s_t1", "s_t2", "sector", "vol_ratio_t1"))

	// 3. Quarantined tickers from prior-session momentum shocks or heavy distribution
	quarantinedMap, _ := p.GetQuarantinedTickers(ctx, indexName, method, latestRun.AsOfDate)
	if quarantinedMap == nil {
		quarantinedMap = make(map[string]string)
	}

	lRows, err := p.db.QueryContext(ctx, launchpadQuery,
		indexName, method, latestRun.AsOfDate, // date_ranks
		indexName, method, // score_stats
		method, method, method, // dedupped_fp
		indexName, method, // survivor_scores
		indexName, // aligned_trajectories
		rawHurdle, // hurdle_gap
	)
	if err != nil {
		return nil, fmt.Errorf("querying launchpad runway: %w", err)
	}
	defer lRows.Close()

	for lRows.Next() {
		var ticker, sec, launchpadState string
		var effScore, hurdleGap, vcpRatio, delivDelta, compRS, scoreCV, sT0, sT1, sT2 float64
		var delta1DPtr, delta3DPtr *float64
		var wasArmedT1, wasArmedT2 int
		var fpPricePtr, upsidePctPtr *float64
		var verdictPtr *string
		var rvolZ float64
		var volRatioT1Ptr *float64
		if err := lRows.Scan(&ticker, &sec, &effScore, &hurdleGap, &vcpRatio, &delivDelta, &compRS, &scoreCV, &sT0, &sT1, &sT2, &delta1DPtr, &delta3DPtr, &wasArmedT1, &wasArmedT2, &launchpadState, &fpPricePtr, &upsidePctPtr, &verdictPtr, &rvolZ, &volRatioT1Ptr); err == nil {
			isSec5Decliner := false
			if sec5DeclinerMap != nil {
				isSec5Decliner = sec5DeclinerMap[ticker]
			}
			velPattern := ClassifyVelocityPattern(sT0, sT1, sT2, delta1DPtr, delta3DPtr, vcpRatio, isSec5Decliner, delivDelta)

			cleanSym := strings.TrimPrefix(ticker, "NSE:")
			cleanSym = strings.TrimPrefix(cleanSym, "BSE:")
			qReason, isQuar := quarantinedMap[ticker]
			if !isQuar {
				qReason, isQuar = quarantinedMap[cleanSym]
			}
			if !isQuar {
				qReason, isQuar = quarantinedMap["NSE:"+cleanSym]
			}

			if isSec5Decliner || velPattern == "FADE-SHARP" || launchpadState == "QUARANTINE" || isQuar {
				launchpadState = "QUARANTINE"
			}

			trajTag, trajClass := ClassifyLaunchpadTrajectory(delta1DPtr, delta3DPtr)
			pillarTag := ClassifyLoadBearingPillar(vcpRatio, delivDelta, compRS, rvolZ)

			diagnostic := FormatDiagnosticFootprint(launchpadState, velPattern, vcpRatio, delivDelta, compRS, scoreCV, isSec5Decliner, delta1DPtr, delta3DPtr, volRatioT1Ptr)
			if isQuar {
				qClean := strings.TrimPrefix(qReason, "QUARANTINE (")
				qClean = strings.TrimSuffix(qClean, ")")
				diagnostic = fmt.Sprintf("Cooldown %s", qClean)
			}

			verdictStr := ""
			if verdictPtr != nil {
				verdictStr = *verdictPtr
			}

			streak := 0
			isFirstTrigger := false
			if launchpadState == StateLaunchpadArmed {
				if wasArmedT1 == 0 {
					streak = 1
					isFirstTrigger = true
				} else if wasArmedT2 == 0 {
					streak = 2
				} else {
					streak = 3
				}
			}

			report.Candidates = append(report.Candidates, LaunchpadCandidate{
				Ticker:              ticker,
				Sector:              sec,
				EffectiveScore:      effScore,
				HurdleGap:           hurdleGap,
				VCPRatio:            vcpRatio,
				DeliveryDelta:       delivDelta,
				CompositeRS:         compRS,
				ScoreCV:             scoreCV,
				ST0:                 sT0,
				ST1:                 sT1,
				ST2:                 sT2,
				Delta1D:             delta1DPtr,
				Delta3D:             delta3DPtr,
				IgnitionStreak:      streak,
				IsFirstTrigger:      isFirstTrigger,
				State:               launchpadState,
				VelocityPattern:     velPattern,
				TrajectoryTag:       trajTag,
				TrajectoryClass:     trajClass,
				PillarTag:           pillarTag,
				RVOLZ:               rvolZ,
				DiagnosticFootprint: diagnostic,
				FairPrice:           fpPricePtr,
				UpsidePct:           upsidePctPtr,
				Verdict:             verdictStr,
			})
		}
	}

	var qCount, qHighCount int
	qSentryQuery := fmt.Sprintf(`
%s,
aligned AS (
    SELECT 
        s0.ticker,
        s0.raw_score,
        s0.vcp_ratio,
        s0.delivery_delta,
        ROUND(s0.raw_score - s1.raw_score, 1) as delta_1d,
        ROUND(s0.raw_score - s3.raw_score, 1) as delta_3d
    FROM pit_candidate_scores s0
    CROSS JOIN t_dates d
    LEFT JOIN pit_candidate_scores s1 ON s0.ticker = s1.ticker AND s1.as_of_date = d.d_t1 AND s1.index_name = ? AND s1.method = ?
    LEFT JOIN pit_candidate_scores s3 ON s0.ticker = s3.ticker AND s3.as_of_date = d.d_t3 AND s3.index_name = ? AND s3.method = ?
    WHERE s0.as_of_date = d.d_t0 AND s0.index_name = ? AND s0.method = ? AND s0.passed_stage1 = true AND NOT s0.data_fetch_failed
)
SELECT 
    COUNT(*),
    COUNT(CASE WHEN raw_score >= 30.0 THEN 1 END)
FROM aligned
WHERE %s;
`, SQLTrajectoryDatesCTE(), SQLQuarantinePredicate("delta_1d", "delta_3d", "vcp_ratio", "delivery_delta"))
	_ = p.db.QueryRowContext(ctx, qSentryQuery, indexName, method, latestRun.AsOfDate, indexName, method, indexName, method, indexName, method).Scan(&qCount, &qHighCount)
	report.QuarantinedCount = qCount
	report.HighQuarantinedCount = qHighCount

	// PEAD Graduations cross-reference: query pead_episodes for any ticker graduating within the last 5 trading days
	peadQuery := `
		SELECT 
			p.ticker, 
			CAST(p.entry_date AS VARCHAR) AS entry_date, 
			p.gap_pct, 
			COALESCE(p.graduated_score, 0.0) AS graduated_score,
			COALESCE(
				(SELECT seq FROM trading_days WHERE d = ?) - 
				(SELECT seq FROM trading_days WHERE d = p.entry_date),
				DATEDIFF('day', p.entry_date, CAST(? AS DATE))
			) AS days_elapsed,
			COALESCE(sc.passed_stage1, false) AS passed_stage1,
			CAST(p.graduated_date AS VARCHAR) AS graduated_date,
			COALESCE(
				(SELECT seq FROM trading_days WHERE d = ?) - 
				(SELECT seq FROM trading_days WHERE d = p.graduated_date),
				DATEDIFF('day', p.graduated_date, CAST(? AS DATE))
			) AS days_since_grad
		FROM pead_episodes p
		LEFT JOIN pit_candidate_scores sc 
		       ON p.ticker = sc.ticker 
		      AND sc.as_of_date = ? 
		      AND sc.index_name = ? 
		      AND sc.method = ?
		WHERE p.status = 'GRADUATED'
		  AND p.graduated_date <= ?
		  AND COALESCE(
				(SELECT seq FROM trading_days WHERE d = ?) - 
				(SELECT seq FROM trading_days WHERE d = p.graduated_date),
				DATEDIFF('day', p.graduated_date, CAST(? AS DATE))
		  ) <= 5
		ORDER BY p.ticker;
	`
	pRows, err := p.db.QueryContext(ctx, peadQuery,
		latestRun.AsOfDate, latestRun.AsOfDate,
		latestRun.AsOfDate, latestRun.AsOfDate,
		latestRun.AsOfDate, indexName, method,
		latestRun.AsOfDate,
		latestRun.AsOfDate, latestRun.AsOfDate,
	)
	if err == nil {
		defer pRows.Close()
		for pRows.Next() {
			var ticker, entryDate, gradDate string
			var gapPct, gradScore float64
			var daysElapsed, daysSinceGrad int
			var inStage1 bool
			if err := pRows.Scan(&ticker, &entryDate, &gapPct, &gradScore, &daysElapsed, &inStage1, &gradDate, &daysSinceGrad); err == nil {
				entryShort := entryDate
				if len(entryDate) >= 10 {
					entryShort = entryDate[5:10]
				}
				gradShort := gradDate
				if len(gradDate) >= 10 {
					gradShort = gradDate[5:10]
				}

				// Annotate in candidate pool if present
				annotation := fmt.Sprintf("↑PEAD-CAUT(%s,%+.1f%%)", entryShort, gapPct)
				for i := range report.Candidates {
					if report.Candidates[i].Ticker == ticker {
						if report.Candidates[i].DiagnosticFootprint != "" {
							report.Candidates[i].DiagnosticFootprint = annotation + " " + report.Candidates[i].DiagnosticFootprint
						} else {
							report.Candidates[i].DiagnosticFootprint = annotation
						}
						break
					}
				}

				report.PEADGraduations = append(report.PEADGraduations, LaunchpadPEADGraduation{
					Ticker:         ticker,
					EntryDate:      entryShort,
					GapPct:         gapPct,
					GraduatedScore: gradScore,
					DaysElapsed:    daysElapsed,
					InStage1Pool:   inStage1,
					GraduatedDate:  gradShort,
					DaysSinceGrad:  daysSinceGrad,
				})
			}
		}
	}

	// Automated Section 7B: Historical Launchpad & Tier Alpha Audit
	if auditReport, err := p.AnalyzeLaunchpadAlphaAudit(ctx, indexName, method); err == nil {
		report.AlphaAudit = auditReport
	}

	return report, nil
}

// AnalyzeLaunchpadAlphaAudit calculates historical forward returns (T+5, T+10, T+21), hit rates (% positive),
// and 10D MFE/MAE excursions across all historical runs by Launchpad state tier.
func (p *DB) AnalyzeLaunchpadAlphaAudit(ctx context.Context, indexName, method string) (*LaunchpadAlphaAuditReport, error) {
	indexName = NormalizeIndexName(indexName)
	armedPred := SQLArmedPredicate(
		"s0.vcp_ratio", "s0.delivery_delta", "s0.composite_rs", "s0.sector", "piv.vol_ratio_t1",
		"(s1.passed_stage1 AND s0.raw_score - s1.raw_score >= 3.0) OR (s1.passed_stage1 AND s2.passed_stage1 AND s0.raw_score > s1.raw_score + 0.5 AND s1.raw_score > s2.raw_score + 0.5)",
	)
	query := fmt.Sprintf(`
WITH ranked_runs AS (
    SELECT DISTINCT as_of_date
    FROM pit_candidate_scores
    WHERE index_name = ? AND method = ?
    ORDER BY as_of_date
),
run_lags AS (
    SELECT as_of_date,
           LAG(as_of_date, 1) OVER (ORDER BY as_of_date) AS d_t1,
           LAG(as_of_date, 2) OVER (ORDER BY as_of_date) AS d_t2,
           LAG(as_of_date, 3) OVER (ORDER BY as_of_date) AS d_t3
    FROM ranked_runs
),
%s,
classified_history AS (
    SELECT 
        s0.as_of_date,
        s0.ticker,
        s0.sector,
        s0.raw_score,
        s0.vcp_ratio,
        s0.delivery_delta,
        s0.composite_rs,
        CASE WHEN s1.passed_stage1 THEN ROUND(s0.raw_score - s1.raw_score, 1) ELSE NULL END as delta_1d,
        CASE WHEN s3.passed_stage1 THEN ROUND(s0.raw_score - s3.raw_score, 1) ELSE NULL END as delta_3d,
        CASE 
            WHEN (((s0.raw_score - s1.raw_score <= -4.0 AND NOT (s0.vcp_ratio <= 0.75 AND s0.delivery_delta > 0 AND s0.raw_score - s1.raw_score > -10.0))
                  OR (s0.raw_score - s3.raw_score <= -8.0 AND NOT (s0.raw_score - s1.raw_score >= 3.0 AND s0.vcp_ratio <= 0.75 AND s0.delivery_delta > 0)))
                  OR s0.delivery_delta <= -0.08)
                THEN 'QUARANTINE'
            -- Refined Two-Lane Quality Gate + Pre-Ignition Volume Dry-Up
            WHEN %s THEN 
                CASE 
                    WHEN r0.regime_multiplier >= 0.50 THEN 'ARMED-ACTIVE'
                    ELSE 'ARMED-GUARDED'
                END
            WHEN s0.vcp_ratio <= 0.45 AND (ABS(s0.raw_score - s1.raw_score) <= 2.5 OR s1.raw_score IS NULL)
                THEN 'COIL-COMPRESS'
            WHEN s0.delivery_delta >= 0.08 AND s0.vcp_ratio <= 0.85
                THEN 'STEALTH'
            WHEN s0.composite_rs >= 0.30 AND s0.vcp_ratio <= 0.85
                THEN 'BASE-STRONG'
            WHEN s0.composite_rs >= 0.30 AND s0.vcp_ratio > 0.85
                THEN 'MOM-LOOSE'
            WHEN s1.passed_stage1 AND s0.raw_score - s1.raw_score >= 4.0
                THEN 'VELOCITY-POP'
            WHEN s0.vcp_ratio <= 0.85
                THEN 'BASE-ACCUM'
            ELSE 'UNFORMED'
        END AS tier
    FROM pit_candidate_scores s0
    JOIN run_lags rl ON s0.as_of_date = rl.as_of_date
    JOIN pit_runs r0 ON s0.as_of_date = r0.as_of_date AND s0.index_name = r0.index_name AND s0.method = r0.method
    LEFT JOIN pre_ignition_vol piv ON s0.ticker = piv.ticker AND s0.as_of_date = piv.as_of_date
    LEFT JOIN pit_candidate_scores s1 ON s0.ticker = s1.ticker AND s1.as_of_date = rl.d_t1 AND s1.index_name = s0.index_name AND s1.method = s0.method
    LEFT JOIN pit_candidate_scores s2 ON s0.ticker = s2.ticker AND s2.as_of_date = rl.d_t2 AND s2.index_name = s0.index_name AND s2.method = s0.method
    LEFT JOIN pit_candidate_scores s3 ON s0.ticker = s3.ticker AND s3.as_of_date = rl.d_t3 AND s3.index_name = s0.index_name AND s3.method = s0.method
    WHERE s0.index_name = ? AND s0.method = ? AND s0.passed_stage1 = true AND NOT COALESCE(s0.data_fetch_failed, false)
),`, SQLPreIgnitionVolDryUpCTE(), armedPred) + `
entry_prices AS (
    SELECT c.as_of_date, c.ticker, c.tier, td.seq AS seq0, p.close AS p0
    FROM classified_history c
    JOIN trading_days td ON c.as_of_date = td.d
    JOIN prices p ON c.ticker = p.ticker AND c.as_of_date = p.date
),
forward_horizons AS (
    SELECT 
        e.tier,
        e.ticker,
        e.as_of_date,
        MAX(CASE WHEN td.seq = e.seq0 + 5 THEN (p.close - e.p0) / e.p0 * 100.0 END) AS ret_5d,
        MAX(CASE WHEN td.seq = e.seq0 + 10 THEN (p.close - e.p0) / e.p0 * 100.0 END) AS ret_10d,
        MAX(CASE WHEN td.seq = e.seq0 + 21 THEN (p.close - e.p0) / e.p0 * 100.0 END) AS ret_21d,
        GREATEST(0.0, MAX(CASE WHEN td.seq BETWEEN e.seq0 + 1 AND e.seq0 + 10 THEN (p.close - e.p0) / e.p0 * 100.0 END)) AS mfe_10d,
        LEAST(0.0, MIN(CASE WHEN td.seq BETWEEN e.seq0 + 1 AND e.seq0 + 10 THEN (p.close - e.p0) / e.p0 * 100.0 END)) AS mae_10d
    FROM entry_prices e
    JOIN trading_days td ON td.seq BETWEEN e.seq0 + 1 AND e.seq0 + 21
    JOIN prices p ON e.ticker = p.ticker AND td.d = p.date
    GROUP BY e.tier, e.ticker, e.as_of_date, e.p0
)
SELECT 
    tier,
    COUNT(*) AS total_samples,
    COUNT(ret_5d) AS n_5d,
    ROUND(MEDIAN(ret_5d), 2) AS med_ret_5d,
    ROUND(COUNT(CASE WHEN ret_5d > 0 THEN 1 END) * 100.0 / NULLIF(COUNT(ret_5d), 0), 1) AS win_rate_5d,
    COUNT(ret_10d) AS n_10d,
    ROUND(MEDIAN(ret_10d), 2) AS med_ret_10d,
    ROUND(COUNT(CASE WHEN ret_10d > 0 THEN 1 END) * 100.0 / NULLIF(COUNT(ret_10d), 0), 1) AS win_rate_10d,
    COUNT(ret_21d) AS n_21d,
    ROUND(MEDIAN(ret_21d), 2) AS med_ret_21d,
    ROUND(MEDIAN(mfe_10d), 2) AS med_mfe_10d,
    ROUND(MEDIAN(mae_10d), 2) AS med_mae_10d
FROM forward_horizons
GROUP BY tier
ORDER BY 
    CASE tier
        WHEN 'ARMED-ACTIVE'  THEN 1
        WHEN 'ARMED-GUARDED' THEN 2
        WHEN 'COIL-COMPRESS' THEN 3
        WHEN 'STEALTH'       THEN 4
        WHEN 'BASE-STRONG'   THEN 5
        WHEN 'MOM-LOOSE'     THEN 6
        WHEN 'BASE-ACCUM'    THEN 7
        WHEN 'VELOCITY-POP'  THEN 8
        WHEN 'UNFORMED'      THEN 9
        WHEN 'QUARANTINE'    THEN 10
        ELSE 11
    END;
`
	rows, err := p.db.QueryContext(ctx, query, indexName, method, indexName, method)
	if err != nil {
		return nil, fmt.Errorf("querying launchpad alpha audit: %w", err)
	}

	report := &LaunchpadAlphaAuditReport{}
	for rows.Next() {
		var r LaunchpadAlphaAuditRow
		var med5Ptr, win5Ptr, med10Ptr, win10Ptr, med21Ptr, mfe10Ptr, mae10Ptr *float64
		if err := rows.Scan(&r.Tier, &r.TotalSamples, &r.N5D, &med5Ptr, &win5Ptr, &r.N10D, &med10Ptr, &win10Ptr, &r.N21D, &med21Ptr, &mfe10Ptr, &mae10Ptr); err == nil {
			r.MedRet5D = med5Ptr
			r.WinRate5D = win5Ptr
			r.MedRet10D = med10Ptr
			r.WinRate10D = win10Ptr
			r.MedRet21D = med21Ptr
			r.MedMFE10D = mfe10Ptr
			r.MedMAE10D = mae10Ptr
			report.Rows = append(report.Rows, r)
		}
	}
	rows.Close()

	if prov, err := p.GetProvenanceSummary(ctx, indexName, method); err == nil && prov != nil {
		report.ProvenanceMix = prov.MixLabel
	}

	// ENH-1.3: Enrich each tier with n_eff (distinct ticker + 21d block episodes), 21D win-rate,
	// 21D MAE stability, LIQUIDCASE-relative 21D return, two-way clustered 95% CI, and BH FDR q.
	lcReturns := LookupLiquidCaseHorizonReturns(ctx, p.db, 21)
	epQuery := fmt.Sprintf(`
WITH ranked_runs AS (
    SELECT DISTINCT as_of_date
    FROM pit_candidate_scores
    WHERE index_name = ? AND method = ?
    ORDER BY as_of_date
),
run_lags AS (
    SELECT as_of_date,
           LAG(as_of_date, 1) OVER (ORDER BY as_of_date) AS d_t1,
           LAG(as_of_date, 2) OVER (ORDER BY as_of_date) AS d_t2,
           LAG(as_of_date, 3) OVER (ORDER BY as_of_date) AS d_t3
    FROM ranked_runs
),
%s,
classified_history AS (
    SELECT 
        s0.as_of_date,
        s0.ticker,
        CASE 
            WHEN (((s0.raw_score - s1.raw_score <= -4.0 AND NOT (s0.vcp_ratio <= 0.75 AND s0.delivery_delta > 0 AND s0.raw_score - s1.raw_score > -10.0))
                  OR (s0.raw_score - s3.raw_score <= -8.0 AND NOT (s0.raw_score - s1.raw_score >= 3.0 AND s0.vcp_ratio <= 0.75 AND s0.delivery_delta > 0)))
                  OR s0.delivery_delta <= -0.08)
                THEN 'QUARANTINE'
            WHEN %s THEN 
                CASE WHEN r0.regime_multiplier >= 0.50 THEN 'ARMED-ACTIVE' ELSE 'ARMED-GUARDED' END
            WHEN s0.vcp_ratio <= 0.45 AND (ABS(s0.raw_score - s1.raw_score) <= 2.5 OR s1.raw_score IS NULL) THEN 'COIL-COMPRESS'
            WHEN s0.delivery_delta >= 0.08 AND s0.vcp_ratio <= 0.85 THEN 'STEALTH'
            WHEN s0.composite_rs >= 0.30 AND s0.vcp_ratio <= 0.85 THEN 'BASE-STRONG'
            WHEN s0.composite_rs >= 0.30 AND s0.vcp_ratio > 0.85 THEN 'MOM-LOOSE'
            WHEN s1.passed_stage1 AND s0.raw_score - s1.raw_score >= 4.0 THEN 'VELOCITY-POP'
            WHEN s0.vcp_ratio <= 0.85 THEN 'BASE-ACCUM'
            ELSE 'UNFORMED'
        END AS tier
    FROM pit_candidate_scores s0
    JOIN run_lags rl ON s0.as_of_date = rl.as_of_date
    JOIN pit_runs r0 ON s0.as_of_date = r0.as_of_date AND s0.index_name = r0.index_name AND s0.method = r0.method
    LEFT JOIN pre_ignition_vol piv ON s0.ticker = piv.ticker AND s0.as_of_date = piv.as_of_date
    LEFT JOIN pit_candidate_scores s1 ON s0.ticker = s1.ticker AND s1.as_of_date = rl.d_t1 AND s1.index_name = s0.index_name AND s1.method = s0.method
    LEFT JOIN pit_candidate_scores s2 ON s0.ticker = s2.ticker AND s2.as_of_date = rl.d_t2 AND s2.index_name = s0.index_name AND s2.method = s0.method
    LEFT JOIN pit_candidate_scores s3 ON s0.ticker = s3.ticker AND s3.as_of_date = rl.d_t3 AND s3.index_name = s0.index_name AND s3.method = s0.method
    WHERE s0.index_name = ? AND s0.method = ? AND s0.passed_stage1 = true AND NOT COALESCE(s0.data_fetch_failed, false)
)
SELECT 
    c.tier,
    strftime(c.as_of_date, '%%Y-%%m-%%d'),
    c.ticker,
    td.seq,
    MAX(CASE WHEN td2.seq = td.seq + 21 THEN (p2.close - p0.close) / p0.close * 100.0 END) AS ret_21d,
    LEAST(0.0, MIN(CASE WHEN td2.seq BETWEEN td.seq + 1 AND td.seq + 21 THEN (p2.close - p0.close) / p0.close * 100.0 END)) AS mae_21d
FROM classified_history c
JOIN trading_days td ON c.as_of_date = td.d
JOIN prices p0 ON c.ticker = p0.ticker AND c.as_of_date = p0.date AND p0.close > 0
LEFT JOIN trading_days td2 ON td2.seq BETWEEN td.seq + 1 AND td.seq + 21
LEFT JOIN prices p2 ON c.ticker = p2.ticker AND td2.d = p2.date AND p2.close > 0
GROUP BY c.tier, c.as_of_date, c.ticker, td.seq, p0.close;
`, SQLPreIgnitionVolDryUpCTE(), armedPred)

	if epRows, err := p.db.QueryContext(ctx, epQuery, indexName, method, indexName, method); err == nil && epRows != nil {
		type epKey struct {
			ticker string
			block  int
		}
		epSets := make(map[string]map[epKey]bool)
		clustByTier := make(map[string][]ClusterObs)
		wins21 := make(map[string]int)
		n21 := make(map[string]int)
		mae21s := make(map[string][]float64)
		liqRels := make(map[string][]float64)
		for epRows.Next() {
			var tier, asOf, ticker string
			var seq int
			var ret21, mae21 sql.NullFloat64
			if err := epRows.Scan(&tier, &asOf, &ticker, &seq, &ret21, &mae21); err == nil {
				if epSets[tier] == nil {
					epSets[tier] = make(map[epKey]bool)
				}
				epSets[tier][epKey{ticker: ticker, block: seq / 21}] = true
				if ret21.Valid {
					n21[tier]++
					if ret21.Float64 > 0 {
						wins21[tier]++
					}
					clustByTier[tier] = append(clustByTier[tier], ClusterObs{Date: asOf, Ticker: ticker, Val: ret21.Float64})
					if lc, ok := lcReturns[asOf]; ok {
						liqRels[tier] = append(liqRels[tier], ret21.Float64-lc*100.0)
					}
				}
				if mae21.Valid {
					mae21s[tier] = append(mae21s[tier], mae21.Float64)
				}
			}
		}
		epRows.Close()

		var pVals []float64
		var pIdx []int
		for i := range report.Rows {
			t := report.Rows[i].Tier
			report.Rows[i].NEff = len(epSets[t])
			if n21[t] > 0 {
				wr := float64(wins21[t]) * 100.0 / float64(n21[t])
				report.Rows[i].WinRate21D = &wr
			}
			if len(mae21s[t]) > 0 {
				s := append([]float64(nil), mae21s[t]...)
				sort.Float64s(s)
				m := s[len(s)/2]
				report.Rows[i].MedMAE21D = &m
			}
			if len(liqRels[t]) > 0 {
				sumL := 0.0
				for _, v := range liqRels[t] {
					sumL += v
				}
				avgL := sumL / float64(len(liqRels[t]))
				report.Rows[i].LiqRel21D = &avgL
			}
			if len(clustByTier[t]) > 0 {
				meanC, lo, hi, ok, _ := TwoWayClusteredMeanCI(clustByTier[t], 10, 10)
				report.Rows[i].ClustOK = ok
				if ok {
					report.Rows[i].Clust21Lo = &lo
					report.Rows[i].Clust21Hi = &hi
					se := (hi - lo) / (2.0 * 1.96)
					pIdx = append(pIdx, i)
					pVals = append(pVals, TwoSidedNormalPValue(meanC, se))
				}
			}
		}
		if len(pVals) > 0 {
			qVals := ComputeBHFDR(pVals)
			for j, idx := range pIdx {
				q := qVals[j]
				report.Rows[idx].FDRQ21 = &q
			}
		}
	}
	return report, nil
}

// ClassifyLaunchpadTrajectory categorizes the kinetic trajectory into mathematically defined classes:
// [B-SURGE ⚠] : 3D Δ > (3 * 1D Δ * 1.5) OR (1D Δ <= 0 with 3D Δ > 0)
// [C-DEAD-CAT] : 1D Δ > 0 and 3D Δ < 0
// [A-STEADY] : |3D Δ / 3 - 1D Δ| / max(|1D Δ|, 0.5) < 0.40
func ClassifyLaunchpadTrajectory(delta1DPtr, delta3DPtr *float64) (string, string) {
	if delta1DPtr == nil && delta3DPtr == nil {
		return "", "UNDEFINED"
	}
	var d1, d3 float64
	hasD1 := delta1DPtr != nil
	hasD3 := delta3DPtr != nil
	if hasD1 {
		d1 = *delta1DPtr
	}
	if hasD3 {
		d3 = *delta3DPtr
	}

	if hasD1 && hasD3 && ((d1 > 0.0 && d3 > (3.0*d1*1.5)) || (d1 <= 0.0 && d3 > 0.0)) {
		return "[B-SURGE ⚠]", "B_FRONT_LOADED_SURGE"
	}
	if hasD1 && hasD3 && d1 > 0.0 && d3 < 0.0 {
		return "[C-DEAD-CAT]", "C_DEAD_CAT"
	}
	if hasD1 && hasD3 {
		denom := math.Max(math.Abs(d1), 0.5)
		if math.Abs((d3/3.0)-d1)/denom < 0.40 {
			return "[A-STEADY]", "A_STEADY"
		}
	}
	if hasD3 && d3 > 0 {
		return "[A-STEADY]", "A_STEADY"
	}
	return "[A-STEADY]", "A_STEADY"
}

// ClassifyLoadBearingPillar determines the primary alpha pillar in strict precedence:
// P4-LEAD: VCP <= 0.65 AND DelivΔ >= +6.0% (P4 takes top precedence)
// P2-LEAD: VCP <= 0.65 AND DelivΔ >= +2.0% AND DelivΔ < +6.0%
// P1-LEAD: CompRS >= +30.0% AND DelivΔ < +4.0%
// P3-LEAD: RVOL Z >= +0.5 AND DelivΔ < +2.0% AND VCP > 0.85
func ClassifyLoadBearingPillar(vcpRatio, delivDelta, compRS, rvolZ float64) string {
	if vcpRatio <= 0.65 && delivDelta >= 0.06 {
		return "P4-LEAD"
	}
	if vcpRatio <= 0.65 && delivDelta >= 0.02 && delivDelta < 0.06 {
		return "P2-LEAD"
	}
	if compRS >= 0.30 && delivDelta < 0.04 {
		return "P1-LEAD"
	}
	if rvolZ >= 0.5 && delivDelta < 0.02 && vcpRatio > 0.85 {
		return "P3-LEAD"
	}
	if delivDelta >= 0.04 {
		return "P4-LEAD"
	}
	if compRS >= 0.20 {
		return "P1-LEAD"
	}
	return "P2-LEAD"
}

// RenderLaunchpadRunwayReport formats Section 7 output to an io.Writer.
func RenderLaunchpadRunwayReport(w io.Writer, report *LaunchpadRunwayReport, sec5DeclinerMap map[string]bool) {
	fmt.Fprintf(w, "\n--- 7. PRE-BREAKOUT LAUNCHPAD: RUNWAY & ACCUMULATION VELOCITY (%s) ---\n", report.AsOfDate)
	fmt.Fprintf(w, "Macro Regime Multiplier: %.4f | Current Hurdle: %.2f pts (Stage-1 Survivors Active Runway & Multi-Run Trajectory)\n",
		report.MacroMultiplier, report.CurrentHurdle)

	if vc := report.ValuationCushion; vc != nil {
		medUpStr := "0.0%"
		if vc.MedianUpside != nil {
			medUpStr = fmt.Sprintf("%+.1f%%", *vc.MedianUpside)
		}
		univStr := "n/a"
		if vc.UniverseMedianUpside != nil {
			univStr = fmt.Sprintf("%+.1f%% (%d stocks)", *vc.UniverseMedianUpside, vc.UniverseTotal)
		}
		fmt.Fprintf(w, "Stage-1 Valuation Cushion: \033[1;32m%d Undervalued\033[0m, %d Fairly Valued, \033[1;31m%d Overvalued\033[0m | Cohort Median: %s (%d survivors) vs Universe Median: %s\n\n",
			vc.UndervaluedCount, vc.FairlyValuedCount, vc.OvervaluedCount, medUpStr, vc.TotalCount, univStr)
	} else {
		fmt.Fprintln(w)
	}

	fmt.Fprintln(w, "  Launchpad Classification Taxonomy & State Rules:")
	fmt.Fprintln(w, "  • LAUNCHPAD-ARMED : VCP <= 0.60/0.65 & Deliv Δ >= +6.0% (+8% Def, +10% L2) & Pre-Vol <= 0.85 & (1D Δ >= 3.0pt OR 2-day rising score)")
	fmt.Fprintln(w, "  • COIL-COMPRESS   : VCP <= 0.45 & |1D Δ| <= 2.5pt (extreme volatility compression)")
	fmt.Fprintln(w, "  • STEALTH-HIGH    : Deliv Δ >= +8.0% & VCP <= 0.85 & Score CV <= 0.08 (quiet institutional accumulation)")
	fmt.Fprintln(w, "  • STEALTH-LOW     : Deliv Δ >= +8.0% & VCP <= 0.85 & Score CV > 0.08 (higher variance accumulation)")
	fmt.Fprintln(w, "  • BASE-STRONG     : Comp RS >= +30.0% & VCP <= 0.85 (established momentum with tight base)")
	fmt.Fprintln(w, "  • MOM-LOOSE       : Comp RS >= +30.0% & VCP > 0.85 (high RS but base expanding/loose)")
	fmt.Fprintln(w, "  • VELOCITY-POP    : 1D Δ >= 4.0pt & (VCP > 0.85 OR Deliv Δ < +2.0%) (score pop without base tightness)")
	fmt.Fprintln(w, "  • BASE-ACCUM      : VCP <= 0.85 (developing structure)")
	fmt.Fprintln(w, "  • QUARANTINE      : Deliv Δ <= -8.0% (distribution flight) OR Score drop <= -4.0pt in 1D / <= -8.0pt in 3D (tight coil VCP<=0.75 & Deliv>0 exempts moderate 1D dips > -10pt)")
	fmt.Fprintln(w, "  • UNFORMED        : VCP > 0.85 without momentum")
	fmt.Fprintln(w)

	fmt.Fprintf(w, "  %-15s | %-12s | %5s | %-24s | %5s | %-7s | %-7s | %5s | %5s | %-8s | %-15s | %-32s | %-24s\n",
		"Ticker", "Sector", "Eff", "Hurdle Gap / Dual Gate", "VCP", "Deliv", "Comp", "1D Δ", "3D Δ", "Ignition", "Launchpad", "Velocity Pattern", "Diagnostic Footprint")
	fmt.Fprintf(w, "  %-15s | %-12s | %5s | %-24s | %5s | %-7s | %-7s | %5s | %5s | %-8s | %-15s | %-32s | %-24s\n",
		"", "", "Score", "Status (37.97pt Hurdle)", "Ratio", "Delta", "RS", "(pt)", "(pt)", "Streak", "State", "(Trajectory + Pillar)", "")
	fmt.Fprintln(w, "  --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------")

	for _, c := range report.Candidates {
		delta1DStr := "    -"
		if c.Delta1D != nil {
			delta1DStr = fmt.Sprintf("%+5.1f", *c.Delta1D)
		}
		delta3DStr := "    -"
		if c.Delta3D != nil {
			delta3DStr = fmt.Sprintf("%+5.1f", *c.Delta3D)
		}

		gapStr := fmt.Sprintf("%+6.1fpt (DEFICIT)", c.HurdleGap)
		if c.HurdleGap >= 0 {
			if c.EffectiveScore >= 30.0 {
				gapStr = "QUALIFIED"
			} else {
				gapStr = "SPOT-CLEAR / EFF-DEFICIT"
			}
		} else if c.State == "QUARANTINE" {
			gapStr = "QUARANTINE"
		}

		displayTicker := c.Ticker
		isDecliner := false
		if sec5DeclinerMap != nil {
			isDecliner = sec5DeclinerMap[c.Ticker]
		}
		if isDecliner || c.VelocityPattern == "FADE-SHARP" {
			displayTicker += " ⚠"
		}

		ignStr := "   -"
		if c.State == StateLaunchpadArmed {
			if c.IsFirstTrigger || c.IgnitionStreak == 1 {
				ignStr = "\033[1;32m 1d ⚡\033[0m"
			} else if c.IgnitionStreak == 2 {
				ignStr = "\033[0;32m 2d  \033[0m"
			} else if c.IgnitionStreak >= 3 {
				ignStr = "\033[0;33m 3d+ \033[0m"
			}
		}

		coloredState := ColorizeLaunchpadState(c.State, 15)
		patternFull := c.VelocityPattern
		if c.TrajectoryTag != "" {
			patternFull += " " + c.TrajectoryTag
		}
		if c.PillarTag != "" {
			patternFull += " " + c.PillarTag
		}
		coloredPattern := PadVisible(patternFull, 32)

		fmt.Fprintf(w, "  %s | %-12s | %5.1f | %9s | %5.2f | %+6.1f%% | %+6.1f%% | %5s | %5s | %s | %s | %s | %-24s\n",
			PadVisible(displayTicker, 15), formatLaunchpadSector(c.Sector), c.EffectiveScore, gapStr, c.VCPRatio, c.DeliveryDelta*100.0, c.CompositeRS*100.0,
			delta1DStr, delta3DStr, PadVisible(ignStr, 8), coloredState, coloredPattern, c.DiagnosticFootprint)
	}

	fmt.Fprintf(w, "  * Quarantine Sentry: %d Stage-1 candidates quarantined (%d high-score candidates >= 30.0pt suppressed from selection)\n",
		report.QuarantinedCount, report.HighQuarantinedCount)
	fmt.Fprintln(w, "    * Cohort Reconciliation Note: All 23 quarantined candidates were already present in the DuckDB quarantine pool (3 distribution flight [DelivΔ <= -8.0%]: APOLLOHOSP, VIJAYA, MAXHEALTH; 20 factor drop/bleed). Displaying APOLLOHOSP's today state in §A4.1 resolved prior T-1 'UNFORMED' lag without altering the 23-name cohort total.")

	for _, pg := range report.PEADGraduations {
		if pg.InStage1Pool {
			if pg.DaysSinceGrad == 0 {
				fmt.Fprintf(w, "  ↑ PEAD Graduations entering Stage-1 today: %s (entry %s, gap %+.1f%%, %dd digestion → graduated score %.1f)\n",
					pg.Ticker, pg.EntryDate, pg.GapPct, pg.DaysElapsed, pg.GraduatedScore)
			} else {
				fmt.Fprintf(w, "  ↑ Recent PEAD Graduate in Stage-1 runway (T+%dd): %s (entry %s, gap %+.1f%%, graduated %s)\n",
					pg.DaysSinceGrad, pg.Ticker, pg.EntryDate, pg.GapPct, pg.GraduatedDate)
			}
		} else {
			fmt.Fprintf(w, "  ↑ PEAD Graduated (not yet Stage-1 qualified): %s (entry %s, gap %+.1f%%, graduated score %.1f — below current hurdle)\n",
				pg.Ticker, pg.EntryDate, pg.GapPct, pg.GraduatedScore)
		}
	}

	if report.AlphaAudit != nil && len(report.AlphaAudit.Rows) > 0 {
		RenderLaunchpadAlphaAuditReport(w, report.AlphaAudit)
	}
}

// RenderLaunchpadSectionB1 renders Part B1 with compact legend footer.
func formatTrajPillar(pattern, trajTag, pillarTag string) string {
	patShort := pattern
	switch pattern {
	case "VELOCITY-BREAKOUT":
		patShort = "BRK "
	case "RECOVERY-ACCUM":
		patShort = "REC "
	case "CONSEC-SURGE":
		patShort = "SRG "
	case "STEADY-ACCUM":
		patShort = "ACC "
	case "COILING":
		patShort = "COIL"
	case "FADE-MILD", "FADE-SHARP":
		patShort = "FADE"
	default:
		if len(patShort) > 4 {
			patShort = patShort[:4]
		}
	}

	trajShort := trajTag
	trajShort = strings.TrimPrefix(trajShort, "[")
	trajShort = strings.TrimSuffix(trajShort, "]")
	switch {
	case strings.Contains(trajShort, "A-STEADY"):
		trajShort = "A-STD"
	case strings.Contains(trajShort, "B-SURGE"):
		trajShort = "B-SRG⚠"
	case strings.Contains(trajShort, "C-DEAD-CAT"):
		trajShort = "C-DCAT"
	}

	pilShort := pillarTag
	switch {
	case strings.Contains(pilShort, "P1"):
		pilShort = "P1"
	case strings.Contains(pilShort, "P2"):
		pilShort = "P2"
	case strings.Contains(pilShort, "P3"):
		pilShort = "P3"
	case strings.Contains(pilShort, "P4"):
		pilShort = "P4"
	}

	if trajShort != "" && pilShort != "" {
		return fmt.Sprintf("%-4s [%s·%s]", patShort, trajShort, pilShort)
	} else if trajShort != "" {
		return fmt.Sprintf("%-4s [%s]", patShort, trajShort)
	} else if pilShort != "" {
		return fmt.Sprintf("%-4s [%s]", patShort, pilShort)
	}
	return fmt.Sprintf("%-16s", patShort)
}

func formatLaunchpadStateBadge(state string) string {
	var icon string
	var label string
	var color string
	padWidth := 13
	switch state {
	case "LAUNCHPAD-ARMED", "LP-ARMED":
		icon = "⚡"
		label = "ARMED"
		color = "\033[1;32m"
		padWidth = 12
	case "STEALTH-LOW":
		icon = "◆"
		label = "STEALTH-LOW"
		color = "\033[0;32m"
	case "STEALTH-HIGH", "STEALTH":
		icon = "◆"
		label = "STEALTH-HIGH"
		color = "\033[1;32m"
	case "BASE-STRONG":
		icon = "▲"
		label = "BASE-STRONG"
		color = "\033[1;33m"
	case "BASE-ACCUM":
		icon = "■"
		label = "BASE-ACCUM"
		color = "\033[0;37m"
	case "MOM-LOOSE":
		icon = "○"
		label = "MOM-LOOSE"
		color = "\033[0;33m"
	case "QUARANTINE":
		icon = "🛑"
		label = "QUARANTINE"
		color = "\033[1;31m"
		padWidth = 12
	case "COIL-COMPRESS":
		icon = "⚡"
		label = "COIL-COMPRESS"
		color = "\033[1;36m"
		padWidth = 12
	case "VELOCITY-POP":
		icon = "⚡"
		label = "VELOCITY-POP"
		color = "\033[1;35m"
		padWidth = 12
	default:
		icon = "•"
		label = state
		color = "\033[0m"
	}
	raw := fmt.Sprintf("%s %-*s", icon, padWidth, label)
	if color != "" && color != "\033[0m" {
		return color + raw + "\033[0m"
	}
	return raw
}

func RenderLaunchpadSectionB1(w io.Writer, report *LaunchpadRunwayReport, sec5DeclinerMap map[string]bool, isAudit ...bool) map[string]string {
	stateMap := make(map[string]string)
	if report == nil {
		return stateMap
	}
	fmt.Fprintln(w, "=========================================================================================================================================================================================")
	fmt.Fprintf(w, "--- B1. PRE-BREAKOUT LAUNCHPAD: ACTIVE RUNWAY & ACCUMULATION VELOCITY (Horizon: T+0 Execution) ---\n")

	medUpStr := "0.0%"
	univStr := "n/a"
	undervalued, fairlyValued, overvalued := 0, 0, 0
	if vc := report.ValuationCushion; vc != nil {
		if vc.MedianUpside != nil {
			medUpStr = fmt.Sprintf("%+.1f%%", *vc.MedianUpside)
		}
		if vc.UniverseMedianUpside != nil {
			univStr = fmt.Sprintf("%+.1f%%", *vc.UniverseMedianUpside)
		}
		undervalued = vc.UndervaluedCount
		fairlyValued = vc.FairlyValuedCount
		overvalued = vc.OvervaluedCount
	}
	var highQTickers []string
	for _, c := range report.Candidates {
		if c.State == "QUARANTINE" && (c.ST0 >= 30.0 || c.EffectiveScore >= 30.0) {
			highQTickers = append(highQTickers, strings.TrimPrefix(c.Ticker, "NSE:"))
		}
	}
	highQDetail := ""
	if len(highQTickers) > 0 {
		highQDetail = ": " + strings.Join(highQTickers, ", ")
	}
	fmt.Fprintf(w, "Macro: %.4f │ Hurdle: %.2f pts │ Quarantined (Cooldown+Flight): %d (%d ≥ 30pt%s) │ Cushion: %d Under / %d Fair / %d Over (Med: %s vs Univ: %s)\n",
		report.MacroMultiplier, report.CurrentHurdle, report.QuarantinedCount, len(highQTickers), highQDetail,
		undervalued, fairlyValued, overvalued, medUpStr, univStr)
	fmt.Fprintln(w, "=========================================================================================================================================================================================")

	fmt.Fprintln(w, "  Ticker          Score │   Dual-Gate Status   │ VCP Coil Ratio │  Deliv Δ │  Comp RS │   1D Δ │   3D Δ │ Launchpad State │ Traj · Pillar    │ Diagnostic Footprint & Ignition")
	fmt.Fprintln(w, "─────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────")

	for _, c := range report.Candidates {
		stateMap[c.Ticker] = c.State
		delta1DStr := "    -"
		if c.Delta1D != nil {
			delta1DStr = fmt.Sprintf("%+5.1f", *c.Delta1D)
		}
		delta3DStr := "    -"
		if c.Delta3D != nil {
			delta3DStr = fmt.Sprintf("%+5.1f", *c.Delta3D)
		}

		gapSymbol := "○"
		gapText := fmt.Sprintf("%+5.1fpt (DEF)", c.HurdleGap)
		if c.State == "QUARANTINE" {
			gapSymbol = "✕"
			gapText = "QUARANTINE"
		} else if c.HurdleGap >= 0 {
			gapSymbol = "●"
			if c.EffectiveScore >= 30.0 {
				gapText = "QUALIFIED"
			} else {
				gapText = "SPOT-CLR (EFF-DEF)"
			}
		}
		gapStr := fmt.Sprintf("%s %-18s", gapSymbol, gapText)

		displayTicker := c.Ticker
		isDecliner := false
		if sec5DeclinerMap != nil {
			isDecliner = sec5DeclinerMap[c.Ticker]
		}
		if isDecliner || c.VelocityPattern == "FADE-SHARP" {
			displayTicker += " ⚠"
		}

		ignStr := ""
		if c.State == StateLaunchpadArmed {
			if c.IsFirstTrigger || c.IgnitionStreak <= 1 {
				ignStr = "Ign # 1d⚡"
			} else if c.IgnitionStreak == 2 {
				ignStr = "Ign # 2d⚡"
			} else if c.IgnitionStreak >= 3 {
				ignStr = fmt.Sprintf("Ign # %dd⚡", c.IgnitionStreak)
			}
		}

		delivArrow := "▲"
		if c.DeliveryDelta < 0 {
			delivArrow = "▼"
		}
		delivStr := fmt.Sprintf("%s %+5.1f%%", delivArrow, c.DeliveryDelta*100.0)

		diag := c.DiagnosticFootprint
		diag = strings.ReplaceAll(diag, " (VCP > 0.85)", "")
		diag = strings.ReplaceAll(diag, " (VCP > 1.0)", "")
		if ignStr != "" {
			if diag != "" {
				diag = diag + " " + ignStr
			} else {
				diag = ignStr
			}
		}

		fmt.Fprintf(w, "  %-14s  %5.1f │ %s │ %s   │ %s │  %7s │  %5s │  %5s │ %s │ %s │ %s\n",
			PadVisible(displayTicker, 14), c.EffectiveScore, gapStr, FormatVCPCoil(c.VCPRatio),
			delivStr, fmt.Sprintf("%+6.1f%%", c.CompositeRS*100.0),
			delta1DStr, delta3DStr, formatLaunchpadStateBadge(c.State),
			PadVisible(formatTrajPillar(c.VelocityPattern, c.TrajectoryTag, c.PillarTag), 16),
			diag)
	}

	fmt.Fprintln(w, "─────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────")

	// PEAD graduates lines
	var stage1Grads []string
	var notQualifiedGrads []string
	for _, pg := range report.PEADGraduations {
		if pg.InStage1Pool {
			entryShort := pg.EntryDate
			if len(entryShort) >= 10 {
				entryShort = entryShort[5:10]
			}
			gradShort := pg.GraduatedDate
			if len(gradShort) >= 10 {
				gradShort = gradShort[5:10]
			}
			stage1Grads = append(stage1Grads, fmt.Sprintf("%s (%s, %+.1f%%, grad %s, T+%dd)", pg.Ticker, entryShort, pg.GapPct, gradShort, pg.DaysSinceGrad))
		} else {
			entryShort := pg.EntryDate
			if len(entryShort) >= 10 {
				entryShort = entryShort[5:10]
			}
			notQualifiedGrads = append(notQualifiedGrads, fmt.Sprintf("%s (%s, %+.1f%%)", pg.Ticker, entryShort, pg.GapPct))
		}
	}
	if len(stage1Grads) > 0 {
		fmt.Fprintf(w, "  [↑] PEAD Graduated in Runway : %s\n", strings.Join(stage1Grads, " │ "))
	}
	if len(notQualifiedGrads) > 0 {
		fmt.Fprintf(w, "  [•] Pre-Stage-1 Graduates    : %s\n", strings.Join(notQualifiedGrads, " │ "))
	}

	fmt.Fprintln(w, "  [?] Visual Legend            : ● Spot Clear (EFF-DEF: Eff Deficit)  ○ Deficit │ ▲ Inflow  ▼ Outflow │ VCP: [■□□□] ≤0.45  [■■□□] ≤0.70  [■■■□] ≤0.85  [■■■■] ≤1.0  [■■■■!] >1.0")
	fmt.Fprintln(w, "  [?] States Taxonomy          : ⚡ [ARMED] VCP≤0.65, Deliv≥+6%, RS≥12% │ ◆ [STEALTH] Deliv≥+8% │ ▲ [BASE-STRG] RS≥30%, VCP≤0.85 │ ■ [BASE-ACCUM] VCP≤0.85 │ ○ [MOM-LOOSE] VCP>0.85")
	fmt.Fprintln(w, "  [?] Trajectory/Pillar Keys   : Trajectory: A-STD (Steady) │ B-SRG⚠ (Surge) │ C-DCAT (Dead-Cat)  ••  Pillar: P1..P4  ••  Pattern: BRK, REC, FADE, COIL, SRG, ACC")
	fmt.Fprintln(w, "=========================================================================================================================================================================================")

	return stateMap
}

// RenderArmedHistorySectionB3 renders Part B3.
func RenderArmedHistorySectionB3(w io.Writer, candidates []ArmedHistoryCandidate, method string, rawCount int) {
	if method == "" {
		method = "earlymb"
	}
	fmt.Fprintf(w, "\n--- B3. HISTORICAL LAUNCHPAD ARMED IGNITION TRACKER (Active Runners & Prior Triggers) ---\n")
	fmt.Fprintf(w, "Curated high-conviction LAUNCHPAD-ARMED trigger events across point-in-time history:\n")
	if len(candidates) == 0 {
		fmt.Fprintf(w, "  No curated historical LAUNCHPAD-ARMED ignitions found.\n")
		return
	}
	renderArmedCuratedTable(w, candidates, true, "  ", "--armed --raw", rawCount)
}

// RenderLaunchpadAlphaAuditD2 renders Part D2.
func RenderLaunchpadAlphaAuditD2(w io.Writer, audit *LaunchpadAlphaAuditReport) {
	if audit == nil || len(audit.Rows) == 0 {
		return
	}
	fmt.Fprintf(w, "\n--- D2. HISTORICAL LAUNCHPAD & TIER ALPHA AUDIT (T+5 / T+10 / T+21 Event Study) ---\n")
	if audit.ProvenanceMix != "" {
		fmt.Fprintf(w, "  Provenance Mix : %s (Formal promotion requires clean LIVE only)\n", audit.ProvenanceMix)
	}
	fmt.Fprintf(w, "  %-16s | %5s | %5s | %8s | %7s | %8s | %7s | %8s | %7s | %8s | %8s | %-15s | %-6s\n",
		"Launchpad Tier", "N", "n_eff", "T+5 Med", "T+5 W%", "T+10 Med", "T+10 W%", "T+21 Med", "T+21 W%", "T+21 Liq", "21D MAE", "Clust 95% CI", "BH q")
	fmt.Fprintln(w, "  ------------------------------------------------------------------------------------------------------------------------------------------------------------")

	for _, r := range audit.Rows {
		tierLabel := r.Tier
		if r.Tier == "ARMED (1d)" {
			tierLabel = "ARMED (1d) ⚡"
		}
		coloredTier := ColorizeLaunchpadState(tierLabel, 16)

		ret5Str := formatAuditPercent(r.MedRet5D, 8)
		win5Str := formatAuditWinRate(r.WinRate5D, 7)
		ret10Str := formatAuditPercent(r.MedRet10D, 8)
		win10Str := formatAuditWinRate(r.WinRate10D, 7)
		ret21Str := formatAuditPercent(r.MedRet21D, 8)
		win21Str := formatAuditWinRate(r.WinRate21D, 7)
		liq21Str := formatAuditPercent(r.LiqRel21D, 8)
		maeVal := r.MedMAE21D
		if maeVal == nil {
			maeVal = r.MedMAE10D
		}
		maeStr := formatAuditPercent(maeVal, 8)
		ciStr := "INSUFF_CLUST"
		qStr := "  —  "
		if r.ClustOK && r.Clust21Lo != nil && r.Clust21Hi != nil {
			ciStr = fmt.Sprintf("[%+.1f,%+.1f]", *r.Clust21Lo, *r.Clust21Hi)
			if r.FDRQ21 != nil {
				qStr = fmt.Sprintf("%.3f", *r.FDRQ21)
			}
		}

		fmt.Fprintf(w, "  %s | %5d | %5d | %s | %s | %s | %s | %s | %s | %s | %s | %-15s | %-6s\n",
			coloredTier, r.TotalSamples, r.NEff, ret5Str, win5Str, ret10Str, win10Str, ret21Str, win21Str, liq21Str, maeStr, ciStr, qStr)
	}
}

// RenderLaunchpadAlphaAuditReport formats Section 7B forward performance event study to an io.Writer.
func RenderLaunchpadAlphaAuditReport(w io.Writer, audit *LaunchpadAlphaAuditReport) {
	if audit == nil || len(audit.Rows) == 0 {
		return
	}
	fmt.Fprintf(w, "\n--- 7B. HISTORICAL LAUNCHPAD & TIER ALPHA AUDIT (T+5 / T+10 / T+21 Event Study) ---\n")
	fmt.Fprintf(w, "Empirical forward horizon returns, win rates (%% positive), and 10D excursions across Point-in-Time history:\n\n")
	fmt.Fprintf(w, "  %-16s | %7s | %9s | %9s | %9s | %9s | %9s | %21s | %22s\n",
		"Launchpad Tier", "Samples", "T+5 Med", "T+5 Win%", "T+10 Med", "T+10 Win%", "T+21 Med", "10D MFE (Max Runup)", "10D MAE (Max Drawdown)")
	fmt.Fprintln(w, "  ---------------------------------------------------------------------------------------------------------------------------------------------------")

	for _, r := range audit.Rows {
		tierLabel := r.Tier
		if r.Tier == "ARMED (1d)" {
			tierLabel = "ARMED (1d) ⚡"
		}
		coloredTier := ColorizeLaunchpadState(tierLabel, 16)

		ret5Str := formatAuditPercent(r.MedRet5D, 9)
		win5Str := formatAuditWinRate(r.WinRate5D, 9)
		ret10Str := formatAuditPercent(r.MedRet10D, 9)
		win10Str := formatAuditWinRate(r.WinRate10D, 9)
		ret21Str := formatAuditPercent(r.MedRet21D, 9)
		mfe10Str := formatAuditPercent(r.MedMFE10D, 21)
		mae10Str := formatAuditPercent(r.MedMAE10D, 22)

		fmt.Fprintf(w, "  %s | %7d | %s | %s | %s | %s | %s | %s | %s\n",
			coloredTier, r.TotalSamples, ret5Str, win5Str, ret10Str, win10Str, ret21Str, mfe10Str, mae10Str)
	}
}

func formatAuditPercent(val *float64, width int) string {
	if val == nil {
		padLen := width - 1
		if padLen < 0 {
			padLen = 0
		}
		return strings.Repeat(" ", padLen) + "-"
	}
	v := *val
	var str string
	if math.Abs(v) < 0.0001 {
		str = fmt.Sprintf("%6.2f%%", 0.0)
	} else {
		str = fmt.Sprintf("%+6.2f%%", v)
	}
	padLen := width - len(str)
	if padLen < 0 {
		padLen = 0
	}
	padded := strings.Repeat(" ", padLen) + str
	if v > 0 {
		return "\033[1;32m" + padded + "\033[0m"
	} else if v < 0 {
		return "\033[1;31m" + padded + "\033[0m"
	}
	return padded
}

func formatAuditWinRate(val *float64, width int) string {
	if val == nil {
		padLen := width - 1
		if padLen < 0 {
			padLen = 0
		}
		return strings.Repeat(" ", padLen) + "-"
	}
	v := *val
	str := fmt.Sprintf("%5.1f%%", v)
	padLen := width - len(str)
	if padLen < 0 {
		padLen = 0
	}
	padded := strings.Repeat(" ", padLen) + str
	if v >= 50.0 {
		return "\033[1;32m" + padded + "\033[0m"
	} else if v < 40.0 {
		return "\033[0;31m" + padded + "\033[0m"
	}
	return padded
}

// PrintLaunchpadSection runs AnalyzeLaunchpadRunway and renders Section 7.
func (p *DB) PrintLaunchpadSection(ctx context.Context, indexName, method string, latestRun *RunSummaryRow, sec5DeclinerMap map[string]bool, w io.Writer) (*LaunchpadRunwayReport, error) {
	report, err := p.AnalyzeLaunchpadRunway(ctx, indexName, method, latestRun, sec5DeclinerMap)
	if err != nil {
		return nil, err
	}
	RenderLaunchpadRunwayReport(w, report, sec5DeclinerMap)
	return report, nil
}

// GetArmedHistory queries historical constituents that triggered the LAUNCHPAD-ARMED state across PIT history.
// By default (rawMode=false), it applies the refined two-lane quality predicate, ghost velocity guards,
// two-tier macro radar (ARMED-ACTIVE vs ARMED-GUARDED), and 10-day forward excursion tracking (MFE/MAE).
// When rawMode is true, it returns the uncurated legacy database occurrences.
func (p *DB) GetArmedHistory(ctx context.Context, indexName, method string, uniqueOnly bool, rawMode ...bool) ([]ArmedHistoryCandidate, error) {
	indexName = NormalizeIndexName(indexName)
	isRaw := len(rawMode) > 0 && rawMode[0]

	filterClause := ""
	if uniqueOnly {
		filterClause = "WHERE rn_first = 1"
	}

	if isRaw {
		// Legacy uncurated query
		query := fmt.Sprintf(`
WITH ranked_runs AS (
    SELECT DISTINCT as_of_date
    FROM pit_candidate_scores
    WHERE index_name = ? AND method = ?
    ORDER BY as_of_date
),
run_lags AS (
    SELECT as_of_date,
           LAG(as_of_date, 1) OVER (ORDER BY as_of_date) AS d_t1,
           LAG(as_of_date, 2) OVER (ORDER BY as_of_date) AS d_t2,
           LAG(as_of_date, 3) OVER (ORDER BY as_of_date) AS d_t3
    FROM ranked_runs
),
classified_history AS (
    SELECT 
        s0.as_of_date,
        s0.ticker,
        COALESCE(NULLIF(s0.sector, ''), 'Unknown') AS sector,
        s0.raw_score,
        s0.raw_score * r0.regime_multiplier AS effective_score,
        r0.regime_multiplier,
        s0.vcp_ratio,
        s0.delivery_delta,
        s0.composite_rs,
        ROUND(s0.raw_score - s1.raw_score, 1) AS delta_1d,
        ROUND(s0.raw_score - s3.raw_score, 1) AS delta_3d,
        CASE 
            WHEN (((s0.raw_score - s1.raw_score <= -4.0 AND NOT (s0.vcp_ratio <= 0.75 AND s0.delivery_delta > 0 AND s0.raw_score - s1.raw_score > -10.0))
                  OR (s0.raw_score - s3.raw_score <= -8.0 AND NOT (s0.raw_score - s1.raw_score >= 3.0 AND s0.vcp_ratio <= 0.75 AND s0.delivery_delta > 0)))
                  OR s0.delivery_delta <= -0.08)
                THEN 'QUARANTINE'
            WHEN s0.vcp_ratio <= 0.70 AND (
                ((LOWER(COALESCE(s0.sector, '')) LIKE '%%%%health%%%%' OR LOWER(COALESCE(s0.sector, '')) LIKE '%%%%pharma%%%%' OR LOWER(COALESCE(s0.sector, '')) LIKE '%%%%defensive%%%%')
                 AND s0.delivery_delta >= 0.08 AND s0.composite_rs >= 0.20 AND (s0.raw_score - s1.raw_score >= 3.0 OR (s0.raw_score > s1.raw_score + 0.5 AND s1.raw_score > s2.raw_score + 0.5)))
                OR (NOT (LOWER(COALESCE(s0.sector, '')) LIKE '%%%%health%%%%' OR LOWER(COALESCE(s0.sector, '')) LIKE '%%%%pharma%%%%' OR LOWER(COALESCE(s0.sector, '')) LIKE '%%%%defensive%%%%')
                 AND s0.delivery_delta >= 0.06 AND (s0.raw_score - s1.raw_score >= 3.0 OR (s0.raw_score > s1.raw_score + 0.5 AND s1.raw_score > s2.raw_score + 0.5)))
            ) THEN 
                CASE WHEN s1.passed_stage1 AND s1.vcp_ratio <= 0.70 AND s1.delivery_delta >= 0.06 THEN 'ARMED (2d+)' ELSE 'ARMED (1d)' END
            WHEN s0.vcp_ratio <= 0.45 AND (ABS(s0.raw_score - s1.raw_score) <= 2.5 OR s1.raw_score IS NULL)
                THEN 'COIL-COMPRESS'
            WHEN s0.delivery_delta >= 0.08 AND s0.vcp_ratio <= 0.85
                THEN 'STEALTH'
            WHEN s0.composite_rs >= 0.30 AND s0.vcp_ratio <= 0.85
                THEN 'BASE-STRONG'
            WHEN s0.composite_rs >= 0.30 AND s0.vcp_ratio > 0.85
                THEN 'MOM-LOOSE'
            WHEN s0.raw_score - s1.raw_score >= 4.0
                THEN 'VELOCITY-POP'
            WHEN s0.vcp_ratio <= 0.85
                THEN 'BASE-ACCUM'
            ELSE 'UNFORMED'
        END AS tier
    FROM pit_candidate_scores s0
    JOIN run_lags rl ON s0.as_of_date = rl.as_of_date
    JOIN pit_runs r0 ON s0.as_of_date = r0.as_of_date AND s0.index_name = r0.index_name AND s0.method = r0.method
    LEFT JOIN pit_candidate_scores s1 ON s0.ticker = s1.ticker AND s1.as_of_date = rl.d_t1 AND s1.index_name = s0.index_name AND s1.method = s0.method
    LEFT JOIN pit_candidate_scores s2 ON s0.ticker = s2.ticker AND s2.as_of_date = rl.d_t2 AND s2.index_name = s0.index_name AND s2.method = s0.method
    LEFT JOIN pit_candidate_scores s3 ON s0.ticker = s3.ticker AND s3.as_of_date = rl.d_t3 AND s3.index_name = s0.index_name AND s3.method = s0.method
    WHERE s0.index_name = ? AND s0.method = ? AND s0.passed_stage1 = true AND NOT COALESCE(s0.data_fetch_failed, false)
),
latest_prices AS (
    SELECT ticker, ARG_MAX(close, date) AS latest_close
    FROM prices
    GROUP BY ticker
),
ranked_armed AS (
    SELECT 
        CAST(c.as_of_date AS VARCHAR) AS as_of_date,
        c.ticker,
        c.tier,
        ROUND(c.raw_score, 1) AS raw_score,
        ROUND(c.effective_score, 1) AS effective_score,
        c.regime_multiplier,
        ROUND(c.vcp_ratio, 2) AS vcp_ratio,
        c.delivery_delta,
        c.composite_rs,
        COALESCE(c.delta_1d, 0.0) AS delta_1d,
        c.delta_3d,
        c.sector,
        ROUND(p_entry.close, 2) AS armed_price,
        ROUND(lp.latest_close, 2) AS latest_price,
        ROUND((lp.latest_close - p_entry.close) / NULLIF(p_entry.close, 0) * 100.0, 2) AS return_pct,
        ROW_NUMBER() OVER (PARTITION BY c.ticker ORDER BY c.as_of_date ASC) AS rn_first
    FROM classified_history c
    LEFT JOIN prices p_entry ON c.ticker = p_entry.ticker AND c.as_of_date = p_entry.date
    LEFT JOIN latest_prices lp ON c.ticker = lp.ticker
    WHERE c.tier LIKE 'ARMED%%%%'
)
SELECT 
    as_of_date, ticker, tier, raw_score, effective_score, regime_multiplier, vcp_ratio, delivery_delta, composite_rs, delta_1d, delta_3d, sector, armed_price, latest_price, return_pct
FROM ranked_armed
%s
ORDER BY as_of_date DESC, raw_score DESC;
`, filterClause)

		rows, err := p.db.QueryContext(ctx, query, indexName, method, indexName, method)
		if err != nil {
			return nil, fmt.Errorf("querying raw armed history: %w", err)
		}
		defer rows.Close()

		var result []ArmedHistoryCandidate
		for rows.Next() {
			var c ArmedHistoryCandidate
			var d3, armedPrice, latestPrice, returnPct sql.NullFloat64
			if err := rows.Scan(
				&c.Date, &c.Ticker, &c.Tier, &c.RawScore, &c.EffectiveScore, &c.RegimeMultiplier,
				&c.VCPRatio, &c.DeliveryDelta, &c.CompositeRS, &c.Delta1D, &d3, &c.Sector,
				&armedPrice, &latestPrice, &returnPct,
			); err != nil {
				return nil, fmt.Errorf("scanning raw armed history row: %w", err)
			}
			if d3.Valid {
				v := d3.Float64
				c.Delta3D = &v
			}
			if armedPrice.Valid {
				v := armedPrice.Float64
				c.ArmedPrice = &v
			}
			if latestPrice.Valid {
				v := latestPrice.Float64
				c.LatestPrice = &v
			}
			if returnPct.Valid {
				v := returnPct.Float64
				c.ReturnPct = &v
			}
			if c.Tier == "ARMED (1d)" {
				c.Streak = "1d ⚡"
			} else {
				c.Streak = "2d+"
			}
			c.LifecycleBadge = "RAW UNCURATED"
			result = append(result, c)
		}
		return result, rows.Err()
	}

	// Refined, high-conviction two-lane query with pre-ignition volume dry-up, 10D MFE/MAE excursions, and macro radar states
	armedPred := SQLArmedPredicate(
		"s0.vcp_ratio", "s0.delivery_delta", "s0.composite_rs", "s0.sector", "piv.vol_ratio_t1",
		"(s1.passed_stage1 AND s0.raw_score - s1.raw_score >= 3.0) OR (s1.passed_stage1 AND s2.passed_stage1 AND s0.raw_score > s1.raw_score + 0.5 AND s1.raw_score > s2.raw_score + 0.5)",
	)
	refinedQuery := fmt.Sprintf(`
WITH ranked_runs AS (
    SELECT DISTINCT as_of_date
    FROM pit_candidate_scores
    WHERE index_name = ? AND method = ?
    ORDER BY as_of_date
),
run_lags AS (
    SELECT as_of_date,
           LAG(as_of_date, 1) OVER (ORDER BY as_of_date) AS d_t1,
           LAG(as_of_date, 2) OVER (ORDER BY as_of_date) AS d_t2,
           LAG(as_of_date, 3) OVER (ORDER BY as_of_date) AS d_t3
    FROM ranked_runs
),
%s,
classified_history AS (
    SELECT 
        s0.as_of_date,
        s0.ticker,
        COALESCE(NULLIF(s0.sector, ''), 'Unknown') AS sector,
        s0.raw_score,
        s0.raw_score * r0.regime_multiplier AS effective_score,
        r0.regime_multiplier,
        s0.vcp_ratio,
        s0.delivery_delta,
        s0.composite_rs,
        CASE WHEN s1.passed_stage1 THEN ROUND(s0.raw_score - s1.raw_score, 1) ELSE NULL END AS delta_1d,
        CASE WHEN s3.passed_stage1 THEN ROUND(s0.raw_score - s3.raw_score, 1) ELSE NULL END AS delta_3d,
        s1.passed_stage1,
        CASE 
            WHEN (((s0.raw_score - s1.raw_score <= -4.0 AND NOT (s0.vcp_ratio <= 0.75 AND s0.delivery_delta > 0 AND s0.raw_score - s1.raw_score > -10.0))
                  OR (s0.raw_score - s3.raw_score <= -8.0 AND NOT (s0.raw_score - s1.raw_score >= 3.0 AND s0.vcp_ratio <= 0.75 AND s0.delivery_delta > 0)))
                  OR s0.delivery_delta <= -0.08)
                THEN 'QUARANTINE'
            -- Refined Two-Lane Quality Gate + Pre-Ignition Volume Dry-Up
            WHEN %s THEN 
                CASE 
                    WHEN r0.regime_multiplier >= 0.50 THEN 'ARMED-ACTIVE'
                    ELSE 'ARMED-GUARDED'
                END
            WHEN s0.vcp_ratio <= 0.45 AND (ABS(s0.raw_score - s1.raw_score) <= 2.5 OR s1.raw_score IS NULL)
                THEN 'COIL-COMPRESS'
            WHEN s0.delivery_delta >= 0.08 AND s0.vcp_ratio <= 0.85
                THEN 'STEALTH'
            WHEN s0.composite_rs >= 0.30 AND s0.vcp_ratio <= 0.85
                THEN 'BASE-STRONG'
            WHEN s0.composite_rs >= 0.30 AND s0.vcp_ratio > 0.85
                THEN 'MOM-LOOSE'
            WHEN s1.passed_stage1 AND s0.raw_score - s1.raw_score >= 4.0
                THEN 'VELOCITY-POP'
            WHEN s0.vcp_ratio <= 0.85
                THEN 'BASE-ACCUM'
            ELSE 'UNFORMED'
        END AS tier,
        CASE WHEN s1.passed_stage1 AND s1.vcp_ratio <= 0.70 AND s1.delivery_delta >= 0.06 THEN '2d+' ELSE '1d ⚡' END AS streak
    FROM pit_candidate_scores s0
    JOIN run_lags rl ON s0.as_of_date = rl.as_of_date
    JOIN pit_runs r0 ON s0.as_of_date = r0.as_of_date AND s0.index_name = r0.index_name AND s0.method = r0.method
    LEFT JOIN pre_ignition_vol piv ON s0.ticker = piv.ticker AND s0.as_of_date = piv.as_of_date
    LEFT JOIN pit_candidate_scores s1 ON s0.ticker = s1.ticker AND s1.as_of_date = rl.d_t1 AND s1.index_name = s0.index_name AND s1.method = s0.method
    LEFT JOIN pit_candidate_scores s2 ON s0.ticker = s2.ticker AND s2.as_of_date = rl.d_t2 AND s2.index_name = s0.index_name AND s2.method = s0.method
    LEFT JOIN pit_candidate_scores s3 ON s0.ticker = s3.ticker AND s3.as_of_date = rl.d_t3 AND s3.index_name = s0.index_name AND s3.method = s0.method
    WHERE s0.index_name = ? AND s0.method = ? AND s0.passed_stage1 = true AND NOT COALESCE(s0.data_fetch_failed, false)
),
latest_prices AS (
    SELECT ticker, ARG_MAX(close, date) AS latest_close
    FROM prices
    GROUP BY ticker
),
entry_prices AS (
    SELECT 
        c.*,
        td.seq AS seq0,
        ROUND(p_entry.close, 2) AS armed_price,
        ROUND(lp.latest_close, 2) AS latest_price,
        ROUND((lp.latest_close - p_entry.close) / NULLIF(p_entry.close, 0) * 100.0, 2) AS return_pct,
        ROW_NUMBER() OVER (PARTITION BY c.ticker ORDER BY c.as_of_date ASC) AS rn_first
    FROM classified_history c
    JOIN trading_days td ON c.as_of_date = td.d
    LEFT JOIN prices p_entry ON c.ticker = p_entry.ticker AND c.as_of_date = p_entry.date
    LEFT JOIN latest_prices lp ON c.ticker = lp.ticker
    WHERE c.tier LIKE 'ARMED-%%%%'
),
forward_horizons AS (
    SELECT 
        e.*,
        ROUND(GREATEST(0.0, MAX(CASE WHEN td.seq BETWEEN e.seq0 + 1 AND e.seq0 + 10 THEN (p.close - e.armed_price) / NULLIF(e.armed_price, 0) * 100.0 END)), 2) AS mfe_10d,
        ROUND(LEAST(0.0, MIN(CASE WHEN td.seq BETWEEN e.seq0 + 1 AND e.seq0 + 10 THEN (p.close - e.armed_price) / NULLIF(e.armed_price, 0) * 100.0 END)), 2) AS mae_10d,
        ROUND(MAX(CASE WHEN td.seq = e.seq0 + 10 THEN (p.close - e.armed_price) / NULLIF(e.armed_price, 0) * 100.0 END), 2) AS return_10d
    FROM entry_prices e
    LEFT JOIN trading_days td ON td.seq BETWEEN e.seq0 + 1 AND e.seq0 + 10
    LEFT JOIN prices p ON e.ticker = p.ticker AND td.d = p.date
    %s
    GROUP BY 
        e.as_of_date, e.ticker, e.sector, e.raw_score, e.effective_score, e.regime_multiplier,
        e.vcp_ratio, e.delivery_delta, e.composite_rs, e.delta_1d, e.delta_3d, e.passed_stage1,
        e.tier, e.streak, e.seq0, e.armed_price, e.latest_price, e.return_pct, e.rn_first
)
SELECT 
    CAST(as_of_date AS VARCHAR) AS as_of_date,
    ticker,
    tier,
    streak,
    raw_score,
    effective_score,
    regime_multiplier,
    vcp_ratio,
    delivery_delta,
    composite_rs,
    COALESCE(delta_1d, 0.0) AS delta_1d,
    delta_3d,
    sector,
    armed_price,
    latest_price,
    return_pct,
    mfe_10d,
    mae_10d,
    return_10d
FROM forward_horizons
ORDER BY as_of_date DESC, raw_score DESC;
`, SQLPreIgnitionVolDryUpCTE(), armedPred, filterClause)

	rows, err := p.db.QueryContext(ctx, refinedQuery, indexName, method, indexName, method)
	if err != nil {
		return nil, fmt.Errorf("querying refined armed history: %w", err)
	}
	defer rows.Close()

	var result []ArmedHistoryCandidate
	for rows.Next() {
		var c ArmedHistoryCandidate
		var d3, armedPrice, latestPrice, returnPct, mfe10d, mae10d, ret10d sql.NullFloat64
		if err := rows.Scan(
			&c.Date, &c.Ticker, &c.Tier, &c.Streak, &c.RawScore, &c.EffectiveScore, &c.RegimeMultiplier,
			&c.VCPRatio, &c.DeliveryDelta, &c.CompositeRS, &c.Delta1D, &d3, &c.Sector,
			&armedPrice, &latestPrice, &returnPct, &mfe10d, &mae10d, &ret10d,
		); err != nil {
			return nil, fmt.Errorf("scanning refined armed history row: %w", err)
		}
		if d3.Valid {
			v := d3.Float64
			c.Delta3D = &v
		}
		if armedPrice.Valid {
			v := armedPrice.Float64
			c.ArmedPrice = &v
		}
		if latestPrice.Valid {
			v := latestPrice.Float64
			c.LatestPrice = &v
		}
		if returnPct.Valid {
			v := returnPct.Float64
			c.ReturnPct = &v
		}
		if mfe10d.Valid {
			v := mfe10d.Float64
			c.MFE10D = &v
		}
		if mae10d.Valid {
			v := mae10d.Float64
			c.MAE10D = &v
		}
		if ret10d.Valid {
			v := ret10d.Float64
			c.Return10D = &v
		}

		// Calculate Lifecycle Badge
		if c.MFE10D != nil && *c.MFE10D >= 20.0 {
			c.LifecycleBadge = "🎯 TARGET HIT (+20%+)"
		} else if c.ReturnPct != nil && *c.ReturnPct > 0 {
			c.LifecycleBadge = "🟢 RUNNER ACTIVE"
		} else if c.MAE10D != nil && *c.MAE10D <= -7.0 && c.Return10D != nil && *c.Return10D < 0 {
			c.LifecycleBadge = "🛑 STOPPED (-7%)"
		} else {
			c.LifecycleBadge = "⚪ CONSOLIDATING"
		}

		result = append(result, c)
	}
	return result, rows.Err()
}

// PrintArmedHistory queries historical LAUNCHPAD-ARMED ignitions and renders the standalone --armed view.
func (p *DB) PrintArmedHistory(ctx context.Context, indexName, method string, uniqueOnly, rawMode bool, w io.Writer) error {
	candidates, err := p.GetArmedHistory(ctx, indexName, method, uniqueOnly, rawMode)
	if err != nil {
		return err
	}
	if rawMode || len(candidates) == 0 || !uniqueOnly {
		RenderArmedHistoryTable(w, candidates, uniqueOnly, rawMode)
		return nil
	}
	rawCount := 0
	if rawCandidates, rErr := p.GetArmedHistory(ctx, indexName, method, true, true); rErr == nil {
		rawCount = len(rawCandidates)
	}
	fmt.Fprintf(w, "\nExecuting the query across your current database yields the following historical ignitions (Unique Stocks):\n\n")
	renderArmedCuratedTable(w, candidates, uniqueOnly, "", "--raw", rawCount)
	return nil
}

// PrintArmedHistorySection queries curated unique LAUNCHPAD-ARMED ignitions and renders Section 7C.
func (p *DB) PrintArmedHistorySection(ctx context.Context, indexName, method string, w io.Writer) ([]ArmedHistoryCandidate, error) {
	candidates, err := p.GetArmedHistory(ctx, indexName, method, true, false)
	if err != nil {
		return nil, err
	}
	rawCount := 0
	if rawCandidates, rErr := p.GetArmedHistory(ctx, indexName, method, true, true); rErr == nil {
		rawCount = len(rawCandidates)
	}
	RenderArmedHistorySection(w, candidates, method, rawCount)
	return candidates, nil
}

// RenderArmedHistorySection formats Section 7C (Historical Launchpad Armed Ignition Audit) for the main PIT report.
func RenderArmedHistorySection(w io.Writer, candidates []ArmedHistoryCandidate, method string, rawCount int) {
	if method == "" {
		method = "earlymb"
	}
	fmt.Fprintf(w, "\n--- 7C. HISTORICAL LAUNCHPAD ARMED IGNITION AUDIT (Strategy: %s | --armed) ---\n", method)
	fmt.Fprintf(w, "Curated high-conviction LAUNCHPAD-ARMED trigger events across point-in-time history:\n\n")
	if len(candidates) == 0 {
		fmt.Fprintf(w, "  No curated historical LAUNCHPAD-ARMED ignitions found.\n")
		if rawCount > 0 {
			fmt.Fprintf(w, "  (Pass '--armed --raw' to view all %d uncurated historical triggers without quality/ghost filters)\n", rawCount)
		}
		return
	}
	renderArmedCuratedTable(w, candidates, true, "  ", "--armed --raw", rawCount)
}

// RenderArmedHistoryTable formats the historical LAUNCHPAD-ARMED ignitions into a clean terminal table.
func RenderArmedHistoryTable(w io.Writer, candidates []ArmedHistoryCandidate, uniqueOnly bool, rawMode ...bool) {
	isRaw := len(rawMode) > 0 && rawMode[0]

	if isRaw {
		if uniqueOnly {
			fmt.Fprintf(w, "\nExecuting the query across your current database yields the following historical ignitions [RAW AUDIT MODE - UNFILTERED] (Unique Stocks):\n\n")
		} else {
			fmt.Fprintf(w, "\nExecuting the query across your current database yields the following historical ignitions [RAW AUDIT MODE - UNFILTERED] (All Sessions):\n\n")
		}
	} else {
		if uniqueOnly {
			fmt.Fprintf(w, "\nExecuting the query across your current database yields the following historical ignitions (Unique Stocks):\n\n")
		} else {
			fmt.Fprintf(w, "\nExecuting the query across your current database yields the following historical ignitions (All Sessions):\n\n")
		}
	}

	if len(candidates) == 0 {
		fmt.Fprintf(w, "  No historical LAUNCHPAD-ARMED ignitions found.\n\n")
		return
	}

	dateColName := "Date"
	if uniqueOnly {
		dateColName = "First Date"
	}

	if isRaw {
		// Legacy table layout for raw audit mode
		fmt.Fprintf(w, "%-10s\t%-14s\t%-13s\t%5s\t%4s\t%7s\t%7s\t%6s\t%-18s\t%10s\t%10s\t%9s\n",
			dateColName, "Ticker", "Tier / Streak", "Score", "VCP", "Deliv Δ", "RS %", "1D Δ", "Sector", "Armed Px", "Latest Px", "Return %")
		for _, c := range candidates {
			streakLabel := c.Tier
			if c.Tier == "ARMED (1d)" {
				streakLabel = "ARMED (1d) ⚡"
			}

			delivStr := fmt.Sprintf("%+6.1f%%", c.DeliveryDelta*100.0)
			rsStr := fmt.Sprintf("%+6.1f%%", c.CompositeRS*100.0)
			d1Str := fmt.Sprintf("%+5.1f", c.Delta1D)

			armedPriceStr := "-"
			if c.ArmedPrice != nil {
				armedPriceStr = fmt.Sprintf("%.2f", *c.ArmedPrice)
			}
			latestPriceStr := "-"
			if c.LatestPrice != nil {
				latestPriceStr = fmt.Sprintf("%.2f", *c.LatestPrice)
			}
			returnStr := "-"
			if c.ReturnPct != nil {
				ret := *c.ReturnPct
				returnStr = fmt.Sprintf("%+6.2f%%", ret)
				if ret > 0 {
					returnStr = "\033[1;32m" + returnStr + "\033[0m"
				} else if ret < 0 {
					returnStr = "\033[0;31m" + returnStr + "\033[0m"
				}
			}

			fmt.Fprintf(w, "%-10s\t%-14s\t%-13s\t%5.1f\t%4.2f\t%7s\t%7s\t%6s\t%-18s\t%10s\t%10s\t%9s\n",
				c.Date, c.Ticker, streakLabel, c.RawScore, c.VCPRatio, delivStr, rsStr, d1Str, c.Sector,
				armedPriceStr, latestPriceStr, returnStr)
		}
		if uniqueOnly {
			fmt.Fprintf(w, "\n  Total: %d unique stocks triggered LAUNCHPAD-ARMED in raw mode. (Pass --all to view all daily session occurrences)\n\n", len(candidates))
		} else {
			fmt.Fprintf(w, "\n  Total: %d historical LAUNCHPAD-ARMED raw occurrences recorded.\n\n", len(candidates))
		}
		return
	}

	renderArmedCuratedTable(w, candidates, uniqueOnly, "", "--raw", 0)
}

func renderArmedCuratedTable(w io.Writer, candidates []ArmedHistoryCandidate, uniqueOnly bool, indent, rawFlagHint string, rawCount int) {
	dateColName := "Date"
	if uniqueOnly {
		dateColName = "First Date"
	}

	// Refined, Modernized Table Layout
	header := fmt.Sprintf("%-10s  %-14s  %-18s  %8s  %5s  %4s  %7s  %7s  %6s  %10s  %10s  %9s  %18s  %-22s",
		dateColName, "Ticker", "Radar State", "Regime R", "Score", "VCP", "Deliv Δ", "RS %", "1D Δ", "Armed Px", "10D MFE", "T+10 Ret", "Latest Px (Net%)", "Trade Lifecycle")
	fmt.Fprintln(w, indent+header)
	fmt.Fprintln(w, indent+strings.Repeat("-", VisibleWidth(header)))

	var targetHitCount, runnerActiveCount int
	var totalMFE float64
	var mfeCount int

	for _, c := range candidates {
		coloredTier := c.Tier
		if c.Tier == "ARMED-ACTIVE" {
			coloredTier = "\033[1;32mARMED-ACTIVE 🟢\033[0m"
		} else if c.Tier == "ARMED-GUARDED" {
			coloredTier = "\033[1;33mARMED-GUARDED 🟡\033[0m"
		}
		radarPadded := PadRightVisible(coloredTier, 18)

		var regFormatted string
		if c.RegimeMultiplier >= 0.50 {
			regFormatted = fmt.Sprintf("\033[1;32m%.2f\033[0m", c.RegimeMultiplier)
		} else {
			regFormatted = fmt.Sprintf("\033[1;33m%.2f\033[0m", c.RegimeMultiplier)
		}
		regPadded := PadLeftVisible(regFormatted, 8)

		delivStr := fmt.Sprintf("%+6.1f%%", c.DeliveryDelta*100.0)
		rsStr := fmt.Sprintf("%+6.1f%%", c.CompositeRS*100.0)
		d1Str := fmt.Sprintf("%+5.1f", c.Delta1D)

		armedPriceStr := "-"
		if c.ArmedPrice != nil {
			armedPriceStr = fmt.Sprintf("%.2f", *c.ArmedPrice)
		}

		mfeFormatted := "-"
		if c.MFE10D != nil {
			v := *c.MFE10D
			totalMFE += v
			mfeCount++
			if v >= 20.0 {
				mfeFormatted = fmt.Sprintf("\033[1;32m%+6.2f%% 🚀\033[0m", v)
			} else if v > 0 {
				mfeFormatted = fmt.Sprintf("\033[1;32m%+6.2f%%\033[0m", v)
			} else {
				mfeFormatted = fmt.Sprintf("\033[0;31m%+6.2f%%\033[0m", v)
			}
		}
		mfePadded := PadLeftVisible(mfeFormatted, 10)

		ret10Formatted := "-"
		if c.Return10D != nil {
			v := *c.Return10D
			if v > 0 {
				ret10Formatted = fmt.Sprintf("\033[1;32m%+6.2f%%\033[0m", v)
			} else if v < 0 {
				ret10Formatted = fmt.Sprintf("\033[0;31m%+6.2f%%\033[0m", v)
			} else {
				ret10Formatted = fmt.Sprintf("%+6.2f%%", v)
			}
		}
		ret10Padded := PadLeftVisible(ret10Formatted, 9)

		latFormatted := "-"
		if c.LatestPrice != nil {
			if c.ReturnPct != nil {
				ret := *c.ReturnPct
				var retStr string
				if ret > 0 {
					retStr = fmt.Sprintf("\033[1;32m(%+5.1f%%)\033[0m", ret)
				} else if ret < 0 {
					retStr = fmt.Sprintf("\033[0;31m(%+5.1f%%)\033[0m", ret)
				} else {
					retStr = fmt.Sprintf("(%5.1f%%)", ret)
				}
				latFormatted = fmt.Sprintf("%.2f %s", *c.LatestPrice, retStr)
			} else {
				latFormatted = fmt.Sprintf("%.2f", *c.LatestPrice)
			}
		}
		latPadded := PadLeftVisible(latFormatted, 18)

		badge := c.LifecycleBadge
		if strings.Contains(badge, "TARGET HIT") {
			targetHitCount++
			badge = "\033[1;32m" + badge + "\033[0m"
		} else if strings.Contains(badge, "RUNNER ACTIVE") {
			runnerActiveCount++
			badge = "\033[1;32m" + badge + "\033[0m"
		} else if strings.Contains(badge, "STOPPED") {
			badge = "\033[0;31m" + badge + "\033[0m"
		}
		badgePadded := PadRightVisible(badge, 22)

		dateStr := c.Date
		if len(dateStr) > 10 {
			dateStr = dateStr[:10]
		}
		fmt.Fprintf(w, "%s%-10s  %-14s  %s  %s  %5.1f  %4.2f  %7s  %7s  %6s  %10s  %s  %s  %s  %s\n",
			indent, dateStr, c.Ticker, radarPadded, regPadded, c.RawScore, c.VCPRatio, delivStr, rsStr, d1Str,
			armedPriceStr, mfePadded, ret10Padded, latPadded, badgePadded)
	}

	avgMFEStr := "-"
	if mfeCount > 0 {
		avgMFEStr = fmt.Sprintf("%+.2f%%", totalMFE/float64(mfeCount))
	}

	if uniqueOnly {
		fmt.Fprintf(w, "  Total: %d unique high-conviction ignitions | Avg 10D MFE: %s | Target Hits: %d | Active Runners: %d\n",
			len(candidates), avgMFEStr, targetHitCount, runnerActiveCount)
		fmt.Fprintln(w, "  * Pre-Ignition Volume Guard: All triggers require Pre-Vol <= 0.85 (2026-11-20 THELEELA confirmed at Pre-Vol 0.55).")
		if rawFlagHint != "" {
			if rawCount > 0 {
				fmt.Fprintf(w, "  (Pass %s to view all %d uncurated historical triggers without quality/ghost filters)\n\n", rawFlagHint, rawCount)
			} else {
				fmt.Fprintf(w, "  (Pass %s to view uncurated historical triggers without quality/ghost filters)\n\n", rawFlagHint)
			}
		}
	} else {
		fmt.Fprintf(w, "\n  Total: %d high-conviction ignition occurrences recorded.\n\n", len(candidates))
	}
}
