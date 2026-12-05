package pithistory

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strings"
)

// ============================================================================
// ENH-2.3: General Stop & Exit Calibration (ATR vs -8% + Post-Exit 5D/10D)
// ============================================================================

// StopCalibrationInput represents a closed trade with MFE/MAE, ATR14, and post-exit paths.
type StopCalibrationInput struct {
	Ticker         string
	EntryPrice     float64
	ExitPrice      float64
	ATR14          float64
	MFEPct         float64
	MAEPct         float64
	RealizedRetPct float64
	PostExit5DRet  *float64
	PostExit10DRet *float64
	ExitReason     string
}

// StopCalibrationSummary summarizes fixed -8% vs ATR-based stop behavior & win/loss asymmetry.
type StopCalibrationSummary struct {
	ClosedCount            int
	Fixed8StopCount        int
	ATRStopWouldTrigger    int
	PostExitRegretCount    int     // exits followed by >= +10% PostExit10DRet
	Stage1FailCorrectCount int     // STAGE1_FAIL exits with negative or flat post-exit
	AvgWinPct              float64
	AvgLossPct             float64
	PayoffRatio            float64
	IllustrativeBreakEven  float64 // AvgLoss / (AvgWin + AvgLoss), labeled illustrative (n=6)
}

// EvaluateStopCalibration benchmarks fixed -8% vs ATR-based stops and payoff asymmetry (ENH-2.3).
func EvaluateStopCalibration(trades []StopCalibrationInput, atrMult float64) StopCalibrationSummary {
	var sum StopCalibrationSummary
	sum.ClosedCount = len(trades)
	if len(trades) == 0 {
		return sum
	}
	if atrMult <= 0 {
		atrMult = 3.0
	}
	var sumWin, sumLoss float64
	var nWin, nLoss int
	for _, tr := range trades {
		if tr.RealizedRetPct > 0 {
			sumWin += tr.RealizedRetPct
			nWin++
		} else if tr.RealizedRetPct < 0 {
			sumLoss += math.Abs(tr.RealizedRetPct)
			nLoss++
		}
		if strings.Contains(tr.ExitReason, "HARD_STOP") || tr.RealizedRetPct <= -8.0 {
			sum.Fixed8StopCount++
		}
		if tr.EntryPrice > 0 && tr.ATR14 > 0 {
			atrStopPct := -(atrMult * tr.ATR14 / tr.EntryPrice) * 100.0
			if tr.MAEPct <= atrStopPct {
				sum.ATRStopWouldTrigger++
			}
		}
		if tr.PostExit10DRet != nil && *tr.PostExit10DRet >= 10.0 {
			sum.PostExitRegretCount++
		}
		if strings.Contains(tr.ExitReason, "STAGE1_FAIL") && (tr.PostExit10DRet == nil || *tr.PostExit10DRet <= 0) {
			sum.Stage1FailCorrectCount++
		}
	}
	if nWin > 0 {
		sum.AvgWinPct = sumWin / float64(nWin)
	}
	if nLoss > 0 {
		sum.AvgLossPct = sumLoss / float64(nLoss)
	}
	if sum.AvgLossPct > 0 {
		sum.PayoffRatio = sum.AvgWinPct / sum.AvgLossPct
	}
	if sum.AvgWinPct+sum.AvgLossPct > 0 {
		sum.IllustrativeBreakEven = (sum.AvgLossPct / (sum.AvgWinPct + sum.AvgLossPct)) * 100.0
	}
	return sum
}

// ============================================================================
// ENH-3.1: Sole-Blocker Hard-Gate Opportunity Ledger
// ============================================================================

// MapRejectionGate maps a Stage-1 rejection reason token to a canonical gate code.
func MapRejectionGate(token string) string {
	u := strings.ToUpper(strings.TrimSpace(token))
	switch {
	case u == "":
		return ""
	case strings.Contains(u, "PROMOTER"):
		return "PROMOTER-LOW"
	case strings.Contains(u, "CASH FLOW") || strings.Contains(u, "CFO"):
		return "CF-QUALITY"
	case strings.Contains(u, "ROCE") || strings.Contains(u, "CAPITAL EFFICIENCY"):
		return "ROCE-WEAK"
	case strings.Contains(u, "200-DAY SMA") || strings.Contains(u, "SMA200") || strings.Contains(u, "SMA-BREAK") || strings.Contains(u, "DOWNTREND"):
		return "SMA200-SUB"
	case strings.Contains(u, "52-WEEK") || strings.Contains(u, "52W"):
		return "52W-NEAR"
	case strings.Contains(u, "DEBT/EQUITY") || strings.Contains(u, "D/E"):
		return "DE-HIGH"
	case strings.Contains(u, "DSO"):
		return "DSO-SPIKE"
	case strings.Contains(u, "BASE DURATION"):
		return "BASE-SHORT"
	default:
		return "OTHER"
	}
}

// ParseRejectionGateTokens splits a multi-blocker string (delimited by ';', '|', or ',') into unique canonical gates.
func ParseRejectionGateTokens(rejectionReason string) []string {
	if strings.TrimSpace(rejectionReason) == "" {
		return nil
	}
	parts := strings.FieldsFunc(rejectionReason, func(r rune) bool {
		return r == ';' || r == '|' || r == ','
	})
	seen := make(map[string]bool)
	var out []string
	for _, p := range parts {
		g := MapRejectionGate(p)
		if g != "" && !seen[g] {
			seen[g] = true
			out = append(out, g)
		}
	}
	return out
}

// SoleBlockerRow summarizes an all-names sole-blocker cohort (separate from §D3 radar subset) (ENH-3.1).
type SoleBlockerRow struct {
	Gate          string
	TotalBlockedN int
	SoleBlockerN  int
	MeanExcessPct float64
	ClustCILo     float64
	ClustCIHi     float64
	ClustOK       bool
	IIDQ          float64
	ClusteredQ    float64
	Verdict       string
}

// ComputeAllNamesSoleBlockerLedger computes sole-blocker T+21 excess returns across all blocked Stage-1 names (ENH-3.1).
func (p *DB) ComputeAllNamesSoleBlockerLedger(ctx context.Context, indexName, method string) ([]SoleBlockerRow, error) {
	indexName = NormalizeIndexName(indexName)
	q := `
WITH bench AS (
    SELECT as_of_date, AVG(forward_return_21d) AS bench_21d
    FROM pit_candidate_scores
    WHERE index_name = ? AND method = ? AND forward_return_21d IS NOT NULL
    GROUP BY as_of_date
)
SELECT 
    strftime(c.as_of_date, '%Y-%m-%d'),
    c.ticker,
    COALESCE(c.rejection_reason, ''),
    (c.forward_return_21d - b.bench_21d) * 100.0 AS excess_pct
FROM pit_candidate_scores c
JOIN bench b ON c.as_of_date = b.as_of_date
WHERE c.index_name = ? AND c.method = ?
  AND c.passed_stage1 = false
  AND NOT COALESCE(c.data_fetch_failed, false)
  AND c.forward_return_21d IS NOT NULL;
`
	rows, err := p.db.QueryContext(ctx, q, indexName, method, indexName, method)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	totalCounts := make(map[string]int)
	soleObs := make(map[string][]ClusterObs)
	for rows.Next() {
		var asOf, ticker, reason string
		var exc float64
		if err := rows.Scan(&asOf, &ticker, &reason, &exc); err != nil {
			continue
		}
		gates := ParseRejectionGateTokens(reason)
		for _, g := range gates {
			totalCounts[g]++
		}
		if len(gates) == 1 {
			soleObs[gates[0]] = append(soleObs[gates[0]], ClusterObs{Date: asOf, Ticker: ticker, Val: exc})
		}
	}

	var gates []string
	for g := range totalCounts {
		gates = append(gates, g)
	}
	sort.Strings(gates)

	var out []SoleBlockerRow
	var iidPs, clustPs []float64
	var pIdx []int
	for _, g := range gates {
		obs := soleObs[g]
		row := SoleBlockerRow{
			Gate:          g,
			TotalBlockedN: totalCounts[g],
			SoleBlockerN:  len(obs),
			IIDQ:          1.0,
			ClusteredQ:    1.0,
			Verdict:       "INSUFF_SOLE_N",
		}
		if len(obs) > 0 {
			vals := make([]float64, len(obs))
			sum := 0.0
			for i, o := range obs {
				vals[i] = o.Val
				sum += o.Val
			}
			meanV := sum / float64(len(obs))
			row.MeanExcessPct = meanV

			iidP := 1.0
			if len(obs) > 1 {
				sq := 0.0
				for _, v := range vals {
					d := v - meanV
					sq += d * d
				}
				se := math.Sqrt(sq/float64(len(obs)-1)) / math.Sqrt(float64(len(obs)))
				if se > 1e-9 {
					iidP = TwoSidedNormalPValue(meanV, se)
				}
			}

			_, cLo, cHi, cOK, _ := TwoWayClusteredMeanCI(obs, 10, 10)
			row.ClustOK = cOK
			row.ClustCILo = cLo
			row.ClustCIHi = cHi
			clustP := 1.0
			if cOK && cHi > cLo {
				se := (cHi - cLo) / (2.0 * 1.96)
				clustP = TwoSidedNormalPValue(meanV, se)
			}
			if meanV < 0 {
				row.Verdict = "VALIDATES_GATE (blocked lose)"
			} else {
				row.Verdict = "OPPORTUNITY_COST (monitor)"
			}
			pIdx = append(pIdx, len(out))
			iidPs = append(iidPs, iidP)
			clustPs = append(clustPs, clustP)
		}
		out = append(out, row)
	}
	if len(iidPs) > 0 {
		iidQs := ComputeBHFDR(iidPs)
		clustQs := ComputeBHFDR(clustPs)
		for i, idx := range pIdx {
			out[idx].IIDQ = iidQs[i]
			out[idx].ClusteredQ = clustQs[i]
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].TotalBlockedN > out[j].TotalBlockedN
	})
	return out, nil
}

// ============================================================================
// ENH-3.2: Pillar 3 (RVOL) Shadow Ablation Score
// ============================================================================

// ComputeShadowScoreWithoutP3 computes a shadow reweighted score excluding Pillar 3 (RVOL)
// without altering the live 30-pt hurdle (ENH-3.2).
func ComputeShadowScoreWithoutP3(rawScore, p3Contribution, p3WeightShare float64) float64 {
	if p3WeightShare >= 1.0 || p3WeightShare <= 0.0 {
		return math.Round((rawScore-p3Contribution)*100.0) / 100.0
	}
	// Rescale remaining (1 - p3WeightShare) pillars back to 100-pt scale for shadow comparison.
	return math.Round(((rawScore-p3Contribution)/(1.0-p3WeightShare))*100.0) / 100.0
}

// FormatP3MultiHorizonShadow formats Pillar 3 (RVOL Z-Score) IC across T+5, T+10, and T+21 (ENH-3.2).
func (p *DB) FormatP3MultiHorizonShadow(ctx context.Context, indexName, method string) string {
	var parts []string
	for _, h := range []int{5, 10, 21} {
		pillars, err := p.ComputePillarRankIC(ctx, indexName, method, h)
		if err != nil {
			continue
		}
		for _, pil := range pillars {
			if strings.Contains(pil.PillarName, "Pillar 3") || strings.Contains(pil.PillarName, "RVOL") {
				parts = append(parts, fmt.Sprintf("T+%d: IC=%+.4f (t=%+.2f, hit=%.1f%%, n=%d)",
					h, pil.MeanRho, pil.TStatistic, pil.PositiveHitPct, pil.DatesEvaluated))
				break
			}
		}
	}
	if len(parts) == 0 {
		return "Pillar 3 (RVOL) Shadow Multi-Horizon: insufficient matured dates"
	}
	return "Pillar 3 (RVOL) Shadow Multi-Horizon [live 30pt hurdle unchanged]: " + strings.Join(parts, " | ")
}
