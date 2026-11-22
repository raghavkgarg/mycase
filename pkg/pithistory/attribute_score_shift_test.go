package pithistory

import (
	"testing"
)

func TestAttributeScoreShift(t *testing.T) {
	fixtures := []struct {
		name          string
		todayScore    float64
		prevScore     float64
		priceChg      float64
		todayVCP      float64
		prevVCP       float64
		todayDeliv    float64
		prevDeliv     float64
		todayPivD     float64
		prevPivD      float64
		todayPivZ     float64
		prevPivZ      float64
		todayBaseMult float64
		prevBaseMult  float64
		todayCompRS   float64
		prevCompRS    float64
		wantPrimary   string
		wantSecondary string
	}{
		{
			name:          "SHRIPISTON: Pivot breakdown with delivery deceleration",
			todayScore:    36.5,
			prevScore:     48.5,
			priceChg:      -0.81,
			todayVCP:      0.496,
			prevVCP:       0.501,
			todayDeliv:    0.112,
			prevDeliv:     0.149,
			todayPivD:     0.701,
			prevPivD:      0.907,
			todayPivZ:     -3.00,
			prevPivZ:      -1.97,
			todayBaseMult: 1.0,
			prevBaseMult:  1.0,
			todayCompRS:   0.059,
			prevCompRS:    0.063,
			wantPrimary:   "PIVOT-BREAKDOWN (Z -3.00)",
			wantSecondary: "Deliv Decel (-3.7%)",
		},
		{
			name:          "MCX: Overextension resolved with accumulation on price dip",
			todayScore:    20.7,
			prevScore:     9.15,
			priceChg:      -3.02,
			todayVCP:      0.967,
			prevVCP:       0.876,
			todayDeliv:    0.005,
			prevDeliv:     -0.051,
			todayPivD:     1.012,
			prevPivD:      0.505,
			todayPivZ:     +1.42,
			prevPivZ:      +3.48,
			todayBaseMult: 1.0,
			prevBaseMult:  1.0,
			todayCompRS:   0.304,
			prevCompRS:    0.319,
			wantPrimary:   "PIVOT-OVEREXT-RESOLVED (Z +1.42)",
			wantSecondary: "Accum on Dip (Deliv +5.6%)",
		},
		{
			name:          "PERSISTENT: VCP base loosening with flow neutral",
			todayScore:    15.0,
			prevScore:     32.4,
			priceChg:      +4.15,
			todayVCP:      0.782,
			prevVCP:       0.578,
			todayDeliv:    0.003,
			prevDeliv:     0.009,
			todayPivD:     0.895,
			prevPivD:      1.048,
			todayPivZ:     +1.92,
			prevPivZ:      -1.18,
			todayBaseMult: 1.0,
			prevBaseMult:  1.0,
			todayCompRS:   -0.022,
			prevCompRS:    -0.040,
			wantPrimary:   "VCP-LOOSE (+0.20)",
			wantSecondary: "Flow Neutral",
		},
		{
			name:          "SKYGOLD: Base duration tier step-down with RS fade",
			todayScore:    10.5,
			prevScore:     22.125,
			priceChg:      -5.55,
			todayVCP:      1.279,
			prevVCP:       1.134,
			todayDeliv:    -0.007,
			prevDeliv:     -0.021,
			todayPivD:     0.911,
			prevPivD:      1.121,
			todayPivZ:     -1.95,
			prevPivZ:      -0.69,
			todayBaseMult: 0.50,
			prevBaseMult:  1.0,
			todayCompRS:   -0.055,
			prevCompRS:    +0.012,
			wantPrimary:   "TIER-STEP-DOWN (1.00x -> 0.50x)",
			wantSecondary: "RS Fade (-6.7%)",
		},
		{
			name:          "CHENNPETRO: Base contraction with delivery lift (Gainer)",
			todayScore:    32.5,
			prevScore:     22.1,
			priceChg:      +0.10,
			todayVCP:      0.395,
			prevVCP:       0.852,
			todayDeliv:    0.061,
			prevDeliv:     0.030,
			todayPivD:     0.600,
			prevPivD:      0.600,
			todayPivZ:     -4.10,
			prevPivZ:      -1.95,
			todayBaseMult: 1.0,
			prevBaseMult:  1.0,
			todayCompRS:   0.034,
			prevCompRS:    0.030,
			wantPrimary:   "VCP Tight (-0.46)",
			wantSecondary: "Flow Neutral",
		},
		{
			name:          "KMEW: VCP base tightening gainer",
			todayScore:    20.2,
			prevScore:     11.8,
			priceChg:      -1.61,
			todayVCP:      1.073,
			prevVCP:       1.313,
			todayDeliv:    -0.016,
			prevDeliv:     -0.044,
			todayPivD:     0.750,
			prevPivD:      0.630,
			todayPivZ:     +2.50,
			prevPivZ:      +2.96,
			todayBaseMult: 1.0,
			prevBaseMult:  1.0,
			todayCompRS:   0.563,
			prevCompRS:    0.560,
			wantPrimary:   "VCP Tight (-0.24)",
			wantSecondary: "Flow Neutral",
		},
	}

	for _, tc := range fixtures {
		t.Run(tc.name, func(t *testing.T) {
			res := AttributeScoreShift(
				tc.todayScore, tc.prevScore,
				tc.priceChg,
				tc.todayVCP, tc.prevVCP,
				tc.todayDeliv, tc.prevDeliv,
				tc.todayPivD, tc.prevPivD,
				tc.todayPivZ, tc.prevPivZ,
				tc.todayBaseMult, tc.prevBaseMult,
				tc.todayCompRS, tc.prevCompRS,
			)

			if res.PrimaryDriver != tc.wantPrimary {
				t.Errorf("PrimaryDriver mismatch: got %q, want %q", res.PrimaryDriver, tc.wantPrimary)
			}
			if res.SecondaryDriver != tc.wantSecondary {
				t.Errorf("SecondaryDriver mismatch: got %q, want %q", res.SecondaryDriver, tc.wantSecondary)
			}
		})
	}
}
