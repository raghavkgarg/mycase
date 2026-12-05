package pithistory

import (
	"context"
	"fmt"
	"io"
)

// AnalyzeAttrition computes hard filter attrition bottlenecks and elimination categories (Section 1).
func (p *DB) AnalyzeAttrition(ctx context.Context, asOfDate, indexName, method string, totalCandidates, stage1Survivors int) (*AttritionReport, error) {
	indexName = NormalizeIndexName(indexName)
	eliminatedTotal := totalCandidates - stage1Survivors
	elimPct := 0.0
	if totalCandidates > 0 {
		elimPct = float64(eliminatedTotal) * 100.0 / float64(totalCandidates)
	}

	report := &AttritionReport{
		AsOfDate:          asOfDate,
		TotalConstituents: totalCandidates,
		Stage1Survivors:   stage1Survivors,
		EliminatedTotal:   eliminatedTotal,
		PassRate:          100.0 - elimPct,
		ElimRate:          elimPct,
	}

	var prevDate string
	_ = p.db.QueryRowContext(ctx, `
SELECT d::VARCHAR FROM trading_days 
WHERE seq = (SELECT seq FROM trading_days WHERE d = ?) - 1;
`, asOfDate).Scan(&prevDate)

	radarReport, _, rErr := p.AnalyzeNearMissRadar(ctx, asOfDate, prevDate, indexName, method)
	if rErr == nil && radarReport != nil {
		report.NearMissCount = len(radarReport.Candidates)
	} else {
		nearMissQ := fmt.Sprintf(`
SELECT COUNT(*) 
FROM v_pit_candidate_scores 
WHERE as_of_date = ? AND index_name = ? AND method = ? 
  AND passed_stage1 = false 
  AND (delivery_delta >= %.2f OR (delivery_delta >= %.2f AND vcp_ratio <= %.2f))
  AND composite_rs >= 0.0;
`, RadarDelivCoilThreshold, RadarDelivBaseThreshold, RadarVCPThreshold)
		_ = p.db.QueryRowContext(ctx, nearMissQ, asOfDate, indexName, method).Scan(&report.NearMissCount)
	}

	rejectionQuery := `
SELECT 
    CASE 
        WHEN (data_fetch_failed = true OR rejection_reason LIKE 'DATA_FETCH_FAILED%' OR rejection_reason LIKE '%Missing fundamental%' OR rejection_reason IS NULL OR rejection_reason = '')
             AND ticker NOT IN (` + DataHealthExemptionsSQL + `) THEN 'Data Fetch Failed (Upstream Drop)'
        WHEN ticker IN (` + StructuralREITExemptionsSQL + `) THEN 'Structural Exemption (REIT / InvIT)'
        WHEN ticker = 'CASH_RESERVE' THEN 'Synthetic Cash Reserve (Exempt)'
        WHEN rejection_reason LIKE 'Below 200-Day SMA%' OR rejection_reason LIKE '%Downtrend%' THEN 'Downtrend (< 200-Day SMA)'
        WHEN rejection_reason LIKE 'Low ROCE%' OR rejection_reason LIKE '%ROCE%' OR rejection_reason LIKE '%Capital Efficiency%' THEN 'Low ROCE (< 12%)'
        WHEN rejection_reason LIKE '%52-Week High%' THEN 'Far from 52W High (< 85%)'
        WHEN rejection_reason LIKE 'Base duration%' THEN 'Base Duration (< 4 Wks in Zone)'
        WHEN rejection_reason LIKE '%Cash Flow%' OR rejection_reason LIKE '%CFO/PAT%' OR rejection_reason LIKE '%Cash Conversion%' THEN 'Weak Cash Conversion (CFO < 0.25 × PAT or CFO <= 0)'
        WHEN rejection_reason LIKE '%Financial Services%' OR rejection_reason LIKE '%Financial ROE%' OR rejection_reason LIKE '%Banking%' THEN 'Financial Services Gated (ROE/RS)'
        WHEN rejection_reason LIKE '%promoter stake%' OR rejection_reason LIKE '%Low Promoter%' THEN 'Low Promoter Stake (< 25%)'
        WHEN rejection_reason LIKE '%Pledg%' THEN 'High Promoter Pledging (> 20%)'
        WHEN rejection_reason LIKE '%Margin%' THEN 'Operating Margin Deterioration'
        WHEN rejection_reason LIKE '%DSO%' OR rejection_reason LIKE '%Working Capital%' THEN 'Working Capital Deterioration (DSO)'
        WHEN rejection_reason LIKE '%Debt/Equity%' THEN 'High Debt/Equity (>= 1.5)'
        WHEN rejection_reason LIKE '%Interest Coverage%' THEN 'Low Interest Coverage (< 3.0)'
        WHEN rejection_reason LIKE '%Market Cap%' THEN 'Market Cap Bounds'
        WHEN rejection_reason LIKE '%ADV%' THEN 'Low Liquidity (ADV < 1Cr)'
        WHEN rejection_reason LIKE '%Earnings%' THEN 'Earnings Event Blackout (±5 Days)'
        ELSE 'Other Hard Filter'
    END AS cat,
    COUNT(*) as cnt
FROM v_pit_candidate_scores
WHERE as_of_date = ? AND index_name = ? AND method = ? AND passed_stage1 = false
GROUP BY cat
ORDER BY cnt DESC, CASE cat 
    WHEN 'Financial Services Gated (ROE/RS)' THEN 1 
    WHEN 'Low Promoter Stake (< 25%)' THEN 2 
    WHEN 'Low Interest Coverage (< 3.0)' THEN 3 
    WHEN 'High Debt/Equity (>= 1.5)' THEN 4 
    ELSE 5 
END ASC;
`
	rejectionRows, err := p.db.QueryContext(ctx, rejectionQuery, asOfDate, indexName, method)
	if err != nil {
		return nil, fmt.Errorf("querying rejection bottlenecks: %w", err)
	}
	defer rejectionRows.Close()

	for rejectionRows.Next() {
		var cat string
		var cnt int
		if err := rejectionRows.Scan(&cat, &cnt); err == nil {
			pctElim := 0.0
			if eliminatedTotal > 0 {
				pctElim = float64(cnt) * 100.0 / float64(eliminatedTotal)
			}
			pctTotal := 0.0
			if totalCandidates > 0 {
				pctTotal = float64(cnt) * 100.0 / float64(totalCandidates)
			}
			if cat == "Data Fetch Failed (Upstream Drop)" {
				report.MissingDataCount = cnt
			}
			report.Breakdown = append(report.Breakdown, AttritionItem{
				Category:      cat,
				Count:         cnt,
				PctEliminated: pctElim,
				PctTotalPool:  pctTotal,
			})
		}
	}

	return report, nil
}

// RenderAttritionReport formats and renders the attrition analysis to an io.Writer (legacy Section 1).
func RenderAttritionReport(w io.Writer, r *AttritionReport) {
	fmt.Fprintf(w, "\n--- 1. STAGE-1 HARD FILTER ATTRITION & ELIMINATION BOTTLENECKS (%s) ---\n", r.AsOfDate)
	fmt.Fprintf(w, "  * Total Constituents Processed: %d\n", r.TotalConstituents)
	fmt.Fprintf(w, "  * Stage-1 Hard Gate Survivors : %d (%.1f%% Pass Rate)\n", r.Stage1Survivors, r.PassRate)
	fmt.Fprintf(w, "  * Eliminated in Stage 1       : %d (%.1f%% Elimination Rate)\n", r.EliminatedTotal, r.ElimRate)
	fmt.Fprintf(w, "  * Near-Miss Tracked Cohort    : %d (Stealth accumulation: %s)\n\n", r.NearMissCount, RadarTriggerSummary())

	if len(r.Breakdown) > 0 {
		fmt.Fprintf(w, "  %-40s | %-8s | %-15s | %-12s\n", "Disqualification Category", "Count", "% of Eliminated", "% Total Pool")
		fmt.Fprintln(w, "  -----------------------------------------------------------------------------------------")
		fmt.Fprintln(w, "  (Primary bottleneck shown; pipeline short-circuits at first hard gate failure)")
		for _, item := range r.Breakdown {
			fmt.Fprintf(w, "  %-40s | %8d | %14.1f%% | %11.1f%%\n", item.Category, item.Count, item.PctEliminated, item.PctTotalPool)
		}
		if r.MissingDataCount > 0 {
			fmt.Fprintf(w, "\n  🚨 [DATA WARNING] %d tickers failed upstream data fetch (DATA_FETCH_FAILED) and were excluded from Stage 1 evaluation.\n", r.MissingDataCount)
		}
	}
}

// RenderAttritionSectionC2 renders Part C2 with restructured compaction.
func RenderAttritionSectionC2(w io.Writer, r *AttritionReport) {
	fmt.Fprintf(w, "\n--- C2. STAGE-1 HARD FILTER ATTRITION & ELIMINATION BOTTLENECKS (%s) ---\n", r.AsOfDate)
	fmt.Fprintf(w, "  * Total Constituents Processed: %d | Stage-1 Survivors: %d (%.1f%%) | Eliminated: %d (%.1f%%) | Near-Miss Cohort: %d\n\n",
		r.TotalConstituents, r.Stage1Survivors, r.PassRate, r.EliminatedTotal, r.ElimRate, r.NearMissCount)

	if len(r.Breakdown) > 0 {
		fmt.Fprintf(w, "  %-53s | %-8s | %-15s | %-12s\n", "Disqualification Category", "Count", "% of Eliminated", "% Total Pool")
		fmt.Fprintln(w, "  --------------------------------------------------------------------------------------------------")
		fmt.Fprintln(w, "  (Primary bottleneck shown; pipeline short-circuits at first hard gate failure)")
		for _, item := range r.Breakdown {
			fmt.Fprintf(w, "  %-53s | %8d | %14.1f%% | %11.1f%%\n", item.Category, item.Count, item.PctEliminated, item.PctTotalPool)
		}
		if r.MissingDataCount > 0 {
			fmt.Fprintf(w, "\n  🚨 [DATA WARNING] %d tickers failed upstream data fetch (DATA_FETCH_FAILED) and were excluded from Stage 1 evaluation.\n", r.MissingDataCount)
		}
	}
}

// PrintAttritionSection is a helper that runs AnalyzeAttrition and renders to stdout.
func (p *DB) PrintAttritionSection(ctx context.Context, asOfDate, indexName, method string, totalCandidates, stage1Survivors int, w io.Writer) (*AttritionReport, error) {
	report, err := p.AnalyzeAttrition(ctx, asOfDate, indexName, method, totalCandidates, stage1Survivors)
	if err != nil {
		return nil, err
	}
	RenderAttritionReport(w, report)
	return report, nil
}
