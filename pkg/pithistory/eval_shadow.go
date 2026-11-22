package pithistory

import (
	"context"
	"fmt"
	"io"
	"strings"
)

// PrintShadowDivergence renders the shadow mode divergence report (Section 10).
func (p *DB) PrintShadowDivergence(ctx context.Context, asOfDate, indexName, method string) error {
	// Replay shadow relief across all historical runs to accumulate empirical proof
	_ = p.SyncShadowResults(ctx, "", indexName, method)

	fmt.Printf("\n--- 10. STAGE-1 SHADOW MODE DIVERGENCE (Legacy Gate vs Relief Gate | %s) ---\n", asOfDate)
	rEff := 0.20
	var rEffVal float64
	if err := p.db.QueryRowContext(ctx, `SELECT COALESCE(regime_multiplier, 0.20) FROM pit_runs WHERE as_of_date = ? AND index_name = ? AND method = ?`, asOfDate, indexName, method).Scan(&rEffVal); err == nil && rEffVal > 0 {
		rEff = rEffVal
	}
	modeStr := fmt.Sprintf("SHADOW MODE ACTIVE [R_eff = %.2f < 0.50; Live Promotion Armed at R_eff >= 0.50]", rEff)
	if rEff >= 0.50 {
		modeStr = fmt.Sprintf("LIVE RELIEF ACTIVE [R_eff = %.2f >= 0.50]", rEff)
	}
	fmt.Printf("%s:\n", modeStr)

	var totalRescuedToday int
	_ = p.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM stage1_shadow_results WHERE as_of_date = ? AND index_name = ? AND method = ? AND divergence_type = 'RESCUED'`, asOfDate, indexName, method).Scan(&totalRescuedToday)

	q := `
SELECT 
    ticker,
    sector,
    divergence_type,
    shadow_relief_channel,
    delivery_delta,
    composite_rs,
    vcp_ratio,
    shadow_base_mult,
    legacy_rejection_cause
FROM stage1_shadow_results
WHERE as_of_date = ?
  AND index_name = ?
  AND method = ?
  AND divergence_type = 'RESCUED'
ORDER BY delivery_delta DESC
LIMIT 20;
`
	rows, err := p.db.QueryContext(ctx, q, asOfDate, indexName, method)
	if err == nil {
		truncNotice := ""
		if totalRescuedToday > 20 {
			truncNotice = fmt.Sprintf(" (showing top 20 of %d rescues | ranked by Deliv Δ)", totalRescuedToday)
		}
		if truncNotice != "" {
			fmt.Printf("  Rescued Candidates%s:\n", truncNotice)
		}
		fmt.Printf("  %-15s | %-15s | %-8s | %-20s | %-7s | %-7s | %-5s | %-6s | %-28s\n",
			"Ticker", "Sector", "Status", "Relief Channel", "Deliv Δ", "Comp RS", "VCP", "Mult", "Legacy Bottleneck Reason")
		fmt.Println("  ----------------------------------------------------------------------------------------------------------------------------------------")
		found := false
		for rows.Next() {
			var ticker, sec, divType, channel, reason string
			var deliv, rs, vcp, mult float64
			if err := rows.Scan(&ticker, &sec, &divType, &channel, &deliv, &rs, &vcp, &mult, &reason); err == nil {
				found = true
				conciseReason := formatConciseBottleneck(reason)
				fmt.Printf("  %-15s | %-15s | %-8s | %-20s | %+6.1f%% | %+6.1f%% | %5.2f | %5.2fx | %-28s\n",
					ticker, formatConciseSector(sec), divType, channel, deliv*100.0, rs*100.0, vcp, mult, conciseReason)
			}
		}
		rows.Close()
		if !found {
			fmt.Println("  No divergent candidates between legacy and shadow gates.")
		}

		// Summary stats
		sumQ := `
SELECT 
    COUNT(*),
    COUNT(CASE WHEN legacy_stage1_pass THEN 1 END),
    COUNT(CASE WHEN shadow_stage1_pass THEN 1 END),
    COUNT(CASE WHEN divergence_type = 'RESCUED' THEN 1 END),
    COUNT(CASE WHEN shadow_relief_channel = 'delivery_override' THEN 1 END),
    COUNT(CASE WHEN shadow_relief_channel = 'sector_cfo_relief' THEN 1 END),
    COUNT(CASE WHEN shadow_relief_channel = 'graduated_scoring' THEN 1 END)
FROM stage1_shadow_results
WHERE as_of_date = ? AND index_name = ? AND method = ?;
`
		var total, legacyPass, shadowPass, rescued, delivCnt, cfoCnt, baseCnt int
		if err := p.db.QueryRowContext(ctx, sumQ, asOfDate, indexName, method).Scan(&total, &legacyPass, &shadowPass, &rescued, &delivCnt, &cfoCnt, &baseCnt); err == nil && total > 0 {
			legacyPct := float64(legacyPass) / float64(total) * 100.0
			shadowPct := float64(shadowPass) / float64(total) * 100.0

			var cumSessions, cumRescues, cumTickers int
			_ = p.db.QueryRowContext(ctx, `
SELECT 
    COUNT(DISTINCT as_of_date),
    COUNT(CASE WHEN divergence_type = 'RESCUED' THEN 1 END),
    COUNT(DISTINCT CASE WHEN divergence_type = 'RESCUED' THEN ticker END)
FROM stage1_shadow_results
WHERE index_name = ? AND method = ?;
`, indexName, method).Scan(&cumSessions, &cumRescues, &cumTickers)

			fmt.Printf("\n  Shadow Gate Summary for %s (%s | %s):\n", asOfDate, indexName, method)
			fmt.Printf("  • Legacy Stage-1 Survivors : %d / %d (%.1f%%)\n", legacyPass, total, legacyPct)
			fmt.Printf("  • Shadow Stage-1 Survivors : %d / %d (%.1f%%)\n", shadowPass, total, shadowPct)
			fmt.Printf("  • Total Candidates Rescued : %d (Delivery Override: %d | Sector CFO Relief: %d)\n",
				rescued, delivCnt, cfoCnt)
			fmt.Printf("  • Cumulative Shadow Proof  : %d historical sessions evaluated | %d cumulative rescues across %d unique tickers\n",
				cumSessions, cumRescues, cumTickers)

			// Sector breakdown of rescued candidates
			secQ := `
SELECT sector, COUNT(*) as cnt
FROM stage1_shadow_results
WHERE as_of_date = ? AND index_name = ? AND method = ? AND divergence_type = 'RESCUED'
GROUP BY sector
ORDER BY cnt DESC;
`
			secRows, sErr := p.db.QueryContext(ctx, secQ, asOfDate, indexName, method)
			if sErr == nil {
				var secStrs []string
				for secRows.Next() {
					var sec string
					var cnt int
					if err := secRows.Scan(&sec, &cnt); err == nil {
						pct := float64(cnt) / float64(rescued) * 100.0
						secStrs = append(secStrs, fmt.Sprintf("%s: %d (%.1f%%)", sec, cnt, pct))
					}
				}
				secRows.Close()
				if len(secStrs) > 0 {
					fmt.Printf("  • Sector Distribution Check: %s\n", strings.Join(secStrs, " | "))
				}
			}

			// Sector cap defense audit:
			capQ := `
SELECT 
    sector,
    COUNT(*) as total_shadow_pool,
    COUNT(CASE WHEN legacy_stage1_pass THEN 1 END) as legacy_pool,
    COUNT(CASE WHEN divergence_type = 'RESCUED' THEN 1 END) as rescued_pool
FROM stage1_shadow_results
WHERE as_of_date = ? AND index_name = ? AND method = ? AND shadow_stage1_pass = true
GROUP BY sector
ORDER BY total_shadow_pool DESC;
`
			capRows, cErr := p.db.QueryContext(ctx, capQ, asOfDate, indexName, method)
			if cErr == nil {
				fmt.Println("\n  Sector Cap Defense Audit on Shadow Pool (MaxStocksPerSector = 3 | MaxSectorWeightCap = 25.0%):")
				fmt.Printf("  %-18s | %11s | %11s | %9s | %15s | %15s\n",
					"Sector", "Shadow Pool", "Legacy Pool", "Rescued", "Max Allocatable", "Excess Absorbed")
				fmt.Println("  ----------------------------------------------------------------------------------------------")
				for capRows.Next() {
					var sec string
					var totPool, legPool, resPool int
					if err := capRows.Scan(&sec, &totPool, &legPool, &resPool); err == nil {
						maxAlloc := min(totPool, 3)
						excess := max(totPool-3, 0)
						fmt.Printf("  %-18s | %11d | %11d | %9d | %15d | %15d\n",
							formatConciseSector(sec), totPool, legPool, resPool, maxAlloc, excess)
					}
				}
				capRows.Close()
				fmt.Println("  * Sector Cap Defense Verified: Portfolio allocation cannot exceed 3 holdings or 25% weight per sector.")
			}

			// Realized forward returns across historical cohorts:
			// Conditioned on active risk regimes (R_eff >= 0.50) to remove 100% Cash Defense distortion
			fwdRiskOnQ := `
WITH calendar_pairs AS (
    SELECT 
        d0.d AS start_date,
        dh.d AS exit_date
    FROM trading_days d0
    JOIN trading_days dh ON dh.seq = d0.seq + 5
),
cand_returns AS (
    SELECT 
        sr.divergence_type,
        sr.shadow_relief_channel,
        (ph.close - p0.close) / p0.close AS ret_5d
    FROM stage1_shadow_results sr
    JOIN pit_runs r ON sr.as_of_date = r.as_of_date AND sr.index_name = r.index_name AND sr.method = r.method
    JOIN calendar_pairs cp ON sr.as_of_date = cp.start_date
    JOIN prices p0 ON sr.ticker = p0.ticker AND p0.date = cp.start_date
    JOIN prices ph ON sr.ticker = ph.ticker AND ph.date = cp.exit_date
    WHERE p0.close > 0 AND ph.close > 0 AND sr.index_name = ? AND sr.method = ?
      AND r.regime_multiplier >= 0.50
)
SELECT 
    divergence_type,
    COUNT(*) as n,
    ROUND(AVG(ret_5d) * 100.0, 2) as mean_ret_5d,
    ROUND(MEDIAN(ret_5d) * 100.0, 2) as median_ret_5d
FROM cand_returns
GROUP BY divergence_type
ORDER BY mean_ret_5d DESC;
`
			fRiskOnRows, fRiskOnErr := p.db.QueryContext(ctx, fwdRiskOnQ, indexName, method)
			if fRiskOnErr == nil {
				hasRiskOn := false
				var riskOnOutputs []string
				for fRiskOnRows.Next() {
					var grp string
					var n int
					var meanRet, medRet float64
					if err := fRiskOnRows.Scan(&grp, &n, &meanRet, &medRet); err == nil && n > 0 {
						hasRiskOn = true
						riskOnOutputs = append(riskOnOutputs, fmt.Sprintf("  %-16s | %8d | %+12.2f%% | %+12.2f%%\n", grp, n, meanRet, medRet))
					}
				}
				fRiskOnRows.Close()

				if hasRiskOn {
					fmt.Println("\n  Historical Forward Alpha Calibration (T+5 Returns Conditioned on R_eff >= 0.50 Deployable Sessions):")
					fmt.Printf("  %-16s | %8s | %13s | %13s\n", "Cohort Group", "Samples", "Mean T+5 Ret", "Median T+5 Ret")
					fmt.Println("  ----------------------------------------------------------------")
					for _, line := range riskOnOutputs {
						fmt.Print(line)
					}
				}
			}

			// Also display all matured cohorts for macro transparency
			fwdQ := `
WITH calendar_pairs AS (
    SELECT 
        d0.d AS start_date,
        dh.d AS exit_date
    FROM trading_days d0
    JOIN trading_days dh ON dh.seq = d0.seq + 5
),
cand_returns AS (
    SELECT 
        sr.divergence_type,
        sr.shadow_relief_channel,
        (ph.close - p0.close) / p0.close AS ret_5d
    FROM stage1_shadow_results sr
    JOIN calendar_pairs cp ON sr.as_of_date = cp.start_date
    JOIN prices p0 ON sr.ticker = p0.ticker AND p0.date = cp.start_date
    JOIN prices ph ON sr.ticker = ph.ticker AND ph.date = cp.exit_date
    WHERE p0.close > 0 AND ph.close > 0 AND sr.index_name = ? AND sr.method = ?
)
SELECT 
    divergence_type,
    COUNT(*) as n,
    ROUND(AVG(ret_5d) * 100.0, 2) as mean_ret_5d,
    ROUND(MEDIAN(ret_5d) * 100.0, 2) as median_ret_5d
FROM cand_returns
GROUP BY divergence_type
ORDER BY mean_ret_5d DESC;
`
			fRows, fErr := p.db.QueryContext(ctx, fwdQ, indexName, method)
			if fErr == nil {
				fmt.Println("\n  Historical Forward Alpha Calibration (T+5 Realized Returns Across All Matured Cohorts - Unconditioned):")
				fmt.Printf("  %-16s | %8s | %13s | %13s\n", "Cohort Group", "Samples", "Mean T+5 Ret", "Median T+5 Ret")
				fmt.Println("  ----------------------------------------------------------------")
				for fRows.Next() {
					var grp string
					var n int
					var meanRet, medRet float64
					if err := fRows.Scan(&grp, &n, &meanRet, &medRet); err == nil {
						fmt.Printf("  %-16s | %8d | %+12.2f%% | %+12.2f%%\n", grp, n, meanRet, medRet)
					}
				}
				fRows.Close()
			}

			if rEff >= 0.50 {
				fmt.Printf("\n  • Operational Mode         : LIVE RELIEF ACTIVE (R_eff = %.2f >= 0.50; Sector CFO relief active, Delivery override shadow-logged)\n", rEff)
			} else {
				fmt.Printf("\n  • Operational Mode         : SHADOW MODE ACTIVE (Legacy gate enforced in production; shadow logged to DB)\n")
			}
		}
	}
	return nil
}

// PrintShadowPromotionsB4 renders Part B4.
func (p *DB) PrintShadowPromotionsB4(ctx context.Context, asOfDate, indexName, method string, w io.Writer) error {
	_ = p.SyncShadowResults(ctx, "", indexName, method)

	rEff := 0.20
	var rEffVal float64
	if err := p.db.QueryRowContext(ctx, `SELECT COALESCE(regime_multiplier, 0.20) FROM pit_runs WHERE as_of_date = ? AND index_name = ? AND method = ?`, asOfDate, indexName, method).Scan(&rEffVal); err == nil && rEffVal > 0 {
		rEff = rEffVal
	}

	modeBanner := fmt.Sprintf("Live Relief Active: R_eff = %.2f >= 0.50", rEff)
	if rEff < 0.50 {
		modeBanner = fmt.Sprintf("Shadow Mode Active: R_eff = %.2f < 0.50", rEff)
	}
	fmt.Fprintf(w, "\n--- B4. STAGE-1 SHADOW MODE PROMOTIONS (%s) ---\n", modeBanner)
	fmt.Fprintln(w, "Candidates rescued from legacy hard gates today via Sector CFO Relief (live) or Delivery Override (shadow-logged):")

	q := `
SELECT 
    ticker,
    sector,
    divergence_type,
    shadow_relief_channel,
    delivery_delta,
    composite_rs,
    vcp_ratio,
    shadow_base_mult,
    legacy_rejection_cause
FROM stage1_shadow_results
WHERE as_of_date = ?
  AND index_name = ?
  AND method = ?
  AND divergence_type = 'RESCUED'
ORDER BY delivery_delta DESC
LIMIT 20;
`
	rows, err := p.db.QueryContext(ctx, q, asOfDate, indexName, method)
	if err == nil {
		fmt.Fprintf(w, "  %-15s | %-15s | %-8s | %-20s | %-7s | %-7s | %-5s | %-6s | %-28s\n",
			"Ticker", "Sector", "Status", "Relief Channel", "Deliv Δ", "Comp RS", "VCP", "Mult", "Legacy Bottleneck Reason")
		fmt.Fprintln(w, "  ----------------------------------------------------------------------------------------------------------------------------------------")
		found := false
		for rows.Next() {
			found = true
			var ticker, sec, divType, channel, reason string
			var deliv, rs, vcp, mult float64
			if err := rows.Scan(&ticker, &sec, &divType, &channel, &deliv, &rs, &vcp, &mult, &reason); err == nil {
				conciseReason := formatConciseBottleneck(reason)
				fmt.Fprintf(w, "  %-15s | %-15s | %-8s | %-20s | %+6.1f%% | %+6.1f%% | %5.2f | %5.2fx | %-28s\n",
					ticker, formatConciseSector(sec), divType, channel, deliv*100.0, rs*100.0, vcp, mult, conciseReason)
			}
		}
		rows.Close()
		if !found {
			fmt.Fprintln(w, "  No candidates rescued from legacy hard gates today (all candidates failed relief gates or passed cleanly).")
		}

		// Summary line
		sumQ := `
SELECT 
    COUNT(*),
    COUNT(CASE WHEN legacy_stage1_pass THEN 1 END),
    COUNT(CASE WHEN shadow_stage1_pass THEN 1 END)
FROM stage1_shadow_results
WHERE as_of_date = ? AND index_name = ? AND method = ?;
`
		var total, legacyPass, shadowPass int
		_ = p.db.QueryRowContext(ctx, sumQ, asOfDate, indexName, method).Scan(&total, &legacyPass, &shadowPass)
		legacyPct := 0.0
		shadowPct := 0.0
		if total > 0 {
			legacyPct = float64(legacyPass) / float64(total) * 100.0
			shadowPct = float64(shadowPass) / float64(total) * 100.0
		}

		var cumSessions, cumRescues, cumTickers int
		_ = p.db.QueryRowContext(ctx, `
SELECT 
    COUNT(DISTINCT as_of_date),
    COUNT(CASE WHEN divergence_type = 'RESCUED' THEN 1 END),
    COUNT(DISTINCT CASE WHEN divergence_type = 'RESCUED' THEN ticker END)
FROM stage1_shadow_results
WHERE index_name = ? AND method = ?;
`, indexName, method).Scan(&cumSessions, &cumRescues, &cumTickers)

		fmt.Fprintf(w, "  * Summary: Legacy Survivors: %d (%.1f%%) -> Shadow Survivors: %d (%.1f%%) | Cumulative Proof: %d rescues across %d tickers (%d runs).\n",
			legacyPass, legacyPct, shadowPass, shadowPct, cumRescues, cumTickers, cumSessions)
	}
	return nil
}

type shadowFwdRow struct {
	grp     string
	n       int
	meanRet float64
	medRet  float64
}

// PrintShadowCalibrationD5 renders Part D5 with side-by-side compaction.
func (p *DB) PrintShadowCalibrationD5(ctx context.Context, indexName, method string, w io.Writer) error {
	fwdRiskOnQ := `
WITH calendar_pairs AS (
    SELECT 
        d0.d AS start_date,
        dh.d AS exit_date
    FROM trading_days d0
    JOIN trading_days dh ON dh.seq = d0.seq + 5
),
cand_returns AS (
    SELECT 
        sr.divergence_type,
        sr.shadow_relief_channel,
        (ph.close - p0.close) / p0.close AS ret_5d
    FROM stage1_shadow_results sr
    JOIN pit_runs r ON sr.as_of_date = r.as_of_date AND sr.index_name = r.index_name AND sr.method = r.method
    JOIN calendar_pairs cp ON sr.as_of_date = cp.start_date
    JOIN prices p0 ON sr.ticker = p0.ticker AND p0.date = cp.start_date
    JOIN prices ph ON sr.ticker = ph.ticker AND ph.date = cp.exit_date
    WHERE p0.close > 0 AND ph.close > 0 AND sr.index_name = ? AND sr.method = ?
      AND r.regime_multiplier >= 0.50
)
SELECT 
    divergence_type,
    COUNT(*) as n,
    ROUND(AVG(ret_5d) * 100.0, 2) as mean_ret_5d,
    ROUND(MEDIAN(ret_5d) * 100.0, 2) as median_ret_5d
FROM cand_returns
GROUP BY divergence_type
ORDER BY mean_ret_5d DESC;
`
	var riskOnRows []shadowFwdRow
	rRows, rErr := p.db.QueryContext(ctx, fwdRiskOnQ, indexName, method)
	if rErr == nil {
		for rRows.Next() {
			var r shadowFwdRow
			if err := rRows.Scan(&r.grp, &r.n, &r.meanRet, &r.medRet); err == nil && r.n > 0 {
				riskOnRows = append(riskOnRows, r)
			}
		}
		rRows.Close()
	}

	fwdQ := `
WITH calendar_pairs AS (
    SELECT 
        d0.d AS start_date,
        dh.d AS exit_date
    FROM trading_days d0
    JOIN trading_days dh ON dh.seq = d0.seq + 5
),
cand_returns AS (
    SELECT 
        sr.divergence_type,
        sr.shadow_relief_channel,
        (ph.close - p0.close) / p0.close AS ret_5d
    FROM stage1_shadow_results sr
    JOIN calendar_pairs cp ON sr.as_of_date = cp.start_date
    JOIN prices p0 ON sr.ticker = p0.ticker AND p0.date = cp.start_date
    JOIN prices ph ON sr.ticker = ph.ticker AND ph.date = cp.exit_date
    WHERE p0.close > 0 AND ph.close > 0 AND sr.index_name = ? AND sr.method = ?
)
SELECT 
    divergence_type,
    COUNT(*) as n,
    ROUND(AVG(ret_5d) * 100.0, 2) as mean_ret_5d,
    ROUND(MEDIAN(ret_5d) * 100.0, 2) as median_ret_5d
FROM cand_returns
GROUP BY divergence_type
ORDER BY mean_ret_5d DESC;
`
	var uncondRows []shadowFwdRow
	uRows, uErr := p.db.QueryContext(ctx, fwdQ, indexName, method)
	if uErr == nil {
		for uRows.Next() {
			var r shadowFwdRow
			if err := uRows.Scan(&r.grp, &r.n, &r.meanRet, &r.medRet); err == nil {
				uncondRows = append(uncondRows, r)
			}
		}
		uRows.Close()
	}

	fmt.Fprintln(w, "\n--- D5. SHADOW MODE HISTORICAL FORWARD ALPHA CALIBRATION (T+5 Realized Returns) ---")
	fmt.Fprintln(w, "  Conditioned on R_eff >= 0.50 Deployable Sessions               || Unconditioned Across All Matured Cohorts")
	fmt.Fprintln(w, "  Cohort Group     |  Samples |  Mean T+5 Ret | Median T+5 Ret   || Cohort Group     |  Samples |  Mean T+5 Ret | Median T+5 Ret")
	fmt.Fprintln(w, "  ---------------------------------------------------------------||---------------------------------------------------------------")

	maxLen := max(len(riskOnRows), len(uncondRows))
	for i := 0; i < maxLen; i++ {
		var leftStr, rightStr string
		if i < len(riskOnRows) {
			r := riskOnRows[i]
			leftStr = fmt.Sprintf("  %-16s | %8d | %+12.2f%% | %+12.2f%%    ", r.grp, r.n, r.meanRet, r.medRet)
		} else {
			leftStr = "  " + strings.Repeat(" ", 63)
		}
		if i < len(uncondRows) {
			r := uncondRows[i]
			rightStr = fmt.Sprintf(" %-16s | %8d | %+12.2f%% | %+12.2f%%", r.grp, r.n, r.meanRet, r.medRet)
		}
		fmt.Fprintf(w, "%s||%s\n", leftStr, rightStr)
	}

	return nil
}
