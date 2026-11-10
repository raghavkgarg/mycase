package pithistory

import (
	"bytes"
	"strings"
	"testing"
)

func ptr(v float64) *float64 {
	return &v
}

func TestIsCandidateQuarantined(t *testing.T) {
	tests := []struct {
		name        string
		delta1D     *float64
		delta3D     *float64
		vcpRatio    float64
		delivDelta  float64
		expectedQ   bool
		description string
	}{
		{
			name:        "clean_candidate",
			delta1D:     ptr(2.5),
			delta3D:     ptr(4.0),
			vcpRatio:    0.65,
			delivDelta:  0.05,
			expectedQ:   false,
			description: "Normal healthy candidate should not be quarantined",
		},
		{
			name:        "1d_collapse_unprotected",
			delta1D:     ptr(-4.5),
			delta3D:     ptr(0.0),
			vcpRatio:    0.85,
			delivDelta:  0.02,
			expectedQ:   true,
			description: "1D drop <= -4.0pt with loose base should be quarantined",
		},
		{
			name:        "tight_coil_guard_protects_1d_drop",
			delta1D:     ptr(-5.5),
			delta3D:     ptr(0.0),
			vcpRatio:    0.65,
			delivDelta:  0.04,
			expectedQ:   false,
			description: "Tight-Coil Guard (VCP <= 0.75, Deliv > 0, 1D drop > -10.0pt) protects moderate shakeout",
		},
		{
			name:        "extreme_1d_drop_bypasses_tight_coil",
			delta1D:     ptr(-11.0),
			delta3D:     ptr(-11.0),
			vcpRatio:    0.65,
			delivDelta:  0.04,
			expectedQ:   true,
			description: "Extreme 1D drop <= -10.0pt must be quarantined even if coil is tight",
		},
		{
			name:        "3d_bleed_unprotected",
			delta1D:     ptr(-1.0),
			delta3D:     ptr(-8.5),
			vcpRatio:    0.65,
			delivDelta:  0.03,
			expectedQ:   true,
			description: "3D score bleed <= -8.0pt should be quarantined without rebound",
		},
		{
			name:        "rebound_guard_protects_3d_bleed",
			delta1D:     ptr(3.5),
			delta3D:     ptr(-9.0),
			vcpRatio:    0.70,
			delivDelta:  0.02,
			expectedQ:   false,
			description: "Rebound Guard (1D >= +3.0pt, VCP <= 0.75, Deliv > 0) protects recovering candidate",
		},
		{
			name:        "heavy_delivery_outflow",
			delta1D:     ptr(1.0),
			delta3D:     ptr(2.0),
			vcpRatio:    0.50,
			delivDelta:  -0.085,
			expectedQ:   true,
			description: "Institutional delivery outflow <= -8.0% triggers quarantine regardless of score",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := IsCandidateQuarantined(tc.delta1D, tc.delta3D, tc.vcpRatio, tc.delivDelta)
			if got != tc.expectedQ {
				t.Errorf("%s: got %v, want %v (desc: %s)", tc.name, got, tc.expectedQ, tc.description)
			}
		})
	}
}

func TestClassifyLaunchpad(t *testing.T) {
	// 1. LAUNCHPAD-ARMED via Lane 1 (Standard: VCP <= 0.60, RS >= 20%, Deliv >= 6%)
	mArmed1 := LaunchpadMetrics{
		VCPRatio:      0.58,
		DeliveryDelta: 0.07,
		CompositeRS:   0.25,
		Delta1D:       ptr(4.5),
		ST0:           51.5,
		S1Passed:      true,
	}
	if got := ClassifyLaunchpad(mArmed1); got != StateLaunchpadArmed {
		t.Errorf("expected LAUNCHPAD-ARMED, got %s", got)
	}

	// 2. LAUNCHPAD-ARMED via Lane 2 (Compensatory: Deliv >= 10%, VCP <= 0.65, RS >= 12% - SMLMAH style)
	mArmed2 := LaunchpadMetrics{
		VCPRatio:      0.63,
		DeliveryDelta: 0.12,
		CompositeRS:   0.15,
		Delta1D:       ptr(1.5),
		ST0:           45.0,
		ST1:           ptr(43.0),
		ST2:           ptr(41.0),
		S1Passed:      true,
	}
	if got := ClassifyLaunchpad(mArmed2); got != StateLaunchpadArmed {
		t.Errorf("expected LAUNCHPAD-ARMED via rising score, got %s", got)
	}

	// 2b. Two-Tier Radar States
	mActive := mArmed1
	mActive.RegimeMultiplier = 0.55
	if got := ClassifyLaunchpad(mActive); got != StateLaunchpadArmedActive {
		t.Errorf("expected ARMED-ACTIVE, got %s", got)
	}

	mGuarded := mArmed1
	mGuarded.RegimeMultiplier = 0.20
	if got := ClassifyLaunchpad(mGuarded); got != StateLaunchpadArmedGuarded {
		t.Errorf("expected ARMED-GUARDED, got %s", got)
	}

	// 2c. Ghost Velocity Rejection: S1 not passed
	mGhost := LaunchpadMetrics{
		VCPRatio:      0.55,
		DeliveryDelta: 0.08,
		CompositeRS:   0.25,
		Delta1D:       ptr(10.0),
		ST0:           50.0,
		S1Passed:      false,
	}
	if got := ClassifyLaunchpad(mGhost); got == StateLaunchpadArmed || got == StateLaunchpadArmedActive {
		t.Errorf("expected ghost velocity entrant to be rejected from Armed, got %s", got)
	}

	// 2d. Loose VCP Rejection: VCP 0.68 without heavy delivery
	mLoose := LaunchpadMetrics{
		VCPRatio:      0.68,
		DeliveryDelta: 0.07,
		CompositeRS:   0.15,
		Delta1D:       ptr(4.0),
		ST0:           45.0,
		S1Passed:      true,
	}
	if got := ClassifyLaunchpad(mLoose); got == StateLaunchpadArmed {
		t.Errorf("expected loose VCP 0.68 to be rejected from Armed, got %s", got)
	}

	// 3. COIL-COMPRESS
	mCoil := LaunchpadMetrics{
		VCPRatio:      0.42,
		DeliveryDelta: 0.03,
		Delta1D:       ptr(1.0),
	}
	if got := ClassifyLaunchpad(mCoil); got != StateCoilCompress {
		t.Errorf("expected COIL-COMPRESS, got %s", got)
	}

	// 4. STEALTH-HIGH vs STEALTH-LOW
	mStealthHigh := LaunchpadMetrics{
		VCPRatio:      0.75,
		DeliveryDelta: 0.09,
		Delta1D:       ptr(0.5),
		ScoreCV:       0.06,
	}
	if got := ClassifyLaunchpad(mStealthHigh); got != StateStealthHigh {
		t.Errorf("expected STEALTH-HIGH, got %s", got)
	}

	mStealthLow := LaunchpadMetrics{
		VCPRatio:      0.75,
		DeliveryDelta: 0.09,
		Delta1D:       ptr(0.5),
		ScoreCV:       0.12,
	}
	if got := ClassifyLaunchpad(mStealthLow); got != StateStealthLow {
		t.Errorf("expected STEALTH-LOW, got %s", got)
	}

	// 5. BASE-STRONG
	mBaseStrong := LaunchpadMetrics{
		VCPRatio:      0.78,
		DeliveryDelta: 0.02,
		CompositeRS:   0.35,
	}
	if got := ClassifyLaunchpad(mBaseStrong); got != StateBaseStrong {
		t.Errorf("expected BASE-STRONG, got %s", got)
	}

	// 6. MOM-LOOSE
	mMomLoose := LaunchpadMetrics{
		VCPRatio:      1.15,
		DeliveryDelta: 0.02,
		CompositeRS:   0.45,
	}
	if got := ClassifyLaunchpad(mMomLoose); got != StateMomLoose {
		t.Errorf("expected MOM-LOOSE, got %s", got)
	}

	// 7. VELOCITY-POP
	mVelPop := LaunchpadMetrics{
		VCPRatio:      0.90,
		DeliveryDelta: 0.01,
		Delta1D:       ptr(5.0),
	}
	if got := ClassifyLaunchpad(mVelPop); got != StateVelocityPop {
		t.Errorf("expected VELOCITY-POP, got %s", got)
	}

	// 8. BASE-ACCUM
	mBaseAccum := LaunchpadMetrics{
		VCPRatio:      0.80,
		DeliveryDelta: 0.01,
		CompositeRS:   0.15,
	}
	if got := ClassifyLaunchpad(mBaseAccum); got != StateBaseAccum {
		t.Errorf("expected BASE-ACCUM, got %s", got)
	}

	// 9. QUARANTINE override
	mQuarantine := LaunchpadMetrics{
		VCPRatio:      0.90,
		DeliveryDelta: -0.09,
		Delta1D:       ptr(5.0),
	}
	if got := ClassifyLaunchpad(mQuarantine); got != StateQuarantine {
		t.Errorf("expected QUARANTINE override, got %s", got)
	}
}

func TestSQLQuarantinePredicate(t *testing.T) {
	pred := SQLQuarantinePredicate("delta_1d", "delta_3d", "vcp_ratio", "delivery_delta")
	if !strings.Contains(pred, "delta_1d <= -4.0") {
		t.Errorf("missing delta_1d <= -4.0 in predicate: %s", pred)
	}
	if !strings.Contains(pred, "vcp_ratio <= 0.75 AND delivery_delta > 0") {
		t.Errorf("missing tight coil guard in predicate: %s", pred)
	}
	if !strings.Contains(pred, "delta_1d >= 3.0") {
		t.Errorf("missing rebound guard in predicate: %s", pred)
	}
	if !strings.Contains(pred, "delivery_delta <= -0.08") {
		t.Errorf("missing outflow guard in predicate: %s", pred)
	}

	notPred := SQLNotQuarantinedPredicate("d1", "d3", "vcp", "deliv")
	if !strings.HasPrefix(notPred, "NOT ") {
		t.Errorf("expected NOT prefix, got %s", notPred)
	}
}

func TestDefensiveSectorGuard(t *testing.T) {
	// Healthcare check
	if !IsDefensiveSector("Healthcare") || !IsDefensiveSector("Health Care") || !IsDefensiveSector("Pharma") {
		t.Errorf("expected Healthcare/Pharma to be identified as defensive")
	}
	if !IsDefensiveSector("Consumer Defensive") {
		t.Errorf("expected Consumer Defensive to be identified as defensive")
	}
	if IsDefensiveSector("Basic Materials") || IsDefensiveSector("Technology") || IsDefensiveSector("Industrials") {
		t.Errorf("cyclical/growth sectors should not be defensive")
	}

	// 1. Non-defensive stock arms with standard Lane 1 criteria: VCP <= 0.60, Deliv >= 0.06, RS >= 0.20
	mNonDef := LaunchpadMetrics{
		Sector:        "Basic Materials",
		VCPRatio:      0.58,
		DeliveryDelta: 0.065,
		CompositeRS:   0.22,
		Delta1D:       ptr(3.5),
		ST0:           45.0,
		S1Passed:      true,
	}
	if got := ClassifyLaunchpad(mNonDef); got != StateLaunchpadArmed {
		t.Errorf("expected Basic Materials to arm under standard criteria, got %s", got)
	}

	// 2. Healthcare stock with identical metrics FAILS defensive guard (needs Deliv >= 0.08 & RS >= 0.20)
	mDefensiveFail := LaunchpadMetrics{
		Sector:        "Healthcare",
		VCPRatio:      0.58,
		DeliveryDelta: 0.065,
		CompositeRS:   0.22,
		Delta1D:       ptr(3.5),
		ST0:           45.0,
		S1Passed:      true,
	}
	if got := ClassifyLaunchpad(mDefensiveFail); got == StateLaunchpadArmed {
		t.Errorf("expected Healthcare stock to fail defensive guard due to delivery < 0.08, but got %s", got)
	}

	// 3. Healthcare stock with confirmed high volume (Deliv >= 0.08) and RS >= 0.20 ARMS successfully
	mDefensivePass := LaunchpadMetrics{
		Sector:        "Healthcare",
		VCPRatio:      0.58,
		DeliveryDelta: 0.085,
		CompositeRS:   0.25,
		Delta1D:       ptr(3.5),
		ST0:           45.0,
		S1Passed:      true,
	}
	if got := ClassifyLaunchpad(mDefensivePass); got != StateLaunchpadArmed {
		t.Errorf("expected Healthcare stock to pass defensive guard with high volume/RS, got %s", got)
	}

	// 4. Compensatory Lane 2: Heavy delivery (Deliv >= 0.10) compensates for slightly wider VCP (0.63 <= 0.65) and RS (0.15 >= 0.12)
	mLane2 := LaunchpadMetrics{
		Sector:        "Consumer Cyclical",
		VCPRatio:      0.63,
		DeliveryDelta: 0.12,
		CompositeRS:   0.15,
		Delta1D:       ptr(4.0),
		ST0:           48.0,
		S1Passed:      true,
	}
	if got := ClassifyLaunchpad(mLane2); got != StateLaunchpadArmed {
		t.Errorf("expected Lane 2 compensatory setup to arm, got %s", got)
	}
}

func TestSQLQuarantineClause(t *testing.T) {
	clause := SQLQuarantineClause("d1", "d3", "vcp", "deliv")
	pred := SQLQuarantinePredicate("d1", "d3", "vcp", "deliv")
	if clause != pred {
		t.Errorf("SQLQuarantineClause must equal SQLQuarantinePredicate, got %q vs %q", clause, pred)
	}
}

func TestSQLLaunchpadClassificationCaseWithSector(t *testing.T) {
	sqlWithSec := SQLLaunchpadClassificationCaseWithSector("d1", "d3", "vcp", "deliv", "rs", "cv", "s0", "s1", "s2", "sec")
	if !strings.Contains(sqlWithSec, "health") || !strings.Contains(sqlWithSec, "0.08") || !strings.Contains(sqlWithSec, "0.20") {
		t.Errorf("expected defensive healthcare conditions in SQL case: %s", sqlWithSec)
	}

	sqlWithoutSec := SQLLaunchpadClassificationCase("d1", "d3", "vcp", "deliv", "rs", "cv", "s0", "s1", "s2")
	if !strings.Contains(sqlWithoutSec, "0.06") {
		t.Errorf("expected standard 0.06 deliv in default SQL case: %s", sqlWithoutSec)
	}
}

func TestRenderLaunchpadAlphaAuditReport(t *testing.T) {
	audit := &LaunchpadAlphaAuditReport{
		Rows: []LaunchpadAlphaAuditRow{
			{
				Tier:         "ARMED (1d)",
				TotalSamples: 15,
				N5D:          14,
				MedRet5D:     ptr(1.25),
				WinRate5D:    ptr(55.0),
				N10D:         10,
				MedRet10D:    ptr(2.50),
				WinRate10D:   ptr(60.0),
				N21D:         8,
				MedRet21D:    ptr(4.10),
				MedMFE10D:    ptr(5.20),
				MedMAE10D:    ptr(-1.80),
			},
			{
				Tier:         "QUARANTINE",
				TotalSamples: 800,
				N5D:          700,
				MedRet5D:     ptr(-1.20),
				WinRate5D:    ptr(35.0),
				N10D:         600,
				MedRet10D:    ptr(-2.40),
				WinRate10D:   ptr(32.0),
				N21D:         300,
				MedRet21D:    ptr(-4.80),
				MedMFE10D:    ptr(1.50),
				MedMAE10D:    ptr(-4.20),
			},
		},
	}

	var buf bytes.Buffer
	RenderLaunchpadAlphaAuditReport(&buf, audit)
	out := buf.String()

	if !strings.Contains(out, "7B. HISTORICAL LAUNCHPAD & TIER ALPHA AUDIT") {
		t.Errorf("missing Section 7B header in rendered output:\n%s", out)
	}
	if !strings.Contains(out, "ARMED (1d)") || !strings.Contains(out, "QUARANTINE") {
		t.Errorf("missing tiers in rendered output:\n%s", out)
	}
	if !strings.Contains(out, "+1.25%") || !strings.Contains(out, "+5.20%") {
		t.Errorf("missing formatted metrics in rendered output:\n%s", out)
	}
}

func TestRenderLaunchpadRunway_PEADGraduations(t *testing.T) {
	report := &LaunchpadRunwayReport{
		AsOfDate:             "2026-11-06",
		MacroMultiplier:      0.55,
		CurrentHurdle:        54.5,
		QuarantinedCount:     5,
		HighQuarantinedCount: 1,
		Candidates: []LaunchpadCandidate{
			{
				Ticker:              "NSE:TECHM",
				Sector:              "Technology",
				EffectiveScore:      6.1,
				HurdleGap:           -43.4,
				VCPRatio:            0.79,
				DeliveryDelta:       0.072,
				CompositeRS:         0.174,
				State:               StateBaseAccum,
				VelocityPattern:     "COILING",
				DiagnosticFootprint: "↑PEAD(10-16,+8.5%) Tight coil + steady intake",
			},
		},
		PEADGraduations: []LaunchpadPEADGraduation{
			{
				Ticker:         "NSE:TECHM",
				EntryDate:      "10-16",
				GapPct:         8.48,
				GraduatedScore: 11.2,
				DaysElapsed:    14,
				InStage1Pool:   true,
				DaysSinceGrad:  0,
			},
			{
				Ticker:         "NSE:SOMESTOCK",
				EntryDate:      "10-20",
				GapPct:         9.1,
				GraduatedScore: 8.4,
				DaysElapsed:    10,
				InStage1Pool:   false,
			},
			{
				Ticker:         "NSE:RECENT",
				EntryDate:      "10-15",
				GapPct:         12.0,
				GraduatedScore: 15.0,
				DaysElapsed:    15,
				InStage1Pool:   true,
				GraduatedDate:  "11-06",
				DaysSinceGrad:  1,
			},
		},
	}

	var buf bytes.Buffer
	RenderLaunchpadRunwayReport(&buf, report, nil)
	out := buf.String()

	if !strings.Contains(out, "↑PEAD(10-16,+8.5%) Tight coil + steady intake") {
		t.Errorf("expected candidate footprint to include PEAD annotation, got:\n%s", out)
	}
	if !strings.Contains(out, "↑ PEAD Graduations entering Stage-1 today: NSE:TECHM (entry 10-16, gap +8.5%, 14d digestion → graduated score 11.2)") {
		t.Errorf("expected Stage-1 qualified banner, got:\n%s", out)
	}
	if !strings.Contains(out, "↑ PEAD Graduated (not yet Stage-1 qualified): NSE:SOMESTOCK (entry 10-20, gap +9.1%, graduated score 8.4 — below current hurdle)") {
		t.Errorf("expected non-qualified banner, got:\n%s", out)
	}
	if !strings.Contains(out, "↑ Recent PEAD Graduate in Stage-1 runway (T+1d): NSE:RECENT (entry 10-15, gap +12.0%, graduated 11-06)") {
		t.Errorf("expected recent graduate runway banner, got:\n%s", out)
	}
}
