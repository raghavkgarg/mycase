package pithistory

import (
	"fmt"
	"math"
	"sort"
	"strings"
)

// ============================================================================
// ENH-2.2: ADV-Tiered V2 Slippage, Whole-Share Rounding, DP Charge & Attribution
// ============================================================================

// SlippageConfig configures V2 conservative EOD fallback slippage (T+1 Open + ADV-tiered bps).
type SlippageConfig struct {
	HighADVThresholdINR float64 // default ₹50 Cr (5e8)
	MidADVThresholdINR  float64 // default ₹10 Cr (1e8)
	HighADVBps          float64 // default 25 bps
	MidADVBps           float64 // default 50 bps (base)
	LowADVBps           float64 // default 75 bps
}

// DefaultSlippageConfig returns the ENH-2.2 ADV-tiered slippage schedule (50 bps base).
func DefaultSlippageConfig() SlippageConfig {
	return SlippageConfig{
		HighADVThresholdINR: 5e8,
		MidADVThresholdINR:  1e8,
		HighADVBps:          25.0,
		MidADVBps:           50.0,
		LowADVBps:           75.0,
	}
}

// ComputeV2FallbackFill applies ADV-tiered slippage to T+1 Open when 9:30-10:30 AM VWAP is unavailable.
func ComputeV2FallbackFill(openPx, advINR float64, isBuy bool, cfg SlippageConfig) (fillPx float64, tierLabel string) {
	if openPx <= 0 {
		return 0, "N/A"
	}
	bps := cfg.MidADVBps
	tierLabel = fmt.Sprintf("ADV_MID(%.0fbps)", bps)
	if advINR > 0 {
		if advINR >= cfg.HighADVThresholdINR {
			bps = cfg.HighADVBps
			tierLabel = fmt.Sprintf("ADV_HIGH(%.0fbps)", bps)
		} else if advINR < cfg.MidADVThresholdINR {
			bps = cfg.LowADVBps
			tierLabel = fmt.Sprintf("ADV_LOW(%.0fbps)", bps)
		}
	}
	slip := bps / 10000.0
	if isBuy {
		fillPx = openPx * (1.0 + slip)
	} else {
		fillPx = openPx * (1.0 - slip)
	}
	return math.Round(fillPx*100.0) / 100.0, tierLabel
}

// FloorShareQuantity computes integer shares via floor(targetAlloc / price) and flags SKIP_MIN_LOT
// if qty < 1 or qty * price < minViableTicket (e.g. ₹5,000) (ENH-2.2 / ENH-3.3).
func FloorShareQuantity(targetAlloc, price, minViableTicket float64) (shares int, actualAlloc float64, skipMinLot bool) {
	if targetAlloc <= 0 || price <= 0 {
		return 0, 0, true
	}
	shares = int(math.Floor(targetAlloc / price))
	actualAlloc = float64(shares) * price
	if shares < 1 || (minViableTicket > 0 && actualAlloc < minViableTicket) {
		return shares, actualAlloc, true
	}
	return shares, actualAlloc, false
}

// ComputeSellDPCharge returns dpChargePerScripDay once per (date, ticker) sell event (ENH-2.2).
func ComputeSellDPCharge(soldOnDay map[string]bool, ticker string, dpChargePerScripDay float64) float64 {
	if soldOnDay == nil || ticker == "" {
		return dpChargePerScripDay
	}
	if soldOnDay[ticker] {
		return 0.0
	}
	soldOnDay[ticker] = true
	return dpChargePerScripDay
}

// ComputeExTopContributorAttribution separates the top P&L contributor from the rest of the book (ENH-2.2).
func ComputeExTopContributorAttribution(positions []PaperPosition, pureEquityPnL float64) (topTicker string, topPnL, exTopPnL float64) {
	first := true
	for _, p := range positions {
		pnl := p.RealizedPnLINR
		if p.Status != PaperStatusClosed {
			pnl += p.UnrealizedPnLINR
		}
		if first || pnl > topPnL {
			first = false
			topTicker = p.Ticker
			topPnL = pnl
		}
	}
	if first {
		return "", 0, pureEquityPnL
	}
	return topTicker, topPnL, pureEquityPnL - topPnL
}

// ============================================================================
// ENH-2.1: Rolling Tape Z-Score, E8 Fragility Multiplier & Reconciliation
// ============================================================================

// ComputeTapeZScore computes (todayTailShare - mean) / std over trailing 60-session lookback (min 20 obs).
func ComputeTapeZScore(historyTailShares []float64, todayTailShare float64) (z float64, ok bool, label string) {
	n := len(historyTailShares)
	if n > 60 {
		historyTailShares = historyTailShares[n-60:]
		n = 60
	}
	if n < 20 {
		return 0, false, fmt.Sprintf("n/a (n=%d < 20)", n)
	}
	sum := 0.0
	for _, v := range historyTailShares {
		sum += v
	}
	mean := sum / float64(n)
	sq := 0.0
	for _, v := range historyTailShares {
		d := v - mean
		sq += d * d
	}
	std := math.Sqrt(sq / float64(n-1))
	if std <= 1e-9 {
		return 0, false, "n/a (zero std)"
	}
	z = (todayTailShare - mean) / std
	grade := ClassifyTapeZ(z)
	if z > 2.0 {
		grade = "MAXIMUM_SEVERITY_BETA_BOUNCE (z>2.0)"
	} else if z > 1.5 {
		grade = "ELEVATED_TAIL_BETA (z>1.5)"
	}
	return z, true, fmt.Sprintf("z=%+.2f (%s)", z, grade)
}

// ClassifyTapeZ maps a rolling tape z-score to the canonical Tape Grading label shared across §A4.3, §E4, and §E8.
func ClassifyTapeZ(tapeZ float64) string {
	switch {
	case tapeZ > 2.0:
		return "MAXIMUM_SEVERITY_BETA_BOUNCE"
	case tapeZ > 1.5:
		return "ELEVATED_TAIL_BETA"
	default:
		return "BALANCED_PARTICIPATION"
	}
}

// ComputeE8FragilityMult evaluates 0.50x before 0.75x (PROVISIONAL cutoffs) (ENH-2.1).
func ComputeE8FragilityMult(rEff, tapeZ float64, tapeZOK bool) (mult float64, reason string) {
	dist := rEff - 0.50
	if dist < 0.10 || (tapeZOK && tapeZ > 2.0) {
		return 0.50, fmt.Sprintf("PROVISIONAL 0.50x (R_dist=%.2f, tape_z=%.2f)", dist, tapeZ)
	}
	if dist < 0.25 || (tapeZOK && tapeZ > 1.5) {
		return 0.75, fmt.Sprintf("PROVISIONAL 0.75x (R_dist=%.2f, tape_z=%.2f)", dist, tapeZ)
	}
	return 1.00, fmt.Sprintf("PROVISIONAL 1.00x (R_dist=%.2f, tape_z=%.2f)", dist, tapeZ)
}

// ReconcileDisqualReason applies fixed precedence: QUARANTINE > OVEREXT-DEFER > DEFICIT > ALLOC BUFFER (ENH-2.1).
func ReconcileDisqualReason(reasons []string) (primary string, secondary []string) {
	if len(reasons) == 0 {
		return "", nil
	}
	rank := func(r string) int {
		u := strings.ToUpper(r)
		switch {
		case strings.Contains(u, "QUARANTINE"):
			return 1
		case strings.Contains(u, "OVEREXT"):
			return 2
		case strings.Contains(u, "DEFICIT"):
			return 3
		case strings.Contains(u, "ALLOC"):
			return 4
		default:
			return 5
		}
	}
	bestIdx := 0
	bestRank := rank(reasons[0])
	for i := 1; i < len(reasons); i++ {
		if rk := rank(reasons[i]); rk < bestRank {
			bestRank = rk
			bestIdx = i
		}
	}
	primary = reasons[bestIdx]
	for i, r := range reasons {
		if i != bestIdx && r != "" && r != primary {
			secondary = append(secondary, r)
		}
	}
	return primary, secondary
}

// ============================================================================
// ENH-3.3: Consolidated Conviction Grade, Clean T+21 Queue & Shadow Logging
// ============================================================================

// GradeInputs holds strictly tier-based (never ticker-named) inputs for Conviction Grade.
type GradeInputs struct {
	Ticker                string
	SpotTier              string  // from §B1 (never §B3)
	TierNEff              int     // from §D2
	TierT21MedCIUpper     float64 // <= 0 => weak tier base rate
	TierT21MedCILower     float64 // > 0 required for Grade A
	TierT21FDRQ           float64 // < 0.10 required for Grade A
	ScoreAccel5DPct       float64 // 0..100 across Stage-1 survivors
	IsFlickerFlagged      bool    // §C3: >= 2 crossings in 10 sessions
	ConsecINSessions      int     // consecutive IN sessions
	RegimePolicySupported bool    // ENH-1.2: binary_expansion_blocks_fully_matured >= 1
	PEADCaution           bool    // ENH-1.3: PEAD-CAUTION
	REff                  float64
	TapeZ                 float64
	TapeZOK               bool
	FullSlotAllocationINR float64 // ₹20,000 (10% of ₹2,00,000 BaseCapital)
	SectorRemainingCapINR float64 // e.g. ₹10,000 for SECTOR_SPLIT, ₹20,000+ if open
	EntryPrice            float64
	MinViableTicketINR    float64 // e.g. ₹5,000
}

// ConvictionGradeResult is the deterministic sizing & shadow-logging outcome for a new entry.
type ConvictionGradeResult struct {
	Ticker         string
	Grade          string // "A", "B", "C", "Avoid"
	GradeMult      float64
	E8Mult         float64
	EffectiveMult  float64 // min(GradeMult, E8Mult), <= 1.0x (downsizing-only)
	TargetAllocINR float64
	Shares         int
	ActualAllocINR float64
	SkipMinLot     bool
	Reason         string
	Shadow1xLogged bool
}

// EvaluateConvictionGrade computes rule-based Conviction Grade (new entries only; downsizing-only) (ENH-3.3).
func EvaluateConvictionGrade(in GradeInputs) ConvictionGradeResult {
	res := ConvictionGradeResult{Ticker: in.Ticker}
	res.E8Mult, _ = ComputeE8FragilityMult(in.REff, in.TapeZ, in.TapeZOK)

	// 1. Avoid (0.0x): flagged §C3 flickerer with < 2 consecutive IN sessions (never blocks Day-1 non-flickerers),
	//    OR 5D ScoreAccel >= 90th pct (chase guard, regardless of PEAD).
	if in.IsFlickerFlagged && in.ConsecINSessions < 2 {
		res.Grade = "Avoid"
		res.GradeMult = 0.0
		res.Reason = fmt.Sprintf("FLICKER_GUARD (<2 IN: %d)", in.ConsecINSessions)
	} else if in.ScoreAccel5DPct >= 90.0 {
		res.Grade = "Avoid"
		res.GradeMult = 0.0
		res.Reason = fmt.Sprintf("CHASE (5D ScoreAccel %.1fpct >= 90th)", in.ScoreAccel5DPct)
	} else if !in.RegimePolicySupported || in.TierNEff < 10 || in.TierT21MedCIUpper <= 0 || in.PEADCaution {
		// 2. C (0.50x, provisional)
		res.Grade = "C"
		res.GradeMult = 0.50
		var reasons []string
		if !in.RegimePolicySupported {
			reasons = append(reasons, "!regime_policy_supported")
		}
		if in.TierNEff < 10 {
			reasons = append(reasons, fmt.Sprintf("n_eff=%d<10", in.TierNEff))
		}
		if in.TierT21MedCIUpper <= 0 {
			reasons = append(reasons, "weak_tier_CI_hi<=0")
		}
		if in.PEADCaution {
			reasons = append(reasons, "PEAD-CAUTION")
		}
		res.Reason = "PROVISIONAL C (" + strings.Join(reasons, ", ") + ")"
	} else if in.TierNEff >= 30 && in.TierT21MedCILower > 0 && in.TierT21FDRQ < 0.10 && in.ScoreAccel5DPct < 60.0 {
		// 3. A (1.00x, provisional)
		res.Grade = "A"
		res.GradeMult = 1.00
		res.Reason = fmt.Sprintf("PROVISIONAL A (n_eff=%d, q=%.3f, ScoreAccel=%.1fpct)", in.TierNEff, in.TierT21FDRQ, in.ScoreAccel5DPct)
	} else if in.ScoreAccel5DPct < 80.0 {
		// 4. B (0.75x, provisional)
		res.Grade = "B"
		res.GradeMult = 0.75
		res.Reason = fmt.Sprintf("PROVISIONAL B (n_eff=%d, ScoreAccel=%.1fpct)", in.TierNEff, in.ScoreAccel5DPct)
	} else {
		// 80 <= ScoreAccel < 90 falls back to C
		res.Grade = "C"
		res.GradeMult = 0.50
		res.Reason = fmt.Sprintf("PROVISIONAL C (ScoreAccel %.1fpct in 80-90th)", in.ScoreAccel5DPct)
	}

	res.EffectiveMult = math.Min(res.GradeMult, res.E8Mult)
	if res.EffectiveMult > 1.0 {
		res.EffectiveMult = 1.0 // downsizing-only guard
	}
	res.Shadow1xLogged = res.EffectiveMult < 1.0

	slot := in.FullSlotAllocationINR
	if slot <= 0 {
		slot = 20000.0
	}
	target := slot * res.EffectiveMult
	if in.SectorRemainingCapINR > 0 && in.SectorRemainingCapINR < target {
		target = in.SectorRemainingCapINR
	} else if in.SectorRemainingCapINR == 0 && res.EffectiveMult == 0 {
		target = 0
	}
	res.TargetAllocINR = target

	if res.Grade == "Avoid" || target <= 0 {
		res.Shares = 0
		res.ActualAllocINR = 0
		return res
	}

	if in.EntryPrice > 0 {
		minTicket := in.MinViableTicketINR
		if minTicket <= 0 {
			minTicket = 5000.0
		}
		res.Shares, res.ActualAllocINR, res.SkipMinLot = FloorShareQuantity(target, in.EntryPrice, minTicket)
	}
	return res
}

// CleanQueueInput represents a hurdle-clearing candidate for the ENH-3.3 Clean T+21 Queue (§E8).
type CleanQueueInput struct {
	Ticker             string
	RawScore           float64
	Hurdle             float64
	Quarantined        bool
	OverextDefer       bool
	ValuationWithinPct float64 // §E7 display-only within-pool percentile (negative-MoS NOT filtered)
	GradeInputs        GradeInputs
}

// CleanQueueEntry is a prioritized row in the ENH-3.3 Clean T+21 Queue.
type CleanQueueEntry struct {
	Ticker             string
	Grade              string
	Score              float64
	EffectiveMult      float64
	ValuationWithinPct float64 // display-only
	Shadow1xLogged     bool
	Reason             string
}

// BuildCleanT21Queue filters out QUARANTINE, < Hurdle, OVEREXT-DEFER, and Avoid,
// attaches display-only §E7 valuation percentile, and orders by Conviction Grade then Score (ENH-3.3).
func BuildCleanT21Queue(candidates []CleanQueueInput) (queue []CleanQueueEntry, excluded []ConvictionGradeResult) {
	gradeRank := map[string]int{"A": 1, "B": 2, "C": 3, "Avoid": 4}
	for _, c := range candidates {
		if c.Quarantined || c.RawScore < c.Hurdle || c.OverextDefer {
			continue
		}
		gr := EvaluateConvictionGrade(c.GradeInputs)
		if gr.Grade == "Avoid" {
			excluded = append(excluded, gr)
			continue
		}
		queue = append(queue, CleanQueueEntry{
			Ticker:             c.Ticker,
			Grade:              gr.Grade,
			Score:              c.RawScore,
			EffectiveMult:      gr.EffectiveMult,
			ValuationWithinPct: c.ValuationWithinPct,
			Shadow1xLogged:     gr.Shadow1xLogged,
			Reason:             gr.Reason,
		})
	}
	sort.Slice(queue, func(i, j int) bool {
		if gradeRank[queue[i].Grade] != gradeRank[queue[j].Grade] {
			return gradeRank[queue[i].Grade] < gradeRank[queue[j].Grade]
		}
		return queue[i].Score > queue[j].Score
	})
	return queue, excluded
}
