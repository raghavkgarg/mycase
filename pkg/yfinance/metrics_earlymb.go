package yfinance

import "math"

// ApplyDeliveryQualityToPillar3 dampens speculative intraday churn in Pillar 3 volume scoring
// when high-volume days are accompanied by delivery outflows.
func ApplyDeliveryQualityToPillar3(rawPillar3Score float64, delivDelta float64) float64 {
	if delivDelta < -0.05 {
		// Shave up to 50% of volume points when delivery drops toward -25%
		churnPenalty := math.Min(0.50, math.Abs(delivDelta+0.05)*2.5)
		return rawPillar3Score * (1.0 - churnPenalty)
	}
	return rawPillar3Score
}

// CalculateInteractionModifiers calculates non-linear structural dampeners for Stage-2 scoring:
// - vcpDampener: Penalizes loose bases (VCP > 0.85) down to a floor of 0.50x.
// - delivMultiplier: Asymmetric multiplier [0.60x, 1.20x] for institutional demat absorption.
// - extensionDampener: Penalizes extended setups (> 2.0 ATR10 away from 20-day SMA).
func CalculateInteractionModifiers(
	vcpRatio float64,
	delivDelta float64,
	closePx float64,
	sma20 float64,
	atr10 float64,
) (float64, float64, float64, float64) {
	// 1. Volatility Base Contraction Dampener (Dvcp)
	vcpDampener := 1.0
	if vcpRatio > 0.85 {
		vcpDampener = math.Max(0.50, 1.0-0.50*(vcpRatio-0.85))
	}

	// 2. Asymmetric Institutional Delivery Multiplier (Mdeliv)
	// Range: [0.60x, 1.20x]
	clampedDelivDelta := math.Max(-0.20, math.Min(0.10, delivDelta))
	delivMultiplier := 1.0 + (2.0 * clampedDelivDelta)

	// 3. Setup Age / Pivot Extension Dampener (Dext)
	extensionDampener := 1.0
	if atr10 > 0.0 && sma20 > 0.0 {
		distATR := (closePx - sma20) / atr10
		if distATR > 2.0 {
			extensionDampener = math.Max(0.60, 1.0-0.20*(distATR-2.0))
		}
	}

	totalModifier := vcpDampener * delivMultiplier * extensionDampener
	return totalModifier, vcpDampener, delivMultiplier, extensionDampener
}

// CalculateSMA20AndATR10 computes the 20-day Simple Moving Average and 10-day Average True Range (unnormalized price units).
func CalculateSMA20AndATR10(closes, opens []float64) (closePx float64, sma20 float64, atr10 float64) {
	n := len(closes)
	if n == 0 {
		return 0.0, 0.0, 0.0
	}
	closePx = closes[n-1]

	// 20-day SMA
	lookback20 := min(n, 20)
	sumSMA := 0.0
	for i := n - lookback20; i < n; i++ {
		sumSMA += closes[i]
	}
	if lookback20 > 0 {
		sma20 = sumSMA / float64(lookback20)
	}

	// 10-day ATR (unnormalized price units)
	lookback10 := min(n, 10)
	sumTR := 0.0
	for i := n - lookback10; i < n; i++ {
		c := closes[i]
		o := c
		if i < len(opens) && opens[i] > 0 {
			o = opens[i]
		}
		prevC := c
		if i > 0 {
			prevC = closes[i-1]
		}
		tr := math.Max(math.Abs(c-o), math.Max(math.Abs(c-prevC), math.Abs(o-prevC)))
		sumTR += tr
	}
	if lookback10 > 0 {
		atr10 = sumTR / float64(lookback10)
	}
	return closePx, sma20, atr10
}
