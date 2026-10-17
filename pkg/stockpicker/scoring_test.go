package stockpicker

import (
	"testing"
)

func TestInteractionDampeners_HistoricalCases(t *testing.T) {
	// Case 1: CUPID (Loose volatility base + negative delivery)
	// RS = +188.9%, VCP = 1.34, DelivDelta = -0.022, Px = 311.65, SMA20 = 275.0, ATR10 = 18.0
	modCupid, vcpDamp, delivMult, _ := CalculateInteractionModifiers(1.34, -0.022, 311.65, 275.0, 18.0)
	if vcpDamp >= 0.80 {
		t.Errorf("Expected VCP dampener < 0.80 for CUPID, got %.3f", vcpDamp)
	}
	if delivMult >= 1.0 {
		t.Errorf("Expected negative delivery penalty for CUPID, got %.3f", delivMult)
	}
	if modCupid >= 0.75 {
		t.Errorf("Expected total modifier <= 0.75 for CUPID, got %.3f", modCupid)
	}

	// Case 2: QUESS (Tight base + high institutional delivery accumulation)
	// VCP = 0.73, DelivDelta = +0.111, Px = 277.0, SMA20 = 270.0, ATR10 = 10.0
	modQuess, vcpQuess, delivQuess, _ := CalculateInteractionModifiers(0.73, 0.111, 277.0, 270.0, 10.0)
	if vcpQuess != 1.0 {
		t.Errorf("Expected neutral VCP modifier 1.0x for QUESS, got %.3f", vcpQuess)
	}
	if delivQuess < 1.15 {
		t.Errorf("Expected delivery boost >= 1.15x for QUESS, got %.3f", delivQuess)
	}
	if modQuess < 1.15 {
		t.Errorf("Expected total boost >= 1.15x for QUESS, got %.3f", modQuess)
	}

	// Case 3: ATLANTAELE (Post-breakout extended setup > 2.0 ATR away from 20-SMA)
	// Px = 1882.90, SMA20 = 1650.0, ATR10 = 70.0 (distATR = 3.32)
	_, _, _, extAtlanta := CalculateInteractionModifiers(1.05, -0.011, 1882.90, 1650.0, 70.0)
	if extAtlanta >= 0.80 {
		t.Errorf("Expected extension dampener < 0.80 for ATLANTAELE, got %.3f", extAtlanta)
	}
}

func TestCalculatePivotProximityDampener(t *testing.T) {
	sma20 := 100.0
	atr10 := 5.0

	// Case 1: Tightly coiled at SMA20 (Close = 101.0, Z = +0.2) -> 1.15x
	if d := CalculatePivotProximityDampener(101.0, sma20, atr10); d != 1.15 {
		t.Errorf("Expected 1.15 for coiled base, got %.3f", d)
	}

	// Case 2: Fresh breakout thrust (Close = 105.0, Z = +1.0) -> ~1.075x
	if d := CalculatePivotProximityDampener(105.0, sma20, atr10); d < 1.05 || d > 1.10 {
		t.Errorf("Expected ~1.075 for early thrust, got %.3f", d)
	}

	// Case 3: Overextended breakout (Close = 117.5, Z = +3.5) -> 0.50x (floor)
	if d := CalculatePivotProximityDampener(117.5, sma20, atr10); d != 0.50 {
		t.Errorf("Expected 0.50 floor for extended surge, got %.3f", d)
	}

	// Case 4: Base breakdown (Close = 85.0, Z = -3.0) -> <= 0.70x
	if d := CalculatePivotProximityDampener(85.0, sma20, atr10); d > 0.70 {
		t.Errorf("Expected breakdown penalty <= 0.70, got %.3f", d)
	}
}

func TestInteractionDampeners_BreakdownCrashGuard(t *testing.T) {
	// Case AEROFLEX: Price was stretched, then crashed -10.15% into 20-SMA sweet spot (Z = 0.0) with DelivDelta = -0.132.
	// Memoryless D_pivot would give 1.15x, but breakdown crash guard must cap pivotDampener <= 1.0x.
	closePx := 100.0
	sma20 := 100.0
	atr10 := 5.0
	delivDelta := -0.132
	ret1d := -0.1015

	_, _, _, pivotDamp := CalculateInteractionModifiers(1.44, delivDelta, closePx, sma20, atr10, ret1d)
	if pivotDamp > 1.0 {
		t.Errorf("Expected pivot dampener capped at <= 1.0 during distribution crash, got %.3f", pivotDamp)
	}

	// Normal tight base coil with steady delivery: retains 1.15x bonus
	_, _, _, pivotCoil := CalculateInteractionModifiers(0.60, 0.02, closePx, sma20, atr10, 0.005)
	if pivotCoil != 1.15 {
		t.Errorf("Expected pivot dampener 1.15x for benign coil, got %.3f", pivotCoil)
	}
}

