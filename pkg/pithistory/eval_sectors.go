package pithistory

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strings"
)

// AnalyzeQuantiles computes empirical score quantiles and pillar averages across historical runs (Section 3).
func (p *DB) AnalyzeQuantiles(ctx context.Context, indexName, method string, runs []RunSummaryRow) (*QuantilesReport, error) {
	indexName = NormalizeIndexName(indexName)
	report := &QuantilesReport{}

	for _, r := range slices.Backward(runs) {
		q := `
SELECT 
    COALESCE(quantile_cont(raw_score, 0.90), 0.0),
    COALESCE(quantile_cont(raw_score, 0.75), 0.0),
    COALESCE(quantile_cont(raw_score, 0.50), 0.0),
    COALESCE(quantile_cont(raw_score, 0.40), 0.0),
    COALESCE(quantile_cont(raw_score, 0.25), 0.0),
    COALESCE(AVG(composite_rs), 0.0),
    COALESCE(AVG(vcp_ratio), 0.0),
    COALESCE(AVG(rvol_z_score), 0.0),
    COALESCE(AVG(delivery_delta), 0.0)
FROM v_pit_candidate_scores
WHERE as_of_date = ? AND index_name = ? AND method = ? AND passed_stage1 = true;
`
		var p90, p75, p50, p40, p25, avgRS, avgVCP, avgRVOL, avgDeliv float64
		if err := p.db.QueryRowContext(ctx, q, r.AsOfDate, indexName, method).Scan(
			&p90, &p75, &p50, &p40, &p25, &avgRS, &avgVCP, &avgRVOL, &avgDeliv,
		); err == nil {
			report.Historical = append(report.Historical, QuantileAverages{
				AsOfDate: r.AsOfDate,
				P90:      p90,
				P75:      p75,
				P50:      p50,
				P40:      p40,
				P25:      p25,
				AvgRS:    avgRS,
				AvgVCP:   avgVCP,
				AvgRVOL:  avgRVOL,
				AvgDeliv: avgDeliv,
			})
		}
	}

	return report, nil
}

// RenderQuantilesReport formats Section 3 output to an io.Writer.
func RenderQuantilesReport(w io.Writer, report *QuantilesReport) {
	fmt.Fprintln(w, "\n--- 3. CROSS-SECTIONAL SCORE QUANTILES & PILLAR AVERAGES (Stage-1 Survivors) ---")
	fmt.Fprintf(w, "%-12s | %-6s | %-6s | %-6s | %-6s | %-6s | %-8s | %-8s | %-8s | %-9s\n",
		"As-Of Date", "P90", "P75", "P50", "P40", "P25", "Avg RS", "Avg VCP", "Avg RVOL", "Avg DelivΔ")
	fmt.Fprintln(w, "-----------------------------------------------------------------------------------------------------------------------")

	for _, item := range report.Historical {
		fmt.Fprintf(w, "%-12s | %6.1f | %6.1f | %6.1f | %6.1f | %6.1f | %+7.1f%% | %8.2f | %+8.2f | %+8.1f%%\n",
			item.AsOfDate, item.P90, item.P75, item.P50, item.P40, item.P25, item.AvgRS*100.0, item.AvgVCP, item.AvgRVOL, item.AvgDeliv*100.0)
	}
}

// AnalyzeSectorDefense audits sector concentration and counterfactual relaxed portfolio allocation (Section 4).
func (p *DB) AnalyzeSectorDefense(ctx context.Context, indexName, method string, latestRun *RunSummaryRow) (*SectorDefenseReport, error) {
	indexName = NormalizeIndexName(indexName)
	report := &SectorDefenseReport{
		AsOfDate:          latestRun.AsOfDate,
		SelectedCount:     latestRun.SelectedCount,
		CashPreservation:  latestRun.SelectedCount == 0,
		RegimeMultiplier:  latestRun.RegimeMultiplier,
		Hurdle:            30.0 / latestRun.RegimeMultiplier,
		Stage1Survivors:   latestRun.Stage1Survivors,
	}

	sectorQuery := `
SELECT 
    COALESCE(NULLIF(sector, ''), 'Unknown') as sec,
    COUNT(*) as survivor_cnt,
    SUM(CASE WHEN selected THEN 1 ELSE 0 END) as sel_cnt,
    COALESCE(SUM(final_weight), 0.0) * 100.0 as tot_weight
FROM v_pit_candidate_scores
WHERE as_of_date = ? AND index_name = ? AND method = ? AND passed_stage1 = true
GROUP BY sec
ORDER BY tot_weight DESC, survivor_cnt DESC;
`
	sectorRows, err := p.db.QueryContext(ctx, sectorQuery, latestRun.AsOfDate, indexName, method)
	if err != nil {
		return nil, fmt.Errorf("querying sector defense: %w", err)
	}
	defer sectorRows.Close()

	for sectorRows.Next() {
		var sec string
		var survCnt, selCnt int
		var totWeight float64
		if err := sectorRows.Scan(&sec, &survCnt, &selCnt, &totWeight); err == nil {
			capState := "Within Limits"
			if totWeight >= 24.9 {
				capState = "Capped at 25.0%"
			}
			report.Sectors = append(report.Sectors, SectorDefenseItem{
				Sector:        sec,
				Stage1Count:   survCnt,
				SelectedCount: selCnt,
				TotalWeight:   totWeight,
				CapState:      capState,
			})
		}
	}

	if latestRun.SelectedCount == 0 {
		hypoQuery := fmt.Sprintf(`
%s,
survivor_scores AS (
    SELECT 
        ticker,
        sector,
        raw_score,
        effective_score,
        vcp_ratio,
        delivery_delta,
        as_of_date
    FROM v_pit_candidate_scores
    WHERE index_name = ? AND method = ? AND passed_stage1 = true AND (data_fetch_failed = false OR data_fetch_failed IS NULL)
),
aligned AS (
    SELECT 
        s0.ticker,
        COALESCE(NULLIF(s0.sector, ''), 'Unknown') AS sec,
        s0.raw_score,
        s0.effective_score,
        s0.raw_score - s1.raw_score AS delta_1d,
        s0.raw_score - s3.raw_score AS delta_3d,
        s0.vcp_ratio,
        s0.delivery_delta
    FROM survivor_scores s0
    CROSS JOIN t_dates d
    LEFT JOIN survivor_scores s1 ON s0.ticker = s1.ticker AND s1.as_of_date = d.d_t1
    LEFT JOIN survivor_scores s3 ON s0.ticker = s3.ticker AND s3.as_of_date = d.d_t3
    WHERE s0.as_of_date = d.d_t0
),
unquarantined AS (
    SELECT 
        ticker, sec, raw_score, effective_score,
        ROW_NUMBER() OVER (PARTITION BY sec ORDER BY raw_score DESC) as sec_rank
    FROM aligned
    WHERE %s
),
filtered_pool AS (
    SELECT ticker, sec, raw_score, effective_score
    FROM unquarantined
    WHERE sec_rank <= 1
    ORDER BY raw_score DESC
    LIMIT 5
)
SELECT 
    ticker, sec, raw_score, effective_score,
    ROUND(100.0 / NULLIF(COUNT(*) OVER (), 0), 1) as equal_weight
FROM filtered_pool
ORDER BY raw_score DESC;
`, SQLTrajectoryDatesCTE(), SQLNotQuarantinedPredicate("delta_1d", "delta_3d", "vcp_ratio", "delivery_delta"))

		hRows, hErr := p.db.QueryContext(ctx, hypoQuery, indexName, method, latestRun.AsOfDate, indexName, method)
		if hErr == nil {
			rank := 1
			for hRows.Next() {
				var t, s string
				var rs, es, wt float64
				if err := hRows.Scan(&t, &s, &rs, &es, &wt); err == nil {
					effScore := rs * latestRun.RegimeMultiplier
					report.CounterfactualTop5 = append(report.CounterfactualTop5, CounterfactualCandidate{
						Rank:           rank,
						Ticker:         t,
						Sector:         formatConciseSector(s),
						RawScore:       rs,
						EffectiveScore: effScore,
						HypoWeight:     wt,
						Status:         "[COUNTERFACTUAL]",
					})
					rank++
				}
			}
			hRows.Close()

			// Sector cap skip attribution
			skipQ := fmt.Sprintf(`
%s,
survivor_scores AS (
    SELECT 
        ticker,
        sector,
        raw_score,
        effective_score,
        vcp_ratio,
        delivery_delta,
        as_of_date
    FROM v_pit_candidate_scores
    WHERE index_name = ? AND method = ? AND passed_stage1 = true AND (data_fetch_failed = false OR data_fetch_failed IS NULL)
),
aligned AS (
    SELECT 
        s0.ticker,
        COALESCE(NULLIF(s0.sector, ''), 'Unknown') AS sec,
        s0.raw_score,
        s0.raw_score - s1.raw_score AS delta_1d,
        s0.raw_score - s3.raw_score AS delta_3d,
        s0.vcp_ratio,
        s0.delivery_delta
    FROM survivor_scores s0
    CROSS JOIN t_dates d
    LEFT JOIN survivor_scores s1 ON s0.ticker = s1.ticker AND s1.as_of_date = d.d_t1
    LEFT JOIN survivor_scores s3 ON s0.ticker = s3.ticker AND s3.as_of_date = d.d_t3
    WHERE s0.as_of_date = d.d_t0
),
unquarantined AS (
    SELECT 
        ticker, sec, raw_score,
        ROW_NUMBER() OVER (ORDER BY raw_score DESC) as overall_rank,
        ROW_NUMBER() OVER (PARTITION BY sec ORDER BY raw_score DESC) as sec_rank
    FROM aligned
    WHERE %s
)
SELECT 
    r.ticker, 
    r.sec, 
    r.raw_score, 
    r.overall_rank,
    w.ticker AS winner_ticker,
    w.overall_rank AS winner_overall_rank
FROM unquarantined r
JOIN unquarantined w ON r.sec = w.sec AND w.sec_rank = 1
WHERE r.sec_rank > 1 AND r.overall_rank <= 8
ORDER BY r.overall_rank ASC;
`, SQLTrajectoryDatesCTE(), SQLNotQuarantinedPredicate("delta_1d", "delta_3d", "vcp_ratio", "delivery_delta"))

			skipRows, skErr := p.db.QueryContext(ctx, skipQ, indexName, method, latestRun.AsOfDate, indexName, method)
			if skErr == nil {
				secWinners := make(map[string]string)
				secSkipped := make(map[string][]string)
				for skipRows.Next() {
					var st, ssec, wt string
					var srs float64
					var sor, wor int
					if err := skipRows.Scan(&st, &ssec, &srs, &sor, &wt, &wor); err == nil {
						cleanT := strings.TrimPrefix(st, "NSE:")
						cleanT = strings.TrimPrefix(cleanT, "BSE:")
						cleanW := strings.TrimPrefix(wt, "NSE:")
						cleanW = strings.TrimPrefix(cleanW, "BSE:")
						secName := formatConciseSector(ssec)
						report.SkippedNames = append(report.SkippedNames, fmt.Sprintf("%s (#%d, %.1fpt, %s)", cleanT, sor, srs, secName))
						secWinners[secName] = fmt.Sprintf("#%d %s", wor, cleanW)
						secSkipped[secName] = append(secSkipped[secName], cleanT)
					}
				}
				skipRows.Close()

				for secName, skippedList := range secSkipped {
					winner := secWinners[secName]
					report.CapExplanations = append(report.CapExplanations, fmt.Sprintf("%s skipped because %s cap is fulfilled by %s", strings.Join(skippedList, " & "), secName, winner))
				}
			}
		}
	}

	return report, nil
}

// RenderSectorDefenseReport formats Section 4 output to an io.Writer.
func RenderSectorDefenseReport(w io.Writer, report *SectorDefenseReport) {
	fmt.Fprintf(w, "\n--- 4. SECTOR CONCENTRATION & SECTOR CAP DEFENSE (%s) ---\n", report.AsOfDate)
	if report.CashPreservation {
		fmt.Fprintf(w, "  * Portfolio Allocation State: 100%% Cash Preservation (0 stocks selected under Regime R=%.4f, Hurdle=%.1f pt)\n",
			report.RegimeMultiplier, report.Hurdle)
		fmt.Fprintf(w, "  * Sector Distribution of Qualified Stage-1 Survivors (%d stocks):\n", report.Stage1Survivors)
	} else {
		fmt.Fprintf(w, "  * Portfolio Allocation State: %d Active Holdings (Max 25%% per sector):\n", report.SelectedCount)
	}

	if len(report.Sectors) > 0 {
		fmt.Fprintf(w, "  %-25s | %-12s | %-12s | %-14s | %-15s\n", "Sector", "Stage-1 Pool", "Selected", "Allocated Wt", "Sector Cap State")
		fmt.Fprintln(w, "  -----------------------------------------------------------------------------------------")
		for _, item := range report.Sectors {
			fmt.Fprintf(w, "  %-25s | %12d | %12d | %13.2f%% | %-15s\n", item.Sector, item.Stage1Count, item.SelectedCount, item.TotalWeight, item.CapState)
		}
	}

	if report.CashPreservation && len(report.CounterfactualTop5) > 0 {
		fmt.Fprintln(w, "\n  [UNCONSTRAINED COUNTERFACTUAL PORTFOLIO — DISPLAY-ONLY / NOT TRADED]")
		fmt.Fprintln(w, "  Theoretical Top-5 selection if Macro Regime Gate were relaxed (Illustrative 1 stock / 20.0% cap per sector):")
		fmt.Fprintf(w, "  %-4s | %-15s | %-18s | %-10s | %-12s | %-12s | %s\n",
			"Rank", "Ticker", "Sector", "Raw Score", "Eff (Raw×R)", "Hypo Wt", "Status")
		fmt.Fprintln(w, "  ---------------------------------------------------------------------------------------------------------")
		for _, cand := range report.CounterfactualTop5 {
			fmt.Fprintf(w, "  #%-3d | %-15s | %-18s | %8.1fpt | %9.1fpt | %11.1f%% | [COUNTERFACTUAL]\n",
				cand.Rank, cand.Ticker, cand.Sector, cand.RawScore, cand.EffectiveScore, cand.HypoWeight)
		}
		fmt.Fprintln(w, "  * NOTE: Zero capital allocated. Production database pit_holdings records 0 active holdings.")
		fmt.Fprintf(w, "  * Eff (Raw×R) = Raw Score × R_eff (%.4f) vs 30.0pt base hurdle under binary policy (Quarantined candidates disqualified).\n", report.RegimeMultiplier)

		if len(report.SkippedNames) > 0 {
			fmt.Fprintln(w, "  * Sector Cap Allocation Rule (Max 1 stock / 20.0% weight per sector in Top 5):")
			fmt.Fprintf(w, "    -> Skipped higher-scoring names: %s\n", strings.Join(report.SkippedNames, " | "))
			if len(report.CapExplanations) > 0 {
				fmt.Fprintf(w, "    -> %s.\n", strings.Join(report.CapExplanations, "; "))
			}
		}
		fmt.Fprintln(w, "  * Counterfactual uses 1-stock/sector cap for display clarity; live engine permits up to 3 stocks/sector (25% cap).")
	}
}

// PrintSectorDefenseSection executes AnalyzeQuantiles & AnalyzeSectorDefense and renders them.
func (p *DB) PrintSectorDefenseSection(ctx context.Context, indexName, method string, runs []RunSummaryRow, latestRun *RunSummaryRow, w io.Writer) (*QuantilesReport, *SectorDefenseReport, error) {
	qReport, err := p.AnalyzeQuantiles(ctx, indexName, method, runs)
	if err == nil {
		RenderQuantilesReport(w, qReport)
	}
	sReport, sErr := p.AnalyzeSectorDefense(ctx, indexName, method, latestRun)
	if sErr == nil {
		RenderSectorDefenseReport(w, sReport)
	}
	return qReport, sReport, err
}
