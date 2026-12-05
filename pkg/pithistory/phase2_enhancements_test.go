package pithistory

import (
	"bytes"
	"math"
	"strings"
	"testing"

	"github.com/raghavkgarg/mycase/pkg/costs"
)

func TestENH22_FillsRoundingDPAndPortfolioTax(t *testing.T) {
	// 1. ADV-tiered V2 fallback slippage (50 bps base)
	pxHigh, tierHigh := ComputeV2FallbackFill(100.0, 6e8, true, DefaultSlippageConfig())
	if pxHigh != 100.25 || !strings.Contains(tierHigh, "25bps") {
		t.Fatalf("high ADV fill = %.2f (%s), want 100.25 (25bps)", pxHigh, tierHigh)
	}
	pxMid, tierMid := ComputeV2FallbackFill(100.0, 2e8, true, DefaultSlippageConfig())
	if pxMid != 100.50 || !strings.Contains(tierMid, "50bps") {
		t.Fatalf("mid ADV fill = %.2f (%s), want 100.50 (50bps)", pxMid, tierMid)
	}
	pxLow, tierLow := ComputeV2FallbackFill(100.0, 5e7, false, DefaultSlippageConfig())
	if pxLow != 99.25 || !strings.Contains(tierLow, "75bps") {
		t.Fatalf("low ADV sell fill = %.2f (%s), want 99.25 (75bps)", pxLow, tierLow)
	}

	// 2. Floor whole-share rounding (SHRIPISTON: 2 * 4216.50 = 8433; DIVISLAB: 12841 on 10k -> SKIP_MIN_LOT)
	sh, alloc, skip := FloorShareQuantity(10000.0, 4216.50, 5000.0)
	if sh != 2 || math.Abs(alloc-8433.0) > 1e-6 || skip {
		t.Fatalf("SHRIPISTON rounding = (%d, %.2f, skip=%v), want (2, 8433, false)", sh, alloc, skip)
	}
	sh2, _, skip2 := FloorShareQuantity(10000.0, 12841.0, 5000.0)
	if sh2 != 0 || !skip2 {
		t.Fatalf("DIVISLAB rounding = (%d, skip=%v), want (0, true)", sh2, skip2)
	}

	// 3. DP charge ₹18 per scrip per day (two sells of same scrip on 1 day = 1 charge)
	sold := make(map[string]bool)
	if d1 := ComputeSellDPCharge(sold, "NSE:SHRIPISTON", 18.0); d1 != 18.0 {
		t.Fatalf("first sell DP = %.2f, want 18.0", d1)
	}
	if d2 := ComputeSellDPCharge(sold, "NSE:SHRIPISTON", 18.0); d2 != 0.0 {
		t.Fatalf("second sell same day DP = %.2f, want 0.0", d2)
	}

	// 4. Portfolio-level equity STCG (20% + 4% cess = 20.8%) + separate LIQUIDCASE slab (30% + 4% cess = 31.2%)
	eqTax, lcTax, totTax := costs.ComputePortfolioNetTax(10000.0, 1000.0, costs.DefaultPortfolioTaxConfig())
	if math.Abs(eqTax-2080.0) > 1e-6 || math.Abs(lcTax-312.0) > 1e-6 || math.Abs(totTax-2392.0) > 1e-6 {
		t.Fatalf("tax = (%.2f, %.2f, %.2f), want (2080, 312, 2392)", eqTax, lcTax, totTax)
	}
	// Loss set-off: negative realized equity gain => 0 equity STCG
	eqTaxLoss, _, _ := costs.ComputePortfolioNetTax(-5000.0, 1000.0, costs.DefaultPortfolioTaxConfig())
	if eqTaxLoss != 0 {
		t.Fatalf("expected 0 equity STCG on net loss, got %.2f", eqTaxLoss)
	}

	// 5. Scorecard guard (n < 10 suppressed in both A6 and A7) & Ex-Top Attribution
	var buf bytes.Buffer
	sum := &PaperLedgerSummary{
		AsOfDate:       "2026-12-04",
		BaseCapital:    200000,
		TotalEquity:    205731,
		UnrealizedPnL:  5731,
		LiquidYieldINR: 800,
		ClosedTrades:   1,
		OpenPositions: []PaperPosition{
			{Ticker: "NSE:CUPID", Status: PaperStatusOpen, UnrealizedPnLINR: 5661},
			{Ticker: "NSE:AEROFLEX", Status: PaperStatusOpen, UnrealizedPnLINR: 70},
		},
	}
	RenderPaperLedgerSection(&buf, sum)
	RenderB2ProbeCounterfactual(&buf, sum)
	out := buf.String()
	if !strings.Contains(out, "[SUPPRESSED: closed n=1 < 10]") || !strings.Contains(out, "Ex-Top Attribution: Top (NSE:CUPID: +₹5,661)") {
		t.Fatalf("expected suppressed scorecard and ex-top attribution, got:\n%s", out)
	}
}

func TestENH21_TapeZFragilityMultAndReconciliation(t *testing.T) {
	// 1. Tape z-score < 20 obs => n/a
	if _, ok, lbl := ComputeTapeZScore([]float64{0.5, 0.6}, 1.0); ok || !strings.Contains(lbl, "n/a") {
		t.Fatalf("expected n/a for <20 obs, got ok=%v lbl=%q", ok, lbl)
	}
	// 2. Trailing 60 sessions mean ~0.50, std ~0.10, today 1.00 => z > 2.0 => MAXIMUM_SEVERITY_BETA_BOUNCE & 0.50x
	var hist []float64
	for i := 0; i < 60; i++ {
		if i%2 == 0 {
			hist = append(hist, 0.40)
		} else {
			hist = append(hist, 0.60)
		}
	}
	z, ok, lbl := ComputeTapeZScore(hist, 1.00)
	if !ok || z <= 2.0 || !strings.Contains(lbl, "MAXIMUM_SEVERITY_BETA_BOUNCE") {
		t.Fatalf("expected z>2.0 BETA_BOUNCE, got ok=%v z=%.2f lbl=%q", ok, z, lbl)
	}
	// 0.50x evaluated before 0.75x
	mult, _ := ComputeE8FragilityMult(1.00, z, ok)
	if mult != 0.50 {
		t.Fatalf("expected 0.50x when tape z > 2.0, got %.2f", mult)
	}

	// 3. Precedence: QUARANTINE > OVEREXT-DEFER > DEFICIT > ALLOC BUFFER
	p, sec := ReconcileDisqualReason([]string{"ALLOC BUFFER", "OVEREXT-DEFER", "QUARANTINE"})
	if p != "QUARANTINE" || len(sec) != 2 {
		t.Fatalf("reconcile = (%q, %v), want QUARANTINE + 2 secondary", p, sec)
	}
}

func TestENH33_GoldenFixture_EMB120526_AndSyntheticFixtures(t *testing.T) {
	// Golden fixture (EMB_120526_110340.txt, 2026-12-04):
	// 8 hurdle-clearers = 2 held (AEROFLEX, AFFLE) + THELEELA (queued) + 5 in §B0.1 (KMEW, SHREEJISPG, UNIMECH, SAILIFE, GODREJAGRO).
	candidates := []CleanQueueInput{
		{
			Ticker:             "NSE:THELEELA",
			RawScore:           32.8,
			Hurdle:             30.0,
			ValuationWithinPct: 95.0, // -49.0% MoS display-only (NOT filtered!)
			GradeInputs: GradeInputs{
				Ticker:                "NSE:THELEELA",
				SpotTier:              "BASE-ACCUM",
				TierNEff:              40,
				TierT21MedCIUpper:     -0.5, // weak tier base rate
				ScoreAccel5DPct:       45.0,
				ConsecINSessions:      1,
				RegimePolicySupported: false,
				REff:                  1.00,
				FullSlotAllocationINR: 20000.0,
				SectorRemainingCapINR: 10000.0, // SECTOR_SPLIT
				EntryPrice:            410.0,
			},
		},
		{Ticker: "NSE:KMEW", RawScore: 38.0, Hurdle: 30.0, OverextDefer: true},
		{Ticker: "NSE:SHREEJISPG", RawScore: 36.0, Hurdle: 30.0, OverextDefer: true},
		{Ticker: "NSE:UNIMECH", RawScore: 35.0, Hurdle: 30.0, OverextDefer: true},
		{Ticker: "NSE:SAILIFE", RawScore: 34.0, Hurdle: 30.0, OverextDefer: true},
		{
			Ticker:   "NSE:GODREJAGRO",
			RawScore: 45.2,
			Hurdle:   30.0,
			GradeInputs: GradeInputs{
				Ticker:                "NSE:GODREJAGRO",
				SpotTier:              "STEALTH",
				ScoreAccel5DPct:       95.0, // CHASE >= 90th
				RegimePolicySupported: false,
				REff:                  1.00,
			},
		},
	}

	queue, excluded := BuildCleanT21Queue(candidates)
	if len(queue) != 1 || queue[0].Ticker != "NSE:THELEELA" || queue[0].Grade != "C" || !queue[0].Shadow1xLogged {
		t.Fatalf("expected Clean Queue = [THELEELA (Grade C, Shadow1x)], got %+v", queue)
	}
	if len(excluded) != 1 || excluded[0].Ticker != "NSE:GODREJAGRO" || !strings.Contains(excluded[0].Reason, "CHASE") {
		t.Fatalf("expected GODREJAGRO excluded as CHASE, got %+v", excluded)
	}
	// Verify THELEELA SECTOR_SPLIT sizing: min(20000 * 0.50, 10000) = 10000
	leelaRes := EvaluateConvictionGrade(candidates[0].GradeInputs)
	if leelaRes.TargetAllocINR != 10000.0 {
		t.Fatalf("THELEELA TargetAllocINR = %.2f, want 10000.0", leelaRes.TargetAllocINR)
	}

	// Synthetic Fixtures:
	// 1. Grade A (1.00x)
	resA := EvaluateConvictionGrade(GradeInputs{
		Ticker: "SYN:GRADE_A", SpotTier: "ARMED-ACTIVE", TierNEff: 35,
		TierT21MedCILower: 1.5, TierT21MedCIUpper: 6.0, TierT21FDRQ: 0.04,
		ScoreAccel5DPct: 40.0, RegimePolicySupported: true, REff: 1.00,
		FullSlotAllocationINR: 20000.0, SectorRemainingCapINR: 20000.0, EntryPrice: 500.0,
	})
	if resA.Grade != "A" || resA.EffectiveMult != 1.00 || resA.Shadow1xLogged {
		t.Fatalf("synthetic A failed: %+v", resA)
	}

	// 2. Grade B (0.75x)
	resB := EvaluateConvictionGrade(GradeInputs{
		Ticker: "SYN:GRADE_B", SpotTier: "COIL-COMPRESS", TierNEff: 15,
		TierT21MedCILower: -0.2, TierT21MedCIUpper: 3.0, TierT21FDRQ: 0.15,
		ScoreAccel5DPct: 70.0, RegimePolicySupported: true, REff: 1.00,
		FullSlotAllocationINR: 20000.0, SectorRemainingCapINR: 20000.0, EntryPrice: 500.0,
	})
	if resB.Grade != "B" || resB.EffectiveMult != 0.75 || !resB.Shadow1xLogged {
		t.Fatalf("synthetic B failed: %+v", resB)
	}

	// 3. Avoid via flicker (< 2 IN)
	resFlicker := EvaluateConvictionGrade(GradeInputs{
		Ticker: "SYN:FLICKER", IsFlickerFlagged: true, ConsecINSessions: 1,
		FullSlotAllocationINR: 20000.0, SectorRemainingCapINR: 20000.0,
	})
	if resFlicker.Grade != "Avoid" || resFlicker.EffectiveMult != 0.0 || !resFlicker.Shadow1xLogged {
		t.Fatalf("synthetic flicker Avoid failed: %+v", resFlicker)
	}

	// 4. Day-1 non-flicker entrant (NOT blocked!)
	resDay1 := EvaluateConvictionGrade(GradeInputs{
		Ticker: "SYN:DAY1_CLEAN", IsFlickerFlagged: false, ConsecINSessions: 1,
		ScoreAccel5DPct: 50.0, RegimePolicySupported: false, REff: 1.00,
		FullSlotAllocationINR: 20000.0, SectorRemainingCapINR: 20000.0, EntryPrice: 500.0,
	})
	if resDay1.Grade == "Avoid" {
		t.Fatalf("Day-1 non-flicker entrant must NOT be blocked: %+v", resDay1)
	}

	// 5. SKIP_MIN_LOT
	resMinLot := EvaluateConvictionGrade(GradeInputs{
		Ticker: "SYN:DIVISLAB", RegimePolicySupported: false, REff: 1.00,
		FullSlotAllocationINR: 20000.0, SectorRemainingCapINR: 10000.0, EntryPrice: 12841.0,
	})
	if !resMinLot.SkipMinLot || resMinLot.Shares != 0 {
		t.Fatalf("synthetic SKIP_MIN_LOT failed: %+v", resMinLot)
	}
}
