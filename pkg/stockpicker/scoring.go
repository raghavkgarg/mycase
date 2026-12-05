package stockpicker

import (
	"context"
	"encoding/csv"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/raghavkgarg/mycase/pkg/config"
	"github.com/raghavkgarg/mycase/pkg/marketdata"
	"github.com/raghavkgarg/mycase/pkg/optimizer"
	"github.com/raghavkgarg/mycase/pkg/selectiontracker"
	"github.com/raghavkgarg/mycase/pkg/yfinance"
)

// ScoreMultibagger computes a 100-point relative scoring matrix for multibagger candidates.
func ScoreMultibagger(
	ctx context.Context,
	activeKeys []string,
	fundamentals map[string]yfinance.Fundamentals,
	fullHistory map[string]*yfinance.HistoricalData,
	hardFilters *config.HardFilters,
) map[string]float64 {
	slog.InfoContext(ctx, "score.multibagger_start", "candidates", len(activeKeys))

	// Fetch 1-year benchmark prices for Relative Strength calculation
	benchSym := GetBenchmarkSymbolForIndex("", activeKeys)
	benchmark1y, bErr := yfinance.FetchHistoricalPrices(ctx, benchSym, "1y")
	bench1yReturn := 0.0
	if bErr == nil && len(benchmark1y) >= 2 {
		bench1yReturn = (benchmark1y[len(benchmark1y)-1] - benchmark1y[0]) / benchmark1y[0]
	} else {
		slog.WarnContext(ctx, "score.benchmark_1y_failed", "err", bErr, "fallback_return", 0.0)
	}

	// Raw indicators for normalization
	revAccGaps := make(map[string]float64)
	atExpansions := make(map[string]float64)
	pegs := make(map[string]float64)
	roces := make(map[string]float64)
	vIntensities := make(map[string]float64)
	rs52ws := make(map[string]float64)

	minRevAcc, maxRevAcc := math.MaxFloat64, -math.MaxFloat64
	minAtExp, maxAtExp := math.MaxFloat64, -math.MaxFloat64
	minPeg, maxPeg := math.MaxFloat64, -math.MaxFloat64
	minRoce, maxRoce := math.MaxFloat64, -math.MaxFloat64
	minVInt, maxVInt := math.MaxFloat64, -math.MaxFloat64
	minRs52, maxRs52 := math.MaxFloat64, -math.MaxFloat64

	for _, t := range activeKeys {
		f := fundamentals[t]
		hist := fullHistory[t]

		// Revenue Acceleration Gap
		_, ttmGrowth, cagr3y := yfinance.CalculateSalesGrowth(&f)
		revAccGaps[t] = ttmGrowth - cagr3y
		if revAccGaps[t] < minRevAcc {
			minRevAcc = revAccGaps[t]
		}
		if revAccGaps[t] > maxRevAcc {
			maxRevAcc = revAccGaps[t]
		}

		// Asset Turnover Expansion
		var maxCapExMultiplier float64
		if hardFilters != nil {
			maxCapExMultiplier = hardFilters.MaxCapExYoYMultiplier
		}
		_, atPrev, atLatest, _, _ := yfinance.CalculateAssetTurnoverCapEx(&f, maxCapExMultiplier)
		atExp := 0.0
		if atPrev > 0 {
			atExp = (atLatest - atPrev) / atPrev
		}
		atExpansions[t] = atExp
		if atExp < minAtExp {
			minAtExp = atExp
		}
		if atExp > maxAtExp {
			maxAtExp = atExp
		}

		// PEG Ratio (cap at pegFloor, excluding negative values)
		pegFloor := 0.1
		if hardFilters != nil && hardFilters.PEGFloor > 0 {
			pegFloor = hardFilters.PEGFloor
		}
		pegVal := f.PEGRatio
		if pegVal < pegFloor {
			pegVal = pegFloor
		}
		pegs[t] = pegVal
		if pegVal < minPeg {
			minPeg = pegVal
		}
		if pegVal > maxPeg {
			maxPeg = pegVal
		}

		// ROCE (latest year)
		roceVal, _ := GetLatestROCE(&f)
		roces[t] = roceVal
		if roceVal < minRoce {
			minRoce = roceVal
		}
		if roceVal > maxRoce {
			maxRoce = roceVal
		}

		// Breakout Volume Intensity
		volMult := yfinance.GetVolumeBreakoutMultiplier(hist.Closes, hist.Opens, hist.Volumes, hardFilters.VolumeBreakoutLookbackDays)
		if f.DeliveryPct > 0 {
			dlyBoost := 1.0 + (f.DeliveryPct/100.0)*0.5
			volMult = volMult * dlyBoost
		}
		vIntensities[t] = volMult
		if volMult < minVInt {
			minVInt = volMult
		}
		if volMult > maxVInt {
			maxVInt = volMult
		}

		// 52-Week Relative Strength
		stock1yReturn := 0.0
		if len(hist.Closes) >= 2 {
			stock1yReturn = (hist.Closes[len(hist.Closes)-1] - hist.Closes[0]) / hist.Closes[0]
		}
		rs52 := stock1yReturn - bench1yReturn
		rs52ws[t] = rs52
		if rs52 < minRs52 {
			minRs52 = rs52
		}
		if rs52 > maxRs52 {
			maxRs52 = rs52
		}
	}

	scores := make(map[string]float64)
	for _, t := range activeKeys {
		wRevAcc := 20.0
		wAssetTurnover := 20.0
		wPEG := 15.0
		wROCE := 15.0
		wVolumeBreakout := 15.0
		wRelativeStrength := 15.0

		if hardFilters != nil {
			if hardFilters.ScoreWeightRevAcc > 0 {
				wRevAcc = hardFilters.ScoreWeightRevAcc
			}
			if hardFilters.ScoreWeightAssetTurnover > 0 {
				wAssetTurnover = hardFilters.ScoreWeightAssetTurnover
			}
			if hardFilters.ScoreWeightPEG > 0 {
				wPEG = hardFilters.ScoreWeightPEG
			}
			if hardFilters.ScoreWeightROCE > 0 {
				wROCE = hardFilters.ScoreWeightROCE
			}
			if hardFilters.ScoreWeightVolumeBreakout > 0 {
				wVolumeBreakout = hardFilters.ScoreWeightVolumeBreakout
			}
			if hardFilters.ScoreWeightRelativeStrength > 0 {
				wRelativeStrength = hardFilters.ScoreWeightRelativeStrength
			}
		}

		p1_revAcc := normalizeValue(revAccGaps[t], minRevAcc, maxRevAcc, wRevAcc, true)
		p1_atExp := normalizeValue(atExpansions[t], minAtExp, maxAtExp, wAssetTurnover, true)
		p2_peg := normalizeValue(pegs[t], minPeg, maxPeg, wPEG, false)
		p2_roce := normalizeValue(roces[t], minRoce, maxRoce, wROCE, true)
		p3_vInt := normalizeValue(vIntensities[t], minVInt, maxVInt, wVolumeBreakout, true)
		p3_rs52 := normalizeValue(rs52ws[t], minRs52, maxRs52, wRelativeStrength, true)

		scores[t] = p1_revAcc + p1_atExp + p2_peg + p2_roce + p3_vInt + p3_rs52
	}

	// Sort activeKeys descending by total score, with lower market cap tie-breaker
	sort.Slice(activeKeys, func(i, j int) bool {
		scoreI := scores[activeKeys[i]]
		scoreJ := scores[activeKeys[j]]
		if math.Abs(scoreI-scoreJ) < 1e-9 {
			return fundamentals[activeKeys[i]].MarketCap < fundamentals[activeKeys[j]].MarketCap
		}
		return scoreI > scoreJ
	})

	return scores
}

// normalizeValue normalizes a raw factor value to points based on strategy guidelines.
func normalizeValue(val, minVal, maxVal, maxPoints float64, higherIsBetter bool) float64 {
	if maxVal == minVal {
		return maxPoints
	}
	var score float64
	if higherIsBetter {
		score = ((val - minVal) / (maxVal - minVal)) * maxPoints
	} else {
		score = ((maxVal - val) / (maxVal - minVal)) * maxPoints
	}
	if score < 0 {
		return 0
	}
	if score > maxPoints {
		return maxPoints
	}
	return score
}

// ScoreValue computes a 100-point relative scoring matrix for large-cap value candidates.
func ScoreValue(
	ctx context.Context,
	activeKeys []string,
	fundamentals map[string]yfinance.Fundamentals,
	fullHistory map[string]*yfinance.HistoricalData,
	hardFilters *config.HardFilters,
) map[string]float64 {
	slog.InfoContext(ctx, "score.value_start", "candidates", len(activeKeys))

	// Raw indicator maps
	epvMOS := make(map[string]float64)
	valBands := make(map[string]float64)
	sectorZScores := make(map[string]float64)
	shillerYields := make(map[string]float64)
	cashRealizations := make(map[string]float64)
	fcfYields := make(map[string]float64)
	shareholderYields := make(map[string]float64)
	smartMoneyDeltas := make(map[string]float64)
	marginSpreads := make(map[string]float64)

	// Calculate sector medians and standard deviations for Sector Z-Score
	sectorPEs := make(map[string][]float64)
	for _, t := range activeKeys {
		f := fundamentals[t]
		sec := f.Sector
		if sec == "" {
			sec = "Unknown"
		}
		pe := f.ForwardPE
		if pe > 0 && pe != 999.0 {
			sectorPEs[sec] = append(sectorPEs[sec], pe)
		}
	}
	sectorMedians := make(map[string]float64)
	sectorStdevs := make(map[string]float64)
	for sec, peList := range sectorPEs {
		if len(peList) > 0 {
			sort.Float64s(peList)
			med := peList[len(peList)/2]
			sectorMedians[sec] = med

			sumSq := 0.0
			for _, v := range peList {
				diff := v - med
				sumSq += diff * diff
			}
			stdev := math.Sqrt(sumSq / float64(len(peList)))
			if stdev == 0 {
				stdev = 1.0
			}
			sectorStdevs[sec] = stdev
		}
	}

	minEPV, maxEPV := math.MaxFloat64, -math.MaxFloat64
	minBand, maxBand := math.MaxFloat64, -math.MaxFloat64
	minZ, maxZ := math.MaxFloat64, -math.MaxFloat64
	minShiller, maxShiller := math.MaxFloat64, -math.MaxFloat64
	minCash, maxCash := math.MaxFloat64, -math.MaxFloat64
	minFCF, maxFCF := math.MaxFloat64, -math.MaxFloat64
	minYield, maxYield := math.MaxFloat64, -math.MaxFloat64
	minInst, maxInst := math.MaxFloat64, -math.MaxFloat64
	minMargin, maxMargin := math.MaxFloat64, -math.MaxFloat64

	for _, t := range activeKeys {
		f := fundamentals[t]
		_ = fullHistory[t]

		// 1. EPV Margin of Safety (or P/ABV inverse for BFSI)
		if yfinance.IsFinancialSector(f.Sector) {
			pb := f.PBRatio
			if pb <= 0 {
				pb = 99.0
			}
			epvMOS[t] = 1.0 / pb
		} else {
			_, mos, ok := yfinance.CalculateEPV(&f, 0.105)
			if !ok {
				mos = -100.0
			}
			epvMOS[t] = mos
		}
		if epvMOS[t] < minEPV {
			minEPV = epvMOS[t]
		}
		if epvMOS[t] > maxEPV {
			maxEPV = epvMOS[t]
		}

		// 2. 5Y Valuation Band Percentile (P/E relative to self)
		pe := f.ForwardPE
		if pe <= 0 || pe == 999.0 {
			pe = 50.0
		}
		valBands[t] = pe
		if valBands[t] < minBand {
			minBand = valBands[t]
		}
		if valBands[t] > maxBand {
			maxBand = valBands[t]
		}

		// 3. Sector-Adjusted Z-Score
		sec := f.Sector
		if sec == "" {
			sec = "Unknown"
		}
		med := sectorMedians[sec]
		stdev := sectorStdevs[sec]
		z := 0.0
		if stdev > 0 && pe > 0 {
			z = (med - pe) / stdev
		}
		sectorZScores[t] = z
		if z < minZ {
			minZ = z
		}
		if z > maxZ {
			maxZ = z
		}

		// 4. Shiller CAPE Yield
		shYield, _ := yfinance.CalculateShillerYield(&f)
		shillerYields[t] = shYield
		if shYield < minShiller {
			minShiller = shYield
		}
		if shYield > maxShiller {
			maxShiller = shYield
		}

		// 5. Cash Realization (CFO / PAT)
		cashRatio := 0.0
		if f.NetIncome > 0 && f.OperatingCashflow > 0 {
			cashRatio = f.OperatingCashflow / f.NetIncome
		}
		cashRealizations[t] = cashRatio
		if cashRatio < minCash {
			minCash = cashRatio
		}
		if cashRatio > maxCash {
			maxCash = cashRatio
		}

		// 6. Free Cash Flow Yield
		fcfY := 0.0
		if f.MarketCap > 0 && f.FreeCashflow > 0 {
			fcfY = f.FreeCashflow / f.MarketCap
		}
		fcfYields[t] = fcfY
		if fcfY < minFCF {
			minFCF = fcfY
		}
		if fcfY > maxFCF {
			maxFCF = fcfY
		}

		// 7. Total Shareholder Yield
		shYieldVal := yfinance.CalculateShareholderYield(&f)
		shareholderYields[t] = shYieldVal
		if shYieldVal < minYield {
			minYield = shYieldVal
		}
		if shYieldVal > maxYield {
			maxYield = shYieldVal
		}

		// 8. Smart Money Institutional Stake
		smartMoneyDeltas[t] = f.HeldPercentInstitutions
		if f.HeldPercentInstitutions < minInst {
			minInst = f.HeldPercentInstitutions
		}
		if f.HeldPercentInstitutions > maxInst {
			maxInst = f.HeldPercentInstitutions
		}

		// 9. Margin Inflection Spread
		mSpread := f.OperatingMargins
		if len(f.AnnualGrossProfit) >= 3 && f.TTMRevenue > 0 {
			mSpread = f.OperatingMargins - (f.AnnualGrossProfit[0].Value / f.TTMRevenue)
		}
		marginSpreads[t] = mSpread
		if mSpread < minMargin {
			minMargin = mSpread
		}
		if mSpread > maxMargin {
			maxMargin = mSpread
		}
	}

	scores := make(map[string]float64)
	for _, t := range activeKeys {
		wEPV := 15.0
		w5YBand := 10.0
		wSectorZ := 10.0
		wShiller := 10.0
		wCash := 15.0
		wFCF := 10.0
		wYield := 10.0
		wInst := 10.0
		wMargin := 10.0

		if hardFilters != nil {
			if hardFilters.ScoreWeightEPVMOS > 0 {
				wEPV = hardFilters.ScoreWeightEPVMOS
			}
			if hardFilters.ScoreWeight5YValPercentile > 0 {
				w5YBand = hardFilters.ScoreWeight5YValPercentile
			}
			if hardFilters.ScoreWeightSectorZScore > 0 {
				wSectorZ = hardFilters.ScoreWeightSectorZScore
			}
			if hardFilters.ScoreWeightShillerYield > 0 {
				wShiller = hardFilters.ScoreWeightShillerYield
			}
			if hardFilters.ScoreWeightCashRealization > 0 {
				wCash = hardFilters.ScoreWeightCashRealization
			}
			if hardFilters.ScoreWeightFCFYield > 0 {
				wFCF = hardFilters.ScoreWeightFCFYield
			}
			if hardFilters.ScoreWeightShareholderYield > 0 {
				wYield = hardFilters.ScoreWeightShareholderYield
			}
			if hardFilters.ScoreWeightSmartMoneyDelta > 0 {
				wInst = hardFilters.ScoreWeightSmartMoneyDelta
			}
			if hardFilters.ScoreWeightMarginInflection > 0 {
				wMargin = hardFilters.ScoreWeightMarginInflection
			}
		}

		p1_epv := normalizeValue(epvMOS[t], minEPV, maxEPV, wEPV, true)
		p1_band := normalizeValue(valBands[t], minBand, maxBand, w5YBand, false)
		p1_z := normalizeValue(sectorZScores[t], minZ, maxZ, wSectorZ, true)
		p2_shiller := normalizeValue(shillerYields[t], minShiller, maxShiller, wShiller, true)
		p2_cash := normalizeValue(cashRealizations[t], minCash, maxCash, wCash, true)
		p3_fcf := normalizeValue(fcfYields[t], minFCF, maxFCF, wFCF, true)
		p3_yield := normalizeValue(shareholderYields[t], minYield, maxYield, wYield, true)
		p4_inst := normalizeValue(smartMoneyDeltas[t], minInst, maxInst, wInst, true)
		p4_margin := normalizeValue(marginSpreads[t], minMargin, maxMargin, wMargin, true)

		scores[t] = p1_epv + p1_band + p1_z + p2_shiller + p2_cash + p3_fcf + p3_yield + p4_inst + p4_margin
	}

	// Sort activeKeys descending by total score, with Shareholder Yield tie-breaker
	sort.Slice(activeKeys, func(i, j int) bool {
		scoreI := scores[activeKeys[i]]
		scoreJ := scores[activeKeys[j]]
		if math.Abs(scoreI-scoreJ) < 1e-9 {
			return shareholderYields[activeKeys[i]] > shareholderYields[activeKeys[j]]
		}
		return scoreI > scoreJ
	})

	return scores
}

// SelectTopNValue selects top N constituents for the value strategy applying sector caps.
func SelectTopNValue(
	activeKeys []string,
	scores map[string]float64,
	fundamentals map[string]yfinance.Fundamentals,
	hardFilters *config.HardFilters,
	topN int,
	existingHoldings map[string]float64,
	hysteresisBuffer int,
	tracker *selectiontracker.Tracker,
) []string {
	return SelectTopNValueWithCooldown(activeKeys, scores, fundamentals, hardFilters, topN, existingHoldings, hysteresisBuffer, tracker, nil, 0, 0)
}

// SelectTopNValueWithCooldown selects top N constituents for the value strategy applying sector caps and anti-churn cooldown.
func SelectTopNValueWithCooldown(
	activeKeys []string,
	scores map[string]float64,
	fundamentals map[string]yfinance.Fundamentals,
	hardFilters *config.HardFilters,
	topN int,
	existingHoldings map[string]float64,
	hysteresisBuffer int,
	tracker *selectiontracker.Tracker,
	recentExits map[string]time.Time,
	cooldownDays int,
	bypassRank int,
	smartHysteresis ...SmartHysteresisConfig,
) []string {
	maxPerSector := hardFilters.MaxStocksPerSector
	if maxPerSector <= 0 {
		maxPerSector = 3
	}
	slog.Info("select.value_sector_caps", "max_per_sector", maxPerSector)

	smartCfg := resolveSmartHysteresis(scores, fundamentals, smartHysteresis)

	var sectorCapCandidates []string
	sectorCounts := make(map[string]int)
	sectorTopTickers := make(map[string][]string)

	for rankIdx, t := range activeKeys {
		rank := rankIdx + 1
		tracker.RecordRawScore(t, scores[t], rank)

		f := fundamentals[t]
		sec := f.Sector
		if sec == "" {
			sec = "Unknown"
		}

		fcfY := 0.0
		if f.MarketCap > 0 && f.FreeCashflow > 0 {
			fcfY = (f.FreeCashflow / f.MarketCap) * 100.0
		}
		driverStr := fmt.Sprintf("Forward PE: %.1f, FCF Yield: %.1f%%, Inst Stake: %.1f%%", f.ForwardPE, fcfY, f.HeldPercentInstitutions*100.0)
		tracker.RecordAdditionDriver(t, driverStr)

		dsoDelta := 0.0
		if _, dsoPrev, dsoLatest := yfinance.CalculateDSO(&f); dsoPrev > 0 {
			dsoDelta = (dsoLatest - dsoPrev) / dsoPrev
		}
		roceVal, _ := GetLatestROCE(&f)
		tracker.RecordDriverMetrics(t, selectiontracker.DriverMetrics{
			FCFYield: fcfY / 100.0,
			DSODelta: dsoDelta,
			ROIC:     roceVal,
		})

		// Sentry Gate: evict decaying incumbents and reject falling knife newcomers
		if smartCfg.EnableSentryGate && smartCfg.FullHistory != nil {
			if hist, ok := smartCfg.FullHistory[t]; ok {
				if isRupture, sReason := CheckSentryTrendRupture(hist); isRupture {
					_, isExisting := existingHoldings[t]
					if isExisting {
						tracker.RecordHysteresisDropWithReason(t, fmt.Sprintf("Removed: Incumbent evicted by Sentry Gate (%s)", sReason))
					} else {
						tracker.RecordHysteresisDropWithReason(t, fmt.Sprintf("Rejected: Failed Sentry Gate (%s)", sReason))
					}
					continue
				}
			}
		}

		// Quality Hurdle Gate: reject sub-hurdle newcomers and evict severely decayed incumbents
		_, isExistingVal := existingHoldings[t]
		if hardFilters != nil {
			if !isExistingVal && hardFilters.MinEntryScore > 0 && scores[t] < hardFilters.MinEntryScore {
				tracker.RecordScoreThresholdDrop(t, fmt.Sprintf("Score (%.1f) below minimum entry quality hurdle (%.1f)", scores[t], hardFilters.MinEntryScore))
				continue
			}
			if isExistingVal && hardFilters.MinHoldingScore > 0 && scores[t] < hardFilters.MinHoldingScore {
				tracker.RecordHysteresisDropWithReason(t, fmt.Sprintf("Removed: Holding score (%.1f) fell below maintenance threshold (%.1f)", scores[t], hardFilters.MinHoldingScore))
				continue
			}
		}

		secMax := hardFilters.GetMaxStocksForSector(sec)
		if sectorCounts[sec] >= secMax {
			tracker.RecordSectorCapDrop(t, sec, sectorTopTickers[sec])
			continue
		}
		sectorCounts[sec]++
		sectorTopTickers[sec] = append(sectorTopTickers[sec], t)
		sectorCapCandidates = append(sectorCapCandidates, t)
	}

	bufferLimit := topN + hysteresisBuffer
	return ApplyHysteresisSelectionSmart(sectorCapCandidates, existingHoldings, topN, bufferLimit, tracker, recentExits, cooldownDays, bypassRank, smartCfg)
}

// NormalizeAndCapWeights rescales weights to sum to 1.0 while strictly enforcing stock and sector caps.
func NormalizeAndCapWeights(
	selectedKeys []string,
	weights map[string]float64,
	fundamentals map[string]yfinance.Fundamentals,
	stockCap float64,
	sectorCap float64,
	allowCashOnSectorCapExhaustion bool,
) {
	if len(selectedKeys) == 0 {
		return
	}
	if sectorCap <= 0 {
		sectorCap = 0.25
	}
	if !allowCashOnSectorCapExhaustion {
		minEqWeight := 1.0 / float64(len(selectedKeys))
		if stockCap < minEqWeight {
			stockCap = minEqWeight
		}
	}

	if !allowCashOnSectorCapExhaustion {
		uniqueSectors := make(map[string]bool)
		for _, k := range selectedKeys {
			sec := strings.TrimSpace(fundamentals[k].Sector)
			if sec == "" {
				sec = "Unknown"
			}
			uniqueSectors[sec] = true
		}
		if len(uniqueSectors) > 0 {
			minSectorCap := 1.0 / float64(len(uniqueSectors))
			if sectorCap < minSectorCap {
				sectorCap = minSectorCap
			}
		}
	}

	// Normalize initial weights to sum to 1.0
	var sum float64
	for _, k := range selectedKeys {
		sum += weights[k]
	}
	if sum > 0 {
		for _, k := range selectedKeys {
			weights[k] /= sum
		}
	}

	// Iteratively enforce stockCap and sectorCap
	for range 20 {
		// 1. Enforce Stock Cap
		for _, k := range selectedKeys {
			if weights[k] > stockCap {
				weights[k] = stockCap
			}
		}

		// 2. Enforce Sector Cap
		optimizer.EnforceSectorCaps(selectedKeys, weights, fundamentals, sectorCap)

		// 3. Check if all constraints satisfied and sum is 1.0
		var currentSum float64
		hasViolation := false
		sectorSums := make(map[string]float64)
		for _, k := range selectedKeys {
			currentSum += weights[k]
			if weights[k] > stockCap+1e-5 {
				hasViolation = true
			}
			sec := strings.TrimSpace(fundamentals[k].Sector)
			if sec == "" {
				sec = "Unknown"
			}
			sectorSums[sec] += weights[k]
		}
		for _, secW := range sectorSums {
			if secW > sectorCap+1e-5 {
				hasViolation = true
			}
		}

		if !hasViolation {
			if allowCashOnSectorCapExhaustion && currentSum <= 1.0+1e-4 {
				break
			}
			if math.Abs(currentSum-1.0) < 1e-4 {
				break
			}
		}
	}
}

// NormalizeValueWeights normalizes weights proportionally to scores enforcing stock & sector caps.
func NormalizeValueWeights(
	selectedKeys []string,
	scores map[string]float64,
	fundamentals map[string]yfinance.Fundamentals,
	hardFilters *config.HardFilters,
	existingHoldings map[string]float64,
	rebalanceTolerance float64,
) map[string]float64 {
	slog.Info("normalize.value_weights", "selected", len(selectedKeys))
	finalWeights := make(map[string]float64)
	var sumScore float64
	for _, t := range selectedKeys {
		sumScore += scores[t]
	}
	for _, t := range selectedKeys {
		if sumScore > 0 {
			finalWeights[t] = scores[t] / sumScore
		} else {
			finalWeights[t] = 1.0 / float64(len(selectedKeys))
		}
	}

	stockCapVal := hardFilters.MaxStockWeightCap
	if stockCapVal <= 0 {
		stockCapVal = 0.10
	}
	capVal := hardFilters.MaxSectorWeightCap
	if capVal <= 0 {
		capVal = 0.25
	}

	NormalizeAndCapWeights(selectedKeys, finalWeights, fundamentals, stockCapVal, capVal, hardFilters.AllowCashOnSectorCapExhaustion)

	// Apply rebalancing band/tolerance
	finalWeights = ApplyRebalancingBand(selectedKeys, finalWeights, existingHoldings, rebalanceTolerance)

	return finalWeights
}

// SelectTopNMultibagger filters top N constituents applying sector caps and hysteresis buffer.
func SelectTopNMultibagger(
	activeKeys []string,
	scores map[string]float64,
	fundamentals map[string]yfinance.Fundamentals,
	hardFilters *config.HardFilters,
	topN int,
	existingHoldings map[string]float64,
	hysteresisBuffer int,
	tracker *selectiontracker.Tracker,
) []string {
	return SelectTopNMultibaggerWithCooldown(activeKeys, scores, fundamentals, hardFilters, topN, existingHoldings, hysteresisBuffer, tracker, nil, 0, 0)
}

// SelectTopNMultibaggerWithCooldown filters top N constituents applying sector caps, hysteresis buffer, and anti-churn cooldown.
func SelectTopNMultibaggerWithCooldown(
	activeKeys []string,
	scores map[string]float64,
	fundamentals map[string]yfinance.Fundamentals,
	hardFilters *config.HardFilters,
	topN int,
	existingHoldings map[string]float64,
	hysteresisBuffer int,
	tracker *selectiontracker.Tracker,
	recentExits map[string]time.Time,
	cooldownDays int,
	bypassRank int,
	smartHysteresis ...SmartHysteresisConfig,
) []string {
	maxPerSector := hardFilters.MaxStocksPerSector
	if maxPerSector <= 0 {
		maxPerSector = 3
	}
	slog.Info("select.multibagger_sector_caps", "max_per_sector", maxPerSector)

	smartCfg := resolveSmartHysteresis(scores, fundamentals, smartHysteresis)

	// 1. Filter all activeKeys by Sentry Gate and sector caps to get valid candidates in ranked order
	var sectorCapCandidates []string
	sectorCounts := make(map[string]int)
	sectorTopTickers := make(map[string][]string)

	for rankIdx, t := range activeKeys {
		rank := rankIdx + 1
		tracker.RecordRawScore(t, scores[t], rank)

		f := fundamentals[t]
		sec := f.Sector
		if sec == "" {
			sec = "Unknown"
		}

		_, ttmGrowth, cagr3y := yfinance.CalculateSalesGrowth(&f)
		roceVal, _ := GetLatestROCE(&f)
		metricName := "ROCE"
		if f.Sector == "Financial Services" {
			metricName = "ROE"
		}
		driverStr := fmt.Sprintf("TTM Growth: %+.1f%% (3Y: %+.1f%%), %s: %.1f%%, Inst Stake: %.1f%%", ttmGrowth*100.0, cagr3y*100.0, metricName, roceVal*100.0, f.HeldPercentInstitutions*100.0)
		if f.DeliveryPct > 0 {
			driverStr += fmt.Sprintf(", Delivery: %.1f%%", f.DeliveryPct)
		}
		tracker.RecordAdditionDriver(t, driverStr)

		fcfYield := 0.0
		if f.MarketCap > 0 && f.FreeCashflow > 0 {
			fcfYield = f.FreeCashflow / f.MarketCap
		}
		dsoDelta := 0.0
		if _, dsoPrev, dsoLatest := yfinance.CalculateDSO(&f); dsoPrev > 0 {
			dsoDelta = (dsoLatest - dsoPrev) / dsoPrev
		}
		tracker.RecordDriverMetrics(t, selectiontracker.DriverMetrics{
			TTMGrowth:   ttmGrowth,
			RevenueCAGR: cagr3y,
			DSODelta:    dsoDelta,
			FCFYield:    fcfYield,
			ROIC:        roceVal,
		})

		// Sentry Gate: evict decaying incumbents and reject falling knife newcomers
		if smartCfg.EnableSentryGate && smartCfg.FullHistory != nil {
			if hist, ok := smartCfg.FullHistory[t]; ok {
				if isRupture, sReason := CheckSentryTrendRupture(hist); isRupture {
					_, isExisting := existingHoldings[t]
					if isExisting {
						tracker.RecordHysteresisDropWithReason(t, fmt.Sprintf("Removed: Incumbent evicted by Sentry Gate (%s)", sReason))
					} else {
						tracker.RecordHysteresisDropWithReason(t, fmt.Sprintf("Rejected: Failed Sentry Gate (%s)", sReason))
					}
					continue
				}
			}
		}

		// Quality Hurdle Gate: reject sub-hurdle newcomers and evict severely decayed incumbents
		_, isExistingHold := existingHoldings[t]
		if hardFilters != nil {
			if !isExistingHold && hardFilters.MinEntryScore > 0 && scores[t] < hardFilters.MinEntryScore {
				tracker.RecordScoreThresholdDrop(t, fmt.Sprintf("Score (%.1f) below minimum entry quality hurdle (%.1f)", scores[t], hardFilters.MinEntryScore))
				continue
			}
			if isExistingHold && hardFilters.MinHoldingScore > 0 && scores[t] < hardFilters.MinHoldingScore {
				tracker.RecordHysteresisDropWithReason(t, fmt.Sprintf("Removed: Holding score (%.1f) fell below maintenance threshold (%.1f)", scores[t], hardFilters.MinHoldingScore))
				continue
			}
		}

		secMax := hardFilters.GetMaxStocksForSector(sec)
		if sectorCounts[sec] >= secMax {
			tracker.RecordSectorCapDrop(t, sec, sectorTopTickers[sec])
			continue
		}
		sectorCounts[sec]++
		sectorTopTickers[sec] = append(sectorTopTickers[sec], t)
		sectorCapCandidates = append(sectorCapCandidates, t)
	}

	// 2. Apply hysteresis buffer selection with anti-churn cooldown
	bufferLimit := topN + hysteresisBuffer
	slog.Info("select.multibagger_hysteresis", "top_n", topN, "buffer_limit", bufferLimit)
	fmt.Printf("Applying Hysteresis Buffer Zone (Top %d target, existing kept up to rank %d)...\n", topN, bufferLimit)
	return ApplyHysteresisSelectionSmart(sectorCapCandidates, existingHoldings, topN, bufferLimit, tracker, recentExits, cooldownDays, bypassRank, smartCfg)
}

// NormalizeMultibaggerWeights normalizes weights proportionally to scores and enforces sector caps.
func NormalizeMultibaggerWeights(
	selectedKeys []string,
	scores map[string]float64,
	fundamentals map[string]yfinance.Fundamentals,
	hardFilters *config.HardFilters,
	existingHoldings map[string]float64,
	rebalanceTolerance float64,
) map[string]float64 {
	slog.Info("normalize.multibagger_weights", "selected", len(selectedKeys))
	finalWeights := make(map[string]float64)
	var sumScore float64
	for _, t := range selectedKeys {
		sumScore += scores[t]
	}
	for _, t := range selectedKeys {
		if sumScore > 0 {
			finalWeights[t] = scores[t] / sumScore
		} else {
			finalWeights[t] = 1.0 / float64(len(selectedKeys))
		}
	}
	stockCapVal := hardFilters.MaxStockWeightCap
	if stockCapVal <= 0 {
		stockCapVal = 0.20
	}
	if hardFilters == nil || !hardFilters.AllowCashOnSectorCapExhaustion {
		minEqWeight := 1.0 / float64(len(selectedKeys))
		if stockCapVal < minEqWeight {
			stockCapVal = minEqWeight
		}
	}
	capVal := hardFilters.MaxSectorWeightCap
	if capVal <= 0 {
		capVal = 0.25
	}

	NormalizeAndCapWeights(selectedKeys, finalWeights, fundamentals, stockCapVal, capVal, hardFilters.AllowCashOnSectorCapExhaustion)

	// Apply rebalancing band/tolerance
	finalWeights = ApplyRebalancingBand(selectedKeys, finalWeights, existingHoldings, rebalanceTolerance)

	return finalWeights
}

// SelectTopNStandard scores, ranks, and slices standard constituents.
func SelectTopNStandard(
	activeKeys []string,
	slicedPriceHistory map[string][]float64,
	benchmarkPrices []float64,
	fundamentals map[string]yfinance.Fundamentals,
	optWeights optimizer.MFSWeights,
	topN int,
	existingHoldings map[string]float64,
	hysteresisBuffer int,
	tracker *selectiontracker.Tracker,
) []string {
	return SelectTopNStandardWithCooldown(activeKeys, slicedPriceHistory, benchmarkPrices, fundamentals, optWeights, topN, existingHoldings, hysteresisBuffer, tracker, nil, 0, 0)
}

// SelectTopNStandardWithCooldown scores, ranks, and slices standard constituents with anti-churn cooldown.
func SelectTopNStandardWithCooldown(
	activeKeys []string,
	slicedPriceHistory map[string][]float64,
	benchmarkPrices []float64,
	fundamentals map[string]yfinance.Fundamentals,
	optWeights optimizer.MFSWeights,
	topN int,
	existingHoldings map[string]float64,
	hysteresisBuffer int,
	tracker *selectiontracker.Tracker,
	recentExits map[string]time.Time,
	cooldownDays int,
	bypassRank int,
	smartHysteresis ...SmartHysteresisConfig,
) []string {
	slog.Info("score.standard_start", "candidates", len(activeKeys))
	fmt.Printf("Scoring and ranking constituents...\n")
	allWeights := optimizer.OptimizeMultiFactor(activeKeys, slicedPriceHistory, benchmarkPrices, fundamentals, optWeights)

	// Sort all tickers by raw score weights descending
	sortedKeys := make([]string, len(activeKeys))
	copy(sortedKeys, activeKeys)
	sort.Slice(sortedKeys, func(i, j int) bool {
		return allWeights[sortedKeys[i]] > allWeights[sortedKeys[j]]
	})

	for rankIdx, t := range sortedKeys {
		rank := rankIdx + 1
		tracker.RecordRawScore(t, allWeights[t], rank)
	}

	bufferLimit := topN + hysteresisBuffer
	slog.Info("select.standard_hysteresis", "top_n", topN, "buffer_limit", bufferLimit)
	fmt.Printf("Applying Hysteresis Buffer Zone (Top %d target, existing kept up to rank %d)...\n", topN, bufferLimit)
	smartCfg := resolveSmartHysteresis(allWeights, fundamentals, smartHysteresis)
	return ApplyHysteresisSelectionSmart(sortedKeys, existingHoldings, topN, bufferLimit, tracker, recentExits, cooldownDays, bypassRank, smartCfg)
}

// NormalizeStandardWeights optimizes multi-factor weights for standard strategy selection.
func NormalizeStandardWeights(
	selectedKeys []string,
	slicedPriceHistory map[string][]float64,
	benchmarkPrices []float64,
	fundamentals map[string]yfinance.Fundamentals,
	optWeights optimizer.MFSWeights,
	existingHoldings map[string]float64,
	rebalanceTolerance float64,
) map[string]float64 {
	slog.Info("normalize.standard_weights", "selected", len(selectedKeys))
	finalWeights := optimizer.OptimizeMultiFactor(selectedKeys, slicedPriceHistory, benchmarkPrices, fundamentals, optWeights)

	// Apply rebalancing band/tolerance
	finalWeights = ApplyRebalancingBand(selectedKeys, finalWeights, existingHoldings, rebalanceTolerance)

	return finalWeights
}

// LoadGoldenWeights reads the golden copy CSV and returns a map of ticker to weight.
func LoadGoldenWeights(path string) map[string]float64 {
	weights := make(map[string]float64)
	if path == "" {
		return weights
	}
	file, err := os.Open(path)
	if err != nil {
		return weights
	}
	defer file.Close()

	r := csv.NewReader(file)
	records, err := r.ReadAll()
	if err != nil || len(records) < 2 {
		return weights
	}

	tickerIdx := -1
	weightIdx := -1
	for i, h := range records[0] {
		hLower := strings.ToLower(strings.TrimSpace(h))
		switch hLower {
		case "ticker":
			tickerIdx = i
		case "weight":
			weightIdx = i
		}
	}

	if tickerIdx == -1 || weightIdx == -1 {
		return weights
	}

	for _, row := range records[1:] {
		if len(row) > tickerIdx && len(row) > weightIdx {
			t := strings.TrimSpace(row[tickerIdx])
			wStr := strings.TrimSpace(row[weightIdx])
			if wVal, err := strconv.ParseFloat(wStr, 64); err == nil && t != "" {
				weights[t] += wVal
			}
		}
	}

	for t, w := range weights {
		if w <= 0.00001 {
			delete(weights, t)
		}
	}
	return weights
}

// ApplyHysteresisSelection selects the top N constituents using a rank buffer.
func ApplyHysteresisSelection(
	sortedKeys []string,
	existingHoldings map[string]float64,
	topN int,
	bufferLimit int,
	tracker *selectiontracker.Tracker,
) []string {
	return ApplyHysteresisSelectionWithCooldown(sortedKeys, existingHoldings, topN, bufferLimit, tracker, nil, 0, 0)
}

// SmartHysteresisConfig defines parameters for conviction-based displacement (Rule 3A)
// and fundamental health eligibility (Rule 3B) in the hysteresis buffer zone,
// as well as Sentry technical gate enforcement.
type SmartHysteresisConfig struct {
	Scores                    map[string]float64
	RawScores                 map[string]float64 // Un-smoothed spot scores for dual-gate evaluation
	AllowMissingRawScores     bool               // Explicit opt-in for legacy unit tests; production defaults to false (fail-closed)
	RegimeMultiplier          float64            // Optional explicit regime multiplier override (e.g. for testing or external sentry)
	Fundamentals              map[string]yfinance.Fundamentals
	FullHistory               map[string]*yfinance.HistoricalData
	MinScoreDelta             float64 // min score advantage for a top-N candidate to displace a buffer holding (default: 3.0)
	RequireGrowthAcceleration bool    // if true, buffer grace is forfeited if sales growth decelerates (TTM < 3Y CAGR)
	EnableSentryGate          bool    // if true, enforces Sentry Level-3 technical health gate (price >= 0.95*SMA200 and DD <= 20%)
	AsOfDate                  string  // target market settlement date (YYYY-MM-DD)
	AsOf                      time.Time // explicit settlement timestamp (e.g. 17:30 IST session close)
	QuarantinedTickers        map[string]string // tickers quarantined due to momentum collapse, rapid fade, or distribution (ticker -> reason)
	PreMultScores             map[string]float64            // Pre-multiplier raw scores (T0)
	TradingCalendarDesc       []string                      // Descending trading calendar dates [T0, T-1, T-2, T-3, ...]
	PreMultHistories          map[string]map[string]float64 // Ticker -> Date -> pre-multiplier score
	BaseMultsT0               map[string]float64            // Base duration multipliers at T0
	BaseMultsT1               map[string]float64            // Base duration multipliers at T-1
}

// DualGateResult holds the individual and composite verdicts of the dual-gate evaluation.
type DualGateResult struct {
	PassesEff     bool    `json:"passes_eff"`
	PassesSpot    bool    `json:"passes_spot"`
	PassesBoth    bool    `json:"passes_both"`
	SpotHurdlePts float64 `json:"spot_hurdle_pts"`
	SpotGapPts    float64 `json:"spot_gap_pts"`
	DisqualReason string  `json:"disqual_reason,omitempty"`
}

// PassesDualGate evaluates whether a candidate satisfies both the smoothed effective gate
// and the spot raw hurdle.
func PassesDualGate(
	rawScore float64,
	smoothedScore float64,
	rEff float64,
	effGateCutoff float64,
) DualGateResult {
	var res DualGateResult

	if rEff <= 0 {
		res.DisqualReason = "REGIME-ZERO"
		return res
	}

	hurdle := effGateCutoff / rEff
	res.SpotHurdlePts = math.Round(hurdle*10000) / 10000

	res.PassesEff = (smoothedScore*rEff >= effGateCutoff-1e-9)
	res.PassesSpot = (rawScore >= hurdle-1e-9)
	res.PassesBoth = res.PassesEff && res.PassesSpot
	res.SpotGapPts = rawScore - hurdle

	if !res.PassesBoth {
		if !res.PassesEff && !res.PassesSpot {
			res.DisqualReason = "DUAL-DEFICIT"
		} else if !res.PassesEff {
			res.DisqualReason = "EFF-DEFICIT"
		} else {
			res.DisqualReason = "SPOT-DEFICIT"
		}
	}

	return res
}

func resolveSmartHysteresis(scores map[string]float64, fundamentals map[string]yfinance.Fundamentals, smartHysteresis []SmartHysteresisConfig) SmartHysteresisConfig {
	cfg := SmartHysteresisConfig{
		Scores:                    scores,
		Fundamentals:              fundamentals,
		MinScoreDelta:             3.0,
		RequireGrowthAcceleration: true,
		EnableSentryGate:          true,
	}
	if len(smartHysteresis) > 0 {
		custom := smartHysteresis[0]
		if custom.Scores != nil {
			cfg.Scores = custom.Scores
		}
		if custom.Fundamentals != nil {
			cfg.Fundamentals = custom.Fundamentals
		}
		if custom.FullHistory != nil {
			cfg.FullHistory = custom.FullHistory
		}
		if custom.MinScoreDelta > 0 {
			cfg.MinScoreDelta = custom.MinScoreDelta
		}
		cfg.RequireGrowthAcceleration = custom.RequireGrowthAcceleration
		cfg.EnableSentryGate = custom.EnableSentryGate
		if custom.QuarantinedTickers != nil {
			cfg.QuarantinedTickers = custom.QuarantinedTickers
		}
		if custom.AsOfDate != "" {
			cfg.AsOfDate = custom.AsOfDate
		}
		if !custom.AsOf.IsZero() {
			cfg.AsOf = custom.AsOf
		}
		if custom.RawScores != nil {
			cfg.RawScores = custom.RawScores
		}
		cfg.AllowMissingRawScores = custom.AllowMissingRawScores
		if custom.RegimeMultiplier > 0 {
			cfg.RegimeMultiplier = custom.RegimeMultiplier
		}
	}
	return cfg
}

// ApplyHysteresisSelectionWithCooldown selects the top N constituents using a rank buffer and enforces re-entry cooldown on new additions.
func ApplyHysteresisSelectionWithCooldown(
	sortedKeys []string,
	existingHoldings map[string]float64,
	topN int,
	bufferLimit int,
	tracker *selectiontracker.Tracker,
	recentExits map[string]time.Time,
	cooldownDays int,
	bypassRank int,
) []string {
	return ApplyHysteresisSelectionSmart(sortedKeys, existingHoldings, topN, bufferLimit, tracker, recentExits, cooldownDays, bypassRank, SmartHysteresisConfig{})
}

// ApplyHysteresisSelectionSmart selects top N constituents incorporating Rule 3A (score dominance) and Rule 3B (growth acceleration eligibility).
func ApplyHysteresisSelectionSmart(
	sortedKeys []string,
	existingHoldings map[string]float64,
	topN int,
	bufferLimit int,
	tracker *selectiontracker.Tracker,
	recentExits map[string]time.Time,
	cooldownDays int,
	bypassRank int,
	smartCfg SmartHysteresisConfig,
) []string {
	asOf := smartCfg.AsOf
	if asOf.IsZero() && smartCfg.AsOfDate != "" {
		if pt, err := marketdata.SessionCloseTime(smartCfg.AsOfDate); err == nil {
			asOf = pt
		} else if pt, err := time.Parse("2006-01-02", smartCfg.AsOfDate); err == nil {
			asOf = pt
		}
	}

	if len(sortedKeys) <= topN {
		var filteredSelected []string
		for rankIdx, ticker := range sortedKeys {
			rank := rankIdx + 1
			if _, isExisting := existingHoldings[ticker]; isExisting {
				filteredSelected = append(filteredSelected, ticker)
				tracker.RecordSelected(ticker, rank, topN, true)
			} else {
				evalRank := rank
				if tracker != nil && tracker.RawRanks != nil && tracker.RawRanks[ticker] > 0 {
					evalRank = tracker.RawRanks[ticker]
				}
				if onCd, cdReason := IsOnCooldown(ticker, recentExits, evalRank, bypassRank, asOf, cooldownDays); onCd {
					tracker.RecordCooldownDrop(ticker, cdReason)
					continue
				}
				filteredSelected = append(filteredSelected, ticker)
				tracker.RecordSelected(ticker, rank, topN, false)
			}
		}
		return filteredSelected
	}

	minScoreDelta := smartCfg.MinScoreDelta
	if minScoreDelta <= 0 && smartCfg.Scores != nil {
		minScoreDelta = 3.0
	}

	// Calculate displacement threshold: new candidates with rank <= displacementRank
	// can displace existing holdings lingering in the buffer zone (topN < rank <= bufferLimit).
	displacementRank := topN - (bufferLimit - topN)
	if displacementRank <= 0 {
		displacementRank = 1
	}

	// Pre-filter: Rule 3B - Fundamental Health Eligibility for buffer holdings.
	// Holdings outside topN (topN < rank <= bufferLimit) must have healthy sales growth.
	// If their sales growth is decelerating (TTM < 3Y CAGR), they forfeit the buffer grace.
	ineligibleBufferHoldings := make(map[string]string)
	if smartCfg.RequireGrowthAcceleration && smartCfg.Fundamentals != nil {
		for rankIdx, ticker := range sortedKeys {
			rank := rankIdx + 1
			if rank <= topN || rank > bufferLimit {
				continue
			}
			if _, isExisting := existingHoldings[ticker]; isExisting {
				if f, ok := smartCfg.Fundamentals[ticker]; ok && len(f.AnnualRevenue) >= 3 {
					passedSales, ttmGrowth, cagr3y := yfinance.CalculateSalesGrowth(&f)
					if !passedSales {
						reason := fmt.Sprintf("Removed: Rank %d buffer protection forfeited due to decelerating sales growth (TTM %+.1f%% <= 3Y CAGR %+.1f%%)",
							rank, ttmGrowth*100.0, cagr3y*100.0)
						ineligibleBufferHoldings[ticker] = reason
					}
				}
			}
		}
	}

	var selected []string
	selectedMap := make(map[string]bool)

	// Phase 1: Retain all existing holdings that are solidly within topN (rank <= topN)
	for rankIdx, ticker := range sortedKeys {
		rank := rankIdx + 1
		if rank > topN {
			break
		}
		if _, isExisting := existingHoldings[ticker]; isExisting {
			selected = append(selected, ticker)
			selectedMap[ticker] = true
			tracker.RecordSelected(ticker, rank, topN, true)
		}
	}

	// Identify eligible buffer holdings and their scores for Rule 3A comparison
	type bufferCandidate struct {
		ticker string
		rank   int
		score  float64
	}
	var eligibleBufferHoldings []bufferCandidate
	for rankIdx, ticker := range sortedKeys {
		rank := rankIdx + 1
		if rank <= topN || rank > bufferLimit {
			continue
		}
		if _, isExisting := existingHoldings[ticker]; isExisting {
			if _, forfeited := ineligibleBufferHoldings[ticker]; !forfeited {
				score := 0.0
				if smartCfg.Scores != nil {
					score = smartCfg.Scores[ticker]
				}
				eligibleBufferHoldings = append(eligibleBufferHoldings, bufferCandidate{
					ticker: ticker,
					rank:   rank,
					score:  score,
				})
			}
		}
	}

	// Phase 2: Add high-conviction new candidates, respecting cooldown.
	// A new candidate in topN qualifies as high conviction if:
	//   1. rank <= displacementRank (the standard rank-based displacement), OR
	//   2. Rule 3A: Its score exceeds an eligible buffer holding by >= minScoreDelta.
	displacedCount := 0
	for rankIdx, ticker := range sortedKeys {
		rank := rankIdx + 1
		if rank > topN || len(selected) >= topN {
			break
		}
		if selectedMap[ticker] {
			continue
		}
		if _, isExisting := existingHoldings[ticker]; !isExisting {
			isHighConviction := rank <= displacementRank
			if !isHighConviction && smartCfg.Scores != nil && len(eligibleBufferHoldings) > 0 {
				newScore := smartCfg.Scores[ticker]
				undisplacedIdx := len(eligibleBufferHoldings) - 1 - displacedCount
				if undisplacedIdx >= 0 {
					targetBuffer := eligibleBufferHoldings[undisplacedIdx]
					if newScore-targetBuffer.score >= minScoreDelta {
						isHighConviction = true
						displacedCount++
					}
				}
			}

			if isHighConviction {
				evalRank := rank
				if tracker != nil && tracker.RawRanks != nil && tracker.RawRanks[ticker] > 0 {
					evalRank = tracker.RawRanks[ticker]
				}
				if onCd, cdReason := IsOnCooldown(ticker, recentExits, evalRank, bypassRank, asOf, cooldownDays); onCd {
					tracker.RecordCooldownDrop(ticker, cdReason)
					continue
				}
				selected = append(selected, ticker)
				selectedMap[ticker] = true
				tracker.RecordSelected(ticker, rank, topN, false)
			}
		}
	}

	// Phase 3: Fill available slots from eligible existing holdings in the buffer zone
	// that have not been displaced by score-dominant candidates.
	numEligibleBufferToRetain := max(len(eligibleBufferHoldings)-displacedCount, 0)
	for i := range numEligibleBufferToRetain {
		if len(selected) >= topN {
			break
		}
		b := eligibleBufferHoldings[i]
		if selectedMap[b.ticker] {
			continue
		}
		selected = append(selected, b.ticker)
		selectedMap[b.ticker] = true
		tracker.RecordSelected(b.ticker, b.rank, bufferLimit, true)
	}

	// Phase 4: Fill remaining slots with remaining eligible candidates up to topN (marginal new candidates).
	// Candidates beyond topN can backfill if prior slots were vacated by cooldown or ineligible buffer holdings.
	for rankIdx, ticker := range sortedKeys {
		rank := rankIdx + 1
		if len(selected) >= topN {
			break
		}
		if selectedMap[ticker] {
			continue
		}
		if _, isExisting := existingHoldings[ticker]; !isExisting {
			evalRank := rank
			if tracker != nil && tracker.RawRanks != nil && tracker.RawRanks[ticker] > 0 {
				evalRank = tracker.RawRanks[ticker]
			}
			if onCd, cdReason := IsOnCooldown(ticker, recentExits, evalRank, bypassRank, asOf, cooldownDays); onCd {
				tracker.RecordCooldownDrop(ticker, cdReason)
				continue
			}
			selected = append(selected, ticker)
			selectedMap[ticker] = true
			tracker.RecordSelected(ticker, rank, topN, false)
		}
	}

	// Phase 5: Record rejections for candidates not selected
	for _, t := range selected {
		selectedMap[t] = true
	}
	for rankIdx, ticker := range sortedKeys {
		rank := rankIdx + 1
		if !selectedMap[ticker] {
			if _, isCd := tracker.CooldownDrops[ticker]; isCd {
				// Already accounted for as cooldown drop
				continue
			}
			if _, isDrop := tracker.HysteresisDrops[ticker]; isDrop {
				// Already accounted for with specific reason (e.g. Sentry Gate)
				continue
			}
			if reason, isForfeited := ineligibleBufferHoldings[ticker]; isForfeited {
				tracker.RecordHysteresisDropWithReason(ticker, reason)
				continue
			}
			_, isExisting := existingHoldings[ticker]
			tracker.RecordHysteresisDrop(ticker, rank, topN, bufferLimit, isExisting)
		}
	}

	// Sort selection to maintain the original ranked order (by score)
	tickerIndices := make(map[string]int)
	for idx, ticker := range sortedKeys {
		tickerIndices[ticker] = idx
	}
	sort.Slice(selected, func(i, j int) bool {
		return tickerIndices[selected[i]] < tickerIndices[selected[j]]
	})

	return selected
}

// ApplyRebalancingBand adjusts target weights to preserve existing weights if the difference is < tolerance.
func ApplyRebalancingBand(
	selectedKeys []string,
	targetWeights map[string]float64,
	existingHoldings map[string]float64,
	rebalanceTolerance float64,
) map[string]float64 {
	if len(existingHoldings) == 0 {
		return targetWeights
	}

	lockedWeights := make(map[string]float64)
	var sumLocked float64
	var sumNonLockedTarget float64
	nonLockedKeys := []string{}

	// Convert percentage (e.g. 0.10) to decimal (0.0010)
	toleranceLimit := rebalanceTolerance * 0.01

	for _, ticker := range selectedKeys {
		targetW := targetWeights[ticker]
		if oldW, ok := existingHoldings[ticker]; ok {
			if math.Abs(targetW-oldW) < toleranceLimit {
				lockedWeights[ticker] = oldW
				sumLocked += oldW
				continue
			}
		}
		nonLockedKeys = append(nonLockedKeys, ticker)
		sumNonLockedTarget += targetW
	}

	if len(lockedWeights) == 0 {
		return targetWeights
	}

	var totalTargetSum float64
	for _, w := range targetWeights {
		totalTargetSum += w
	}
	targetBudget := 1.0
	if totalTargetSum < 0.9999 && totalTargetSum > 0 {
		targetBudget = totalTargetSum
	}

	if sumNonLockedTarget <= 0 {
		// All selected stocks are within the tolerance band.
		if totalTargetSum < 0.9999 {
			return lockedWeights
		}
		var sum float64
		for _, w := range lockedWeights {
			sum += w
		}
		if sum > 0 {
			normalized := make(map[string]float64)
			for ticker, w := range lockedWeights {
				normalized[ticker] = w / sum
			}
			return normalized
		}
		return targetWeights
	}

	if sumLocked >= targetBudget {
		return targetWeights
	}

	finalWeights := make(map[string]float64)
	maps.Copy(finalWeights, lockedWeights)
	remainingWeight := targetBudget - sumLocked
	for _, ticker := range nonLockedKeys {
		finalWeights[ticker] = targetWeights[ticker] * (remainingWeight / sumNonLockedTarget)
	}

	return finalWeights
}

// ScoreEarlyMultibagger computes a 100-point invariant reference-bounded scoring matrix for early-stage / pre-breakout multibagger candidates.
func ScoreEarlyMultibagger(
	ctx context.Context,
	activeKeys []string,
	fundamentals map[string]yfinance.Fundamentals,
	fullHistory map[string]*yfinance.HistoricalData,
	hardFilters *config.HardFilters,
	asOfDate ...string,
) map[string]float64 {
	scores, _, _, _ := ScoreEarlyMultibaggerWithDetails(ctx, activeKeys, fundamentals, fullHistory, hardFilters, asOfDate...)
	return scores
}

// ScoreEarlyMultibaggerWithDetails computes a 100-point invariant reference-bounded scoring matrix alongside
// pre-multiplier scores, base duration multipliers, and DSO multipliers.
func ScoreEarlyMultibaggerWithDetails(
	ctx context.Context,
	activeKeys []string,
	fundamentals map[string]yfinance.Fundamentals,
	fullHistory map[string]*yfinance.HistoricalData,
	hardFilters *config.HardFilters,
	asOfDate ...string,
) (scores, preMultScores, baseMults, dsoMults map[string]float64) {
	slog.InfoContext(ctx, "score.earlymb_start", "candidates", len(activeKeys))

	var settledDate time.Time
	if len(asOfDate) > 0 && asOfDate[0] != "" {
		if pt, err := marketdata.SessionCloseTime(asOfDate[0]); err == nil {
			settledDate = pt
		} else if pt, err := time.Parse("2006-01-02", asOfDate[0]); err == nil {
			settledDate = pt
		}
	}

	// Fetch 1-year benchmark prices for Relative Strength calculation & Regime Sentry
	benchSym := GetBenchmarkSymbolForIndex("", activeKeys)
	benchHist, bErr := yfinance.FetchHistoricalDataWithTimestamps(ctx, benchSym, "1y")
	var benchCloses []float64
	var benchTS []int64
	if bErr == nil && benchHist != nil {
		benchCloses = benchHist.Closes
		benchTS = benchHist.Timestamps
	}

	scores = make(map[string]float64)
	preMultScores = make(map[string]float64)
	baseMults = make(map[string]float64)
	dsoMults = make(map[string]float64)
	for _, t := range activeKeys {
		f := fundamentals[t]
		hist := fullHistory[t]

		wIdioRS := 40.0
		wVCP := 40.0
		wVol := 10.0
		wDeliv := 10.0

		if hardFilters != nil {
			if hardFilters.ScoreWeightIdiosyncraticRS > 0 {
				wIdioRS = hardFilters.ScoreWeightIdiosyncraticRS
			}
			if hardFilters.ScoreWeightVCPTightness > 0 {
				wVCP = hardFilters.ScoreWeightVCPTightness
			}
			if hardFilters.ScoreWeightVolumeFootprint > 0 {
				wVol = hardFilters.ScoreWeightVolumeFootprint
			}
			if hardFilters.ScoreWeightDeliveryDelta > 0 {
				wDeliv = hardFilters.ScoreWeightDeliveryDelta
			}
		}

		// Pillar 1: Idiosyncratic Momentum (Composite RS in [-30%, +70%], date-aligned vs benchmark)
		compRS, _, _, _ := yfinance.CalculateCompositeRSAligned(hist.Closes, hist.Timestamps, benchCloses, benchTS, t)
		p1 := NormScore(compRS, CompositeRSBounds, wIdioRS, false)

		// Pillar 2: Pure Volatility Contraction Tightness (VCP ATR Ratio in [0.25, 0.75])
		vcpRatio, _ := yfinance.CalculateVCPTightness(hist.Closes, hist.Opens)
		p2 := NormScore(vcpRatio, VCPRatioBounds, wVCP, true)

		// Pillar 3: Volume Footprint (Winsorized RVOL Z-Score + Bounded Decayed Pocket Pivot)
		rvolMult := 4.0
		if hardFilters != nil && hardFilters.RVOLWinsorizeMultiplier > 0 {
			rvolMult = hardFilters.RVOLWinsorizeMultiplier
		}
		rvolZ := yfinance.CalculateWinsorizedRVOLZScore(hist.Volumes, 5, 50, rvolMult)
		p3a := NormScore(rvolZ, RVOLZBounds, wVol*0.5, false)

		decayedPPScore, _ := yfinance.CalculateDecayedPocketPivot(hist.Closes, hist.Opens, hist.Volumes, 10, 0.25)
		p3b := NormScore(decayedPPScore, PocketPivotBounds, wVol*0.5, false)
		p3 := p3a + p3b

		// Pillar 4: Pure spot 1D delivery delta only.
		// RDM_10 (10-session rolling delivery) was empirically tested 2026-11-10
		// and showed IC = -0.0626 (t=-1.61) within Stage-1 survivors and
		// IC = -0.0307 (t=-2.11) in near-miss cohort — statistically significant
		// negative drag. ScoreAccel also shelved same date (IC=-0.0571, t=-6.15).
		// Do not reintroduce without a regime-stratified retest.
		// Reference: docs/book/5-10-Research-RDM.md
		delivDelta, _, _, _ := yfinance.GetDeliveryDelta(f.DeliveryHistory, settledDate, 0)
		p4 := NormScore(delivDelta, DeliveryDeltaBounds, wDeliv, false)

		// Dampen speculative intraday churn in Pillar 3
		p3 = ApplyDeliveryQualityToPillar3(p3, delivDelta)

		// 1. Compute orthogonal 4-pillar sum (Range: 0.0 - 100.0)
		pillarsSum := p1 + p2 + p3 + p4

		// 2. Apply non-linear structural interaction modifiers
		var closePx, sma20, atr10 float64
		ret1d := 0.0
		if hist != nil && len(hist.Closes) > 0 {
			closePx, sma20, atr10 = CalculateSMA20AndATR10(hist.Closes, hist.Opens)
			if len(hist.Closes) >= 2 && hist.Closes[len(hist.Closes)-2] > 0 {
				prevC := hist.Closes[len(hist.Closes)-2]
				currC := hist.Closes[len(hist.Closes)-1]
				ret1d = (currC - prevC) / prevC
			}
		}
		mod, _, _, _ := CalculateInteractionModifiers(vcpRatio, delivDelta, closePx, sma20, atr10, ret1d)
		finalRawScore := math.Round(pillarsSum*mod*10.0) / 10.0

		// 3. Bound score within [0.0, 100.0]
		if finalRawScore > 100.0 {
			finalRawScore = 100.0
		} else if finalRawScore < 0.0 {
			finalRawScore = 0.0
		}

		// Base duration graduated multiplier:
		// 0-1 week base: multiplier x0.50
		// 2-3 weeks base: multiplier x0.75
		// 4+ weeks base: multiplier x1.00
		baseMult := 1.0
		if hist != nil && len(hist.Closes) >= 20 {
			minProx := 0.85
			if hardFilters != nil && hardFilters.MinProximity52WHigh > 0 {
				minProx = hardFilters.MinProximity52WHigh
			}
			weeks, _ := yfinance.CalculateBaseDurationWeeks(hist.Closes, minProx)
			baseMult = BaseDurationMultiplier(weeks)
		}

		// Working capital graduated penalty:
		// DSO expansion between 15% and 20% triggers a 0.90x scoring discount
		dsoMult := 1.0
		if _, dsoPrev, dsoLatest := yfinance.CalculateDSO(&f); dsoPrev > 0 {
			dsoDeltaPct := ((dsoLatest - dsoPrev) / dsoPrev) * 100.0
			if dsoDeltaPct > 15.0 && dsoDeltaPct <= 20.0 {
				dsoMult = 0.90
			}
		}

		preMultScores[t] = finalRawScore
		baseMults[t] = baseMult
		dsoMults[t] = dsoMult
		scores[t] = finalRawScore * baseMult * dsoMult
	}

	sort.Slice(activeKeys, func(i, j int) bool {
		scoreI := scores[activeKeys[i]]
		scoreJ := scores[activeKeys[j]]
		if math.Abs(scoreI-scoreJ) < 1e-9 {
			return fundamentals[activeKeys[i]].MarketCap < fundamentals[activeKeys[j]].MarketCap
		}
		return scoreI > scoreJ
	})

	if len(activeKeys) > 0 {
		nSurv := len(activeKeys)
		p90 := scores[activeKeys[int(float64(nSurv)*0.10)]]
		p75 := scores[activeKeys[int(float64(nSurv)*0.25)]]
		p50 := scores[activeKeys[int(float64(nSurv)*0.50)]]
		p40 := scores[activeKeys[int(float64(nSurv)*0.60)]]
		p25 := scores[activeKeys[int(float64(nSurv)*0.75)]]
		slog.InfoContext(ctx, "score.earlymb_distribution", "survivors", nSurv, "p90", p90, "p75", p75, "p50", p50, "p40", p40, "p25", p25)
	}

	return scores, preMultScores, baseMults, dsoMults
}

func lookupTrailingScoreStats(m map[string]TrailingScoreStats, ticker string) (TrailingScoreStats, bool) {
	if len(m) == 0 {
		return TrailingScoreStats{}, false
	}
	if ts, ok := m[ticker]; ok {
		return ts, true
	}
	cleanSym := strings.TrimPrefix(strings.TrimPrefix(ticker, "NSE:"), "BSE:")
	if ts, ok := m[cleanSym]; ok {
		return ts, true
	}
	if ts, ok := m["NSE:"+cleanSym]; ok {
		return ts, true
	}
	return TrailingScoreStats{}, false
}

// ApplyEarlyMB5DSmoothing applies 5-day score smoothing (0.30*spot + 0.70*5D_avg when >=3 trailing
// Stage-1 sessions exist, else spot) across activeKeys, re-sorts activeKeys by the smoothed score,
// and returns smoothed scores alongside trailing 5D averages, ScoreAccel, and pool sigma.
func ApplyEarlyMB5DSmoothing(
	activeKeys []string,
	spotScores map[string]float64,
	trailing map[string]TrailingScoreStats,
	fundamentals map[string]yfinance.Fundamentals,
) (smoothed map[string]float64, avg5D map[string]float64, accel map[string]float64, poolSigma float64) {
	smoothed = make(map[string]float64, len(spotScores))
	avg5D = make(map[string]float64, len(spotScores))
	accel = make(map[string]float64, len(spotScores))

	spotVals := make([]float64, 0, len(activeKeys))
	for _, k := range activeKeys {
		if s := spotScores[k]; s > 0 {
			spotVals = append(spotVals, s)
		}
	}
	poolSigma = yfinance.CalculatePoolSigma(spotVals, 1.0)

	for _, t := range activeKeys {
		spot := spotScores[t]
		ts, ok := lookupTrailingScoreStats(trailing, t)
		if ok && ts.Count > 0 {
			avg5D[t] = ts.Avg5D
		}
		smoothed[t] = yfinance.SmoothScore5D(spot, ts.Avg5D, ts.Count)
		if ok && ts.Count >= yfinance.ScoreSmoothingMinSessions && ts.Avg5D > 0 {
			accel[t] = (spot - ts.Avg5D) / poolSigma
		}
	}

	sort.Slice(activeKeys, func(i, j int) bool {
		si := smoothed[activeKeys[i]]
		sj := smoothed[activeKeys[j]]
		if math.Abs(si-sj) < 1e-9 {
			return fundamentals[activeKeys[i]].MarketCap < fundamentals[activeKeys[j]].MarketCap
		}
		return si > sj
	})

	return smoothed, avg5D, accel, poolSigma
}

// SelectTopNEarlyMultibagger filters top N constituents applying market regime scaling, score cutoffs, and sector caps.
func SelectTopNEarlyMultibagger(
	activeKeys []string,
	scores map[string]float64,
	fundamentals map[string]yfinance.Fundamentals,
	fullHistory map[string]*yfinance.HistoricalData,
	hardFilters *config.HardFilters,
	topN int,
	existingHoldings map[string]float64,
	hysteresisBuffer int,
	tracker *selectiontracker.Tracker,
) []string {
	return SelectTopNEarlyMultibaggerWithCooldown(activeKeys, scores, fundamentals, fullHistory, hardFilters, topN, existingHoldings, hysteresisBuffer, tracker, nil, 0, 0)
}

// SelectTopNEarlyMultibaggerWithCooldown filters top N constituents applying market regime scaling, score cutoffs, sector caps, and anti-churn cooldown.
func SelectTopNEarlyMultibaggerWithCooldown(
	activeKeys []string,
	scores map[string]float64,
	fundamentals map[string]yfinance.Fundamentals,
	fullHistory map[string]*yfinance.HistoricalData,
	hardFilters *config.HardFilters,
	topN int,
	existingHoldings map[string]float64,
	hysteresisBuffer int,
	tracker *selectiontracker.Tracker,
	recentExits map[string]time.Time,
	cooldownDays int,
	bypassRank int,
	smartHysteresis ...SmartHysteresisConfig,
) []string {
	// 1. Calculate Market Regime Multiplier R_regime
	regimePeriod := 50
	regimeFloor := 0.20
	minEffectiveScore := 30.0
	if hardFilters != nil {
		if hardFilters.RegimeBenchmarkSMAPeriod > 0 {
			regimePeriod = hardFilters.RegimeBenchmarkSMAPeriod
		}
		if hardFilters.RegimeMinConfidenceFloor > 0 {
			regimeFloor = hardFilters.RegimeMinConfidenceFloor
		}
		if hardFilters.MinEffectiveScoreThreshold > 0 {
			minEffectiveScore = hardFilters.MinEffectiveScoreThreshold
		}
	}

	benchSym := GetBenchmarkSymbolForIndex("", activeKeys)
	benchHist, _ := yfinance.FetchHistoricalDataWithTimestamps(context.Background(), benchSym, "1y")
	var benchCloses []float64
	if benchHist != nil {
		benchCloses = benchHist.Closes
	}
	rRaw, rRegime := yfinance.CalculateSmoothedBenchmarkRegimeWithRaw(benchCloses, regimePeriod, regimeFloor)
	if len(smartHysteresis) > 0 && smartHysteresis[0].RegimeMultiplier > 0 {
		rRegime = smartHysteresis[0].RegimeMultiplier
		rRaw = rRegime
	}
	slog.Info("select.earlymb_regime_sentry", "r_raw", rRaw, "r_regime", rRegime, "min_effective_score", minEffectiveScore)

	maxPerSector := hardFilters.MaxStocksPerSector
	if maxPerSector <= 0 {
		maxPerSector = 5
	}
	slog.Info("select.earlymb_sector_caps", "max_per_sector", maxPerSector)

	var sectorCapCandidates []string
	sectorCounts := make(map[string]int)
	sectorTopTickers := make(map[string][]string)

	tracker.RegimeMultiplier = rRegime
	tracker.RawRegimeMultiplier = rRaw

	var rawScores map[string]float64
	if len(smartHysteresis) > 0 && len(smartHysteresis[0].RawScores) > 0 {
		rawScores = smartHysteresis[0].RawScores
	}

	for rankIdx, t := range activeKeys {
		rank := rankIdx + 1
		smoothedScore := scores[t]
		isExistingHolding := existingHoldings != nil && existingHoldings[t] > 0

		var rawScore float64
		hasRaw := false
		if rawScores != nil {
			if rVal, ok := rawScores[t]; ok {
				rawScore = rVal
				hasRaw = true
			}
		}

		if !hasRaw {
			allowMissing := len(smartHysteresis) == 0 || smartHysteresis[0].AllowMissingRawScores
			if isExistingHolding || allowMissing {
				rawScore = smoothedScore
				if !isExistingHolding {
					slog.Warn("select.earlymb_dual_gate_fallback_allowed", "ticker", t,
						"msg", "RawScores missing; falling back to smoothedScore under AllowMissingRawScores option")
				}
			} else {
				tracker.RecordScoreThresholdDrop(t, "Dual Gate Deficit: MISSING-RAW-SCORE (Un-smoothed spot score unavailable)")
				continue
			}
		}
		effectiveScore := smoothedScore * rRegime
		tracker.RecordScore(t, rawScore, effectiveScore, rank)

		// Dual Gate: Only applies to new entry candidates; existing holdings are governed by regime stop-loss / trailing exits
		if !isExistingHolding {
			gateRes := PassesDualGate(rawScore, smoothedScore, rRegime, minEffectiveScore)
			if !gateRes.PassesBoth {
				tracker.RecordScoreThresholdDrop(t, fmt.Sprintf("Dual Gate Deficit: %s (Spot Gap: %.2f pt, Hurdle: %.2f) [Raw Score: %.1f, Smoothed: %.1f, R_regime: %.4f]",
					gateRes.DisqualReason, gateRes.SpotGapPts, gateRes.SpotHurdlePts, rawScore, smoothedScore, rRegime))
				continue
			}
		} else if effectiveScore < minEffectiveScore {
			// Existing holding failing baseline effective gate
			tracker.RecordScoreThresholdDrop(t, fmt.Sprintf("Effective Score (%.1f) below Regime Minimum Threshold (%.1f) [Raw Score: %.1f, R_regime: %.4f]",
				effectiveScore, minEffectiveScore, rawScore, rRegime))
			continue
		}

		f := fundamentals[t]
		sec := f.Sector
		if sec == "" {
			sec = "Unknown"
		}

		hist := fullHistory[t]
		var vcpRatio float64
		var prox52 float64
		var weeksInBase int
		var rvolZ float64
		if hist != nil {
			vcpRatio, _ = yfinance.CalculateVCPTightness(hist.Closes, hist.Opens)
			prox52 = yfinance.CalculateProximity52W(hist.Closes)
			weeksInBase, _ = yfinance.CalculateBaseDurationWeeks(hist.Closes, hardFilters.MinProximity52WHigh)
			rvolZ = yfinance.CalculateWinsorizedRVOLZScore(hist.Volumes, 5, 50, 4.0)
		}

		// Entry-only OVEREXT-DEFER gate: defer stretched new entries (Z > 1.5) before sector-cap sizing
		// so remaining qualified names receive full allocation instead of splitting sector caps with deferred entries.
		if !isExistingHolding && hist != nil && len(hist.Closes) > 0 {
			closePx, sma20, atr10 := CalculateSMA20AndATR10(hist.Closes, hist.Opens)
			if z, over := IsPivotOverextended(closePx, sma20, atr10); over {
				tracker.RecordScoreThresholdDrop(t, fmt.Sprintf("OVEREXT-DEFER (Z %+.2f > +%.1f) [Raw Score: %.1f, Smoothed: %.1f]",
					z, MaxEntryPivotZ, rawScore, smoothedScore))
				continue
			}
		}
		var settledDate time.Time
		if len(smartHysteresis) > 0 {
			if !smartHysteresis[0].AsOf.IsZero() {
				settledDate = smartHysteresis[0].AsOf
			} else if smartHysteresis[0].AsOfDate != "" {
				if pt, err := marketdata.SessionCloseTime(smartHysteresis[0].AsOfDate); err == nil {
					settledDate = pt
				} else if pt, err := time.Parse("2006-01-02", smartHysteresis[0].AsOfDate); err == nil {
					settledDate = pt
				}
			}
		}
		delivDelta, delivAvg5D, delivBase20D, delivErr := yfinance.GetDeliveryDelta(f.DeliveryHistory, settledDate, 0)
		var baseTag string
		if weeksInBase <= 1 {
			baseTag = " (0.50x Base Mult)"
		} else if weeksInBase <= 3 {
			baseTag = " (0.75x Base Mult)"
		}
		var driverStr string
		if delivErr == nil {
			driverStr = fmt.Sprintf("Pre-Breakout Setup: Base %dW%s (VCP %.2f), 52W Prox %.1f%%, RVOL Z %+.1f, Deliv Delta %+.1f%% (5D: %.1f%%, 20D Base: %.1f%%)",
				weeksInBase, baseTag, vcpRatio, prox52*100.0, rvolZ, delivDelta*100.0, delivAvg5D*100.0, delivBase20D*100.0)
		} else {
			driverStr = fmt.Sprintf("Pre-Breakout Setup: Base %dW%s (VCP %.2f), 52W Prox %.1f%%, RVOL Z %+.1f, Deliv Delta %+.1f%% (Neutral)",
				weeksInBase, baseTag, vcpRatio, prox52*100.0, rvolZ, delivDelta*100.0)
		}
		tracker.RecordAdditionDriver(t, driverStr)

		// Canonical Quarantine Evaluation (T0):
		// New entrants undergo spot delivery flight (<= -8.0%), 1D factor drop (<= -4.0pt), and 3D factor bleed (<= -8.0pt).
		// Existing portfolio holdings remain strictly exempt.
		if !isExistingHolding {
			if len(smartHysteresis) > 0 && len(smartHysteresis[0].PreMultHistories) > 0 && len(smartHysteresis[0].TradingCalendarDesc) >= 2 {
				cfg := smartHysteresis[0]
				preMult := rawScore
				if pVal, ok := cfg.PreMultScores[t]; ok && pVal > 0 {
					preMult = pVal
				}
				bT0 := 1.0
				if bVal, ok := cfg.BaseMultsT0[t]; ok && bVal > 0 {
					bT0 = bVal
				}
				bT1 := 1.0
				if bVal, ok := cfg.BaseMultsT1[t]; ok && bVal > 0 {
					bT1 = bVal
				}
				qStatus := IsCandidateQuarantined(preMult, delivDelta, cfg.TradingCalendarDesc, cfg.PreMultHistories[t], vcpRatio, bT0, bT1)
				if qStatus.Verdict == VerdictQuarantined {
					tracker.RecordCooldownDrop(t, fmt.Sprintf("Quarantined: %s", qStatus.Reason))
					continue
				}
			} else {
				// Fallback when pre-multiplier history is not supplied (e.g. standalone test calls or simple scoring):
				if delivDelta <= -0.08 {
					tracker.RecordCooldownDrop(t, fmt.Sprintf("Quarantined: Institutional delivery distribution (Deliv Δ %+.1f%% <= -8.0%%)", delivDelta*100.0))
					continue
				}
				if len(smartHysteresis) > 0 && smartHysteresis[0].QuarantinedTickers != nil {
					cleanSym := strings.TrimPrefix(t, "NSE:")
					cleanSym = strings.TrimPrefix(cleanSym, "BSE:")
					qReason, isQuar := smartHysteresis[0].QuarantinedTickers[t]
					if !isQuar {
						qReason, isQuar = smartHysteresis[0].QuarantinedTickers[cleanSym]
					}
					if !isQuar {
						qReason, isQuar = smartHysteresis[0].QuarantinedTickers["NSE:"+cleanSym]
					}
					if isQuar {
						tracker.RecordCooldownDrop(t, fmt.Sprintf("Quarantined: %s", qReason))
						continue
					}
				}
			}
		}

		// Structural Launchpad Gate: Bar UNFORMED setups (VCP > 0.85 without momentum) from new selection.
		// Table D2 empirical validation proves UNFORMED setups carry negative forward alpha (-3.68% at T+21,
		// 38.1% win rate at T+10 across N=2,901 observations).
		if (existingHoldings == nil || existingHoldings[t] <= 0) && vcpRatio > 0.85 {
			var compRS float64
			if hist != nil && benchHist != nil && len(hist.Closes) >= 60 {
				compRS, _, _, _ = yfinance.CalculateCompositeRSAligned(hist.Closes, hist.Timestamps, benchHist.Closes, benchHist.Timestamps, t)
			}
			// In Launchpad taxonomy, VCP > 0.85 is UNFORMED unless it has established momentum (MOM-LOOSE: Comp RS >= +30.0%)
			// or sudden velocity pop (VELOCITY-POP: 1D Delta >= 4.0pt).
			if compRS < 0.30 {
				tracker.RecordScoreThresholdDrop(t, fmt.Sprintf("Disqualified: UNFORMED setup (VCP %.2f > 0.85, Comp RS %+.1f%% < +30.0%%)",
					vcpRatio, compRS*100.0))
				continue
			}
		}

		secMax := hardFilters.GetMaxStocksForSector(sec)
		if sectorCounts[sec] >= secMax {
			tracker.RecordSectorCapDrop(t, sec, sectorTopTickers[sec])
			continue
		}
		sectorCounts[sec]++
		sectorTopTickers[sec] = append(sectorTopTickers[sec], t)
		sectorCapCandidates = append(sectorCapCandidates, t)
	}

	bufferLimit := topN + hysteresisBuffer
	slog.Info("select.earlymb_hysteresis", "top_n", topN, "buffer_limit", bufferLimit)
	fmt.Printf("Applying Hysteresis Buffer Zone (Top %d target, existing kept up to rank %d)...\n", topN, bufferLimit)
	smartCfg := resolveSmartHysteresis(scores, fundamentals, smartHysteresis)
	return ApplyHysteresisSelectionSmart(sectorCapCandidates, existingHoldings, topN, bufferLimit, tracker, recentExits, cooldownDays, bypassRank, smartCfg)
}

// NormalizeEarlyMultibaggerWeights normalizes weights proportionally to scores and enforces sector caps.
func NormalizeEarlyMultibaggerWeights(
	selectedKeys []string,
	scores map[string]float64,
	fundamentals map[string]yfinance.Fundamentals,
	hardFilters *config.HardFilters,
	existingHoldings map[string]float64,
	rebalanceTolerance float64,
) map[string]float64 {
	return NormalizeMultibaggerWeights(selectedKeys, scores, fundamentals, hardFilters, existingHoldings, rebalanceTolerance)
}

// BaseDurationMultiplier returns the graduated production scoring multiplier
// based on the consecutive weeks a stock spent in the upper base zone.
func BaseDurationMultiplier(weeksInZone int) float64 {
	switch {
	case weeksInZone >= 4:
		return 1.0
	case weeksInZone >= 2:
		return 0.75
	default:
		return 0.50
	}
}

// MaxEntryPivotZ is the upper pivot Z-score threshold for new entries,
// matching the PIVOT-OVEREXTENDED boundary.
const MaxEntryPivotZ = 1.5

// IsPivotOverextended evaluates whether (closePx - sma20) / atr10 exceeds MaxEntryPivotZ.
// Fails open (0, false) if closePx <= 0, sma20 <= 0, or atr10 <= 0.
func IsPivotOverextended(closePx, sma20, atr10 float64) (float64, bool) {
	if closePx <= 0 || sma20 <= 0 || atr10 <= 0 {
		return 0, false
	}
	z := (closePx - sma20) / atr10
	return z, z > MaxEntryPivotZ
}

// CalculatePivotProximityDampener scores the entry timing relative to base formation.
// - Awards up to +15% boost for entries tightly coiled around 20-SMA (|Z| <= 0.5 ATR10)
// - Penalizes overextended momentum (Z > 1.5 ATR10) down to a 0.50x floor
// - Penalizes structural base breakdowns (Z < -1.5 ATR10) down to a 0.60x floor
func CalculatePivotProximityDampener(closePx, sma20, atr10 float64) float64 {
	if atr10 <= 0.0 || sma20 <= 0.0 {
		return 1.0
	}

	zBase := (closePx - sma20) / atr10

	switch {
	// 1. Ideal Base Pivot Coil: Price within +/- 0.5 ATR of 20-SMA
	case zBase >= -0.5 && zBase <= 0.5:
		return 1.15

	// 2. Initial Breakout Thrust: +0.5 to +1.5 ATR
	case zBase > 0.5 && zBase <= 1.5:
		// Linear slope from 1.15x down to 1.00x
		return 1.15 - 0.15*(zBase-0.5)

	// 3. Overextended Impulse Wave: Z > 1.5 ATR
	case zBase > 1.5:
		// Shaves 25% per ATR above 1.5, floor at 0.50x
		return math.Max(0.50, 1.00-0.25*(zBase-1.5))

	// 4. Minor Base Dip: -0.5 to -1.5 ATR
	case zBase < -0.5 && zBase >= -1.5:
		return 1.15 + 0.15*(zBase+0.5) // 1.15 down to 1.00x

	// 5. Base Breakdown: Z < -1.5 ATR
	default:
		return math.Max(0.60, 1.00+0.20*(zBase+1.5))
	}
}

// CalculateInteractionModifiers calculates non-linear structural dampeners for Stage-2 scoring:
// - vcpDampener: Penalizes loose bases (VCP > 0.85) down to a floor of 0.50x.
// - delivMultiplier: Asymmetric multiplier [0.60x, 1.20x] for institutional demat absorption.
// - pivotDampener: Continuous Pivot Proximity modifier [0.50x, 1.15x] relative to 20-SMA base.
//   Guard: Sweet-spot boost (>1.0x) is suppressed if 1D price return < -4.0% or delivDelta < -5.0%.
func CalculateInteractionModifiers(
	vcpRatio float64,
	delivDelta float64,
	closePx float64,
	sma20 float64,
	atr10 float64,
	ret1dOpt ...float64,
) (float64, float64, float64, float64) {
	// 1. Volatility Base Contraction Dampener (Dvcp)
	vcpDampener := 1.0
	if vcpRatio > 0.85 {
		vcpDampener = math.Max(0.50, 1.0-0.50*(vcpRatio-0.85))
	}

	// 2. Asymmetric Institutional Delivery Multiplier (Mdeliv)
	clampedDelivDelta := math.Max(-0.20, math.Min(0.10, delivDelta))
	delivMultiplier := 1.0 + (2.0 * clampedDelivDelta)

	// 3. Continuous Pivot Proximity Modifier (Dpivot)
	pivotDampener := CalculatePivotProximityDampener(closePx, sma20, atr10)

	// Distribution crash / breakdown guard:
	// A single-day price crash (ret1d < -4.0%) or heavy delivery outflow (delivDelta < -5.0%)
	// crashing down into the 20-SMA is an active distribution breakdown, not a tight base coil.
	// Suppress the >1.0x sweet-spot bonus.
	ret1d := 0.0
	if len(ret1dOpt) > 0 {
		ret1d = ret1dOpt[0]
	}
	if (ret1d < -0.04 || delivDelta < -0.05) && pivotDampener > 1.0 {
		pivotDampener = 1.0
	}

	totalModifier := vcpDampener * delivMultiplier * pivotDampener
	return totalModifier, vcpDampener, delivMultiplier, pivotDampener
}

// CalculateSMA20AndATR10 computes the 20-day Simple Moving Average and 10-day Average True Range (unnormalized price units).
func CalculateSMA20AndATR10(closes, opens []float64) (closePx float64, sma20 float64, atr10 float64) {
	return yfinance.CalculateSMA20AndATR10(closes, opens)
}

// ApplyDeliveryQualityToPillar3 dampens speculative intraday churn in Pillar 3 volume scoring
// when high-volume days are accompanied by delivery outflows.
func ApplyDeliveryQualityToPillar3(rawPillar3Score float64, delivDelta float64) float64 {
	return yfinance.ApplyDeliveryQualityToPillar3(rawPillar3Score, delivDelta)
}
