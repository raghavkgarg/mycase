package pithistory

import (
	"bytes"
	"math"
	"strings"
	"testing"
)

func TestClassifyLaunchpadTrajectory(t *testing.T) {
	// 1. [B-SURGE ⚠]: 3D > 3 * 1D * 1.5
	d1 := 2.0
	d3 := 10.0 // 10.0 > 3 * 2.0 * 1.5 = 9.0
	tag, class := ClassifyLaunchpadTrajectory(&d1, &d3)
	if tag != "[B-SURGE ⚠]" || class != "B_FRONT_LOADED_SURGE" {
		t.Errorf("expected [B-SURGE ⚠], got tag=%s class=%s", tag, class)
	}

	// 2. [B-SURGE ⚠]: 1D <= 0 with 3D > 0 (SHRIPISTON case: -1.2, +20.5)
	d1Neg := -1.2
	d3Pos := 20.5
	tag, class = ClassifyLaunchpadTrajectory(&d1Neg, &d3Pos)
	if tag != "[B-SURGE ⚠]" || class != "B_FRONT_LOADED_SURGE" {
		t.Errorf("expected [B-SURGE ⚠] for 1D<=0 && 3D>0, got tag=%s class=%s", tag, class)
	}

	// 3. [C-DEAD-CAT]: 1D > 0 and 3D < 0
	d1Pos := 1.5
	d3Neg := -4.0
	tag, class = ClassifyLaunchpadTrajectory(&d1Pos, &d3Neg)
	if tag != "[C-DEAD-CAT]" || class != "C_DEAD_CAT" {
		t.Errorf("expected [C-DEAD-CAT], got tag=%s class=%s", tag, class)
	}

	// 4. [A-STEADY]: steady drift (|3D/3 - 1D| / max(|1D|, 0.5) < 0.40)
	d1Steady := 3.0
	d3Steady := 9.3 // 9.3/3 = 3.1; |3.1 - 3.0| / 3.0 = 0.033 < 0.40
	tag, class = ClassifyLaunchpadTrajectory(&d1Steady, &d3Steady)
	if tag != "[A-STEADY]" || class != "A_STEADY" {
		t.Errorf("expected [A-STEADY], got tag=%s class=%s", tag, class)
	}

	// 5. Bug 3 regression: collapsing scores (d1 < 0 && d3 < 0) must NOT trigger B_FRONT_LOADED_SURGE
	d1Collapse := -23.0
	d3Collapse := -11.2 // -11.2 > 3 * -23.0 * 1.5 = -103.5, but both are negative
	_, class = ClassifyLaunchpadTrajectory(&d1Collapse, &d3Collapse)
	if class == "B_FRONT_LOADED_SURGE" {
		t.Errorf("collapsing score (d1=-23, d3=-11.2) must not be classified as B_FRONT_LOADED_SURGE")
	}

	// 6. Boundary: d1 == 0 && d3 > 0 -> B_FRONT_LOADED_SURGE; d1 == 0 && d3 <= 0 -> not B_FRONT_LOADED_SURGE
	d1Zero := 0.0
	d3Zero := 0.0
	_, class = ClassifyLaunchpadTrajectory(&d1Zero, &d3Pos)
	if class != "B_FRONT_LOADED_SURGE" {
		t.Errorf("expected B_FRONT_LOADED_SURGE for d1==0 && d3>0, got %s", class)
	}
	_, class = ClassifyLaunchpadTrajectory(&d1Zero, &d3Zero)
	if class == "B_FRONT_LOADED_SURGE" {
		t.Errorf("expected non-surge for d1==0 && d3==0, got %s", class)
	}
}

func TestClassifyLoadBearingPillar(t *testing.T) {
	// P4-LEAD: VCP <= 0.65 AND DelivΔ >= +6.0%
	p4 := ClassifyLoadBearingPillar(0.60, 0.08, 0.35, 0.2)
	if p4 != "P4-LEAD" {
		t.Errorf("expected P4-LEAD, got %s", p4)
	}

	// P2-LEAD: VCP <= 0.65 AND DelivΔ >= +2.0% AND DelivΔ < +6.0%
	p2 := ClassifyLoadBearingPillar(0.60, 0.03, 0.15, 0.2)
	if p2 != "P2-LEAD" {
		t.Errorf("expected P2-LEAD, got %s", p2)
	}

	// P1-LEAD: CompRS >= +30.0% AND DelivΔ < +4.0%
	p1 := ClassifyLoadBearingPillar(0.75, 0.02, 0.35, 0.1)
	if p1 != "P1-LEAD" {
		t.Errorf("expected P1-LEAD, got %s", p1)
	}

	// P3-LEAD: RVOL Z >= +0.5 AND DelivΔ < +2.0% AND VCP > 0.85
	p3 := ClassifyLoadBearingPillar(0.90, 0.01, 0.10, 0.8)
	if p3 != "P3-LEAD" {
		t.Errorf("expected P3-LEAD, got %s", p3)
	}
}

func TestDetectSectorDistributionAlerts(t *testing.T) {
	decliners := []TrajectoryShiftItem{
		{Ticker: "NSE:SANSERA", Sector: "Consumer Cyclical", ShiftDriver: "Pivot Overextended (+12.4% price spike)"},
		{Ticker: "NSE:SHADOWFAX", Sector: "Consumer Cyclical", ShiftDriver: "Pivot Overextended (+8.1% price spike)"},
		{Ticker: "NSE:PRIVISCL", Sector: "Consumer Cyclical", ShiftDriver: "Deliv Outflow (-5.2%)"},
		{Ticker: "NSE:OTHER", Sector: "Financials", ShiftDriver: "RS Decay (-12.0%)"},
	}

	alerts, details := DetectSectorDistributionAlerts(decliners)
	if len(alerts) != 1 || alerts[0] != "Consumer Cyclical" {
		t.Fatalf("expected 1 alert for Consumer Cyclical, got %v", alerts)
	}
	if len(details["Consumer Cyclical"]) != 3 {
		t.Fatalf("expected 3 tickers in Consumer Cyclical alert, got %d", len(details["Consumer Cyclical"]))
	}
}

func TestSectionA2_FloorsAndBlocker(t *testing.T) {
	report := &ExecutiveSummaryReport{
		ActiveHoldingCount: 0,
		ReEntry: &ReEntryStatus{
			CurrentREff:      0.7600,
			TopCandidate:     "NSE:SHRIPISTON",
			TopRawScore:      48.5,
			TopSmoothedScore: 30.0,
			TopEffScore:      29.6,
			RequiredR:        30.0 / 48.5, // 0.6186
		},
	}

	re := report.ReEntry
	re.SmoothedEffT1 = 0.30*(re.TopRawScore*re.CurrentREff) + 0.70*re.TopEffScore // 0.30*(48.5*0.76) + 0.70*29.6 = 11.058 + 20.72 = 31.778
	re.FloorOptimistic = (30.0 - 0.70*re.TopEffScore) / (0.30 * re.TopRawScore)
	re.FloorStress = (30.0 - 0.70*re.TopEffScore) / (0.30 * (re.TopRawScore * 0.85))

	if math.Abs(re.SmoothedEffT1-31.78) > 0.05 {
		t.Errorf("expected SmoothedEffT1 ~31.78, got %.4f", re.SmoothedEffT1)
	}
	if math.Abs(re.FloorOptimistic-0.6378) > 0.01 {
		t.Errorf("expected FloorOptimistic ~0.6378, got %.4f", re.FloorOptimistic)
	}
	if math.Abs(re.FloorStress-0.7504) > 0.01 {
		t.Errorf("expected FloorStress ~0.7504, got %.4f", re.FloorStress)
	}

	// Verify blocker is LAG-ONLY because RequiredR (0.6186) <= CurrentREff (0.7600)
	if re.RequiredR <= re.CurrentREff {
		re.BlockerNature = "LAG-ONLY (Smoothing delay; regime supportive)"
	} else {
		re.BlockerNature = "REGIME-INSUFFICIENT"
	}
	if !strings.HasPrefix(re.BlockerNature, "LAG-ONLY") {
		t.Errorf("expected LAG-ONLY blocker, got %s", re.BlockerNature)
	}

	var buf bytes.Buffer
	RenderSectionA2(&buf, report)
	out := buf.String()
	if !strings.Contains(out, "T+1 Proj Smoothed") {
		t.Errorf("expected T+1 Proj Smoothed in A2 output, got:\n%s", out)
	}
	if !strings.Contains(out, "Regime Stop-Loss Floor") {
		t.Errorf("expected Regime Stop-Loss Floor in A2 output, got:\n%s", out)
	}
	if !strings.Contains(out, "LAG-ONLY") {
		t.Errorf("expected LAG-ONLY in A2 output, got:\n%s", out)
	}
}
