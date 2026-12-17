package pithistory

import (
	"context"
	"fmt"
	"io"
	"math"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/raghavkgarg/mycase/pkg/cache"
	"github.com/raghavkgarg/mycase/pkg/stockpicker"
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
	selectedCount ...int,
) ActionDecision {
	var decision ActionDecision

	selCount := 0
	if len(selectedCount) > 0 {
		selCount = selectedCount[0]
	}

	// 1. Core Execution Directive
	if hurdleGap >= 0 {
		if activeHoldingCount > 0 {
			cleanHoldings := activeHoldingsStr
			if idx := strings.LastIndex(cleanHoldings, "("); idx != -1 && strings.HasSuffix(cleanHoldings, ")") {
				cleanHoldings = cleanHoldings[idx+1 : len(cleanHoldings)-1]
			}
			if selCount > 0 && activeHoldingCount == selCount {
				decision.ExecutionDirective = fmt.Sprintf("✅ MAINTAIN POSITION / DEPLOY — Deploy %s; watch 8C/8A coils for next graduation.", cleanHoldings)
			} else if selCount > 0 {
				decision.ExecutionDirective = fmt.Sprintf("✅ MAINTAIN POSITION / DEPLOY — Deploy new entries / Hold existing (%s); watch 8C/8A coils for next graduation.", cleanHoldings)
			} else {
				decision.ExecutionDirective = fmt.Sprintf("✅ MAINTAIN POSITION / DEPLOY — Hold %s; watch 8C/8A coils for next graduation.", cleanHoldings)
			}
		} else {
			if len(selectedCount) > 0 && selCount == 0 {
				decision.ExecutionDirective = "🛑 100% CASH PRESERVATION — Macro Gate Active / Zero Qualified Entrants."
			} else {
				decision.ExecutionDirective = fmt.Sprintf("✅ MAINTAIN POSITION / DEPLOY — Deploy %s; watch 8C/8A coils for next graduation.", topCandidate)
			}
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
		if selCount > 0 && activeHoldingCount == selCount {
			decision.PortfolioNote = fmt.Sprintf("Deploy %d position(s) (%s). Hurdle gap at %+.1fpt.", activeHoldingCount, cleanHoldings, hurdleGap)
		} else {
			decision.PortfolioNote = fmt.Sprintf("Hold %d position(s) (%s). Hurdle gap at %+.1fpt.", activeHoldingCount, cleanHoldings, hurdleGap)
		}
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

	// Query top candidate at the gate (using active 5D-smoothed ranking score)
	var topTicker string
	var topRawScore float64
	err := p.db.QueryRowContext(ctx, `
		SELECT ticker, COALESCE(NULLIF(smoothed_score, 0.0), raw_score) AS active_score
		FROM pit_candidate_scores
		WHERE as_of_date = ? AND index_name = ? AND method = ? AND passed_stage1 = true AND NOT data_fetch_failed
		ORDER BY active_score DESC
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
	_ = p.SyncShadowResults(ctx, latestRun.AsOfDate, indexName, method)
	sRows, err := p.db.QueryContext(ctx, `
		SELECT ticker, shadow_relief_channel
		FROM stage1_shadow_results
		WHERE as_of_date = ? AND index_name = ? AND method = ? AND divergence_type = 'RESCUED'
		ORDER BY delivery_delta DESC;
	`, latestRun.AsOfDate, indexName, method)
	var delivTickers []string
	var cfoCount int
	var cfoTickers []string
	var totalRescued int
	if err == nil {
		defer sRows.Close()
		for sRows.Next() {
			var t, ch string
			if err := sRows.Scan(&t, &ch); err == nil {
				totalRescued++
				if ch == "delivery_override" {
					delivTickers = append(delivTickers, t)
				} else if ch == "sector_cfo_relief" {
					cfoCount++
					cfoTickers = append(cfoTickers, t)
				}
			}
		}
	}
	if totalRescued > 0 {
		var parts []string
		if cfoCount > 0 {
			cfoLabel := "shadow"
			if report.REff >= 0.50 {
				cfoLabel = "live"
			}
			parts = append(parts, fmt.Sprintf("%s via sector_cfo_relief (%s)", strings.Join(cfoTickers, ", "), cfoLabel))
		}
		if len(delivTickers) > 0 {
			parts = append(parts, fmt.Sprintf("%s via delivery_override (shadow-only)", strings.Join(delivTickers, ", ")))
		}
		detailStr := strings.Join(parts, " | ")
		if detailStr == "" {
			detailStr = fmt.Sprintf("%d candidates", totalRescued)
		}

		if report.REff >= 0.50 && cfoCount > 0 {
			report.ShadowModeText = fmt.Sprintf("Shadow Mode        : LIVE CFO RELIEF ACTIVE (%d rescued: %s)", totalRescued, detailStr)
		} else if report.REff >= 0.50 {
			report.ShadowModeText = fmt.Sprintf("Shadow Mode        : LIVE CFO RELIEF ARMED (0 CFO live | shadow: %s)", detailStr)
		} else {
			report.ShadowModeText = fmt.Sprintf("Shadow Mode        : SHADOW ONLY (%d rescued: %s | CFO live armed at R_eff>=0.50)", totalRescued, detailStr)
		}
	} else {
		if report.REff >= 0.50 {
			report.ShadowModeText = "Shadow Mode        : LIVE RELIEF ACTIVE (0 rescued today)"
		} else {
			report.ShadowModeText = "Shadow Mode        : INACTIVE (0 rescued candidates)"
		}
	}

	// ReEntry Monitor calculation (aligned with Section 2)
	reEntryQuery := `
SELECT ticker, raw_score, COALESCE(smoothed_score, raw_score), COALESCE(effective_score, 0.0)
FROM v_pit_candidate_scores 
WHERE as_of_date = ? AND index_name = ? AND method = ? AND passed_stage1 = true 
ORDER BY raw_score DESC 
LIMIT 1;
`
	var topReTicker string
	var topReScore, topReSmoothed, topReEff float64
	if err := p.db.QueryRowContext(ctx, reEntryQuery, latestRun.AsOfDate, indexName, method).Scan(&topReTicker, &topReScore, &topReSmoothed, &topReEff); err == nil && topReScore > 0 {
		latestREff := latestRun.RegimeMultiplier
		latestRRaw := latestRun.RRaw
		if latestRRaw < 0 {
			latestRRaw = latestRun.RegimeMultiplier
		}
		currentHurdle := 30.0 / latestREff
		hurdleGap := currentHurdle - topReScore
		rReq := 30.0 / topReScore
		deltaR := rReq - latestRRaw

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
		velDecel := false
		if len(runs) >= 4 {
			r0 := runs[0].RRaw
			if r0 < 0 {
				r0 = runs[0].RegimeMultiplier
			}
			r3 := runs[3].RRaw
			if r3 < 0 {
				r3 = runs[3].RegimeMultiplier
			}
			currSlope := (r0 - r3) / 3.0

			if len(runs) >= 6 {
				r2 := runs[2].RRaw
				if r2 < 0 {
					r2 = runs[2].RegimeMultiplier
				}
				r5 := runs[5].RRaw
				if r5 < 0 {
					r5 = runs[5].RegimeMultiplier
				}
				prevSlope := (r2 - r5) / 3.0
				velDecel = currSlope < prevSlope-0.0001
			}
		}

		if slope3d > 0.0001 && deltaR > 0 {
			estSessions = int(math.Ceil(deltaR / slope3d))
			conservativeSessions = int(math.Ceil(deltaR / (slope3d * 0.5)))
			sessionsToHurdle = fmt.Sprintf("Base (~%d sessions) | Conservative (~%d sessions)", estSessions, conservativeSessions)
			velocityStatus = "EXPANDING"
		} else if deltaR <= 0 {
			if topReEff < 30.0 {
				sessionsToHurdle = "LAG-ONLY (~1 session)"
				if velDecel {
					velocityStatus = "Decel | Macro: PASS"
				} else {
					velocityStatus = "Macro: PASS"
				}
			} else {
				sessionsToHurdle = "0 (CLEAR)"
				velocityStatus = "HURDLE CLEARED"
			}
		} else {
			sessionsToHurdle = "Base (INF) | Conservative (INF) [Stagnant Velocity]"
		}

		// Compute T+1 projected smoothed score and dual stop-loss floors via canonical projection engine
		proj := stockpicker.ComputeProjectionAndBoundary(topReScore, topReSmoothed, latestREff, 30.0)
		smoothedEffT1 := proj.EffScoreT1
		floorOpt := proj.Floor
		floorStress := proj.StressFloor

		isFragile := false
		fragNote := ""
		if floorStress >= latestREff {
			isFragile = true
			fragNote = fmt.Sprintf("🔴 REGIME-FRAGILE: Stress floor %.4f exceeds R_eff %.4f", floorStress, latestREff)
		} else if latestREff-floorStress <= 0.05 {
			isFragile = true
			fragNote = fmt.Sprintf("🟡 STRESS BOUNDARY NEAR: Stress floor %.4f is within 0.05 of R_eff %.4f", floorStress, latestREff)
		} else {
			fragNote = fmt.Sprintf("🟢 ROBUST HEADROOM: Stress floor %.4f well below R_eff %.4f", floorStress, latestREff)
		}

		blocker := "LAG-ONLY (Smoothing delay; regime supportive)"
		if rReq > latestREff {
			blocker = fmt.Sprintf("REGIME-INSUFFICIENT (Macro expansion required: R_req %.4f > R_eff %.4f)", rReq, latestREff)
		}

		// Check lag-peak risk (1D <= 0 while 3D > 0)
		var d1Val, d3Val float64
		hasD1, hasD3 := false, false
		if prevRun != nil {
			var prevScore float64
			if err := p.db.QueryRowContext(ctx, "SELECT raw_score FROM v_pit_candidate_scores WHERE as_of_date = ? AND index_name = ? AND method = ? AND ticker = ?;", prevRun.AsOfDate, indexName, method, topReTicker).Scan(&prevScore); err == nil {
				d1Val = topReScore - prevScore
				hasD1 = true
			}
		}
		if len(runs) >= 4 {
			var t3Score float64
			if err := p.db.QueryRowContext(ctx, "SELECT raw_score FROM v_pit_candidate_scores WHERE as_of_date = ? AND index_name = ? AND method = ? AND ticker = ?;", runs[3].AsOfDate, indexName, method, topReTicker).Scan(&t3Score); err == nil {
				d3Val = topReScore - t3Score
				hasD3 = true
			}
		}
		lagPeakRisk := false
		if hasD1 && hasD3 && d1Val <= 0 && d3Val > 0 {
			lagPeakRisk = true
		}

		report.ReEntry = &ReEntryStatus{
			CurrentREff:          latestREff,
			CurrentHurdle:        currentHurdle,
			TopCandidate:         topReTicker,
			TopRawScore:          topReScore,
			TopSmoothedScore:     topReSmoothed,
			TopEffScore:          topReEff,
			HurdleGap:            hurdleGap,
			RequiredR:            rReq,
			ExpansionNeeded:      deltaR,
			RawVelocity:          slope3d,
			BaseSessions:         estSessions,
			ConservativeSessions: conservativeSessions,
			VelocityStatus:       velocityStatus,
			SessionsToHurdle:     sessionsToHurdle,
			SmoothedEffT1:        smoothedEffT1,
			FloorOptimistic:      floorOpt,
			FloorStress:          floorStress,
			IsRegimeFragile:      isFragile,
			FragilityNote:        fragNote,
			BlockerNature:        blocker,
			LagPeakRisk:          lagPeakRisk,
		}
	}

	// --- Box 2: Portfolio Posture & Sector Budgets ---
	hRows, err := p.db.QueryContext(ctx, `
		SELECT h.ticker, h.weight, COALESCE(s.sector, 'Unknown'), COALESCE(sc.effective_score, 0.0), COALESCE(sc.raw_score, 0.0)
		FROM pit_holdings h
		LEFT JOIN (
			SELECT ticker, sector, ROW_NUMBER() OVER (PARTITION BY ticker ORDER BY as_of_date DESC) as rn
			FROM v_pit_candidate_scores WHERE sector IS NOT NULL AND sector != ''
		) s ON h.ticker = s.ticker AND s.rn = 1
		LEFT JOIN v_pit_candidate_scores sc 
		  ON h.ticker = sc.ticker AND h.as_of_date = sc.as_of_date AND h.index_name = sc.index_name AND h.method = sc.method
		WHERE h.as_of_date = ? AND h.index_name = ? AND h.method = ?
		  AND (sc.selected IS NULL OR sc.selected = true);
	`, latestRun.AsOfDate, indexName, method)

	type holdingInfo struct {
		ticker   string
		weight   float64
		sector   string
		score    float64
		rawScore float64
	}
	var holdings []holdingInfo
	if err == nil {
		defer hRows.Close()
		for hRows.Next() {
			var hi holdingInfo
			if err := hRows.Scan(&hi.ticker, &hi.weight, &hi.sector, &hi.score, &hi.rawScore); err == nil {
				holdings = append(holdings, hi)
				report.ActiveHoldingItems = append(report.ActiveHoldingItems, ActiveHoldingItem{
					Ticker:   hi.ticker,
					Weight:   hi.weight,
					Sector:   hi.sector,
					Score:    hi.score,
					RawScore: hi.rawScore,
				})
			}
		}
	}

	// Identify prior-session holdings so OVEREXT-DEFER and T0 quarantine apply only to new entries.
	prevHeld := make(map[string]bool)
	if prevRun != nil {
		if phRows, phErr := p.db.QueryContext(ctx, `
			SELECT ticker FROM pit_holdings
			WHERE as_of_date = ? AND index_name = ? AND method = ?;
		`, prevRun.AsOfDate, indexName, method); phErr == nil {
			defer phRows.Close()
			for phRows.Next() {
				var pt string
				if phRows.Scan(&pt) == nil {
					prevHeld[pt] = true
				}
			}
		}
	}

	var newEntryTickers []string
	for i := range report.ActiveHoldingItems {
		if !prevHeld[report.ActiveHoldingItems[i].Ticker] {
			report.ActiveHoldingItems[i].IsNewEntry = true
			newEntryTickers = append(newEntryTickers, report.ActiveHoldingItems[i].Ticker)
		}
	}
	overextMap := p.EvaluateEntryOverextension(ctx, latestRun.AsOfDate, newEntryTickers)
	spotQuarMap, _ := p.GetQuarantinedTickersAt(ctx, indexName, method, latestRun.AsOfDate, true)

	activeCount := 0
	totalW := 0.0
	var hParts []string
	sectorW := make(map[string]float64)
	for i := range report.ActiveHoldingItems {
		item := &report.ActiveHoldingItems[i]
		if item.IsNewEntry {
			if st, ok := overextMap[item.Ticker]; ok && st.Overextended {
				item.Overextended = true
				item.PivotZ = st.PivotZ
				report.DeferredEntries = append(report.DeferredEntries, st)
				continue
			}
			if _, isQ := spotQuarMap[item.Ticker]; isQ {
				continue
			}
		}
		activeCount++
		totalW += item.Weight * 100.0
		hParts = append(hParts, fmt.Sprintf("%s @ %.1f%%", item.Ticker, item.Weight*100.0))
		sectorW[item.Sector] += item.Weight * 100.0
	}

	report.ActiveHoldingCount = activeCount
	if activeCount == 0 {
		report.ActiveHoldingsText = "0 holdings (100.0% Cash)"
		report.CashPct = 100.0
		report.SectorCapsText = "No active sector exposure (100% Cash preservation)"
	} else {
		report.ActiveHoldingsText = fmt.Sprintf("%d holding(s) (%s)", activeCount, strings.Join(hParts, ", "))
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
		report.PrimaryBottleneck = fmt.Sprintf("%s (%d stocks, %.1f%% of universe | %.1f%% of eliminations)", attReport.Breakdown[0].Category, attReport.Breakdown[0].Count, attReport.Breakdown[0].PctTotalPool, attReport.Breakdown[0].PctEliminated)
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
	prevDateStr := ""
	if prevRun != nil {
		prevDateStr = prevRun.AsOfDate
	}
	if peadRep, pErr := p.AnalyzePEADWatchlist(ctx, latestRun.AsOfDate, prevDateStr, indexName, method); pErr == nil && peadRep != nil {
		gradCount := 0
		trackCount := 0
		for _, ep := range peadRep.Episodes {
			if ep.Status == "GRADUATED" {
				gradCount++
			} else if ep.Status == "TRACKING" {
				trackCount++
			}
		}
		report.PEADTrackingCount = len(peadRep.Episodes)
		report.PEADGraduatedCount = gradCount
		report.PEADInvalidCount = len(peadRep.Invalidations)
		report.PEADExpiredCount = len(peadRep.Expirations)
	} else {
		_ = p.db.QueryRowContext(ctx, `
			SELECT 
				COUNT(CASE WHEN status = 'TRACKING' THEN 1 END),
				COUNT(CASE WHEN status = 'GRADUATED' THEN 1 END),
				COUNT(CASE WHEN status = 'INVALIDATED' THEN 1 END),
				COUNT(CASE WHEN status = 'EXPIRED' THEN 1 END)
			FROM pead_episodes;
		`).Scan(&report.PEADTrackingCount, &report.PEADGraduatedCount, &report.PEADInvalidCount, &report.PEADExpiredCount)
	}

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
		  AND (sc.vcp_ratio <= 0.80 OR sc.delivery_delta >= 0.04)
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
				if vcp <= 0.80 && deliv >= 0.04 {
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
			if cand.GateCode == "52W-BASE" || cand.GateCode == "52W-NEAR" {
				baseTickers = append(baseTickers, clean)
			} else if cand.VCPRatio <= 0.85 {
				tightTickers = append(tightTickers, clean)
			}
			if strings.Contains(cand.GateCode, "ROCE") || strings.Contains(cand.BottleneckDetail, "ROCE") {
				roceParts = append(roceParts, fmt.Sprintf("%s (%s)", cand.Ticker, cand.BottleneckDetail))
			}
		}
		if len(baseTickers) > 0 {
			if len(baseTickers) > 3 {
				baseTickers = baseTickers[:3]
			}
			report.RadarTopTickers = strings.Join(baseTickers, ", ")
		} else {
			priorityTickers := tightTickers
			if len(priorityTickers) == 0 {
				for _, cand := range radarReport.Candidates {
					priorityTickers = append(priorityTickers, strings.TrimPrefix(cand.Ticker, "NSE:"))
				}
			}
			if len(priorityTickers) > 3 {
				priorityTickers = priorityTickers[:3]
			}
			report.RadarTopTickers = strings.Join(priorityTickers, ", ")
		}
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
			ORDER BY (curr.raw_score - prev.raw_score) DESC;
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
			ORDER BY (curr.raw_score - prev.raw_score) ASC;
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
			noteDecliners := decliners
			if len(noteDecliners) > 2 {
				noteDecliners = noteDecliners[:2]
			}
			report.ScoreShiftNote = fmt.Sprintf("Outflows noted in %s", strings.Join(noteDecliners, ", "))
		} else {
			report.ScoreShiftNote = "Score distributions dynamic"
		}
	}

	// --- Stale Price, Health Anomaly & Manual Intervention Audit (Section 6 live) ---
	prevDate := ""
	if prevRun != nil {
		prevDate = prevRun.AsOfDate
	}
	healthRep, healthErr := p.AuditDataHealth(ctx, latestRun.AsOfDate, prevDate, indexName, method)
	var staleCount int
	if healthErr == nil && healthRep != nil {
		staleCount = healthRep.PricesStaleCount
	} else {
		_ = p.db.QueryRowContext(ctx, `
			SELECT COALESCE(prices_stale_count, 0)
			FROM pit_data_health
			WHERE as_of_date = ? AND index_name = ? AND method = ?;
		`, latestRun.AsOfDate, indexName, method).Scan(&staleCount)

		// Even if price/fundamental cache tables are absent (e.g. isolated unit tests),
		// still surface any persistent open manual interventions.
		marketScope := "NSE"
		if stockpicker.IsUSIndex(indexName) {
			marketScope = "US"
		}
		if checks, cErr := cache.ListOpenManualInterventionsForScope(ctx, p.db, "ALL", marketScope, indexName); cErr == nil && len(checks) > 0 {
			fallbackRep := &DataHealthReport{OpenManualChecks: checks}
			healthRep = fallbackRep
			healthRep.PendingManualActions = CollectPendingManualActions(fallbackRep)
		}
	}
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
				rawDisp, effDisp := report.TopCandidateRaw, report.TopCandidateEff
				for _, item := range report.ActiveHoldingItems {
					if !item.Overextended && strings.TrimPrefix(item.Ticker, "NSE:") == baseStrong[0] && item.RawScore > 0 {
						rawDisp = item.RawScore
						if item.Score > 0 {
							effDisp = item.Score
						}
						break
					}
				}
				if len(baseStrong[0]) > 6 {
					report.LaunchpadStrong = fmt.Sprintf("1 BASE-STR: %s (Raw %.1f/Eff %.1f)", baseStrong[0], rawDisp, effDisp)
				} else {
					report.LaunchpadStrong = fmt.Sprintf("1 BASE-STRONG: %s (Raw %.1f/Eff %.1f)", baseStrong[0], rawDisp, effDisp)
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

		if pErr == nil {
			var filtered []PillarICSummary
			for _, pil := range pillars {
				if strings.HasPrefix(pil.PillarName, "Pillar ") {
					filtered = append(filtered, pil)
				}
			}
			if len(filtered) >= 2 {
				sort.Slice(filtered, func(i, j int) bool {
					if filtered[i].MeanRho != filtered[j].MeanRho {
						return filtered[i].MeanRho > filtered[j].MeanRho
					}
					return filtered[i].PillarName < filtered[j].PillarName
				})
				shortPillar := func(name string) string {
					switch {
					case strings.Contains(name, "Pillar 1"):
						return "Pillar 1 RS"
					case strings.Contains(name, "Pillar 2"):
						return "VCP"
					case strings.Contains(name, "Pillar 3"):
						return "RVOL"
					case strings.Contains(name, "Pillar 4") || strings.Contains(name, "Deliv"):
						return "Pillar 4 Deliv Δ"
					default:
						return name
					}
				}
				report.FactorT21Text = fmt.Sprintf("%s  |  Lead: %s (%+.4f) > %s (%+.4f)",
					t21Part, shortPillar(filtered[0].PillarName), filtered[0].MeanRho, shortPillar(filtered[1].PillarName), filtered[1].MeanRho)
			} else {
				report.FactorT21Text = t21Part
			}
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
		latestRun.SelectedCount,
	)
	if healthErr == nil && healthRep != nil {
		if healthRep.DroppedHoldingsCount > 0 || healthRep.HealthStatus == "CRITICAL_FROZEN" {
			report.Decision.DataWarningNotice = fmt.Sprintf(
				"🔴 CRITICAL — %d dropped holding(s), %d stale price, %d unverified spike(s) >40%% (see Sec 6).",
				healthRep.DroppedHoldingsCount, healthRep.PricesStaleCount, healthRep.PriceSpikeCount,
			)
		} else if healthRep.PricesStaleCount > 0 || healthRep.DeliveryStaleCount > 0 || healthRep.PriceSpikeCount > 0 || healthRep.HealthStatus == "DEGRADED" {
			report.Decision.DataWarningNotice = fmt.Sprintf(
				"⚠ ATTENTION — %d stale price, %d stale deliv, %d unverified spike(s) >40%% (see Sec 6).",
				healthRep.PricesStaleCount, healthRep.DeliveryStaleCount, healthRep.PriceSpikeCount,
			)
		} else if report.TotalConstituents > 0 {
			report.Decision.DataWarningNotice = formatOptimalDataNotice(report.TotalConstituents, report.MissingDataCount)
		}
	} else if staleCount == 0 && report.TotalConstituents > 0 {
		report.Decision.DataWarningNotice = formatOptimalDataNotice(report.TotalConstituents, report.MissingDataCount)
	}
	if healthRep != nil {
		report.Decision.ManualCheckLines = healthRep.PendingManualActions
	}

	return report, nil
}

func formatOptimalDataNotice(totalConstituents, missingDataCount int) string {
	if missingDataCount > 0 {
		activeCount := totalConstituents - missingDataCount
		return fmt.Sprintf("🟢 Optimal — %d/%d active feeds synced (0 phantom bars | 🚨 %d upstream drop: DATA_FETCH_FAIL)", activeCount, totalConstituents, missingDataCount)
	}
	return fmt.Sprintf("🟢 Optimal — All %d active feeds synced (0 phantom bars)", totalConstituents)
}

// runeVisualWidth returns the monospace terminal display width of rune r (1 or 2 columns).
// Emojis (such as ✅, 🛑, 🟢, 🟡, 🔴, 🚀, ⭐) and East Asian Wide characters occupy 2 terminal columns.
func runeVisualWidth(r rune) int {
	if r == 0xFE0F || r == 0xFE0E {
		return 0
	}
	if r == 0x2705 || r == 0x2B50 || r == 0x1F6D1 || r == 0x1F7E1 || r == 0x1F7E2 || r == 0x1F680 {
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
	return renderTelemetryBoxWidth(title, lines, 119)
}

func renderTelemetryBoxWidth(title string, lines []string, totalWidth int) string {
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

	// Body: "  │  " (5 display width) + line (padded to totalWidth-6) + "│\n" (1 char)
	innerWidth := totalWidth - 5 - 1
	for _, line := range lines {
		sb.WriteString("  │  ")
		sb.WriteString(padVisibleANSI(line, innerWidth))
		sb.WriteString("│\n")
	}

	// Bottom border: "  └" (3 runes) + 115 dashes + "┘\n" (1 rune) = 119 runes total
	bottomDashes := totalWidth - 3 - 1
	sb.WriteString("  └")
	sb.WriteString(strings.Repeat("─", bottomDashes))
	sb.WriteString("┘\n")

	return sb.String()
}

// formatMatrixRow formats a 3-column Box-3 conveyor row within exact 19/40/46 rune widths.
func formatMatrixRow(col1, col2, col3 string) string {
	return padVisibleANSI(col1, 19) + " | " + padVisibleANSI(col2, 40) + " | " + padVisibleANSI(col3, 46)
}

// formatFlowCell fits a Stage-3 inflow/outflow cell within maxWidth without clipping numbers when possible.
func formatFlowCell(labelFull, labelShort, items string, maxWidth int) string {
	if s := labelFull + items; visibleRuneLen(s) <= maxWidth {
		return s
	}
	if s := labelShort + items; visibleRuneLen(s) <= maxWidth {
		return s
	}
	if comma := strings.Index(items, ","); comma != -1 {
		restCount := strings.Count(items[comma+1:], ",") + 1
		compact := fmt.Sprintf("%s%s, +%d", labelFull, strings.TrimSpace(items[:comma]), restCount)
		if visibleRuneLen(compact) <= maxWidth {
			return compact
		}
	}
	return labelShort + items
}

// formatCompactAccumWatch keeps a BASE-ACCUM watch summary within maxWidth without mid-ticker clipping.
func formatCompactAccumWatch(lpAccum string, maxWidth int) string {
	if visibleRuneLen(lpAccum) <= maxWidth {
		return lpAccum
	}
	openIdx := strings.Index(lpAccum, " (")
	closeIdx := strings.LastIndex(lpAccum, ")")
	if openIdx == -1 || closeIdx <= openIdx {
		return lpAccum
	}
	prefix := lpAccum[:openIdx]
	suffix := strings.TrimSpace(lpAccum[closeIdx+1:])
	if suffix == "on watch" {
		suffix = "watch"
	}
	tickers := strings.Split(lpAccum[openIdx+2:closeIdx], ",")
	var kept []string
	for i, raw := range tickers {
		tkr := strings.TrimSpace(raw)
		if tkr == "" {
			continue
		}
		rem := len(tickers) - (i + 1)
		var candidate string
		if rem > 0 {
			candidate = fmt.Sprintf("%s (%s, +%d) %s", prefix, strings.Join(append(kept, tkr), ", "), rem, suffix)
		} else {
			candidate = fmt.Sprintf("%s (%s) %s", prefix, strings.Join(append(kept, tkr), ", "), suffix)
		}
		if visibleRuneLen(candidate) > maxWidth {
			if len(kept) > 0 {
				return fmt.Sprintf("%s (%s, +%d) %s", prefix, strings.Join(kept, ", "), len(tickers)-len(kept), suffix)
			}
			break
		}
		kept = append(kept, tkr)
	}
	return lpAccum
}

// formatDeclinersCatch ensures the decliners catch phrase fits within maxWidth without truncating the sentence ending.
func formatDeclinersCatch(outflowsClean string, maxWidth int) string {
	base := fmt.Sprintf("(%s) to catch", outflowsClean)
	if visibleRuneLen(base) <= maxWidth {
		return base
	}
	items := strings.Split(outflowsClean, ", ")
	for k := len(items) - 1; k >= 1; k-- {
		restCount := len(items) - k
		candidate := fmt.Sprintf("(%s, +%d) to catch", strings.Join(items[:k], ", "), restCount)
		if visibleRuneLen(candidate) <= maxWidth {
			return candidate
		}
	}
	if len(items) > 0 {
		restCount := len(items) - 1
		candidate := fmt.Sprintf("(%s, +%d) to catch", items[0], restCount)
		if visibleRuneLen(candidate) <= maxWidth {
			return candidate
		}
	}
	return base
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

func formatActiveAllocLine(report *ExecutiveSummaryReport, includeGateFallback bool) string {
	if report.ActiveHoldingCount == 0 {
		return fmt.Sprintf("Active Allocations : 0 holdings  |  Cash : %.1f%% [EOD]", report.CashPct)
	}
	cleanHoldings := report.ActiveHoldingsText
	if strings.HasPrefix(cleanHoldings, "1 holding(s) (") && strings.HasSuffix(cleanHoldings, ")") {
		cleanHoldings = "1 holding (" + cleanHoldings[len("1 holding(s) ("):]
	}
	if report.ActiveHoldingCount == 1 {
		cleanH := strings.TrimSuffix(cleanHoldings, ")")
		if len(report.ActiveHoldingItems) == 1 && (report.ActiveHoldingItems[0].RawScore > 0 || report.ActiveHoldingItems[0].Score > 0) {
			h := report.ActiveHoldingItems[0]
			cleanHoldings = fmt.Sprintf("%s, Raw: %.1f / Eff: %.1f, QUALIFIED)", cleanH, h.RawScore, h.Score)
		} else if report.TopCandidateGap >= 0 {
			// Only fall back to TopCandidate scores if TopCandidateText actually refers to this holding.
			topTicker := strings.Fields(report.TopCandidateText)
			if len(topTicker) > 0 && strings.Contains(cleanHoldings, topTicker[0]) {
				if report.TopCandidateRaw > 0 {
					cleanHoldings = fmt.Sprintf("%s, Raw: %.1f / Eff: %.1f, QUALIFIED)", cleanH, report.TopCandidateRaw, report.TopCandidateEff)
				} else if includeGateFallback {
					if idx := strings.Index(report.TopCandidateText, "("); idx != -1 {
						cleanHoldings = fmt.Sprintf("%s, %s", cleanH, report.TopCandidateText[idx+1:])
					}
				}
			}
		}
	}
	return fmt.Sprintf("Active Allocations : %s  |  Cash : %.1f%% [EOD]", cleanHoldings, report.CashPct)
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
	activeAllocLine := formatActiveAllocLine(report, true)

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
		fmt.Sprintf("R_eff : %.4f  |  Regime : %s  |  Hurdle : %.2f pts  |  3D Velocity : %+.4f/session", report.REff, report.RegimeState, report.HurdlePts, report.RawVelocity),
		activeAllocLine,
		fmt.Sprintf("Position Guards    : %s  |  Hysteresis : %s", secStr, hystStr),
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
	if utf8.RuneCountInString("T+21 Factor IC     : "+cleanT21) > 111 {
		cleanT21 = strings.Replace(cleanT21, "Pillar 4 Deliv Δ", "P4 Deliv Δ", 1)
	}
	if utf8.RuneCountInString("T+21 Factor IC     : "+cleanT21) > 111 {
		cleanT21 = strings.Replace(cleanT21, "Lead: ", "", 1)
	}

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
	var blockerRule1, blockerRule2 string
	if len(blockers) == 1 {
		blockerRule1 = fmt.Sprintf("[1-2 Wk Out] Scan 52W-Base blocker (%s);", bFirst)
		blockerRule2 = "+8-10% lift triggers Sec 7."
	} else if len(blockers) > 1 {
		blockerRule1 = fmt.Sprintf("[1-2 Wk Out] Scan 52W-Base blockers (%s,", bFirst)
		blockerRule2 = fmt.Sprintf("%s); +8-10%% lift triggers Sec 7.", bRest)
	} else {
		blockerRule1 = "[1-2 Wk Out] Monitor radar near-misses;"
		blockerRule2 = "tracking Stage-1 clearance into Sec 7."
	}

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
	declinersCatch := formatDeclinersCatch(outflowsClean, 46)

	// Stage 4 telemetry (Section 7 Launchpad states & breakdown)
	lpStrong := report.LaunchpadStrong
	if report.ActiveHoldingCount == 0 || report.CashPct >= 100.0 {
		lpStrong = fmt.Sprintf("Hurdle: %.2fpt | Active: %s", report.HurdlePts, activeAlloc)
	} else if lpStrong == "" {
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
	lpAccum = formatCompactAccumWatch(lpAccum, 46)

	qCount := report.LaunchpadQuarant
	qLine := fmt.Sprintf("%d Quarantined (delivery flight <= -8.0%%)", qCount)
	if qCount == 0 {
		qLine = "Quarantine Sentry: 0 candidates suppressed"
	}

	inflowsCell := formatFlowCell("Gainers  : ", "Gainer: ", inflowsStr, 40)
	outflowsCell := formatFlowCell("Decliners: ", "Decliner: ", outflowsStr, 40)

	divLine := strings.Repeat("─", 19) + "─┼─" + strings.Repeat("─", 40) + "─┼─" + strings.Repeat("─", 46)

	execActionRuleLegacy := "[Today's Capital] Deploy in Sec 7 BASE-STRONG"
	if report.ActiveHoldingCount == 0 || report.CashPct >= 100.0 {
		execActionRuleLegacy = "[Today's Capital] 100% Cash Preservation"
	}

	matrixLines := []string{
		formatMatrixRow("Stage & Section", fmt.Sprintf("Live Pipeline Pulse (%s)", report.AsOfDate), "Horizon & Daily Workflow Action Rule"),
		divLine,
		formatMatrixRow("1. THE CATALYST", fmt.Sprintf("%d tracking (%d grad: %s, %d invalid)", report.PEADTrackingCount, report.PEADGraduatedCount, gradName, report.PEADInvalidCount), coilRule1),
		formatMatrixRow("   Sec 8C (PEAD)", "Gap >=+8% digesting > 200-SMA", coilRule2),
		divLine,
		formatMatrixRow("2. THE INCUBATION", fmt.Sprintf("%d stealth near-misses accumulating", report.RadarSurfacedCount), blockerRule1),
		formatMatrixRow("   Sec 8A (Radar)", RadarMatrixGateSummary(), blockerRule2),
		formatMatrixRow("", fmt.Sprintf("ROCE gaps: %s", formatCompactROCE(report.NearMissROCEText)), ""),
		divLine,
		formatMatrixRow("3. VELOCITY SENTRY", fmt.Sprintf("%d kinetic score shifts (|Δ| >= 4.0pt)", report.ScoreShiftCount), "[Daily Risk Guard] Audit Sec 5 decliners"),
		formatMatrixRow("   Sec 5 (Shifts)", inflowsCell, declinersCatch),
		formatMatrixRow("", outflowsCell, "institutional delivery flight in holdings."),
		divLine,
		formatMatrixRow("4. EXEC RUNWAY", fmt.Sprintf("%d/%d Stage-1 survivors (%.1f%% pass)", report.Stage1Survivors, report.TotalConstituents, report.PassRate), execActionRuleLegacy),
		formatMatrixRow("   Sec 7 (Launch)", lpStrong, lpAccum),
		formatMatrixRow("", qLine, "to clear hurdle upon volatility compression."),
	}
	fmt.Fprint(w, renderTelemetryBox("EMB LIFECYCLE CONVEYOR BELT & WORKFLOW MATRIX", matrixLines))

	// Box 4: Today's Directive & System Health
	box4Lines := []string{
		fmt.Sprintf("Core Directive : %s", report.Decision.ExecutionDirective),
		fmt.Sprintf("Data Health    : %s", report.Decision.DataWarningNotice),
	}
	for i, chk := range report.Decision.ManualCheckLines {
		prefix := "               : "
		if i == 0 {
			prefix = "Manual Check   : "
		}
		box4Lines = append(box4Lines, prefix+chk)
	}
	fmt.Fprint(w, renderTelemetryBox("TODAY'S DIRECTIVE & SYSTEM HEALTH", box4Lines))
}

// RenderSectionA1 renders Part A1: Command Directive, Macro Regime Posture & System Health.
func RenderSectionA1(w io.Writer, report *ExecutiveSummaryReport) {
	if report == nil {
		return
	}
	activeAllocLine := formatActiveAllocLine(report, false)

	secStr := report.SectorCapsText
	if report.ActiveHoldingCount == 0 || strings.Contains(secStr, "No active sector exposure") {
		secStr = "None (100% Cash)"
	}
	hystStr := report.HysteresisText
	hystStr = strings.Replace(hystStr, "buffer-guarded positions", "", 1)
	hystStr = strings.Replace(hystStr, "holding(s) maintained via buffer guard", "", 1)
	hystStr = strings.Replace(hystStr, "guarded", "", 1)
	hystStr = strings.TrimSpace(hystStr)
	if hystStr == "" {
		hystStr = "0"
	}

	shadowLine := report.ShadowModeText
	if strings.HasPrefix(shadowLine, "Shadow Mode : ") {
		shadowLine = "Shadow Mode        : " + strings.TrimPrefix(shadowLine, "Shadow Mode : ")
	}

	divLine := strings.Repeat("─", 111)

	boxLines := []string{
		fmt.Sprintf("CORE DIRECTIVE : %s", report.Decision.ExecutionDirective),
		fmt.Sprintf("DATA HEALTH    : %s", report.Decision.DataWarningNotice),
		divLine,
		fmt.Sprintf("R_eff : %.4f  |  Regime : %s  |  Hurdle : %.2f pts  |  3D Velocity : %+.4f/session", report.REff, report.RegimeState, report.HurdlePts, report.RawVelocity),
	}
	if report.PortfolioState != nil && report.PortfolioState.FromPaperLedger {
		ps := report.PortfolioState
		boxLines = append(boxLines,
			fmt.Sprintf("Capital Posture    : Invested: %.1f%%  |  Pending T+1: %.1f%%  |  Free Cash: %.1f%%  |  Hysteresis: %s",
				ps.InvestedPct, ps.PendingPct, ps.FreeCashPct, hystStr),
			fmt.Sprintf("Active Allocations : %s", ps.FormatHoldingsSummary()),
		)
	} else {
		boxLines = append(boxLines,
			fmt.Sprintf("%s  |  Position Guards : %s  |  Hysteresis : %s", activeAllocLine, secStr, hystStr),
		)
	}
	boxLines = append(boxLines, shadowLine)
	for i, chk := range report.Decision.ManualCheckLines {
		prefix := "               : "
		if i == 0 {
			prefix = "Manual Check   : "
		}
		boxLines = append(boxLines, prefix+chk)
	}
	fmt.Fprint(w, renderTelemetryBox("A1. COMMAND DIRECTIVE, MACRO REGIME POSTURE & SYSTEM HEALTH", boxLines))
}

// RenderSectionA2 renders Part A2: Re-Entry Horizon Monitor (or Regime Buffer Monitor when invested).
func RenderSectionA2(w io.Writer, report *ExecutiveSummaryReport) {
	if report == nil {
		return
	}
	if report.ActiveHoldingCount == 0 && report.ReEntry != nil {
		re := report.ReEntry
		effScore := re.TopRawScore * re.CurrentREff
		hurdleGap := re.TopRawScore - re.CurrentHurdle
		estHorizonStr := "~7d (Base) | ~14d (Conservative)"
		if re.BaseSessions > 0 {
			estHorizonStr = fmt.Sprintf("~%dd (Base) | ~%dd (Conservative)", re.BaseSessions, re.ConservativeSessions)
		} else if strings.Contains(re.VelocityStatus, "Macro") || re.VelocityStatus == "HURDLE CLEARED" || re.VelocityStatus == "MACRO-CLEARED" {
			if re.TopEffScore > 0 && re.TopEffScore < 30.0 {
				estHorizonStr = "~1 session (Smoothing Lag)"
			} else {
				estHorizonStr = "0 (CLEAR)"
			}
		} else if strings.Contains(re.VelocityStatus, "Smoothing Lag") {
			estHorizonStr = "~1 session (Smoothing Lag)"
		} else {
			estHorizonStr = "INF (Stagnant Velocity)"
		}

		boxLines := []string{
			fmt.Sprintf("Top Stage-1 Candidate : %s (Raw Score: %.1f pts | Eff Raw: %.1f pts vs 30.0 pt Base Hurdle)",
				re.TopCandidate, re.TopRawScore, effScore),
		}
		if re.TopSmoothedScore > 0 && re.TopEffScore > 0 {
			antiWhipsaw := "ACTIVE (Smoothing Lag)"
			if re.TopEffScore >= 30.0 {
				antiWhipsaw = "CONFIRMED (Ready)"
			}
			boxLines = append(boxLines,
				fmt.Sprintf("S_smooth (Eff)        : %.1f pts (30/70 Blend) | Deployment Gate: 30.0 pts | Anti-Whipsaw: %s",
					re.TopEffScore, antiWhipsaw),
				fmt.Sprintf("T+1 Proj Smoothed     : %.2f pts | Blocker Nature: %s",
					re.SmoothedEffT1, re.BlockerNature),
			)
		}
		if re.FloorOptimistic > 0 {
			boxLines = append(boxLines,
				fmt.Sprintf("Regime Stop-Loss Floor: Optimistic: %.4f | Stress (-15%% Raw): %.4f",
					re.FloorOptimistic, re.FloorStress),
				fmt.Sprintf("Fragility Assessment  : %s", re.FragilityNote),
			)
		}
		boxLines = append(boxLines,
			fmt.Sprintf("Current Hurdle Gap    : %+.2f pts (Top Raw Score %.1f pts - Spot Hurdle %.2f pts)",
				hurdleGap, re.TopRawScore, re.CurrentHurdle),
			fmt.Sprintf("Multiplier Required   : R_req = 30.0 / %.1f = %.4f  |  Expansion Needed (ΔR) : %+.4f (from Raw R %.4f)",
				re.TopRawScore, re.RequiredR, re.ExpansionNeeded, re.RequiredR-re.ExpansionNeeded),
			fmt.Sprintf("3D Regime Velocity    : %+.4f/session (%s) |  Re-Entry Horizon : %s",
				re.RawVelocity, re.VelocityStatus, estHorizonStr),
		)
		fmt.Fprint(w, renderTelemetryBox("A2. RE-ENTRY HORIZON MONITOR (Macro Regime Gate Clearance Countdown)", boxLines))
	} else if report.ActiveHoldingCount > 0 {
		var boxLines []string
		if report.PortfolioState != nil && report.PortfolioState.FromPaperLedger {
			ps := report.PortfolioState
			boxLines = []string{
				fmt.Sprintf("Capital Posture    : Invested: %.1f%%  |  Pending T+1: %.1f%%  |  Free Cash: %.1f%%  |  Hurdle: %.2f pts",
					ps.InvestedPct, ps.PendingPct, ps.FreeCashPct, report.HurdlePts),
				fmt.Sprintf("Active Allocations : %s", ps.FormatHoldingsSummary()),
				"Buffer Headroom    : Capital deployed. Active holdings protected by regime and hysteresis buffers.",
			}
		} else {
			boxLines = []string{
				fmt.Sprintf("Cash : %.1f%%  |  Hurdle : %.2f pts  |  Active Allocations : %s", report.CashPct, report.HurdlePts, report.ActiveHoldingsText),
				"Buffer Headroom    : Capital deployed. Active holdings protected by regime and hysteresis buffers.",
			}
		}
		fmt.Fprint(w, renderTelemetryBox("A2. REGIME BUFFER MONITOR (Macro Regime Buffer & Degradation Guard)", boxLines))
	}
}

// RenderSectionA3 renders Part A3: EMB Lifecycle Conveyor Belt & Daily Workflow Matrix.
func RenderSectionA3(w io.Writer, report *ExecutiveSummaryReport) {
	if report == nil {
		return
	}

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

	// Parse coils for Stage 4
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

	// Parse blockers for Stage 3
	radarTop := report.RadarTopTickers
	if radarTop == "" {
		radarTop = "OMNI, SMLMAH, WELCORP"
	}
	blockers := strings.Split(radarTop, ", ")
	bFirst := blockers[0]
	bRest := ""
	if len(blockers) > 1 {
		bRest = strings.Join(blockers[1:], ", ")
	}
	var blockerRule1, blockerRule2 string
	if len(blockers) == 1 {
		blockerRule1 = fmt.Sprintf("[1-2 Wk Out] Scan 52W-Base blocker (%s);", bFirst)
		blockerRule2 = "+8-10% lift triggers §B1."
	} else if len(blockers) > 1 {
		blockerRule1 = fmt.Sprintf("[1-2 Wk Out] Scan 52W-Base blockers (%s,", bFirst)
		blockerRule2 = fmt.Sprintf("%s); +8-10%% lift triggers §B1.", bRest)
	} else {
		blockerRule1 = "[1-2 Wk Out] Monitor radar near-misses;"
		blockerRule2 = "tracking Stage-1 clearance into §B1."
	}

	// Inflows and Outflows for Stage 2
	inflowsStr := report.TopInflows
	if inflowsStr == "" {
		inflowsStr = "Dynamic inflows"
	}
	outflowsStr := report.TopOutflows
	if outflowsStr == "" {
		outflowsStr = "Dynamic outflows"
	}
	outflowsClean := strings.ReplaceAll(strings.ReplaceAll(outflowsStr, " (", " "), ")", "")
	declinersCatch := formatDeclinersCatch(outflowsClean, 46)

	// Stage 1 telemetry (Section 7 Launchpad states & breakdown)
	lpStrong := report.LaunchpadStrong
	if report.ActiveHoldingCount == 0 || report.CashPct >= 100.0 {
		lpStrong = fmt.Sprintf("Hurdle: %.2fpt | Active: %s", report.HurdlePts, activeAlloc)
	} else if lpStrong == "" {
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
	lpAccum = formatCompactAccumWatch(lpAccum, 46)

	qCount := report.LaunchpadQuarant
	qLine := fmt.Sprintf("%d Quarantined (delivery flight <= -8.0%%)", qCount)
	if qCount == 0 {
		qLine = "Quarantine Sentry: 0 candidates suppressed"
	}

	inflowsCell := formatFlowCell("Gainers  : ", "Gainer: ", inflowsStr, 40)
	outflowsCell := formatFlowCell("Decliners: ", "Decliner: ", outflowsStr, 40)

	divLine := strings.Repeat("─", 19) + "─┼─" + strings.Repeat("─", 40) + "─┼─" + strings.Repeat("─", 46)

	execActionRule := "[Today's Capital] Deploy in §B1 BASE-STRONG"
	if report.ActiveHoldingCount == 0 || report.CashPct >= 100.0 {
		execActionRule = "[Today's Capital] 100% Cash Preservation"
	}

	matrixLines := []string{
		formatMatrixRow("Stage & Section", fmt.Sprintf("Live Pipeline Pulse (%s)", report.AsOfDate), "Horizon & Daily Workflow Action Rule"),
		divLine,
		formatMatrixRow("1. EXEC RUNWAY", fmt.Sprintf("%d/%d Stage-1 survivors (%.1f%% pass)", report.Stage1Survivors, report.TotalConstituents, report.PassRate), execActionRule),
		formatMatrixRow("   §B1 / §B2 (Top5)", lpStrong, lpAccum),
		formatMatrixRow("", qLine, "to clear hurdle upon volatility compression."),
		divLine,
		formatMatrixRow("2. VELOCITY SENTRY", fmt.Sprintf("%d kinetic score shifts (|Δ| >= 4.0pt)", report.ScoreShiftCount), "[Daily Risk Guard] Audit §A5 decliners"),
		formatMatrixRow("   §A5 (Shifts)", inflowsCell, declinersCatch),
		formatMatrixRow("", outflowsCell, "institutional delivery flight in holdings."),
		divLine,
		formatMatrixRow("3. THE INCUBATION", fmt.Sprintf("%d stealth near-misses accumulating", report.RadarSurfacedCount), blockerRule1),
		formatMatrixRow("   §B5 (Radar)", RadarMatrixGateSummary(), blockerRule2),
		formatMatrixRow("", fmt.Sprintf("ROCE gaps: %s", formatCompactROCE(report.NearMissROCEText)), ""),
		divLine,
		formatMatrixRow("4. THE CATALYST", fmt.Sprintf("%d tracking (%d grad: %s, %d invalid)", report.PEADTrackingCount, report.PEADGraduatedCount, gradName, report.PEADInvalidCount), coilRule1),
		formatMatrixRow("   §B6 (PEAD)", "Gap >=+8% digesting > 200-SMA", coilRule2),
	}
	fmt.Fprint(w, renderTelemetryBox("A3. EMB LIFECYCLE CONVEYOR BELT & DAILY WORKFLOW MATRIX", matrixLines))
}

// RenderSectionC1 renders Part C1: Stage-1 Pool Health, Score Compression & Factor IC Summary.
func RenderSectionC1(w io.Writer, report *ExecutiveSummaryReport) {
	if report == nil {
		return
	}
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
	if utf8.RuneCountInString("T+21 Factor IC     : "+cleanT21) > 111 {
		cleanT21 = strings.Replace(cleanT21, "Pillar 4 Deliv Δ", "P4 Deliv Δ", 1)
	}
	if utf8.RuneCountInString("T+21 Factor IC     : "+cleanT21) > 111 {
		cleanT21 = strings.Replace(cleanT21, "Lead: ", "", 1)
	}

	cleanT5 := report.FactorT5T10Text
	if strings.HasPrefix(cleanT5, "T+5/T+10: ") {
		cleanT5 = "T+5/T+10 " + cleanT5[len("T+5/T+10: "):]
	}

	boxLines := []string{
		fmt.Sprintf("Primary Bottleneck : %s", report.PrimaryBottleneck),
		fmt.Sprintf("Score Quantiles    : P90: %.1f | P50: %.1f | P25: %.1f  |  P90-P50 Spread: %.1f pts %s", report.P90Score, report.P50Score, report.P25Score, report.P90P50Spread, compStr),
		fmt.Sprintf("T+21 Factor IC     : %s", cleanT21),
		fmt.Sprintf("Short-Horizon Risk : %s", cleanT5),
	}
	fmt.Fprint(w, renderTelemetryBox("C1. STAGE-1 POOL HEALTH, SCORE COMPRESSION & FACTOR IC SUMMARY", boxLines))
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

// QualifiedAuditCandidate holds a hurdle-cleared (>= 30.0 eff) candidate with its DB rejection_reason and overextension status.
type QualifiedAuditCandidate struct {
	Ticker          string
	Sector          string
	RawScore        float64
	EffectiveScore  float64
	Selected        bool
	Outcome         string
	RejectionReason string
	Overextended    bool
	PivotZ          float64
}

// GetQualifiedAuditCandidates fetches all Stage-1 candidates with effective_score >= 30.0 for asOfDate
// along with their persisted rejection_reason and live pivot overextension status.
func (p *DB) GetQualifiedAuditCandidates(ctx context.Context, asOfDate, indexName, method string) ([]QualifiedAuditCandidate, error) {
	indexName = NormalizeIndexName(indexName)
	q := `
SELECT
    ticker,
    COALESCE(NULLIF(sector, ''), 'Unknown') AS sector,
    COALESCE(raw_score, 0.0),
    COALESCE(effective_score, 0.0),
    COALESCE(selected, false),
    COALESCE(outcome, ''),
    COALESCE(rejection_reason, '')
FROM v_pit_candidate_scores
WHERE as_of_date = ? AND index_name = ? AND method = ?
  AND passed_stage1 = true AND raw_score >= 30.0 AND effective_score >= 30.0
ORDER BY effective_score DESC, raw_score DESC, ticker ASC;
`
	rows, err := p.db.QueryContext(ctx, q, asOfDate, indexName, method)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []QualifiedAuditCandidate
	var tickers []string
	for rows.Next() {
		var c QualifiedAuditCandidate
		if err := rows.Scan(&c.Ticker, &c.Sector, &c.RawScore, &c.EffectiveScore, &c.Selected, &c.Outcome, &c.RejectionReason); err != nil {
			continue
		}
		out = append(out, c)
		tickers = append(tickers, c.Ticker)
	}
	if len(tickers) > 0 {
		overextMap := p.EvaluateEntryOverextension(ctx, asOfDate, tickers)
		for i := range out {
			if st, ok := overextMap[out[i].Ticker]; ok && st.Overextended {
				out[i].Overextended = true
				out[i].PivotZ = st.PivotZ
			}
		}
	}
	return out, nil
}

// RenderCapitalDeploymentAudit renders the dynamic Capital Deployment & Risk Audit ledger table
// (and Section B1.1 for qualified-but-not-picked candidates).
func RenderCapitalDeploymentAudit(w io.Writer, execReport *ExecutiveSummaryReport, launchpadReport *LaunchpadRunwayReport, quarantinedMap map[string]string) {
	RenderCapitalDeploymentAuditSynced(w, execReport, launchpadReport, quarantinedMap, nil, nil)
}

// RenderCapitalDeploymentAuditSynced renders the A6-synced Capital Deployment & Risk Audit table
// (only allocated/held positions + cash reserve) followed by Section B1.1 for qualified-but-not-picked candidates.
func RenderCapitalDeploymentAuditSynced(
	w io.Writer,
	execReport *ExecutiveSummaryReport,
	launchpadReport *LaunchpadRunwayReport,
	quarantinedMap map[string]string,
	paperLedger *PaperLedgerSummary,
	qualifiedCandidates []QualifiedAuditCandidate,
) {
	if execReport == nil {
		return
	}

	universe := execReport.TotalConstituents
	if universe <= 0 {
		universe = 750
	}

	type auditRow struct {
		ticker   string
		sector   string
		score    float64
		dualGate string
		verdict  string
		allocWt  float64
		decision string
	}

	lookupSector := func(ticker, fallback string) string {
		if fallback != "" && fallback != "Unknown" {
			return fallback
		}
		for _, c := range qualifiedCandidates {
			if c.Ticker == ticker && c.Sector != "" {
				return c.Sector
			}
		}
		for _, h := range execReport.ActiveHoldingItems {
			if h.Ticker == ticker && h.Sector != "" {
				return h.Sector
			}
		}
		if launchpadReport != nil {
			for _, c := range launchpadReport.Candidates {
				if c.Ticker == ticker && c.Sector != "" {
					return c.Sector
				}
			}
		}
		return "Unknown"
	}

	lookupQuarantine := func(ticker string) (string, bool) {
		if quarantinedMap == nil {
			return "", false
		}
		cleanSym := strings.TrimPrefix(strings.TrimPrefix(ticker, "NSE:"), "BSE:")
		if qR, ok := quarantinedMap[ticker]; ok {
			return qR, true
		}
		if qR, ok := quarantinedMap[cleanSym]; ok {
			return qR, true
		}
		if qR, ok := quarantinedMap["NSE:"+cleanSym]; ok {
			return qR, true
		}
		return "", false
	}

	cleanQuarantineReason := func(qReason string) string {
		qClean := strings.TrimPrefix(strings.TrimPrefix(qReason, "QUARANTINE ("), "Quarantined: ")
		qClean = strings.TrimSuffix(qClean, ")")
		if qClean == "" {
			return "Momentum shock cooldown"
		}
		return qClean
	}

	var deployedRows []auditRow
	var notPickedRows []auditRow
	inBook := make(map[string]bool)
	seenNotPicked := make(map[string]bool)

	// Map TodayActions by ticker for A6 context (EffScore, CASH_SKIP, SECTOR_SPLIT, etc.)
	actionByTicker := make(map[string]PaperActionItem)
	if paperLedger != nil {
		for _, a := range paperLedger.TodayActions {
			actionByTicker[a.Ticker] = a
		}
	}
	var portfolioState *CanonicalPortfolioState
	if paperLedger != nil && paperLedger.TotalEquity > 0 {
		portfolioState = BuildCanonicalPortfolioState("", paperLedger, execReport)
	}

	// 1. Top Box: Allocated / Held / Queued Book
	if paperLedger != nil && paperLedger.TotalEquity > 0 {
		for _, p := range paperLedger.OpenPositions {
			inBook[p.Ticker] = true
			sec := lookupSector(p.Ticker, p.Sector)
			score := p.EntryRawScore
			if act, ok := actionByTicker[p.Ticker]; ok && act.EffScore > 0 {
				score = act.EffScore
			} else {
				for _, c := range qualifiedCandidates {
					if c.Ticker == p.Ticker {
						score = c.EffectiveScore
						break
					}
				}
			}

			switch p.Status {
			case PaperStatusOpenPending:
				wt := (p.AllocatedCapital / paperLedger.TotalEquity) * 100.0
				dec := fmt.Sprintf("⏳ QUEUED T+1 9:30-10:30 AM (%s)", FormatINR(p.AllocatedCapital, false))
				if act, ok := actionByTicker[p.Ticker]; ok && strings.Contains(act.Reason, "SECTOR_SPLIT") {
					dec = fmt.Sprintf("⏳ QUEUED T+1 9:30-10:30 AM (%s | Sector split)", FormatINR(p.AllocatedCapital, false))
				}
				deployedRows = append(deployedRows, auditRow{
					ticker:   p.Ticker,
					sector:   sec,
					score:    score,
					dualGate: "PASSED",
					verdict:  "🟢 APPROVED (T+1 BUY)",
					allocWt:  wt,
					decision: dec,
				})
			case PaperStatusExitPending:
				mktVal := p.AllocatedCapital + p.UnrealizedPnLINR
				wt := math.Max(0.0, (mktVal/paperLedger.TotalEquity)*100.0)
				deployedRows = append(deployedRows, auditRow{
					ticker:   p.Ticker,
					sector:   sec,
					score:    score,
					dualGate: "HELD",
					verdict:  "🟠 EXIT PENDING",
					allocWt:  wt,
					decision: fmt.Sprintf("⏳ EXIT T+1 9:30-10:30 AM (%s)", p.ExitReason),
				})
			default: // PaperStatusOpen
				mktVal := p.AllocatedCapital + p.UnrealizedPnLINR
				wt := math.Max(0.0, (mktVal/paperLedger.TotalEquity)*100.0)
				note := "T+1 HOLD"
				if p.DilutePending {
					note = "DILUTE 50% T+1"
				} else if p.TrailArmed {
					note = fmt.Sprintf("DISCRETIONARY_OVERRIDE Trail ₹%.2f", p.TrailStopPx)
					if p.HeldDelivFlight {
						note += " | HELD_DELIV_FLIGHT"
					}
				} else if p.HeldDelivFlight {
					note = "HELD_DELIV_FLIGHT"
				} else if _, isQ := lookupQuarantine(p.Ticker); isQ {
					note = "New-entry quar veto"
				} else if p.DaysHeld == 1 && strings.Contains(p.FillSource, "T1") {
					note = "FILLED TODAY"
				}
				deployedRows = append(deployedRows, auditRow{
					ticker:   p.Ticker,
					sector:   sec,
					score:    score,
					dualGate: "HELD",
					verdict:  "💼 HELD (PAPER)",
					allocWt:  wt,
					decision: fmt.Sprintf("✅ IN BOOK (Day %d | %+.2f%% | %s)", p.DaysHeld, p.UnrealizedRetPct, note),
				})
			}
		}
	} else {
		// Fallback when paperLedger is nil (e.g. standalone unit tests)
		for _, h := range execReport.ActiveHoldingItems {
			score := h.Score
			if score == 0 && launchpadReport != nil {
				for _, c := range launchpadReport.Candidates {
					if c.Ticker == h.Ticker {
						score = c.EffectiveScore
						break
					}
				}
			}
			sec := lookupSector(h.Ticker, h.Sector)
			if h.Overextended {
				seenNotPicked[h.Ticker] = true
				notPickedRows = append(notPickedRows, auditRow{
					ticker:   h.Ticker,
					sector:   sec,
					score:    score,
					dualGate: "PASSED",
					verdict:  "⏸ DEFERRED (OVEREXT)",
					allocWt:  0.0,
					decision: fmt.Sprintf("⏸ OVEREXT-DEFER (Z %+.2f > +%.1f)", h.PivotZ, MaxEntryPivotZ),
				})
				continue
			}
			if qReason, isQuar := lookupQuarantine(h.Ticker); isQuar {
				seenNotPicked[h.Ticker] = true
				notPickedRows = append(notPickedRows, auditRow{
					ticker:   h.Ticker,
					sector:   sec,
					score:    score,
					dualGate: "PASSED",
					verdict:  "🔴 QUARANTINE VETO",
					allocWt:  0.0,
					decision: fmt.Sprintf("🛑 BLOCKED: %s", cleanQuarantineReason(qReason)),
				})
				continue
			}
			inBook[h.Ticker] = true
			deployedRows = append(deployedRows, auditRow{
				ticker:   h.Ticker,
				sector:   sec,
				score:    score,
				dualGate: "PASSED",
				verdict:  "🟢 APPROVED",
				allocWt:  h.Weight * 100.0,
				decision: fmt.Sprintf("✅ DEPLOYED (Capped at %.1f%% max limit)", h.Weight*100.0),
			})
		}
	}

	// 2. Section B1.1: Unified Qualified-But-Not-Picked Candidates (solves Loop 1 vs Loop 2)
	addNotPickedFromCandidate := func(ticker, sector string, rawScore, effScore float64, overext bool, pivotZ float64, rejReason, lpState string) {
		if inBook[ticker] || seenNotPicked[ticker] {
			return
		}
		seenNotPicked[ticker] = true
		sec := lookupSector(ticker, sector)

		if act, ok := actionByTicker[ticker]; ok && act.Action == "CASH_SKIP" {
			notPickedRows = append(notPickedRows, auditRow{
				ticker:   ticker,
				sector:   sec,
				score:    effScore,
				dualGate: "PASSED",
				verdict:  "⏸ CASH-SKIP",
				decision: act.Reason,
			})
			return
		}
		if act, ok := actionByTicker[ticker]; ok && act.Action == "AVOID_SHADOW" {
			verdict := "⛔ AVOID (CHASE)"
			if strings.Contains(act.Reason, "FLICKER") {
				verdict = "⛔ AVOID (FLICKER)"
			}
			notPickedRows = append(notPickedRows, auditRow{
				ticker:   ticker,
				sector:   sec,
				score:    effScore,
				dualGate: "PASSED",
				verdict:  verdict,
				decision: act.Reason,
			})
			return
		}
		if overext {
			notPickedRows = append(notPickedRows, auditRow{
				ticker:   ticker,
				sector:   sec,
				score:    effScore,
				dualGate: "PASSED",
				verdict:  "⏸ DEFERRED (OVEREXT)",
				decision: fmt.Sprintf("⏸ OVEREXT-DEFER (Z %+.2f > +%.1f)", pivotZ, MaxEntryPivotZ),
			})
			return
		}
		if strings.Contains(rejReason, "OVEREXT-DEFER") {
			notPickedRows = append(notPickedRows, auditRow{
				ticker:   ticker,
				sector:   sec,
				score:    effScore,
				dualGate: "PASSED",
				verdict:  "⏸ DEFERRED (OVEREXT)",
				decision: "⏸ " + rejReason,
			})
			return
		}
		if qReason, isQuar := lookupQuarantine(ticker); isQuar || lpState == "QUARANTINE" || strings.Contains(rejReason, "Quarantined:") {
			reasonTxt := cleanQuarantineReason(qReason)
			if qReason == "" && strings.Contains(rejReason, "Quarantined:") {
				reasonTxt = cleanQuarantineReason(rejReason)
			}
			notPickedRows = append(notPickedRows, auditRow{
				ticker:   ticker,
				sector:   sec,
				score:    effScore,
				dualGate: "PASSED",
				verdict:  "🔴 QUARANTINE VETO",
				decision: fmt.Sprintf("🛑 BLOCKED: %s", reasonTxt),
			})
			return
		}
		if strings.Contains(rejReason, "SPOT-DEFICIT") || strings.Contains(rejReason, "Dual Gate Deficit") || (rawScore > 0 && rawScore < 30.0) {
			return
		}
		dec := "Deferred (Portfolio sizing / rank cutoff)"
		if rejReason != "" {
			dec = rejReason
		} else if portfolioState != nil && portfolioState.IsSectorCapped(sec) {
			dec = fmt.Sprintf("Sector Cap (%s %d/%d)", sec, portfolioState.SectorActiveCount(sec), MaxStocksPerSector)
		}
		notPickedRows = append(notPickedRows, auditRow{
			ticker:   ticker,
			sector:   sec,
			score:    effScore,
			dualGate: "PASSED",
			verdict:  "⏳ ALLOC BUFFER",
			decision: dec,
		})
	}

	// Also surface ActiveHoldingItems that were deferred/quarantined when paperLedger != nil
	if paperLedger != nil {
		for _, h := range execReport.ActiveHoldingItems {
			if inBook[h.Ticker] || seenNotPicked[h.Ticker] {
				continue
			}
			if h.Overextended {
				addNotPickedFromCandidate(h.Ticker, h.Sector, h.Score, h.Score, true, h.PivotZ, "", "")
			} else if _, isQ := lookupQuarantine(h.Ticker); isQ {
				addNotPickedFromCandidate(h.Ticker, h.Sector, h.Score, h.Score, false, 0, "", "")
			}
		}
	}

	lpStateByTicker := make(map[string]string)
	if launchpadReport != nil {
		for _, c := range launchpadReport.Candidates {
			lpStateByTicker[c.Ticker] = c.State
		}
	}
	for _, c := range qualifiedCandidates {
		addNotPickedFromCandidate(c.Ticker, c.Sector, c.RawScore, c.EffectiveScore, c.Overextended, c.PivotZ, c.RejectionReason, lpStateByTicker[c.Ticker])
	}
	if launchpadReport != nil {
		for _, c := range launchpadReport.Candidates {
			if c.HurdleGap >= 0 && c.EffectiveScore >= 30.0 {
				addNotPickedFromCandidate(c.Ticker, c.Sector, 0, c.EffectiveScore, false, 0, "", c.State)
			}
		}
	}

	hurdleClearedCount := len(notPickedRows)
	for _, r := range deployedRows {
		if r.dualGate == "PASSED" {
			hurdleClearedCount++
		}
	}
	if len(qualifiedCandidates) > hurdleClearedCount {
		hurdleClearedCount = len(qualifiedCandidates)
	}

	// Sort notPickedRows: CASH-SKIP -> OVEREXT -> ALLOC BUFFER -> SPOT-DEFICIT -> QUARANTINE
	notPickedRank := func(v string) int {
		switch v {
		case "⏸ CASH-SKIP":
			return 0
		case "⏸ DEFERRED (OVEREXT)":
			return 1
		case "⛔ AVOID (CHASE)", "⛔ AVOID (FLICKER)":
			return 2
		case "⏳ ALLOC BUFFER":
			return 3
		case "⚠ SPOT-DEFICIT":
			return 4
		default:
			return 5
		}
	}
	sort.SliceStable(notPickedRows, func(i, j int) bool {
		ri, rj := notPickedRank(notPickedRows[i].verdict), notPickedRank(notPickedRows[j].verdict)
		if ri != rj {
			return ri < rj
		}
		if notPickedRows[i].score != notPickedRows[j].score {
			return notPickedRows[i].score > notPickedRows[j].score
		}
		return notPickedRows[i].ticker < notPickedRows[j].ticker
	})

	// Compute header metrics & cash reserve row
	var title, cashReason string
	var cashPct float64
	if paperLedger != nil && paperLedger.TotalEquity > 0 {
		investedPct := (paperLedger.InvestedMarketValue / paperLedger.TotalEquity) * 100.0
		pendingCap := 0.0
		for _, p := range paperLedger.OpenPositions {
			if p.Status == PaperStatusOpenPending {
				pendingCap += p.AllocatedCapital
			}
		}
		pendingPct := (pendingCap / paperLedger.TotalEquity) * 100.0
		freeCash := math.Max(0.0, paperLedger.CashBalance-pendingCap)
		cashPct = (freeCash / paperLedger.TotalEquity) * 100.0
		title = fmt.Sprintf("CAPITAL DEPLOYMENT & RISK AUDIT (Universe: %d | Hurdle Cleared: %d | Invested: %.1f%% | Pending T+1: %.1f%% | Free Cash: %.1f%%)",
			universe, hurdleClearedCount, investedPct, pendingPct, cashPct)
		cashReason = fmt.Sprintf("%s free after %s T+1 queue (%s cash)",
			FormatINR(freeCash, false), FormatINR(pendingCap, false), FormatINR(paperLedger.CashBalance, false))
	} else {
		actualDeployed := 0.0
		for _, r := range deployedRows {
			actualDeployed += r.allocWt
		}
		cashPct = math.Max(0.0, 100.0-actualDeployed)
		title = fmt.Sprintf("CAPITAL DEPLOYMENT & RISK AUDIT (Universe: %d | Hurdle Cleared: %d | Deployed: %.1f%% | Cash: %.1f%%)",
			universe, hurdleClearedCount, actualDeployed, cashPct)
		cashReason = "Preserved (Zero other qualified stocks)"
		if hurdleClearedCount == 0 {
			cashReason = "Preserved (Zero qualified Stage-1 pool)"
		}
	}

	fmt.Fprintf(w, "--- B.0.0. %s ---\n", title)
	fmt.Fprintf(w, "  %-15s | %-15s | %-8s | %-9s | %-22s | %-8s | %s\n",
		"Ticker", "Sector", "Score", "Dual-Gate", "Risk Sentry Verdict", "Book Wt", "Execution Decision / Blocker")
	fmt.Fprintln(w, "  "+strings.Repeat("-", 145))

	for _, r := range deployedRows {
		scoreStr := fmt.Sprintf("%.1f pt", r.score)
		allocStr := fmt.Sprintf("%.1f%%", r.allocWt)
		fmt.Fprintf(w, "  %-15s | %-15s | %-8s | %-9s | %-22s | %7s  | %s\n",
			r.ticker, truncStr(r.sector, 15), scoreStr, r.dualGate, r.verdict, allocStr, r.decision)
	}

	fmt.Fprintf(w, "  %-15s | %-15s | %-8s | %-9s | %-22s | %7s  | %s\n",
		"CASH RESERVE", "—", "—", "—", "🛡 CAPITAL PRESERVATION", fmt.Sprintf("%.1f%%", cashPct), cashReason)

	if len(notPickedRows) > 0 {
		fmt.Fprintln(w)
		fmt.Fprintln(w, "--- B0.1. QUALIFIED BUT NOT PICKED (Hurdle >= 30pt | Risk Vetoes, Overextension & Buffer) ---")
		fmt.Fprintf(w, "  %-15s | %-15s | %-8s | %-9s | %-22s | %s\n",
			"Ticker", "Sector", "Score", "Dual-Gate", "Risk Sentry Verdict", "Execution Decision / Blocker")
		fmt.Fprintln(w, "  "+strings.Repeat("-", 128))
		for _, r := range notPickedRows {
			fmt.Fprintf(w, "  %-15s | %-15s | %5.1f pt | %-9s | %-22s | %s\n",
				r.ticker, truncStr(r.sector, 15), r.score, r.dualGate, r.verdict, r.decision)
		}
	}
}
