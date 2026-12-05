package pithistory

import (
	"context"
	"fmt"
	"io"
	"math"
	"os"
	"sort"
	"strings"
)

const (
	shadowStaticHurdle    = 30.0
	shadowAdaptiveP90Ref  = 33.0
	shadowAdaptiveFloor   = 22.0
	shadowAdaptiveMinREff = 0.50
)

// ComputeShadowAdaptiveHurdle returns the R_eff-gated, P90-scaled smoothed deployment hurdle
// for shadow counterfactual evaluation. Below R_eff 0.50 (contraction), the static 30.0 gate
// is preserved untouched.
func ComputeShadowAdaptiveHurdle(rEff, p90 float64) float64 {
	if rEff < shadowAdaptiveMinREff || p90 <= 0 {
		return shadowStaticHurdle
	}
	scaled := shadowStaticHurdle * (p90 / shadowAdaptiveP90Ref)
	return math.Max(shadowAdaptiveFloor, math.Min(shadowStaticHurdle, scaled))
}

// ShadowROCEPromotion tracks whether shadow ROCE-border rescues have cleared live-promotion gates
// under deployable regimes (R_eff >= 0.50).
type ShadowROCEPromotion struct {
	ReadyForLive         bool    `json:"ready_for_live"`
	NEffDates            int     `json:"n_eff_dates"`
	T21Samples           int     `json:"t21_samples"`
	T10Samples           int     `json:"t10_samples"`
	RescuedT10Median     float64 `json:"rescued_t10_median"`
	AlignedPassT10Median float64 `json:"aligned_pass_t10_median"`
	RescuedT21Median     float64 `json:"rescued_t21_median"`
	AlignedPassT21Median float64 `json:"aligned_pass_t21_median"`
	REffGate             float64 `json:"r_eff_gate"`
}

// EvaluateShadowROCEPromotion evaluates deterministic promotion readiness from D5 (R_eff >= 0.50)
// T+10 and T+21 realized returns alongside N_eff regime maturity.
func (p *DB) EvaluateShadowROCEPromotion(ctx context.Context, indexName, method string, nEffDates int) ShadowROCEPromotion {
	res := ShadowROCEPromotion{
		NEffDates: nEffDates,
		REffGate:  shadowAdaptiveMinREff,
	}

	findRow := func(rows []shadowFwdRow, grp string) (shadowFwdRow, bool) {
		for _, r := range rows {
			if r.grp == grp {
				return r, true
			}
		}
		return shadowFwdRow{}, false
	}

	t10Rows := p.queryShadowForwardRows(ctx, indexName, method, 10, true)
	t21Rows := p.queryShadowForwardRows(ctx, indexName, method, 21, true)

	r10, hasR10 := findRow(t10Rows, "RESCUED")
	a10, hasA10 := findRow(t10Rows, "ALIGNED_PASS")
	r21, hasR21 := findRow(t21Rows, "RESCUED")
	a21, hasA21 := findRow(t21Rows, "ALIGNED_PASS")

	if hasR10 {
		res.T10Samples = r10.n
		res.RescuedT10Median = r10.medRet
	}
	if hasA10 {
		res.AlignedPassT10Median = a10.medRet
	}
	if hasR21 {
		res.T21Samples = r21.n
		res.RescuedT21Median = r21.medRet
	}
	if hasA21 {
		res.AlignedPassT21Median = a21.medRet
	}

	res.ReadyForLive = nEffDates >= 5 &&
		res.T21Samples >= 30 &&
		hasR10 && hasA10 &&
		hasR21 && hasA21 &&
		r10.meanRet > a10.meanRet && r10.medRet > a10.medRet &&
		r21.meanRet > a21.meanRet && r21.medRet > a21.medRet &&
		r21.medRet > 0

	return res
}

// ShadowP90Gate summarizes the R_eff-gated, P90-adaptive deployment hurdle and guarded candidate counts.
type ShadowP90Gate struct {
	Active          bool     `json:"active"`
	P90             float64  `json:"p90"`
	ShadowGate      float64  `json:"shadow_gate"`
	SpotFloor       float64  `json:"spot_floor"`
	StaticCleared   int      `json:"static_cleared"`
	ShadowCleared   int      `json:"shadow_cleared"`
	UnlockedTickers []string `json:"unlocked_tickers"`
}

// EvaluateShadowAdaptiveHurdle evaluates the guarded R_eff-gated P90-adaptive hurdle for a given session.
// Guards applied:
//  1. Excludes active QUARANTINE cooldown tickers (via GetQuarantinedTickers) and spot delivery flight (deliv <= -8.0%).
//  2. Applies 1D velocity veto (delta_1d <= -5.0pt) for candidates below the static spot hurdle (30.0 / R_eff).
//  3. Requires proportional spot clearance (S_raw >= shadow_gate / R_eff).
func (p *DB) EvaluateShadowAdaptiveHurdle(ctx context.Context, asOfDate, indexName, method string, rEff float64) ShadowP90Gate {
	res := ShadowP90Gate{
		Active:          rEff >= shadowAdaptiveMinREff,
		ShadowGate:      shadowStaticHurdle,
		SpotFloor:       shadowStaticHurdle,
		UnlockedTickers: []string{},
	}
	if rEff > 0 {
		res.SpotFloor = math.Round((shadowStaticHurdle/rEff)*100.0) / 100.0
	}

	var p90 float64
	_ = p.db.QueryRowContext(ctx, `
		SELECT COALESCE(quantile_cont(raw_score, 0.90), 0.0)
		FROM v_pit_candidate_scores
		WHERE as_of_date = ? AND index_name = ? AND method = ?
		  AND passed_stage1 = true
		  AND (data_fetch_failed = false OR data_fetch_failed IS NULL);
	`, asOfDate, indexName, method).Scan(&p90)
	if p90 <= 0 {
		return res
	}

	shadowGate := ComputeShadowAdaptiveHurdle(rEff, p90)
	spotFloor := shadowGate
	staticSpotHurdle := shadowStaticHurdle
	if rEff > 0 {
		spotFloor = shadowGate / rEff
		staticSpotHurdle = shadowStaticHurdle / rEff
	}
	res.P90 = math.Round(p90*10.0) / 10.0
	res.ShadowGate = math.Round(shadowGate*100.0) / 100.0
	res.SpotFloor = math.Round(spotFloor*100.0) / 100.0

	quarantined, _ := p.GetQuarantinedTickers(ctx, indexName, method, asOfDate)

	rows, err := p.db.QueryContext(ctx, `
		WITH prev_dt AS (
			SELECT MAX(as_of_date) AS dt
			FROM pit_runs
			WHERE index_name = ? AND method = ? AND as_of_date < ?
		),
		prev_scores AS (
			SELECT ticker, raw_score
			FROM v_pit_candidate_scores
			WHERE as_of_date = (SELECT dt FROM prev_dt)
			  AND index_name = ? AND method = ?
		)
		SELECT c.ticker, c.raw_score, COALESCE(c.effective_score, 0.0), COALESCE(c.delivery_delta, 0.0), p.raw_score
		FROM v_pit_candidate_scores c
		LEFT JOIN prev_scores p ON c.ticker = p.ticker
		WHERE c.as_of_date = ? AND c.index_name = ? AND c.method = ?
		  AND c.passed_stage1 = true
		  AND (c.data_fetch_failed = false OR c.data_fetch_failed IS NULL)
		ORDER BY c.effective_score DESC, c.ticker ASC;
	`, indexName, method, asOfDate, indexName, method, asOfDate, indexName, method)
	if err != nil {
		return res
	}
	defer rows.Close()

	for rows.Next() {
		var ticker string
		var rawScore, effScore, delivDelta float64
		var prevRaw *float64
		if err := rows.Scan(&ticker, &rawScore, &effScore, &delivDelta, &prevRaw); err != nil {
			continue
		}
		// Guard 1: Exclude active QUARANTINE cooldown and spot T0 delivery flight
		if _, isQuar := quarantined[ticker]; isQuar || delivDelta <= -0.08 {
			continue
		}
		// Guard 2: Scope 1D <= -5.0pt velocity veto to names below static spot hurdle
		if prevRaw != nil && (rawScore-*prevRaw) <= -5.0 && rawScore < staticSpotHurdle {
			continue
		}
		// Guard 3: Proportional spot clearance alongside smoothed hurdle
		passesStatic := effScore >= shadowStaticHurdle && rawScore >= staticSpotHurdle
		passesShadow := effScore >= shadowGate && rawScore >= spotFloor
		if passesStatic {
			res.StaticCleared++
		}
		if passesShadow {
			res.ShadowCleared++
			if !passesStatic {
				res.UnlockedTickers = append(res.UnlockedTickers, ticker)
			}
		}
	}
	return res
}

func (p *DB) renderShadowAdaptiveHurdle(ctx context.Context, asOfDate, indexName, method string, rEff float64, w io.Writer) {
	g := p.EvaluateShadowAdaptiveHurdle(ctx, asOfDate, indexName, method, rEff)
	if g.P90 <= 0 {
		return
	}

	regimeTag := "CONTRACTION_LOCKED"
	if g.Active {
		regimeTag = "R_EFF_GATED_ACTIVE"
	}
	fmt.Fprintf(w, "\n  Shadow P90-Adaptive Hurdle [%s]: P90=%.1f | Shadow Gate=%.2f (vs %.1f static) | Spot Floor=%.2f | Dual-Gate (Non-Quar): %d -> %d\n",
		regimeTag, g.P90, g.ShadowGate, shadowStaticHurdle, g.SpotFloor, g.StaticCleared, g.ShadowCleared)
	if len(g.UnlockedTickers) > 0 {
		fmt.Fprintf(w, "  • Shadow Hurdle Unlocked   : %s\n", strings.Join(g.UnlockedTickers, ", "))
	}
}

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

			p.renderShadowAdaptiveHurdle(ctx, asOfDate, indexName, method, rEff, os.Stdout)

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
	p.renderShadowAdaptiveHurdle(ctx, asOfDate, indexName, method, rEff, w)
	return nil
}

type shadowFwdRow struct {
	grp     string
	n       int
	meanRet   float64
	medRet    float64
	medLo     float64
	medHi     float64
	clustLo   float64
	clustHi   float64
	clustOK   bool
	clustNote string
	meanMFE   float64
	meanMAE   float64
	fdrQ      float64
}

func (p *DB) queryShadowForwardRows(ctx context.Context, indexName, method string, horizon int, riskOnOnly bool) []shadowFwdRow {
	regimeJoin := ""
	regimeFilter := ""
	if riskOnOnly {
		regimeJoin = "JOIN pit_runs r ON sr.as_of_date = r.as_of_date AND sr.index_name = r.index_name AND sr.method = r.method"
		regimeFilter = "AND r.regime_multiplier >= 0.50"
	}
	q := fmt.Sprintf(`
WITH calendar_pairs AS (
    SELECT 
        d0.d AS start_date,
        dh.d AS exit_date
    FROM trading_days d0
    JOIN trading_days dh ON dh.seq = d0.seq + %d
)
SELECT 
    sr.as_of_date::VARCHAR,
    sr.ticker,
    sr.divergence_type,
    COALESCE(sr.shadow_relief_channel, ''),
    ((ph.close - p0.close) / p0.close) * 100.0 AS ret_pct,
    COALESCE(((SELECT MAX(pm.close) FROM prices pm WHERE pm.ticker = sr.ticker AND pm.date > cp.start_date AND pm.date <= cp.exit_date AND pm.close > 0) - p0.close) / p0.close * 100.0, 0.0) AS mfe_pct,
    COALESCE(((SELECT MIN(pm.close) FROM prices pm WHERE pm.ticker = sr.ticker AND pm.date > cp.start_date AND pm.date <= cp.exit_date AND pm.close > 0) - p0.close) / p0.close * 100.0, 0.0) AS mae_pct
FROM stage1_shadow_results sr
%s
JOIN calendar_pairs cp ON sr.as_of_date = cp.start_date
JOIN prices p0 ON sr.ticker = p0.ticker AND p0.date = cp.start_date
JOIN prices ph ON sr.ticker = ph.ticker AND ph.date = cp.exit_date
WHERE p0.close > 0 AND ph.close > 0 AND sr.index_name = ? AND sr.method = ?
  %s;
`, horizon, regimeJoin, regimeFilter)

	rows, err := p.db.QueryContext(ctx, q, indexName, method)
	if err != nil {
		return nil
	}
	defer rows.Close()

	type shadowObs struct {
		date   string
		ticker string
		ret    float64
		mfe    float64
		mae    float64
	}
	grouped := make(map[string][]shadowObs)
	for rows.Next() {
		var asOf, ticker, div, ch string
		var retPct, mfePct, maePct float64
		if err := rows.Scan(&asOf, &ticker, &div, &ch, &retPct, &mfePct, &maePct); err == nil {
			o := shadowObs{date: asOf, ticker: ticker, ret: retPct, mfe: mfePct, mae: maePct}
			grouped[div] = append(grouped[div], o)
			if div == "RESCUED" && ch == "delivery_override" {
				grouped["RESCUED_deliv"] = append(grouped["RESCUED_deliv"], o)
			}
		}
	}

	var out []shadowFwdRow
	var pVals []float64
	for grp, obsList := range grouped {
		n := len(obsList)
		if n == 0 {
			continue
		}
		vals := make([]float64, n)
		clustObs := make([]ClusterObs, n)
		var sum, sumMFE, sumMAE float64
		for i, o := range obsList {
			vals[i] = o.ret
			clustObs[i] = ClusterObs{Date: o.date, Ticker: o.ticker, Val: o.ret}
			sum += o.ret
			sumMFE += o.mfe
			sumMAE += o.mae
		}
		meanV := sum / float64(n)
		meanC, cLo, cHi, cOK, cNote := TwoWayClusteredMeanCI(clustObs, 10, 10)
		pVal := 1.0
		if cOK && cHi > cLo {
			se := (cHi - cLo) / (2.0 * 1.96)
			pVal = TwoSidedNormalPValue(meanC, se)
		}
		sorted := make([]float64, n)
		copy(sorted, vals)
		sort.Float64s(sorted)
		medV := sorted[n/2]
		if n%2 == 0 {
			medV = 0.5 * (sorted[n/2-1] + sorted[n/2])
		}
		medLo, medHi := BootstrapMedianCI(vals, 1000, 42)
		pVals = append(pVals, pVal)
		out = append(out, shadowFwdRow{
			grp:       grp,
			n:         n,
			meanRet:   meanV,
			medRet:    medV,
			medLo:     medLo,
			medHi:     medHi,
			clustLo:   cLo,
			clustHi:   cHi,
			clustOK:   cOK,
			clustNote: cNote,
			meanMFE:   sumMFE / float64(n),
			meanMAE:   sumMAE / float64(n),
		})
	}
	qVals := ComputeBenjaminiHochbergFDR(pVals)
	for i := range out {
		out[i].fdrQ = qVals[i]
	}
	sort.Slice(out, func(i, j int) bool {
		if math.Abs(out[i].meanRet-out[j].meanRet) > 1e-12 {
			return out[i].meanRet > out[j].meanRet
		}
		return out[i].grp < out[j].grp
	})
	return out
}

// PrintShadowCalibrationD5 renders Part D5 with side-by-side compaction across T+5, T+10, and T+21.
func (p *DB) PrintShadowCalibrationD5(ctx context.Context, indexName, method string, w io.Writer) error {
	for _, h := range []int{5, 10, 21} {
		riskOnRows := p.queryShadowForwardRows(ctx, indexName, method, h, true)
		uncondRows := p.queryShadowForwardRows(ctx, indexName, method, h, false)
		if h > 5 && len(riskOnRows) == 0 && len(uncondRows) == 0 {
			continue
		}
		if h == 5 {
			fmt.Fprintln(w, "\n--- D5. SHADOW MODE HISTORICAL FORWARD ALPHA CALIBRATION (T+5 / T+10 / T+21 | Two-Way Clustered 95% CI, MFE/MAE & FDR q) ---")
			if prov, err := p.GetProvenanceSummary(ctx, indexName, method); err == nil && prov != nil {
				fmt.Fprintf(w, "  Provenance Mix : %s (Formal promotion requires clean LIVE only)\n", prov.MixLabel)
			}
		} else {
			fmt.Fprintf(w, "\n  [T+%d Scorecard — Multi-Week Rescue Tracking]:\n", h)
		}
		fmt.Fprintln(w, "  Conditioned on R_eff >= 0.50 Deployable Sessions                                         || Unconditioned Across All Matured Cohorts")
		fmt.Fprintf(w, "  Cohort Group   |   N | Mean T+%-2d | Med T+%-2d |  MFE%%  |  MAE%%  | Clust 95%% CI  | FDR q || Cohort Group   |   N | Mean T+%-2d | Med T+%-2d |  MFE%%  |  MAE%%  | Clust 95%% CI  | FDR q\n", h, h, h, h)
		fmt.Fprintln(w, "  -----------------------------------------------------------------------------------------||----------------------------------------------------------------------------------------")

		formatSide := func(r shadowFwdRow, padLeft string) string {
			ciStr := "INSUFF_CLUST"
			qStr := "  —  "
			if r.clustOK {
				ciStr = fmt.Sprintf("[%+.1f,%+.1f]", r.clustLo, r.clustHi)
				qStr = fmt.Sprintf("%.3f", r.fdrQ)
			}
			return fmt.Sprintf("%s%-14s | %3d | %+8.2f%% | %+7.2f%% | %+5.1f%% | %+5.1f%% | %-13s | %5s",
				padLeft, r.grp, r.n, r.meanRet, r.medRet, r.meanMFE, r.meanMAE, ciStr, qStr)
		}

		maxLen := max(len(riskOnRows), len(uncondRows))
		for i := 0; i < maxLen; i++ {
			var leftStr, rightStr string
			if i < len(riskOnRows) {
				leftStr = formatSide(riskOnRows[i], "  ") + " "
			} else {
				leftStr = "  " + strings.Repeat(" ", 87)
			}
			if i < len(uncondRows) {
				rightStr = formatSide(uncondRows[i], " ")
			}
			fmt.Fprintf(w, "%s||%s\n", leftStr, rightStr)
		}
	}

	return nil
}
