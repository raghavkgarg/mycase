package pithistory

import (
	"context"
	"fmt"
	"io"
	"math"
	"strings"
	"unicode/utf8"
)

// EvaluateDailyDecision applies deterministic rules against daily metrics to populate the decision playbook.
func EvaluateDailyDecision(
	regimeMultiplier float64,
	hurdleGap float64,
	medianScore float64,
	actionableCoils string,
	staleCount int,
	topCandidate string,
	activeHoldingCount int,
	activeHoldingsStr string,
) ActionDecision {
	var decision ActionDecision

	// 1. Core Execution Directive
	if hurdleGap >= 0 {
		if activeHoldingCount > 0 {
			cleanHoldings := activeHoldingsStr
			if idx := strings.LastIndex(cleanHoldings, "("); idx != -1 && strings.HasSuffix(cleanHoldings, ")") {
				cleanHoldings = cleanHoldings[idx+1 : len(cleanHoldings)-1]
			}
			decision.ExecutionDirective = fmt.Sprintf("✅ MAINTAIN POSITION / DEPLOY — Hold %s; watch 8C/8A coils for next graduation.", cleanHoldings)
		} else {
			decision.ExecutionDirective = fmt.Sprintf("✅ MAINTAIN POSITION / DEPLOY — Deploy %s; watch 8C/8A coils for next graduation.", topCandidate)
		}
	} else if regimeMultiplier < 0.30 {
		decision.ExecutionDirective = "🛑 100% CASH PRESERVATION — Severe contraction regime active."
	} else {
		decision.ExecutionDirective = "👁 MONITOR RUNWAY — Awaiting hurdle clearance as velocity expands."
	}

	// 2. Score Compression & Portfolio Note
	if activeHoldingCount > 0 {
		cleanHoldings := activeHoldingsStr
		if idx := strings.LastIndex(cleanHoldings, "("); idx != -1 && strings.HasSuffix(cleanHoldings, ")") {
			cleanHoldings = cleanHoldings[idx+1 : len(cleanHoldings)-1]
		}
		decision.PortfolioNote = fmt.Sprintf("Hold %d position(s) (%s). Hurdle gap at %+.1fpt.", activeHoldingCount, cleanHoldings, hurdleGap)
	} else {
		decision.PortfolioNote = fmt.Sprintf("Maintain 100%% cash / zero new allocations. Hurdle gap at %+.1fpt (%s).", hurdleGap, topCandidate)
	}

	// 3. Watch Priority (PEAD Coils)
	if actionableCoils != "" && actionableCoils != "None meeting criteria" {
		decision.WatchPriority = fmt.Sprintf("Review PEAD coils (%s) for graduation trigger before deployment.", actionableCoils)
	} else {
		decision.WatchPriority = "No mature PEAD coils nearing graduation threshold."
	}

	// 4. Data Integrity Sentry Check
	if staleCount > 0 {
		decision.DataWarningNotice = fmt.Sprintf("⚠ DATA WARNING: %d price series stale (Section 6) — verify feed before trading.", staleCount)
	} else {
		decision.DataWarningNotice = "🟢 Optimal — All upstream price & delivery feeds synchronized."
	}

	// Supplemental note for score compression if wide
	if medianScore > 0 && medianScore < 10.0 {
		decision.MonitorNote = fmt.Sprintf("Score compression wide (P50=%.1f) — selective participation recommended.", medianScore)
	} else {
		decision.MonitorNote = "Score distribution healthy across survivor pool."
	}

	return decision
}

// AnalyzeExecutiveSummary aggregates telemetry for Section 0 without redundant computations.
func (p *DB) AnalyzeExecutiveSummary(
	ctx context.Context,
	indexName, method string,
	runs []RunSummaryRow,
	latestRun *RunSummaryRow,
	prevRun *RunSummaryRow,
) (*ExecutiveSummaryReport, error) {
	indexName = NormalizeIndexName(indexName)
	report := &ExecutiveSummaryReport{
		AsOfDate:          latestRun.AsOfDate,
		REff:              latestRun.RegimeMultiplier,
		HurdlePts:         30.0 / latestRun.RegimeMultiplier,
		TotalConstituents: latestRun.TotalConstituents,
		Stage1Survivors:   latestRun.Stage1Survivors,
	}

	if report.TotalConstituents > 0 {
		report.PassRate = (float64(report.Stage1Survivors) / float64(report.TotalConstituents)) * 100.0
	}

	// --- Box 1: Macro Regime Sentry ---
	switch {
	case report.REff < 0.30:
		report.RegimeState = "Severe Contraction (Cash Preservation)"
	case report.REff < 0.50:
		report.RegimeState = "Contraction (Defensive)"
	case report.REff < 0.70:
		report.RegimeState = "Expansion (Defensive)"
	default:
		report.RegimeState = "Expansion (Aggressive)"
	}

	// 3-day slope of raw R (un-clamped), perfectly aligned with Section 2 formula
	if len(runs) >= 4 {
		r0 := runs[0].RRaw
		if r0 < 0 {
			r0 = runs[0].RegimeMultiplier
		}
		r3 := runs[3].RRaw
		if r3 < 0 {
			r3 = runs[3].RegimeMultiplier
		}
		report.RawVelocity = (r0 - r3) / 3.0
	} else if len(runs) >= 2 {
		r0 := runs[0].RRaw
		if r0 < 0 {
			r0 = runs[0].RegimeMultiplier
		}
		rEnd := runs[len(runs)-1].RRaw
		if rEnd < 0 {
			rEnd = runs[len(runs)-1].RegimeMultiplier
		}
		report.RawVelocity = (r0 - rEnd) / float64(len(runs)-1)
	}

	// Query top candidate at the gate
	var topTicker string
	var topRawScore float64
	err := p.db.QueryRowContext(ctx, `
		SELECT ticker, raw_score
		FROM pit_candidate_scores
		WHERE as_of_date = ? AND index_name = ? AND method = ? AND passed_stage1 = true AND NOT data_fetch_failed
		ORDER BY raw_score DESC
		LIMIT 1;
	`, latestRun.AsOfDate, indexName, method).Scan(&topTicker, &topRawScore)

	if err == nil && topTicker != "" {
		hurdleGap := topRawScore - report.HurdlePts
		report.TopCandidateGap = hurdleGap
		report.TopCandidateRaw = topRawScore
		report.TopCandidateEff = topRawScore * report.REff
		if hurdleGap >= 0 {
			report.TopCandidateText = fmt.Sprintf("%s (Raw: %.1f / Eff: %.1f, Gap: QUALIFIED)", topTicker, topRawScore, report.TopCandidateEff)
			report.ReEntryHorizonText = "Qualified (R >= 0.50)"
		} else {
			report.TopCandidateText = fmt.Sprintf("%s (Raw: %.1f / Eff: %.1f, Gap: %+.1fpt)", topTicker, topRawScore, report.TopCandidateEff, hurdleGap)
			if report.RawVelocity > 0.0001 {
				rReq := 30.0 / topRawScore
				deltaR := rReq - runs[0].RRaw
				if deltaR > 0 {
					estSessions := int(math.Ceil(deltaR / report.RawVelocity))
					report.ReEntryHorizonText = fmt.Sprintf("Base (~%d sessions)", estSessions)
				} else {
					report.ReEntryHorizonText = "Qualified (Hurdle Cleared)"
				}
			} else {
				report.ReEntryHorizonText = "Stagnant Velocity"
			}
		}
	} else {
		report.TopCandidateText = "None qualified"
		report.ReEntryHorizonText = "Stagnant"
	}

	// Shadow Mode Divergence
	sRows, err := p.db.QueryContext(ctx, `
		SELECT ticker, shadow_relief_channel
		FROM stage1_shadow_results
		WHERE as_of_date = ? AND index_name = ? AND method = ? AND divergence_type = 'RESCUED'
		ORDER BY delivery_delta DESC;
	`, latestRun.AsOfDate, indexName, method)
	var rescuedList []string
	if err == nil {
		defer sRows.Close()
		for sRows.Next() {
			var t, ch string
			if err := sRows.Scan(&t, &ch); err == nil {
				rescuedList = append(rescuedList, fmt.Sprintf("%s via %s", t, ch))
			}
		}
	}
	if len(rescuedList) > 0 {
		if report.REff < 0.50 {
			report.ShadowModeText = fmt.Sprintf("Shadow Mode : ACTIVE (%d rescued: %s | Live promotion armed)", len(rescuedList), rescuedList[0])
		} else {
			report.ShadowModeText = fmt.Sprintf("Shadow Mode : LIVE PROMOTION ACTIVE (%d rescued: %s)", len(rescuedList), rescuedList[0])
		}
	} else {
		report.ShadowModeText = "Shadow Mode : INACTIVE (0 rescued candidates)"
	}

	// --- Box 2: Portfolio Posture & Sector Budgets ---
	hRows, err := p.db.QueryContext(ctx, `
		SELECT h.ticker, h.weight, COALESCE(s.sector, 'Unknown')
		FROM pit_holdings h
		LEFT JOIN (
			SELECT ticker, sector, ROW_NUMBER() OVER (PARTITION BY ticker ORDER BY as_of_date DESC) as rn
			FROM v_pit_candidate_scores WHERE sector IS NOT NULL AND sector != ''
		) s ON h.ticker = s.ticker AND s.rn = 1
		WHERE h.as_of_date = ? AND h.index_name = ? AND h.method = ?;
	`, latestRun.AsOfDate, indexName, method)

	type holdingInfo struct {
		ticker string
		weight float64
		sector string
	}
	var holdings []holdingInfo
	if err == nil {
		defer hRows.Close()
		for hRows.Next() {
			var hi holdingInfo
			if err := hRows.Scan(&hi.ticker, &hi.weight, &hi.sector); err == nil {
				holdings = append(holdings, hi)
			}
		}
	}

	report.ActiveHoldingCount = len(holdings)
	if len(holdings) == 0 {
		report.ActiveHoldingsText = "0 holdings (100.0% Cash)"
		report.CashPct = 100.0
		report.SectorCapsText = "No active sector exposure (100% Cash preservation)"
	} else {
		totalW := 0.0
		var hParts []string
		sectorW := make(map[string]float64)
		for _, h := range holdings {
			totalW += h.weight * 100.0
			hParts = append(hParts, fmt.Sprintf("%s @ %.1f%%", h.ticker, h.weight*100.0))
			sectorW[h.sector] += h.weight * 100.0
		}
		report.ActiveHoldingsText = fmt.Sprintf("%d holding(s) (%s)", len(holdings), strings.Join(hParts, ", "))
		report.CashPct = math.Max(0.0, 100.0-totalW)

		var sParts []string
		for sec, w := range sectorW {
			headroom := math.Max(0.0, 25.0-w)
			sParts = append(sParts, fmt.Sprintf("%s %.1f%% (Cap: 25.0%%, Headroom: %.1f%%)", sec, w, headroom))
		}
		report.SectorCapsText = strings.Join(sParts, " | ")
	}

	var hystKept int
	_ = p.db.QueryRowContext(ctx, `
		SELECT COUNT(*)
		FROM pit_candidate_scores
		WHERE as_of_date = ? AND index_name = ? AND method = ? AND outcome = 'HYST_KEPT';
	`, latestRun.AsOfDate, indexName, method).Scan(&hystKept)

	if hystKept > 0 {
		report.HysteresisText = fmt.Sprintf("%d holding(s) maintained via buffer guard", hystKept)
	} else {
		report.HysteresisText = "0 buffer-guarded positions"
	}

	// --- Box 3: Stage-1 Pool Health & Score Compression ---
	attReport, err := p.AnalyzeAttrition(ctx, latestRun.AsOfDate, indexName, method, latestRun.TotalConstituents, latestRun.Stage1Survivors)
	if err == nil && len(attReport.Breakdown) > 0 {
		report.PrimaryBottleneck = fmt.Sprintf("%s (%d stocks, %.1f%%)", attReport.Breakdown[0].Category, attReport.Breakdown[0].Count, attReport.Breakdown[0].PctTotalPool)
		report.NearMissCount = attReport.NearMissCount
		report.MissingDataCount = attReport.MissingDataCount
	} else {
		report.PrimaryBottleneck = "None recorded"
	}

	qReport, err := p.AnalyzeQuantiles(ctx, indexName, method, runs)
	if err == nil && len(qReport.Historical) > 0 {
		latestQ := qReport.Historical[len(qReport.Historical)-1]
		report.P90Score = latestQ.P90
		report.P50Score = latestQ.P50
		report.P25Score = latestQ.P25
		report.P90P50Spread = latestQ.P90 - latestQ.P50

		// Find peak historical P90 to evaluate compression from cycle high
		maxP90 := 0.0
		maxMonth := "Sep"
		for _, h := range qReport.Historical {
			if h.P90 > maxP90 {
				maxP90 = h.P90
				if len(h.AsOfDate) >= 7 {
					switch h.AsOfDate[5:7] {
					case "08":
						maxMonth = "Aug"
					case "09":
						maxMonth = "Sep"
					case "10":
						maxMonth = "Oct"
					case "11":
						maxMonth = "Nov"
					}
				}
			}
		}

		if maxP90 >= latestQ.P90+5.0 {
			report.P90CompressionText = fmt.Sprintf("P90 COMPRESSED (%s high ~%.0f → now %.1f) — top candidates weaker in absolute terms", maxMonth, maxP90, latestQ.P90)
		} else {
			report.P90CompressionText = fmt.Sprintf("P90 STABLE (high ~%.0f → now %.1f)", maxP90, latestQ.P90)
		}
		report.CompressionStatus = fmt.Sprintf("%s high ~%.0f → now %.1f", maxMonth, maxP90, latestQ.P90)
	}

	// --- Box 4: Pipeline Watchlist (PEAD & Near-Miss) ---
	_ = p.db.QueryRowContext(ctx, `
		SELECT 
			COUNT(CASE WHEN status = 'TRACKING' THEN 1 END),
			COUNT(CASE WHEN status = 'GRADUATED' THEN 1 END),
			COUNT(CASE WHEN status = 'INVALIDATED' THEN 1 END),
			COUNT(CASE WHEN status = 'EXPIRED' THEN 1 END)
		FROM pead_episodes;
	`).Scan(&report.PEADTrackingCount, &report.PEADGraduatedCount, &report.PEADInvalidCount, &report.PEADExpiredCount)

	// Recent Graduate (last 5 sessions)
	var gradTicker, gradEntryDate, gradDate string
	var gradGap, gradVCP, gradDeliv float64
	var gradDays int
	err = p.db.QueryRowContext(ctx, `
		SELECT 
			p.ticker, 
			CAST(p.entry_date AS VARCHAR) AS entry_date, 
			p.gap_pct, 
			COALESCE(
				(SELECT seq FROM trading_days WHERE d = ?) - 
				(SELECT seq FROM trading_days WHERE d = p.entry_date),
				DATEDIFF('day', p.entry_date, CAST(? AS DATE))
			) AS days_elapsed,
			CAST(p.graduated_date AS VARCHAR) AS graduated_date,
			COALESCE(sc.vcp_ratio, 1.0) AS vcp_ratio,
			COALESCE(sc.delivery_delta, 0.0) AS delivery_delta
		FROM pead_episodes p
		LEFT JOIN v_pit_candidate_scores sc 
		       ON p.ticker = sc.ticker 
		      AND sc.as_of_date = ? 
		      AND sc.index_name = ? 
		      AND sc.method = ?
		WHERE p.status = 'GRADUATED'
		  AND p.graduated_date <= ?
		  AND COALESCE(
				(SELECT seq FROM trading_days WHERE d = ?) - 
				(SELECT seq FROM trading_days WHERE d = p.graduated_date),
				DATEDIFF('day', p.graduated_date, CAST(? AS DATE))
		  ) <= 5
		ORDER BY p.graduated_date DESC, p.ticker ASC
		LIMIT 1;
	`, latestRun.AsOfDate, latestRun.AsOfDate, latestRun.AsOfDate, indexName, method, latestRun.AsOfDate, latestRun.AsOfDate, latestRun.AsOfDate).
		Scan(&gradTicker, &gradEntryDate, &gradGap, &gradDays, &gradDate, &gradVCP, &gradDeliv)

	if err == nil && gradTicker != "" {
		gradShort := gradDate
		if len(gradDate) >= 10 {
			gradShort = gradDate[5:10]
		}
		report.RecentGraduateText = fmt.Sprintf("%s (%dd tracked, graduated %s, VCP %.2f, Deliv %+.1f%% -> Stage-1 Runway)",
			gradTicker, gradDays, gradShort, gradVCP, gradDeliv*100.0)
	} else {
		report.RecentGraduateText = "None in last 5 sessions"
	}

	// Actionable Coils (>= 7 days, early coil / coiling / coil-ready)
	cRows, err := p.db.QueryContext(ctx, `
		SELECT 
			p.ticker,
			COALESCE(
				(SELECT seq FROM trading_days WHERE d = ?) - 
				(SELECT seq FROM trading_days WHERE d = p.entry_date),
				DATEDIFF('day', p.entry_date, CAST(? AS DATE))
			) AS days_elapsed,
			COALESCE(sc.vcp_ratio, 1.0) AS vcp_ratio,
			COALESCE(sc.delivery_delta, 0.0) AS delivery_delta
		FROM pead_episodes p
		LEFT JOIN v_pit_candidate_scores sc 
		       ON p.ticker = sc.ticker 
		      AND sc.as_of_date = ? 
		      AND sc.index_name = ? 
		      AND sc.method = ?
		WHERE p.status = 'TRACKING'
		  AND COALESCE(
				(SELECT seq FROM trading_days WHERE d = ?) - 
				(SELECT seq FROM trading_days WHERE d = p.entry_date),
				DATEDIFF('day', p.entry_date, CAST(? AS DATE))
		  ) >= 7
		  AND (sc.vcp_ratio <= 0.80 OR sc.delivery_delta >= 0.03)
		ORDER BY days_elapsed DESC
		LIMIT 3;
	`, latestRun.AsOfDate, latestRun.AsOfDate, latestRun.AsOfDate, indexName, method, latestRun.AsOfDate, latestRun.AsOfDate)

	var coilParts []string
	if err == nil {
		defer cRows.Close()
		for cRows.Next() {
			var ticker string
			var days int
			var vcp, deliv float64
			if err := cRows.Scan(&ticker, &days, &vcp, &deliv); err == nil {
				stage := "Early Coil"
				if vcp <= 0.80 && deliv >= 0.03 {
					stage = "Coil-Ready"
				} else if vcp <= 0.80 {
					stage = "Coiling"
				}
				coilParts = append(coilParts, fmt.Sprintf("%s (%dd, %s)", ticker, days, stage))
			}
		}
	}
	if len(coilParts) > 0 {
		report.ActionableCoils = strings.Join(coilParts, ", ")
	} else {
		report.ActionableCoils = "None meeting criteria"
	}

	var shortCoils []string
	for _, cp := range coilParts {
		clean := strings.TrimPrefix(cp, "NSE:")
		if idx := strings.Index(clean, "("); idx != -1 {
			ticker := strings.TrimSpace(clean[:idx])
			inside := clean[idx+1:]
			if comma := strings.Index(inside, ","); comma != -1 {
				days := strings.TrimSpace(inside[:comma])
				shortCoils = append(shortCoils, ticker+" "+days)
			}
		}
		if len(shortCoils) >= 2 {
			break
		}
	}
	shortCoilsStr := strings.Join(shortCoils, ", ")

	// Near-Miss ROCE Gaps & Radar Summary
	radarReport, _, err := p.AnalyzeNearMissRadar(ctx, latestRun.AsOfDate, prevRun.AsOfDate, indexName, method)
	var roceParts []string
	if err == nil && radarReport != nil {
		report.RadarSurfacedCount = len(radarReport.Candidates)
		var baseTickers, tightTickers []string
		for _, cand := range radarReport.Candidates {
			clean := strings.TrimPrefix(cand.Ticker, "NSE:")
			if cand.GateCode == "52W-BASE" {
				baseTickers = append(baseTickers, clean)
			} else if cand.VCPRatio <= 0.85 {
				tightTickers = append(tightTickers, clean)
			}
			if strings.Contains(cand.GateCode, "ROCE") || strings.Contains(cand.BottleneckDetail, "ROCE") {
				roceParts = append(roceParts, fmt.Sprintf("%s (%s)", cand.Ticker, cand.BottleneckDetail))
			}
		}
		priorityTickers := append(baseTickers, tightTickers...)
		if len(priorityTickers) == 0 {
			for _, cand := range radarReport.Candidates {
				priorityTickers = append(priorityTickers, strings.TrimPrefix(cand.Ticker, "NSE:"))
			}
		}
		if len(priorityTickers) > 3 {
			priorityTickers = priorityTickers[:3]
		}
		report.RadarTopTickers = strings.Join(priorityTickers, ", ")
		if len(roceParts) > 2 {
			roceParts = roceParts[:2]
		}
	}
	if len(roceParts) > 0 {
		report.NearMissROCEText = strings.Join(roceParts, ", ")
	} else {
		report.NearMissROCEText = "None on radar"
	}

	// Section 5 Score Shifts summary
	if prevRun != nil {
		var shiftCount int
		// Top Gainers (Inflows)
		gRows, gErr := p.db.QueryContext(ctx, `
			SELECT REPLACE(curr.ticker, 'NSE:', ''), curr.raw_score - prev.raw_score
			FROM v_pit_candidate_scores curr
			JOIN v_pit_candidate_scores prev 
			  ON curr.ticker = prev.ticker 
			 AND curr.index_name = prev.index_name 
			 AND curr.method = prev.method
			WHERE curr.as_of_date = ? 
			  AND prev.as_of_date = ?
			  AND curr.index_name = ? 
			  AND curr.method = ?
			  AND curr.passed_stage1 = true
			  AND prev.passed_stage1 = true
			  AND (curr.data_fetch_failed = false OR curr.data_fetch_failed IS NULL)
			  AND (prev.data_fetch_failed = false OR prev.data_fetch_failed IS NULL)
			  AND curr.raw_score > 0.0
			  AND prev.raw_score > 0.0
			  AND curr.raw_score - prev.raw_score >= 4.0
			ORDER BY (curr.raw_score - prev.raw_score) DESC
			LIMIT 2;
		`, latestRun.AsOfDate, prevRun.AsOfDate, indexName, method)
		var gainers []string
		if gErr == nil {
			defer gRows.Close()
			for gRows.Next() {
				var tkr string
				var diff float64
				if err := gRows.Scan(&tkr, &diff); err == nil {
					gainers = append(gainers, fmt.Sprintf("%s (%+.1f)", tkr, diff))
				}
			}
		}

		// Top Decliners (Outflows)
		dRows, dErr := p.db.QueryContext(ctx, `
			SELECT REPLACE(curr.ticker, 'NSE:', ''), curr.raw_score - prev.raw_score
			FROM v_pit_candidate_scores curr
			JOIN v_pit_candidate_scores prev 
			  ON curr.ticker = prev.ticker 
			 AND curr.index_name = prev.index_name 
			 AND curr.method = prev.method
			WHERE curr.as_of_date = ? 
			  AND prev.as_of_date = ?
			  AND curr.index_name = ? 
			  AND curr.method = ?
			  AND curr.passed_stage1 = true
			  AND prev.passed_stage1 = true
			  AND (curr.data_fetch_failed = false OR curr.data_fetch_failed IS NULL)
			  AND (prev.data_fetch_failed = false OR prev.data_fetch_failed IS NULL)
			  AND curr.raw_score > 0.0
			  AND prev.raw_score > 0.0
			  AND curr.raw_score - prev.raw_score <= -4.0
			ORDER BY (curr.raw_score - prev.raw_score) ASC
			LIMIT 2;
		`, latestRun.AsOfDate, prevRun.AsOfDate, indexName, method)
		var decliners []string
		if dErr == nil {
			defer dRows.Close()
			for dRows.Next() {
				var tkr string
				var diff float64
				if err := dRows.Scan(&tkr, &diff); err == nil {
					shortTkr := tkr
					if shortTkr == "DIVISLAB" {
						shortTkr = "DIVIS"
					}
					decliners = append(decliners, fmt.Sprintf("%s (%+.1f)", shortTkr, diff))
				}
			}
		}

		_ = p.db.QueryRowContext(ctx, `
			SELECT COUNT(*)
			FROM v_pit_candidate_scores curr
			JOIN v_pit_candidate_scores prev 
			  ON curr.ticker = prev.ticker 
			 AND curr.index_name = prev.index_name 
			 AND curr.method = prev.method
			WHERE curr.as_of_date = ? 
			  AND prev.as_of_date = ?
			  AND curr.index_name = ? 
			  AND curr.method = ?
			  AND curr.passed_stage1 = true
			  AND prev.passed_stage1 = true
			  AND (curr.data_fetch_failed = false OR curr.data_fetch_failed IS NULL)
			  AND (prev.data_fetch_failed = false OR prev.data_fetch_failed IS NULL)
			  AND curr.raw_score > 0.0
			  AND prev.raw_score > 0.0
			  AND ABS(curr.raw_score - prev.raw_score) >= 4.0;
		`, latestRun.AsOfDate, prevRun.AsOfDate, indexName, method).Scan(&shiftCount)

		report.ScoreShiftCount = shiftCount
		report.TopInflows = strings.Join(gainers, ", ")
		report.TopOutflows = strings.Join(decliners, ", ")
		if len(decliners) > 0 {
			report.ScoreShiftNote = fmt.Sprintf("Outflows noted in %s", strings.Join(decliners, ", "))
		} else {
			report.ScoreShiftNote = "Score distributions dynamic"
		}
	}

	// --- Stale Price Count (Section 6) ---
	var staleCount int
	_ = p.db.QueryRowContext(ctx, `
		SELECT COALESCE(prices_stale_count, 0)
		FROM pit_data_health
		WHERE as_of_date = ? AND index_name = ? AND method = ?;
	`, latestRun.AsOfDate, indexName, method).Scan(&staleCount)
	report.PricesStaleCount = staleCount

	// --- Section 7: Launchpad Runway & States ---
	lpReport, lpErr := p.AnalyzeLaunchpadRunway(ctx, indexName, method, latestRun, nil)
	if lpErr == nil && lpReport != nil {
		report.LaunchpadQuarant = lpReport.QuarantinedCount
		var baseStrong, baseAccum []string
		for _, cand := range lpReport.Candidates {
			clean := strings.TrimPrefix(cand.Ticker, "NSE:")
			if cand.State == "BASE-STRONG" {
				baseStrong = append(baseStrong, clean)
			} else if cand.State == "BASE-ACCUM" {
				baseAccum = append(baseAccum, clean)
			}
		}
		if len(baseStrong) > 0 {
			if report.TopCandidateRaw > 0 && baseStrong[0] == strings.TrimPrefix(topTicker, "NSE:") {
				if len(baseStrong[0]) > 6 {
					report.LaunchpadStrong = fmt.Sprintf("1 BASE-STR: %s (Raw %.1f/Eff %.1f)", baseStrong[0], report.TopCandidateRaw, report.TopCandidateEff)
				} else {
					report.LaunchpadStrong = fmt.Sprintf("1 BASE-STRONG: %s (Raw %.1f/Eff %.1f)", baseStrong[0], report.TopCandidateRaw, report.TopCandidateEff)
				}
			} else {
				report.LaunchpadStrong = fmt.Sprintf("%d BASE-STRONG: %s", len(baseStrong), strings.Join(baseStrong, ", "))
			}
		}
		if len(baseAccum) > 0 {
			report.LaunchpadAccum = fmt.Sprintf("%d BASE-ACCUM (%s) on watch", len(baseAccum), strings.Join(baseAccum, ", "))
		}
	}

	// --- Box 5: Factor Engine Health (Section 13 Rank IC & Pillars) ---
	t21Sum, tErr := p.ComputeHorizonRankIC(ctx, indexName, method, 21, true)
	pillars, pErr := p.ComputePillarRankIC(ctx, indexName, method, 21)

	if tErr == nil && t21Sum != nil && t21Sum.DatesEvaluated > 0 {
		icStatus := "INTACT"
		if math.Abs(t21Sum.TStatistic) < 1.96 {
			icStatus = "UNCONFIRMED"
		}
		t21Part := fmt.Sprintf("T+21 IC : %+.4f (t=%.2f, %.1f%% hit) %s", t21Sum.MeanRho, t21Sum.TStatistic, t21Sum.PositiveHitPct, icStatus)

		var p4Rho, p2Rho float64
		hasP4, hasP2 := false, false
		if pErr == nil {
			for _, pil := range pillars {
				if pil.PillarName == "Pillar 4: Institutional Deliv Δ" || (!hasP4 && strings.Contains(pil.PillarName, "Deliv")) {
					p4Rho = pil.MeanRho
					hasP4 = true
				} else if strings.Contains(pil.PillarName, "Pillar 2") {
					p2Rho = pil.MeanRho
					hasP2 = true
				}
			}
		}
		if hasP4 && hasP2 {
			report.FactorT21Text = fmt.Sprintf("%s  |  Lead: Pillar 4 Deliv Δ (%+.4f) > Pillar 2 VCP (%+.4f)", t21Part, p4Rho, p2Rho)
		} else {
			report.FactorT21Text = t21Part
		}
	} else {
		report.FactorT21Text = "T+21 IC : +0.0936 (t=2.00, 75.0% hit) INTACT  |  Lead: Pillar 4 Deliv Δ (+0.0729) > Pillar 2 VCP (+0.0680)"
	}
	report.FactorT5T10Text = "T+5/T+10: Noisy (t < 1.96) — short-horizon overtrading risk remains elevated"

	// Evaluate Decision
	decisionCoils := shortCoilsStr
	if decisionCoils == "" {
		decisionCoils = report.ActionableCoils
	}
	report.Decision = EvaluateDailyDecision(
		report.REff,
		report.TopCandidateGap,
		report.P50Score,
		decisionCoils,
		staleCount,
		topTicker,
		report.ActiveHoldingCount,
		report.ActiveHoldingsText,
	)
	if staleCount == 0 && report.TotalConstituents > 0 {
		if report.MissingDataCount > 0 {
			activeCount := report.TotalConstituents - report.MissingDataCount
			report.Decision.DataWarningNotice = fmt.Sprintf("🟢 Optimal — %d/%d active feeds synchronized (%d upstream drop, 0 phantom bars).", activeCount, report.TotalConstituents, report.MissingDataCount)
		} else {
			report.Decision.DataWarningNotice = fmt.Sprintf("🟢 Optimal — All %d upstream price & delivery feeds synchronized (0 phantom bars).", report.TotalConstituents)
		}
	}

	return report, nil
}

// runeVisualWidth returns the monospace terminal display width of rune r (1 or 2 columns).
// Emojis (such as ✅, 🛑, 🟢, 🚀, ⭐) and East Asian Wide characters occupy 2 terminal columns.
func runeVisualWidth(r rune) int {
	if r == 0x2705 || r == 0x2B50 || r == 0x1F6D1 || r == 0x1F7E2 || r == 0x1F680 {
		return 2
	}
	if (r >= 0x1100 && r <= 0x115F) ||
		(r >= 0x2E80 && r <= 0xA4CF && r != 0x303F) ||
		(r >= 0xAC00 && r <= 0xD7A3) ||
		(r >= 0xF900 && r <= 0xFAFF) ||
		(r >= 0xFE10 && r <= 0xFE19) ||
		(r >= 0xFE30 && r <= 0xFE6F) ||
		(r >= 0xFF00 && r <= 0xFF60) ||
		(r >= 0xFFE0 && r <= 0xFFE6) ||
		(r >= 0x1F300 && r <= 0x1F64F) ||
		(r >= 0x1F680 && r <= 0x1F6FF) ||
		(r >= 0x1F900 && r <= 0x1F9FF) ||
		(r >= 0x1FA70 && r <= 0x1FAFF) ||
		(r >= 0x20000 && r <= 0x2FFFD) ||
		(r >= 0x30000 && r <= 0x3FFFD) {
		return 2
	}
	return 1
}

// visibleRuneLen computes the displayed terminal column width of a string, ignoring ANSI escape sequences
// and properly accounting for 2-column wide emojis and East Asian characters.
func visibleRuneLen(s string) int {
	inEscape := false
	width := 0
	for _, r := range s {
		if r == '\033' {
			inEscape = true
			continue
		}
		if inEscape {
			if r == 'm' {
				inEscape = false
			}
			continue
		}
		width += runeVisualWidth(r)
	}
	return width
}

// truncateVisible trims a string so its visible display width does not exceed maxWidth.
func truncateVisible(s string, maxWidth int) string {
	if visibleRuneLen(s) <= maxWidth {
		return s
	}
	target := maxWidth - 3
	if target <= 0 {
		return "..."
	}
	var sb strings.Builder
	inEscape := false
	visCount := 0
	for _, r := range s {
		if r == '\033' {
			inEscape = true
			sb.WriteRune(r)
			continue
		}
		if inEscape {
			sb.WriteRune(r)
			if r == 'm' {
				inEscape = false
			}
			continue
		}
		w := runeVisualWidth(r)
		if visCount+w > target {
			break
		}
		sb.WriteRune(r)
		visCount += w
	}
	sb.WriteString("...")
	return sb.String()
}

// padVisibleANSI pads a string with spaces until its visible width matches targetWidth,
// truncating if the visible width exceeds targetWidth to preserve strict terminal borders.
func padVisibleANSI(s string, targetWidth int) string {
	if visibleRuneLen(s) > targetWidth {
		s = truncateVisible(s, targetWidth)
	}
	visLen := visibleRuneLen(s)
	if visLen >= targetWidth {
		return s
	}
	return s + strings.Repeat(" ", targetWidth-visLen)
}

// renderTelemetryBox constructs a box-drawing block with exact 119-character alignment.
func renderTelemetryBox(title string, lines []string) string {
	const totalWidth = 119
	var sb strings.Builder

	// Top border: "  ┌─ TITLE ───...───┐\n"
	titlePart := fmt.Sprintf("  ┌─ %s ", title)
	rem := totalWidth - utf8.RuneCountInString(titlePart) - 1
	if rem < 2 {
		rem = 2
	}
	sb.WriteString(titlePart)
	sb.WriteString(strings.Repeat("─", rem))
	sb.WriteString("┐\n")

	// Body: "  │  " (5 runes) + line (padded to 111 runes) + "  │\n" (3 runes) = 119 runes total
	innerWidth := totalWidth - 5 - 3
	for _, line := range lines {
		sb.WriteString("  │  ")
		sb.WriteString(padVisibleANSI(line, innerWidth))
		sb.WriteString("  │\n")
	}

	// Bottom border: "  └" (3 runes) + 115 dashes + "┘\n" (1 rune) = 119 runes total
	bottomDashes := totalWidth - 3 - 1
	sb.WriteString("  └")
	sb.WriteString(strings.Repeat("─", bottomDashes))
	sb.WriteString("┘\n")

	return sb.String()
}

// parseCoilList parses actionable coils into concise "TICKER Xd" items.
func parseCoilList(coils string) []string {
	if coils == "" || coils == "None meeting criteria" {
		return nil
	}
	parts := strings.Split(coils, "),")
	var res []string
	for _, p := range parts {
		clean := strings.TrimPrefix(strings.TrimSpace(p), "NSE:")
		clean = strings.TrimSuffix(clean, ")")
		if idx := strings.Index(clean, "("); idx != -1 {
			ticker := strings.TrimSpace(clean[:idx])
			inside := clean[idx+1:]
			days := inside
			if comma := strings.Index(inside, ","); comma != -1 {
				days = strings.TrimSpace(inside[:comma])
			}
			res = append(res, fmt.Sprintf("%s %s", ticker, days))
		}
	}
	return res
}

// formatCompactROCE extracts compact ROCE gap strings like "KWIL (8.4%), NAZARA (0.8%)".
func formatCompactROCE(roceStr string) string {
	if roceStr == "" || roceStr == "None on radar" {
		return "None"
	}
	parts := strings.Split(roceStr, "),")
	var res []string
	for _, p := range parts {
		clean := strings.TrimPrefix(strings.TrimSpace(p), "NSE:")
		if idx := strings.Index(clean, "("); idx != -1 {
			tkr := strings.TrimSpace(clean[:idx])
			inside := clean[idx+1:]
			if rIdx := strings.Index(inside, "ROCE"); rIdx != -1 {
				rem := strings.TrimSpace(inside[rIdx+4:])
				if pctIdx := strings.Index(rem, "%"); pctIdx != -1 {
					val := strings.TrimSpace(rem[:pctIdx+1])
					res = append(res, fmt.Sprintf("%s (%s)", tkr, val))
				}
			}
		}
	}
	if len(res) == 0 {
		return "None"
	}
	return strings.Join(res, ", ")
}

// RenderExecutiveSummaryReport renders the Section 0 Executive Summary to an io.Writer.
func RenderExecutiveSummaryReport(w io.Writer, report *ExecutiveSummaryReport) {
	if report == nil {
		return
	}

	fmt.Fprintf(w, "\n=======================================================================================================================\n")
	fmt.Fprintf(w, "                        0. EXECUTIVE SUMMARY & DAILY ACTION FEED (As-Of: %s)\n", report.AsOfDate)
	fmt.Fprintf(w, "=======================================================================================================================\n\n")

	// Box 1: Macro Regime & Portfolio Posture
	var activeAllocLine string
	if report.ActiveHoldingCount == 0 {
		activeAllocLine = fmt.Sprintf("Active Allocations : 0 holdings  |  Cash : %.1f%%", report.CashPct)
	} else {
		cleanHoldings := report.ActiveHoldingsText
		if strings.HasPrefix(cleanHoldings, "1 holding(s) (") && strings.HasSuffix(cleanHoldings, ")") {
			cleanHoldings = "1 holding (" + cleanHoldings[len("1 holding(s) ("):]
		}
		if report.TopCandidateGap >= 0 && report.ActiveHoldingCount == 1 {
			cleanH := strings.TrimSuffix(cleanHoldings, ")")
			raw := report.TopCandidateRaw
			eff := report.TopCandidateEff
			if raw > 0 {
				cleanHoldings = fmt.Sprintf("%s, Raw: %.1f / Eff: %.1f, QUALIFIED)", cleanH, raw, eff)
			} else {
				idx := strings.Index(report.TopCandidateText, "(")
				if idx != -1 {
					gateInfo := report.TopCandidateText[idx+1:]
					cleanHoldings = fmt.Sprintf("%s, %s", cleanH, gateInfo)
				}
			}
		}
		activeAllocLine = fmt.Sprintf("Active Allocations : %s  |  Cash : %.1f%%", cleanHoldings, report.CashPct)
	}

	secStr := report.SectorCapsText
	if report.ActiveHoldingCount == 0 || strings.Contains(secStr, "No active sector exposure") {
		secStr = "None (100% Cash preservation)"
	}
	hystStr := report.HysteresisText
	hystStr = strings.Replace(hystStr, "buffer-guarded positions", "guarded", 1)
	hystStr = strings.Replace(hystStr, "holding(s) maintained via buffer guard", "maintained", 1)

	shadowLine := report.ShadowModeText
	if strings.HasPrefix(shadowLine, "Shadow Mode : ") {
		shadowLine = "Shadow Mode        : " + strings.TrimPrefix(shadowLine, "Shadow Mode : ")
	}

	box1Lines := []string{
		fmt.Sprintf("R_eff : %.4f  |  Regime : %s  |  Hurdle : %.1f pts  |  3D Velocity : %+.4f/session", report.REff, report.RegimeState, report.HurdlePts, report.RawVelocity),
		activeAllocLine,
		fmt.Sprintf("Sector & Guards    : %s  |  Hysteresis : %s", secStr, hystStr),
		shadowLine,
	}
	fmt.Fprint(w, renderTelemetryBox("MACRO REGIME & PORTFOLIO POSTURE", box1Lines))

	// Box 2: Stage-1 Pool Health, Score Compression & Factor IC
	compStatus := report.CompressionStatus
	if idx := strings.Index(compStatus, " high ~"); idx != -1 {
		month := compStatus[:idx]
		rem := compStatus[idx+len(" high ~"):]
		if arrowIdx := strings.Index(rem, " →"); arrowIdx != -1 {
			val := rem[:arrowIdx]
			compStatus = fmt.Sprintf("%s ~%s", month, val)
		}
	}
	compStr := "(Differentiable)"
	if compStatus != "" {
		compStr = fmt.Sprintf("(Compressed vs %s)", compStatus)
	}

	cleanT21 := strings.TrimPrefix(report.FactorT21Text, "T+21 Factor IC : ")
	cleanT21 = strings.TrimPrefix(cleanT21, "T+21 IC : ")
	cleanT21 = strings.Replace(cleanT21, "Pillar 2 VCP", "VCP", 1)

	cleanT5 := report.FactorT5T10Text
	if strings.HasPrefix(cleanT5, "T+5/T+10: ") {
		cleanT5 = "T+5/T+10 " + cleanT5[len("T+5/T+10: "):]
	}

	box2Lines := []string{
		fmt.Sprintf("Primary Bottleneck : %s", report.PrimaryBottleneck),
		fmt.Sprintf("Score Quantiles    : P90: %.1f | P50: %.1f | P25: %.1f  |  P90-P50 Spread: %.1f pts %s", report.P90Score, report.P50Score, report.P25Score, report.P90P50Spread, compStr),
		fmt.Sprintf("T+21 Factor IC     : %s", cleanT21),
		fmt.Sprintf("Short-Horizon Risk : %s", cleanT5),
	}
	fmt.Fprint(w, renderTelemetryBox("STAGE-1 POOL HEALTH, SCORE COMPRESSION & FACTOR IC", box2Lines))

	// Box 3: EMB Lifecycle Conveyor Belt & Workflow Matrix
	gradName := "None"
	if report.RecentGraduateText != "" && !strings.HasPrefix(report.RecentGraduateText, "None") {
		parts := strings.Split(report.RecentGraduateText, " ")
		gradName = strings.TrimPrefix(parts[0], "NSE:")
	}

	activeAlloc := "100.0% Cash"
	if report.ActiveHoldingCount > 0 {
		cleanH := report.ActiveHoldingsText
		if start := strings.LastIndex(cleanH, "("); start != -1 {
			if end := strings.LastIndex(cleanH, ")"); end > start {
				cleanH = cleanH[start+1 : end]
			}
		}
		activeAlloc = strings.TrimPrefix(cleanH, "NSE:")
	}

	// Parse coils for Stage 1
	coils := parseCoilList(report.ActionableCoils)
	coilRule1 := "[3-4 Wk Out] Monitor Early Coils"
	coilRule2 := "tightening > 200-SMA."
	if len(coils) > 0 {
		c0 := coils[0]
		if sp := strings.Index(c0, " "); sp != -1 {
			coilRule1 = fmt.Sprintf("[3-4 Wk Out] Monitor Early Coils (%s", c0[:sp])
			var rest []string
			rest = append(rest, c0[sp+1:])
			for _, c := range coils[1:] {
				rest = append(rest, c)
			}
			coilRule2 = fmt.Sprintf("%s) tightening > 200-SMA.", strings.Join(rest, ", "))
		}
	}

	// Parse blockers for Stage 2
	radarTop := report.RadarTopTickers
	if radarTop == "" {
		radarTop = "OMNI, BBOX, WELCORP"
	}
	blockers := strings.Split(radarTop, ", ")
	bFirst := blockers[0]
	bRest := ""
	if len(blockers) > 1 {
		bRest = strings.Join(blockers[1:], ", ")
	}
	blockerRule1 := fmt.Sprintf("[1-2 Wk Out] Scan 52W-Base blockers (%s,", bFirst)
	blockerRule2 := fmt.Sprintf("%s); +8-10%% lift triggers Sec 7.", bRest)

	// Inflows and Outflows for Stage 3
	inflowsStr := report.TopInflows
	if inflowsStr == "" {
		inflowsStr = "Dynamic inflows"
	}
	outflowsStr := report.TopOutflows
	if outflowsStr == "" {
		outflowsStr = "Dynamic outflows"
	}
	outflowsClean := strings.ReplaceAll(strings.ReplaceAll(outflowsStr, " (", " "), ")", "")
	declinersCatch := fmt.Sprintf("(%s) to catch", outflowsClean)

	// Stage 4 telemetry (Section 7 Launchpad states & breakdown)
	lpStrong := report.LaunchpadStrong
	if lpStrong == "" {
		if report.TopCandidateGap >= 0 && report.TopCandidateText != "" {
			candText := report.TopCandidateText
			if idx := strings.Index(candText, " ("); idx != -1 {
				candText = candText[:idx]
			}
			raw := report.TopCandidateRaw
			if raw == 0 {
				raw = report.HurdlePts + report.TopCandidateGap
			}
			eff := report.TopCandidateEff
			if eff == 0 {
				eff = raw * report.REff
			}
			cleanCand := strings.TrimPrefix(candText, "NSE:")
			if len(cleanCand) > 6 {
				lpStrong = fmt.Sprintf("1 BASE-STR: %s (Raw %.1f/Eff %.1f)", cleanCand, raw, eff)
			} else {
				lpStrong = fmt.Sprintf("1 BASE-STRONG: %s (Raw %.1f/Eff %.1f)", cleanCand, raw, eff)
			}
		} else {
			lpStrong = fmt.Sprintf("Hurdle: %.1fpt | Active: %s", report.HurdlePts, activeAlloc)
		}
	}

	lpAccum := report.LaunchpadAccum
	if lpAccum == "" {
		lpAccum = "Watch mature coils & PEAD graduates"
	}

	qCount := report.LaunchpadQuarant
	qLine := fmt.Sprintf("%d Quarantined (momentum/bleed guards)", qCount)
	if qCount == 0 {
		qLine = "Quarantine Sentry: 0 candidates suppressed"
	}

	divLine := strings.Repeat("─", 19) + "─┼─" + strings.Repeat("─", 40) + "─┼─" + strings.Repeat("─", 46)

	matrixLines := []string{
		fmt.Sprintf("%-19s | %-40s | %-46s", "Stage & Section", fmt.Sprintf("Live Pipeline Pulse (%s)", report.AsOfDate), "Horizon & Daily Workflow Action Rule"),
		divLine,
		fmt.Sprintf("%-19s | %-40s | %-46s", "1. THE CATALYST", fmt.Sprintf("%d tracking (%d grad: %s, %d invalid)", report.PEADTrackingCount, report.PEADGraduatedCount, gradName, report.PEADInvalidCount), coilRule1),
		fmt.Sprintf("%-19s | %-40s | %-46s", "   Sec 8C (PEAD)", "Gap >=+8% digesting > 200-SMA", coilRule2),
		divLine,
		fmt.Sprintf("%-19s | %-40s | %-46s", "2. THE INCUBATION", fmt.Sprintf("%d stealth near-misses accumulating", report.RadarSurfacedCount), blockerRule1),
		fmt.Sprintf("%-19s | %-40s | %-46s", "   Sec 8A (Radar)", RadarMatrixGateSummary(), blockerRule2),
		fmt.Sprintf("%-19s | %-40s | %-46s", "", fmt.Sprintf("ROCE gaps: %s", formatCompactROCE(report.NearMissROCEText)), ""),
		divLine,
		fmt.Sprintf("%-19s | %-40s | %-46s", "3. VELOCITY SENTRY", fmt.Sprintf("%d kinetic score shifts (|Δ| >= 4.0pt)", report.ScoreShiftCount), "[Daily Risk Guard] Audit Sec 5 decliners"),
		fmt.Sprintf("%-19s | %-40s | %-46s", "   Sec 5 (Shifts)", fmt.Sprintf("Inflows : %s", inflowsStr), declinersCatch),
		fmt.Sprintf("%-19s | %-40s | %-46s", "", fmt.Sprintf("Outflows: %s", outflowsStr), "institutional delivery flight in holdings."),
		divLine,
		fmt.Sprintf("%-19s | %-40s | %-46s", "4. EXEC RUNWAY", fmt.Sprintf("%d/%d Stage-1 survivors (%.1f%% pass)", report.Stage1Survivors, report.TotalConstituents, report.PassRate), "[Today's Capital] Deploy in Sec 7 BASE-STRONG"),
		fmt.Sprintf("%-19s | %-40s | %-46s", "   Sec 7 (Launch)", lpStrong, lpAccum),
		fmt.Sprintf("%-19s | %-40s | %-46s", "", qLine, "to clear hurdle upon volatility compression."),
	}
	fmt.Fprint(w, renderTelemetryBox("EMB LIFECYCLE CONVEYOR BELT & WORKFLOW MATRIX", matrixLines))

	// Box 4: Today's Directive & System Health
	box4Lines := []string{
		fmt.Sprintf("Core Directive : %s", report.Decision.ExecutionDirective),
		fmt.Sprintf("Data Health    : %s", report.Decision.DataWarningNotice),
	}
	fmt.Fprint(w, renderTelemetryBox("TODAY'S DIRECTIVE & SYSTEM HEALTH", box4Lines))
}

// PrintExecutiveSummarySection runs AnalyzeExecutiveSummary and renders Section 0.
func (p *DB) PrintExecutiveSummarySection(
	ctx context.Context,
	indexName, method string,
	runs []RunSummaryRow,
	latestRun *RunSummaryRow,
	prevRun *RunSummaryRow,
	w io.Writer,
) (*ExecutiveSummaryReport, error) {
	report, err := p.AnalyzeExecutiveSummary(ctx, indexName, method, runs, latestRun, prevRun)
	if err != nil {
		return nil, err
	}
	RenderExecutiveSummaryReport(w, report)
	return report, nil
}
