package pithistory

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strconv"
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

	hypoQuery := fmt.Sprintf(`
%s,
survivor_scores AS (
    SELECT 
        ticker,
        sector,
        raw_score,
        COALESCE(NULLIF(smoothed_score, 0.0), raw_score) AS smoothed_score,
        effective_score,
        vcp_ratio,
        composite_rs,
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
        s0.smoothed_score,
        s0.effective_score,
        s0.raw_score - s1.raw_score AS delta_1d,
        s0.raw_score - s3.raw_score AS delta_3d,
        s0.vcp_ratio,
        s0.composite_rs,
        s0.delivery_delta
    FROM survivor_scores s0
    CROSS JOIN t_dates d
    LEFT JOIN survivor_scores s1 ON s0.ticker = s1.ticker AND s1.as_of_date = d.d_t1
    LEFT JOIN survivor_scores s3 ON s0.ticker = s3.ticker AND s3.as_of_date = d.d_t3
    WHERE s0.as_of_date = d.d_t0
),
unquarantined AS (
    SELECT 
        ticker, sec, raw_score, smoothed_score, effective_score,
        ROW_NUMBER() OVER (PARTITION BY sec ORDER BY raw_score DESC) as sec_rank
    FROM aligned
    WHERE %s
      AND NOT (vcp_ratio > 0.85 AND COALESCE(composite_rs, 0.0) < 0.30)
),
filtered_pool AS (
    SELECT ticker, sec, raw_score, smoothed_score, effective_score
    FROM unquarantined
    WHERE sec_rank <= 1
    ORDER BY raw_score DESC
    LIMIT 5
)
SELECT 
    ticker, sec, raw_score, smoothed_score, effective_score,
    ROUND(100.0 / NULLIF(COUNT(*) OVER (), 0), 1) as equal_weight
FROM filtered_pool
ORDER BY raw_score DESC;
`, SQLTrajectoryDatesCTE(), SQLNotQuarantinedPredicate("delta_1d", "delta_3d", "vcp_ratio", "delivery_delta"))

		hRows, hErr := p.db.QueryContext(ctx, hypoQuery, indexName, method, latestRun.AsOfDate, indexName, method)
		if hErr == nil {
			rank := 1
			rEff := latestRun.RegimeMultiplier
			if rEff <= 0 {
				rEff = 0.79
			}
			spotHurdle := 30.0 / rEff
			for hRows.Next() {
				var t, s string
				var rs, ss, es, wt float64
				if err := hRows.Scan(&t, &s, &rs, &ss, &es, &wt); err == nil {
					effScore := rEff * ss
					spotGap := rs - spotHurdle
					effGap := effScore - 30.0

					disqual := "QUALIFIED"
					passesSpot := rs >= (spotHurdle - 1e-9)
					passesEff := effScore >= (30.0 - 1e-9)
					if !passesSpot && !passesEff {
						disqual = "DUAL-DEFICIT"
					} else if !passesSpot {
						disqual = "SPOT-DEFICIT"
					} else if !passesEff {
						disqual = "EFF-DEFICIT"
					}

					report.CounterfactualTop5 = append(report.CounterfactualTop5, CounterfactualCandidate{
						Rank:           rank,
						Ticker:         t,
						Sector:         formatConciseSector(s),
						RawScore:       rs,
						SmoothedScore:  ss,
						EffectiveScore: effScore,
						SpotHurdle:     spotHurdle,
						SpotGap:        spotGap,
						EffGap:         effGap,
						DisqualReason:  disqual,
						HurdleGap:      spotGap,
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
        composite_rs,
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
        s0.composite_rs,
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
      AND NOT (vcp_ratio > 0.85 AND COALESCE(composite_rs, 0.0) < 0.30)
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
WHERE r.sec_rank > 1 AND r.overall_rank <= 5
ORDER BY r.overall_rank ASC;
`, SQLTrajectoryDatesCTE(), SQLNotQuarantinedPredicate("delta_1d", "delta_3d", "vcp_ratio", "delivery_delta"))

			skipRows, skErr := p.db.QueryContext(ctx, skipQ, indexName, method, latestRun.AsOfDate, indexName, method)
			if skErr == nil {
				secWinners := make(map[string]string)
				secSkipped := make(map[string][]string)
				var secOrder []string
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
						if len(secSkipped[secName]) == 0 {
							secOrder = append(secOrder, secName)
						}
						shortSec := secName
						if shortSec == "Technology" {
							shortSec = "Tech"
						}
						secSkipped[secName] = append(secSkipped[secName], fmt.Sprintf("%s (#%d raw, %.1fpt, %s)", cleanT, sor, srs, shortSec))
					}
				}
				skipRows.Close()

				for _, secName := range secOrder {
					skippedList := secSkipped[secName]
					winner := secWinners[secName]
					report.CapExplanations = append(report.CapExplanations, fmt.Sprintf("%s capped by %s", strings.Join(skippedList, " & "), winner))
				}
			}

			// Query unified sector data (merging legacy pool with shadow pool rescues)
			uniQ := `
SELECT 
    sector,
    COUNT(CASE WHEN shadow_stage1_pass THEN 1 END) as total_shadow_pool,
    COUNT(CASE WHEN legacy_stage1_pass THEN 1 END) as legacy_pool,
    COUNT(CASE WHEN divergence_type = 'RESCUED' THEN 1 END) as rescued_pool
FROM stage1_shadow_results
WHERE as_of_date = ? AND index_name = ? AND method = ? AND (shadow_stage1_pass = true OR legacy_stage1_pass = true)
GROUP BY sector
ORDER BY legacy_pool DESC, total_shadow_pool DESC;
`
			uniRows, uErr := p.db.QueryContext(ctx, uniQ, latestRun.AsOfDate, indexName, method)
			if uErr == nil {
				for uniRows.Next() {
					var sec string
					var totShadow, legPool, resPool int
					if err := uniRows.Scan(&sec, &totShadow, &legPool, &resPool); err == nil {
						maxAlloc := min(totShadow, 3)
						excess := max(totShadow-3, 0)
						capState := "Within Limits"
						report.UnifiedSectors = append(report.UnifiedSectors, UnifiedSectorItem{
							Sector:         sec,
							LegacyPool:     legPool,
							ShadowPool:     totShadow,
							Rescued:        resPool,
							Selected:       0,
							AllocatedWt:    0.0,
							MaxAlloc:       maxAlloc,
							ExcessAbsorbed: excess,
							CapState:       capState,
						})
					}
				}
				uniRows.Close()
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

// RenderQuantilesSectionC6 renders Part C6 with rolling window truncation and P90-P50 column.
func RenderQuantilesSectionC6(w io.Writer, report *QuantilesReport, fullHistory bool) {
	if report == nil {
		return
	}
	if fullHistory || len(report.Historical) <= 15 {
		fmt.Fprintln(w, "\n--- C6. CROSS-SECTIONAL SCORE QUANTILES & PILLAR AVERAGES ---")
	} else {
		fmt.Fprintln(w, "\n--- C6. CROSS-SECTIONAL SCORE QUANTILES & PILLAR AVERAGES (Anchor + Rolling 15-Session Window) ---")
	}
	fmt.Fprintf(w, "%-12s | %-6s | %-6s | %-6s | %-6s | %-6s | %-7s | %-8s | %-8s | %-8s | %s\n",
		"As-Of Date", "P90", "P75", "P50", "P40", "P25", "P90-P50", "Avg RS", "Avg VCP", "Avg RVOL", "Avg DelivΔ")
	fmt.Fprintln(w, "-----------------------------------------------------------------------------------------------------------------------")

	if fullHistory || len(report.Historical) <= 16 {
		for _, item := range report.Historical {
			p90Val, _ := strconv.ParseFloat(fmt.Sprintf("%.1f", item.P90), 64)
			p50Val, _ := strconv.ParseFloat(fmt.Sprintf("%.1f", item.P50), 64)
			p90p50 := p90Val - p50Val
			fmt.Fprintf(w, "%-12s | %6.1f | %6.1f | %6.1f | %6.1f | %6.1f | %7.1f | %+7.1f%% | %8.2f | %+8.2f | %+8.1f%%\n",
				item.AsOfDate, item.P90, item.P75, item.P50, item.P40, item.P25, p90p50, item.AvgRS*100.0, item.AvgVCP, item.AvgRVOL, item.AvgDeliv*100.0)
		}
	} else {
		// First anchor row
		first := report.Historical[0]
		p90FirstVal, _ := strconv.ParseFloat(fmt.Sprintf("%.1f", first.P90), 64)
		p50FirstVal, _ := strconv.ParseFloat(fmt.Sprintf("%.1f", first.P50), 64)
		p90p50First := p90FirstVal - p50FirstVal
		fmt.Fprintf(w, "%-12s | %6.1f | %6.1f | %6.1f | %6.1f | %6.1f | %7.1f | %+7.1f%% | %8.2f | %+8.2f | %+8.1f%% [Anchor]\n",
			first.AsOfDate, first.P90, first.P75, first.P50, first.P40, first.P25, p90p50First, first.AvgRS*100.0, first.AvgVCP, first.AvgRVOL, first.AvgDeliv*100.0)
		omitted := len(report.Historical) - 1 - 15
		fmt.Fprintf(w, "... (%d intermediate sessions omitted in daily view; pass --full-history for all %d runs) ...\n", omitted, len(report.Historical))
		for i := len(report.Historical) - 16; i < len(report.Historical); i++ {
			item := report.Historical[i]
			p90Val, _ := strconv.ParseFloat(fmt.Sprintf("%.1f", item.P90), 64)
			p50Val, _ := strconv.ParseFloat(fmt.Sprintf("%.1f", item.P50), 64)
			p90p50 := p90Val - p50Val
			fmt.Fprintf(w, "%-12s | %6.1f | %6.1f | %6.1f | %6.1f | %6.1f | %7.1f | %+7.1f%% | %8.2f | %+8.2f | %+8.1f%%\n",
				item.AsOfDate, item.P90, item.P75, item.P50, item.P40, item.P25, p90p50, item.AvgRS*100.0, item.AvgVCP, item.AvgRVOL, item.AvgDeliv*100.0)
		}
	}
}

// RenderCounterfactualTop5B2 renders Part B2: Unconstrained Counterfactual Top-5 Queue.
func RenderCounterfactualTop5B2(w io.Writer, report *SectorDefenseReport, launchpadStates map[string]string) {
	if report == nil {
		return
	}
	fmt.Fprintln(w, "\n--- B2. UNCONSTRAINED COUNTERFACTUAL TOP-5 QUEUE (Next-In-Line Deployment Portfolio) ---")
	if len(report.CounterfactualTop5) == 0 {
		fmt.Fprintln(w, "No candidates eligible for counterfactual deployment (100% Cash Preservation / 0 passing dual gate).")
		return
	}
	fmt.Fprintln(w, "Theoretical Top-5 selection if Macro Regime Gate were relaxed today (Illustrative 1 stock / 20.0% cap per sector):")
	fmt.Fprintf(w, "  %-4s | %-15s | %-18s | %-8s | %-8s | %-8s | %-11s | %-9s | %-13s | %-15s | %s\n",
		"Rank", "Ticker", "Sector", "S_raw", "S_smooth", "S_eff", "Spot Hurdle", "Spot Gap", "Dual-Gate", "Launchpad State", "Status")
	fmt.Fprintln(w, "  -----------------------------------------------------------------------------------------------------------------------------------------------------------------")
	for _, cand := range report.CounterfactualTop5 {
		lpState := cand.LaunchpadState
		if launchpadStates != nil && launchpadStates[cand.Ticker] != "" {
			lpState = launchpadStates[cand.Ticker]
		}
		if lpState == "" {
			lpState = "UNFORMED"
		}
		displayLPState := lpState
		statusStr := "[COUNTERFACTUAL]"
		if lpState == "QUARANTINE" {
			displayLPState = "🛑 QUARANTINE"
			statusStr = "[QUARANTINE VETO]"
		}
		cleanSector := cand.Sector
		if cleanSector == "Communication" {
			cleanSector = "Communication"
		}
		spotHurdle := cand.SpotHurdle
		if spotHurdle <= 0 {
			spotHurdle = report.Hurdle
		}
		spotGap := cand.SpotGap
		if spotGap == 0 && spotHurdle > 0 {
			spotGap = cand.RawScore - spotHurdle
		}
		smScore := cand.SmoothedScore
		if smScore == 0 {
			smScore = cand.RawScore
		}
		effScore := cand.EffectiveScore
		if effScore == 0 && report.Hurdle > 0 {
			effScore = (30.0 / report.Hurdle) * smScore
		}
		disqual := cand.DisqualReason
		if disqual == "" {
			if spotGap < 0 && effScore < 30.0 {
				disqual = "DUAL-DEFICIT"
			} else if spotGap < 0 {
				disqual = "SPOT-DEFICIT"
			} else if effScore < 30.0 {
				disqual = "EFF-DEFICIT"
			} else {
				disqual = "QUALIFIED"
			}
		}
		fmt.Fprintf(w, "  #%-3d | %-15s | %-18s | %6.1fpt | %6.1fpt  | %6.1fpt  | %8.2fpt   | %+6.1fpt  | %-13s | %-15s | %s\n",
			cand.Rank, cand.Ticker, cleanSector, cand.RawScore, smScore, effScore, spotHurdle, spotGap, disqual, displayLPState, statusStr)
	}

	if len(report.SkippedNames) > 0 {
		fmt.Fprintln(w, "  * Sector Cap Displacement (1-stock/sector display rule; live engine permits up to 3 stocks/sector at 25% cap):")
		if len(report.CapExplanations) > 0 {
			for i, exp := range report.CapExplanations {
				prefix := "    -> "
				if i > 0 {
					prefix = "       "
				}
				suffix := ";"
				if i == len(report.CapExplanations)-1 {
					suffix = "."
				}
				if i == 0 {
					fmt.Fprintf(w, "%sSkipped higher-scoring names: %s%s\n", prefix, exp, suffix)
				} else {
					fmt.Fprintf(w, "%s%s%s\n", prefix, exp, suffix)
				}
			}
		}
	}
}

// RenderUnifiedSectorSectionC4 renders Part C4: Unified Sector Concentration & Cap Defense Audit.
func RenderUnifiedSectorSectionC4(w io.Writer, report *SectorDefenseReport) {
	if report == nil {
		return
	}
	fmt.Fprintf(w, "\n--- C4. UNIFIED SECTOR CONCENTRATION & CAP DEFENSE AUDIT (Legacy & Shadow Pools) ---\n")
	allocState := "100% Cash Preservation"
	if !report.CashPreservation && report.SelectedCount > 0 {
		allocState = fmt.Sprintf("%d Selected (Open + Pending T+1)", report.SelectedCount)
	}
	fmt.Fprintf(w, "  * Portfolio Allocation State: %s (MaxStocksPerSector = 3 | MaxSectorWeightCap = 25.0%%)\n", allocState)
	if len(report.UnifiedSectors) > 0 {
		fmt.Fprintf(w, "  %-25s | %11s | %11s | %7s | %8s | %12s | %9s | %15s | %s\n",
			"Sector", "Legacy Pool", "Shadow Pool", "Rescued", "Selected", "Allocated Wt", "Max Alloc", "Excess Absorbed", "Cap State")
		fmt.Fprintln(w, "  -----------------------------------------------------------------------------------------------------------------------------------------")
		for _, item := range report.UnifiedSectors {
			fmt.Fprintf(w, "  %-25s | %11d | %11d | %7d | %8d | %11.2f%% | %9d | %15d | %s\n",
				item.Sector, item.LegacyPool, item.ShadowPool, item.Rescued, item.Selected, item.AllocatedWt, item.MaxAlloc, item.ExcessAbsorbed, item.CapState)
		}
	}
}
