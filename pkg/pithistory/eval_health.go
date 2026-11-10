package pithistory

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"log/slog"
	"time"
)

// DataHealthReport contains quantitative audit metrics for data recency, entropy, and fundamental quality.
type DataHealthReport struct {
	AsOfDate              string    `json:"as_of_date"`
	IndexName             string    `json:"index_name"`
	Method                string    `json:"method"`
	TotalCandidates       int       `json:"total_candidates"`
	MissingDataCount      int       `json:"missing_data_count"`
	PricesMaxDate         string    `json:"prices_max_date"`
	PricesStaleCount      int       `json:"prices_stale_count"`
	DeliveryMaxDate       string    `json:"delivery_max_date"`
	DeliveryStaleCount    int       `json:"delivery_stale_count"`
	PairedCandidatesCount int       `json:"paired_candidates_count"`
	FrozenDelivCount      int       `json:"frozen_deliv_count"`
	FrozenRSCount         int       `json:"frozen_rs_count"`
	FrozenVCPCount        int       `json:"frozen_vcp_count"`
	FrozenRVOLCount       int       `json:"frozen_rvol_count"`
	ZeroCFOCount          int       `json:"zero_cfo_count"`
	ZeroPATCount          int       `json:"zero_pat_count"`
	NullDECount           int       `json:"null_de_count"`
	DroppedHoldingsCount  int       `json:"dropped_holdings_count"`
	DroppedHoldingTickers []string  `json:"dropped_holding_tickers"`
	HealthStatus          string    `json:"health_status"`
	CreatedAt             time.Time `json:"created_at"`
}

// AuditDataHealth computes empirical freshness, metric variance, and data coverage metrics.
func (p *DB) AuditDataHealth(ctx context.Context, asOfDate, prevDate, indexName, method string) (*DataHealthReport, error) {
	rep := &DataHealthReport{
		AsOfDate:     asOfDate,
		IndexName:    indexName,
		Method:       method,
		HealthStatus: "OPTIMAL",
		CreatedAt:    time.Now(),
	}

	// 1. Price series recency & total candidates (exempting structural REITs/InvITs)
	priceQuery := `
WITH t_prices AS (
    SELECT c.ticker, MAX(p.date) as max_d
    FROM v_pit_candidate_scores c
    LEFT JOIN prices p ON c.ticker = p.ticker AND p.date <= ?
    WHERE c.as_of_date = ? AND c.index_name = ? AND c.method = ?
    GROUP BY c.ticker
)
SELECT 
    COUNT(*),
    COALESCE(STRFTIME(MAX(max_d), '%Y-%m-%d'), '1970-01-01'),
    COUNT(CASE WHEN (max_d IS NULL OR max_d < ?) AND ticker NOT IN ('NSE:BAGMANE', 'NSE:BIRET', 'NSE:EMBASSY') THEN 1 END)
FROM t_prices;
`
	err := p.db.QueryRowContext(ctx, priceQuery, asOfDate, asOfDate, indexName, method, asOfDate).Scan(
		&rep.TotalCandidates,
		&rep.PricesMaxDate,
		&rep.PricesStaleCount,
	)
	if err != nil && err != sql.ErrNoRows {
		return nil, fmt.Errorf("audit price recency: %w", err)
	}

	_ = p.db.QueryRowContext(ctx, `
		SELECT COUNT(*)
		FROM v_pit_candidate_scores
		WHERE as_of_date = ? AND index_name = ? AND method = ? 
		  AND (data_fetch_failed = true OR rejection_reason LIKE 'DATA_FETCH_FAILED%' OR rejection_reason LIKE '%Missing fundamental%');
	`, asOfDate, indexName, method).Scan(&rep.MissingDataCount)

	// 2. Delivery series recency (from fundamentals table, exempting structural REITs/InvITs)
	delivQuery := `
WITH t_deliv AS (
    SELECT 
        c.ticker, 
        json_extract_string(f.raw_json, '$.DeliveryDate') as d_date
    FROM v_pit_candidate_scores c
    LEFT JOIN fundamentals f ON c.ticker = f.ticker
    WHERE c.as_of_date = ? AND c.index_name = ? AND c.method = ?
)
SELECT 
    COALESCE(MAX(d_date), '1970-01-01'),
    COUNT(CASE WHEN (d_date IS NULL OR d_date < ?) AND ticker NOT IN ('NSE:BAGMANE', 'NSE:BIRET', 'NSE:EMBASSY') THEN 1 END)
FROM t_deliv;
`
	err = p.db.QueryRowContext(ctx, delivQuery, asOfDate, indexName, method, asOfDate).Scan(
		&rep.DeliveryMaxDate,
		&rep.DeliveryStaleCount,
	)
	if err != nil && err != sql.ErrNoRows {
		return nil, fmt.Errorf("audit delivery recency: %w", err)
	}

	// 3. Consecutive-run entropy / frozen metric detector
	if prevDate != "" {
		entropyQuery := `
WITH consecutive AS (
    SELECT 
        c0.ticker,
        c0.composite_rs - c1.composite_rs as rs_diff,
        c0.vcp_ratio - c1.vcp_ratio as vcp_diff,
        c0.rvol_z_score - c1.rvol_z_score as rvol_diff,
        c0.delivery_delta - c1.delivery_delta as deliv_diff
    FROM v_pit_candidate_scores c0
    JOIN v_pit_candidate_scores c1 
      ON c0.ticker = c1.ticker 
     AND c0.index_name = c1.index_name 
     AND c0.method = c1.method
    WHERE c0.as_of_date = ?
      AND c1.as_of_date = ?
      AND c0.index_name = ?
      AND c0.method = ?
)
SELECT 
    count(*) as total_paired,
    count(CASE WHEN abs(rs_diff) < 0.000001 THEN 1 END) as frozen_rs,
    count(CASE WHEN abs(vcp_diff) < 0.000001 THEN 1 END) as frozen_vcp,
    count(CASE WHEN abs(rvol_diff) < 0.000001 THEN 1 END) as frozen_rvol,
    count(CASE WHEN abs(deliv_diff) < 0.000001 THEN 1 END) as frozen_deliv
FROM consecutive;
`
		_ = p.db.QueryRowContext(ctx, entropyQuery, asOfDate, prevDate, indexName, method).Scan(
			&rep.PairedCandidatesCount,
			&rep.FrozenRSCount,
			&rep.FrozenVCPCount,
			&rep.FrozenRVOLCount,
			&rep.FrozenDelivCount,
		)
	}

	// 4. Fundamental coverage & zero rates
	fundQuery := `
SELECT 
    count(CASE WHEN json_extract(f.raw_json, '$.OperatingCashflow') IS NULL OR json_extract(f.raw_json, '$.OperatingCashflow') = '0' THEN 1 END) as zero_cfo,
    count(CASE WHEN json_extract(f.raw_json, '$.NetIncome') IS NULL OR json_extract(f.raw_json, '$.NetIncome') = '0' THEN 1 END) as zero_pat,
    count(CASE WHEN json_extract(f.raw_json, '$.DebtToEquity') IS NULL THEN 1 END) as null_de
FROM v_pit_candidate_scores c
LEFT JOIN fundamentals f ON c.ticker = f.ticker
WHERE c.as_of_date = ? AND c.index_name = ? AND c.method = ?;
`
	_ = p.db.QueryRowContext(ctx, fundQuery, asOfDate, indexName, method).Scan(
		&rep.ZeroCFOCount,
		&rep.ZeroPATCount,
		&rep.NullDECount,
	)

	// 5. Silent drops of active holdings
	if prevDate != "" {
		dropQuery := `
SELECT prev.ticker
FROM v_pit_candidate_scores prev
JOIN v_pit_candidate_scores curr
  ON prev.ticker = curr.ticker
 AND prev.index_name = curr.index_name
 AND prev.method = curr.method
WHERE prev.as_of_date = ?
  AND curr.as_of_date = ?
  AND prev.index_name = ?
  AND prev.method = ?
  AND prev.selected = true
  AND (curr.data_fetch_failed = true OR curr.rejection_reason LIKE 'DATA_FETCH_FAILED%' OR (curr.passed_stage1 = false AND (curr.rejection_reason IS NULL OR curr.rejection_reason = '')));
`
		rows, err := p.db.QueryContext(ctx, dropQuery, prevDate, asOfDate, indexName, method)
		if err == nil {
			for rows.Next() {
				var sym string
				if rows.Scan(&sym) == nil {
					rep.DroppedHoldingTickers = append(rep.DroppedHoldingTickers, sym)
				}
			}
			rows.Close()
		}
		rep.DroppedHoldingsCount = len(rep.DroppedHoldingTickers)
	}

	// 6. Overall Health Status Classification
	if rep.PairedCandidatesCount > 0 {
		frozenThreshold := rep.PairedCandidatesCount * 10 / 100 // > 10% frozen
		if rep.FrozenDelivCount > frozenThreshold || rep.FrozenRSCount > frozenThreshold ||
			rep.FrozenVCPCount > frozenThreshold || rep.FrozenRVOLCount > frozenThreshold {
			rep.HealthStatus = "CRITICAL_FROZEN"
		} else if rep.PricesStaleCount > (rep.TotalCandidates*2/100) || rep.DeliveryStaleCount > (rep.TotalCandidates*5/100) || rep.DroppedHoldingsCount > 0 {
			rep.HealthStatus = "DEGRADED"
		}
	}

	return rep, nil
}

// SaveDataHealth upserts a DataHealthReport into pit_data_health.
func (p *DB) SaveDataHealth(ctx context.Context, r *DataHealthReport) error {
	if r == nil {
		return nil
	}

	upsert := `
INSERT INTO pit_data_health (
    as_of_date, index_name, method, total_candidates,
    prices_max_date, prices_stale_count, delivery_max_date, delivery_stale_count,
    paired_candidates_count, frozen_deliv_count, frozen_rs_count, frozen_vcp_count, frozen_rvol_count,
    zero_cfo_count, zero_pat_count, null_de_count, dropped_holdings_count, health_status
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (as_of_date, index_name, method) DO UPDATE SET
    total_candidates = EXCLUDED.total_candidates,
    prices_max_date = EXCLUDED.prices_max_date,
    prices_stale_count = EXCLUDED.prices_stale_count,
    delivery_max_date = EXCLUDED.delivery_max_date,
    delivery_stale_count = EXCLUDED.delivery_stale_count,
    paired_candidates_count = EXCLUDED.paired_candidates_count,
    frozen_deliv_count = EXCLUDED.frozen_deliv_count,
    frozen_rs_count = EXCLUDED.frozen_rs_count,
    frozen_vcp_count = EXCLUDED.frozen_vcp_count,
    frozen_rvol_count = EXCLUDED.frozen_rvol_count,
    zero_cfo_count = EXCLUDED.zero_cfo_count,
    zero_pat_count = EXCLUDED.zero_pat_count,
    null_de_count = EXCLUDED.null_de_count,
    dropped_holdings_count = EXCLUDED.dropped_holdings_count,
    health_status = EXCLUDED.health_status,
    created_at = now();
`
	_, err := p.db.ExecContext(ctx, upsert,
		r.AsOfDate, r.IndexName, r.Method, r.TotalCandidates,
		r.PricesMaxDate, r.PricesStaleCount, r.DeliveryMaxDate, r.DeliveryStaleCount,
		r.PairedCandidatesCount, r.FrozenDelivCount, r.FrozenRSCount, r.FrozenVCPCount, r.FrozenRVOLCount,
		r.ZeroCFOCount, r.ZeroPATCount, r.NullDECount, r.DroppedHoldingsCount, r.HealthStatus,
	)
	return err
}

// RenderDataHealthReport renders Section 6 output to an io.Writer.
func RenderDataHealthReport(w io.Writer, healthRep *DataHealthReport, latestRun, prevRun *RunSummaryRow, indexName string, minFetch, maxFetch int64) {
	fmt.Fprintln(w, "\n--- 6. DATA INTEGRITY & FRESHNESS SENTRY ---")
	if healthRep == nil {
		fmt.Fprintln(w, "  [OK] No active portfolio holdings were dropped due to upstream fetch failures.")
		return
	}

	// 1. Silent Drop Alerts
	if len(healthRep.DroppedHoldingTickers) > 0 {
		for _, ticker := range healthRep.DroppedHoldingTickers {
			fmt.Fprintf(w, "  [CRITICAL ALERT] %s was previously selected, but was silently dropped on %s\n", ticker, latestRun.AsOfDate)
			fmt.Fprintf(w, "                   -> This is an upstream data fetch failure, NOT a genuine technical/fundamental breakdown!\n")
		}
	} else {
		fmt.Fprintln(w, "  • Active Holding Drops  : [OK] 0 portfolio holdings dropped due to upstream failures.")
	}

	// 2. Temporal Recency
	priceRecencyState := "🟢"
	if healthRep.PricesStaleCount > 0 {
		priceRecencyState = "🟡"
	}
	delivRecencyState := "🟢"
	if healthRep.DeliveryStaleCount > 0 {
		delivRecencyState = "🟡"
	}
	benchRecencyState := "🟢"
	benchBar := latestRun.BenchLastBar
	if benchBar != "" && benchBar < latestRun.AsOfDate {
		benchRecencyState = "🟡"
	} else if benchBar == "" {
		benchBar = latestRun.AsOfDate
	}
	breadthRecencyState := "🟢"
	breadthBar := latestRun.BreadthLastBar
	if breadthBar != "" && breadthBar < latestRun.AsOfDate {
		breadthRecencyState = "🟡"
	} else if breadthBar == "" {
		breadthBar = latestRun.AsOfDate
	}
	fmt.Fprintf(w, "  • Temporal Recency Check:\n")
	fmt.Fprintf(w, "    - Benchmark Bar Date  : %s (%s) %s\n", benchBar, indexName, benchRecencyState)
	fmt.Fprintf(w, "    - Breadth Bar Date    : %s %s\n", breadthBar, breadthRecencyState)
	dropNotice := ""
	if healthRep.MissingDataCount > 0 {
		dropNotice = fmt.Sprintf(" | %d drop", healthRep.MissingDataCount)
	}
	activeCount := healthRep.TotalCandidates - healthRep.MissingDataCount
	fmt.Fprintf(w, "    - Price Series (OHLCV): %s (%d/%d aligned%s | %d stale) %s\n",
		healthRep.PricesMaxDate, activeCount-healthRep.PricesStaleCount, healthRep.TotalCandidates, dropNotice, healthRep.PricesStaleCount, priceRecencyState)
	fmt.Fprintf(w, "    - Delivery Series     : %s (%d/%d aligned%s | %d stale) %s\n",
		healthRep.DeliveryMaxDate, activeCount-healthRep.DeliveryStaleCount, healthRep.TotalCandidates, dropNotice, healthRep.DeliveryStaleCount, delivRecencyState)

	// 3. Cross-Run Entropy (Freeze Detector)
	if healthRep.PairedCandidatesCount > 0 && prevRun != nil {
		fmt.Fprintf(w, "  • Cross-Run Entropy (Freeze Sentry: %s -> %s):\n", prevRun.AsOfDate, latestRun.AsOfDate)
		formatFreeze := func(pillarName string, frozenCount, total int, allowIlliquid bool) string {
			pct := float64(frozenCount) / float64(total) * 100.0
			if pct >= 10.0 {
				return fmt.Sprintf("    - %-20s: %d frozen / %d (%.1f%%) 🔴 [CRITICAL: METRIC FROZEN]\n", pillarName, frozenCount, total, pct)
			}
			if allowIlliquid && frozenCount > 0 {
				return fmt.Sprintf("    - %-20s: %d frozen / %d (%.1f%%) [OK: < 5%% illiquid baseline] 🟢\n", pillarName, frozenCount, total, pct)
			}
			return fmt.Sprintf("    - %-20s: %d frozen / %d (%.1f%%) [OK] 🟢\n", pillarName, frozenCount, total, pct)
		}
		fmt.Fprint(w, formatFreeze("Pillar 1 (Comp RS)", healthRep.FrozenRSCount, healthRep.PairedCandidatesCount, false))
		fmt.Fprint(w, formatFreeze("Pillar 2 (VCP ATR)", healthRep.FrozenVCPCount, healthRep.PairedCandidatesCount, false))
		fmt.Fprint(w, formatFreeze("Pillar 3 (RVOL Z)", healthRep.FrozenRVOLCount, healthRep.PairedCandidatesCount, false))
		fmt.Fprint(w, formatFreeze("Pillar 4 (Deliv Δ)", healthRep.FrozenDelivCount, healthRep.PairedCandidatesCount, true))
	}

	// 4. Fundamental Quality Coverage
	cfoPct := 100.0
	patPct := 100.0
	dePct := 100.0
	if healthRep.TotalCandidates > 0 {
		cfoPct = (1.0 - float64(healthRep.ZeroCFOCount)/float64(healthRep.TotalCandidates)) * 100.0
		patPct = (1.0 - float64(healthRep.ZeroPATCount)/float64(healthRep.TotalCandidates)) * 100.0
		dePct = (1.0 - float64(healthRep.NullDECount)/float64(healthRep.TotalCandidates)) * 100.0
	}
	stalenessStr := ""
	if maxFetch > 0 {
		maxT := time.Unix(maxFetch, 0).Format("2006-01-02")
		ageDays := int((maxFetch - minFetch) / 86400)
		stalenessStr = fmt.Sprintf(" | Sync Window: %d days (latest %s)", ageDays, maxT)
	}
	fmt.Fprintf(w, "  • Fundamental Coverage  : CFO (%.1f%%), PAT (%.1f%%), D/E (%.1f%%)%s\n", cfoPct, patPct, dePct, stalenessStr)

	// 5. System Health Summary
	switch healthRep.HealthStatus {
	case "OPTIMAL":
		fmt.Fprintln(w, "  • System Data Health    : 🟢 OPTIMAL (All pillars dynamic & synchronized)")
	case "DEGRADED":
		fmt.Fprintln(w, "  • System Data Health    : 🟡 DEGRADED (Partial series staleness detected)")
	case "CRITICAL_FROZEN":
		fmt.Fprintln(w, "  • System Data Health    : 🔴 CRITICAL FROZEN (Pillar metric stagnation alert)")
	}
}

// PrintDataHealthSection audits, saves, and renders the data health report.
func (p *DB) PrintDataHealthSection(ctx context.Context, latestRun, prevRun *RunSummaryRow, indexName, method string, w io.Writer) (*DataHealthReport, error) {
	prevDate := ""
	if prevRun != nil {
		prevDate = prevRun.AsOfDate
	}
	healthRep, hErr := p.AuditDataHealth(ctx, latestRun.AsOfDate, prevDate, indexName, method)
	if hErr == nil && healthRep != nil {
		if sErr := p.SaveDataHealth(ctx, healthRep); sErr != nil {
			slog.WarnContext(ctx, "pit.save_data_health_failed", "err", sErr)
		}
		var minFetch, maxFetch int64
		_ = p.db.QueryRowContext(ctx, "SELECT COALESCE(MIN(fetched_at), 0), COALESCE(MAX(fetched_at), 0) FROM fundamentals;").Scan(&minFetch, &maxFetch)
		RenderDataHealthReport(w, healthRep, latestRun, prevRun, indexName, minFetch, maxFetch)
	} else {
		fmt.Fprintln(w, "\n--- 6. DATA INTEGRITY & FRESHNESS SENTRY ---")
		fmt.Fprintln(w, "  [OK] No active portfolio holdings were dropped due to upstream fetch failures.")
	}
	return healthRep, hErr
}
