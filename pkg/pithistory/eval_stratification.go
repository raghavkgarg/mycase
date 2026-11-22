package pithistory

import (
	"context"
	"fmt"
	"io"
	"os"
)

// PrintRegimeConditionalReturns stratifies realized forward returns by macro market regime state (Section 12).
func (p *DB) PrintRegimeConditionalReturns(ctx context.Context, indexName, method string) error {
	return p.RenderRegimeConditionalReturnsD6(ctx, indexName, method, os.Stdout)
}

// RenderRegimeConditionalReturnsD6 renders Section D6 regime-conditional forward returns to an io.Writer.
func (p *DB) RenderRegimeConditionalReturnsD6(ctx context.Context, indexName, method string, w io.Writer) error {
	indexName = NormalizeIndexName(indexName)
	fmt.Fprintln(w, "\n--- D6. REGIME-CONDITIONAL FORWARD RETURN STRATIFICATION (§6G) ---")

	// Automatically backfill any candidate forward returns that have reached T+21 trading sessions
	_, _ = p.BackfillForwardReturns(ctx)

	q := `
WITH bench_by_session AS (
    SELECT 
        as_of_date,
        index_name,
        method,
        AVG(forward_return_21d) AS bench_ew_21d
    FROM pit_candidate_scores
    WHERE forward_return_21d IS NOT NULL AND index_name = ? AND method = ?
    GROUP BY as_of_date, index_name, method
),
survivors AS (
    SELECT 
        c.as_of_date,
        r.regime_multiplier,
        CASE 
            WHEN r.regime_multiplier < 0.30 THEN 'Severe Contraction (R < 0.30)'
            WHEN r.regime_multiplier < 0.50 THEN 'Transitional (0.30 <= R < 0.50)'
            ELSE 'Expansion (R >= 0.50)'
        END AS regime_band,
        c.raw_score,
        c.forward_return_21d,
        b.bench_ew_21d,
        (c.forward_return_21d - b.bench_ew_21d) AS excess_alpha
    FROM pit_candidate_scores c
    JOIN pit_runs r ON c.as_of_date = r.as_of_date AND c.index_name = r.index_name AND c.method = r.method
    JOIN bench_by_session b ON c.as_of_date = b.as_of_date AND c.index_name = b.index_name AND c.method = b.method
    WHERE c.index_name = ? AND c.method = ? AND c.passed_stage1 = true AND c.forward_return_21d IS NOT NULL
)
SELECT 
    regime_band,
    COUNT(DISTINCT as_of_date) AS session_dates,
    COUNT(*) AS samples,
    ROUND(AVG(raw_score), 1) AS avg_raw_score,
    ROUND(AVG(forward_return_21d) * 100.0, 2) AS avg_fwd_21d,
    ROUND(AVG(bench_ew_21d) * 100.0, 2) AS avg_bench_21d,
    ROUND(AVG(excess_alpha) * 100.0, 2) AS avg_excess_alpha,
    ROUND(COUNT(CASE WHEN forward_return_21d > 0 THEN 1 END) * 100.0 / NULLIF(COUNT(*), 0), 1) AS win_rate_pct,
    ROUND(COUNT(CASE WHEN excess_alpha > 0 THEN 1 END) * 100.0 / NULLIF(COUNT(*), 0), 1) AS alpha_hit_rate_pct
FROM survivors
GROUP BY regime_band
ORDER BY MIN(regime_multiplier) DESC;
`
	rows, err := p.db.QueryContext(ctx, q, indexName, method, indexName, method)
	if err != nil {
		return fmt.Errorf("querying regime-conditional returns: %w", err)
	}
	defer rows.Close()

	fmt.Fprintf(w, "  %-32s | %-5s | %-7s | %-9s | %-11s | %-11s | %-12s | %-8s | %-11s | %s\n",
		"Regime Band", "Dates", "Samples", "Avg Score", "Avg 21D Ret", "Bench 21D", "Excess Alpha", "Win Rate", "Alpha Hit %", "Guardrail Status")
	fmt.Fprintln(w, "  -------------------------------------------------------------------------------------------------------------------------------------------------")

	count := 0
	for rows.Next() {
		count++
		var band string
		var sessionDates, samples int
		var avgScore, avgReturn, benchReturn, excessAlpha, winRate, alphaHitRate float64
		if err := rows.Scan(&band, &sessionDates, &samples, &avgScore, &avgReturn, &benchReturn, &excessAlpha, &winRate, &alphaHitRate); err != nil {
			continue
		}
		guardrail := "OK"
		if sessionDates < 5 {
			guardrail = "⚠️ [DATA ACCUMULATION: N_eff < 5]"
		}
		fmt.Fprintf(w, "  %-32s | %5d | %7d | %9.1f | %+10.2f%% | %+10.2f%% | %+11.2f%% | %7.1f%% | %10.1f%% | %s\n",
			band, sessionDates, samples, avgScore, avgReturn, benchReturn, excessAlpha, winRate, alphaHitRate, guardrail)
	}

	if count == 0 {
		var earliestDate, maturationDate string
		var sessionsElapsed int
		progressQuery := `
SELECT 
    COALESCE(strftime(MIN(r.as_of_date), '%Y-%m-%d'), ''),
    COALESCE((
        SELECT (SELECT seq FROM trading_days WHERE d = (SELECT MAX(as_of_date) FROM pit_runs WHERE index_name = ? AND method = ?))
             - (SELECT seq FROM trading_days WHERE d = MIN(r.as_of_date))
    ), 0),
    COALESCE(strftime((
        SELECT d FROM trading_days 
        WHERE seq = (SELECT seq FROM trading_days WHERE d = MIN(r.as_of_date)) + 21
    ), '%Y-%m-%d'), '2026-09-29')
FROM pit_runs r
WHERE r.index_name = ? AND r.method = ?;
`
		_ = p.db.QueryRowContext(ctx, progressQuery, indexName, method, indexName, method).Scan(&earliestDate, &sessionsElapsed, &maturationDate)

		fmt.Fprintln(w, "  Realized 21-day forward returns pending accumulation of T+21 trading sessions.")
		if earliestDate != "" {
			fmt.Fprintf(w, "  Cohort Maturity Status : %d / 21 trading sessions elapsed since earliest run (%s).\n", sessionsElapsed, earliestDate)
			remaining := 21 - sessionsElapsed
			if remaining > 0 {
				fmt.Fprintf(w, "  Earliest Cohort Focus  : First cohort matures on %s (in %d trading session(s)).\n", maturationDate, remaining)
			}
		}
	}

	return nil
}
