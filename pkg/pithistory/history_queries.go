package pithistory

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/raghavkgarg/mycase/pkg/config"
	"github.com/raghavkgarg/mycase/pkg/csvloader"
	"github.com/raghavkgarg/mycase/pkg/render"
)

// NormalizeIndexName canonicalizes informal aliases (e.g. "small250" -> "smallcap250").
func NormalizeIndexName(name string) string {
	clean := strings.ToLower(strings.TrimSpace(name))
	clean = strings.ReplaceAll(clean, " ", "")
	clean = strings.ReplaceAll(clean, "-", "")
	clean = strings.ReplaceAll(clean, "_", "")
	switch clean {
	case "small250", "smallcap250", "niftysmallcap250":
		return "smallcap250"
	case "micro250", "microcap250", "niftymicrocap250":
		return "microcap250"
	case "nifty50", "n50":
		return "NIFTY50"
	case "totalmarket", "niftytotalmarket":
		return "niftytotalmarket"
	case "microsmall", "microsmall250", "microcap250smallcap250":
		return "microcap250_smallcap250"
	default:
		return name
	}
}

// GetEmpiricalQuantiles returns P90, P75, P50, P40, P25 for raw scores across Stage-1 survivors.
func (p *DB) GetEmpiricalQuantiles(ctx context.Context, indexName, method string, days int) (map[string]float64, error) {
	indexName = NormalizeIndexName(indexName)
	dateFilter := ""
	if days > 0 {
		dateFilter = fmt.Sprintf("AND as_of_date >= CURRENT_DATE - INTERVAL %d DAY", days)
	}

	query := fmt.Sprintf(`
SELECT 
    COALESCE(quantile_cont(raw_score, 0.90), 0.0) AS p90,
    COALESCE(quantile_cont(raw_score, 0.75), 0.0) AS p75,
    COALESCE(quantile_cont(raw_score, 0.50), 0.0) AS p50,
    COALESCE(quantile_cont(raw_score, 0.40), 0.0) AS p40,
    COALESCE(quantile_cont(raw_score, 0.25), 0.0) AS p25,
    COUNT(*) as total_samples
FROM v_pit_candidate_scores
WHERE passed_stage1 = true 
  AND (data_fetch_failed = false OR data_fetch_failed IS NULL)
  AND index_name = ? 
  AND method = ?
  %s;
`, dateFilter)

	var p90, p75, p50, p40, p25 float64
	var count int64

	row := p.db.QueryRowContext(ctx, query, indexName, method)
	if err := row.Scan(&p90, &p75, &p50, &p40, &p25, &count); err != nil {
		return nil, fmt.Errorf("query empirical quantiles: %w", err)
	}

	return map[string]float64{
		"p90":     p90,
		"p75":     p75,
		"p50":     p50,
		"p40":     p40,
		"p25":     p25,
		"samples": float64(count),
	}, nil
}

// GetRunHistory returns chronological run records for an index/method.
func (p *DB) GetRunHistory(ctx context.Context, indexName, method string, limit int) ([]RunSummaryRow, error) {
	indexName = NormalizeIndexName(indexName)
	if limit <= 0 {
		limit = 30
	}
	query := `
SELECT 
    strftime(as_of_date, '%Y-%m-%d'),
    index_name,
    method,
    regime_multiplier,
    total_constituents,
    stage1_survivors,
    selected_count,
    created_at,
    COALESCE(pillar4_uncalibrated, false),
    COALESCE(r_raw, regime_multiplier),
    COALESCE(r_eff, regime_multiplier),
    COALESCE(strftime(bench_last_bar, '%Y-%m-%d'), ''),
    COALESCE(strftime(breadth_last_bar, '%Y-%m-%d'), ''),
    COALESCE(selection_policy, ''),
    COALESCE(engine_commit, 'UNKNOWN'),
    COALESCE(config_sha, 'UNKNOWN'),
    COALESCE(capture_mode, 'UNKNOWN')
FROM v_pit_runs
WHERE index_name = ? AND method = ?
ORDER BY as_of_date DESC
LIMIT ?;
`
	rows, err := p.db.QueryContext(ctx, query, indexName, method, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var results []RunSummaryRow
	for rows.Next() {
		var r RunSummaryRow
		if err := rows.Scan(
			&r.AsOfDate,
			&r.IndexName,
			&r.Method,
			&r.RegimeMultiplier,
			&r.TotalConstituents,
			&r.Stage1Survivors,
			&r.SelectedCount,
			&r.CreatedAt,
			&r.Pillar4Uncalibrated,
			&r.RRaw,
			&r.REff,
			&r.BenchLastBar,
			&r.BreadthLastBar,
			&r.SelectionPolicy,
			&r.EngineCommit,
			&r.ConfigSHA,
			&r.CaptureMode,
		); err != nil {
			return nil, err
		}
		results = append(results, r)
	}
	return results, nil
}

// GetProvenanceSummary aggregates run provenance counts across all recorded runs for an index/method (ENH-1.1).
func (p *DB) GetProvenanceSummary(ctx context.Context, indexName, method string) (*ProvenanceSummary, error) {
	indexName = NormalizeIndexName(indexName)
	query := `
SELECT
	COUNT(*),
	COUNT(CASE WHEN UPPER(COALESCE(capture_mode, 'UNKNOWN')) = 'LIVE' THEN 1 END),
	COUNT(CASE WHEN UPPER(COALESCE(capture_mode, 'UNKNOWN')) = 'RECOMPUTED' THEN 1 END),
	COUNT(CASE WHEN UPPER(COALESCE(capture_mode, 'UNKNOWN')) NOT IN ('LIVE', 'RECOMPUTED') THEN 1 END),
	COUNT(CASE WHEN COALESCE(engine_commit, '') LIKE '%+dirty%' THEN 1 END),
	COUNT(CASE WHEN UPPER(COALESCE(capture_mode, 'UNKNOWN')) = 'LIVE' AND COALESCE(engine_commit, '') NOT LIKE '%+dirty%' THEN 1 END),
	COUNT(DISTINCT CASE WHEN COALESCE(config_sha, 'UNKNOWN') NOT IN ('', 'UNKNOWN') THEN config_sha END)
FROM pit_runs
WHERE index_name = ? AND method = ?;
`
	var s ProvenanceSummary
	err := p.db.QueryRowContext(ctx, query, indexName, method).Scan(
		&s.TotalRuns,
		&s.LiveCount,
		&s.RecomputedCount,
		&s.UnknownCount,
		&s.DirtyCount,
		&s.CleanLiveCount,
		&s.DistinctConfigSHAs,
	)
	if err != nil {
		return nil, err
	}
	s.MixLabel = fmt.Sprintf("LIVE:%d | RECOMP:%d | UNK:%d | +dirty:%d | ConfigSHAs:%d | Clean-LIVE:%d",
		s.LiveCount, s.RecomputedCount, s.UnknownCount, s.DirtyCount, s.DistinctConfigSHAs, s.CleanLiveCount)
	return &s, nil
}

// GetCandidateHistory returns historical score trajectory for a single stock.
func (p *DB) GetCandidateHistory(ctx context.Context, ticker string, limit int) ([]CandidateHistoryRow, error) {
	return p.GetCandidateHistoryFiltered(ctx, ticker, "", "", limit)
}

// GetCandidateHistoryFiltered returns historical score trajectory for a single stock with optional index and method filtering.
// When indexName is empty, it queries the canonical pit_candidate_scores table and deduplicates so that each
// (as_of_date, method) appears as a single canonical trajectory row, avoiding synthetic sub-index projection duplication.
func (p *DB) GetCandidateHistoryFiltered(ctx context.Context, ticker, indexName, method string, limit int) ([]CandidateHistoryRow, error) {
	if limit <= 0 {
		limit = 30
	}

	var query string
	var args []any

	if indexName != "" {
		indexName = NormalizeIndexName(indexName)
		query = `
SELECT 
    strftime(as_of_date, '%Y-%m-%d'),
    index_name,
    method,
    passed_stage1,
    raw_score,
    effective_score,
    composite_rs,
    vcp_ratio,
    rvol_z_score,
    decayed_pp,
    delivery_delta,
    selected,
    final_weight
FROM v_pit_candidate_scores
WHERE ticker = ? AND index_name = ?
`
		args = append(args, ticker, indexName)
		if method != "" {
			query += " AND method = ?\n"
			args = append(args, method)
		}
		query += "ORDER BY as_of_date DESC, method ASC\nLIMIT ?;\n"
		args = append(args, limit)
	} else {
		// When querying by ticker without a specific index filter, query the physical table
		// and deduplicate by (as_of_date, method) so a stock belonging to multiple indices
		// appears as a single canonical trajectory row per date and method.
		query = `
SELECT 
    strftime(as_of_date, '%Y-%m-%d') as as_of_date,
    index_name,
    method,
    passed_stage1,
    raw_score,
    effective_score,
    composite_rs,
    vcp_ratio,
    rvol_z_score,
    decayed_pp,
    delivery_delta,
    selected,
    final_weight
FROM (
    SELECT *,
           ROW_NUMBER() OVER (
               PARTITION BY as_of_date, method 
               ORDER BY 
                   CASE WHEN selected THEN 1 ELSE 2 END,
                   CASE WHEN index_name = 'niftytotalmarket' THEN 1 ELSE 2 END,
                   raw_score DESC
           ) as rn
    FROM pit_candidate_scores
    WHERE ticker = ?
`
		args = append(args, ticker)
		if method != "" {
			query += " AND method = ?\n"
			args = append(args, method)
		}
		query += `)
WHERE rn = 1
ORDER BY as_of_date DESC, method ASC
LIMIT ?;
`
		args = append(args, limit)
	}

	rows, err := p.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var results []CandidateHistoryRow
	for rows.Next() {
		var r CandidateHistoryRow
		if err := rows.Scan(
			&r.AsOfDate,
			&r.IndexName,
			&r.Method,
			&r.PassedStage1,
			&r.RawScore,
			&r.EffectiveScore,
			&r.CompositeRS,
			&r.VCPRatio,
			&r.RVOLZScore,
			&r.DecayedPP,
			&r.DeliveryDelta,
			&r.Selected,
			&r.FinalWeight,
		); err != nil {
			return nil, err
		}
		results = append(results, r)
	}
	return results, nil
}

// GetPendingForwardDates returns historical dates where forward_return_21d is 0.0 and date is at least minDaysAgo old.
func (p *DB) GetPendingForwardDates(ctx context.Context, minDaysAgo int) ([]string, error) {
	query := `
SELECT DISTINCT strftime(as_of_date, '%Y-%m-%d')
FROM pit_candidate_scores
WHERE forward_return_21d = 0.0 
  AND passed_stage1 = true
  AND as_of_date <= CURRENT_DATE - INTERVAL ? DAY
ORDER BY as_of_date ASC;
`
	rows, err := p.db.QueryContext(ctx, query, minDaysAgo)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var dates []string
	for rows.Next() {
		var d string
		if err := rows.Scan(&d); err == nil {
			dates = append(dates, d)
		}
	}
	return dates, nil
}

// CheckDataIntegrity audits the latest candidate pool in pit_candidate_scores for missing or corrupted data.
func (p *DB) CheckDataIntegrity(ctx context.Context, indexName, method string) (*DataIntegrityResult, error) {
	query := `
SELECT 
    ticker,
    rejection_reason,
    data_fetch_failed
FROM pit_candidate_scores
WHERE as_of_date = (
    SELECT MAX(as_of_date) FROM pit_candidate_scores 
    WHERE (? = '' OR index_name = ?) AND (? = '' OR method = ?)
)
AND (? = '' OR index_name = ?)
AND (? = '' OR method = ?);
`
	rows, err := p.db.QueryContext(ctx, query, indexName, indexName, method, method, indexName, indexName, method, method)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	res := &DataIntegrityResult{}
	for rows.Next() {
		var ticker, reason string
		var fetchFailed bool
		if err := rows.Scan(&ticker, &reason, &fetchFailed); err != nil {
			continue
		}
		res.TotalCandidates++
		if fetchFailed || strings.Contains(strings.ToLower(reason), "unverified") || strings.Contains(strings.ToLower(reason), "fetch failure") || strings.Contains(strings.ToLower(reason), "missing fundamental") {
			res.FailedCandidates++
			if len(res.FlaggedTickers) < 10 {
				res.FlaggedTickers = append(res.FlaggedTickers, ticker)
			}
		}
	}
	if res.TotalCandidates > 0 {
		res.FailurePct = (float64(res.FailedCandidates) / float64(res.TotalCandidates)) * 100.0
	}
	return res, nil
}

// PrintConsensusLeaders queries v_strategy_consensus and displays the top dual-conviction leaders.
func (p *DB) PrintConsensusLeaders(ctx context.Context, asOfDate string, topN int) error {
	if asOfDate == "" {
		err := p.db.QueryRowContext(ctx, "SELECT as_of_date::VARCHAR FROM v_strategy_consensus ORDER BY as_of_date DESC LIMIT 1;").Scan(&asOfDate)
		if err != nil || asOfDate == "" {
			return fmt.Errorf("no consensus data found in v_strategy_consensus: %w", err)
		}
	}

	if topN <= 0 {
		topN = 15
	}

	// Load active holdings from <data>/microsmall.csv if available
	holdingsMap := make(map[string]float64)
	if weights, err := csvloader.ReadCSVWeights(config.DataPath("microsmall.csv")); err == nil {
		for t, w := range weights {
			if w > 0 {
				clean := strings.ToUpper(strings.TrimSpace(t))
				if !strings.HasPrefix(clean, "NSE:") && !strings.HasPrefix(clean, "BSE:") && !strings.HasPrefix(clean, "US:") {
					clean = "NSE:" + clean
				}
				holdingsMap[clean] = w
			}
		}
	}

	// Load staged candidates from <data>/pre_microsmall.csv if available
	stagedMap := make(map[string]float64)
	if sWeights, err := csvloader.ReadCSVWeights(config.DataPath("pre_microsmall.csv")); err == nil {
		for t, w := range sWeights {
			if w > 0 {
				clean := strings.ToUpper(strings.TrimSpace(t))
				if !strings.HasPrefix(clean, "NSE:") && !strings.HasPrefix(clean, "BSE:") && !strings.HasPrefix(clean, "US:") {
					clean = "NSE:" + clean
				}
				stagedMap[clean] = w
			}
		}
	}

	query := `
SELECT 
    ticker,
    COALESCE(NULLIF(sector, ''), 'Unknown') AS sector,
    COALESCE(mb_score, 0),
    COALESCE(earlymb_score, 0),
    COALESCE(consensus_score, 0),
    COALESCE(vcp_ratio, 0),
    COALESCE(delivery_delta, 0),
    mb_passed_stage1,
    earlymb_passed_stage1
FROM v_strategy_consensus
WHERE as_of_date = ?
ORDER BY consensus_score DESC
LIMIT ?;
`
	rows, err := p.db.QueryContext(ctx, query, asOfDate, topN)
	if err != nil {
		return fmt.Errorf("querying v_strategy_consensus: %w", err)
	}
	defer rows.Close()

	fmt.Println()
	render.Banner(os.Stdout, fmt.Sprintf("TOP DUAL-CONVICTION LEADERS (%s) — NIFTY TOTAL MARKET", asOfDate))
	fmt.Println("Live Prod Strategy : multibagger (Capital Compounder)")
	fmt.Println("Testing Radar      : earlymb (Pre-Breakout Momentum)")
	fmt.Println("Universe           : niftytotalmarket (750 Stocks)")
	fmt.Printf("As-Of Date         : %s\n", asOfDate)
	fmt.Println(strings.Repeat("-", 108))
	fmt.Printf("%-4s  %-15s  %-18s  %9s  %8s  %8s  %5s  %8s  %-12s  %s\n",
		"Rank", "Ticker", "Sector", "Consensus", "MB Score", "EarlyMB", "VCP", "Deliv Δ", "Stage-1", "Portfolio")
	fmt.Printf("%-4s  %-15s  %-18s  %9s  %8s  %8s  %5s  %8s  %-12s  %s\n",
		"----", "------", "------", "---------", "--------", "-------", "---", "-------", "-------", "---------")

	rank := 1
	for rows.Next() {
		var ticker, sector string
		var mbScore, embScore, consensusScore, vcpRatio, delivDelta float64
		var mbPass, embPass bool

		if err := rows.Scan(&ticker, &sector, &mbScore, &embScore, &consensusScore, &vcpRatio, &delivDelta, &mbPass, &embPass); err != nil {
			continue
		}

		stage1Str := "FAIL / FAIL"
		if mbPass && embPass {
			stage1Str = "PASS / PASS"
		} else if mbPass {
			stage1Str = "PASS / FAIL"
		} else if embPass {
			stage1Str = "FAIL / PASS"
		}

		cleanTicker := strings.ToUpper(strings.TrimSpace(ticker))
		if !strings.HasPrefix(cleanTicker, "NSE:") && !strings.HasPrefix(cleanTicker, "BSE:") && !strings.HasPrefix(cleanTicker, "US:") {
			cleanTicker = "NSE:" + cleanTicker
		}
		activeWeight, isActive := holdingsMap[cleanTicker]
		stagedWeight, isStaged := stagedMap[cleanTicker]

		portStr := "-"
		if isActive && isStaged {
			portStr = fmt.Sprintf("DUAL (%.1f%% / %.1f%%)", activeWeight*100, stagedWeight*100)
		} else if isActive {
			portStr = fmt.Sprintf("ACTIVE (%.1f%%)", activeWeight*100)
		} else if isStaged {
			portStr = fmt.Sprintf("STAGED (%.1f%%)", stagedWeight*100)
		}

		conciseSector := formatConciseSector(sector)
		if len(conciseSector) > 18 {
			conciseSector = conciseSector[:18]
		}

		delivStr := fmt.Sprintf("%+.1f%%", delivDelta*100)

		fmt.Printf("%-4d  %-15s  %-18s  %9.2f  %8.2f  %8.2f  %5.2f  %8s  %-12s  %s\n",
			rank, ticker, conciseSector, consensusScore, mbScore, embScore, vcpRatio, delivStr, stage1Str, portStr)
		rank++
	}
	fmt.Println(strings.Repeat("=", 108))
	return nil
}
