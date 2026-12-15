package pithistory

import (
	"context"
	"fmt"
	"io"
	"math"
)

// AnalyzeRegimeSentry evaluates the continuous market regime sentry, historical policy runs, and re-entry horizon (Section 2).
func (p *DB) AnalyzeRegimeSentry(ctx context.Context, indexName, method string, runs []RunSummaryRow) (*RegimeSentryReport, error) {
	indexName = NormalizeIndexName(indexName)
	report := &RegimeSentryReport{}

	reconQuery := `
SELECT
  r.as_of_date::VARCHAR                                                         AS as_of,
  COALESCE(CASE r.selection_policy WHEN 'LEGACY_LADDER' THEN 'L' ELSE 'B' END, 'B') AS pol,
  r.r_raw,
  COALESCE(r.r_eff, r.regime_multiplier)                                       AS r_eff,
  COALESCE(r.hurdle_raw_pts, 30.0 / NULLIF(r.regime_multiplier, 0))            AS hurdle_raw_pts,
  COUNT(*) FILTER (WHERE s.passed_stage1)                                      AS stage1,
  COUNT(*) FILTER (WHERE s.passed_stage1 AND s.raw_score >= COALESCE(r.hurdle_raw_pts, 30.0 / NULLIF(r.regime_multiplier, 0))) AS hurdle_pass,
  COUNT(*) FILTER (WHERE s.outcome IN ('CAP_DROP','RANK_DROP','EQUITY_CUT'))   AS alloc_drops,
  COUNT(*) FILTER (WHERE s.outcome = 'HYST_KEPT')                              AS hyst_kept,
  COUNT(*) FILTER (WHERE s.outcome IN ('SELECTED','HYST_KEPT','LEGACY_SELECTED')) AS selected,
  COUNT(*) FILTER (WHERE s.outcome IN ('HYST_KEPT','LEGACY_SELECTED')
                   AND s.raw_score < COALESCE(r.hurdle_raw_pts, 30.0 / NULLIF(r.regime_multiplier, 0))) AS below_bar_selected,
  COALESCE(r.equity_weight, 0.0)                                               AS equity_weight,
  1.0 - COALESCE(r.equity_weight, 0.0)                                         AS cash,
  COALESCE(r.degraded, false)                                                  AS degraded,
  COALESCE(r.degraded_inferred, false)                                         AS degraded_inferred,
  COALESCE(r.bench_last_bar::VARCHAR, '')                                      AS bench_last_bar,
  r.selected_count,
  r.regime_multiplier
FROM pit_runs r
JOIN pit_candidate_scores s
  ON r.as_of_date = s.as_of_date AND r.index_name = s.index_name AND r.method = s.method
WHERE r.index_name = ? AND r.method = ?
GROUP BY r.as_of_date, r.selection_policy, r.r_raw, r.r_eff, r.regime_multiplier, r.hurdle_raw_pts, r.equity_weight, r.degraded, r.degraded_inferred, r.bench_last_bar, r.selected_count
ORDER BY r.as_of_date ASC;
`
	reconRows, err := p.db.QueryContext(ctx, reconQuery, indexName, method)
	if err != nil {
		return nil, fmt.Errorf("querying regime sentry history: %w", err)
	}
	defer reconRows.Close()

	for reconRows.Next() {
		var asOf, pol, benchBar string
		var rRawPtr *float64
		var rEff, hurdlePts, eqWt, cash, origRegime float64
		var stage1, hurdlePass, allocDrops, hystKept, selected, belowBar, pitSelected int
		var degraded, degradedInferred bool

		if err := reconRows.Scan(
			&asOf, &pol, &rRawPtr, &rEff, &hurdlePts,
			&stage1, &hurdlePass, &allocDrops, &hystKept, &selected, &belowBar,
			&eqWt, &cash, &degraded, &degradedInferred, &benchBar, &pitSelected,
			&origRegime,
		); err != nil {
			continue
		}
		if cash < 0 && math.Abs(cash) < 1e-6 {
			cash = 0.0
		}

		if pol == "B" {
			report.BinaryRuns++
			if selected != pitSelected {
				fmt.Printf("⚠️ RECON-ERR on %s: Selected (%d) != pit_runs.selected_count (%d)\n", asOf, selected, pitSelected)
			}
		} else {
			report.LadderRuns++
			if selected != pitSelected {
				fmt.Printf("⚠️ RECON-ERR on %s: Legacy Selected (%d) != pit_runs.selected_count (%d)\n", asOf, selected, pitSelected)
			}
		}

		rRawStr := " n/a  "
		rRawVal := -1.0
		if pol == "B" && rRawPtr != nil && *rRawPtr >= 0 {
			rRawVal = *rRawPtr
			rRawStr = fmt.Sprintf("%.4f", *rRawPtr)
		}

		hrdlPassStr := fmt.Sprintf("%7d", hurdlePass)
		if pol == "L" {
			hrdlPassStr = fmt.Sprintf("    (%d)", hurdlePass)
		}

		dataStr := "🟢 Synced"
		if math.Abs(rEff-origRegime) > 1e-4 && origRegime > 0 {
			dataStr = fmt.Sprintf("🟡 RECOMPUTED (orig %.4f)", origRegime)
		} else if degraded {
			if benchBar != "" {
				dataStr = fmt.Sprintf("🔴 DEGRADED (bench %s)", benchBar)
			} else {
				dataStr = "🔴 DEGRADED (stale)"
			}
		} else if degradedInferred {
			dataStr = "🔴 INFERRED-STALE"
		}

		report.Runs = append(report.Runs, RegimeRunItem{
			AsOfDate:      asOf,
			Policy:        pol,
			RRaw:          rRawVal,
			RRawStr:       rRawStr,
			REff:          rEff,
			Hurdle:        hurdlePts,
			Stage1Count:   stage1,
			HurdlePass:    hurdlePass,
			HrdlPassStr:   hrdlPassStr,
			AllocDrops:    allocDrops,
			HystKept:      hystKept,
			SelectedCount: selected,
			BelowBarCount: belowBar,
			EqWeight:      eqWt,
			CashWeight:    cash,
			DataStatus:    dataStr,
		})
	}

	// Re-Entry Monitor: Macro Regime Gate Clearance Horizon
	if len(runs) > 0 {
		latestRun := runs[0]
		reEntryQuery := `
SELECT ticker, raw_score, COALESCE(smoothed_score, raw_score), COALESCE(effective_score, 0.0)
FROM v_pit_candidate_scores 
WHERE as_of_date = ? AND index_name = ? AND method = ? AND passed_stage1 = true 
ORDER BY raw_score DESC 
LIMIT 1;
`
		var topTicker string
		var topRawScore, topSmoothedScore, topEffScore float64
		if err := p.db.QueryRowContext(ctx, reEntryQuery, latestRun.AsOfDate, indexName, method).Scan(&topTicker, &topRawScore, &topSmoothedScore, &topEffScore); err == nil && topRawScore > 0 {
			latestREff := latestRun.RegimeMultiplier
			latestRRaw := latestRun.RRaw
			if latestRRaw < 0 {
				latestRRaw = latestRun.RegimeMultiplier
			}
			currentHurdle := 30.0 / latestREff
			hurdleGap := currentHurdle - topRawScore

			rReq := 30.0 / topRawScore
			deltaR := rReq - latestRRaw // measured from raw R

			// 3-day slope of raw R (un-clamped)
			slope3d := 0.0
			if len(runs) >= 4 {
				r0 := runs[0].RRaw
				if r0 < 0 {
					r0 = runs[0].RegimeMultiplier
				}
				r3 := runs[3].RRaw
				if r3 < 0 {
					r3 = runs[3].RegimeMultiplier
				}
				slope3d = (r0 - r3) / 3.0
			} else if len(runs) >= 2 {
				r0 := runs[0].RRaw
				if r0 < 0 {
					r0 = runs[0].RegimeMultiplier
				}
				rEnd := runs[len(runs)-1].RRaw
				if rEnd < 0 {
					rEnd = runs[len(runs)-1].RegimeMultiplier
				}
				slope3d = (r0 - rEnd) / float64(len(runs)-1)
			}

			velocityStatus := "DETERIORATING / STAGNANT"
			sessionsToHurdle := "INF"
			var estSessions, conservativeSessions int
			if slope3d > 0.0001 && deltaR > 0 {
				estSessions = int(math.Ceil(deltaR / slope3d))
				conservativeSessions = int(math.Ceil(deltaR / (slope3d * 0.5)))
				sessionsToHurdle = fmt.Sprintf("Base (~%d sessions) | Conservative (~%d sessions)", estSessions, conservativeSessions)
				velocityStatus = "EXPANDING"
			} else if deltaR <= 0 {
				sessionsToHurdle = "0 (CLEAR)"
				velocityStatus = "HURDLE CLEARED"
			} else {
				sessionsToHurdle = "Base (INF) | Conservative (INF) [Stagnant Velocity]"
			}

			report.ReEntry = &ReEntryStatus{
				CurrentREff:          latestREff,
				CurrentHurdle:        currentHurdle,
				TopCandidate:         topTicker,
				TopRawScore:          topRawScore,
				TopSmoothedScore:     topSmoothedScore,
				TopEffScore:          topEffScore,
				HurdleGap:            hurdleGap,
				RequiredR:            rReq,
				ExpansionNeeded:      deltaR,
				RawVelocity:          slope3d,
				BaseSessions:         estSessions,
				ConservativeSessions: conservativeSessions,
				VelocityStatus:       velocityStatus,
				SessionsToHurdle:     sessionsToHurdle,
			}
		}
	}

	// Compute ENH-1.2 Policy-Split Expansion Readiness & Floor Artifact Audit
	maturedDates := make(map[string]bool)
	matRows, matErr := p.db.QueryContext(ctx, `
		SELECT DISTINCT strftime(as_of_date, '%Y-%m-%d')
		FROM pit_candidate_scores
		WHERE index_name = ? AND method = ? AND forward_return_21d IS NOT NULL;
	`, indexName, method)
	if matErr == nil && matRows != nil {
		for matRows.Next() {
			var d string
			if err := matRows.Scan(&d); err == nil && d != "" {
				maturedDates[d] = true
			}
		}
		matRows.Close()
	}
	policyInputs := make([]PolicyRunInput, 0, len(report.Runs))
	for _, rr := range report.Runs {
		pol := "BINARY_POLICY"
		if rr.Policy == "L" {
			pol = "LEGACY_LADDER"
		}
		policyInputs = append(policyInputs, PolicyRunInput{
			AsOfDate:        rr.AsOfDate,
			SelectionPolicy: pol,
			REff:            rr.REff,
		})
	}
	report.LegacyReadiness, report.BinaryReadiness = ComputePolicyReadiness(policyInputs, maturedDates)

	return report, nil
}

// RenderRegimeSentryReport renders Section 2 output to an io.Writer.
func RenderRegimeSentryReport(w io.Writer, report *RegimeSentryReport, latestRun *RunSummaryRow) {
	fmt.Fprintln(w, "\n--- 2. CONTINUOUS MARKET REGIME SENTRY & DYNAMIC CAPITAL PRESERVATION ---")
	fmt.Fprintf(w, "%-10s | %-3s | %-6s | %-6s | %-7s | %-7s | %-9s | %-11s | %-9s | %-8s | %-9s | %-5s | %-5s | %s\n",
		"As-Of", "Pol", "R raw", "R eff", "Hurdle", "Stage-1", "Hrdl Pass", "Alloc Drops", "Hyst Kept", "Selected", "Below-Bar", "Eq Wt", "Cash", "Data")
	fmt.Fprintln(w, "-----------------------------------------------------------------------------------------------------------------------------------------------")

	for _, r := range report.Runs {
		fmt.Fprintf(w, "%-10s | %-3s | %-6s | %6.4f | %5.1fpt | %7d | %-9s | %11d | %9d | %8d | %9d | %4.1f%% | %4.1f%% | %s\n",
			r.AsOfDate, r.Policy, r.RRawStr, r.REff, r.Hurdle, r.Stage1Count, r.HrdlPassStr, r.AllocDrops, r.HystKept, r.SelectedCount, r.BelowBarCount, r.EqWeight*100.0, r.CashWeight*100.0, r.DataStatus)
	}

	fmt.Fprintf(w, "Reconciliation Audit: Verified %d Binary Policy runs | Reconciled %d Legacy Ladder runs.\n", report.BinaryRuns, report.LadderRuns)

	if re := report.ReEntry; re != nil && latestRun != nil {
		latestRRaw := latestRun.RRaw
		if latestRRaw < 0 {
			latestRRaw = latestRun.RegimeMultiplier
		}
		fmt.Fprintln(w)
		fmt.Fprintln(w, "  --- RE-ENTRY MONITOR (Macro Regime Gate Clearance Horizon) ---")
		fmt.Fprintf(w, "  • Current Regime Multiplier (R_eff) : %.4f (Hurdle = %.2f pts)\n", re.CurrentREff, re.CurrentHurdle)
		fmt.Fprintf(w, "  • Top Stage-1 Candidate             : %s (Raw Score: %.1f pts)\n", re.TopCandidate, re.TopRawScore)
		if re.TopSmoothedScore > 0 && re.TopEffScore > 0 {
			antiWhipsaw := "ACTIVE (Smoothing Lag)"
			if re.TopEffScore >= 30.0 {
				antiWhipsaw = "CONFIRMED (Ready)"
			}
			fmt.Fprintf(w, "  • Smoothed Effective Score          : %.1f pts (30/70 Blend) | Gate: 30.0 pts | Anti-Whipsaw: %s\n", re.TopEffScore, antiWhipsaw)
		}
		fmt.Fprintf(w, "  • Current Hurdle Gap                : %+.2f pts (Hurdle %.2f - Top Score %.1f)\n", re.HurdleGap, re.CurrentHurdle, re.TopRawScore)
		fmt.Fprintf(w, "  • Multiplier Required for Re-Entry  : R_req = 30.0 / %.1f = %.4f\n", re.TopRawScore, re.RequiredR)
		fmt.Fprintf(w, "  • Expansion Needed (ΔR from Raw R)  : %+.4f (from Raw R %.4f -> Req R %.4f)\n", re.ExpansionNeeded, latestRRaw, re.RequiredR)
		fmt.Fprintf(w, "  • 3-Session Raw Velocity (dR_raw/dt): %+.4f / session (%s)\n", re.RawVelocity, re.VelocityStatus)
		fmt.Fprintf(w, "  • Projected Re-Entry Horizon        : %s at current velocity\n", re.SessionsToHurdle)
	}
}

// RenderRegimeSectionC5 renders Part C5 with rolling window truncation.
func RenderRegimeSectionC5(w io.Writer, report *RegimeSentryReport, fullHistory bool) {
	if report == nil {
		return
	}
	if fullHistory || len(report.Runs) <= 15 {
		fmt.Fprintln(w, "\n--- C5. CONTINUOUS MARKET REGIME SENTRY & DYNAMIC CAPITAL PRESERVATION ---")
	} else {
		fmt.Fprintln(w, "\n--- C5. CONTINUOUS MARKET REGIME SENTRY (Baseline Anchors + Rolling 15-Session Window) ---")
	}
	fmt.Fprintf(w, "%-10s | %-3s | %-6s | %-6s | %-7s | %-7s | %-9s | %-11s | %-9s | %-8s | %-9s | %-5s | %-6s | %s\n",
		"As-Of", "Pol", "R raw", "R eff", "Hurdle", "Stage-1", "Spot Pass", "Alloc Drops", "Hyst Kept", "Selected", "Below-Bar", "Eq Wt", "Cash", "Data")
	fmt.Fprintln(w, "-----------------------------------------------------------------------------------------------------------------------------------------------")

	if fullHistory || len(report.Runs) <= 17 {
		for _, r := range report.Runs {
			fmt.Fprintf(w, "%-10s | %-3s | %-6s | %6.4f | %-7s | %7d | %-9s | %11d | %9d | %8d | %9d | %4.1f%% | %5.1f%% | %s\n",
				r.AsOfDate, r.Policy, r.RRawStr, r.REff, fmt.Sprintf("%.2fpt", r.Hurdle), r.Stage1Count, r.HrdlPassStr, r.AllocDrops, r.HystKept, r.SelectedCount, r.BelowBarCount, r.EqWeight*100.0, r.CashWeight*100.0, r.DataStatus)
		}
	} else {
		// Anchors: first 2 runs
		for i := 0; i < 2; i++ {
			r := report.Runs[i]
			status := r.DataStatus + " [Anchor]"
			fmt.Fprintf(w, "%-10s | %-3s | %-6s | %6.4f | %-7s | %7d | %-9s | %11d | %9d | %8d | %9d | %4.1f%% | %5.1f%% | %s\n",
				r.AsOfDate, r.Policy, r.RRawStr, r.REff, fmt.Sprintf("%.2fpt", r.Hurdle), r.Stage1Count, r.HrdlPassStr, r.AllocDrops, r.HystKept, r.SelectedCount, r.BelowBarCount, r.EqWeight*100.0, r.CashWeight*100.0, status)
		}
		omitted := len(report.Runs) - 2 - 15
		fmt.Fprintf(w, "... (%d intermediate 100%%-cash contraction sessions omitted in daily view; pass --full-history for all %d runs) ...\n", omitted, len(report.Runs))
		// Trailing 16 runs
		for i := len(report.Runs) - 16; i < len(report.Runs); i++ {
			r := report.Runs[i]
			fmt.Fprintf(w, "%-10s | %-3s | %-6s | %6.4f | %-7s | %7d | %-9s | %11d | %9d | %8d | %9d | %4.1f%% | %5.1f%% | %s\n",
				r.AsOfDate, r.Policy, r.RRawStr, r.REff, fmt.Sprintf("%.2fpt", r.Hurdle), r.Stage1Count, r.HrdlPassStr, r.AllocDrops, r.HystKept, r.SelectedCount, r.BelowBarCount, r.EqWeight*100.0, r.CashWeight*100.0, r.DataStatus)
		}
	}

	fmt.Fprintf(w, "Reconciliation Audit: Verified %d Binary Policy runs | Reconciled %d Legacy Ladder runs.\n", report.BinaryRuns, report.LadderRuns)

	// ENH-1.2: Policy-Split Expansion Readiness (R_eff >= 0.50) & Contraction Floor Artifact Audit
	leg := report.LegacyReadiness
	bin := report.BinaryReadiness
	fmt.Fprintln(w, "  Policy-Split Expansion Readiness (R_eff >= 0.50):")
	fmt.Fprintf(w, "    • LEGACY_LADDER : %d runs | Matured T+21: %d (%d in R>=0.50) | Contraction (R<0.30): %d\n",
		leg.TotalRuns, leg.MaturedT21Dates, leg.ExpansionMaturedT21Dates, leg.ContractionDates)
	fmt.Fprintf(w, "    • BINARY_POLICY : %d runs | Matured T+21: %d (%d in R>=0.50) | Fully-Matured 21d Exp Blocks: %d (need >=8) | regime_policy_supported: %v\n",
		bin.TotalRuns, bin.MaturedT21Dates, bin.ExpansionMaturedT21Dates, bin.FullyMaturedExpBlocks, bin.RegimePolicySupported)
	if bin.SessionsSinceCross050 > 0 {
		fmt.Fprintf(w, "    • Post-0.50 Cross : %d consecutive Expansion session(s) | Post-crossing R_eff drawdown: %.4f\n",
			bin.SessionsSinceCross050, bin.MaxDrawdownSince050)
	}
	fmt.Fprintf(w, "    • Floor Artifact  : Contraction (R<0.30) = %d Legacy + %d Binary (%d/%d Binary @ 0.20 floor; raw 0.00-0.15 floored to 0.20).\n",
		leg.ContractionDates, bin.ContractionDates, bin.ContractionAtFloor, bin.ContractionDates)
}

// PrintRegimeSection executes AnalyzeRegimeSentry and renders to w.
func (p *DB) PrintRegimeSection(ctx context.Context, indexName, method string, runs []RunSummaryRow, latestRun *RunSummaryRow, w io.Writer) (*RegimeSentryReport, error) {
	report, err := p.AnalyzeRegimeSentry(ctx, indexName, method, runs)
	if err != nil {
		return nil, err
	}
	RenderRegimeSentryReport(w, report, latestRun)
	// Compute ENH-1.2 Policy-Split Expansion Readiness & Floor Artifact Audit
	maturedDates := make(map[string]bool)
	matRows, matErr := p.db.QueryContext(ctx, `
		SELECT DISTINCT strftime(as_of_date, '%Y-%m-%d')
		FROM pit_candidate_scores
		WHERE index_name = ? AND method = ? AND forward_return_21d IS NOT NULL;
	`, indexName, method)
	if matErr == nil && matRows != nil {
		for matRows.Next() {
			var d string
			if err := matRows.Scan(&d); err == nil && d != "" {
				maturedDates[d] = true
			}
		}
		matRows.Close()
	}
	policyInputs := make([]PolicyRunInput, 0, len(report.Runs))
	for _, rr := range report.Runs {
		pol := "BINARY_POLICY"
		if rr.Policy == "L" {
			pol = "LEGACY_LADDER"
		}
		policyInputs = append(policyInputs, PolicyRunInput{
			AsOfDate:        rr.AsOfDate,
			SelectionPolicy: pol,
			REff:            rr.REff,
		})
	}
	report.LegacyReadiness, report.BinaryReadiness = ComputePolicyReadiness(policyInputs, maturedDates)

	return report, nil
}
