package yfinance

import (
	"math"
	"testing"
)

func TestCalculatePoolSigma(t *testing.T) {
	// 1. Normal distribution of survivor scores
	scores := []float64{20.0, 30.0, 40.0, 50.0, 60.0}
	sigma := CalculatePoolSigma(scores, 1.0)
	// Sample variance = ((20-40)^2 + (30-40)^2 + (40-40)^2 + (50-40)^2 + (60-40)^2) / 4
	// = (400 + 100 + 0 + 100 + 400) / 4 = 1000 / 4 = 250
	// Sample stddev = sqrt(250) ≈ 15.811388
	expected := math.Sqrt(250.0)
	if math.Abs(sigma-expected) > 1e-4 {
		t.Errorf("expected sigma=%f, got %f", expected, sigma)
	}

	// 2. Extreme score compression (all scores identical -> raw sigma = 0.0)
	// Regularization floor = 1.0
	compressed := []float64{15.0, 15.0, 15.0, 15.0}
	sigmaComp := CalculatePoolSigma(compressed, 1.0)
	if sigmaComp != 1.0 {
		t.Errorf("expected regularized floor sigma=1.0, got %f", sigmaComp)
	}

	// 3. Small pool (N < 3) -> Regularization floor
	smallPool := []float64{25.0, 35.0}
	sigmaSmall := CalculatePoolSigma(smallPool, 1.0)
	if sigmaSmall != 1.0 {
		t.Errorf("expected small pool to return floor 1.0, got %f", sigmaSmall)
	}
}

func TestCalculateScoreAccel_WorkedExample(t *testing.T) {
	// Candidate S_i^t = 45.0
	// Trailing 5 prior sessions: [30.0, 32.0, 34.0, 36.0, 38.0] -> avg = 34.0
	// Pool sigma = 10.0
	// ScoreAccel = (45.0 - 34.0) / 10.0 = +1.10
	trailing := []float64{30.0, 32.0, 34.0, 36.0, 38.0}
	currentScore := 45.0
	poolSigma := 10.0

	res, err := CalculateScoreAccel(currentScore, trailing, poolSigma)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	expectedAccel := (45.0 - 34.0) / 10.0
	if math.Abs(res.ScoreAccel-expectedAccel) > 1e-4 {
		t.Errorf("expected ScoreAccel=%f, got %f", expectedAccel, res.ScoreAccel)
	}
	if math.Abs(res.Score5DAvg-34.0) > 1e-4 {
		t.Errorf("expected Score5DAvg=34.0, got %f", res.Score5DAvg)
	}
	if res.TrailingSessions != 5 {
		t.Errorf("expected TrailingSessions=5, got %d", res.TrailingSessions)
	}
}

func TestCalculateScoreAccel_InsufficientTrailingSessions(t *testing.T) {
	// Only 2 valid prior sessions (< 3 minimum required) -> neutral 0.0
	trailing := []float64{30.0, 35.0}
	currentScore := 45.0
	poolSigma := 10.0

	res, err := CalculateScoreAccel(currentScore, trailing, poolSigma)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.ScoreAccel != 0.0 {
		t.Errorf("expected ScoreAccel=0.0 for < 3 trailing sessions, got %f", res.ScoreAccel)
	}
	if res.TrailingSessions != 2 {
		t.Errorf("expected TrailingSessions=2, got %d", res.TrailingSessions)
	}
}

func TestCalculateScoreAccel_ZeroSigmaSafeguard(t *testing.T) {
	// Pool sigma passed as 0.0 or negative -> floor 1.0 applied without division-by-zero
	trailing := []float64{20.0, 20.0, 20.0, 20.0, 20.0}
	currentScore := 25.0
	poolSigma := 0.0

	res, err := CalculateScoreAccel(currentScore, trailing, poolSigma)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if math.IsNaN(res.ScoreAccel) || math.IsInf(res.ScoreAccel, 0) {
		t.Fatalf("expected finite ScoreAccel, got %f", res.ScoreAccel)
	}
	// With floor 1.0: (25.0 - 20.0) / 1.0 = 5.0
	if res.ScoreAccel != 5.0 {
		t.Errorf("expected ScoreAccel=5.0 with sigma floor, got %f", res.ScoreAccel)
	}
}

