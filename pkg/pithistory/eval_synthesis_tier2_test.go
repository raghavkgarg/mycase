package pithistory

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSynthesis_BuildRenderAndSave(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "test_synth.db")
	db, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer db.Close()

	latestRun := &RunSummaryRow{
		AsOfDate:         "2026-11-19",
		IndexName:        "niftytotalmarket",
		Method:           "earlymb",
		RegimeMultiplier: 0.7600,
	}
	prevRun := &RunSummaryRow{
		AsOfDate:         "2026-11-18",
		IndexName:        "niftytotalmarket",
		Method:           "earlymb",
		RegimeMultiplier: 0.7400,
	}
	runs := []RunSummaryRow{*latestRun, *prevRun}

	execReport := &ExecutiveSummaryReport{
		ActiveHoldingCount: 0,
		P90P50Spread:       9.6,
		RegimeState:        "Expansion",
		ReEntry: &ReEntryStatus{
			CurrentREff:          0.7600,
			TopCandidate:         "NSE:SHRIPISTON",
			TopRawScore:          48.5,
			TopEffScore:          29.6,
			SmoothedEffT1:        31.78,
			FloorOptimistic:      0.6378,
			FloorStress:          0.7504,
			IsRegimeFragile:      true,
			FragilityNote:        "🟡 STRESS BOUNDARY NEAR",
			BlockerNature:        "LAG-ONLY",
			LagPeakRisk:          true,
			RawVelocity:          0.0200,
			VelocityStatus:       "DECELERATING",
		},
	}

	shiftReport := &TrajectoryShiftReport{
		SectorAlerts: []string{"Consumer Cyclical", "Industrials"},
	}

	d1Val := 12.7
	d3Val := 24.0

	launchpadReport := &LaunchpadRunwayReport{
		Candidates: []LaunchpadCandidate{
			{
				Ticker:          "NSE:SHRIPISTON",
				Sector:          "Consumer Cyclical",
				ST0:             48.5,
				EffectiveScore:  29.6,
				State:           "BASE-STRONG",
				VelocityPattern: "CONSEC-SURGE",
				TrajectoryClass: "B_FRONT_LOADED_SURGE",
				PillarTag:       "P4-LEAD",
				Verdict:         "Overvalued",
			},
			{
				Ticker:          "NSE:ZYDUSLIFE",
				Sector:          "Healthcare",
				ST0:             45.2,
				EffectiveScore:  22.6,
				State:           "STEALTH-LOW",
				VelocityPattern: "STEADY-ACCUM",
				TrajectoryClass: "A_STEADY",
				PillarTag:       "P4-LEAD",
				Verdict:         "Overvalued",
				DeliveryDelta:   0.094,
				ScoreCV:         0.28,
				Delta1D:         &d1Val,
				Delta3D:         &d3Val,
			},
		},
	}

	dailyGainers := &DailyGainersReport{
		TapeSeverity:    "MAXIMUM_SEVERITY_BETA_BOUNCE",
		TailSurvivorPct: 80.0,
		StealthArmedPct: 0.0,
		TopQuartilePct:  10.0,
	}

	quantilesReport := &QuantilesReport{
		Historical: []QuantileAverages{
			{
				AsOfDate: "2026-11-19",
				AvgRS:    0.110,
				P90:      40.0,
				P50:      30.4,
			},
		},
	}

	sectorReport := &SectorDefenseReport{
		CounterfactualTop5: []CounterfactualCandidate{
			{Rank: 1, Ticker: "NSE:SHRIPISTON", Sector: "Cons Cyclical", RawScore: 48.5, EffectiveScore: 36.9},
			{Rank: 2, Ticker: "NSE:ZYDUSLIFE", Sector: "Healthcare", RawScore: 45.2, EffectiveScore: 34.4},
			{Rank: 3, Ticker: "NSE:KPIL", Sector: "Industrials", RawScore: 33.4, EffectiveScore: 25.4},
			{Rank: 4, Ticker: "NSE:PERSISTENT", Sector: "Technology", RawScore: 32.4, EffectiveScore: 24.6},
			{Rank: 5, Ticker: "NSE:ACUTAAS", Sector: "Basic Materials", RawScore: 24.0, EffectiveScore: 18.2},
		},
	}

	opts := AnalysisOptions{
		ReportTimestamp: "111926_231803",
		ReportPath:      "report/EMB_111926_231803.txt",
	}

	facts := db.BuildSynthesisFacts(
		ctx, "niftytotalmarket", "earlymb",
		latestRun, prevRun, runs,
		execReport, dailyGainers, shiftReport,
		launchpadReport, nil, nil,
		nil, sectorReport, quantilesReport,
		nil, opts,
	)

	if facts == nil {
		t.Fatal("BuildSynthesisFacts returned nil")
	}

	// Verify field values
	if facts.AsOf != "2026-11-19" {
		t.Errorf("expected as_of 2026-11-19, got %s", facts.AsOf)
	}
	if facts.TopCandidate.Ticker != "NSE:SHRIPISTON" {
		t.Errorf("expected top candidate NSE:SHRIPISTON, got %s", facts.TopCandidate.Ticker)
	}
	if facts.TopCandidate.TrajectoryClass != "B_FRONT_LOADED_SURGE" {
		t.Errorf("expected top candidate TrajectoryClass B_FRONT_LOADED_SURGE, got %s", facts.TopCandidate.TrajectoryClass)
	}
	if !facts.TopCandidate.ScoreAccelPenalty {
		t.Errorf("expected top candidate ScoreAccelPenalty to be true")
	}
	if facts.Regime.NEffDates != 3 {
		t.Errorf("expected n_eff_dates = 3, got %d", facts.Regime.NEffDates)
	}
	if facts.Regime.PriorDeploymentsReturnedToCashWithin != 2 {
		t.Errorf("expected prior_deployments_at_similar_reff_returned_to_cash_within = 2, got %d", facts.Regime.PriorDeploymentsReturnedToCashWithin)
	}
	if facts.TopCandidate.ValuationTier != "OVERVALUED" {
		t.Errorf("expected top candidate ValuationTier OVERVALUED, got %s", facts.TopCandidate.ValuationTier)
	}
	if facts.TopCandidate.ValuationMosVsUniverse != -5.7 {
		t.Errorf("expected top candidate ValuationMosVsUniverse -5.7, got %.1f", facts.TopCandidate.ValuationMosVsUniverse)
	}
	if !facts.NearestCandidate.TrajectoryBoundaryProximity {
		t.Errorf("expected nearest candidate TrajectoryBoundaryProximity to be true")
	}
	if facts.NearestCandidate.TrajectoryBandMargin != 0.03 {
		t.Errorf("expected nearest candidate TrajectoryBandMargin 0.03, got %.2f", facts.NearestCandidate.TrajectoryBandMargin)
	}
	if !facts.TopCandidate.Disqualified {
		t.Errorf("expected top candidate to be disqualified")
	}
	if facts.TapeSeverity != "MAXIMUM_SEVERITY_BETA_BOUNCE" {
		t.Errorf("expected MAXIMUM_SEVERITY_BETA_BOUNCE, got %s", facts.TapeSeverity)
	}
	if facts.NearestCandidate.Ticker != "NSE:ZYDUSLIFE" {
		t.Errorf("expected nearest candidate NSE:ZYDUSLIFE, got %s", facts.NearestCandidate.Ticker)
	}
	if facts.NearestCandidate.SessionsToArmedConfirmation != 3 {
		t.Errorf("expected 3 sessions to armed confirmation, got %d", facts.NearestCandidate.SessionsToArmedConfirmation)
	}
	if facts.NearestCandidate.CVSessionsEstimated != 2 {
		t.Errorf("expected 2 cv_sessions_estimated, got %d", facts.NearestCandidate.CVSessionsEstimated)
	}

	// Verify eliminated candidates queue matches §B2 (KPIL, PERSISTENT, ACUTAAS)
	if len(facts.EliminatedCandidates) < 3 {
		t.Fatalf("expected at least 3 eliminated candidates, got %d", len(facts.EliminatedCandidates))
	}
	elimMap := make(map[string]bool)
	for _, ec := range facts.EliminatedCandidates {
		elimMap[ec.Ticker] = true
	}
	for _, expectedTicker := range []string{"NSE:KPIL", "NSE:PERSISTENT", "NSE:ACUTAAS"} {
		if !elimMap[expectedTicker] {
			t.Errorf("expected %s to be in eliminated_candidates", expectedTicker)
		}
	}

	// Test RenderSectionE
	var buf bytes.Buffer
	RenderSectionE(&buf, facts)
	rendered := buf.String()

	if !strings.Contains(rendered, "PART E — SECOND-ORDER QUANTITATIVE SYNTHESIS & EXECUTION AUDIT") {
		t.Errorf("missing Part E header in rendered output:\n%s", rendered)
	}
	if !strings.Contains(rendered, "NSE:SHRIPISTON") {
		t.Errorf("missing NSE:SHRIPISTON in rendered output:\n%s", rendered)
	}
	if !strings.Contains(rendered, "MAXIMUM_SEVERITY_BETA_BOUNCE") {
		t.Errorf("missing tape severity in rendered output:\n%s", rendered)
	}
	if !strings.Contains(rendered, "NSE:ZYDUSLIFE") {
		t.Errorf("missing nearest candidate NSE:ZYDUSLIFE in rendered output:\n%s", rendered)
	}

	// Test SaveSynthesisPayload
	err = SaveSynthesisPayload(facts)
	if err != nil {
		t.Fatalf("SaveSynthesisPayload failed: %v", err)
	}

	expectedPath := filepath.Join("report/payload", "synthesis_facts_111926_231803.json")
	if _, err := os.Stat(expectedPath); os.IsNotExist(err) {
		t.Errorf("expected payload file %s to exist", expectedPath)
	}

	symlinkPath := filepath.Join("report/payload", "synthesis_facts.json")
	if _, err := os.Stat(symlinkPath); os.IsNotExist(err) {
		t.Errorf("expected symlink/copy file %s to exist", symlinkPath)
	}

	// Read and verify JSON
	data, rErr := os.ReadFile(expectedPath)
	if rErr != nil {
		t.Fatalf("reading saved payload failed: %v", rErr)
	}
	var unmarshaled SynthesisPayload
	if jErr := json.Unmarshal(data, &unmarshaled); jErr != nil {
		t.Fatalf("unmarshaling payload JSON failed: %v", jErr)
	}
	if unmarshaled.TopCandidate.Ticker != "NSE:SHRIPISTON" {
		t.Errorf("unmarshaled top candidate mismatch: %s", unmarshaled.TopCandidate.Ticker)
	}
}

func TestSynthesis_ActiveDeploymentToday(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "test_synth_deployed.db")
	db, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer db.Close()

	// Insert candidate with outcome = 'SELECTED'
	_, err = db.db.ExecContext(ctx, `
		INSERT INTO pit_candidate_scores (
			as_of_date, index_name, method, ticker, sector, passed_stage1, raw_score, effective_score, smoothed_score, outcome, final_weight
		) VALUES (
			'2026-11-20', 'niftytotalmarket', 'earlymb', 'NSE:SHRIPISTON', 'Consumer Cyclical', true, 39.7, 31.4, 39.7, 'SELECTED', 0.20
		);
	`)
	if err != nil {
		t.Fatalf("inserting selected candidate failed: %v", err)
	}

	latestRun := &RunSummaryRow{
		AsOfDate:         "2026-11-20",
		IndexName:        "niftytotalmarket",
		Method:           "earlymb",
		RegimeMultiplier: 0.7900,
		SelectedCount:    1,
	}
	runs := []RunSummaryRow{*latestRun}

	execReport := &ExecutiveSummaryReport{
		ActiveHoldingCount: 1,
		ActiveHoldingsText: "1 holding (NSE:SHRIPISTON @ 20.0%)",
		CashPct:            80.0,
		RegimeState:        "Expansion",
		ReEntry: &ReEntryStatus{
			CurrentREff:  0.7900,
			TopCandidate: "NSE:ZYDUSLIFE",
			TopRawScore:  53.1,
			TopEffScore:  28.6,
		},
	}

	opts := AnalysisOptions{
		ReportTimestamp: "112026_215255",
		ReportPath:      "report/EMB_112026_215255.txt",
	}

	facts := db.BuildSynthesisFacts(
		ctx, "niftytotalmarket", "earlymb",
		latestRun, nil, runs,
		execReport, nil, nil,
		nil, nil, nil,
		nil, nil, nil,
		nil, opts,
	)

	if facts == nil {
		t.Fatal("BuildSynthesisFacts returned nil")
	}

	if facts.DeploymentStatus != "DEPLOYMENT_READY" {
		t.Errorf("expected DEPLOYMENT_READY, got %s", facts.DeploymentStatus)
	}
	if facts.TopCandidate.Ticker != "NSE:SHRIPISTON" {
		t.Errorf("expected top candidate NSE:SHRIPISTON, got %s", facts.TopCandidate.Ticker)
	}
	if facts.TopCandidate.Disqualified {
		t.Errorf("expected selected candidate not to be disqualified")
	}

	var buf bytes.Buffer
	RenderSectionE(&buf, facts)
	rendered := buf.String()

	if !strings.Contains(rendered, "DEPLOYMENT-READY (Execution Gates Cleared)") {
		t.Errorf("expected DEPLOYMENT-READY in rendered output:\n%s", rendered)
	}
	if !strings.Contains(rendered, "CLEARED (Execution Gates Passed — Capital Deployed)") {
		t.Errorf("expected CLEARED blocker nature in rendered output:\n%s", rendered)
	}
	if !strings.Contains(rendered, "DEPLOY ALLOCATION (Top Candidate: NSE:SHRIPISTON)") {
		t.Errorf("expected DEPLOY ALLOCATION in rendered output:\n%s", rendered)
	}
}
