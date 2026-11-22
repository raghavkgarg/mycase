package pithistory

import (
	"context"
	"fmt"
	"io"
	"sort"
	"strings"
)

const (
	RadarDelivSpringThreshold = 0.08 // +8.0% for SPRING-P95
	RadarDelivCoilThreshold   = 0.06 // +6.0% for COIL-P90
	RadarDelivBaseThreshold   = 0.04 // +4.0% for BASE-P80
	RadarVCPThreshold         = 0.85 // VCP ratio cap for BASE-P80
	RadarBaseMinDays          = 3    // Minimum persistence streak for BASE-P80
)

// RadarTriggerSummary returns the formatted dual-trigger condition description.
func RadarTriggerSummary() string {
	return fmt.Sprintf("Deliv Δ >= %+.1f%% OR (Deliv Δ >= %+.1f%% & VCP <= %.2f & Days >= %d)",
		RadarDelivCoilThreshold*100.0, RadarDelivBaseThreshold*100.0, RadarVCPThreshold, RadarBaseMinDays)
}

// RadarMatrixGateSummary returns the concise gate summary for the Executive Summary matrix.
func RadarMatrixGateSummary() string {
	return fmt.Sprintf("Blocked by 1 gate (Deliv >=%+.0f%%, RS >=0)", RadarDelivCoilThreshold*100.0)
}

// ShouldSurfaceNearMiss applies the radar surfacing rule:
// 1. High-conviction tiers (SPRING-P95, COIL-P90) surface immediately on Day 1.
// 2. BASE-P80 (+4.0% to +5.9% delivery, VCP <= 0.85) suppresses Day 1-2 noise
//    and surfaces only when persistence is demonstrated (ActiveStreak >= 3 sessions).
func ShouldSurfaceNearMiss(tier string, daysOnRadar int) bool {
	if strings.HasPrefix(tier, "SPRING-P95") || strings.HasPrefix(tier, "COIL-P90") {
		return true
	}
	// BASE-P80: suppress day-1 and day-2 noise, surface on day 3+
	// Gap tolerance: daysOnRadar counts consecutive OR near-consecutive sessions
	// (1-session gap allowed; counter resets after 2+ consecutive absent sessions)
	return strings.HasPrefix(tier, "BASE-P80") && daysOnRadar >= RadarBaseMinDays
}

// AnalyzeNearMissRadar evaluates Section 8A stealth accumulation & near-miss radar candidates.
func (p *DB) AnalyzeNearMissRadar(ctx context.Context, latestDate, prevDate, indexName, method string) (*NearMissRadarReport, map[string]bool, error) {
	indexName = NormalizeIndexName(indexName)
	report := &NearMissRadarReport{}
	radarTickers := make(map[string]bool)

	// Compute active streak with 1-session gap tolerance
	streakQuery := fmt.Sprintf(`
SELECT s.ticker, t.seq
FROM v_pit_candidate_scores s
JOIN trading_days t ON s.as_of_date = t.d
WHERE s.index_name = ? AND s.method = ?
  AND s.passed_stage1 = false
  AND (s.delivery_delta >= %.2f OR (s.delivery_delta >= %.2f AND s.vcp_ratio <= %.2f))
  AND s.composite_rs >= 0.0
  AND (s.data_fetch_failed = false OR s.data_fetch_failed IS NULL)
  AND s.as_of_date <= ?
ORDER BY s.ticker, t.seq DESC;
`, RadarDelivCoilThreshold, RadarDelivBaseThreshold, RadarVCPThreshold)
	sRows, sErr := p.db.QueryContext(ctx, streakQuery, indexName, method, latestDate)
	tickerStreaks := make(map[string]int)
	if sErr == nil {
		defer sRows.Close()
		tickerSeqs := make(map[string][]int)
		for sRows.Next() {
			var tkr string
			var seq int
			if err := sRows.Scan(&tkr, &seq); err == nil {
				tickerSeqs[tkr] = append(tickerSeqs[tkr], seq)
			}
		}
		for tkr, seqs := range tickerSeqs {
			if len(seqs) == 0 {
				continue
			}
			streak := 1
			curr := seqs[0]
			for _, s := range seqs[1:] {
				// 1-session gap tolerance: consecutive (curr-s == 1) or 1 missed session (curr-s == 2)
				if curr-s <= 2 {
					streak++
					curr = s
				} else {
					break
				}
			}
			tickerStreaks[tkr] = streak
		}
	}

	radarQuery := fmt.Sprintf(`
SELECT 
    curr.ticker,
    COALESCE(NULLIF(curr.sector, ''), 'Unknown') AS sec,
    curr.as_of_date AS first_seen_date,
    COALESCE(CASE WHEN p_prev.close > 0 THEN ((p_curr.close - p_prev.close) / p_prev.close) * 100.0 ELSE 0.0 END, 0.0) AS price_change_pct,
    curr.delivery_delta,
    curr.composite_rs,
    curr.vcp_ratio,
    curr.rejection_reason,
    COALESCE(TRY_CAST(f.raw_json->>'NetIncome' AS DOUBLE), 0.0) AS pat,
    COALESCE(TRY_CAST(f.raw_json->>'OperatingCashflow' AS DOUBLE), 0.0) AS ocf,
    COALESCE(TRY_CAST(f.raw_json->>'FreeCashflow' AS DOUBLE), 0.0) AS fcf,
    COALESCE(f.raw_json, '') AS raw_json,
    COALESCE(pe.status, '') AS pead_status
FROM v_pit_candidate_scores curr
LEFT JOIN prices p_prev ON curr.ticker = p_prev.ticker AND p_prev.date = ?
LEFT JOIN prices p_curr ON curr.ticker = p_curr.ticker AND p_curr.date = ?
LEFT JOIN fundamentals f ON curr.ticker = f.ticker
LEFT JOIN pead_episodes pe ON curr.ticker = pe.ticker AND pe.status = 'TRACKING'
WHERE curr.as_of_date = ?
  AND curr.index_name = ?
  AND curr.method = ?
  AND curr.passed_stage1 = false
  AND (curr.data_fetch_failed = false OR curr.data_fetch_failed IS NULL)
  AND (curr.delivery_delta >= %.2f OR (curr.delivery_delta >= %.2f AND curr.vcp_ratio <= %.2f))
  AND curr.composite_rs >= 0.0
ORDER BY curr.delivery_delta DESC
LIMIT 25;
`, RadarDelivCoilThreshold, RadarDelivBaseThreshold, RadarVCPThreshold)
	radarRows, err := p.db.QueryContext(ctx, radarQuery, prevDate, latestDate, latestDate, indexName, method)
	if err != nil {
		return nil, radarTickers, fmt.Errorf("querying near-miss radar: %w", err)
	}
	defer radarRows.Close()

	for radarRows.Next() {
		var ticker, sec, firstSeen, bottleneck, rawJSON, peadStatus string
		var priceChg, deliv, rs, vcp, pat, ocf, fcf float64
		if err := radarRows.Scan(&ticker, &sec, &firstSeen, &priceChg, &deliv, &rs, &vcp, &bottleneck, &pat, &ocf, &fcf, &rawJSON, &peadStatus); err == nil {
			bDetail := ClassifyBottleneckGate(bottleneck, sec, pat, ocf, fcf, rawJSON)
			tier := "BASE-P80"
			if deliv >= RadarDelivSpringThreshold {
				tier = "SPRING-P95"
			} else if deliv >= RadarDelivCoilThreshold {
				tier = "COIL-P90"
			}
			if peadStatus == "TRACKING" {
				tier += "·PEAD"
			}

			streak := tickerStreaks[ticker]
			if streak == 0 {
				streak = 1
			}

			if !ShouldSurfaceNearMiss(tier, streak) {
				continue
			}

			radarTickers[ticker] = true
			report.Candidates = append(report.Candidates, NearMissCandidate{
				Ticker:           ticker,
				Sector:           sec,
				Tier:             tier,
				TrackedDays:      streak,
				Day1ChgPct:       priceChg,
				DeliveryDelta:    deliv,
				CompositeRS:      rs,
				VCPRatio:         vcp,
				GateCode:         bDetail.Code,
				BottleneckDetail: bDetail.Detail,
			})
		}
	}

	return report, radarTickers, nil
}

// RenderNearMissRadarReport formats Section 8A output to an io.Writer.
func RenderNearMissRadarReport(w io.Writer, report *NearMissRadarReport) {
	fmt.Fprintf(w, "\n--- 8A. STEALTH ACCUMULATION & NEAR-MISS RADAR (Dual Trigger: %s) ---\n", RadarTriggerSummary())
	fmt.Fprintln(w, "Tracking institutional footprints blocked by Stage-1 gates, persistence across runs, and graduation alerts:")

	if len(report.Candidates) == 0 {
		fmt.Fprintln(w, "  No active near-miss candidates currently meeting stealth accumulation threshold.")
		return
	}

	fmt.Fprintf(w, "  %-15s | %-8s | %-15s | %-4s | %-7s | %-30s | %-7s | %-5s | %-11s | %s\n",
		"Ticker", "Sector", "Tier", "Days", "1D Chg", "1D DelivΔ (vs Tape)", "Comp RS", "VCP", "Gate", "Bottleneck Detail")
	fmt.Fprintln(w, "  ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------")

	for _, c := range report.Candidates {
		coloredGate := ColorizeGateCode(c.GateCode, 11)
		tierStr := PadRightVisible(c.Tier, 15)
		delivDelta := c.DeliveryDelta * 100.0
		delivVsTape := delivDelta - (report.TapeAvgDelivery * 100.0)
		delivStr := fmt.Sprintf("%+5.1f%% (%+5.1f%% vs tape %+.1f%%)", delivDelta, delivVsTape, report.TapeAvgDelivery*100.0)
		fmt.Fprintf(w, "  %-15s | %-8s | %s | %3dd | %+6.2f%% | %-30s | %+6.1f%% | %5.2f | %s | %s\n",
			c.Ticker, formatCompactSector(c.Sector), tierStr, c.TrackedDays, c.Day1ChgPct, delivStr, c.CompositeRS*100.0, c.VCPRatio, coloredGate, c.BottleneckDetail)
	}

	fmt.Fprintf(w, "  * Surfacing Rule: SPRING-P95 (≥ %+.1f%%) & COIL-P90 (≥ %+.1f%%) surface on Day 1. BASE-P80 requires persistent streak ≥ %dd (1-session gap tolerance).\n",
		RadarDelivSpringThreshold*100.0, RadarDelivCoilThreshold*100.0, RadarBaseMinDays)
	fmt.Fprintln(w, "  * Catalysts: ·PEAD suffix denotes active post-earnings gap digestion undergoing fresh accumulation.")
}

// PrintNearMissSection executes AnalyzeNearMissRadar and renders Section 8A.
func (p *DB) PrintNearMissSection(ctx context.Context, latestDate, prevDate, indexName, method string, w io.Writer) (*NearMissRadarReport, map[string]bool, error) {
	report, radarTickers, err := p.AnalyzeNearMissRadar(ctx, latestDate, prevDate, indexName, method)
	if err == nil {
		RenderNearMissRadarReport(w, report)
	}
	return report, radarTickers, err
}

// PrintRadarPerformanceAudit renders the fixed-horizon radar audit with bootstrap CIs and small-n guards.
func (p *DB) PrintRadarPerformanceAudit(ctx context.Context, indexName, method string) error {
	indexName = NormalizeIndexName(indexName)
	_, _ = p.SyncRadarEpisodes(ctx, indexName, method)
	_, _ = p.EvaluateRadarHorizonReturns(ctx, indexName, method)

	fmt.Printf("\n--- 8B. FIXED-HORIZON RADAR ALPHA AUDIT (Frozen Cohorts vs Equal-Weight Benchmark) ---\n")
	fmt.Println("Tracking all radar entrants at fixed horizons (T+5, T+10, T+21) from next-day open:")

	horizons := []int{5, 10, 21}
	fmt.Printf("  %-7s | %-12s | %-7s | %-11s | %-8s | %-7s | %-24s | %s\n",
		"Horizon", "Matured (n)", "Dates", "Mean Excess", "Median", "Hit %", "95% CI (by-date bootstrap)", "Status")
	fmt.Println("  -----------------------------------------------------------------------------------------------------------------")

	for _, h := range horizons {
		q := `
SELECT 
    r.excess,
    e.first_seen_date::VARCHAR
FROM radar_horizon_returns r
JOIN radar_episodes e ON r.episode_id = e.episode_id
WHERE e.index_name = ? AND e.method = ? AND r.horizon = ?;
`
		rows, err := p.db.QueryContext(ctx, q, indexName, method, h)
		if err != nil {
			continue
		}

		var excesses []float64
		var dates []string
		for rows.Next() {
			var ex float64
			var d string
			if err := rows.Scan(&ex, &d); err == nil {
				excesses = append(excesses, ex)
				dates = append(dates, d)
			}
		}
		rows.Close()

		dateSet := make(map[string]bool)
		for _, d := range dates {
			dateSet[d] = true
		}
		nDates := len(dateSet)
		nEpisodes := len(excesses)

		hdr := fmt.Sprintf("T+%d", h)
		if nEpisodes == 0 {
			// Find earliest date that will mature
			var earliestDate string
			_ = p.db.QueryRowContext(ctx, `
SELECT d::VARCHAR FROM trading_days 
WHERE seq = (SELECT MIN(t.seq) FROM radar_episodes e JOIN trading_days t ON e.first_seen_date = t.d) + ?;
`, h).Scan(&earliestDate)
			if earliestDate == "" {
				earliestDate = "Pending session accumulation"
			}
			fmt.Printf("  %-7s | %12d | %7d | %11s | %8s | %7s | %-24s | [PENDING: matures %s]\n",
				hdr, 0, 0, "-", "-", "-", "-", earliestDate)
			continue
		}

		meanExcess := 0.0
		wins := 0
		for _, ex := range excesses {
			meanExcess += ex
			if ex > 0 {
				wins++
			}
		}
		meanExcess /= float64(nEpisodes)
		hitRate := (float64(wins) / float64(nEpisodes)) * 100.0

		// Median
		sortedExcess := make([]float64, len(excesses))
		copy(sortedExcess, excesses)
		sort.Float64s(sortedExcess)
		medianExcess := sortedExcess[len(sortedExcess)/2]

		lowerCI, upperCI := BootstrapClusterCI(excesses, dates, 1000, 42)
		ciStr := fmt.Sprintf("[%+.1f%%, %+.1f%%]", lowerCI*100.0, upperCI*100.0)

		statusStr := "🟢 MATURED"
		if nEpisodes < 30 || nDates < 10 {
			statusStr = fmt.Sprintf("⚠️ n=%d [INSUFFICIENT SAMPLE]", nEpisodes)
		}

		fmt.Printf("  %-7s | %12d | %7d | %+10.2f%% | %+7.2f%% | %6.1f%% | %-24s | %s\n",
			hdr, nEpisodes, nDates, meanExcess*100.0, medianExcess*100.0, hitRate, ciStr, statusStr)
	}

	// Stratification by entry blocker for matured horizons
	p.printRadarStratification(ctx, indexName, method)
	return nil
}

func (p *DB) printRadarStratification(ctx context.Context, indexName, method string) {
	q := `
SELECT 
    r.horizon,
    CASE
        WHEN e.blocker_at_entry LIKE '%52-Week High%' THEN '52W-HIGH'
        WHEN e.blocker_at_entry LIKE '%Base duration%' THEN 'BASE-SHORT'
        WHEN e.blocker_at_entry LIKE '%DSO%' THEN 'DSO-SPIKE'
        WHEN e.blocker_at_entry LIKE '%200-Day SMA%' THEN 'SMA200-SUB'
        WHEN e.blocker_at_entry LIKE '%promoter%' THEN 'PROMOTER-LOW'
        WHEN e.blocker_at_entry LIKE '%Cash Flow%' OR e.blocker_at_entry LIKE '%CFO%' THEN 'CF-QUALITY'
        WHEN e.blocker_at_entry LIKE '%ROCE%' OR e.blocker_at_entry LIKE '%Capital Efficiency%' THEN 'ROCE-WEAK'
        WHEN e.blocker_at_entry LIKE '%Debt/Equity%' THEN 'DE-HIGH'
        ELSE 'OTHER'
    END AS entry_gate,
    COUNT(*) AS n,
    ROUND(AVG(r.excess) * 100.0, 2) AS mean_excess,
    ROUND(MEDIAN(r.excess) * 100.0, 2) AS median_excess,
    ROUND(COUNT(CASE WHEN r.excess > 0 THEN 1 END) * 100.0 / COUNT(*), 1) AS hit_rate
FROM radar_horizon_returns r
JOIN radar_episodes e ON r.episode_id = e.episode_id
WHERE e.index_name = ? AND e.method = ?
GROUP BY r.horizon, entry_gate
ORDER BY r.horizon, n DESC;
`
	rows, err := p.db.QueryContext(ctx, q, indexName, method)
	if err != nil {
		return
	}
	defer rows.Close()

	fmt.Println("\n  ▶ Stratification by Entry Blocker (Evaluating Opportunity Cost of Waiting by Gate):")
	fmt.Printf("  %-7s | %-14s | %-7s | %-12s | %-10s | %s\n",
		"Horizon", "Entry Blocker", "Count", "Mean Excess", "Median", "Hit Rate")
	fmt.Println("  -------------------------------------------------------------------------------")
	found := false
	for rows.Next() {
		found = true
		var h int
		var gate string
		var count int
		var meanEx, medEx, hitRate float64
		if err := rows.Scan(&h, &gate, &count, &meanEx, &medEx, &hitRate); err == nil {
			fmt.Printf("  T+%-5d | %-14s | %7d | %+11.2f%% | %+9.2f%% | %6.1f%%\n",
				h, gate, count, meanEx, medEx, hitRate)
		}
	}
	if !found {
		fmt.Println("  No matured horizon states to stratify yet.")
	}
}

// RenderNearMissSectionB5 renders Part B5.
func RenderNearMissSectionB5(w io.Writer, report *NearMissRadarReport) {
	if report == nil {
		return
	}
	fmt.Fprintf(w, "\n--- B5. STEALTH ACCUMULATION & NEAR-MISS RADAR (Horizon: 1-2 Weeks Out | Blocked by 1 Gate) ---\n")
	fmt.Fprintf(w, "Dual Trigger: %s:\n", RadarTriggerSummary())

	if len(report.Candidates) == 0 {
		fmt.Fprintln(w, "  No active near-miss candidates currently meeting stealth accumulation threshold.")
		return
	}

	fmt.Fprintf(w, "  %-15s | %-8s | %-15s | %-4s | %-7s | %-30s | %-7s | %-5s | %-11s | %s\n",
		"Ticker", "Sector", "Tier", "Days", "1D Chg", "1D DelivΔ (vs Tape)", "Comp RS", "VCP", "Gate", "Bottleneck Detail")
	fmt.Fprintln(w, "  ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------")

	for _, c := range report.Candidates {
		coloredGate := ColorizeGateCode(c.GateCode, 11)
		tierStr := PadRightVisible(c.Tier, 15)
		delivDelta := c.DeliveryDelta * 100.0
		delivVsTape := delivDelta - (report.TapeAvgDelivery * 100.0)
		delivStr := fmt.Sprintf("%+5.1f%% (%+5.1f%% vs tape %+.1f%%)", delivDelta, delivVsTape, report.TapeAvgDelivery*100.0)
		fmt.Fprintf(w, "  %-15s | %-8s | %s | %3dd | %+6.2f%% | %-30s | %+6.1f%% | %5.2f | %s | %s\n",
			c.Ticker, formatCompactSector(c.Sector), tierStr, c.TrackedDays, c.Day1ChgPct, delivStr, c.CompositeRS*100.0, c.VCPRatio, coloredGate, c.BottleneckDetail)
	}
	fmt.Fprintln(w, "  * Surfacing Rule: SPRING-P95 (≥ +8.0%) & COIL-P90 (≥ +6.0%) surface on Day 1. BASE-P80 requires persistent streak ≥ 3d (1-session gap tolerance).")
	fmt.Fprintln(w, "  * Catalysts: ·PEAD suffix denotes active post-earnings gap digestion undergoing fresh accumulation.")
}

type radarStratRow struct {
	h       int
	gate    string
	count   int
	meanEx  float64
	medEx   float64
	hitRate float64
}

// RenderRadarPerformanceAuditD3 renders Part D3 with side-by-side stratification.
func (p *DB) RenderRadarPerformanceAuditD3(ctx context.Context, indexName, method string, w io.Writer) error {
	indexName = NormalizeIndexName(indexName)
	_, _ = p.SyncRadarEpisodes(ctx, indexName, method)
	_, _ = p.EvaluateRadarHorizonReturns(ctx, indexName, method)

	fmt.Fprintf(w, "\n--- D3. FIXED-HORIZON RADAR ALPHA AUDIT (Frozen Cohorts vs Equal-Weight Benchmark) ---\n")
	horizons := []int{5, 10, 21}
	fmt.Fprintf(w, "  %-7s | %-12s | %-7s | %-11s | %-8s | %-7s | %-26s | %s\n",
		"Horizon", "Matured (n)", "Dates", "Mean Excess", "Median", "Hit %", "95% CI (by-date bootstrap)", "Status")
	fmt.Fprintln(w, "  -----------------------------------------------------------------------------------------------------------------")

	for _, h := range horizons {
		q := `
SELECT 
    r.excess,
    e.first_seen_date::VARCHAR
FROM radar_horizon_returns r
JOIN radar_episodes e ON r.episode_id = e.episode_id
WHERE e.index_name = ? AND e.method = ? AND r.horizon = ?;
`
		rows, err := p.db.QueryContext(ctx, q, indexName, method, h)
		if err != nil {
			continue
		}

		var excesses []float64
		var dates []string
		for rows.Next() {
			var ex float64
			var d string
			if err := rows.Scan(&ex, &d); err == nil {
				excesses = append(excesses, ex)
				dates = append(dates, d)
			}
		}
		rows.Close()

		dateSet := make(map[string]bool)
		for _, d := range dates {
			dateSet[d] = true
		}
		nDates := len(dateSet)
		nEpisodes := len(excesses)

		hdr := fmt.Sprintf("T+%d", h)
		if nEpisodes == 0 {
			var earliestDate string
			_ = p.db.QueryRowContext(ctx, `
SELECT d::VARCHAR FROM trading_days 
WHERE seq = (SELECT MIN(t.seq) FROM radar_episodes e JOIN trading_days t ON e.first_seen_date = t.d) + ?;
`, h).Scan(&earliestDate)
			if earliestDate == "" {
				earliestDate = "Pending session accumulation"
			}
			fmt.Fprintf(w, "  %-7s | %12d | %7d | %11s | %8s | %7s | %-26s | [PENDING: matures %s]\n",
				hdr, 0, 0, "-", "-", "-", "-", earliestDate)
			continue
		}

		meanExcess := 0.0
		wins := 0
		for _, ex := range excesses {
			meanExcess += ex
			if ex > 0 {
				wins++
			}
		}
		meanExcess /= float64(nEpisodes)
		hitRate := (float64(wins) / float64(nEpisodes)) * 100.0

		sortedExcess := make([]float64, len(excesses))
		copy(sortedExcess, excesses)
		sort.Float64s(sortedExcess)
		medianExcess := sortedExcess[len(sortedExcess)/2]

		lowerCI, upperCI := BootstrapClusterCI(excesses, dates, 1000, 42)
		ciStr := fmt.Sprintf("[%+.1f%%, %+.1f%%]", lowerCI*100.0, upperCI*100.0)

		statusStr := "🟢 MATURED"
		if nEpisodes < 30 || nDates < 10 {
			statusStr = fmt.Sprintf("⚠️ n=%d [INSUFFICIENT SAMPLE]", nEpisodes)
		}

		fmt.Fprintf(w, "  %-7s | %12d | %7d | %+10.2f%% | %+7.2f%% | %6.1f%% | %-24s | %s\n",
			hdr, nEpisodes, nDates, meanExcess*100.0, medianExcess*100.0, hitRate, ciStr, statusStr)
	}

	// Side-by-side stratification by entry blocker
	q := `
SELECT 
    r.horizon,
    CASE
        WHEN e.blocker_at_entry LIKE '%52-Week High%' THEN '52W-HIGH'
        WHEN e.blocker_at_entry LIKE '%Base duration%' THEN 'BASE-SHORT'
        WHEN e.blocker_at_entry LIKE '%DSO%' THEN 'DSO-SPIKE'
        WHEN e.blocker_at_entry LIKE '%200-Day SMA%' THEN 'SMA200-SUB'
        WHEN e.blocker_at_entry LIKE '%promoter%' THEN 'PROMOTER-LOW'
        WHEN e.blocker_at_entry LIKE '%Cash Flow%' OR e.blocker_at_entry LIKE '%CFO%' THEN 'CF-QUALITY'
        WHEN e.blocker_at_entry LIKE '%ROCE%' OR e.blocker_at_entry LIKE '%Capital Efficiency%' THEN 'ROCE-WEAK'
        WHEN e.blocker_at_entry LIKE '%Debt/Equity%' THEN 'DE-HIGH'
        ELSE 'OTHER'
    END AS entry_gate,
    COUNT(*) AS n,
    ROUND(AVG(r.excess) * 100.0, 2) AS mean_excess,
    ROUND(MEDIAN(r.excess) * 100.0, 2) AS median_excess,
    ROUND(COUNT(CASE WHEN r.excess > 0 THEN 1 END) * 100.0 / COUNT(*), 1) AS hit_rate
FROM radar_horizon_returns r
JOIN radar_episodes e ON r.episode_id = e.episode_id
WHERE e.index_name = ? AND e.method = ?
GROUP BY r.horizon, entry_gate;
`
	rows, err := p.db.QueryContext(ctx, q, indexName, method)
	if err == nil {
		var allRows []radarStratRow
		for rows.Next() {
			var r radarStratRow
			if err := rows.Scan(&r.h, &r.gate, &r.count, &r.meanEx, &r.medEx, &r.hitRate); err == nil {
				allRows = append(allRows, r)
			}
		}
		rows.Close()

		sort.Slice(allRows, func(i, j int) bool {
			if allRows[i].h != allRows[j].h {
				return allRows[i].h < allRows[j].h
			}
			return allRows[i].count > allRows[j].count
		})

		if len(allRows) > 0 {
			fmt.Fprintln(w)
			fmt.Fprintln(w, "  ▶ Stratification by Entry Blocker (Evaluating Opportunity Cost of Waiting by Gate):")
			fmt.Fprintf(w, "  %-7s | %-14s | %-7s | %-12s | %-10s | %s\n",
				"Horizon", "Entry Blocker", "Count", "Mean Excess", "Median", "Hit Rate")
			fmt.Fprintln(w, "  -------------------------------------------------------------------------------")
			for _, r := range allRows {
				fmt.Fprintf(w, "  T+%-5d | %-14s | %7d | %+11.2f%% | %+9.2f%% | %6.1f%%\n",
					r.h, r.gate, r.count, r.meanEx, r.medEx, r.hitRate)
			}
		}
	}
	return nil
}
