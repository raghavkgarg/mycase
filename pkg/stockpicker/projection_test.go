package stockpicker

import (
	"math"
	"testing"
)

func TestPassesDualGateProduction(t *testing.T) {
	tests := []struct {
		name          string
		rawScore      float64
		smoothedScore float64
		rEff          float64
		wantPassBoth  bool
		wantDisqual   string
		wantSpotGap   float64
	}{
		{
			name:          "SHRIPISTON 11-20 Eff Cleared but Spot Deficit",
			rawScore:      36.5,
			smoothedScore: 38.77,
			rEff:          0.79,
			wantPassBoth:  false,
			wantDisqual:   "SPOT-DEFICIT",
			wantSpotGap:   -1.47468,
		},
		{
			name:          "ZYDUSLIFE 11-20 Spot Cleared but Eff Deficit",
			rawScore:      50.9,
			smoothedScore: 35.556,
			rEff:          0.79,
			wantPassBoth:  false,
			wantDisqual:   "EFF-DEFICIT",
			wantSpotGap:   +12.9253,
		},
		{
			name:          "ACUTAAS 11-20 Spot Cleared but Deep Eff Deficit",
			rawScore:      40.28,
			smoothedScore: 25.16,
			rEff:          0.79,
			wantPassBoth:  false,
			wantDisqual:   "EFF-DEFICIT",
			wantSpotGap:   +2.3053,
		},
		{
			name:          "Numerical Hurdle Boundary within Floating-Point Epsilon",
			rawScore:      30.0 / 0.79, // Exact hurdle (37.9746835443...), passes within 1e-9 epsilon
			smoothedScore: 38.0,
			rEff:          0.79,
			wantPassBoth:  true,
			wantDisqual:   "",
			wantSpotGap:   0.0,
		},
		{
			name:          "Boundary Just Below Hurdle",
			rawScore:      37.96,
			smoothedScore: 38.0,
			rEff:          0.79,
			wantPassBoth:  false,
			wantDisqual:   "SPOT-DEFICIT",
			wantSpotGap:   -0.01468,
		},
		{
			name:          "Boundary Just Above Hurdle",
			rawScore:      37.98,
			smoothedScore: 38.0,
			rEff:          0.79,
			wantPassBoth:  true,
			wantDisqual:   "",
			wantSpotGap:   +0.00532,
		},
		{
			name:          "Stress Test Under Lower Macro Regime R=0.76 (Below)",
			rawScore:      38.0,
			smoothedScore: 40.0,
			rEff:          0.76,
			wantPassBoth:  false,
			wantDisqual:   "SPOT-DEFICIT",
			wantSpotGap:   -1.47368,
		},
		{
			name:          "Stress Test Under Lower Macro Regime R=0.76 (Above)",
			rawScore:      39.5,
			smoothedScore: 40.0,
			rEff:          0.76,
			wantPassBoth:  true,
			wantDisqual:   "",
			wantSpotGap:   +0.02632,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := PassesDualGate(tt.rawScore, tt.smoothedScore, tt.rEff, 30.0)

			if res.PassesBoth != tt.wantPassBoth {
				t.Errorf("PassesBoth = %v; want %v (res: %+v)", res.PassesBoth, tt.wantPassBoth, res)
			}
			if res.DisqualReason != tt.wantDisqual {
				t.Errorf("DisqualReason = %q; want %q", res.DisqualReason, tt.wantDisqual)
			}
			if math.Abs(res.SpotGapPts-tt.wantSpotGap) > 1e-4 {
				t.Errorf("SpotGapPts = %.5f; want %.5f (diff: %.6f)", res.SpotGapPts, tt.wantSpotGap, math.Abs(res.SpotGapPts-tt.wantSpotGap))
			}
		})
	}
}

func TestComputeProjectionAndBoundaryGolden(t *testing.T) {
	// 1. ZYDUSLIFE on 11-20: raw 50.9, smoothed 35.556, rEff 0.79, cutoff 30.0
	// T+1 = 0.79 * (0.3*50.9 + 0.7*35.556) = 0.79 * 40.1592 = 31.725768 (clears 30.0 in 1 session!)
	zydus := ComputeProjectionAndBoundary(50.9, 35.556, 0.79, 30.0)
	if math.Abs(zydus.EffScoreT1-31.73) > 0.01 {
		t.Errorf("ZYDUSLIFE T+1 = %.4f; want 31.73", zydus.EffScoreT1)
	}
	if zydus.SessionsToGate.Count != 1 || zydus.SessionsToGate.IsInfinite {
		t.Errorf("ZYDUSLIFE SessionsToGate = %+v; want {Count: 1, IsInfinite: false}", zydus.SessionsToGate)
	}

	// 2. SHRIPISTON on 11-20: raw 36.5, smoothed 38.77, rEff 0.79, cutoff 30.0
	// T+1 = 0.79 * (0.3*36.5 + 0.7*38.77) = 0.79 * 38.089 = 30.09031
	// T+2 = 0.79 * (0.3*36.5 + 0.7*38.089) = 0.79 * 37.6123 = 29.7137
	// Floor = 30.0 / 38.089 = 0.787629 (~0.7877)
	// StressFloor = 30.0 / (0.3*(0.85*36.5) + 0.7*38.77) = 30.0 / (9.3075 + 27.139) = 30.0 / 36.4465 = 0.82312
	// Sessions to breach: T+1 clears (30.09 >= 30.0), T+2 breaches (29.71 < 30.0) -> Count: 2
	shri := ComputeProjectionAndBoundary(36.5, 38.77, 0.79, 30.0)
	if math.Abs(shri.EffScoreT1-30.09) > 0.01 {
		t.Errorf("SHRIPISTON T+1 = %.4f; want 30.09", shri.EffScoreT1)
	}
	if math.Abs(shri.EffScoreT2-29.71) > 0.01 {
		t.Errorf("SHRIPISTON T+2 = %.4f; want 29.71", shri.EffScoreT2)
	}
	if math.Abs(shri.Floor-0.7877) > 0.001 {
		t.Errorf("SHRIPISTON Floor = %.5f; want 0.7877", shri.Floor)
	}
	if math.Abs(shri.StressFloor-0.8232) > 0.001 {
		t.Errorf("SHRIPISTON StressFloor = %.5f; want 0.8232", shri.StressFloor)
	}
	if shri.SessionsToBreach.Count != 2 || shri.SessionsToBreach.IsInfinite {
		t.Errorf("SHRIPISTON SessionsToBreach = %+v; want {Count: 2, IsInfinite: false}", shri.SessionsToBreach)
	}
}
