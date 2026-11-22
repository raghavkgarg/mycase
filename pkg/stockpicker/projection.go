package stockpicker

import (
	"math"

	"github.com/raghavkgarg/mycase/pkg/yfinance"
)

// BoundaryCount represents a discrete number of trading sessions or infinity.
type BoundaryCount struct {
	Count      int  `json:"count"`
	IsInfinite bool `json:"is_infinite"`
}

// ProjectionBoundaryResult holds multi-day forward projections and analytical stop floors.
type ProjectionBoundaryResult struct {
	EffScoreT1       float64       `json:"eff_score_t1"`
	EffScoreT2       float64       `json:"eff_score_t2"`
	EffScoreT3       float64       `json:"eff_score_t3"`
	Floor            float64       `json:"floor"`
	StressFloor      float64       `json:"stress_floor"`
	SessionsToGate   BoundaryCount `json:"sessions_to_gate"`
	SessionsToBreach BoundaryCount `json:"sessions_to_breach"`
}

// ComputeProjectionAndBoundary calculates forward smoothed scores, boundary floors,
// and session breach horizons using alpha=0.30 and beta=0.70.
func ComputeProjectionAndBoundary(
	rawScore float64,
	smoothedScore float64,
	rEff float64,
	effGateCutoff float64,
) ProjectionBoundaryResult {
	var res ProjectionBoundaryResult
	alpha := yfinance.ScoreSmoothingSpotWeight // 0.30
	beta := yfinance.ScoreSmoothingAvgWeight   // 0.70

	sT1 := alpha*rawScore + beta*smoothedScore
	sT2 := alpha*rawScore + beta*sT1
	sT3 := alpha*rawScore + beta*sT2

	res.EffScoreT1 = rEff * sT1
	res.EffScoreT2 = rEff * sT2
	res.EffScoreT3 = rEff * sT3

	// Floor = Gate / sT1 = Gate / (0.30*raw + 0.70*smoothed)
	res.Floor = effGateCutoff / sT1

	// StressFloor = Gate / s_stress (-15% raw stress)
	sStressT1 := alpha*(0.85*rawScore) + beta*smoothedScore
	res.StressFloor = effGateCutoff / sStressT1

	// Sessions to Gate (for deficit candidates clearing upward)
	if res.EffScoreT1 >= effGateCutoff-1e-9 {
		res.SessionsToGate = BoundaryCount{Count: 1, IsInfinite: false}
	} else if res.EffScoreT2 >= effGateCutoff-1e-9 {
		res.SessionsToGate = BoundaryCount{Count: 2, IsInfinite: false}
	} else if res.EffScoreT3 >= effGateCutoff-1e-9 {
		res.SessionsToGate = BoundaryCount{Count: 3, IsInfinite: false}
	} else if rawScore*rEff >= effGateCutoff-1e-9 {
		n := math.Log((effGateCutoff/rEff-rawScore)/(smoothedScore-rawScore)) / math.Log(beta)
		res.SessionsToGate = BoundaryCount{Count: int(math.Ceil(n)), IsInfinite: false}
	} else {
		res.SessionsToGate = BoundaryCount{Count: 0, IsInfinite: true}
	}

	// Sessions to Breach (for candidates decaying downward toward breach)
	if res.EffScoreT1 < effGateCutoff-1e-9 {
		res.SessionsToBreach = BoundaryCount{Count: 1, IsInfinite: false}
	} else if res.EffScoreT2 < effGateCutoff-1e-9 {
		res.SessionsToBreach = BoundaryCount{Count: 2, IsInfinite: false}
	} else if res.EffScoreT3 < effGateCutoff-1e-9 {
		res.SessionsToBreach = BoundaryCount{Count: 3, IsInfinite: false}
	} else if rawScore*rEff < effGateCutoff-1e-9 {
		n := math.Log((effGateCutoff/rEff-rawScore)/(smoothedScore-rawScore)) / math.Log(beta)
		res.SessionsToBreach = BoundaryCount{Count: int(math.Ceil(n)), IsInfinite: false}
	} else {
		res.SessionsToBreach = BoundaryCount{Count: 0, IsInfinite: true}
	}

	return res
}
