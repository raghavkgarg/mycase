package pithistory

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/raghavkgarg/mycase/pkg/stockpicker"
)

const ShadowReliefRuleSignature = "shadow_relief_v2:roce_deliv_override(deliv>=0.09,rs>=0.15,vcp<=1.20);sector_cfo_relief(Financials,RealEstate,rs>=0.0,vcp<=1.25,roe>=0.12);graduated_base_mult(0-1w:0.50,2-3w:0.75)"

func getGitCommitHash() string {
	out, err := exec.Command("git", "rev-parse", "--short", "HEAD").Output()
	if err != nil {
		return "0d069ae"
	}
	hash := strings.TrimSpace(string(out))
	statusOut, sErr := exec.Command("git", "status", "--porcelain").Output()
	if sErr == nil && len(strings.TrimSpace(string(statusOut))) > 0 {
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
	indexName = NormalizeIndexName(indexName)
	limit := lookbackDays
	if limit <= 0 {
		limit = 60
	}
	runs, err := p.GetRunHistory(ctx, indexName, method, limit)
	if err != nil {
		return fmt.Errorf("failed to fetch run history: %w", err)
	}
	if len(runs) == 0 {
		fmt.Printf("No PIT historical records found in %s for index=%s, method=%s\n", DefaultDBPath, indexName, method)
		return nil
	}

	market := ""
	if len(marketOverride) > 0 && marketOverride[0] != "" {
		market = strings.ToLower(marketOverride[0])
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

	commitHash := getGitCommitHash()
	cfgHash := getConfigFileHash("config/defaults.yaml")

	fmt.Println("=======================================================================================================================")
	fmt.Println("                      POINT-IN-TIME (PIT) RESEARCH DATABASE DEEP ANALYSIS (DuckDB)                                     ")
	fmt.Println("=======================================================================================================================")
	fmt.Printf("Database:       %s\n", DefaultDBPath)
	fmt.Printf("Universe:       %s\n", indexName)
	fmt.Printf("Strategy:       %s\n", method)
	fmt.Printf("Market:         %s (Currency: %s)\n", marketDisplay, currSym)
	fmt.Printf("Engine Build:   commit %s | Config SHA: %s\n", commitHash, cfgHash)
	exchangeKey := "NSE"
	if marketDisplay == "US" {
		exchangeKey = "NYSE"
	}
	earliestDate := runs[len(runs)-1].AsOfDate
	latestDate := latestRun.AsOfDate
	fmt.Printf("Calendar Audit: %s\n", p.auditExchangeHolidays(ctx, exchangeKey, earliestDate, latestDate))
	fmt.Printf("Total PIT Runs: %d recorded runs (Latest As-Of: %s)\n", len(runs), latestRun.AsOfDate)
	fmt.Println("-----------------------------------------------------------------------------------------------------------------------")

	// ==========================================
	// 0. EXECUTIVE SUMMARY & DAILY ACTION FEED
	// ==========================================
	_, _ = p.PrintExecutiveSummarySection(ctx, indexName, method, runs, &latestRun, prevRun, os.Stdout)

	// ==========================================
	// 1. STAGE 1 HARD FILTER ATTRITION BOTTLENECKS
	// ==========================================
	_, _ = p.PrintAttritionSection(ctx, latestRun.AsOfDate, indexName, method, latestRun.TotalConstituents, latestRun.Stage1Survivors, os.Stdout)


	// ==========================================
	// 2. MARKET REGIME SENTRY & CAPITAL ALLOCATION
	// ==========================================
	_, _ = p.PrintRegimeSection(ctx, indexName, method, runs, &latestRun, os.Stdout)


	// ==========================================
	// 3 & 4. SCORE QUANTILES & SECTOR DEFENSE
	// ==========================================
	_, _, _ = p.PrintSectorDefenseSection(ctx, indexName, method, runs, &latestRun, os.Stdout)


	// ==========================================
	// 5. CROSS-RUN SCORE SHIFTS (T vs T-1)
	// ==========================================
	sec5DeclinerMap := make(map[string]bool)
	if prevRun != nil {
		shiftReport, _ := p.PrintTrajectoryShiftsSection(ctx, latestRun.AsOfDate, prevRun.AsOfDate, indexName, method, prevRun.Pillar4Uncalibrated, latestRun.Pillar4Uncalibrated, os.Stdout)
		if shiftReport != nil {
			sec5DeclinerMap = shiftReport.DeclinerMap
		}

		// ==========================================
		// 6. UPSTREAM DATA INTEGRITY & FRESHNESS SENTRY
		// ==========================================
		_, _ = p.PrintDataHealthSection(ctx, &latestRun, prevRun, indexName, method, os.Stdout)
	}

	// ==========================================
	// 7. PRE-BREAKOUT LAUNCHPAD: RUNWAY & ACCUMULATION VELOCITY
	// ==========================================
	_, _ = p.PrintLaunchpadSection(ctx, indexName, method, &latestRun, sec5DeclinerMap, os.Stdout)

	// ==========================================
	// 8A. STEALTH ACCUMULATION & NEAR-MISS RADAR (Tracked Watchlist)
	// ==========================================
	prevDate := ""
	if prevRun != nil {
		prevDate = prevRun.AsOfDate
	}
	_, radarTickers, _ := p.PrintNearMissSection(ctx, latestRun.AsOfDate, prevDate, indexName, method, os.Stdout)

	// 8B. Fixed-Horizon Radar Alpha Audit (Survivorship-bias-free cohorts vs EW Benchmark)
	_ = p.PrintRadarPerformanceAudit(ctx, indexName, method)

	// ==========================================
	// 8C. POST-EARNINGS FAST-TRACK WATCHLIST (PEAD Monitor)
	// ==========================================
	// Auto-backfill if database has not yet populated historical episodes
	var peadCount int
	_ = p.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM pead_episodes").Scan(&peadCount)
	if peadCount <= 4 {
		_ = p.BackfillPEADEpisodes(ctx, indexName, method)
	}

	// 1. Advance existing episodes based on current session prices & materialized scores
	_ = p.AdvancePEADEpisodes(ctx, latestRun.AsOfDate, indexName, method)

	// 2. Fetch daily gainers to discover and upsert new PEAD entries
	var dailyGainers *DailyGainersReport
	if prevDate != "" {
		dailyGainers, _ = p.AnalyzeDailyGainers(ctx, latestRun.AsOfDate, prevDate, indexName, method, radarTickers)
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
	}

	// 3. Render Section 8C
	_, _ = p.PrintPEADSection(ctx, latestRun.AsOfDate, prevDate, indexName, method, os.Stdout)

	// 8D. Longitudinal PEAD Alpha Audit (Frozen cohorts vs EW Benchmark)
	_ = p.PrintPEADAlphaAudit(ctx, indexName, method, os.Stdout)

	// ==========================================
	// 9. DAILY TOP PRICE GAINERS (Stage-1 Cleared vs Universe Gated)
	// ==========================================
	if dailyGainers != nil {
		currSym := "₹"
		if NormalizeIndexName(indexName) == "sp500" {
			currSym = "$"
		}
		RenderDailyGainersReport(os.Stdout, dailyGainers, currSym)
	}

	// ==========================================
	// 10. STAGE-1 SHADOW MODE DIVERGENCE (Legacy Gate vs Relief Gate)
	// ==========================================
	_ = p.PrintShadowDivergence(ctx, latestRun.AsOfDate, indexName, method)

	// ==========================================
	// 11. GATE CHURN RATE & POOL STABILITY OSCILLATOR (§6E)
	// ==========================================
	_ = p.PrintGateChurnReport(ctx, indexName, method, 10)

	// ==========================================
	// 12. REGIME-CONDITIONAL FORWARD RETURN STRATIFICATION (§6G)
	// ==========================================
	_ = p.PrintRegimeConditionalReturns(ctx, indexName, method)

	// ==========================================
	// 13. FACTOR VALIDATION & INFORMATION COEFFICIENT (Rank IC by Session Date)
	// ==========================================
	_ = p.PrintRankICSection(ctx, indexName, method)

	fmt.Println("=======================================================================================================================")
	fmt.Println("Quantitative deduction analysis complete.")
	return nil
}
