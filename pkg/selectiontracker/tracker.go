package selectiontracker

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/raghavkgarg/mycase/pkg/marketcal"
)

// DriverMetrics holds the structured numeric driver values recorded for a ticker
// at selection time. These are the queryable counterparts to the human-formatted
// AdditionDrivers string, and feed the DuckDB `selections` table (roadmap Phase 8)
// so cross-run deltas can be computed from real numbers instead of parsing text.
//
// Fields are optional: a scoring method populates only the metrics it computes
// (e.g. the US quality-momentum method has no TTM growth), leaving the rest zero.
type DriverMetrics struct {
	TTMGrowth   float64 // trailing-twelve-month earnings/sales growth (fraction)
	RevenueCAGR float64 // multi-year revenue CAGR (fraction)
	DSODelta    float64 // change in days-sales-outstanding
	RSI         float64 // 14-day relative strength index
	Momentum1Y  float64 // 12-month price momentum (fraction)
	FCFYield    float64 // free cash flow / market cap (fraction)
	ROIC        float64 // return on invested capital (fraction)
	FairPrice   float64 // intrinsic fair price per share
	UpsidePct   float64 // (FairPrice - CMP) / CMP * 100
	MOSVerdict  string  // DEEPLY_UNDERVALUED, UNDERVALUED, etc.
}

// Tracker records the lifecycle of tickers during the selection process.
type Tracker struct {
	FetchFailures       map[string]string        // ticker -> fetch failure reason
	SafetyReasons       map[string]string        // ticker -> reason
	ScoreThresholdDrops map[string]string        // ticker -> reason
	RawScores           map[string]float64       // ticker -> raw score
	EffectiveScores     map[string]float64       // ticker -> effective score (raw * regime)
	RawRanks            map[string]int           // ticker -> 1-based rank
	SectorCapDrops      map[string]string        // ticker -> explanation
	CooldownDrops       map[string]string        // ticker -> explanation (anti-churn cooldown block)
	HysteresisDrops     map[string]string        // ticker -> explanation
	SelectedReasons     map[string]string        // ticker -> explanation
	AdditionDrivers     map[string]string        // ticker -> positive driver summary
	DriverValues        map[string]DriverMetrics // ticker -> structured numeric drivers
	ResultDates         map[string]string        // ticker -> "24-04-26 ->  25-06-26"
	InitialCount        int
	RegimeMultiplier    float64
	RawRegimeMultiplier float64
	BasedOn             string
}

// New initializes and returns a new Tracker instance.
func New() *Tracker {
	return &Tracker{
		FetchFailures:       make(map[string]string),
		SafetyReasons:       make(map[string]string),
		ScoreThresholdDrops: make(map[string]string),
		RawScores:           make(map[string]float64),
		EffectiveScores:     make(map[string]float64),
		RawRanks:            make(map[string]int),
		SectorCapDrops:      make(map[string]string),
		CooldownDrops:       make(map[string]string),
		HysteresisDrops:     make(map[string]string),
		SelectedReasons:     make(map[string]string),
		AdditionDrivers:     make(map[string]string),
		DriverValues:        make(map[string]DriverMetrics),
		ResultDates:         make(map[string]string),
		RegimeMultiplier:    1.0,
		RawRegimeMultiplier: -1.0,
	}
}

// RecordFetchFailure saves an upstream data fetch error reason.
func (t *Tracker) RecordFetchFailure(ticker, reason string) {
	t.FetchFailures[ticker] = reason
}

// RecordSafetyDrop saves a hard filter rejection reason.
func (t *Tracker) RecordSafetyDrop(ticker, reason string) {
	t.SafetyReasons[ticker] = reason
}

// RecordScoreThresholdDrop saves a regime score cutoff rejection reason.
func (t *Tracker) RecordScoreThresholdDrop(ticker, reason string) {
	t.ScoreThresholdDrops[ticker] = reason
}

// RecordRawScore saves the raw score and rank for a ticker that passed safety filters.
func (t *Tracker) RecordRawScore(ticker string, score float64, rank int) {
	t.RawScores[ticker] = score
	t.EffectiveScores[ticker] = score * t.RegimeMultiplier
	t.RawRanks[ticker] = rank
}

// RecordScore saves both raw and effective score for a ticker.
func (t *Tracker) RecordScore(ticker string, rawScore, effectiveScore float64, rank int) {
	t.RawScores[ticker] = rawScore
	t.EffectiveScores[ticker] = effectiveScore
	t.RawRanks[ticker] = rank
}

// RecordSectorCapDrop logs that a ticker was dropped because of sector caps.
func (t *Tracker) RecordSectorCapDrop(ticker, sector string, higherTickers []string) {
	fillers := strings.Join(higherTickers, ", ")
	t.SectorCapDrops[ticker] = fmt.Sprintf("Sector cap for '%s' exceeded (%d/%d slots filled by %s)", sector, len(higherTickers), len(higherTickers), fillers)
}

// RecordCooldownDrop logs that a candidate ticker was blocked by the anti-churn re-entry cooldown window.
func (t *Tracker) RecordCooldownDrop(ticker, reason string) {
	t.CooldownDrops[ticker] = reason
}

// RecordHysteresisDrop logs rejection during top N and hysteresis evaluation.
func (t *Tracker) RecordHysteresisDrop(ticker string, rank, topN, bufferLimit int, isExisting bool) {
	if isExisting {
		if rank <= bufferLimit {
			t.HysteresisDrops[ticker] = fmt.Sprintf("Removed: Rank %d displaced from buffer by higher-ranked new candidate", rank)
		} else {
			t.HysteresisDrops[ticker] = fmt.Sprintf("Removed: Rank %d fell below hysteresis buffer limit (%d)", rank, bufferLimit)
		}
	} else {
		if rank <= topN {
			t.HysteresisDrops[ticker] = "Not added: portfolio full (slots filled by existing holdings retained via hysteresis)"
		} else {
			t.HysteresisDrops[ticker] = fmt.Sprintf("Not added: Rank %d fell below selection cutoff (Top %d)", rank, topN)
		}
	}
}

// RecordHysteresisDropWithReason logs an explicit rejection explanation for a hysteresis drop.
func (t *Tracker) RecordHysteresisDropWithReason(ticker string, reason string) {
	t.HysteresisDrops[ticker] = reason
}

// RecordAdditionDriver logs key positive metric drivers for new additions or selected stocks.
func (t *Tracker) RecordAdditionDriver(ticker, driverSummary string) {
	t.AdditionDrivers[ticker] = driverSummary
}

// RecordDriverMetrics stores the structured numeric driver values for a ticker,
// the machine-readable companion to the RecordAdditionDriver summary string.
func (t *Tracker) RecordDriverMetrics(ticker string, m DriverMetrics) {
	t.DriverValues[ticker] = m
}

// RecordSelected logs that a ticker was selected and specifies why.
func (t *Tracker) RecordSelected(ticker string, rank, limit int, isExisting bool) {
	if isExisting {
		t.SelectedReasons[ticker] = fmt.Sprintf("Retained via hysteresis (Rank %d <= %d)", rank, limit)
	} else {
		t.SelectedReasons[ticker] = fmt.Sprintf("New addition (Rank %d)", rank)
	}
}

// SelectionFunnel structurally models and validates exact constituent conservation across funnel stages.
type SelectionFunnel struct {
	DataFetchFailed  []string `json:"data_fetch_failed"`
	Stage1Eliminated []string `json:"stage1_eliminated"`
	Stage1Survivors  []string `json:"stage1_survivors"`
	RegimeRejected   []string `json:"regime_rejected"`
	SectorCapped     []string `json:"sector_capped"`
	CooldownBlocked  []string `json:"cooldown_blocked"`
	RankLimited      []string `json:"rank_limited"`
	FinalSelected    []string `json:"final_selected"`
	InitialPool      int      `json:"initial_pool"`
}

// Validate asserts that every Stage-1 survivor is strictly accounted for.
func (f SelectionFunnel) Validate() error {
	totalAccounted := len(f.RegimeRejected) + len(f.SectorCapped) + len(f.CooldownBlocked) + len(f.RankLimited) + len(f.FinalSelected)
	if totalAccounted != len(f.Stage1Survivors) {
		return fmt.Errorf("funnel conservation mismatch: %d accounted (RegimeRejected:%d + SectorCapped:%d + CooldownBlocked:%d + RankLimited:%d + FinalSelected:%d) vs %d Stage-1 survivors",
			totalAccounted, len(f.RegimeRejected), len(f.SectorCapped), len(f.CooldownBlocked), len(f.RankLimited), len(f.FinalSelected), len(f.Stage1Survivors))
	}
	if f.InitialPool > 0 {
		stage1Accounted := len(f.DataFetchFailed) + len(f.Stage1Eliminated) + len(f.Stage1Survivors)
		if stage1Accounted != f.InitialPool {
			return fmt.Errorf("initial pool conservation mismatch: %d accounted (FetchFailed:%d + Stage1Eliminated:%d + Stage1Survivors:%d) vs %d InitialPool",
				stage1Accounted, len(f.DataFetchFailed), len(f.Stage1Eliminated), len(f.Stage1Survivors), f.InitialPool)
		}
	}
	return nil
}

// BuildFunnel constructs and validates the selection funnel from tracker state.
func (t *Tracker) BuildFunnel() (SelectionFunnel, error) {
	var survivors []string
	for sym := range t.RawScores {
		survivors = append(survivors, sym)
	}

	var fetchFailed []string
	for sym := range t.FetchFailures {
		fetchFailed = append(fetchFailed, sym)
	}

	var stage1Elim []string
	for sym := range t.SafetyReasons {
		stage1Elim = append(stage1Elim, sym)
	}

	var regimeRej, sectorCap, cdBlocked, rankLim, finalSel []string
	for sym := range t.ScoreThresholdDrops {
		regimeRej = append(regimeRej, sym)
	}
	for sym := range t.SectorCapDrops {
		sectorCap = append(sectorCap, sym)
	}
	for sym := range t.CooldownDrops {
		cdBlocked = append(cdBlocked, sym)
	}
	for sym := range t.HysteresisDrops {
		rankLim = append(rankLim, sym)
	}
	for sym := range t.SelectedReasons {
		finalSel = append(finalSel, sym)
	}

	f := SelectionFunnel{
		InitialPool:      t.InitialCount,
		DataFetchFailed:  fetchFailed,
		Stage1Eliminated: stage1Elim,
		Stage1Survivors:  survivors,
		RegimeRejected:   regimeRej,
		SectorCapped:     sectorCap,
		CooldownBlocked:  cdBlocked,
		RankLimited:      rankLim,
		FinalSelected:    finalSel,
	}
	return f, f.Validate()
}

type parsedDriverMetrics struct {
	ttmGrowth string
	cagr3y    string
	roce      string
	instStake string
	forwardPE string
	fcfYield  string
	isMulti   bool
	isValue   bool
}

func extractMetricBetween(s, startStr, endStr string) string {
	_, after, ok := strings.Cut(s, startStr)
	if !ok {
		return ""
	}
	sub := after
	before0, _, ok0 := strings.Cut(sub, endStr)
	if !ok0 {
		return strings.TrimSpace(sub)
	}
	return strings.TrimSpace(before0)
}

func parseDriverString(s string) parsedDriverMetrics {
	var m parsedDriverMetrics
	if strings.Contains(s, "TTM Growth:") {
		m.isMulti = true
		m.ttmGrowth = extractMetricBetween(s, "TTM Growth: ", "%")
		m.cagr3y = extractMetricBetween(s, "(3Y: ", "%")
		m.roce = extractMetricBetween(s, "ROCE: ", "%")
		m.instStake = extractMetricBetween(s, "Inst Stake: ", "%")
	} else if strings.Contains(s, "Forward PE:") {
		m.isValue = true
		m.forwardPE = extractMetricBetween(s, "Forward PE: ", ",")
		m.fcfYield = extractMetricBetween(s, "FCF Yield: ", "%")
		m.instStake = extractMetricBetween(s, "Inst Stake: ", "%")
	}
	return m
}

func formatValOrDelta(prevVal, currVal, unit string) string {
	if currVal == "" {
		return ""
	}
	if prevVal == "" || prevVal == currVal {
		return currVal + unit
	}
	return prevVal + unit + " -> " + currVal + unit
}

func formatDriverDelta(prevStr, currStr string) string {
	if currStr == "" || prevStr == "" || prevStr == currStr {
		return ""
	}
	p := parseDriverString(prevStr)
	c := parseDriverString(currStr)

	if c.isMulti && p.isMulti {
		if p.ttmGrowth == c.ttmGrowth && p.cagr3y == c.cagr3y && p.roce == c.roce && p.instStake == c.instStake {
			return ""
		}
		ttmStr := formatValOrDelta(p.ttmGrowth, c.ttmGrowth, "%")
		cagrStr := formatValOrDelta(p.cagr3y, c.cagr3y, "%")
		roceStr := formatValOrDelta(p.roce, c.roce, "%")
		instStr := formatValOrDelta(p.instStake, c.instStake, "%")
		return fmt.Sprintf("TTM Growth: %s (3Y: %s), ROCE: %s, Inst Stake: %s", ttmStr, cagrStr, roceStr, instStr)
	}

	if c.isValue && p.isValue {
		if p.forwardPE == c.forwardPE && p.fcfYield == c.fcfYield && p.instStake == c.instStake {
			return ""
		}
		peStr := formatValOrDelta(p.forwardPE, c.forwardPE, "")
		fcfStr := formatValOrDelta(p.fcfYield, c.fcfYield, "%")
		instStr := formatValOrDelta(p.instStake, c.instStake, "%")
		return fmt.Sprintf("Forward PE: %s, FCF Yield: %s, Inst Stake: %s", peStr, fcfStr, instStr)
	}

	return ""
}

// RecordResultDates logs the quarterly result dates (prev -> coming) for a ticker.
func (t *Tracker) RecordResultDates(ticker, dates string) {
	t.ResultDates[ticker] = dates
}

// SaveReport generates a structured selection reasons report in the report/ folder.
//
// identity is the canonical "<name>_<method>" path token (built by the caller via
// stockpicker.PickIdentity) that names the report directory; keeping its
// construction in the caller means the writer here and the cached-run reader in
// the command layer always agree on the path. displayName is the human-facing
// label printed in the report header ("Index/File:").
//
// prevDrivers maps ticker → previous-run driver summary string, sourced by the
// caller from the structured DuckDB selections history (cache.GetPreviousSelections)
// rather than by re-parsing the prior text report. It may be nil (e.g. first run),
// in which case cross-run driver deltas degrade to showing current values only.
func (t *Tracker) SaveReport(identity, displayName, method string, existingHoldings map[string]float64, sectors map[string]string, sources map[string]string, fieldSources map[string]map[string]string, weights map[string]float64, resultDates map[string]string, prevDrivers map[string]string) error {
	reportDir := filepath.Join("report", identity, "executions")
	if err := os.MkdirAll(reportDir, 0755); err != nil {
		return fmt.Errorf("failed to create report directory: %w", err)
	}

	dateStr := time.Now().Format("20060102")
	outPath := filepath.Join(reportDir, fmt.Sprintf("%s_01_selection_reasons.txt", dateStr))

	// Previous-run driver strings come from the structured selections history
	// (passed in by the caller); nil is fine for a first run.
	prevDriversMap := prevDrivers
	if prevDriversMap == nil {
		prevDriversMap = make(map[string]string)
	}

	f, err := os.Create(outPath)
	if err != nil {
		return fmt.Errorf("failed to create explanation file: %w", err)
	}
	defer f.Close()

	// Compute summary statistics
	selectedCount := len(t.SelectedReasons)
	safetyCount := len(t.SafetyReasons)
	scoreCutoffCount := len(t.ScoreThresholdDrops)
	sectorCapCount := len(t.SectorCapDrops)
	hysteresisCount := len(t.HysteresisDrops)
	passedSafetyCount := t.InitialCount - safetyCount

	var writers []io.Writer = []io.Writer{f, os.Stdout}
	multiW := io.MultiWriter(writers...)

	writeLine := func(format string, args ...any) {
		fmt.Fprintf(multiW, format, args...)
	}

	writeLine("\n====================================================================\n")
	writeLine("             Stock Selection & Rejection Explanation Report\n")
	writeLine("====================================================================\n")
	writeLine("Index/File:       %s\n", displayName)
	writeLine("Strategy Preset:  %s\n", method)
	basedOnStr := t.BasedOn
	if basedOnStr == "" {
		basedOnStr = marketcal.NSE.LastSettledEOD(time.Now()).Format("2006-01-02 15:04:05 MST")
	}
	writeLine("Based on:         %s\n", basedOnStr)
	writeLine("Generated:        %s\n", time.Now().Format("2006-01-02 15:04:05 MST"))
	writeLine("====================================================================\n\n")

	writeLine("--- SUMMARY ---\n")
	writeLine("Initial pool size:                     %d constituents\n", t.InitialCount)
	writeLine("Passed Stage 1 Safety/Hard Filters:    %d stocks\n", passedSafetyCount)
	writeLine("Eliminated by Stage 1 Safety Filters:  %d stocks\n", safetyCount)
	if scoreCutoffCount > 0 {
		writeLine("Eliminated by Regime Score Cutoff:     %d stocks\n", scoreCutoffCount)
	}
	writeLine("Eliminated by Sector Caps:             %d stocks\n", sectorCapCount)
	writeLine("Eliminated by Rank Limits:             %d stocks\n", hysteresisCount)
	writeLine("Final Selected Stocks:                 %d stocks\n\n", selectedCount)

	// 1. Selected Stocks Section
	writeLine("===================================================================================================================================\n")
	writeLine("                                               SELECTED STOCKS\n")
	writeLine("===================================================================================================================================\n")
	if len(t.SelectedReasons) == 0 {
		writeLine("No stocks were selected.\n")
	} else {
		type selectedRow struct {
			ticker         string
			reason         string
			rawScore       float64
			effectiveScore float64
			rank           int
		}
		var sRows []selectedRow
		for ticker, reason := range t.SelectedReasons {
			rawS := t.RawScores[ticker]
			effS := t.EffectiveScores[ticker]
			if effS == 0 && rawS > 0 && t.RegimeMultiplier > 0 {
				effS = rawS * t.RegimeMultiplier
			}
			sRows = append(sRows, selectedRow{
				ticker:         ticker,
				rawScore:       rawS,
				effectiveScore: effS,
				rank:           t.RawRanks[ticker],
				reason:         reason,
			})
		}
		sort.Slice(sRows, func(i, j int) bool {
			return sRows[i].rank < sRows[j].rank
		})

		writeLine("%-16s | %-20s | %-12s | %-9s | %-9s | %-8s | %-14s | %-21s | %s\n", "Ticker", "Sector", "Source", "Raw Score", "Eff Score", "Raw Rank", "Weight Decided", "Result Prev -> Coming", "Selection Reason")
		writeLine("-------------------------------------------------------------------------------------------------------------------------------------------------------------------\n")
		for _, r := range sRows {
			sec := sectors[r.ticker]
			if sec == "" {
				sec = "Unknown"
			}
			src := sources[r.ticker]
			if src == "" {
				src = "unknown"
			}
			weightVal := weights[r.ticker]
			weightStr := fmt.Sprintf("%.2f%%", weightVal*100.0)
			if weightVal == 0 {
				weightStr = "0.00%"
			}

			resDates := t.ResultDates[r.ticker]
			if resDates == "" && resultDates != nil {
				resDates = resultDates[r.ticker]
			}
			if resDates == "" {
				resDates = "N/A -> N/A"
			}

			prevW, isExisting := existingHoldings[r.ticker]
			newW := weightVal
			drivers := t.AdditionDrivers[r.ticker]
			prevDrivers := prevDriversMap[r.ticker]

			driverDelta := formatDriverDelta(prevDrivers, drivers)

			var reasonStr string
			if !isExisting || prevW <= 0.00001 {
				if drivers != "" {
					reasonStr = fmt.Sprintf("New addition (Rank %d) | Drivers: %s", r.rank, drivers)
				} else {
					reasonStr = fmt.Sprintf("New addition (Rank %d)", r.rank)
				}
			} else if newW > prevW+0.0001 {
				if driverDelta != "" {
					reasonStr = fmt.Sprintf("Increased weight (%.2f%% -> %.2f%%) | Drivers: %s", prevW*100.0, newW*100.0, driverDelta)
				} else {
					reasonStr = fmt.Sprintf("Increased weight (%.2f%% -> %.2f%%)", prevW*100.0, newW*100.0)
				}
			} else if newW < prevW-0.0001 {
				if driverDelta != "" {
					reasonStr = fmt.Sprintf("Reduced weight (%.2f%% -> %.2f%%) | Drivers: %s", prevW*100.0, newW*100.0, driverDelta)
				} else {
					reasonStr = fmt.Sprintf("Reduced weight (%.2f%% -> %.2f%%)", prevW*100.0, newW*100.0)
				}
			} else {
				reasonStr = fmt.Sprintf("No Change (Retained Rank %d <= 25)", r.rank)
			}

			if note := edgarFieldNote(fieldSources[r.ticker]); note != "" {
				reasonStr = reasonStr + " | " + note
			}

			writeLine("%-16s | %-20s | %-12s | %9.1f | %9.1f | %-8d | %-14s | %-21s | %s\n", r.ticker, sec, src, r.rawScore, r.effectiveScore, r.rank, weightStr, resDates, reasonStr)
		}
	}
	writeLine("\n")

	// 2. Removed Active Holdings (Exits) Section
	writeLine("=========================================================================================================\n")
	writeLine("                               REMOVED ACTIVE HOLDINGS (EXITS)\n")
	writeLine("=========================================================================================================\n")
	var removedRows []struct {
		ticker         string
		rawScore       float64
		effectiveScore float64
		rank           int
		reason         string
	}

	for ticker := range existingHoldings {
		if _, selected := t.SelectedReasons[ticker]; !selected {
			reason := "Missing from index dataset or fetch error"
			if r, ok := t.SafetyReasons[ticker]; ok {
				reason = fmt.Sprintf("Failed safety filter: %s", r)
			} else if r, ok := t.SectorCapDrops[ticker]; ok {
				reason = fmt.Sprintf("Dropped by sector cap: %s", r)
			} else if r, ok := t.HysteresisDrops[ticker]; ok {
				reason = r
			} else if r, ok := t.ScoreThresholdDrops[ticker]; ok {
				reason = r
			}

			rawScore := 0.0
			effScore := 0.0
			rank := 999
			if s, ok := t.RawScores[ticker]; ok {
				rawScore = s
			}
			if s, ok := t.EffectiveScores[ticker]; ok {
				effScore = s
			} else if rawScore > 0 && t.RegimeMultiplier > 0 {
				effScore = rawScore * t.RegimeMultiplier
			}
			if r, ok := t.RawRanks[ticker]; ok {
				rank = r
			}

			removedRows = append(removedRows, struct {
				ticker         string
				rawScore       float64
				effectiveScore float64
				rank           int
				reason         string
			}{ticker, rawScore, effScore, rank, reason})
		}
	}

	if len(removedRows) == 0 {
		writeLine("No existing holdings were removed.\n")
	} else {
		sort.Slice(removedRows, func(i, j int) bool {
			return removedRows[i].ticker < removedRows[j].ticker
		})
		writeLine("%-16s | %-20s | %-9s | %-9s | %-8s | %s\n", "Ticker", "Sector", "Raw Score", "Eff Score", "Raw Rank", "Exit Reason")
		writeLine("---------------------------------------------------------------------------------------------------------\n")
		for _, r := range removedRows {
			rankStr := fmt.Sprintf("%d", r.rank)
			if r.rank == 999 {
				rankStr = "N/A"
			}
			rawScoreStr := fmt.Sprintf("%9.1f", r.rawScore)
			effScoreStr := fmt.Sprintf("%9.1f", r.effectiveScore)
			if r.rank == 999 {
				rawScoreStr = "      N/A"
				effScoreStr = "      N/A"
			}
			sec := sectors[r.ticker]
			if sec == "" {
				sec = "Unknown"
			}
			writeLine("%-16s | %-20s | %s | %s | %-8s | %s\n", r.ticker, sec, rawScoreStr, effScoreStr, rankStr, r.reason)
		}
	}
	writeLine("\n")

	// 3. Rejected Candidates (Not in previous holdings, but failed caps or rankings)
	writeLine("=========================================================================================================\n")
	writeLine("                                  REJECTED NEW CANDIDATES\n")
	writeLine("=========================================================================================================\n")
	var rejectedCandidates []struct {
		ticker         string
		rawScore       float64
		effectiveScore float64
		rank           int
		reason         string
	}

	for ticker, reason := range t.SectorCapDrops {
		if _, ok := existingHoldings[ticker]; !ok {
			rawS := t.RawScores[ticker]
			effS := t.EffectiveScores[ticker]
			if effS == 0 && rawS > 0 && t.RegimeMultiplier > 0 {
				effS = rawS * t.RegimeMultiplier
			}
			rejectedCandidates = append(rejectedCandidates, struct {
				ticker         string
				rawScore       float64
				effectiveScore float64
				rank           int
				reason         string
			}{ticker, rawS, effS, t.RawRanks[ticker], reason})
		}
	}
	for ticker, reason := range t.ScoreThresholdDrops {
		if _, ok := existingHoldings[ticker]; !ok {
			rawS := t.RawScores[ticker]
			effS := t.EffectiveScores[ticker]
			if effS == 0 && rawS > 0 && t.RegimeMultiplier > 0 {
				effS = rawS * t.RegimeMultiplier
			}
			rejectedCandidates = append(rejectedCandidates, struct {
				ticker         string
				rawScore       float64
				effectiveScore float64
				rank           int
				reason         string
			}{ticker, rawS, effS, t.RawRanks[ticker], reason})
		}
	}
	for ticker, reason := range t.CooldownDrops {
		if _, ok := existingHoldings[ticker]; !ok {
			rawS := t.RawScores[ticker]
			effS := t.EffectiveScores[ticker]
			if effS == 0 && rawS > 0 && t.RegimeMultiplier > 0 {
				effS = rawS * t.RegimeMultiplier
			}
			rejectedCandidates = append(rejectedCandidates, struct {
				ticker         string
				rawScore       float64
				effectiveScore float64
				rank           int
				reason         string
			}{ticker, rawS, effS, t.RawRanks[ticker], reason})
		}
	}
	for ticker, reason := range t.HysteresisDrops {
		if _, ok := existingHoldings[ticker]; !ok {
			rawS := t.RawScores[ticker]
			effS := t.EffectiveScores[ticker]
			if effS == 0 && rawS > 0 && t.RegimeMultiplier > 0 {
				effS = rawS * t.RegimeMultiplier
			}
			rejectedCandidates = append(rejectedCandidates, struct {
				ticker         string
				rawScore       float64
				effectiveScore float64
				rank           int
				reason         string
			}{ticker, rawS, effS, t.RawRanks[ticker], reason})
		}
	}

	if len(rejectedCandidates) == 0 {
		writeLine("No new candidates were rejected.\n")
	} else {
		sort.Slice(rejectedCandidates, func(i, j int) bool {
			return rejectedCandidates[i].rank < rejectedCandidates[j].rank
		})
		writeLine("%-16s | %-20s | %-9s | %-9s | %-8s | %s\n", "Ticker", "Sector", "Raw Score", "Eff Score", "Raw Rank", "Rejection Reason")
		writeLine("---------------------------------------------------------------------------------------------------------\n")
		cutoffRank := 40
		if selectedCount+35 > cutoffRank {
			cutoffRank = selectedCount + 35
		}
		omittedCount := 0
		for _, r := range rejectedCandidates {
			if r.rank > cutoffRank {
				omittedCount++
				continue
			}
			sec := sectors[r.ticker]
			if sec == "" {
				sec = "Unknown"
			}
			writeLine("%-16s | %-20s | %9.1f | %9.1f | %-8d | %s\n", r.ticker, sec, r.rawScore, r.effectiveScore, r.rank, r.reason)
		}
		if omittedCount > 0 {
			writeLine("... and %d additional lower-ranked candidates (rank > %d) omitted\n", omittedCount, cutoffRank)
		}
	}
	writeLine("\n")

	// 4. Safety & Fundamental Exclusions
	f.WriteString("=============================================================================================\n")
	f.WriteString("                               SAFETY & FUNDAMENTAL ELIMINATIONS\n")
	f.WriteString("=============================================================================================\n")
	if len(t.SafetyReasons) == 0 {
		f.WriteString("No stocks were eliminated by safety/hard filters.\n")
	} else {
		var safetyList []string
		for ticker := range t.SafetyReasons {
			safetyList = append(safetyList, ticker)
		}
		sort.Strings(safetyList)

		fmt.Fprintf(f, "%-16s | %s\n", "Ticker", "Rejection Reason")
		fmt.Fprintf(f, "---------------------------------------------------------------------------------------------\n")
		for _, ticker := range safetyList {
			fmt.Fprintf(f, "%-16s | %s\n", ticker, t.SafetyReasons[ticker])
		}
	}
	f.WriteString("\n")
	writeLine("Selection explanation report successfully saved to %s\n\n", outPath)

	return nil
}

// edgarFieldNote formats a compact per-field provenance marker listing the
// fundamentals fields EDGAR authoritatively supplied for a ticker (Phase 10d,
// Options B1/B2). fs maps canonical field name → provider tag; only fields whose
// source is EDGAR are surfaced, since the row-level Source column already conveys
// the base provider. Returns "" when no field came from EDGAR.
//
// The tag value is either the bare "edgar" or the enriched "edgar:<filing>"
// (e.g. "edgar:10-K FY2025", Option B2). When any field carries filing detail,
// the note shows each field with its filing — "FCF (10-K FY2025)"; otherwise it
// lists bare field labels — "FCF, OCF".
//
// The field ordering is fixed (FCF, then OCF, then Net Income) so the note is
// stable across runs and diffable. Field labels are literals here rather than
// pkg/marketdata constants: selectiontracker is an L0 leaf and must not import
// another L0 package (the marketdata keys are "FreeCashflow"/"OperatingCashflow"/
// "NetIncome" — kept in sync by this comment).
func edgarFieldNote(fs map[string]string) string {
	if len(fs) == 0 {
		return ""
	}
	order := []struct{ key, label string }{
		{"FreeCashflow", "FCF"},
		{"OperatingCashflow", "OCF"},
		{"NetIncome", "NetIncome"},
	}
	var edgarFields []string
	for _, o := range order {
		tag := fs[o.key]
		if tag != "edgar" && !strings.HasPrefix(tag, "edgar:") {
			continue
		}
		if filing := strings.TrimPrefix(tag, "edgar:"); filing != "" && filing != "edgar" {
			edgarFields = append(edgarFields, fmt.Sprintf("%s (%s)", o.label, filing))
		} else {
			edgarFields = append(edgarFields, o.label)
		}
	}
	if len(edgarFields) == 0 {
		return ""
	}
	return "[source: EDGAR " + strings.Join(edgarFields, ", ") + "]"
}
