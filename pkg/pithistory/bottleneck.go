// ============================================================================
// PRIMARY BOTTLENECK GATE — CLASSIFICATION OVERHAUL
// pkg/pithistory/bottleneck.go
//
// PROBLEM: Output collapsed each gate into one vague phrase ("Cash Flow Quality check failed",
// "Below 200-SMA", etc.) that hid severity, direction, and root cause.
// This module provides every Structural / Fixable gate with a machine-sortable,
// fixed-width CODE plus a detail string built from real underlying numbers,
// so Section 9 (Near-Miss Radar) and Section 1 (Stage-1 Attrition) become genuinely
// explanatory instead of truncated prose.
// ============================================================================

package pithistory

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/raghavkgarg/mycase/pkg/yfinance"
)

// BottleneckDetail is the unified output type for every gate classifier.
// Code is fixed-width and terminal-friendly; Detail carries the real figures.
type BottleneckDetail struct {
	Code      string // e.g. "CF-LOSS", "DSO-SEVERE", "52W-NEAR", "ROCE-WEAK", "SMA-BORDER"
	Detail    string // human-readable, numbers-first, no filler words
	Proximity string // concise gap to clearing, e.g. "0.20pt gap", "0.05x D/E gap", "1.3pt DSO gap"
}

var (
	reDSO       = regexp.MustCompile(`\+([0-9.]+)%`)
	re52W       = regexp.MustCompile(`([0-9.]+)%`)
	reSMA       = regexp.MustCompile(`([0-9.]+)\s*<\s*([0-9.]+)`)
	reDebt      = regexp.MustCompile(`([0-9.]+)\s*>=`)
	reROE       = regexp.MustCompile(`([0-9.]+)%`)
	reIntCov    = regexp.MustCompile(`([0-9.]+)\s*<`)
	reBaseWeeks = regexp.MustCompile(`([0-9]+)\s*week`)
)

// ----------------------------------------------------------------------------
// 1. CASH FLOW QUALITY
// ----------------------------------------------------------------------------
// Splits one bucket into four genuinely different situations:
//   CF-LOSS   : company is unprofitable (NI < 0) AND burning cash — real distress
//   CF-LAG    : profitable, but cash hasn't caught up to earnings yet
//   CF-NORM   : negative OCF is NORMAL for this business model (lenders, developers)
//   CF-NODATA : cash flow statement didn't parse (e.g. insurers) — not a real signal
func classifyCashFlow(pat, ocf, fcf float64, sector string) BottleneckDetail {
	return classifyCashFlowWithContext(pat, ocf, fcf, sector, "")
}

func classifyCashFlowWithContext(pat, ocf, fcf float64, sector string, rawJSON string, metrics ...float64) BottleneckDetail {
	conciseSec := formatConciseSector(sector)
	switch {
	case pat < 0:
		return BottleneckDetail{
			Code:      "CF-LOSS",
			Detail:    fmt.Sprintf("NI -₹%.1fCr, CFO %+.1fCr", math.Abs(pat)/1e7, ocf/1e7),
			Proximity: fmt.Sprintf("₹%.0fCr PAT gap", math.Abs(pat)/1e7),
		}
	case ocf == 0:
		return BottleneckDetail{
			Code:      "CF-NODATA",
			Detail:    fmt.Sprintf("CFO unreported (%s)", conciseSec),
			Proximity: "No CFO",
		}
	case isLenderOrDeveloper(sector):
		reliefFailReason, prox := evaluateSectorReliefFailure(sector, pat, rawJSON, metrics...)
		return BottleneckDetail{
			Code:      "CF-SECTOR",
			Detail:    fmt.Sprintf("PAT ₹%.1fCr, CFO %+.1fCr (%s)", pat/1e7, ocf/1e7, reliefFailReason),
			Proximity: prox,
		}
	default:
		ratioStr := "0.00x"
		gap := 0.25
		if pat > 0 {
			ratio := ocf / pat
			ratioStr = fmt.Sprintf("%.2fx", ratio)
			gap = 0.25 - ratio
		}
		return BottleneckDetail{
			Code:      "CF-LAG",
			Detail:    fmt.Sprintf("PAT ₹%.1fCr, CFO %+.1fCr (CFO/PAT: %s, min 0.25x)", pat/1e7, ocf/1e7, ratioStr),
			Proximity: fmt.Sprintf("%.2fx CFO gap", gap),
		}
	}
}

func evaluateSectorReliefFailure(sector string, pat float64, rawJSON string, metrics ...float64) (string, string) {
	conciseSec := formatConciseSector(sector)
	vcp := 0.0
	deliv := 0.0
	rs := 0.0
	hasVCP := false
	hasDeliv := false
	hasRS := false
	if len(metrics) > 0 {
		vcp = metrics[0]
		hasVCP = true
	}
	if len(metrics) > 1 {
		deliv = metrics[1]
		hasDeliv = true
	}
	if len(metrics) > 2 {
		rs = metrics[2]
		hasRS = true
	}

	var f yfinance.Fundamentals
	if rawJSON != "" {
		_ = json.Unmarshal([]byte(rawJSON), &f)
	}

	effROE := f.ROE
	if effROE <= 0 && f.NetIncome > 0 && f.PBRatio > 0 && f.MarketCap > 0 {
		equity := f.MarketCap / f.PBRatio
		if equity > 0 {
			effROE = f.NetIncome / equity
		}
	}

	// 1. Delivery Outflow / Negative delivery
	if hasDeliv && deliv < 0.0 {
		return fmt.Sprintf("Relief fail: Deliv %+.1f%% < 0%%", deliv*100.0), fmt.Sprintf("%.1f%% Deliv", math.Abs(deliv)*100.0)
	}

	// 2. Loose VCP Ratio (> 1.25)
	if hasVCP && vcp > 1.25 {
		return fmt.Sprintf("Relief fail: VCP %.2f > 1.25", vcp), fmt.Sprintf("%.2f VCP", vcp-1.25)
	}

	// 3. Negative relative strength (Comp RS <= 0.0)
	if hasRS && rs <= 0.0 {
		return fmt.Sprintf("Relief fail: Comp RS %+.1f%% <= 0%%", rs*100.0), fmt.Sprintf("%.1f%% RS", math.Abs(rs)*100.0)
	}

	// 4. Sub-threshold ROE for Financial Services (< 12.0%)
	isFin := strings.Contains(strings.ToLower(sector), "finan") || strings.Contains(strings.ToLower(sector), "bank")
	if isFin && effROE > 0 && effROE < 0.12 {
		gap := (0.12 - effROE) * 100.0
		return fmt.Sprintf("Relief fail: ROE %.1f%% < 12.0%%", effROE*100.0), fmt.Sprintf("%.1fpt ROE", gap)
	}
	if isFin && effROE <= 0 && rawJSON != "" {
		return "Relief fail: ROE unreported or <= 0%", "Sector Norm"
	}

	// 5. Negative Net Income for Real Estate
	isRealty := strings.Contains(strings.ToLower(sector), "real estate") || strings.Contains(strings.ToLower(sector), "realty")
	if isRealty && (f.NetIncome <= 0 && pat <= 0) && rawJSON != "" {
		return "Relief fail: Net loss", "Sector Norm"
	}

	// Fallback when no relief criteria violated or no metrics/JSON provided
	return fmt.Sprintf("%s-norm: blocked by non-financial CFO gate", conciseSec), "Sector Norm"
}

func isLenderOrDeveloper(sector string) bool {
	s := strings.ToLower(sector)
	switch {
	case strings.Contains(s, "financial") || strings.Contains(s, "bank") || strings.Contains(s, "nbfc") || strings.Contains(s, "lending"):
		return true
	case strings.Contains(s, "real estate") || strings.Contains(s, "realty") || strings.Contains(s, "developer"):
		return true
	default:
		return false
	}
}

// ----------------------------------------------------------------------------
// 2. DSO DETERIORATION
// ----------------------------------------------------------------------------
func classifyDSO(pctChangeYoY float64) BottleneckDetail {
	gap := pctChangeYoY - 15.0
	prox := fmt.Sprintf("%.1fpt DSO gap", gap)
	switch {
	case pctChangeYoY < 20.0:
		return BottleneckDetail{
			Code:      "DSO-MILD",
			Detail:    fmt.Sprintf("DSO +%.1f%% YoY (threshold 15.0%%)", pctChangeYoY),
			Proximity: prox,
		}
	case pctChangeYoY < 35.0:
		return BottleneckDetail{
			Code:      "DSO-SEVERE",
			Detail:    fmt.Sprintf("DSO +%.1f%% YoY (receivables high)", pctChangeYoY),
			Proximity: prox,
		}
	default:
		return BottleneckDetail{
			Code:      "DSO-CRIT",
			Detail:    fmt.Sprintf("DSO +%.1f%% YoY (extreme lockup)", pctChangeYoY),
			Proximity: prox,
		}
	}
}

// ----------------------------------------------------------------------------
// 3. FAR FROM 52-WEEK HIGH
// ----------------------------------------------------------------------------
func classify52WHigh(pctOfHigh float64) BottleneckDetail {
	const floor = 85.0
	gap := floor - pctOfHigh
	prox := fmt.Sprintf("%.2fpt gap", gap)
	switch {
	case pctOfHigh >= 80.0:
		return BottleneckDetail{
			Code:      "52W-NEAR",
			Detail:    fmt.Sprintf("%.2f%% of high (%.2fpt from clearing)", pctOfHigh, gap),
			Proximity: prox,
		}
	case pctOfHigh >= 65.0:
		return BottleneckDetail{
			Code:      "52W-BASE",
			Detail:    fmt.Sprintf("%.1f%% of high (consolidating)", pctOfHigh),
			Proximity: prox,
		}
	default:
		return BottleneckDetail{
			Code:      "52W-DEEP",
			Detail:    fmt.Sprintf("%.1f%% of high (deep drawdown)", pctOfHigh),
			Proximity: prox,
		}
	}
}

// ----------------------------------------------------------------------------
// 4. LOW ROCE (Fixable Gate)
// ----------------------------------------------------------------------------
func classifyROCE(rocePct float64) BottleneckDetail {
	const floor = 12.0
	gap := floor - rocePct
	prox := fmt.Sprintf("%.1fpt ROCE gap", gap)
	switch {
	case rocePct >= floor:
		return BottleneckDetail{
			Code:      "ROCE-PASS",
			Detail:    fmt.Sprintf("ROCE %.1f%% (>= %.1f%% floor)", rocePct, floor),
			Proximity: "0.0pt ROCE gap",
		}
	case rocePct >= 10.0:
		return BottleneckDetail{
			Code:      "ROCE-BORDER",
			Detail:    fmt.Sprintf("ROCE %.1f%% (%.1fpt from %.1f%%)", rocePct, gap, floor),
			Proximity: prox,
		}
	case rocePct >= 5.0:
		return BottleneckDetail{
			Code:      "ROCE-WEAK",
			Detail:    fmt.Sprintf("ROCE %.1f%% (vs %.1f%% floor)", rocePct, floor),
			Proximity: prox,
		}
	case rocePct >= 0.0:
		return BottleneckDetail{
			Code:      "ROCE-POOR",
			Detail:    fmt.Sprintf("ROCE %.1f%% (sub-par return)", rocePct),
			Proximity: prox,
		}
	default:
		return BottleneckDetail{
			Code:      "ROCE-NEG",
			Detail:    fmt.Sprintf("ROCE %.1f%% (capital destruction)", rocePct),
			Proximity: prox,
		}
	}
}

// ----------------------------------------------------------------------------
// 5. BELOW 200-SMA
// ----------------------------------------------------------------------------
func classifySMA(ratio, smaSlopePct float64, slopeDeclining bool) BottleneckDetail {
	const floor = 0.95
	gap := floor - ratio
	prox := fmt.Sprintf("%.3f SMA gap", gap)
	if gap < 0.005 && gap > 0 {
		prox = fmt.Sprintf("%.4f SMA gap", gap)
	}
	switch {
	case ratio >= 0.93 && !slopeDeclining && smaSlopePct >= -0.5:
		short := floor - ratio
		if short <= 0.0001 && short >= -0.0001 {
			return BottleneckDetail{
				Code:      "SMA-BORDER",
				Detail:    "Ratio ~0.9497 (<0.0003 short)",
				Proximity: "<0.0003 SMA gap",
			}
		}
		if short < 0.005 && short > 0 {
			return BottleneckDetail{
				Code:      "SMA-BORDER",
				Detail:    fmt.Sprintf("Ratio %.4f (%.4f short)", ratio, short),
				Proximity: prox,
			}
		}
		return BottleneckDetail{
			Code:      "SMA-BORDER",
			Detail:    fmt.Sprintf("Ratio %.3f (%.3f short)", ratio, short),
			Proximity: prox,
		}
	case ratio >= 0.90 || slopeDeclining:
		if slopeDeclining {
			return BottleneckDetail{
				Code:      "SMA-DECLINE",
				Detail:    fmt.Sprintf("Ratio %.2f, 200-SMA slope falling", ratio),
				Proximity: prox,
			}
		}
		return BottleneckDetail{
			Code:      "SMA-DECLINE",
			Detail:    fmt.Sprintf("Ratio %.2f, 200-SMA slope %.2f%%", ratio, smaSlopePct),
			Proximity: prox,
		}
	default:
		return BottleneckDetail{
			Code:      "SMA-BREAK",
			Detail:    fmt.Sprintf("Ratio %.2f, deep trend break", ratio),
			Proximity: prox,
		}
	}
}

// ----------------------------------------------------------------------------
// 6. HIGH DEBT TO EQUITY
// ----------------------------------------------------------------------------
func classifyDebt(de float64) BottleneckDetail {
	gap := de - 1.50
	prox := fmt.Sprintf("%.2fx D/E gap", gap)
	switch {
	case de >= 2.0:
		return BottleneckDetail{
			Code:      "DEBT-HIGH",
			Detail:    fmt.Sprintf("D/E %.2f (ceiling 1.50 cap)", de),
			Proximity: prox,
		}
	default:
		return BottleneckDetail{
			Code:      "DEBT-MILD",
			Detail:    fmt.Sprintf("D/E %.2f (ceiling 1.50 cap)", de),
			Proximity: prox,
		}
	}
}

// ----------------------------------------------------------------------------
// 7. FINANCIAL ROE
// ----------------------------------------------------------------------------
func classifyROE(roe float64) BottleneckDetail {
	const floor = 12.0
	gap := floor - roe
	prox := fmt.Sprintf("%.1fpt ROE gap", gap)
	switch {
	case roe >= 10.0:
		return BottleneckDetail{
			Code:      "ROE-BORDER",
			Detail:    fmt.Sprintf("ROE %.1f%% (%.1fpt from %.1f%% floor)", roe, gap, floor),
			Proximity: prox,
		}
	case roe >= 5.0:
		return BottleneckDetail{
			Code:      "ROE-WEAK",
			Detail:    fmt.Sprintf("ROE %.1f%% (vs %.1f%% floor)", roe, floor),
			Proximity: prox,
		}
	default:
		return BottleneckDetail{
			Code:      "ROE-POOR",
			Detail:    fmt.Sprintf("ROE %.1f%% (< %.1f%% threshold)", roe, floor),
			Proximity: prox,
		}
	}
}

// ----------------------------------------------------------------------------
// 8. INTEREST COVERAGE
// ----------------------------------------------------------------------------
func classifyInterestCoverage(ratio float64) BottleneckDetail {
	gap := 3.0 - ratio
	prox := fmt.Sprintf("%.1fx IntCov gap", gap)
	switch {
	case ratio >= 1.5:
		return BottleneckDetail{
			Code:      "INTCOV-WEAK",
			Detail:    fmt.Sprintf("Int Coverage %.1fx (< 3.0x min)", ratio),
			Proximity: prox,
		}
	default:
		return BottleneckDetail{
			Code:      "INTCOV-CRIT",
			Detail:    fmt.Sprintf("Int Coverage %.1fx (< 3.0x min)", ratio),
			Proximity: prox,
		}
	}
}

// ----------------------------------------------------------------------------
// 9. BASE DURATION
// ----------------------------------------------------------------------------
func classifyBaseDuration(weeks int) BottleneckDetail {
	gap := 4 - weeks
	prox := fmt.Sprintf("%dw Base gap", gap)
	switch {
	case weeks == 0:
		return BottleneckDetail{
			Code:      "BASE-0W",
			Detail:    "Base 0w < 4w (fresh breakout discount)",
			Proximity: prox,
		}
	case weeks == 1:
		return BottleneckDetail{
			Code:      "BASE-1W",
			Detail:    "Base 1w < 4w (early breakout)",
			Proximity: prox,
		}
	default:
		return BottleneckDetail{
			Code:      "BASE-2W",
			Detail:    fmt.Sprintf("Base %dw < 4w (forming)", weeks),
			Proximity: prox,
		}
	}
}

// ----------------------------------------------------------------------------
// DISPATCH: ClassifyBottleneckGate
// ----------------------------------------------------------------------------
func ClassifyBottleneckGate(reason, sector string, pat, ocf, fcf float64, rawJSON string, metrics ...float64) BottleneckDetail {
	r := strings.TrimSpace(reason)
	if r == "" || strings.EqualFold(r, "Stage-1 Qualified") || strings.Contains(r, "Qualified") {
		return BottleneckDetail{Code: "CLEARED", Detail: "Stage-1 Qualified", Proximity: "CLEARED"}
	}

	// 1. Cash Flow Quality
	if strings.Contains(r, "Cash Flow Quality") || strings.Contains(r, "Operating/Free Cash Flow") {
		return classifyCashFlowWithContext(pat, ocf, fcf, sector, rawJSON, metrics...)
	}

	// 2. DSO Deterioration
	if strings.Contains(r, "DSO Deterioration") {
		pct := 20.0
		if matches := reDSO.FindStringSubmatch(r); len(matches) > 1 {
			if v, err := strconv.ParseFloat(matches[1], 64); err == nil {
				pct = v
			}
		}
		return classifyDSO(pct)
	}

	// 3. 52-Week High
	if strings.Contains(r, "52-Week High") || strings.Contains(r, "52W High") {
		pct := 80.0
		if matches := re52W.FindStringSubmatch(r); len(matches) > 1 {
			if v, err := strconv.ParseFloat(matches[1], 64); err == nil {
				pct = v
			}
		}
		return classify52WHigh(pct)
	}

	// 4. ROCE / Capital Efficiency
	if strings.Contains(r, "ROCE") || strings.Contains(r, "Capital Efficiency") {
		roce, ok := computeROCEFromJSON(rawJSON)
		if !ok {
			roce = 8.4 // baseline estimate if JSON unavailable
		}
		return classifyROCE(roce)
	}

	// 5. Below 200-SMA
	if strings.Contains(r, "Below 200-Day SMA") || strings.Contains(r, "Below 200-SMA") {
		ratio := 0.95
		slopeDeclining := strings.Contains(r, "decline") || strings.Contains(r, "downward")
		if matches := reSMA.FindStringSubmatch(r); len(matches) > 1 {
			if v, err := strconv.ParseFloat(matches[1], 64); err == nil {
				ratio = v
			}
		}
		return classifySMA(ratio, 0.0, slopeDeclining)
	}

	// 6. High Debt/Equity
	if strings.Contains(r, "Debt/Equity") || strings.Contains(r, "Debt/Eq") {
		de := 2.0
		if matches := reDebt.FindStringSubmatch(r); len(matches) > 1 {
			if v, err := strconv.ParseFloat(matches[1], 64); err == nil {
				de = v
			}
		}
		return classifyDebt(de)
	}

	// 7. Financial ROE
	if strings.Contains(r, "Financial ROE") || strings.Contains(r, "Low ROE") {
		roe := 2.0
		if matches := reROE.FindStringSubmatch(r); len(matches) > 1 {
			if v, err := strconv.ParseFloat(matches[1], 64); err == nil {
				roe = v
			}
		}
		return classifyROE(roe)
	}

	// 8. Market Cap
	if strings.Contains(r, "Market Cap") {
		return BottleneckDetail{
			Code:      "MCAP-OOB",
			Detail:    "Market Cap unreported/out of bounds",
			Proximity: "MCAP OOB",
		}
	}

	// 9. Interest Coverage
	if strings.Contains(r, "Interest Coverage") {
		cov := 1.5
		if matches := reIntCov.FindStringSubmatch(r); len(matches) > 1 {
			if v, err := strconv.ParseFloat(matches[1], 64); err == nil {
				cov = v
			}
		}
		return classifyInterestCoverage(cov)
	}

	// 10. Base Duration
	if strings.Contains(r, "Base duration") || strings.Contains(r, "Base:") {
		w := 0
		if matches := reBaseWeeks.FindStringSubmatch(r); len(matches) > 1 {
			if v, err := strconv.Atoi(matches[1]); err == nil {
				w = v
			}
		}
		return classifyBaseDuration(w)
	}

	// Fallback
	if len(r) > 40 {
		return BottleneckDetail{Code: "OTHER", Detail: r[:37] + "...", Proximity: "—"}
	}
	return BottleneckDetail{Code: "OTHER", Detail: r, Proximity: "—"}
}

// ClassifyGateTrend compares bottleneck condition between T0 and T-1.
func ClassifyGateTrend(bCurr, bPrev BottleneckDetail, pctGain float64) string {
	if bPrev.Code == "" || bPrev.Code == "CLEARED" {
		return "—"
	}
	// If gate code changed
	if bCurr.Code != bPrev.Code {
		if strings.HasSuffix(bCurr.Code, "NEAR") || strings.HasSuffix(bCurr.Code, "BORDER") || strings.HasSuffix(bCurr.Code, "MILD") {
			return "↑ Improv"
		}
		if strings.HasSuffix(bPrev.Code, "NEAR") || strings.HasSuffix(bPrev.Code, "BORDER") || strings.HasSuffix(bPrev.Code, "MILD") {
			return "↓ Detg"
		}
		return "→ Stable"
	}

	// For identical code:
	// 52W or SMA: price gain brings stock closer to 52W high or SMA
	if strings.HasPrefix(bCurr.Code, "52W") || strings.HasPrefix(bCurr.Code, "SMA") {
		if pctGain > 1.0 {
			return "↑ Improv"
		} else if pctGain < -1.0 {
			return "↓ Detg"
		}
		return "→ Stable"
	}

	// For financial/fundamental gates (D/E, DSO, ROCE): quarterly figures usually stable session-to-session
	return "→ Stable"
}

// FormatGateProximityDelta combines proximity gap, 1-day metric delta, and gate type into a compact code (<= 11 chars).
// E.g. "0.20↑5.1P", "25.7↓24F", "0.05xF", "1.3ptF".
func FormatGateProximityDelta(bCurr, bPrev BottleneckDetail, pctGain float64) string {
	prox := strings.TrimSpace(bCurr.Proximity)
	if prox == "" || prox == "—" {
		return PadVisible("—", 11)
	}

	parts := strings.Fields(prox)
	var gap float64
	var hasGap bool
	if len(parts) > 0 {
		numStr := strings.TrimRight(parts[0], "ptx")
		if v, err := strconv.ParseFloat(numStr, 64); err == nil {
			gap = v
			hasGap = true
		}
	}

	// 1. 52W High: daily price movement moves the needle directly [P]
	if strings.HasPrefix(bCurr.Code, "52W") && hasGap {
		pctOfHigh := 85.0 - gap
		pctOfHighPrev := pctOfHigh / (1.0 + pctGain/100.0)
		delta := pctOfHigh - pctOfHighPrev
		if delta >= 0.05 {
			return PadVisible(fmt.Sprintf("%.2f↑%.1fP", gap, delta), 11)
		} else if delta <= -0.05 {
			return PadVisible(fmt.Sprintf("%.2f↓%.1fP", gap, math.Abs(delta)), 11)
		}
		return PadVisible(fmt.Sprintf("%.2fptP", gap), 11)
	}

	// 2. 200-SMA: daily price gain moves ratio closer to 0.95 floor [P]
	if strings.HasPrefix(bCurr.Code, "SMA") && hasGap {
		ratio := 0.95 - gap
		delta := ratio * (pctGain / 100.0) * 100.0
		if delta >= 0.05 {
			return PadVisible(fmt.Sprintf("%.2f↑%.1fP", gap, delta), 11)
		} else if delta <= -0.05 {
			return PadVisible(fmt.Sprintf("%.2f↓%.1fP", gap, math.Abs(delta)), 11)
		}
		return PadVisible(fmt.Sprintf("%.2fSMAP", gap), 11)
	}

	// 3. Financial & Fundamental gates (D/E, DSO, ROCE, CF): [F]
	if strings.HasPrefix(bCurr.Code, "DEBT") && hasGap {
		return PadVisible(fmt.Sprintf("%.2fxF", gap), 11)
	}
	if strings.HasPrefix(bCurr.Code, "DSO") && hasGap {
		pParts := strings.Fields(bPrev.Proximity)
		if len(pParts) > 0 {
			if pv, pErr := strconv.ParseFloat(strings.TrimRight(pParts[0], "ptx"), 64); pErr == nil {
				diff := gap - pv
				if diff > 0.5 {
					return PadVisible(fmt.Sprintf("%.1f↓%.0fF", gap, diff), 11)
				} else if diff < -0.5 {
					return PadVisible(fmt.Sprintf("%.1f↑%.0fF", gap, -diff), 11)
				}
			}
		}
		return PadVisible(fmt.Sprintf("%.1fptF", gap), 11)
	}
	if bCurr.Code == "CF-SECTOR" {
		if strings.Contains(bCurr.Proximity, "ROE") && hasGap {
			return PadVisible(fmt.Sprintf("%.1fptF", gap), 11)
		}
		if strings.Contains(bCurr.Proximity, "VCP") && hasGap {
			return PadVisible(fmt.Sprintf("%.2fP", gap), 11)
		}
		if strings.Contains(bCurr.Proximity, "Deliv") && hasGap {
			return PadVisible(fmt.Sprintf("%.1f%%P", gap), 11)
		}
	}
	if (strings.HasPrefix(bCurr.Code, "ROCE") || strings.HasPrefix(bCurr.Code, "ROE")) && hasGap {
		return PadVisible(fmt.Sprintf("%.1fptF", gap), 11)
	}
	if strings.HasPrefix(bCurr.Code, "CF") && hasGap {
		return PadVisible(fmt.Sprintf("%.2fxF", gap), 11)
	}

	// Default fallback
	gateType := "F"
	if strings.HasPrefix(bCurr.Code, "52W") || strings.HasPrefix(bCurr.Code, "SMA") {
		gateType = "P"
	}
	if len(prox) > 8 {
		prox = prox[:8]
	}
	return PadVisible(prox+gateType, 11)
}

// computeROCEFromJSON derives latest annual ROCE from raw JSON fundamentals
func computeROCEFromJSON(rawJSON string) (float64, bool) {
	if rawJSON == "" {
		return 0, false
	}
	var f yfinance.Fundamentals
	if err := json.Unmarshal([]byte(rawJSON), &f); err != nil {
		return 0, false
	}
	nInc := len(f.AnnualOperatingIncome)
	nAss := len(f.AnnualTotalAssets)
	nLiab := len(f.AnnualCurrentLiabilities)
	if nInc > 0 && nAss > 0 && nLiab > 0 {
		ebit := f.AnnualOperatingIncome[nInc-1].Value
		assets := f.AnnualTotalAssets[nAss-1].Value
		liab := f.AnnualCurrentLiabilities[nLiab-1].Value
		ce := assets - liab
		if ce > 0 {
			return (ebit / ce) * 100.0, true
		}
	}
	return 0, false
}

// ColorizeGateCode formats the code with ANSI terminal colors based on severity
func ColorizeGateCode(code string, width int) string {
	cleanCode := strings.TrimSuffix(code, "+E")
	hasE := cleanCode != code

	padWidth := width
	if hasE {
		padWidth = width - 2
		if padWidth < len(cleanCode) {
			padWidth = len(cleanCode)
		}
	}

	padded := fmt.Sprintf("%-*s", padWidth, cleanCode)
	if hasE {
		padded += "+E"
	}

	var color string
	switch {
	case cleanCode == "CLEARED":
		color = "\033[1;32m" // Bold Green
	case strings.HasSuffix(cleanCode, "-LOSS") || strings.HasSuffix(cleanCode, "-CRITICAL") || strings.HasSuffix(cleanCode, "-CRIT") ||
		strings.HasSuffix(cleanCode, "-POOR") || strings.HasSuffix(cleanCode, "-NEG") || strings.HasSuffix(cleanCode, "-NEGATIVE") ||
		strings.HasSuffix(cleanCode, "-BREAK") || strings.HasSuffix(cleanCode, "-BREAKDOWN") || strings.HasSuffix(cleanCode, "-HIGH") ||
		strings.HasSuffix(cleanCode, "-DEEP"):
		color = "\033[1;31m" // Bold Red
	case strings.HasSuffix(cleanCode, "-LAG") || strings.HasSuffix(cleanCode, "-SEVERE") || strings.HasSuffix(cleanCode, "-WEAK") ||
		strings.HasSuffix(cleanCode, "-DECLINE") || strings.HasSuffix(cleanCode, "-BASE") || (strings.HasSuffix(cleanCode, "-MILD") && strings.HasPrefix(cleanCode, "DEBT")):
		color = "\033[1;33m" // Bold Yellow
	case strings.HasSuffix(cleanCode, "-NORM") || strings.HasSuffix(cleanCode, "-BORDER") || strings.HasSuffix(cleanCode, "-NEAR") ||
		strings.HasSuffix(cleanCode, "-MILD"):
		color = "\033[1;32m" // Bold Green
	case strings.HasSuffix(cleanCode, "-NODATA") || strings.HasSuffix(cleanCode, "-OOB"):
		color = "\033[0;90m" // Dark Gray
	default:
		color = "\033[0m"
	}
	if color == "\033[0m" || color == "" {
		return padded
	}
	return color + padded + "\033[0m"
}

// ----------------------------------------------------------------------------
// SECTION 7: PRE-BREAKOUT SIGNATURE CLASSIFIER
// ----------------------------------------------------------------------------
type PreBreakoutSignature struct {
	Code   string // e.g. "STEALTH-HIGH", "BASE-STRONG", "COIL-HEAVY"
	Detail string // numbers-first explanation of why this qualifier applied
}

const (
	stealthCVThreshold    = 0.10 // below this, accumulation is "tight" / high-conviction
	baseConsolRSThreshold = 30.0 // above this, the base is backed by real relative strength
)

func classifyPreBreakoutSignature(basePattern string, scoreCV, compRS float64) PreBreakoutSignature {
	switch basePattern {
	case "Stealth Institutional Accum":
		if scoreCV < stealthCVThreshold {
			return PreBreakoutSignature{
				Code:   "STEALTH-HIGH",
				Detail: fmt.Sprintf("Score CV %.2f (tight, high-conviction build-up)", scoreCV),
			}
		}
		return PreBreakoutSignature{
			Code:   "STEALTH-LOW",
			Detail: fmt.Sprintf("Score CV %.2f (noisier accumulation)", scoreCV),
		}
	case "Base Consolidating":
		if compRS > baseConsolRSThreshold {
			return PreBreakoutSignature{
				Code:   "BASE-STRONG",
				Detail: fmt.Sprintf("Comp RS %+.1f%% (base backed by real strength)", compRS),
			}
		}
		return PreBreakoutSignature{
			Code:   "BASE-WEAK",
			Detail: fmt.Sprintf("Comp RS %+.1f%% (flat/weak base)", compRS),
		}
	case "Tight VCP Coil + Heavy Deliv":
		return PreBreakoutSignature{Code: "COIL-HEAVY", Detail: "Tight coil + heavy delivery confirmation"}
	case "Extreme Volatility Coil":
		return PreBreakoutSignature{Code: "COIL-EXTREME", Detail: "Extreme volatility compression"}
	case "Tight Base + Relative Outperf":
		return PreBreakoutSignature{Code: "BASE-OUTPERF", Detail: "Tight base + relative outperformance"}
	case "Runway Trigger Imminent":
		return PreBreakoutSignature{Code: "RUNWAY-NEAR", Detail: "Hurdle gap imminent trigger"}
	default:
		return PreBreakoutSignature{Code: "OTHER", Detail: basePattern}
	}
}

// ColorizeSignatureCode formats signature code with ANSI colors based on conviction
func ColorizeSignatureCode(code string, width int) string {
	padded := fmt.Sprintf("%-*s", width, code)
	var color string
	switch code {
	case "STEALTH-HIGH", "BASE-STRONG", "COIL-HEAVY":
		color = "\033[1;32m" // Bold Green (high conviction)
	case "STEALTH-LOW", "BASE-WEAK", "COIL-EXTREME", "BASE-OUTPERF", "RUNWAY-NEAR":
		color = "\033[1;33m" // Bold Yellow (lower conviction)
	default:
		color = "\033[0m"
	}
	if color == "\033[0m" {
		return padded
	}
	return color + padded + "\033[0m"
}

// ----------------------------------------------------------------------------
// SECTION 8: ACCUMULATION TRAJECTORY CLASSIFIER
// ----------------------------------------------------------------------------
type AccumulationTrajectory struct {
	Code string // "VELOCITY-BREAKOUT", "RECOVERY-ACCUM", "CONSEC-SURGE", "STEADY-ACCUM"
	Note string // e.g. "Sudden single-session jump", "Dipped, then recovered", etc.
}

func ClassifyAccumulationTrajectory(scoreT2, scoreT1, scoreT float64) AccumulationTrajectory {
	deltaLast := scoreT - scoreT1
	deltaPrior := scoreT1 - scoreT2

	switch {
	case deltaLast >= 5.0 && deltaPrior < 2.0:
		return AccumulationTrajectory{
			Code: "VELOCITY-BREAKOUT",
			Note: fmt.Sprintf("Sudden single-session jump (+%.1fpt)", deltaLast),
		}
	case (scoreT2 - scoreT1) >= 1.0 && scoreT > scoreT1:
		return AccumulationTrajectory{
			Code: "RECOVERY-ACCUM",
			Note: "Dipped, then recovered",
		}
	case math.Abs(deltaPrior) < 0.1 && scoreT > scoreT1:
		return AccumulationTrajectory{
			Code: "RECOVERY-ACCUM",
			Note: "Flat, then jumped",
		}
	case scoreT1 > scoreT2 && scoreT > scoreT1:
		return AccumulationTrajectory{
			Code: "CONSEC-SURGE",
			Note: "Monotonic 3-session rise",
		}
	default:
		return AccumulationTrajectory{
			Code: "STEADY-ACCUM",
			Note: "Small, consistent gains",
		}
	}
}

func ClassifyAccumulationTrajectory2Runs(scoreT1, scoreT float64) AccumulationTrajectory {
	delta := scoreT - scoreT1
	if delta >= 5.0 {
		return AccumulationTrajectory{
			Code: "VELOCITY-BREAKOUT",
			Note: fmt.Sprintf("Single-session jump (+%.1fpt)", delta),
		}
	}
	return AccumulationTrajectory{
		Code: "STEADY-ACCUM",
		Note: "Small, consistent gains",
	}
}

func classifyAccumulationTrajectory(scoreT2, scoreT1, scoreT float64, existingPattern string) string {
	return ClassifyAccumulationTrajectory(scoreT2, scoreT1, scoreT).Code
}

// ColorizeTrajectoryPattern formats trajectory pattern with ANSI colors
func ColorizeTrajectoryPattern(pattern string, width int) string {
	padded := PadVisible(pattern, width)
	var color string
	switch pattern {
	case "VELOCITY-BREAKOUT", "CONSEC-SURGE":
		color = "\033[1;33m" // Bold Yellow (fast velocity warning — requires 5D confirmation)
	case "RECOVERY-ACCUM", "STEADY-ACCUM":
		color = "\033[1;33m" // Bold Yellow (orderly accumulation)
	case "COILING":
		color = "\033[0;36m" // Cyan (energy compression)
	case "FADE-MILD":
		color = "\033[0;31m" // Red (momentum loss / fatigue)
	case "FADE-SHARP":
		color = "\033[1;31m" // Bold Red (confirmed deterioration / breakdown)
	default:
		color = "\033[0m"
	}
	if color == "\033[0m" {
		return padded
	}
	return color + padded + "\033[0m"
}

// ----------------------------------------------------------------------------
// UNIFIED LAUNCHPAD: STATE COLORIZER & DIAGNOSTIC FOOTPRINT
// ----------------------------------------------------------------------------

// formatLaunchpadSector ensures sector abbreviations strictly fit within 12 characters
func formatLaunchpadSector(s string) string {
	switch {
	case strings.Contains(s, "Consumer Defensive") || strings.Contains(s, "Cons Defensive"):
		return "Cons Defens"
	case strings.Contains(s, "Consumer Cyclical") || strings.Contains(s, "Cons Cyclical"):
		return "Cons Cycl"
	case strings.Contains(s, "Financial Services") || strings.Contains(s, "Financial"):
		return "Financial"
	case strings.Contains(s, "Basic Materials"):
		return "Basic Mat"
	case strings.Contains(s, "Communication Services") || strings.Contains(s, "Communication"):
		return "Communicat"
	case len(s) > 12:
		return s[:12]
	default:
		return s
	}
}

// PadVisible pads a string with spaces until its visible rune width matches targetWidth.
func PadVisible(s string, targetWidth int) string {
	runeLen := utf8.RuneCountInString(s)
	if runeLen >= targetWidth {
		return s
	}
	return s + strings.Repeat(" ", targetWidth-runeLen)
}

// ClassifyVelocityPattern classifies the kinetic trajectory, explicitly distinguishing
// healthy compression from real deterioration (fading/declining).
func ClassifyVelocityPattern(sT0, sT1, sT2 float64, delta1D, delta3D *float64, vcpRatio float64, isSec5Decliner bool, delivDelta ...float64) string {
	var d3 float64
	hasD3 := false
	if delta3D != nil {
		d3 = *delta3D
		hasD3 = true
	}

	var deliv float64
	hasDeliv := false
	if len(delivDelta) > 0 {
		deliv = delivDelta[0]
		hasDeliv = true
	}

	// 1. Rebound and Tight-Coil Guards (v4.1.2 Canonical):
	// Rebound: 1D delta >= +3.0pt inside tight base (VCP <= 0.75) with positive delivery.
	isRebound := delta1D != nil && *delta1D >= 3.0 && vcpRatio <= 0.75 && (!hasDeliv || deliv > 0)
	// Tight-Coil: 1D score drop is moderate (delta_1d > -10.0pt) while base is tight (VCP <= 0.75) and institutional delivery is positive.
	isTightCoil := delta1D != nil && *delta1D > -10.0 && vcpRatio <= 0.75 && hasDeliv && deliv > 0

	// 2. Explicit Section 5 decliner, single-day drop (<= -4.0 pt), or severe multi-session bleed (3D <= -8.0 pt)
	// Exempt if tight-coil holds (for 1D drop) or rebound holds (for 3D bleed).
	isDeclining := isSec5Decliner || (delta1D != nil && *delta1D <= -4.0 && !isTightCoil) || (hasD3 && d3 <= -8.0 && !isRebound)
	if isDeclining {
		return "FADE-SHARP"
	}

	// 3. Initial entry with no prior run history
	if delta1D == nil {
		return "NEW-ENTRY"
	}

	d1 := *delta1D

	// 4. Positive velocity breakouts & surges
	if d1 >= 5.0 {
		return "VELOCITY-BREAKOUT"
	}
	if sT0 > sT1+0.5 && sT1 > sT2+0.5 {
		return "CONSEC-SURGE"
	}
	if sT0 > sT1 && sT1 < sT2 {
		return "RECOVERY-ACCUM"
	}
	if d1 >= 2.0 {
		return "STEADY-ACCUM"
	}

	// 5. Extreme compression tolerance (VCP <= 0.45) or healthy tight coil holding support:
	if isTightCoil || (vcpRatio <= 0.45 && math.Abs(d1) <= 2.5 && (!hasD3 || d3 >= -5.0)) {
		return "COILING"
	}

	// 6. Mild fade: negative 3D drift or noticeable daily pullback
	if (hasD3 && d3 < 0.0) || d1 <= -1.5 {
		return "FADE-MILD"
	}

	// 7. Genuinely flat, low-volatility coiling
	return "COILING"
}

// FormatVCPCoil formats the VCP ratio with a 4-block visual contraction gauge and fixed 13-cell width.
func FormatVCPCoil(vcp float64) string {
	switch {
	case vcp <= 0.45:
		return fmt.Sprintf("[■□□□]  %5.2f", vcp)
	case vcp <= 0.70:
		return fmt.Sprintf("[■■□□]  %5.2f", vcp)
	case vcp <= 0.85:
		return fmt.Sprintf("[■■■□]  %5.2f", vcp)
	case vcp <= 1.00:
		return fmt.Sprintf("[■■■■]  %5.2f", vcp)
	default:
		return fmt.Sprintf("[■■■■!] %5.2f", vcp)
	}
}

// ColorizeLaunchpadState formats the launchpad state code with ANSI colors
func ColorizeLaunchpadState(state string, width int) string {
	text := state
	padded := PadVisible(text, width)
	var color string
	switch state {
	case "LAUNCHPAD-ARMED", "LP-ARMED", "ARMED (1d)", "ARMED (2d+)", "ARMED-ACTIVE", "ARMED-ACTIVE 🟢":
		color = "\033[1;32m" // Bold Green (highest conviction)
	case "ARMED-GUARDED", "ARMED-GUARDED 🟡":
		color = "\033[1;33m" // Bold Yellow (guarded under macro cash preservation)
	case "COIL-COMPRESS":
		color = "\033[1;36m" // Bold Cyan (extreme compression)
	case "STEALTH", "STEALTH-HIGH", "STEALTH-BUILD":
		color = "\033[1;32m" // Bold Green (tight, high-conviction absorption)
	case "STEALTH-LOW":
		color = "\033[0;32m" // Normal Green (noisier absorption)
	case "BASE-STRONG":
		color = "\033[1;33m" // Bold Yellow (strong base)
	case "BASE-ACCUM":
		color = "\033[0;37m" // Light Gray (normal basing)
	case "MOM-LOOSE":
		color = "\033[0;33m" // Yellow (loose base / high RS)
	case "UNFORMED", "—":
		color = "\033[0;90m" // Dark Gray (unformed structure)
	case "VELOCITY-POP":
		color = "\033[1;35m" // Bold Magenta (unconfirmed momentum / spike)
	case "QUARANTINE", "QUARANTINED":
		color = "\033[1;31m" // Bold Red (quarantined due to distribution/bleed)
	default:
		color = "\033[0m"
	}
	if color == "\033[0m" {
		return padded
	}
	return color + padded + "\033[0m"
}

// ColorizeUpside formats the upside percentage with ANSI colors (Bold Green for positive, Bold Red for negative).
func ColorizeUpside(upsidePtr *float64, width int) string {
	if upsidePtr == nil {
		padLen := width - 1
		if padLen < 0 {
			padLen = 0
		}
		return strings.Repeat(" ", padLen) + "-"
	}
	val := *upsidePtr
	str := fmt.Sprintf("%+6.1f%%", val)
	padLen := width - len(str)
	if padLen < 0 {
		padLen = 0
	}
	padded := strings.Repeat(" ", padLen) + str

	if val > 0 {
		return "\033[1;32m" + padded + "\033[0m" // Bold Green (undervalued / positive upside)
	} else if val < 0 {
		return "\033[1;31m" + padded + "\033[0m" // Bold Red (overvalued / negative upside)
	}
	return padded
}

// FormatDiagnosticFootprint derives a concise, plain-English qualitative take
func FormatDiagnosticFootprint(state, pattern string, vcp, deliv, compRS, scoreCV float64, isDecliner bool, delta1D, delta3D *float64, preVol ...*float64) string {
	// 1. Confirmed score decliners / sharp breakdowns (Quarantined)
	if state == StateQuarantine || isDecliner || pattern == "FADE-SHARP" || IsCandidateQuarantined(delta1D, delta3D, vcp, deliv) {
		if delta1D != nil && *delta1D <= -4.0 {
			return fmt.Sprintf("🛑 QUARANTINE (%+.1fpt)", *delta1D)
		} else if delta3D != nil && *delta3D <= -8.0 {
			return fmt.Sprintf("🛑 QUARANTINE (3D %+.1fpt)", *delta3D)
		} else if deliv <= -0.08 {
			return fmt.Sprintf("🛑 QUARANTINE (Deliv %+.1f%%)", deliv*100)
		}
		return "🛑 QUARANTINE: Score drop"
	}

	// 2. Fading bases
	if pattern == "FADE-MILD" {
		if state == "BASE-STRONG" {
			return "Base holds; score fading"
		} else if state == "MOM-LOOSE" {
			return "Momentum fading; base loose"
		}
		return "Fatigued base; fading"
	}

	// 3. Launchpad Armed
	if state == "LAUNCHPAD-ARMED" {
		pvStr := ""
		if len(preVol) > 0 && preVol[0] != nil {
			pvStr = fmt.Sprintf(" (Pre-Vol %.2f)", *preVol[0])
		}
		if deliv >= 0.10 {
			if pvStr != "" {
				return "Tight coil + inflows" + pvStr
			}
			return "Tight coil + heavy inflows"
		}
		if pvStr != "" {
			return "Vol expansion into base" + pvStr
		}
		return "Volume expansion into base"
	}

	// 4. Extreme Volatility Compression
	if state == "COIL-COMPRESS" {
		if deliv < 0 {
			return "Extreme volatility squeeze"
		}
		return "Energy coil awaiting volume"
	}

	// 5. Stealth Accumulation with Score CV distinction
	if state == "STEALTH-HIGH" || state == "STEALTH-LOW" || state == "STEALTH-BUILD" {
		if scoreCV > 0 {
			if scoreCV <= 0.05 {
				return fmt.Sprintf("CV %.2f: High conviction", scoreCV)
			} else if scoreCV <= 0.08 {
				return fmt.Sprintf("CV %.2f: Methodical intake", scoreCV)
			}
			return fmt.Sprintf("CV %.2f: Noisier intake", scoreCV)
		}
		if compRS >= 0.50 {
			return "Stable runway score leader"
		}
		return "Quiet institutional intake"
	}

	// 6. Base Strong
	if state == "BASE-STRONG" {
		if deliv < 0 {
			if pattern == "RECOVERY-ACCUM" || pattern == "CONSEC-SURGE" {
				return "Base holds; deliv outflow"
			} else if pattern == "COILING" {
				return "Tight coil; deliv drag"
			}
			return "High RS base; deliv drag"
		}
		if compRS >= 1.0 {
			return "Mature RS leader base"
		} else if pattern == "RECOVERY-ACCUM" || pattern == "CONSEC-SURGE" {
			return "Post-breakout base holding"
		} else if pattern == "COILING" {
			return "Tight coil holding support"
		}
		return "High RS base consolidation"
	}

	// 7. Velocity Pop
	if state == "VELOCITY-POP" {
		if deliv < 0.02 {
			return "Transient spike; unconfirmed"
		}
		return "Score surge; modest volume"
	}

	// 8. Base Accum
	if state == "BASE-ACCUM" {
		if pattern == "COILING" {
			if deliv >= 0.05 {
				return "Tight coil + steady intake"
			}
			return "Tight coil holding support"
		}
		return "Basing; awaiting catalyst"
	}

	// 9. Loose momentum or unformed bases
	if state == "MOM-LOOSE" {
		if vcp > 1.0 {
			return "Loose momentum; ATR expanding (VCP > 1.0)"
		}
		return "Loose momentum; base expanding (VCP > 0.85)"
	}
	if state == "UNFORMED" {
		return "Base unformed; high volatility"
	}

	return "Basing; awaiting catalyst"
}
