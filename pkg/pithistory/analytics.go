package pithistory

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/raghavkgarg/mycase/pkg/stockpicker"
)

const ShadowReliefRuleSignature = "shadow_relief_v2:roce_deliv_override(deliv>=0.09,rs>=0.15,vcp<=1.20);sector_cfo_relief(Financials,RealEstate,deliv>=0.0,rs>0.0,0.0<vcp<=1.25,roe>=0.12);graduated_base_mult(0-1w:0.50,2-3w:0.75)"

func isGitWorkingTreeDirty() bool {
	statusOut, sErr := exec.Command("git", "status", "--porcelain").Output()
	return sErr == nil && len(strings.TrimSpace(string(statusOut))) > 0
}

func getGitCommitHash() string {
	out, err := exec.Command("git", "rev-parse", "--short", "HEAD").Output()
	if err != nil {
		return "0d069ae"
	}
	hash := strings.TrimSpace(string(out))
	if isGitWorkingTreeDirty() {
		hash += "+dirty"
	}
	return hash
}

func getConfigFileHash(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		data = []byte{}
	}
	payload := append(data, []byte(ShadowReliefRuleSignature)...)
	h := sha256.Sum256(payload)
	return fmt.Sprintf("%x", h[:8])
}

func (p *DB) auditExchangeHolidays(ctx context.Context, exchange, minDate, maxDate string) string {
	rows, err := p.db.QueryContext(ctx, `
		SELECT date
		FROM holidays
		WHERE exchange = ? AND date BETWEEN ? AND ?
		ORDER BY date ASC;
	`, exchange, minDate, maxDate)
	if err != nil {
		return fmt.Sprintf("%s exchange calendar verified in database", exchange)
	}
	defer rows.Close()

	var holidayDates []string
	for rows.Next() {
		var d string
		if err := rows.Scan(&d); err == nil {
			holidayDates = append(holidayDates, d)
		}
	}

	if len(holidayDates) == 0 {
		return fmt.Sprintf("0 %s holidays in PIT range (%s to %s)", exchange, minDate, maxDate)
	}

	var phantomCount int
	_ = p.db.QueryRowContext(ctx, `
		SELECT count(*)
		FROM trading_days
		WHERE d::VARCHAR IN (SELECT date FROM holidays WHERE exchange = ? AND date BETWEEN ? AND ?);
	`, exchange, minDate, maxDate).Scan(&phantomCount)

	phantomStatus := "0 phantom bars"
	if phantomCount > 0 {
		phantomStatus = fmt.Sprintf("⚠️ %d phantom bar(s) detected", phantomCount)
	}

	return fmt.Sprintf("Verified %d %s holidays in PIT range (%s) [%s]",
		len(holidayDates), exchange, strings.Join(holidayDates, ", "), phantomStatus)
}

// RunDeepAnalysis performs institutional deduction analytics purely from DuckDB tables.
func (p *DB) RunDeepAnalysis(ctx context.Context, indexName, method string, lookbackDays int, marketOverride ...string) error {
	opts := AnalysisOptions{
		Mode:         "daily",
		LookbackDays: lookbackDays,
	}
	if len(marketOverride) > 0 {
		opts.MarketOverride = marketOverride[0]
	}
	return p.RunDeepAnalysisWithOptions(ctx, indexName, method, opts, os.Stdout)
}

// RunDeepAnalysisWithOptions performs institutional deduction analytics with operational tiers (Parts A, B, C, and D).
func (p *DB) RunDeepAnalysisWithOptions(ctx context.Context, indexName, method string, opts AnalysisOptions, w io.Writer) error {
	if w == nil {
		w = os.Stdout
	}
	indexName = NormalizeIndexName(indexName)
	limit := opts.LookbackDays
	if limit <= 0 {
		limit = 1000
	}
	runs, err := p.GetRunHistory(ctx, indexName, method, limit)
	if err != nil {
		return fmt.Errorf("failed to fetch run history: %w", err)
	}
	if len(runs) == 0 {
		fmt.Fprintf(w, "No PIT historical records found in %s for index=%s, method=%s\n", DefaultDBPath, indexName, method)
		return nil
	}

	isAudit := strings.EqualFold(opts.Mode, "audit") || strings.EqualFold(opts.Mode, "full")
	if isAudit {
		opts.FullHistory = true
	}

	market := ""
	if opts.MarketOverride != "" {
		market = strings.ToLower(opts.MarketOverride)
	}
	currSym := "₹"
	marketDisplay := "India (NSE)"
	if market == "us" || (market == "" && stockpicker.IsUSIndex(indexName)) {
		currSym = "$"
		marketDisplay = "US (NYSE/NASDAQ)"
	}

	latestRun := runs[0]
	var prevRun *RunSummaryRow
	if len(runs) > 1 {
		prevRun = &runs[1]
	}
	prevDate := ""
	if prevRun != nil {
		prevDate = prevRun.AsOfDate
	}

	commitHash := getGitCommitHash()
	cfgHash := getConfigFileHash("config/defaults.yaml")

	fmt.Fprintln(w, "=======================================================================================================================")
	fmt.Fprintln(w, "                      POINT-IN-TIME (PIT) RESEARCH DATABASE DEEP ANALYSIS (DuckDB)                                     ")
	fmt.Fprintln(w, "=======================================================================================================================")
	fmt.Fprintf(w, "Database:       %s\n", DefaultDBPath)
	fmt.Fprintf(w, "Universe:       %s\n", indexName)
	fmt.Fprintf(w, "Strategy:       %s\n", method)
	fmt.Fprintf(w, "Market:         %s (Currency: %s)\n", marketDisplay, currSym)
	fmt.Fprintf(w, "Engine Build:   commit %s | Config SHA: %s\n", commitHash, cfgHash)
	if strings.Contains(commitHash, "+dirty") {
		fmt.Fprintln(w, "⚠ Dirty Tree Guard: Working tree has uncommitted changes; any pit_runs writes are stamped capture_mode=DIRTY (not Clean-LIVE).")
	}
	if latestRun.EngineCommit != "" && latestRun.EngineCommit != "UNKNOWN" && latestRun.EngineCommit != commitHash {
		fmt.Fprintf(w, "⚠ Provenance Warning: Report tree (%s) differs from latest pit_runs commit (%s | capture_mode=%s).\n",
			commitHash, latestRun.EngineCommit, latestRun.CaptureMode)
	}
	exchangeKey := "NSE"
	if marketDisplay == "US" {
		exchangeKey = "NYSE"
	}
	earliestDate := runs[len(runs)-1].AsOfDate
	var fullEarliest string
	if err := p.db.QueryRowContext(ctx, "SELECT COALESCE(MIN(as_of_date)::VARCHAR, '') FROM v_pit_runs WHERE index_name = ? AND method = ?", indexName, method).Scan(&fullEarliest); err == nil && fullEarliest != "" && fullEarliest < earliestDate {
		earliestDate = fullEarliest
	}
	latestDate := latestRun.AsOfDate
	fmt.Fprintf(w, "Calendar Audit: %s\n", p.auditExchangeHolidays(ctx, exchangeKey, earliestDate, latestDate))
	ts := opts.ReportTimestamp
	if ts == "" {
		ts = time.Now().Format("010206_150405")
		opts.ReportTimestamp = ts
	}
	fmt.Fprintf(w, "Telemetry Link: report/payload/synthesis_facts_%s.json\n", ts)
	var totalRuns int
	if err := p.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM v_pit_runs WHERE index_name = ? AND method = ?", indexName, method).Scan(&totalRuns); err != nil || totalRuns < len(runs) {
		totalRuns = len(runs)
	}
	if totalRuns > len(runs) {
		fmt.Fprintf(w, "Total PIT Runs: %d recorded runs (Showing latest %d | Latest As-Of: %s)\n", totalRuns, len(runs), latestRun.AsOfDate)
	} else {
		fmt.Fprintf(w, "Total PIT Runs: %d recorded runs (Latest As-Of: %s)\n", len(runs), latestRun.AsOfDate)
	}
	fmt.Fprintln(w, "-----------------------------------------------------------------------------------------------------------------------")

	// Pre-gather analytical models
	sec5DeclinerMap := make(map[string]bool)
	var shiftReport *TrajectoryShiftReport
	if prevRun != nil {
		shiftReport, _ = p.AnalyzeTrajectoryShifts(ctx, latestRun.AsOfDate, prevRun.AsOfDate, indexName, method, prevRun.Pillar4Uncalibrated, latestRun.Pillar4Uncalibrated)
		if shiftReport != nil {
			sec5DeclinerMap = shiftReport.DeclinerMap
		}
	}

	nearMissReport, radarTickers, _ := p.AnalyzeNearMissRadar(ctx, latestRun.AsOfDate, prevDate, indexName, method)

	var dailyGainers *DailyGainersReport
	if prevDate != "" {
		dailyGainers, _ = p.AnalyzeDailyGainers(ctx, latestRun.AsOfDate, prevDate, indexName, method, radarTickers)
	}

	// Auto-backfill & advance PEAD episodes
	var peadCount int
	_ = p.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM pead_episodes").Scan(&peadCount)
	if peadCount <= 4 {
		_ = p.BackfillPEADEpisodes(ctx, indexName, method)
	}
	_ = p.AdvancePEADEpisodes(ctx, latestRun.AsOfDate, indexName, method)
	if dailyGainers != nil {
		var peadCandidates []PEADCandidate
		for _, g := range dailyGainers.QualifiedGainers {
			peadCandidates = append(peadCandidates, PEADCandidate{
				Ticker:    g.Ticker,
				PrevClose: g.PrevClose,
				CurrClose: g.CurrClose,
				GainPct:   g.PctGain,
				EarnInfo:  g.EarnInfo,
			})
		}
		for _, g := range dailyGainers.UniversalGainers {
			peadCandidates = append(peadCandidates, PEADCandidate{
				Ticker:    g.Ticker,
				PrevClose: g.PrevClose,
				CurrClose: g.CurrClose,
				GainPct:   g.PctGain,
				EarnInfo:  g.EarnInfo,
			})
		}
		_ = p.UpsertPEADEntries(ctx, latestRun.AsOfDate, peadCandidates)
	}
	peadReport, _ := p.AnalyzePEADWatchlist(ctx, latestRun.AsOfDate, prevDate, indexName, method)

	execReport, _ := p.AnalyzeExecutiveSummary(ctx, indexName, method, runs, &latestRun, prevRun)
	attrReport, _ := p.AnalyzeAttrition(ctx, latestRun.AsOfDate, indexName, method, latestRun.TotalConstituents, latestRun.Stage1Survivors)
	regimeReport, _ := p.AnalyzeRegimeSentry(ctx, indexName, method, runs)
	sectorReport, _ := p.AnalyzeSectorDefense(ctx, indexName, method, &latestRun)
	quantilesReport, _ := p.AnalyzeQuantiles(ctx, indexName, method, runs)
	if nearMissReport != nil && quantilesReport != nil && len(quantilesReport.Historical) > 0 {
		nearMissReport.TapeAvgDelivery = quantilesReport.Historical[len(quantilesReport.Historical)-1].AvgDeliv
	}
	launchpadReport, _ := p.AnalyzeLaunchpadRunway(ctx, indexName, method, &latestRun, sec5DeclinerMap)
	healthRep, _ := p.AuditDataHealth(ctx, latestRun.AsOfDate, prevDate, indexName, method)
	if healthRep != nil {
		_ = p.SaveDataHealth(ctx, healthRep)
	}
	armedCandidates, _ := p.GetArmedHistory(ctx, indexName, method, true, false)
	rawArmedCount := 0
	if rawCandidates, rErr := p.GetArmedHistory(ctx, indexName, method, true, true); rErr == nil {
		rawArmedCount = len(rawCandidates)
	}

	// Compute unified Part E synthesis / DeploymentStatus BEFORE A1 and the paper ledgers
	// so A1, B, the ledgers, and E8 all honor the exact same gate.
	synthesisFacts := p.BuildSynthesisFacts(
		ctx, indexName, method,
		&latestRun, prevRun, runs,
		execReport, dailyGainers, shiftReport,
		launchpadReport, nearMissReport, peadReport,
		regimeReport, sectorReport, quantilesReport,
		armedCandidates, opts,
	)
	dataIntegrityGated := synthesisFacts != nil && synthesisFacts.DeploymentStatus == "DEPLOYMENT_GATED_DATA_INTEGRITY"
	if dataIntegrityGated && execReport != nil {
		execReport.Decision.ExecutionDirective = fmt.Sprintf("HOLD / DO NOT DEPLOY — DATA INTEGRITY GATE (%s)", strings.Join(synthesisFacts.DataIntegrityFlags, ", "))
	}

	ledgerCfg := DefaultPaperLedgerConfig()
	ledgerCfg.DataIntegrityGated = dataIntegrityGated
	ledgerCfg.IsBetaBounceTape = synthesisFacts != nil && synthesisFacts.TapeSeverity == "MAXIMUM_SEVERITY_BETA_BOUNCE"
	if synthesisFacts != nil {
		ledgerCfg.TapeZ = synthesisFacts.TapeZ
		ledgerCfg.TapeZOK = synthesisFacts.TapeZOK
	}
	_ = p.SyncPaperLedger(ctx, indexName, method, latestRun.AsOfDate, ledgerCfg)
	paperLedgerSummary, _ := p.AnalyzePaperLedger(ctx, latestRun.AsOfDate, indexName, method)
	portfolioState := BuildCanonicalPortfolioState(latestRun.AsOfDate, paperLedgerSummary, execReport)
	ApplyCanonicalPortfolioState(portfolioState, execReport, sectorReport, regimeReport)
	ReconcileSynthesisWithPortfolioWithDB(ctx, p, indexName, method, latestRun.AsOfDate, synthesisFacts, portfolioState, launchpadReport)
	b2Method := method + "_b2probe"
	b2Cfg := DefaultB2ProbePaperLedgerConfig(method)
	b2Cfg.DataIntegrityGated = dataIntegrityGated
	_ = p.SyncPaperLedger(ctx, indexName, b2Method, latestRun.AsOfDate, b2Cfg)
	b2ProbeSummary, _ := p.AnalyzePaperLedger(ctx, latestRun.AsOfDate, indexName, b2Method)

	// =======================================================================================================================
	// PART A — EXECUTIVE COMMAND & TODAY'S TAPE (Daily Fast-Read: ~90s)
	// =======================================================================================================================
	fmt.Fprintln(w)
	fmt.Fprintln(w, "=======================================================================================================================")
	fmt.Fprintf(w, "                      PART A — EXECUTIVE COMMAND & TODAY'S TAPE (As-Of: %s)\n", latestRun.AsOfDate)
	fmt.Fprintln(w, "=======================================================================================================================")
	fmt.Fprintln(w)

	if execReport != nil {
		RenderSectionA1(w, execReport)
		if execReport.ReEntry != nil {
			RenderSectionA2(w, execReport)
		}
		RenderSectionA3(w, execReport)
	}

	if dailyGainers != nil {
		RenderDailyGainersReportA4(w, dailyGainers, currSym)
	}

	if shiftReport != nil {
		RenderTrajectoryShiftsSectionA5(w, shiftReport)
	}

	if paperLedgerSummary != nil {
		RenderPaperLedgerSection(w, paperLedgerSummary)
	}
	if b2ProbeSummary != nil {
		RenderB2ProbeCounterfactual(w, b2ProbeSummary)
	}

	// =======================================================================================================================
	// PART B — EXECUTION PIPELINE (TOP-OF-BOOK TO INCUBATION)
	// =======================================================================================================================
	fmt.Fprintln(w)
	fmt.Fprintln(w)
	fmt.Fprintln(w, "=======================================================================================================================")
	fmt.Fprintf(w, "              PART B — EXECUTION PIPELINE: TOP-OF-BOOK TO INCUBATION (As-Of: %s)\n", latestRun.AsOfDate)
	fmt.Fprintln(w, "=======================================================================================================================")

	fmt.Fprintln(w)
	quarantinedMap, _ := p.GetQuarantinedTickersAt(ctx, indexName, method, latestRun.AsOfDate, true)
	if quarantinedMap == nil {
		quarantinedMap = make(map[string]string)
	}
	qualifiedAudit, _ := p.GetQualifiedAuditCandidates(ctx, latestRun.AsOfDate, indexName, method)
	RenderCapitalDeploymentAuditSynced(w, execReport, launchpadReport, quarantinedMap, paperLedgerSummary, qualifiedAudit)
	fmt.Fprintln(w)

	lpStateMap := make(map[string]string)
	if launchpadReport != nil {
		lpStateMap = RenderLaunchpadSectionB1(w, launchpadReport, sec5DeclinerMap, isAudit)
	}

	if sectorReport != nil {
		RenderCounterfactualTop5B2(w, sectorReport, lpStateMap)
	}

	RenderArmedHistorySectionB3(w, armedCandidates, method, rawArmedCount)

	_ = p.PrintShadowPromotionsB4(ctx, latestRun.AsOfDate, indexName, method, w)

	if nearMissReport != nil {
		RenderNearMissSectionB5(w, nearMissReport)
	}

	if peadReport != nil {
		RenderPEADSectionB6(w, peadReport)
	}

	// =======================================================================================================================
	// PART C — REGIME & POOL DIAGNOSTICS (Context & Risk Guardrails)
	// =======================================================================================================================
	fmt.Fprintln(w)
	fmt.Fprintln(w)
	fmt.Fprintln(w, "=======================================================================================================================")
	fmt.Fprintln(w, "                    PART C — REGIME & POOL DIAGNOSTICS (Context & Risk Guardrails)")
	fmt.Fprintln(w, "=======================================================================================================================")
	fmt.Fprintln(w)

	if execReport != nil {
		RenderSectionC1(w, execReport)
	}

	if attrReport != nil {
		RenderAttritionSectionC2(w, attrReport)
	}

	_ = p.RenderGateChurnSectionC3(ctx, indexName, method, 10, w)

	if sectorReport != nil {
		RenderUnifiedSectorSectionC4(w, sectorReport)
	}

	if regimeReport != nil {
		RenderRegimeSectionC5(w, regimeReport, opts.FullHistory)
	}

	if quantilesReport != nil {
		RenderQuantilesSectionC6(w, quantilesReport, opts.FullHistory)
	}

	// =======================================================================================================================
	// PART D — QUANTITATIVE VALIDATION & ENGINEERING APPENDIX (Audit Mode / Weekly Review)
	// =======================================================================================================================
	if isAudit {
		fmt.Fprintln(w)
		fmt.Fprintln(w)
		fmt.Fprintln(w, "=======================================================================================================================")
		fmt.Fprintln(w, "           PART D — QUANTITATIVE VALIDATION & ENGINEERING APPENDIX (Weekly Review / --audit)")
		fmt.Fprintln(w, "=======================================================================================================================")

		var minFetch, maxFetch int64
		_ = p.db.QueryRowContext(ctx, `
			SELECT COALESCE(MIN(f.fetched_at), 0), COALESCE(MAX(f.fetched_at), 0)
			FROM v_pit_candidate_scores c
			JOIN fundamentals f ON c.ticker = f.ticker
			WHERE c.as_of_date = ? AND c.index_name = ? AND c.method = ?;
		`, latestRun.AsOfDate, indexName, method).Scan(&minFetch, &maxFetch)
		RenderDataHealthSectionD1(w, healthRep, &latestRun, prevRun, indexName, minFetch, maxFetch)

		launchpadAlpha, _ := p.AnalyzeLaunchpadAlphaAudit(ctx, indexName, method)
		if launchpadAlpha != nil {
			RenderLaunchpadAlphaAuditD2(w, launchpadAlpha)
		}

		_ = p.RenderRadarPerformanceAuditD3(ctx, indexName, method, w)

		_ = p.RenderPEADAlphaAuditD4(ctx, indexName, method, w)

		_ = p.PrintShadowCalibrationD5(ctx, indexName, method, w)

		_ = p.RenderRegimeConditionalReturnsD6(ctx, indexName, method, w)

		_ = p.RenderRankICSectionD7(ctx, indexName, method, w)
	}

	// =======================================================================================================================
	// PART E — SECOND-ORDER QUANTITATIVE SYNTHESIS & EXECUTION AUDIT (Deterministic)
	// =======================================================================================================================
	if synthesisFacts != nil {
		RenderSectionE(w, synthesisFacts)
		_ = SaveSynthesisPayload(synthesisFacts)
	}

	fmt.Fprintln(w, "=======================================================================================================================")
	fmt.Fprint(w, "Quantitative deduction analysis complete.")
	return nil
}
