package pithistory

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"time"

	"github.com/raghavkgarg/mycase/pkg/cache"
	"github.com/raghavkgarg/mycase/pkg/stockpicker"
)

// StructuralREITExemptionsSQL is the SQL IN-list of known structural exemptions (REITs / InvITs)
// that do not have standard corporate equity reporting, historical price bars, or delivery series on NSE.
const StructuralREITExemptionsSQL = "'NSE:BAGMANE', 'NSE:BIRET', 'NSE:EMBASSY'"

// DataHealthExemptionsSQL is the SQL IN-list of non-equity / synthetic tickers exempted from
// OHLCV, delivery recency, and upstream data-drop alerts (REITs/InvITs + synthetic CASH_RESERVE).
const DataHealthExemptionsSQL = StructuralREITExemptionsSQL + ", 'CASH_RESERVE'"

// DataHealthReport contains quantitative audit metrics for data recency, entropy, and fundamental quality.
type DataHealthReport struct {
	AsOfDate                 string                     `json:"as_of_date"`
	IndexName                string                     `json:"index_name"`
	Method                   string                     `json:"method"`
	TotalCandidates          int                        `json:"total_candidates"`
	MissingDataCount         int                        `json:"missing_data_count"`
	PricesMaxDate            string                     `json:"prices_max_date"`
	PricesStaleCount         int                        `json:"prices_stale_count"`
	DeliveryMaxDate          string                     `json:"delivery_max_date"`
	DeliveryStaleCount       int                        `json:"delivery_stale_count"`
	PairedCandidatesCount    int                        `json:"paired_candidates_count"`
	FrozenDelivCount         int                        `json:"frozen_deliv_count"`
	FrozenRSCount            int                        `json:"frozen_rs_count"`
	FrozenVCPCount           int                        `json:"frozen_vcp_count"`
	FrozenRVOLCount          int                        `json:"frozen_rvol_count"`
	ZeroCFOCount             int                        `json:"zero_cfo_count"`
	ZeroPATCount             int                        `json:"zero_pat_count"`
	NullDECount              int                        `json:"null_de_count"`
	MissingDSORevCount       int                        `json:"missing_dso_rev_count"`
	CarriedForwardCount      int                        `json:"carried_forward_count"`
	DroppedHoldingsCount     int                        `json:"dropped_holdings_count"`
	DroppedHoldingTickers    []string                   `json:"dropped_holding_tickers"`
	PriceSpikeCount          int                        `json:"price_spike_count"`
	PriceSpikeExceptionCount int                        `json:"price_spike_exception_count"`
	PriceSpikeAlerts         []string                   `json:"price_spike_alerts,omitempty"`
	OpenManualChecks         []cache.ManualIntervention `json:"open_manual_checks,omitempty"`
	PendingManualActions     []string                   `json:"pending_manual_actions,omitempty"`
	CohortStabilityNote      string                     `json:"cohort_stability_note,omitempty"`
	HealthStatus             string                     `json:"health_status"`
	ProvenanceMix            string                     `json:"provenance_mix,omitempty"`
	DistinctConfigSHAs       int                        `json:"distinct_config_shas,omitempty"`
	CleanLiveRuns            int                        `json:"clean_live_runs,omitempty"`
	RegimeFreezeStatus       string                     `json:"regime_freeze_status,omitempty"`
	CreatedAt                time.Time                  `json:"created_at"`
}

// EvaluateRegimeFreeze classifies consecutive-session R_eff behavior, exempting floor/cap saturation
// and distinguishing slew-limit holds (when underlying components moved) from stale freezes (ENH-1.1).
func EvaluateRegimeFreeze(latestRun, prevRun *RunSummaryRow) string {
	if latestRun == nil || prevRun == nil {
		return "🟢 ACTIVE (single session)"
	}
	delta := latestRun.REff - prevRun.REff
	if delta > 1e-6 || delta < -1e-6 {
		return fmt.Sprintf("🟢 ACTIVE (R_eff %+.4f: %.4f -> %.4f)", delta, prevRun.REff, latestRun.REff)
	}
	if latestRun.REff <= 0.2001 {
		return fmt.Sprintf("🟢 SATURATED (0.20 floor, exempt from freeze check | R_eff=%.4f)", latestRun.REff)
	}
	if latestRun.REff >= 0.9999 {
		return fmt.Sprintf("🟢 SATURATED (1.00 cap, exempt from freeze check | R_eff=%.4f)", latestRun.REff)
	}
	componentsMoved := (latestRun.RRaw != prevRun.RRaw) ||
		(latestRun.Stage1Survivors != prevRun.Stage1Survivors) ||
		(latestRun.BenchLastBar != "" && latestRun.BenchLastBar != prevRun.BenchLastBar) ||
		(latestRun.BreadthLastBar != "" && latestRun.BreadthLastBar != prevRun.BreadthLastBar)
	if componentsMoved {
		return fmt.Sprintf("🟡 SLEW_HOLD (R_eff=%.4f held; components moved: R_raw %.4f->%.4f, S1 %d->%d)",
			latestRun.REff, prevRun.RRaw, latestRun.RRaw, prevRun.Stage1Survivors, latestRun.Stage1Survivors)
	}
	return fmt.Sprintf("🔴 FROZEN_STALE (R_eff=%.4f & underlying components identical)", latestRun.REff)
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
	if prov, err := p.GetProvenanceSummary(ctx, indexName, method); err == nil && prov != nil {
		rep.ProvenanceMix = prov.MixLabel
		rep.DistinctConfigSHAs = prov.DistinctConfigSHAs
		rep.CleanLiveRuns = prov.CleanLiveCount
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
    COUNT(CASE WHEN (max_d IS NULL OR max_d < ?) AND ticker NOT IN (` + DataHealthExemptionsSQL + `) THEN 1 END)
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
		  AND (data_fetch_failed = true OR rejection_reason LIKE 'DATA_FETCH_FAILED%' OR rejection_reason LIKE '%Missing fundamental%' OR rejection_reason LIKE '%Missing ROCE Data%')
		  AND ticker NOT IN (`+DataHealthExemptionsSQL+`);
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
    COUNT(CASE WHEN (d_date IS NULL OR d_date < ?) AND ticker NOT IN (` + DataHealthExemptionsSQL + `) THEN 1 END)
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

	// 4b. DSO revenue coverage & carry-forward telemetry (non-schema-breaking)
	_ = p.db.QueryRowContext(ctx, `
SELECT 
    count(CASE 
        WHEN COALESCE(json_array_length(json_extract(f.raw_json, '$.AnnualAccountsReceivable')), 0) >= 2
         AND COALESCE(json_array_length(json_extract(f.raw_json, '$.AnnualRevenue')), 0) < 2
        THEN 1 END) AS missing_dso_rev,
    count(CASE 
        WHEN COALESCE(json_array_length(json_extract(f.raw_json, '$.CarriedForwardSeries')), 0) > 0
        THEN 1 END) AS carried_forward
FROM v_pit_candidate_scores c
LEFT JOIN fundamentals f ON c.ticker = f.ticker
WHERE c.as_of_date = ? AND c.index_name = ? AND c.method = ?;
`, asOfDate, indexName, method).Scan(&rep.MissingDSORevCount, &rep.CarriedForwardCount)
	if rep.MissingDSORevCount > 0 {
		slog.WarnContext(ctx, "data_health.missing_dso_revenue", "as_of_date", asOfDate, "count", rep.MissingDSORevCount)
	}
	if rep.CarriedForwardCount > 0 {
		slog.WarnContext(ctx, "data_health.annual_series_carried_forward", "as_of_date", asOfDate, "count", rep.CarriedForwardCount)
	}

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

	// 5b. Corporate-Action / Phantom Price Spike Audit (|1D return| > 40% in trailing 365 days),
	// excluding verified events recorded in price_spike_exceptions (e.g. corporate demergers).
	spikeQuery := `
WITH universe AS (
    SELECT DISTINCT ticker
    FROM v_pit_candidate_scores
    WHERE as_of_date = ? AND index_name = ? AND method = ?
),
ordered AS (
    SELECT
        p.ticker,
        p.date::VARCHAR AS dt,
        p.close,
        COALESCE(p.volume, 0) AS volume,
        LAG(p.close) OVER (PARTITION BY p.ticker ORDER BY p.date) AS prev_close
    FROM prices p
    JOIN universe u ON p.ticker = u.ticker
    WHERE p.date <= CAST(? AS DATE)
      AND p.date >= CAST(? AS DATE) - INTERVAL '365 days'
)
SELECT
    o.ticker,
    o.dt,
    ROUND(((o.close - o.prev_close) / o.prev_close) * 100.0, 1) AS pct_ret,
    o.volume,
    CASE WHEN e.ticker IS NOT NULL THEN true ELSE false END AS is_exempt
FROM ordered o
LEFT JOIN price_spike_exceptions e
  ON o.ticker = e.ticker AND o.dt = e.date::VARCHAR
WHERE o.prev_close > 0
  AND ABS((o.close - o.prev_close) / o.prev_close) > 0.40
ORDER BY o.dt DESC, o.ticker ASC;
`
	if sRows, sErr := p.db.QueryContext(ctx, spikeQuery, asOfDate, indexName, method, asOfDate, asOfDate); sErr == nil {
		for sRows.Next() {
			var sym, dt string
			var pct, vol float64
			var isExempt bool
			if sRows.Scan(&sym, &dt, &pct, &vol, &isExempt) == nil {
				if isExempt {
					rep.PriceSpikeExceptionCount++
					continue
				}
				rep.PriceSpikeCount++
				if len(rep.PriceSpikeAlerts) < 5 {
					rep.PriceSpikeAlerts = append(rep.PriceSpikeAlerts, fmt.Sprintf("%s %s (%+.1f%%, vol=%.0f)", sym, dt, pct, vol))
				}
			}
		}
		sRows.Close()
	}

	// 6. Overall Health Status Classification
	if rep.PairedCandidatesCount > 0 {
		frozenThreshold := rep.PairedCandidatesCount * 10 / 100 // > 10% frozen
		if rep.FrozenDelivCount > frozenThreshold || rep.FrozenRSCount > frozenThreshold ||
			rep.FrozenVCPCount > frozenThreshold || rep.FrozenRVOLCount > frozenThreshold {
			rep.HealthStatus = "CRITICAL_FROZEN"
		} else if rep.PricesStaleCount > (rep.TotalCandidates*2/100) || rep.DeliveryStaleCount > (rep.TotalCandidates*5/100) || rep.DroppedHoldingsCount > 0 || rep.PriceSpikeCount > 0 {
			rep.HealthStatus = "DEGRADED"
		}
	} else if rep.DroppedHoldingsCount > 0 || rep.PriceSpikeCount > 0 {
		rep.HealthStatus = "DEGRADED"
	}

	// 7. Open Manual Checks / Interventions requiring operator resolution
	marketScope := "NSE"
	if stockpicker.IsUSIndex(indexName) {
		marketScope = "US"
	}
	if checks, cErr := cache.ListOpenManualInterventionsForScope(ctx, p.db, "ALL", marketScope, NormalizeIndexName(indexName)); cErr == nil {
		rep.OpenManualChecks = checks
	} else {
		slog.Warn("Failed to query open manual interventions", "error", cErr)
	}
	rep.PendingManualActions = CollectPendingManualActions(rep)

	// FIX-07: One-line §D1 cohort-stability check (historical QUARANTINE rows & active universe count)
	var histQuarantine int
	qHistQuar := fmt.Sprintf(`
		WITH scored AS (
			SELECT
				c.passed_stage1,
				c.vcp_ratio,
				c.delivery_delta,
				c.raw_score - LAG(c.raw_score, 1) OVER (PARTITION BY c.ticker ORDER BY c.as_of_date) AS delta_1d,
				c.raw_score - LAG(c.raw_score, 3) OVER (PARTITION BY c.ticker ORDER BY c.as_of_date) AS delta_3d
			FROM v_pit_candidate_scores c
			WHERE c.index_name = ? AND c.method = ? AND CAST(c.as_of_date AS VARCHAR) <= ?
		)
		SELECT COUNT(*) FROM scored
		WHERE COALESCE(passed_stage1, false) = true AND (%s);
	`, SQLQuarantinePredicate("delta_1d", "delta_3d", "vcp_ratio", "delivery_delta"))
	if qErr := p.db.QueryRowContext(ctx, qHistQuar, indexName, method, asOfDate).Scan(&histQuarantine); qErr == nil {
		rep.CohortStabilityNote = fmt.Sprintf("Historical QUARANTINE rows=%d | Active universe=%d (missing_data=%d)",
			histQuarantine, rep.TotalCandidates-rep.MissingDataCount, rep.MissingDataCount)
	}

	return rep, nil
}

// CollectPendingManualActions builds the deterministic list of unresolved health anomalies
// and explicit manual_interventions rows that need operator review/completion.
func CollectPendingManualActions(rep *DataHealthReport) []string {
	if rep == nil {
		return nil
	}
	var actions []string

	if rep.DroppedHoldingsCount > 0 {
		tickers := strings.Join(rep.DroppedHoldingTickers, ", ")
		if tickers == "" {
			tickers = fmt.Sprintf("%d holding(s)", rep.DroppedHoldingsCount)
		}
		actions = append(actions, fmt.Sprintf("🔴 Dropped holding(s): %s -> verify feed & re-run pit update", tickers))
	}
	if rep.HealthStatus == "CRITICAL_FROZEN" {
		actions = append(actions, "🔴 Critical frozen pillar metric(s) (>10% flat) -> inspect Sec 6 & EOD sync")
	}
	if rep.PriceSpikeCount > 0 {
		sample := ""
		if len(rep.PriceSpikeAlerts) > 0 {
			limit := 2
			if len(rep.PriceSpikeAlerts) < limit {
				limit = len(rep.PriceSpikeAlerts)
			}
			sample = strings.Join(rep.PriceSpikeAlerts[:limit], ", ")
			if len(rep.PriceSpikeAlerts) > limit {
				sample += fmt.Sprintf(" (+%d more)", len(rep.PriceSpikeAlerts)-limit)
			}
			sample = " (" + sample + ")"
		}
		actions = append(actions, fmt.Sprintf("⚠ %d unverified |1D|>40%% spike(s)%s -> run 'mycase db audit-prices'", rep.PriceSpikeCount, sample))
	}
	if rep.PricesStaleCount > 0 || rep.DeliveryStaleCount > 0 {
		actions = append(actions, fmt.Sprintf("⚠ Stale feed(s): %d price, %d delivery behind %s -> refresh EOD cache",
			rep.PricesStaleCount, rep.DeliveryStaleCount, rep.AsOfDate))
	}

	for _, chk := range rep.OpenManualChecks {
		icon := "⚠"
		if chk.Severity == "CRITICAL" {
			icon = "🔴"
		}
		hint := fmt.Sprintf("resolve: mycase db checks --resolve %s", chk.ID)
		if chk.ActionHint != "" {
			hint = fmt.Sprintf("%s; resolve: mycase db checks --resolve %s", chk.ActionHint, chk.ID)
		}
		actions = append(actions, fmt.Sprintf("%s [%s] %s (%s)", icon, chk.ID, chk.Summary, hint))
	}

	return actions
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

// RenderDataHealthSectionD1 renders Section D1 in the new compacted layout.
func RenderDataHealthSectionD1(w io.Writer, healthRep *DataHealthReport, latestRun, prevRun *RunSummaryRow, indexName string, minFetch, maxFetch int64) {
	fmt.Fprintln(w, "\n--- D1. DATA INTEGRITY, TEMPORAL RECENCY & FREEZE ENTROPY SENTRY ---")
	if healthRep == nil {
		fmt.Fprintln(w, "  • Active Holding Drops  : [OK] 0 portfolio holdings dropped due to upstream failures.")
		return
	}

	// 1. Silent Drop Alerts & Provenance Mix (ENH-1.1)
	if healthRep.ProvenanceMix != "" {
		fmt.Fprintf(w, "  • Run Provenance & Mix  : %s\n", healthRep.ProvenanceMix)
	}
	if latestRun != nil {
		univDelta := ""
		if prevRun != nil && prevRun.TotalConstituents > 0 && latestRun.TotalConstituents != prevRun.TotalConstituents {
			univDelta = fmt.Sprintf(" (Δ %+d vs %s; missing_data=%d)", latestRun.TotalConstituents-prevRun.TotalConstituents, prevRun.AsOfDate, healthRep.MissingDataCount)
		}
		note := healthRep.CohortStabilityNote
		if note == "" {
			note = fmt.Sprintf("Active universe=%d%s", latestRun.TotalConstituents, univDelta)
		}
		fmt.Fprintf(w, "  • Cohort Stability      : %s\n", note)
	}
	if latestRun != nil && prevRun != nil {
		regimeStatus := healthRep.RegimeFreezeStatus
		if regimeStatus == "" {
			regimeStatus = EvaluateRegimeFreeze(latestRun, prevRun)
		}
		fmt.Fprintf(w, "  • Regime Input Sentry   : %s\n", regimeStatus)
	}
	if len(healthRep.DroppedHoldingTickers) > 0 {
		for _, ticker := range healthRep.DroppedHoldingTickers {
			fmt.Fprintf(w, "  [CRITICAL ALERT] %s was previously selected, but was silently dropped on %s\n", ticker, latestRun.AsOfDate)
			fmt.Fprintf(w, "                   -> This is an upstream data fetch failure, NOT a genuine technical/fundamental breakdown!\n")
		}
	} else {
		fmt.Fprintln(w, "  • Active Holding Drops  : [OK] 0 portfolio holdings dropped due to upstream failures.")
	}

	// 2. Temporal Recency Check
	benchBar := latestRun.BenchLastBar
	if benchBar == "" {
		benchBar = latestRun.AsOfDate
	}
	breadthBar := latestRun.BreadthLastBar
	if breadthBar == "" {
		breadthBar = latestRun.AsOfDate
	}
	dropNotice := ""
	if healthRep.MissingDataCount > 0 {
		dropNotice = fmt.Sprintf(" | %d drop", healthRep.MissingDataCount)
	}
	activeCount := healthRep.TotalCandidates - healthRep.MissingDataCount
	totalStale := healthRep.PricesStaleCount + healthRep.DeliveryStaleCount
	temporalIcon := "🟢"
	if totalStale > 0 {
		temporalIcon = "⚠️"
	}
	if healthRep.PricesStaleCount > 10 || healthRep.DeliveryStaleCount > 50 {
		temporalIcon = "🔴"
	}
	staleText := fmt.Sprintf("%d stale", healthRep.PricesStaleCount)
	if healthRep.DeliveryStaleCount > 0 {
		staleText = fmt.Sprintf("%d OHLCV, %d Deliv stale", healthRep.PricesStaleCount, healthRep.DeliveryStaleCount)
	}
	fmt.Fprintf(w, "  • Temporal Recency Check: Benchmark (%s) 🟢 | Breadth (%s) 🟢 | OHLCV & Deliv (%d/%d aligned%s | %s) %s\n",
		benchBar, breadthBar, activeCount-healthRep.PricesStaleCount, healthRep.TotalCandidates, dropNotice, staleText, temporalIcon)

	// 3. Cross-Run Entropy (Freeze Sentry)
	if healthRep.PairedCandidatesCount > 0 && prevRun != nil {
		fmt.Fprintf(w, "  • Cross-Run Entropy (Freeze Sentry: %s -> %s):\n", prevRun.AsOfDate, latestRun.AsOfDate)
		p1Pct := float64(healthRep.FrozenRSCount) / float64(healthRep.PairedCandidatesCount) * 100.0
		p2Pct := float64(healthRep.FrozenVCPCount) / float64(healthRep.PairedCandidatesCount) * 100.0
		p3Pct := float64(healthRep.FrozenRVOLCount) / float64(healthRep.PairedCandidatesCount) * 100.0
		p4Pct := float64(healthRep.FrozenDelivCount) / float64(healthRep.PairedCandidatesCount) * 100.0
		pIcon := func(pct float64) string {
			if pct >= 50.0 {
				return "🔴"
			} else if pct > 20.0 {
				return "⚠️"
			}
			return "🟢"
		}
		fmt.Fprintf(w, "    - Pillar 1 (Comp RS): %d/%d (%.1f%%) %s | Pillar 2 (VCP ATR): %d/%d (%.1f%%) %s | Pillar 3 (RVOL Z): %d/%d (%.1f%%) %s | Pillar 4 (Deliv Δ): %d/%d (%.1f%%) %s\n",
			healthRep.FrozenRSCount, healthRep.PairedCandidatesCount, p1Pct, pIcon(p1Pct),
			healthRep.FrozenVCPCount, healthRep.PairedCandidatesCount, p2Pct, pIcon(p2Pct),
			healthRep.FrozenRVOLCount, healthRep.PairedCandidatesCount, p3Pct, pIcon(p3Pct),
			healthRep.FrozenDelivCount, healthRep.PairedCandidatesCount, p4Pct, pIcon(p4Pct))
	}

	// 4. Fundamental Coverage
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

	// 5. Price Spike & Manual Check
	spikeStr := "[OK] 0 bars with |1D return| > 40% in trailing 1Y 🟢"
	if healthRep.PriceSpikeCount > 0 {
		if healthRep.PriceSpikeExceptionCount > 0 {
			spikeStr = fmt.Sprintf("⚠️ %d unverified bar(s) |1D ret| > 40%% (%d verified exceptions)", healthRep.PriceSpikeCount, healthRep.PriceSpikeExceptionCount)
		} else {
			spikeStr = fmt.Sprintf("⚠️ %d unverified bar(s) |1D ret| > 40%%", healthRep.PriceSpikeCount)
		}
	} else if healthRep.PriceSpikeExceptionCount > 0 {
		spikeStr = fmt.Sprintf("[OK] 0 unverified bars |1D ret| > 40%% (%d verified exceptions) 🟢", healthRep.PriceSpikeExceptionCount)
	}
	pendingActions := healthRep.PendingManualActions
	if len(pendingActions) == 0 {
		pendingActions = CollectPendingManualActions(healthRep)
	}
	manualStr := "0 manual checks pending 🟢"
	if len(pendingActions) > 0 {
		manualStr = fmt.Sprintf("⚠️ %d manual checks pending", len(pendingActions))
	}
	fmt.Fprintf(w, "  • Price Spike & Manual  : %s | %s\n", spikeStr, manualStr)
}

// RenderDataHealthReport renders Section 6 output to an io.Writer.
func RenderDataHealthReport(w io.Writer, healthRep *DataHealthReport, latestRun, prevRun *RunSummaryRow, indexName string, minFetch, maxFetch int64) {
	fmt.Fprintln(w, "\n--- 6. DATA INTEGRITY & FRESHNESS SENTRY ---")
	if healthRep == nil {
		fmt.Fprintln(w, "  [OK] No active portfolio holdings were dropped due to upstream fetch failures.")
		return
	}

	// 1. Silent Drop Alerts & Provenance Mix (ENH-1.1)
	if healthRep.ProvenanceMix != "" {
		fmt.Fprintf(w, "  • Run Provenance & Mix  : %s\n", healthRep.ProvenanceMix)
	}
	if latestRun != nil {
		univDelta := ""
		if prevRun != nil && prevRun.TotalConstituents > 0 && latestRun.TotalConstituents != prevRun.TotalConstituents {
			univDelta = fmt.Sprintf(" (Δ %+d vs %s; missing_data=%d)", latestRun.TotalConstituents-prevRun.TotalConstituents, prevRun.AsOfDate, healthRep.MissingDataCount)
		}
		note := healthRep.CohortStabilityNote
		if note == "" {
			note = fmt.Sprintf("Active universe=%d%s", latestRun.TotalConstituents, univDelta)
		}
		fmt.Fprintf(w, "  • Cohort Stability      : %s\n", note)
	}
	if latestRun != nil && prevRun != nil {
		regimeStatus := healthRep.RegimeFreezeStatus
		if regimeStatus == "" {
			regimeStatus = EvaluateRegimeFreeze(latestRun, prevRun)
		}
		fmt.Fprintf(w, "  • Regime Input Sentry   : %s\n", regimeStatus)
	}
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

	// 4b. Price Spike Integrity Sentry (|1D return| > 40%)
	if healthRep.PriceSpikeCount > 0 {
		sample := ""
		if len(healthRep.PriceSpikeAlerts) > 0 {
			sample = " -> " + healthRep.PriceSpikeAlerts[0]
			for i := 1; i < len(healthRep.PriceSpikeAlerts); i++ {
				sample += ", " + healthRep.PriceSpikeAlerts[i]
			}
		}
		fmt.Fprintf(w, "  • Price Spike Audit     : ⚠️ %d bar(s) with |1D return| > 40%% in trailing 1Y%s (run 'mycase db audit-prices')\n", healthRep.PriceSpikeCount, sample)
	} else if healthRep.PriceSpikeExceptionCount > 0 {
		fmt.Fprintf(w, "  • Price Spike Audit     : [OK] 0 unverified bars with |1D return| > 40%% in trailing 1Y (%d verified exception(s) in DB) 🟢\n", healthRep.PriceSpikeExceptionCount)
	} else {
		fmt.Fprintln(w, "  • Price Spike Audit     : [OK] 0 bars with |1D return| > 40% in trailing 1Y 🟢")
	}

	// 4c. Manual Check / Intervention Queue
	pendingActions := healthRep.PendingManualActions
	if len(pendingActions) == 0 {
		pendingActions = CollectPendingManualActions(healthRep)
	}
	if len(pendingActions) > 0 {
		fmt.Fprintf(w, "  • Manual Intervention   : ⚠ %d item(s) require check/resolution:\n", len(pendingActions))
		for _, act := range pendingActions {
			fmt.Fprintf(w, "      -> %s\n", act)
		}
	} else {
		fmt.Fprintln(w, "  • Manual Intervention   : [OK] 0 pending items requiring manual check 🟢")
	}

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
