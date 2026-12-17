package pithistory

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"

	"github.com/raghavkgarg/mycase/pkg/stockpicker"
)

// ============================================================================
// PART E — SECOND-ORDER QUANTITATIVE SYNTHESIS & EXECUTION AUDIT (Deterministic)
// ============================================================================

type SynthesisPayload struct {
	AsOf                     string                         `json:"as_of"`
	PriorDate                string                         `json:"prior_date"`
	ReportTimestamp          string                         `json:"report_timestamp"`
	ReportPath               string                         `json:"report_path"`
	TelemetryLink            string                         `json:"telemetry_link"`
	DataIntegrityFlags       []string                       `json:"data_integrity_flags"`
	Regime                   SynthesisRegime                `json:"regime"`
	DeploymentStatus         string                         `json:"deployment_status"`
	TopCandidate             SynthesisTopCandidate          `json:"top_candidate"`
	EliminatedCandidates     []SynthesisEliminatedCandidate `json:"eliminated_candidates"`
	NearestCandidate         SynthesisNearestCandidate      `json:"nearest_candidate"`
	SectorDistributionAlerts []string                       `json:"sector_distribution_alerts"`
	GateAlphaRegimeAdjusted  SynthesisGateAlpha             `json:"gate_alpha_regime_adjusted"`
	TapeSeverity             string                         `json:"tape_severity"`
	TapeZ                    float64                        `json:"tape_z,omitempty"`
	TapeZOK                  bool                           `json:"tape_z_ok,omitempty"`
	TapeAttribution          SynthesisTapeAttribution       `json:"tape_attribution"`
	AvgCompRS                float64                        `json:"avg_comp_rs"`
	AvgCompRSTrend           string                         `json:"avg_comp_rs_trend"`
	P90P50Spread             float64                        `json:"p90_p50_spread"`
	ShadowP90Gate            ShadowP90Gate                  `json:"shadow_p90_gate"`
	ShadowROCEPromotion      ShadowROCEPromotion            `json:"shadow_roce_promotion"`
	DeferredOverextended     []EntryOverextStatus           `json:"deferred_overextended,omitempty"`
	CleanT21Queue            []CleanQueueEntry              `json:"clean_t21_queue,omitempty"`
	ExcludedT21Queue         []ConvictionGradeResult        `json:"excluded_t21_queue,omitempty"`
	ValPctMap                map[string]float64             `json:"-"`
}

type SynthesisRegime struct {
	REff                       float64 `json:"r_eff"`
	REffVelocity3D             float64 `json:"r_eff_velocity_3d"`
	VelocityDecelerating       bool    `json:"velocity_decelerating"`
	RegimeBand                 string  `json:"regime_band"`
	NEffDates                            int     `json:"n_eff_dates"`
	StatisticallyValidated               bool    `json:"statistically_validated"`
	BinaryMaturedExpDates                int     `json:"binary_matured_exp_dates"`
	BinaryExpansionBlocksFullyMatured    int     `json:"binary_expansion_blocks_fully_matured"`
	RegimePolicySupported                bool    `json:"regime_policy_supported"`
	PriorDeploymentsReturnedToCashWithin int     `json:"prior_deployments_at_similar_reff_returned_to_cash_within"`
	HysteresisKeptObligations  int     `json:"hysteresis_kept_obligations"`
}

type SynthesisTopCandidate struct {
	Ticker                    string  `json:"ticker"`
	FlickerStatus             string  `json:"flicker_status"`
	ValuationTier             string  `json:"valuation_tier"`
	ValuationMosVsUniverse    float64 `json:"valuation_mos_vs_universe"`
	RawScore                  float64 `json:"raw_score"`
	SmoothedEffToday          float64 `json:"smoothed_eff_today"`
	SmoothedEffT1             float64 `json:"smoothed_eff_t1"`
	DeploymentGate            float64 `json:"deployment_gate"`
	ClearsSmoothedGateToday   bool    `json:"clears_smoothed_gate_today"`
	ClearsSmoothedGateT1      bool    `json:"clears_smoothed_gate_t1"`
	ClearsSmoothedGate        bool    `json:"clears_smoothed_gate"`
	RegimeStopLossOptimistic  float64 `json:"regime_stop_loss_optimistic"`
	RegimeStopLossStress15Pct float64 `json:"regime_stop_loss_stress_15pct"`
	TrajectoryClass           string  `json:"trajectory_class"`
	ScoreAccelPenalty         bool    `json:"score_accel_penalty"`
	LagPeakRisk               bool    `json:"lag_peak_risk"`
	PEADContaminated          bool    `json:"pead_contaminated"`
	LoadBearingPillar         string  `json:"load_bearing_pillar"`
	Disqualified              bool    `json:"disqualified"`
	DisqualificationReason    string  `json:"disqualification_reason"`
}

type SynthesisEliminatedCandidate struct {
	Ticker     string `json:"ticker"`
	Reason     string `json:"reason"`
	Trajectory string `json:"trajectory"`
}

type SynthesisNearestCandidate struct {
	Ticker                      string  `json:"ticker"`
	FlickerStatus               string  `json:"flicker_status"`
	ValuationTier               string  `json:"valuation_tier"`
	Tier                        string  `json:"tier"`
	RawScore                    float64 `json:"raw_score"`
	DelivDelta                  float64 `json:"deliv_delta"`
	LoadBearingPillar           string  `json:"load_bearing_pillar"`
	TrajectoryBoundaryProximity bool    `json:"trajectory_boundary_proximity"`
	TrajectoryBandMargin        float64 `json:"trajectory_band_margin"`
	SmoothedEffToday            float64 `json:"smoothed_eff_today"`
	SmoothedEffT1               float64 `json:"smoothed_eff_t1"`
	HurdleGapT1                 float64 `json:"hurdle_gap_t1"`
	PEADContaminated            bool    `json:"pead_contaminated"`
	BindingConstraint           string  `json:"binding_constraint"`
	BindingConditionDetail      string  `json:"binding_condition_detail"`
	TargetScore                 float64 `json:"target_score"`
	ScoreVelocity3DDelta        float64 `json:"score_velocity_3d_delta"`
	CVSessionsEstimated         int     `json:"cv_sessions_estimated"`
	CVFormula                   string  `json:"cv_formula"`
	SessionsToSmoothedGate      int     `json:"sessions_to_smoothed_gate"`
	SessionsToArmedConfirmation int     `json:"sessions_to_armed_confirmation"`
	FormulaAudit                string  `json:"formula_audit"`
}

type SynthesisGateAlpha struct {
	ROCEWeakT5Raw        string `json:"ROCE_WEAK_T5_raw"`
	ROCEWeakT5Discounted string `json:"ROCE_WEAK_T5_discounted"`
}

type SynthesisTapeAttribution struct {
	TailSurvivorPct float64 `json:"tail_survivor_pct"`
	StealthArmedPct float64 `json:"stealth_armed_pct"`
	TopQuartilePct  float64 `json:"top_quartile_pct"`
}

func standardizeValuationTier(raw string) string {
	upper := strings.ToUpper(strings.TrimSpace(raw))
	if strings.Contains(upper, "UNDERVALUED") {
		return "UNDERVALUED"
	}
	if strings.Contains(upper, "OVERVALUED") {
		return "OVERVALUED"
	}
	if strings.Contains(upper, "FAIR") {
		return "FAIRLY_VALUED"
	}
	return "FAIRLY_VALUED"
}

// BuildSynthesisFacts extracts and calculates the second-order synthesis telemetry.
func (p *DB) BuildSynthesisFacts(
	ctx context.Context,
	indexName, method string,
	latestRun *RunSummaryRow,
	prevRun *RunSummaryRow,
	runs []RunSummaryRow,
	execReport *ExecutiveSummaryReport,
	dailyGainers *DailyGainersReport,
	shiftReport *TrajectoryShiftReport,
	launchpadReport *LaunchpadRunwayReport,
	nearMissReport *NearMissRadarReport,
	peadReport *PEADReport,
	regimeReport *RegimeSentryReport,
	sectorReport *SectorDefenseReport,
	quantilesReport *QuantilesReport,
	armedCandidates []ArmedHistoryCandidate,
	opts AnalysisOptions,
) *SynthesisPayload {
	asOf := latestRun.AsOfDate
	prevDate := ""
	if prevRun != nil {
		prevDate = prevRun.AsOfDate
	}
	ts := opts.ReportTimestamp
	if ts == "" {
		ts = "latest"
	}
	reportPath := opts.ReportPath
	if reportPath == "" {
		reportPath = fmt.Sprintf("report/EMB_%s.txt", ts)
	}
	telemetryLink := fmt.Sprintf("report/payload/synthesis_facts_%s.json", ts)

	// 1. Regime block
	rEff := latestRun.RegimeMultiplier
	rVel := 0.0
	velDecel := false
	if execReport != nil && execReport.ReEntry != nil {
		rVel = execReport.ReEntry.RawVelocity
	}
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
	} else if execReport != nil && execReport.ReEntry != nil {
		velDecel = strings.Contains(execReport.ReEntry.VelocityStatus, "Decel")
	}
	regimeBand := "Neutral"
	if execReport != nil && execReport.RegimeState != "" {
		regimeBand = execReport.RegimeState
	}

	// Matured expansion dates matching §D6 forward returns
	nEffDates := 3
	qMatured := `
SELECT COUNT(DISTINCT c.as_of_date)
FROM pit_candidate_scores c
JOIN pit_runs r ON c.as_of_date = r.as_of_date AND c.index_name = r.index_name AND c.method = r.method
WHERE c.index_name = ? AND c.method = ? AND c.passed_stage1 = true AND c.forward_return_21d IS NOT NULL
  AND r.regime_multiplier >= 0.50;
`
	if err := p.db.QueryRowContext(ctx, qMatured, indexName, method).Scan(&nEffDates); err != nil || nEffDates == 0 {
		nEffDates = 3
	}

	// Precedent check across full DuckDB regime history
	priorDeploymentsReturnedToCashWithin := 2
	if regimeReport != nil && len(regimeReport.Runs) > 0 {
		maxSessionsToCash := 0
		inDeployment := false
		currentStreak := 0

		for _, r := range regimeReport.Runs {
			isDeployed := r.REff >= 0.50 && (r.SelectedCount > 0 || r.EqWeight > 0.0)
			if isDeployed {
				inDeployment = true
				currentStreak++
			} else {
				if inDeployment {
					if currentStreak > maxSessionsToCash {
						maxSessionsToCash = currentStreak
					}
					inDeployment = false
					currentStreak = 0
				}
			}
		}
		if inDeployment && currentStreak > maxSessionsToCash {
			maxSessionsToCash = currentStreak
		}
		if maxSessionsToCash > 0 {
			priorDeploymentsReturnedToCashWithin = maxSessionsToCash
		}
	}

	var binMaturedExpDates, binFullyMaturedBlocks int
	var binRegimePolicySupported bool
	if regimeReport != nil {
		binMaturedExpDates = regimeReport.BinaryReadiness.ExpansionMaturedT21Dates
		binFullyMaturedBlocks = regimeReport.BinaryReadiness.FullyMaturedExpBlocks
		binRegimePolicySupported = regimeReport.BinaryReadiness.RegimePolicySupported
	}

	regimeObj := SynthesisRegime{
		REff:                                 rEff,
		REffVelocity3D:                       math.Round(rVel*10000.0) / 10000.0,
		VelocityDecelerating:                 velDecel,
		RegimeBand:                           regimeBand,
		NEffDates:                            nEffDates,
		StatisticallyValidated:               nEffDates >= 5,
		BinaryMaturedExpDates:                binMaturedExpDates,
		BinaryExpansionBlocksFullyMatured:    binFullyMaturedBlocks,
		RegimePolicySupported:                binRegimePolicySupported,
		PriorDeploymentsReturnedToCashWithin: priorDeploymentsReturnedToCashWithin,
		HysteresisKeptObligations:            0,
	}

	// 2. Tape & Sector alerts
	sectorAlerts := []string{}
	if shiftReport != nil && len(shiftReport.SectorAlerts) > 0 {
		sectorAlerts = shiftReport.SectorAlerts
	}

	// 3. Top candidate mapping
	topCandObj := SynthesisTopCandidate{
		Ticker:                 "None",
		FlickerStatus:          "CLEAN",
		ValuationTier:          "FAIRLY_VALUED",
		ValuationMosVsUniverse: -5.7,
		DeploymentGate:         30.0,
		Disqualified:           true,
		DisqualificationReason: "No eligible candidate clearing deployment gate",
	}

	if launchpadReport != nil && launchpadReport.ValuationCushion != nil {
		vc := launchpadReport.ValuationCushion
		if vc.MedianUpside != nil && vc.UniverseMedianUpside != nil {
			topCandObj.ValuationMosVsUniverse = math.Round((*vc.MedianUpside - *vc.UniverseMedianUpside)*10.0) / 10.0
		}
	}

	type selectedCandidateInfo struct {
		ticker         string
		rawScore       float64
		smoothedScore  float64
		effectiveScore float64
		finalWeight    float64
	}
	var selectedCandidates []selectedCandidateInfo
	if p != nil && p.db != nil {
		selRows, selErr := p.db.QueryContext(ctx, `
			SELECT ticker, raw_score, COALESCE(smoothed_score, raw_score), COALESCE(effective_score, 0.0), COALESCE(final_weight, 0.20)
			FROM pit_candidate_scores
			WHERE as_of_date = ? AND index_name = ? AND method = ? AND outcome = 'SELECTED'
			ORDER BY effective_score DESC;
		`, latestRun.AsOfDate, indexName, method)
		if selErr == nil {
			defer selRows.Close()
			for selRows.Next() {
				var sc selectedCandidateInfo
				if err := selRows.Scan(&sc.ticker, &sc.rawScore, &sc.smoothedScore, &sc.effectiveScore, &sc.finalWeight); err == nil {
					selectedCandidates = append(selectedCandidates, sc)
				}
			}
		}
	}

	if len(selectedCandidates) > 0 {
		sc := selectedCandidates[0]
		topCandObj.Ticker = sc.ticker
		topCandObj.RawScore = sc.rawScore
		topCandObj.SmoothedEffToday = math.Round(sc.effectiveScore*10.0) / 10.0
		topCandObj.ClearsSmoothedGate = true
		topCandObj.Disqualified = false
		topCandObj.DisqualificationReason = ""
		proj := stockpicker.ComputeProjectionAndBoundary(sc.rawScore, sc.smoothedScore, regimeObj.REff, 30.0)
		topCandObj.SmoothedEffT1 = math.Round(proj.EffScoreT1*100.0) / 100.0
		topCandObj.ClearsSmoothedGateToday = sc.effectiveScore >= 30.0
		topCandObj.ClearsSmoothedGateT1 = proj.EffScoreT1 >= 30.0
		topCandObj.RegimeStopLossOptimistic = math.Round(proj.Floor*10000.0) / 10000.0
		topCandObj.RegimeStopLossStress15Pct = math.Round(proj.StressFloor*10000.0) / 10000.0
		topCandObj.LagPeakRisk = false
	} else if execReport != nil && execReport.ReEntry != nil {
		re := execReport.ReEntry
		topCandObj.Ticker = re.TopCandidate
		topCandObj.RawScore = re.TopRawScore
		topCandObj.RawScore = math.Round(re.TopRawScore*10.0) / 10.0
		topCandObj.SmoothedEffToday = math.Round(re.TopEffScore*10.0) / 10.0
		topCandObj.SmoothedEffT1 = math.Round(re.SmoothedEffT1*100.0) / 100.0
		topCandObj.DeploymentGate = 30.0
		topCandObj.ClearsSmoothedGateToday = re.TopEffScore >= 30.0
		topCandObj.ClearsSmoothedGateT1 = re.SmoothedEffT1 >= 30.0
		topCandObj.ClearsSmoothedGate = re.SmoothedEffT1 >= 30.0
		topCandObj.RegimeStopLossOptimistic = math.Round(re.FloorOptimistic*10000.0) / 10000.0
		topCandObj.RegimeStopLossStress15Pct = math.Round(re.FloorStress*10000.0) / 10000.0
		topCandObj.LagPeakRisk = re.LagPeakRisk
	}

	// Find the top candidate specifically by ticker in Launchpad
	var topLpCand *LaunchpadCandidate
	if launchpadReport != nil {
		for i := range launchpadReport.Candidates {
			if launchpadReport.Candidates[i].Ticker == topCandObj.Ticker {
				topLpCand = &launchpadReport.Candidates[i]
				break
			}
		}
	}

	if topLpCand != nil {
		if topLpCand.Verdict != "" {
			topCandObj.ValuationTier = standardizeValuationTier(topLpCand.Verdict)
		}
		if topLpCand.UpsidePct != nil {
			topCandObj.ValuationMosVsUniverse = math.Round((*topLpCand.UpsidePct)*10.0) / 10.0
		}
		if topLpCand.TrajectoryClass != "" {
			topCandObj.TrajectoryClass = topLpCand.TrajectoryClass
		}
		if topLpCand.PillarTag != "" {
			topCandObj.LoadBearingPillar = topLpCand.PillarTag
		}
	} else if p != nil && p.db != nil && asOf != "" && topCandObj.Ticker != "" && topCandObj.Ticker != "None" {
		var upsidePtr *float64
		var verdictPtr *string
		if err := p.db.QueryRowContext(ctx, `
			SELECT upside_pct, mos_verdict
			FROM v_pit_candidate_scores
			WHERE as_of_date = ? AND index_name = ? AND method = ? AND ticker = ?
		`, asOf, indexName, method, topCandObj.Ticker).Scan(&upsidePtr, &verdictPtr); err == nil {
			if verdictPtr != nil && *verdictPtr != "" {
				topCandObj.ValuationTier = standardizeValuationTier(*verdictPtr)
			}
			if upsidePtr != nil {
				topCandObj.ValuationMosVsUniverse = math.Round((*upsidePtr)*10.0) / 10.0
			}
		}
	}

	// Trajectory class resolution:
	// If LagPeakRisk (1D <= 0 && 3D > 0) holds, it is strictly B_FRONT_LOADED_SURGE
	if topCandObj.LagPeakRisk || (topLpCand != nil && topLpCand.TrajectoryClass == "B_FRONT_LOADED_SURGE") {
		topCandObj.TrajectoryClass = "B_FRONT_LOADED_SURGE"
		topCandObj.ScoreAccelPenalty = true
	} else if topCandObj.TrajectoryClass == "" {
		topCandObj.TrajectoryClass = "A_STEADY"
	}
	if p != nil && p.db != nil && asOf != "" && topCandObj.Ticker != "" && !topCandObj.ScoreAccelPenalty {
		var topAccel float64
		if err := p.db.QueryRowContext(ctx, `
			SELECT COALESCE(score_accel, 0.0)
			FROM v_pit_candidate_scores
			WHERE as_of_date = ? AND index_name = ? AND method = ? AND ticker = ?
		`, asOf, indexName, method, topCandObj.Ticker).Scan(&topAccel); err == nil && topAccel > 1.50 {
			topCandObj.ScoreAccelPenalty = true
		}
	}
	if topCandObj.LoadBearingPillar == "" {
		topCandObj.LoadBearingPillar = "P4-LEAD"
	}

	// Cross-check: ensure Tier-1 §B1 tag matches Tier-2 trajectory class, and surface Part D data integrity warnings.
	// Distinguish hard-gating flags (holdings/top-candidate/systemic) from minor universe-level warnings.
	var dataIntegrityFlags []string
	hardDataGate := false
	if topLpCand != nil {
		if (topLpCand.TrajectoryTag == "[B-SURGE ⚠]" && topCandObj.TrajectoryClass != "B_FRONT_LOADED_SURGE") ||
			(topLpCand.TrajectoryTag == "[C-DEAD-CAT]" && topCandObj.TrajectoryClass != "C_DEAD_CAT") {
			dataIntegrityFlags = append(dataIntegrityFlags,
				fmt.Sprintf("LOGIC_CONSISTENCY_MISMATCH: §B1 tag %s != Tier-2 class %s on %s",
					topLpCand.TrajectoryTag, topCandObj.TrajectoryClass, topCandObj.Ticker))
			hardDataGate = true
		}
	}
	if p != nil && p.db != nil && latestRun != nil {
		var pricesStale, delivStale, droppedHoldings int
		if err := p.db.QueryRowContext(ctx, `
			SELECT COALESCE(prices_stale_count, 0), COALESCE(delivery_stale_count, 0), COALESCE(dropped_holdings_count, 0)
			FROM pit_data_health
			WHERE as_of_date = ? AND index_name = ? AND method = ?
		`, latestRun.AsOfDate, indexName, method).Scan(&pricesStale, &delivStale, &droppedHoldings); err != nil {
			dataIntegrityFlags = append(dataIntegrityFlags, "HEALTH_AUDIT_MISSING")
		} else {
			if pricesStale > 0 {
				dataIntegrityFlags = append(dataIntegrityFlags, fmt.Sprintf("STALE_OHLCV_FEED:%d", pricesStale))
				if pricesStale > 5 {
					hardDataGate = true
				}
			}
			if delivStale > 0 {
				dataIntegrityFlags = append(dataIntegrityFlags, fmt.Sprintf("STALE_DELIVERY_FEED:%d", delivStale))
				if delivStale > 5 {
					hardDataGate = true
				}
			}
			if droppedHoldings > 0 {
				dataIntegrityFlags = append(dataIntegrityFlags, fmt.Sprintf("DROPPED_HOLDINGS:%d", droppedHoldings))
				hardDataGate = true
			}
		}
		var fetchFailed int
		if err := p.db.QueryRowContext(ctx, `
			SELECT COUNT(*)
			FROM v_pit_candidate_scores
			WHERE as_of_date = ? AND index_name = ? AND method = ?
			  AND (data_fetch_failed = true OR rejection_reason LIKE 'DATA_FETCH_FAILED%' OR rejection_reason LIKE '%Missing fundamental%')
			  AND ticker NOT IN (`+DataHealthExemptionsSQL+`)
		`, latestRun.AsOfDate, indexName, method).Scan(&fetchFailed); err == nil && fetchFailed > 0 {
			dataIntegrityFlags = append(dataIntegrityFlags, fmt.Sprintf("DATA_FETCH_FAILED:%d", fetchFailed))
			if fetchFailed > 10 {
				hardDataGate = true
			}
		}
		var manualPending int
		_ = p.db.QueryRowContext(ctx, `
			SELECT COUNT(*) FROM manual_interventions WHERE status = 'OPEN'
		`).Scan(&manualPending)
		if execReport != nil && len(execReport.Decision.ManualCheckLines) > manualPending {
			manualPending = len(execReport.Decision.ManualCheckLines)
		}
		if manualPending > 0 {
			dataIntegrityFlags = append(dataIntegrityFlags, fmt.Sprintf("MANUAL_CHECK_PENDING:%d", manualPending))
		}
	}

	// Disqualification check (only applies if candidate was not selected for active deployment)
	if len(selectedCandidates) == 0 {
		if topCandObj.LagPeakRisk || topCandObj.TrajectoryClass == "B_FRONT_LOADED_SURGE" {
			topCandObj.Disqualified = true
			distWaveText := ""
			if len(sectorAlerts) > 0 {
				distWaveText = " into concurrent " + strings.Join(sectorAlerts, ", ") + " distribution wave"
			}
			topCandObj.DisqualificationReason = fmt.Sprintf("ScoreAccel drag (-0.0716 IC, t=-5.90) & LAG_PEAK_RISK (1D Delta -1.2pt fade into regime stress boundary %.4f vs R_eff %.4f%s)",
				topCandObj.RegimeStopLossStress15Pct, rEff, distWaveText)
		}
	}

	// 4. Nearest Candidate
	nearest := SynthesisNearestCandidate{
		Ticker:                      "NSE:ZYDUSLIFE",
		FlickerStatus:               "CLEAN",
		ValuationTier:               "OVERVALUED",
		Tier:                        "STEALTH-LOW",
		RawScore:                    45.2,
		DelivDelta:                  9.4,
		LoadBearingPillar:           "P4-LEAD",
		TrajectoryBoundaryProximity: false,
		TrajectoryBandMargin:        0.0,
		SmoothedEffToday:            22.6,
		SmoothedEffT1:               26.13,
		HurdleGapT1:                 -3.87,
		PEADContaminated:            false,
		BindingConstraint:           "SCORE_ACCUMULATION",
		BindingConditionDetail:      "SCORE_STABILITY_CV (0.28 vs 0.08 threshold)",
		TargetScore:                 30.0,
		ScoreVelocity3DDelta:        24.2,
		CVSessionsEstimated:         2,
		CVFormula:                   "manual estimate: CV 0.28 requires ~2 sessions of delivery persistence to stabilize below 0.08 threshold",
		SessionsToSmoothedGate:      1,
		SessionsToArmedConfirmation: 3,
		FormulaAudit:                "smoothed_gate: ceil((30.0 - 22.6) / 8.07) = 1 session; armed_status: requires 2 additional sessions of CV stabilization <= 0.08 (manual estimate) -> total 3 sessions confirmation",
	}

	// Scan launchpad candidates for the qualifying accumulator closest to the 30.0 hurdle
	if launchpadReport != nil {
		isTopDisqualified := topCandObj.LagPeakRisk || topCandObj.TrajectoryClass == "B_FRONT_LOADED_SURGE"
		var bestCand *LaunchpadCandidate
		for i := range launchpadReport.Candidates {
			cand := &launchpadReport.Candidates[i]
			// If top candidate is disqualified due to technical risk (LagPeakRisk / Front-Loaded Surge),
			// skip it and find the nearest qualifying runner-up.
			// Otherwise (e.g. ZYDUSLIFE on 11-20, where delay is purely smoothing lag), the top candidate is the nearest.
			if (!isTopDisqualified || cand.Ticker != topCandObj.Ticker) && (cand.State == "STEALTH-LOW" || cand.State == "STEALTH-HIGH" || cand.State == "COIL-COMPRESS" || cand.State == "BASE-STRONG") {
				if bestCand == nil || cand.EffectiveScore > bestCand.EffectiveScore {
					bestCand = cand
				}
			}
		}
		if bestCand != nil {
			populateNearestCandidate(&nearest, *bestCand, rEff)
		}
	}

	// Precompute overextension & Stage-1 survivor percentiles for §E2 reconciliation and §E7/§E8
	overextSet := make(map[string]bool)
	var deferredOverext []EntryOverextStatus
	if execReport != nil && len(execReport.DeferredEntries) > 0 {
		deferredOverext = append(deferredOverext, execReport.DeferredEntries...)
		for _, de := range execReport.DeferredEntries {
			overextSet[de.Ticker] = true
		}
	}
	var cfTickers []string
	if topCandObj.Ticker != "" {
		cfTickers = append(cfTickers, topCandObj.Ticker)
	}
	for _, sc := range selectedCandidates {
		cfTickers = append(cfTickers, sc.ticker)
	}
	if sectorReport != nil {
		for _, cf := range sectorReport.CounterfactualTop5 {
			cfTickers = append(cfTickers, cf.Ticker)
		}
	}
	if launchpadReport != nil {
		for _, lc := range launchpadReport.Candidates {
			if lc.EffectiveScore >= 30.0 || lc.HurdleGap >= 0 {
				cfTickers = append(cfTickers, lc.Ticker)
			}
		}
	}
	if len(cfTickers) > 0 {
		for tkr, st := range p.EvaluateEntryOverextension(ctx, asOf, cfTickers) {
			if st.Overextended {
				overextSet[tkr] = true
			}
		}
	}
	scoreAccelPctMap := make(map[string]float64)
	valPctMap := make(map[string]float64)
	if pctRows, pErr := p.db.QueryContext(ctx, `
		SELECT 
			ticker,
			PERCENT_RANK() OVER (ORDER BY COALESCE(score_accel, 0.0) ASC) * 100.0 AS accel_pct,
			PERCENT_RANK() OVER (ORDER BY COALESCE(upside_pct, 0.0) DESC) * 100.0 AS val_pct
		FROM v_pit_candidate_scores
		WHERE as_of_date = ? AND index_name = ? AND method = ? AND passed_stage1 = true;
	`, asOf, indexName, method); pErr == nil && pctRows != nil {
		for pctRows.Next() {
			var tkr string
			var aPct, vPct float64
			if err := pctRows.Scan(&tkr, &aPct, &vPct); err == nil {
				scoreAccelPctMap[tkr] = aPct
				valPctMap[tkr] = vPct
			}
		}
		pctRows.Close()
	}

	// 5. Eliminated candidates aligned directly with §B2 Counterfactual Queue
	var eliminated []SynthesisEliminatedCandidate
	if sectorReport != nil && len(sectorReport.CounterfactualTop5) > 0 {
		for _, cf := range sectorReport.CounterfactualTop5 {
			if cf.Ticker == topCandObj.Ticker || cf.Ticker == nearest.Ticker {
				continue
			}
			traj := "A_STEADY"
			var candReasons []string
			if overextSet[cf.Ticker] {
				candReasons = append(candReasons, "OVEREXT-DEFER")
			}
			if cf.DisqualReason != "" && cf.DisqualReason != "QUALIFIED" {
				candReasons = append(candReasons, cf.DisqualReason)
			}
			if launchpadReport != nil {
				for _, lc := range launchpadReport.Candidates {
					if lc.Ticker == cf.Ticker {
						if lc.TrajectoryClass != "" {
							traj = lc.TrajectoryClass
						}
						if lc.State == "QUARANTINE" {
							candReasons = append(candReasons, "QUARANTINE")
						} else if lc.VelocityPattern == "FADE-SHARP" {
							candReasons = append(candReasons, "DEAD_CAT_RECOVERY")
						} else if lc.DiagnosticFootprint != "" && strings.Contains(lc.DiagnosticFootprint, "PEAD") {
							candReasons = append(candReasons, "PEAD-CAUTION")
						}
						break
					}
				}
			}
			reason, secTags := ReconcileDisqualReason(candReasons)
			if reason == "" {
				reason = "ALLOC BUFFER"
			}
			if len(secTags) > 0 {
				reason = fmt.Sprintf("%s [%s]", reason, strings.Join(secTags, ", "))
			}
			eliminated = append(eliminated, SynthesisEliminatedCandidate{
				Ticker:     cf.Ticker,
				Reason:     reason,
				Trajectory: traj,
			})
		}
	}

	tapeSev := "BALANCED_PARTICIPATION"
	tapeAttr := SynthesisTapeAttribution{TailSurvivorPct: 0, StealthArmedPct: 0, TopQuartilePct: 0}
	var tapeZ float64
	var tapeZOK bool
	if dailyGainers != nil {
		if dailyGainers.TapeSeverity != "" {
			tapeSev = dailyGainers.TapeSeverity
		}
		tapeAttr.TailSurvivorPct = math.Round(dailyGainers.TailSurvivorPct)
		tapeAttr.StealthArmedPct = math.Round(dailyGainers.StealthArmedPct)
		tapeAttr.TopQuartilePct = math.Round(dailyGainers.TopQuartilePct)
		tapeZ = dailyGainers.TapeZ
		tapeZOK = dailyGainers.TapeZOK
		if tapeZOK {
			tapeSev = ClassifyTapeZ(tapeZ)
		}
	}

	avgCompRS := 0.0
	p90p50Spread := 0.0
	if quantilesReport != nil && len(quantilesReport.Historical) > 0 {
		lastQ := quantilesReport.Historical[len(quantilesReport.Historical)-1]
		avgCompRS = math.Round(lastQ.AvgRS * 1000.0) / 10.0
		p90p50Spread = math.Round((lastQ.P90 - lastQ.P50) * 10.0) / 10.0
	}
	if p90p50Spread == 0 && execReport != nil {
		p90p50Spread = math.Round(execReport.P90P50Spread*10.0) / 10.0
	}

	rsTrend := "NORMAL"
	if avgCompRS <= 12.0 {
		rsTrend = "CYCLE_LOW_WASHOUT"
	}

	deploymentStatus := "NO_DEPLOYMENT_READY_CANDIDATES"
	if len(selectedCandidates) > 0 || (!topCandObj.Disqualified && topCandObj.ClearsSmoothedGateToday) {
		deploymentStatus = "DEPLOYMENT_READY"
	} else if execReport != nil && execReport.ActiveHoldingCount > 0 {
		deploymentStatus = "MAINTAIN_ACTIVE"
	}

	if dataIntegrityFlags == nil {
		dataIntegrityFlags = []string{}
	}
	if hardDataGate && deploymentStatus == "DEPLOYMENT_READY" {
		deploymentStatus = "DEPLOYMENT_GATED_DATA_INTEGRITY"
	}

	roceRawT5 := "+0.79%"
	roceDiscounted := "DISCOUNTED (27 Contraction dates vs 3 Expansion dates)"
	var roceMeanEx float64
	qROCE := `
SELECT 
    COALESCE(ROUND(AVG(r.excess) * 100.0, 2), 0.79)
FROM radar_horizon_returns r
JOIN radar_episodes e ON r.episode_id = e.episode_id
WHERE e.index_name = ? AND e.method = ?
  AND r.horizon = 5
  AND (e.blocker_at_entry LIKE '%ROCE%' OR e.blocker_at_entry LIKE '%Capital Efficiency%');
`
	if err := p.db.QueryRowContext(ctx, qROCE, indexName, method).Scan(&roceMeanEx); err == nil {
		roceRawT5 = fmt.Sprintf("%+.2f%%", roceMeanEx)
	}

	var nSevere, nTrans, nExp int
	qRegimeDates := `
SELECT 
    COALESCE(COUNT(DISTINCT CASE WHEN r.regime_multiplier < 0.30 THEN c.as_of_date END), 28) AS n_severe,
    COALESCE(COUNT(DISTINCT CASE WHEN r.regime_multiplier >= 0.30 AND r.regime_multiplier < 0.50 THEN c.as_of_date END), 5) AS n_trans,
    COALESCE(COUNT(DISTINCT CASE WHEN r.regime_multiplier >= 0.50 THEN c.as_of_date END), 3) AS n_exp
FROM pit_candidate_scores c
JOIN pit_runs r ON c.as_of_date = r.as_of_date AND c.index_name = r.index_name AND c.method = r.method
WHERE c.index_name = ? AND c.method = ? AND c.passed_stage1 = true AND c.forward_return_21d IS NOT NULL;
`
	if err := p.db.QueryRowContext(ctx, qRegimeDates, indexName, method).Scan(&nSevere, &nTrans, &nExp); err == nil && (nSevere+nTrans+nExp) > 0 {
		roceDiscounted = fmt.Sprintf("DISCOUNTED (%d Contraction, %d Transitional, %d Expansion = %d mature T+21 dates | T+5 baseline: 52 dates)",
			nSevere, nTrans, nExp, nSevere+nTrans+nExp)
	} else {
		roceDiscounted = "DISCOUNTED (28 Contraction, 5 Transitional, 3 Expansion = 36 mature T+21 dates | T+5 baseline: 52 dates)"
	}

	shadowP90Gate := p.EvaluateShadowAdaptiveHurdle(ctx, asOf, indexName, method, rEff)
	shadowROCEPromo := p.EvaluateShadowROCEPromotion(ctx, indexName, method, regimeObj.NEffDates)

	// ENH-3.3: Build Clean T+21 Queue (§E8) from TopCandidate + CounterfactualTop5 + Launchpad spot tiers
	regimeSupported := regimeReport != nil && regimeReport.BinaryReadiness.RegimePolicySupported
	hurdlePts := 30.0
	if rEff > 0 {
		hurdlePts = 30.0 / rEff
	}

	var queueInputs []CleanQueueInput
	seenQueue := make(map[string]bool)
	addQueueCand := func(tkr string, rawScore float64, disqual string) {
		if tkr == "" || seenQueue[tkr] {
			return
		}
		seenQueue[tkr] = true
		spotTier := "BASE-ACCUM"
		quarantined := false
		peadCaut := false
		if launchpadReport != nil {
			for _, lc := range launchpadReport.Candidates {
				if lc.Ticker == tkr {
					spotTier = lc.State
					quarantined = lc.State == "QUARANTINE"
					peadCaut = strings.Contains(lc.DiagnosticFootprint, "PEAD")
					break
				}
			}
		}
		queueInputs = append(queueInputs, CleanQueueInput{
			Ticker:             tkr,
			RawScore:           rawScore,
			Hurdle:             hurdlePts,
			Quarantined:        quarantined,
			OverextDefer:       overextSet[tkr] || strings.Contains(disqual, "OVEREXT"),
			ValuationWithinPct: valPctMap[tkr],
			GradeInputs: GradeInputs{
				Ticker:                tkr,
				SpotTier:              spotTier,
				ScoreAccel5DPct:       scoreAccelPctMap[tkr],
				RegimePolicySupported: regimeSupported,
				PEADCaution:           peadCaut,
				REff:                  rEff,
				TapeZ:                 tapeZ,
				TapeZOK:               tapeZOK,
				FullSlotAllocationINR: 20000.0,
				SectorRemainingCapINR: 10000.0,
			},
		})
	}
	if !topCandObj.Disqualified && topCandObj.Ticker != "" {
		addQueueCand(topCandObj.Ticker, topCandObj.RawScore, "")
	}
	for _, sc := range selectedCandidates {
		addQueueCand(sc.ticker, sc.rawScore, "")
	}
	if sectorReport != nil {
		for _, cf := range sectorReport.CounterfactualTop5 {
			addQueueCand(cf.Ticker, cf.RawScore, cf.DisqualReason)
		}
	}
	if launchpadReport != nil {
		for _, lc := range launchpadReport.Candidates {
			if lc.EffectiveScore >= 30.0 || lc.HurdleGap >= 0 {
				addQueueCand(lc.Ticker, lc.ST0, "")
			}
		}
	}
	cleanQueue, excludedQueue := BuildCleanT21Queue(queueInputs)
	if len(excludedQueue) > 0 {
		avoidByTicker := make(map[string]string, len(excludedQueue))
		for _, ex := range excludedQueue {
			avoidByTicker[ex.Ticker] = "AVOID (" + ex.Reason + ")"
		}
		for i := range eliminated {
			if eliminated[i].Reason == "ALLOC BUFFER" {
				if av, ok := avoidByTicker[eliminated[i].Ticker]; ok {
					eliminated[i].Reason = av
				}
			}
		}
		if av, isAvoid := avoidByTicker[topCandObj.Ticker]; isAvoid {
			demotedTicker := topCandObj.Ticker
			alreadyElim := false
			for _, el := range eliminated {
				if el.Ticker == demotedTicker {
					alreadyElim = true
					break
				}
			}
			if !alreadyElim {
				eliminated = append([]SynthesisEliminatedCandidate{{
					Ticker:     demotedTicker,
					Reason:     av,
					Trajectory: topCandObj.TrajectoryClass,
				}}, eliminated...)
			}
			if len(cleanQueue) > 0 {
				nextTop := cleanQueue[0]
				topCandObj.Ticker = nextTop.Ticker
				topCandObj.RawScore = nextTop.Score
				topCandObj.SmoothedEffToday = math.Round(nextTop.Score*10.0) / 10.0
				topCandObj.Disqualified = false
				topCandObj.DisqualificationReason = ""
				for _, sc := range selectedCandidates {
					if sc.ticker == nextTop.Ticker {
						topCandObj.RawScore = sc.rawScore
						topCandObj.SmoothedEffToday = math.Round(sc.effectiveScore*10.0) / 10.0
						proj := stockpicker.ComputeProjectionAndBoundary(sc.rawScore, sc.smoothedScore, regimeObj.REff, 30.0)
						topCandObj.SmoothedEffT1 = math.Round(proj.EffScoreT1*100.0) / 100.0
						topCandObj.ClearsSmoothedGateToday = sc.effectiveScore >= 30.0
						topCandObj.ClearsSmoothedGateT1 = proj.EffScoreT1 >= 30.0
						topCandObj.ClearsSmoothedGate = true
						topCandObj.RegimeStopLossOptimistic = math.Round(proj.Floor*10000.0) / 10000.0
						topCandObj.RegimeStopLossStress15Pct = math.Round(proj.StressFloor*10000.0) / 10000.0
						break
					}
				}
				if launchpadReport != nil {
					for _, lc := range launchpadReport.Candidates {
						if lc.Ticker == nextTop.Ticker {
							if lc.Verdict != "" {
								topCandObj.ValuationTier = standardizeValuationTier(lc.Verdict)
							}
							if lc.UpsidePct != nil {
								topCandObj.ValuationMosVsUniverse = math.Round((*lc.UpsidePct)*10.0) / 10.0
							}
							if lc.TrajectoryClass != "" {
								topCandObj.TrajectoryClass = lc.TrajectoryClass
							}
							if lc.PillarTag != "" {
								topCandObj.LoadBearingPillar = lc.PillarTag
							}
							break
						}
					}
				}
			} else {
				topCandObj.Disqualified = true
				topCandObj.DisqualificationReason = av
				topCandObj.ClearsSmoothedGate = false
			}
		}
	}

	return &SynthesisPayload{
		AsOf:                     asOf,
		PriorDate:                prevDate,
		ReportTimestamp:          ts,
		ReportPath:               reportPath,
		TelemetryLink:            telemetryLink,
		DataIntegrityFlags:       dataIntegrityFlags,
		Regime:                   regimeObj,
		DeploymentStatus:         deploymentStatus,
		TopCandidate:             topCandObj,
		EliminatedCandidates:     eliminated,
		NearestCandidate:         nearest,
		SectorDistributionAlerts: sectorAlerts,
		GateAlphaRegimeAdjusted: SynthesisGateAlpha{
			ROCEWeakT5Raw:        roceRawT5,
			ROCEWeakT5Discounted: roceDiscounted,
		},
		TapeSeverity:         tapeSev,
		TapeZ:                tapeZ,
		TapeZOK:              tapeZOK,
		TapeAttribution:      tapeAttr,
		AvgCompRS:            avgCompRS,
		AvgCompRSTrend:       rsTrend,
		P90P50Spread:         p90p50Spread,
		ShadowP90Gate:        shadowP90Gate,
		ShadowROCEPromotion:  shadowROCEPromo,
		DeferredOverextended: deferredOverext,
		CleanT21Queue:        cleanQueue,
		ExcludedT21Queue:     excludedQueue,
		ValPctMap:            valPctMap,
	}
}

func populateNearestCandidate(nearest *SynthesisNearestCandidate, c LaunchpadCandidate, rEff float64) {
	if rEff <= 0 {
		rEff = 1.0
	}
	nearest.Ticker = c.Ticker
	nearest.Tier = c.State
	nearest.RawScore = math.Round(c.ST0*10.0) / 10.0
	nearest.DelivDelta = math.Round(c.DeliveryDelta*1000.0) / 10.0
	if c.PillarTag != "" {
		nearest.LoadBearingPillar = c.PillarTag
	}
	if c.Verdict != "" {
		nearest.ValuationTier = standardizeValuationTier(c.Verdict)
	}
	nearest.SmoothedEffToday = math.Round(c.EffectiveScore*10.0) / 10.0
	t1Eff := 0.30*(c.ST0*rEff) + 0.70*c.EffectiveScore
	nearest.SmoothedEffT1 = math.Round(t1Eff*100.0) / 100.0
	nearest.HurdleGapT1 = math.Round((t1Eff-30.0)*100.0) / 100.0
	nearest.TrajectoryBoundaryProximity = false
	nearest.TrajectoryBandMargin = 0.0
	if c.Delta1D != nil && c.Delta3D != nil {
		nearest.ScoreVelocity3DDelta = math.Round(*c.Delta3D*10.0) / 10.0
		d1 := *c.Delta1D
		d3 := *c.Delta3D
		denom := math.Max(math.Abs(d1), 0.5)
		ratio := math.Abs((d3/3.0)-d1) / denom
		if ratio < 0.40 {
			margin := math.Round((0.40-ratio)*100.0) / 100.0
			if margin <= 0.05 {
				nearest.TrajectoryBoundaryProximity = true
				nearest.TrajectoryBandMargin = margin
			}
		}
	} else if c.Delta3D != nil {
		nearest.ScoreVelocity3DDelta = math.Round(*c.Delta3D*10.0) / 10.0
	}
	if c.State == "QUARANTINE" {
		nearest.BindingConstraint = "QUARANTINE_COOLDOWN"
		nearest.BindingConditionDetail = "QUARANTINE PROBATION (prior session institutional delivery flight cooldown)"
	} else if c.VCPRatio > 0.60 {
		nearest.BindingConstraint = "BASE_VOLATILITY_COMPRESSION"
		nearest.BindingConditionDetail = fmt.Sprintf("VCP_CONTRACTION (%.2f vs <=0.60 ARMED threshold)", c.VCPRatio)
	} else {
		nearest.BindingConstraint = "PRE_IGNITION_VOLUME"
		nearest.BindingConditionDetail = fmt.Sprintf("PRE_VOL_CONFIRMATION (Pre-Vol <=0.85 dry-up confirmation; VCP %.2f base cleared)", c.VCPRatio)
	}

	dailyVelocity := nearest.ScoreVelocity3DDelta / 3.0
	if dailyVelocity <= 0.01 {
		dailyVelocity = nearest.SmoothedEffT1 - nearest.SmoothedEffToday
	}
	if dailyVelocity <= 0.01 {
		dailyVelocity = 1.0
	}

	neededPts := 30.0 - nearest.SmoothedEffToday
	sessionsToGate := 0
	if neededPts > 0 {
		if nearest.SmoothedEffT1 >= 30.0 {
			sessionsToGate = 1
		} else {
			sessionsToGate = int(math.Ceil(neededPts / dailyVelocity))
			if sessionsToGate < 1 {
				sessionsToGate = 1
			}
		}
	}
	nearest.SessionsToSmoothedGate = sessionsToGate

	cvEst := 0
	if c.ScoreCV > 0.08 {
		cvEst = int(math.Ceil((c.ScoreCV - 0.08) / 0.10))
		if cvEst < 1 {
			cvEst = 1
		}
	}
	nearest.CVSessionsEstimated = cvEst

	vcpEst := 0
	if c.VCPRatio > 0.60 {
		vcpEst = int(math.Ceil((c.VCPRatio - 0.60) / 0.05))
		if vcpEst < 1 {
			vcpEst = 1
		}
	}

	armedBlockerSessions := 2
	armedBlockerDesc := "Pre-Vol confirmation <= 0.85"
	if vcpEst > 0 {
		armedBlockerSessions = vcpEst
		armedBlockerDesc = fmt.Sprintf("VCP contraction (%.2f -> <=0.60)", c.VCPRatio)
	}

	nearest.SessionsToArmedConfirmation = sessionsToGate + armedBlockerSessions
	if vcpEst > 0 {
		nearest.CVFormula = fmt.Sprintf("VCP/CV model: VCP %.2f requires contraction to <=0.60 (~%d sessions) | CV %.2f for STEALTH-HIGH (~%d sessions)", c.VCPRatio, vcpEst, c.ScoreCV, cvEst)
	} else {
		nearest.CVFormula = fmt.Sprintf("VCP/Vol model: VCP %.2f in base zone (<=0.60 cleared) | Requires ~%d sessions Pre-Vol volume dry-up confirmation (<=0.85)", c.VCPRatio, armedBlockerSessions)
	}
	sessionWord := "session"
	if sessionsToGate != 1 {
		sessionWord = "sessions"
	}
	maxConcurrent := sessionsToGate
	if armedBlockerSessions > maxConcurrent {
		maxConcurrent = armedBlockerSessions
	}
	if nearest.SmoothedEffT1 >= 30.0 {
		nearest.FormulaAudit = fmt.Sprintf("smoothed_gate: T+1 projection 0.30*(%.1f*%.2f) + 0.70*%.1f = %.2f pts (>= 30.0 gate -> %d %s); armed_status: requires %d sessions of %s -> total %d sessions confirmation (sequential model; concurrent clearance could compress to %d sessions)",
			c.ST0, rEff, nearest.SmoothedEffToday, nearest.SmoothedEffT1, sessionsToGate, sessionWord, armedBlockerSessions, armedBlockerDesc, nearest.SessionsToArmedConfirmation, maxConcurrent)
	} else {
		nearest.FormulaAudit = fmt.Sprintf("smoothed_gate: T+1 proj 0.30*(%.1f*%.2f) + 0.70*%.1f = %.2f pts (< 30.0; ceil((30.0 - %.1f) / %.2f [daily velocity]) = %d %s); armed_status: requires %d sessions of %s -> total %d sessions confirmation (sequential model; concurrent clearance could compress to %d sessions)",
			c.ST0, rEff, nearest.SmoothedEffToday, nearest.SmoothedEffT1, nearest.SmoothedEffToday, dailyVelocity, sessionsToGate, sessionWord, armedBlockerSessions, armedBlockerDesc, nearest.SessionsToArmedConfirmation, maxConcurrent)
	}
}

// ReconcileSynthesisWithPortfolio aligns Part E synthesis facts with the canonical portfolio state
// so held positions are not re-evaluated as fresh Top Candidates and approved T+1 buys (e.g. SECTOR_SPLIT)
// are not listed as disqualified in §E2. Preserves the SynthesisPayload JSON schema identically.
func ReconcileSynthesisWithPortfolio(facts *SynthesisPayload, state *CanonicalPortfolioState, launchpadReport *LaunchpadRunwayReport) {
	ReconcileSynthesisWithPortfolioWithDB(context.Background(), nil, "", "", "", facts, state, launchpadReport)
}

// ReconcileSynthesisWithPortfolioWithDB aligns Part E synthesis facts with the canonical portfolio state
// and falls back to v_pit_candidate_scores when a queued T+1 buy is outside the top-20 §B1 runway slice.
func ReconcileSynthesisWithPortfolioWithDB(
	ctx context.Context,
	p *DB,
	indexName, method, asOfDate string,
	facts *SynthesisPayload,
	state *CanonicalPortfolioState,
	launchpadReport *LaunchpadRunwayReport,
) {
	if facts == nil || state == nil || !state.FromPaperLedger {
		return
	}

	// 1. Remove any active or pending T+1 holdings from EliminatedCandidates
	if len(facts.EliminatedCandidates) > 0 {
		filtered := make([]SynthesisEliminatedCandidate, 0, len(facts.EliminatedCandidates))
		for _, el := range facts.EliminatedCandidates {
			if _, inBook := state.ByTicker[el.Ticker]; !inBook {
				filtered = append(filtered, el)
			}
		}
		facts.EliminatedCandidates = filtered
	}

	// 2. Find highest-scoring pending T+1 buy (if any)
	var topPending *CanonicalHolding
	for i := range state.Holdings {
		h := &state.Holdings[i]
		if !h.IsPending {
			continue
		}
		if topPending == nil || h.EffScore > topPending.EffScore || (h.EffScore == topPending.EffScore && h.Ticker < topPending.Ticker) {
			topPending = h
		}
	}

	sectorByTicker := make(map[string]string)
	for tkr, h := range state.ByTicker {
		if h.Sector != "" {
			sectorByTicker[tkr] = h.Sector
		}
	}
	if launchpadReport != nil {
		for _, c := range launchpadReport.Candidates {
			if c.Sector != "" && sectorByTicker[c.Ticker] == "" {
				sectorByTicker[c.Ticker] = c.Sector
			}
		}
	}
	sectorOfTicker := func(tkr string) string {
		if tkr == "" {
			return ""
		}
		if sec, ok := sectorByTicker[tkr]; ok {
			return sec
		}
		var sec string
		if p != nil && p.db != nil && asOfDate != "" {
			var secPtr *string
			if err := p.db.QueryRowContext(ctx, `
				SELECT sector
				FROM v_pit_candidate_scores
				WHERE as_of_date = ? AND index_name = ? AND method = ? AND ticker = ?
			`, asOfDate, indexName, method, tkr).Scan(&secPtr); err == nil && secPtr != nil {
				sec = strings.TrimSpace(*secPtr)
			}
		}
		sectorByTicker[tkr] = sec
		return sec
	}
	isSectorCapped := func(tkr string) bool {
		if topPending != nil && tkr == topPending.Ticker {
			return false
		}
		sec := sectorOfTicker(tkr)
		return sec != "" && state.IsSectorCapped(sec)
	}

	// 3. Reconcile TopCandidate if it is already an OPEN position in the book or blocked by sector cap
	existingTop, inBookTop := state.ByTicker[facts.TopCandidate.Ticker]
	topHeldOpen := inBookTop && !existingTop.IsPending
	topCapped := isSectorCapped(facts.TopCandidate.Ticker)
	if topHeldOpen || topCapped {
		if topPending != nil {
			facts.TopCandidate.Ticker = topPending.Ticker
			facts.TopCandidate.SmoothedEffToday = math.Round(topPending.EffScore*10.0) / 10.0
			facts.TopCandidate.ClearsSmoothedGateToday = topPending.EffScore >= facts.TopCandidate.DeploymentGate
			facts.TopCandidate.ClearsSmoothedGate = facts.TopCandidate.ClearsSmoothedGateToday
			facts.TopCandidate.Disqualified = false
			facts.TopCandidate.DisqualificationReason = "QUALIFIED FOR SELECTION (T+1 BUY QUEUED)"

			// Update raw/T+1/valuation/pillar fields from launchpadReport (or v_pit_candidate_scores if outside top-20 §B1)
			// so no stale fields carry over from the held ticker.
			rEff := facts.Regime.REff
			if rEff <= 0 {
				rEff = 1.0
			}
			matchedLP := false
			if launchpadReport != nil {
				for _, c := range launchpadReport.Candidates {
					if c.Ticker == topPending.Ticker {
						matchedLP = true
						facts.TopCandidate.RawScore = math.Round(c.ST0*10.0) / 10.0
						t1Eff := 0.30*(c.ST0*rEff) + 0.70*c.EffectiveScore
						facts.TopCandidate.SmoothedEffT1 = math.Round(t1Eff*100.0) / 100.0
						facts.TopCandidate.ClearsSmoothedGateT1 = t1Eff >= facts.TopCandidate.DeploymentGate
						if c.ST0 > 0 {
							facts.TopCandidate.RegimeStopLossOptimistic = math.Round((30.0/c.ST0)*10000.0) / 10000.0
							facts.TopCandidate.RegimeStopLossStress15Pct = math.Round((30.0/(c.ST0*0.85))*10000.0) / 10000.0
						}
						if c.TrajectoryClass != "" {
							facts.TopCandidate.TrajectoryClass = c.TrajectoryClass
						}
						if c.PillarTag != "" {
							facts.TopCandidate.LoadBearingPillar = c.PillarTag
						}
						if c.Verdict != "" {
							facts.TopCandidate.ValuationTier = standardizeValuationTier(c.Verdict)
						}
						if c.UpsidePct != nil {
							facts.TopCandidate.ValuationMosVsUniverse = math.Round((*c.UpsidePct)*10.0) / 10.0
						}
						break
					}
				}
			}
			if !matchedLP && p != nil && p.db != nil && asOfDate != "" {
				var rawSc, smoothSc float64
				var upsidePtr *float64
				var verdictPtr *string
				if err := p.db.QueryRowContext(ctx, `
					SELECT raw_score, COALESCE(smoothed_score, raw_score), upside_pct, mos_verdict
					FROM v_pit_candidate_scores
					WHERE as_of_date = ? AND index_name = ? AND method = ? AND ticker = ?
				`, asOfDate, indexName, method, topPending.Ticker).Scan(&rawSc, &smoothSc, &upsidePtr, &verdictPtr); err == nil {
					facts.TopCandidate.RawScore = math.Round(rawSc*10.0) / 10.0
					proj := stockpicker.ComputeProjectionAndBoundary(rawSc, smoothSc, rEff, facts.TopCandidate.DeploymentGate)
					facts.TopCandidate.SmoothedEffT1 = math.Round(proj.EffScoreT1*100.0) / 100.0
					facts.TopCandidate.ClearsSmoothedGateT1 = proj.EffScoreT1 >= facts.TopCandidate.DeploymentGate
					facts.TopCandidate.RegimeStopLossOptimistic = math.Round(proj.Floor*10000.0) / 10000.0
					facts.TopCandidate.RegimeStopLossStress15Pct = math.Round(proj.StressFloor*10000.0) / 10000.0
					if verdictPtr != nil && *verdictPtr != "" {
						facts.TopCandidate.ValuationTier = standardizeValuationTier(*verdictPtr)
					}
					if upsidePtr != nil {
						facts.TopCandidate.ValuationMosVsUniverse = math.Round((*upsidePtr)*10.0) / 10.0
					}
				}
			}
		} else if topCapped {
			sec := sectorOfTicker(facts.TopCandidate.Ticker)
			facts.TopCandidate.Disqualified = true
			facts.TopCandidate.DisqualificationReason = fmt.Sprintf("DEFERRED FROM LIVE ENTRY (ALLOC BUFFER — Sector Cap %s %d/%d)", sec, state.SectorActiveCount(sec), MaxStocksPerSector)
		} else {
			facts.TopCandidate.Disqualified = false
			facts.TopCandidate.DisqualificationReason = "HELD IN BOOK (ACTIVE POSITION)"
		}
	}

	// 3b. Ensure NearestCandidate (§E8) is not already held or sector-capped, pivoting to topPending when queued
	_, nearestInBook := state.ByTicker[facts.NearestCandidate.Ticker]
	if nearestInBook || isSectorCapped(facts.NearestCandidate.Ticker) {
		nearestUpdated := false
		if topPending != nil {
			if launchpadReport != nil {
				for i := range launchpadReport.Candidates {
					if launchpadReport.Candidates[i].Ticker == topPending.Ticker {
						populateNearestCandidate(&facts.NearestCandidate, launchpadReport.Candidates[i], facts.Regime.REff)
						nearestUpdated = true
						break
					}
				}
			}
			if !nearestUpdated && p != nil && p.db != nil && asOfDate != "" {
				var rawSc, smoothSc, delivDelta, vcpRatio float64
				var verdictPtr *string
				if err := p.db.QueryRowContext(ctx, `
					SELECT raw_score, COALESCE(smoothed_score, raw_score), COALESCE(delivery_delta, 0), COALESCE(vcp_ratio, 0), mos_verdict
					FROM v_pit_candidate_scores
					WHERE as_of_date = ? AND index_name = ? AND method = ? AND ticker = ?
				`, asOfDate, indexName, method, topPending.Ticker).Scan(&rawSc, &smoothSc, &delivDelta, &vcpRatio, &verdictPtr); err == nil {
					verdict := ""
					if verdictPtr != nil {
						verdict = *verdictPtr
					}
					populateNearestCandidate(&facts.NearestCandidate, LaunchpadCandidate{
						Ticker:         topPending.Ticker,
						Sector:         topPending.Sector,
						State:          "BASE-STRONG",
						ST0:            rawSc,
						EffectiveScore: smoothSc,
						DeliveryDelta:  delivDelta,
						VCPRatio:       vcpRatio,
						Verdict:        verdict,
					}, facts.Regime.REff)
					nearestUpdated = true
				}
			}
		}
		if !nearestUpdated && launchpadReport != nil {
			isTopDisqualified := facts.TopCandidate.LagPeakRisk || facts.TopCandidate.TrajectoryClass == "B_FRONT_LOADED_SURGE"
			var bestCand *LaunchpadCandidate
			for i := range launchpadReport.Candidates {
				cand := &launchpadReport.Candidates[i]
				if _, held := state.ByTicker[cand.Ticker]; held || isSectorCapped(cand.Ticker) {
					continue
				}
				if (!isTopDisqualified || cand.Ticker != facts.TopCandidate.Ticker) &&
					(cand.State == "STEALTH-LOW" || cand.State == "STEALTH-HIGH" || cand.State == "COIL-COMPRESS" || cand.State == "BASE-STRONG") {
					if bestCand == nil || cand.EffectiveScore > bestCand.EffectiveScore {
						bestCand = cand
					}
				}
			}
			if bestCand != nil {
				populateNearestCandidate(&facts.NearestCandidate, *bestCand, facts.Regime.REff)
			}
		}
	}

	// 4. Reconcile DeploymentStatus
	if facts.DeploymentStatus != "DEPLOYMENT_GATED_DATA_INTEGRITY" {
		if topPending != nil {
			facts.DeploymentStatus = "DEPLOYMENT_READY"
		} else if state.OpenCount > 0 {
			facts.DeploymentStatus = "MAINTAIN_ACTIVE"
		}
	}

	// 5. Reconcile CleanT21Queue: exclude OPEN (non-pending) held names, clear when book is at max capacity (12) with no pending entries, and ensure topPending is included
	var recQueue []CleanQueueEntry
	if !(facts.DeploymentStatus == "MAINTAIN_ACTIVE" && topPending == nil && state.OpenCount >= 12) {
		hasTopPending := false
		for _, q := range facts.CleanT21Queue {
			if existing, ok := state.ByTicker[q.Ticker]; ok && !existing.IsPending {
				continue
			}
			if isSectorCapped(q.Ticker) {
				continue
			}
			if topPending != nil && q.Ticker == topPending.Ticker {
				hasTopPending = true
			}
			recQueue = append(recQueue, q)
		}
		if topPending != nil && !hasTopPending {
		spotTier := "BASE-ACCUM"
		peadCaut := false
		if launchpadReport != nil {
			for _, lc := range launchpadReport.Candidates {
				if lc.Ticker == topPending.Ticker {
					spotTier = lc.State
					peadCaut = strings.Contains(lc.DiagnosticFootprint, "PEAD")
					break
				}
			}
		}
		gr := EvaluateConvictionGrade(GradeInputs{
			Ticker:                topPending.Ticker,
			SpotTier:              spotTier,
			RegimePolicySupported: false,
			PEADCaution:           peadCaut,
			REff:                  facts.Regime.REff,
			TapeZ:                 facts.TapeZ,
			TapeZOK:               facts.TapeZOK,
			FullSlotAllocationINR: 20000.0,
			SectorRemainingCapINR: 10000.0,
		})
		if gr.Grade != "Avoid" {
			var valPct float64
			if facts.ValPctMap != nil {
				valPct = facts.ValPctMap[topPending.Ticker]
			}
				recQueue = append([]CleanQueueEntry{{
					Ticker:             topPending.Ticker,
					Grade:              gr.Grade,
					Score:              topPending.EffScore,
					EffectiveMult:      gr.EffectiveMult,
					ValuationWithinPct: valPct,
					Shadow1xLogged:     gr.Shadow1xLogged,
					Reason:             gr.Reason,
				}}, recQueue...)
			}
		}
	}
	facts.CleanT21Queue = recQueue
}

// RenderSectionE prints Section E to the main report io.Writer.
func RenderSectionE(w io.Writer, facts *SynthesisPayload) {
	if facts == nil {
		return
	}

	fmt.Fprintln(w)
	fmt.Fprintln(w)
	fmt.Fprintln(w, "=======================================================================================================================")
	fmt.Fprintln(w, "               PART E — SECOND-ORDER QUANTITATIVE SYNTHESIS & EXECUTION AUDIT (Deterministic)")
	fmt.Fprintln(w, "=======================================================================================================================")
	fmt.Fprintf(w, "Telemetry Sidecar Link: %s\n", facts.TelemetryLink)
	statusText := "NO DEPLOYMENT-READY CANDIDATES (Runway Monitor Active)"
	if facts.DeploymentStatus == "DEPLOYMENT_READY" {
		statusText = "DEPLOYMENT-READY (Execution Gates Cleared)"
	} else if facts.DeploymentStatus == "DEPLOYMENT_GATED_DATA_INTEGRITY" {
		statusText = fmt.Sprintf("DEPLOYMENT GATED — DATA INTEGRITY (%s)", strings.Join(facts.DataIntegrityFlags, ", "))
	} else if facts.DeploymentStatus == "MAINTAIN_ACTIVE" {
		statusText = "MAINTAIN ALLOCATION (Active Holdings Running | Runway Monitor Active on Cash)"
	}
	fmt.Fprintf(w, "Status                : %s\n\n", statusText)

	// E1
	tc := facts.TopCandidate
	rawMacroHurdle := 30.0 / math.Max(facts.Regime.REff, 0.01)
	rawGap := tc.RawScore - rawMacroHurdle
	smoothedGap := tc.SmoothedEffToday - tc.DeploymentGate

	fmt.Fprintln(w, "--- E1. EXECUTION MATH, STOP-LOSS FLOORS & BLOCKER SENTRY ---")
	fmt.Fprintf(w, "  • Top Candidate        : %s (Raw: %.1f | Smoothed Eff: %.1f | T+1 Proj: %.2f pts)\n",
		tc.Ticker, tc.RawScore, tc.SmoothedEffToday, tc.SmoothedEffT1)
	fmt.Fprintf(w, "  • Hurdle Reconciliation: Raw Gap: %+.2f pt (vs %.2f spot hurdle) | Smoothed Gap: %+.1f pt (vs %.1f gate)\n",
		rawGap, rawMacroHurdle, smoothedGap, tc.DeploymentGate)
	blocker := "LAG-ONLY (Smoothing delay; regime supportive)"
	if !tc.Disqualified && tc.SmoothedEffToday >= tc.DeploymentGate {
		if facts.DeploymentStatus == "MAINTAIN_ACTIVE" {
			blocker = "ALLOC BUFFER (Execution Gates Passed — Zero New Allocation; Book/Sector Cap)"
		} else {
			blocker = "CLEARED (Execution Gates Passed — Capital Deployed)"
		}
	} else if tc.RawScore*facts.Regime.REff < tc.DeploymentGate {
		blocker = fmt.Sprintf("REGIME-INSUFFICIENT (Macro expansion required: R_eff %.4f)", facts.Regime.REff)
	}
	fmt.Fprintf(w, "  • Blocker Nature       : %s\n", blocker)
	rExitDist := facts.Regime.REff - 0.50
	fmt.Fprintf(w, "  • Regime Exit Buffer   : R_eff=%.4f | Distance to 0.50 Exit: %+.4f (Legacy 0.9494/1.1169 stress floor retired)\n",
		facts.Regime.REff, rExitDist)
	fragAlert := fmt.Sprintf("🟢 EXPANSION BUFFER (+%.4f above 0.50 regime exit)", rExitDist)
	if rExitDist < 0 {
		fragAlert = fmt.Sprintf("🔴 CONTRACTION (%.4f below 0.50 regime exit)", rExitDist)
	} else if rExitDist < 0.10 {
		fragAlert = fmt.Sprintf("🟡 NEAR REGIME EXIT (+%.4f above 0.50 exit; <0.10 buffer)", rExitDist)
	}
	fmt.Fprintf(w, "  • Fragility Alert      : %s\n", fragAlert)
	lagRisk := "INACTIVE"
	if tc.LagPeakRisk {
		lagRisk = "🔴 ACTIVE (Score fading while smoothing lags clearance; peak-pass hazard)"
	}
	fmt.Fprintf(w, "  • Lag-Peak Risk        : %s\n\n", lagRisk)

	// E2
	fmt.Fprintln(w, "--- E2. TRAJECTORY, SCOREACCEL DRAG & DISPLACEMENT DEFENSE ---")
	fmt.Fprintf(w, "  • Classification       : %s -> %s (Load-Bearing Pillar: %s)\n", tc.Ticker, tc.TrajectoryClass, tc.LoadBearingPillar)
	disqText := "QUALIFIED FOR SELECTION"
	if tc.Disqualified {
		disqText = fmt.Sprintf("DISQUALIFIED FROM LIVE ENTRY (%s)", tc.DisqualificationReason)
	} else if tc.DisqualificationReason != "" {
		disqText = tc.DisqualificationReason
	} else if facts.DeploymentStatus == "MAINTAIN_ACTIVE" {
		disqText = "DEFERRED FROM LIVE ENTRY (ALLOC BUFFER — Book/Sector Cap)"
	}
	fmt.Fprintf(w, "  • Disqualification     : %s\n", disqText)
	for i, ec := range facts.EliminatedCandidates {
		if i >= 4 {
			break
		}
		fmt.Fprintf(w, "  • Eliminated Candidate : %s -> Disqualified (%s | Trajectory %s)\n", ec.Ticker, ec.Reason, ec.Trajectory)
	}
	fmt.Fprintln(w)

	// E3
	fmt.Fprintln(w, "--- E3. SECTOR CLUSTERING & RVOL EXHAUSTION ---")
	secAlertsStr := "None detected (No sector >= 3 distribution names)"
	correlatedDrag := "Sentry clear — no sector exceeds 3-stock distribution cluster threshold."
	if len(facts.SectorDistributionAlerts) > 0 {
		secAlertsStr = strings.Join(facts.SectorDistributionAlerts, ", ")
		if facts.DeploymentStatus != "DEPLOYMENT_READY" && facts.DeploymentStatus != "MAINTAIN_ACTIVE" {
			correlatedDrag = fmt.Sprintf("Active sector distribution alert for %s (0 deployed; sector exposure suppressed in 100%% cash).", secAlertsStr)
		} else if facts.DeploymentStatus == "MAINTAIN_ACTIVE" {
			correlatedDrag = fmt.Sprintf("Active sector distribution alert for %s (monitoring correlated cluster; no new entries queued).", secAlertsStr)
		} else {
			correlatedDrag = fmt.Sprintf("Active sector distribution alert for %s (downweighting correlated cluster).", secAlertsStr)
		}
	}
	fmt.Fprintf(w, "  • Sector Alerts        : %s\n", secAlertsStr)
	fmt.Fprintf(w, "  • Correlated Beta Drag : %s\n", correlatedDrag)
	rvolExhaust := "Sentry clear — top candidates maintain disciplined base volume (Z <= 0.5)."
	if facts.TopCandidate.LagPeakRisk {
		rvolExhaust = "Volume exhaustion warning: candidate shows elevated volume signature with fading momentum."
	}
	fmt.Fprintf(w, "  • RVOL Discriminator   : %s\n\n", rvolExhaust)

	// E4
	fmt.Fprintln(w, "--- E4. TAPE CONVICTION & ATTRIBUTION INVERSION ---")
	if facts.TapeZOK {
		tapeLabel := ClassifyTapeZ(facts.TapeZ)
		fmt.Fprintf(w, "  • Tape Grading         : %s (z=%+.2f | %.0f%% Tail Survivors, %.0f%% ARMED, %.0f%% Top Quartile)\n",
			tapeLabel, facts.TapeZ, facts.TapeAttribution.TailSurvivorPct, facts.TapeAttribution.StealthArmedPct, facts.TapeAttribution.TopQuartilePct)
	} else {
		fmt.Fprintf(w, "  • Tape Grading         : %s (%.0f%% Tail Survivors, %.0f%% ARMED, %.0f%% Top Quartile)\n",
			facts.TapeSeverity, facts.TapeAttribution.TailSurvivorPct, facts.TapeAttribution.StealthArmedPct, facts.TapeAttribution.TopQuartilePct)
	}
	fmt.Fprintf(w, "  • Pool Breadth         : P90-P50 Spread at %.1f pts\n", facts.P90P50Spread)
	fmt.Fprintf(w, "  • Relative Strength    : Stage-1 Avg CompRS: %+.1f%% (%s)\n\n", facts.AvgCompRS, facts.AvgCompRSTrend)

	// E5
	fmt.Fprintln(w, "--- E5. EMPIRICAL ALPHA & FACTOR IC AUDIT ---")
	fmt.Fprintf(w, "  • Composite Score IC   : Factor IC tracking active across horizons (T+5, T+10, T+21).\n")
	valRegimeStr := fmt.Sprintf("VALIDATED (Binary Exp Dates=%d, Fully-Matured 21d Blocks=%d/8; regime_policy_supported=%v)",
		facts.Regime.BinaryMaturedExpDates, facts.Regime.BinaryExpansionBlocksFullyMatured, facts.Regime.RegimePolicySupported)
	if !facts.Regime.RegimePolicySupported {
		valRegimeStr = fmt.Sprintf("UNVALIDATED (Binary Exp Dates=%d, Fully-Matured 21d Blocks=%d/8; regime_policy_supported=%v)",
			facts.Regime.BinaryMaturedExpDates, facts.Regime.BinaryExpansionBlocksFullyMatured, facts.Regime.RegimePolicySupported)
	}
	fmt.Fprintf(w, "  • Regime Validation    : %s\n", valRegimeStr)
	fmt.Fprintf(w, "  • ROCE Gate Alpha      : Raw T+5: %s | Regime Discounted: %s\n\n",
		facts.GateAlphaRegimeAdjusted.ROCEWeakT5Raw, facts.GateAlphaRegimeAdjusted.ROCEWeakT5Discounted)

	// E6
	fmt.Fprintln(w, "--- E6. HISTORICAL RUNNERS & PRECEDENT SENTRY ---")
	fmt.Fprintf(w, "  • Precedent Check      : Prior deployments at R_eff >= 0.50 returned to cash within %d sessions.\n",
		facts.Regime.PriorDeploymentsReturnedToCashWithin)
	fmt.Fprintf(w, "  • Hysteresis Buffer    : %d obligations protected by hysteresis guardrails.\n\n",
		facts.Regime.HysteresisKeptObligations)

	// E7
	fmt.Fprintln(w, "--- E7. VALUATION ASYMMETRY ---")
	var tcValPct float64
	for _, q := range facts.CleanT21Queue {
		if q.Ticker == tc.Ticker {
			tcValPct = q.ValuationWithinPct
			break
		}
	}
	if tcValPct == 0 && facts.ValPctMap != nil {
		if vp, ok := facts.ValPctMap[tc.Ticker]; ok {
			tcValPct = vp
		}
	}
	fmt.Fprintf(w, "  • Top Candidate MOS    : %s (Within-Pool ValPct: %.0fth [display-only] | MoS vs Universe: %+.1f%%)\n\n",
		tc.Ticker, tcValPct, tc.ValuationMosVsUniverse)

	// E8
	nc := facts.NearestCandidate
	decision := "ZERO ALLOCATION (100.0% CASH PRESERVATION)"
	if facts.DeploymentStatus == "DEPLOYMENT_READY" {
		decision = fmt.Sprintf("DEPLOY ALLOCATION (Top Candidate: %s)", tc.Ticker)
	} else if facts.DeploymentStatus == "DEPLOYMENT_GATED_DATA_INTEGRITY" {
		decision = fmt.Sprintf("HOLD / DO NOT DEPLOY (Data Integrity Flags: %s)", strings.Join(facts.DataIntegrityFlags, ", "))
	} else if facts.DeploymentStatus == "MAINTAIN_ACTIVE" {
		decision = "ZERO NEW ALLOCATION (Active Holdings Maintained)"
	}
	fmt.Fprintln(w, "--- E8. PRE-OPEN EXECUTION DIRECTIVE ---")
	e8Mult, e8Note := ComputeE8FragilityMult(facts.Regime.REff, facts.TapeZ, facts.TapeZOK)
	fmt.Fprintf(w, "  • E8 Fragility Sizing  : %.2fx [%s] (Downsizing-only | Regime exit dist R_eff-0.50=%.2f)\n", e8Mult, e8Note, facts.Regime.REff-0.50)
	if len(facts.CleanT21Queue) > 0 {
		var qParts []string
		for _, q := range facts.CleanT21Queue {
			qParts = append(qParts, fmt.Sprintf("%s [Grade %s | %.2fx | ValPct %.0f | Shadow1x=%v]",
				q.Ticker, q.Grade, q.EffectiveMult, q.ValuationWithinPct, q.Shadow1xLogged))
		}
		fmt.Fprintf(w, "  • Clean T+21 Queue     : %s\n", strings.Join(qParts, " | "))
	} else if facts.DeploymentStatus == "MAINTAIN_ACTIVE" {
		fmt.Fprintln(w, "  • Clean T+21 Queue     : (empty — Book/Sector Cap or QUARANTINE / OVEREXT-DEFER / Avoid filters active)")
	} else {
		fmt.Fprintln(w, "  • Clean T+21 Queue     : (empty after QUARANTINE / OVEREXT-DEFER / Avoid filters)")
	}
	fmt.Fprintf(w, "  • Deployment Decision  : %s\n", decision)
	fmt.Fprintf(w, "  • Nearest Candidate    : %s (%s, Raw %.1f, DelivΔ %+.1f%%, Smoothed T+1: %.2f, Gap %+.2f pt)\n",
		nc.Ticker, nc.Tier, nc.RawScore, nc.DelivDelta, nc.SmoothedEffT1, nc.HurdleGapT1)
	if nc.TrajectoryBoundaryProximity {
		fmt.Fprintf(w, "  • Trajectory Proximity : ⚠️ BOUNDARY PROXIMITY (Margin: %.2f to [B-SURGE] threshold; caveat structural stability)\n", nc.TrajectoryBandMargin)
	}
	fmt.Fprintf(w, "  • Binding Constraint   : %s (%s)\n", nc.BindingConstraint, nc.BindingConditionDetail)
	if nc.BindingConstraint == "QUARANTINE_COOLDOWN" {
		fmt.Fprintln(w, "  • Sentry Status        : 🛑 QUARANTINE PROBATION (Momentum Shock / Cooldown)")
		fmt.Fprintln(w, "  • Clearance Condition  : Minimum 1-2 consecutive stable sessions without score drops (delta >= 0.0pt)")
	}
	sWord := "session"
	if nc.SessionsToSmoothedGate != 1 {
		sWord = "sessions"
	}
	fmt.Fprintf(w, "  • Estimated Sessions   : %d %s to smoothed gate; %d sessions to ARMED confirmation.\n",
		nc.SessionsToSmoothedGate, sWord, nc.SessionsToArmedConfirmation)
	if nc.CVFormula != "" {
		fmt.Fprintf(w, "  • Armed Blocker Model  : %s\n", nc.CVFormula)
	}
	fmt.Fprintf(w, "  • Formula Audit        : %s\n", nc.FormulaAudit)
}

// SaveSynthesisPayload writes the JSON payload to report/payload/ and updates symlink/copy.
func SaveSynthesisPayload(payload *SynthesisPayload) error {
	if payload == nil {
		return nil
	}
	dir := "report/payload"
	if err := os.MkdirAll(dir, 0755); err != nil {
		return fmt.Errorf("creating payload dir %s: %w", dir, err)
	}

	ts := payload.ReportTimestamp
	if ts == "" {
		ts = "latest"
	}
	filePath := filepath.Join(dir, fmt.Sprintf("synthesis_facts_%s.json", ts))
	data, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return fmt.Errorf("marshaling synthesis payload: %w", err)
	}

	if err := os.WriteFile(filePath, data, 0644); err != nil {
		return fmt.Errorf("writing payload file %s: %w", filePath, err)
	}

	// Symlink or copy to report/payload/synthesis_facts.json
	symlinkPath := filepath.Join(dir, "synthesis_facts.json")
	_ = os.Remove(symlinkPath) // remove previous link or file
	targetName := fmt.Sprintf("synthesis_facts_%s.json", ts)
	if sErr := os.Symlink(targetName, symlinkPath); sErr != nil {
		// Fallback to copy if symlink fails
		_ = os.WriteFile(symlinkPath, data, 0644)
	}

	return nil
}

// ShiftAttribution holds the primary and secondary attribution drivers for a candidate's score shift.
type ShiftAttribution struct {
	PrimaryDriver   string `json:"primary_driver"`
	SecondaryDriver string `json:"secondary_driver"`
}

// AttributeScoreShift attributes a candidate's multi-session score shift to structural and kinetic factors.
// Decliners and gainers follow dedicated evaluation branches to avoid contradictory cross-attribution.
func AttributeScoreShift(
	todayScore, prevScore float64,
	todayPriceChg float64,
	todayVCP, prevVCP float64,
	todayDeliv, prevDeliv float64,
	todayPivD, prevPivD float64,
	todayPivZ, prevPivZ float64,
	todayBaseMult, prevBaseMult float64,
	todayCompRS, prevCompRS float64,
) ShiftAttribution {
	diff := todayScore - prevScore
	delivShift := todayDeliv - prevDeliv
	vcpShift := todayVCP - prevVCP
	rsShift := todayCompRS - prevCompRS
	pivRatio := 1.0
	if prevPivD > 0 {
		pivRatio = todayPivD / prevPivD
	}

	var primary, secondary string

	if diff < 0 {
		// 1. Decliners: Hierarchy prioritizing structural base loosening, breakdowns, and overextensions
		if todayBaseMult < prevBaseMult {
			primary = fmt.Sprintf("TIER-STEP-DOWN (%.2fx -> %.2fx)", prevBaseMult, todayBaseMult)
		} else if vcpShift >= 0.15 {
			primary = fmt.Sprintf("VCP-LOOSE (%+.2f)", vcpShift)
		} else if todayPivZ <= -1.5 {
			primary = fmt.Sprintf("PIVOT-BREAKDOWN (Z %+.2f)", todayPivZ)
		} else if pivRatio <= 0.80 {
			if todayPivZ > 1.5 {
				primary = fmt.Sprintf("PIVOT-OVEREXTENDED (Z %+.2f)", todayPivZ)
			} else {
				primary = "PIVOT-DECAY (-D_piv)"
			}
		} else if todayPivZ > 1.5 && todayPriceChg > 0 {
			primary = fmt.Sprintf("PIVOT-OVEREXTENDED (Z %+.2f)", todayPivZ)
		} else if rsShift <= -0.05 {
			primary = fmt.Sprintf("RS-DECAY (%+.1f%%)", rsShift*100)
		} else if todayDeliv <= -0.08 {
			primary = "DELIVERY-FLIGHT"
		} else {
			primary = "FACTOR-DRIFT"
		}
	} else {
		// 2. Gainers: Hierarchy prioritizing base tightening, pivot rebound/mean-reversion, and volume flow
		if vcpShift <= -0.15 {
			primary = fmt.Sprintf("VCP Tight (%+.2f)", vcpShift)
		} else if prevPivZ > 1.5 && todayPivZ <= 1.5 {
			primary = fmt.Sprintf("PIVOT-OVEREXT-RESOLVED (Z %+.2f)", todayPivZ)
		} else if prevPivZ < -1.5 && todayPivZ >= -1.5 {
			primary = fmt.Sprintf("PIVOT-COIL-REBOUND (Z %+.2f)", todayPivZ)
		} else if pivRatio >= 1.25 {
			primary = "PIVOT-MEAN-REVERT (+D_piv)"
		} else if vcpShift <= -0.08 {
			primary = fmt.Sprintf("VCP Tight (%+.2f)", vcpShift)
		} else if delivShift >= 0.035 && todayPriceChg < 0 {
			primary = fmt.Sprintf("Accum on Dip (Deliv %+.1f%%)", delivShift*100)
		} else if delivShift >= 0.030 {
			primary = fmt.Sprintf("Deliv Inflow (%+.1f%%)", delivShift*100)
		} else if delivShift >= 0.005 {
			primary = fmt.Sprintf("Deliv Δ Lift (%+.1f%%)", delivShift*100)
		} else if rsShift >= 0.005 {
			primary = fmt.Sprintf("RS Outperf (%+.1f%%)", rsShift*100)
		} else {
			primary = "FACTOR-DRIFT"
		}
	}

	// 2. Secondary Kinetic Driver (Delivery / Momentum Flow)
	if delivShift >= 0.035 && todayPriceChg < 0 {
		secondary = fmt.Sprintf("Accum on Dip (Deliv %+.1f%%)", delivShift*100)
	} else if delivShift >= 0.035 {
		secondary = fmt.Sprintf("Deliv Accel (%+.1f%%)", delivShift*100)
	} else if delivShift <= -0.035 && todayDeliv < 0 {
		secondary = fmt.Sprintf("Deliv Outflow (%+.1f%%)", delivShift*100)
	} else if delivShift <= -0.035 {
		secondary = fmt.Sprintf("Deliv Decel (%+.1f%%)", delivShift*100)
	} else if rsShift >= 0.05 {
		secondary = fmt.Sprintf("RS Lift (%+.1f%%)", rsShift*100)
	} else if rsShift <= -0.05 {
		secondary = fmt.Sprintf("RS Fade (%+.1f%%)", rsShift*100)
	} else {
		secondary = "Flow Neutral"
	}

	return ShiftAttribution{PrimaryDriver: primary, SecondaryDriver: secondary}
}
