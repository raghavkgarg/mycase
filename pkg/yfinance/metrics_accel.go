package yfinance

import (
	"math"
)

// ScoreAccelResult holds cross-sectional score acceleration metrics for a candidate.
type ScoreAccelResult struct {
	ScoreAccel       float64 // Normalized velocity: (current - trailing_avg) / pool_sigma
	CurrentScore     float64 // Raw score at date t
	Score5DAvg       float64 // Arithmetic mean of valid trailing scores (t-5 to t-1)
	TrailingSessions int     // Number of valid prior sessions evaluated
	PoolSigma        float64 // Cross-sectional standard deviation used (regularized)
}

// CalculatePoolSigma computes the sample standard deviation of raw scores across Stage-1 survivors.
// If the sample size N < 3 or if the calculated standard deviation is less than floorSigma,
// floorSigma is returned to prevent metric explosion during score compression regimes.
func CalculatePoolSigma(scores []float64, floorSigma float64) float64 {
	if floorSigma <= 0 {
		floorSigma = 1.0
	}

	n := len(scores)
	if n < 3 {
		return floorSigma
	}

	var sum float64
	for _, s := range scores {
		sum += s
	}
	mean := sum / float64(n)

	var sumSq float64
	for _, s := range scores {
		diff := s - mean
		sumSq += diff * diff
	}

	// Sample variance (N - 1)
	variance := sumSq / float64(n-1)
	sigma := math.Sqrt(variance)

	if sigma < floorSigma || math.IsNaN(sigma) {
		return floorSigma
	}
	return sigma
}

// CalculateScoreAccel computes the standardized score velocity metric:
//
//	ScoreAccel_i^t = (S_i^t - \bar{S}_i^{(t-5:t-1)}) / \sigma_{pool}^t
//
// Invariant Guards:
//   - Requires at least 3 valid prior sessions in trailingScores; otherwise returns 0.0 (neutral).
//   - Regularizes poolSigma with a minimum floor of 1.0 to prevent division by zero during score compression.
//   - Truncates trailingScores to at most 5 most recent sessions if more are provided.
func CalculateScoreAccel(currentScore float64, trailingScores []float64, poolSigma float64) (ScoreAccelResult, error) {
	if poolSigma < 1.0 || math.IsNaN(poolSigma) || math.IsInf(poolSigma, 0) {
		poolSigma = 1.0
	}

	res := ScoreAccelResult{
		CurrentScore: currentScore,
		PoolSigma:    poolSigma,
	}

	// Consider up to the last 5 prior sessions
	k := len(trailingScores)
	if k > 5 {
		trailingScores = trailingScores[k-5:]
		k = 5
	}
	res.TrailingSessions = k

	// Minimum history guard: require at least 3 prior sessions
	if k < 3 {
		res.ScoreAccel = 0.0
		if k > 0 {
			var sum float64
			for _, s := range trailingScores {
				sum += s
			}
			res.Score5DAvg = sum / float64(k)
		}
		return res, nil
	}

	var sum float64
	for _, s := range trailingScores {
		sum += s
	}
	avg := sum / float64(k)
	res.Score5DAvg = avg

	rawDelta := currentScore - avg
	res.ScoreAccel = rawDelta / poolSigma
	return res, nil
}

const (
	// ScoreSmoothingSpotWeight is the spot RawScore weight in the 5-day score smoother.
	ScoreSmoothingSpotWeight = 0.30
	// ScoreSmoothingAvgWeight is the trailing 5-session average weight in the 5-day score smoother.
	ScoreSmoothingAvgWeight = 0.70
	// ScoreSmoothingMinSessions is the minimum prior Stage-1 sessions required before smoothing activates
	// so brand-new Stage-1 entrants are scored without history lag.
	ScoreSmoothingMinSessions = 3
)

// SmoothScore5D blends spot RawScore with the trailing 5-session average of unsmoothed spot scores
// (0.30 * spot + 0.70 * avg5D) when at least ScoreSmoothingMinSessions prior Stage-1 sessions exist.
func SmoothScore5D(currentSpotScore, avg5D float64, trailingSessions int) float64 {
	if currentSpotScore <= 0.0 || trailingSessions < ScoreSmoothingMinSessions || avg5D <= 0.0 || math.IsNaN(avg5D) {
		return currentSpotScore
	}
	blended := ScoreSmoothingSpotWeight*currentSpotScore + ScoreSmoothingAvgWeight*avg5D
	if blended < 0.0 {
		return 0.0
	}
	if blended > 100.0 {
		return 100.0
	}
	return blended
}


