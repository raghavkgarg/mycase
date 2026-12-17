package pithistory

import (
	"math"
	"testing"
)

func TestBuildCanonicalPortfolioState_FromPaperLedger_DiluteProForma(t *testing.T) {
	ledger := &PaperLedgerSummary{
		AsOfDate:            "2026-12-04",
		TotalEquity:         106900,
		InvestedMarketValue: 86046,
		CashBalance:         20854,
		OpenPositions: []PaperPosition{
			{
				Ticker:        "NSE:CUPID",
				Sector:        "Consumer Defensive",
				Status:        PaperStatusOpen,
				CurrPrice:     439.90,
				Shares:        58.32,
				DilutePending: true,
				EntryEffScore: 19.0,
				DaysHeld:      18,
			},
			{
				Ticker:           "NSE:GODREJAGRO",
				Sector:           "Consumer Defensive",
				Status:           PaperStatusOpenPending,
				AllocatedCapital: 10000,
				EntryEffScore:    30.8,
			},
			{
				Ticker:        "NSE:AEROFLEX",
				Sector:        "Industrials",
				Status:        PaperStatusOpen,
				CurrPrice:     505.50,
				Shares:        40.18,
				EntryEffScore: 45.5,
				DaysHeld:      3,
			},
		},
	}

	state := BuildCanonicalPortfolioState("2026-12-04", ledger, nil)
	if !state.FromPaperLedger {
		t.Fatal("expected FromPaperLedger=true")
	}
	if state.OpenCount != 2 || state.PendingCount != 1 || state.ActiveTotal != 3 {
		t.Fatalf("unexpected counts: open=%d pending=%d total=%d", state.OpenCount, state.PendingCount, state.ActiveTotal)
	}
	if math.Abs((state.TotalDeployedPct+state.FreeCashPct)-100.0) > 1e-6 {
		t.Fatalf("expected TotalDeployedPct + FreeCashPct == 100.0, got %.4f + %.4f", state.TotalDeployedPct, state.FreeCashPct)
	}

	// Verify pro-forma sector weight applies 50% trim to DilutePending CUPID (~24.0% -> ~12.0% + ~9.35% = ~21.35% <= 25.0%)
	cdExp := state.BySector["consumer defensive"]
	if cdExp.TotalCount != 2 {
		t.Fatalf("expected 2 holdings in Consumer Defensive, got %d", cdExp.TotalCount)
	}
	if cdExp.ProFormaWt >= 25.0 {
		t.Fatalf("expected pro-forma Consumer Defensive weight <= 25.0%% after 50%% dilute trim, got %.2f%%", cdExp.ProFormaWt)
	}

	sectorRep := &SectorDefenseReport{
		UnifiedSectors: []UnifiedSectorItem{
			{Sector: "Consumer Defensive", MaxAlloc: 3},
			{Sector: "Industrials", MaxAlloc: 3},
			{Sector: "Technology", MaxAlloc: 3},
		},
	}
	regimeRep := &RegimeSentryReport{
		Runs: []RegimeRunItem{
			{AsOfDate: "2026-12-03", SelectedCount: 1, EqWeight: 0.20, CashWeight: 0.80},
			{AsOfDate: "2026-12-04", SelectedCount: 4, EqWeight: 0.80, CashWeight: 0.20},
		},
	}
	execRep := &ExecutiveSummaryReport{AsOfDate: "2026-12-04"}

	ApplyCanonicalPortfolioState(state, execRep, sectorRep, regimeRep)

	if sectorRep.SelectedCount != 3 || sectorRep.CashPreservation {
		t.Fatalf("expected SectorDefenseReport SelectedCount=3, CashPreservation=false; got %d, %v", sectorRep.SelectedCount, sectorRep.CashPreservation)
	}
	if sectorRep.UnifiedSectors[0].CapState != "Within Limits" {
		t.Fatalf("expected Consumer Defensive Within Limits under pro-forma trim, got %s (wt=%.2f%%)",
			sectorRep.UnifiedSectors[0].CapState, sectorRep.UnifiedSectors[0].AllocatedWt)
	}
	if sectorRep.UnifiedSectors[2].Selected != 0 || sectorRep.UnifiedSectors[2].AllocatedWt != 0 {
		t.Fatalf("expected Technology 0/0.0%%, got %d/%.2f%%", sectorRep.UnifiedSectors[2].Selected, sectorRep.UnifiedSectors[2].AllocatedWt)
	}

	lastRegime := regimeRep.Runs[1]
	if lastRegime.SelectedCount != 3 {
		t.Fatalf("expected C5 latest row SelectedCount=3, got %d", lastRegime.SelectedCount)
	}
	if math.Abs((lastRegime.EqWeight+lastRegime.CashWeight)-1.0) > 1e-6 {
		t.Fatalf("expected C5 EqWeight + CashWeight == 1.0, got %.4f + %.4f", lastRegime.EqWeight, lastRegime.CashWeight)
	}
}

func TestBuildCanonicalPortfolioState_ExecReportFallback(t *testing.T) {
	execRep := &ExecutiveSummaryReport{
		AsOfDate:           "2026-12-04",
		ActiveHoldingCount: 1,
		CashPct:            80.0,
		ActiveHoldingItems: []ActiveHoldingItem{
			{Ticker: "NSE:AFFLE", Sector: "Communication Services", Weight: 0.20, Score: 39.7},
		},
	}

	state := BuildCanonicalPortfolioState("2026-12-04", nil, execRep)
	if state.FromPaperLedger {
		t.Fatal("expected FromPaperLedger=false in fallback")
	}
	if state.ActiveTotal != 1 || math.Abs(state.TotalDeployedPct-20.0) > 1e-6 || math.Abs(state.FreeCashPct-80.0) > 1e-6 {
		t.Fatalf("unexpected fallback state: active=%d deployed=%.1f%% cash=%.1f%%", state.ActiveTotal, state.TotalDeployedPct, state.FreeCashPct)
	}

	sectorRep := &SectorDefenseReport{
		UnifiedSectors: []UnifiedSectorItem{
			{Sector: "Communication Services", MaxAlloc: 3},
		},
	}
	ApplyCanonicalPortfolioState(state, execRep, sectorRep, nil)
	if sectorRep.UnifiedSectors[0].Selected != 1 || math.Abs(sectorRep.UnifiedSectors[0].AllocatedWt-20.0) > 1e-6 {
		t.Fatalf("expected fallback C4 Communication Services 1 / 20.0%%, got %d / %.1f%%",
			sectorRep.UnifiedSectors[0].Selected, sectorRep.UnifiedSectors[0].AllocatedWt)
	}
}

func TestReconcileSynthesisWithPortfolio(t *testing.T) {
	ledger := &PaperLedgerSummary{
		AsOfDate:            "2026-12-04",
		TotalEquity:         106900,
		InvestedMarketValue: 86046,
		CashBalance:         20854,
		OpenPositions: []PaperPosition{
			{
				Ticker:        "NSE:AEROFLEX",
				Sector:        "Industrials",
				Status:        PaperStatusOpen,
				CurrPrice:     505.50,
				Shares:        20.0,
				EntryEffScore: 45.1,
			},
			{
				Ticker:        "NSE:AFFLE",
				Sector:        "Communication Services",
				Status:        PaperStatusOpen,
				CurrPrice:     1615.10,
				Shares:        12.38,
				EntryEffScore: 39.7,
			},
			{
				Ticker:           "NSE:THELEELA",
				Sector:           "Consumer Cyclical",
				Status:           PaperStatusOpenPending,
				AllocatedCapital: 10000,
				EntryEffScore:    33.3,
			},
			{
				Ticker:           "NSE:GODREJAGRO",
				Sector:           "Consumer Defensive",
				Status:           PaperStatusOpenPending,
				AllocatedCapital: 10000,
				EntryEffScore:    30.8,
			},
		},
	}
	state := BuildCanonicalPortfolioState("2026-12-04", ledger, nil)
	facts := &SynthesisPayload{
		DeploymentStatus: "DEPLOYMENT_READY",
		TopCandidate: SynthesisTopCandidate{
			Ticker:         "NSE:AFFLE",
			DeploymentGate: 30.0,
		},
		NearestCandidate: SynthesisNearestCandidate{
			Ticker: "NSE:AEROFLEX",
		},
		EliminatedCandidates: []SynthesisEliminatedCandidate{
			{Ticker: "NSE:GODREJAGRO", Reason: "SCORE_ACCUMULATION_GATE", Trajectory: "A_STEADY"},
			{Ticker: "NSE:SAILIFE", Reason: "PEAD_GRADUATION_PARADOX_0_PCT_HIT", Trajectory: "A_STEADY"},
		},
	}

	lp := &LaunchpadRunwayReport{
		Candidates: []LaunchpadCandidate{
			{Ticker: "NSE:AEROFLEX", State: "BASE-STRONG", ST0: 30.1, EffectiveScore: 45.1, DeliveryDelta: 0.052, VCPRatio: 0.50},
			{Ticker: "NSE:KMEW", State: "BASE-STRONG", ST0: 38.2, EffectiveScore: 39.2, DeliveryDelta: -0.004, VCPRatio: 0.65},
		},
	}
	ReconcileSynthesisWithPortfolio(facts, state, lp)

	if facts.TopCandidate.Ticker != "NSE:THELEELA" {
		t.Fatalf("expected held NSE:AFFLE replaced by top pending NSE:THELEELA, got %s", facts.TopCandidate.Ticker)
	}
	if facts.NearestCandidate.Ticker != "NSE:KMEW" {
		t.Fatalf("expected held NSE:AEROFLEX skipped in NearestCandidate in favor of NSE:KMEW, got %s", facts.NearestCandidate.Ticker)
	}
	if len(facts.EliminatedCandidates) != 1 || facts.EliminatedCandidates[0].Ticker != "NSE:SAILIFE" {
		t.Fatalf("expected NSE:GODREJAGRO removed from EliminatedCandidates, got %+v", facts.EliminatedCandidates)
	}
}

func TestBuildCanonicalPortfolioState_CurrEffScoreNotOverwrittenByStaleAction(t *testing.T) {
	ledger := &PaperLedgerSummary{
		AsOfDate:    "2026-12-08",
		TotalEquity: 200000,
		OpenPositions: []PaperPosition{
			{
				Ticker:        "NSE:KMEW",
				Sector:        "Industrials",
				Status:        PaperStatusOpen,
				CurrPrice:     724.10,
				Shares:        13.81,
				EntryEffScore: 38.8,
				CurrEffScore:  36.8,
				DaysHeld:      1,
			},
		},
		TodayActions: []PaperActionItem{
			{
				Ticker:   "NSE:KMEW",
				Action:   "BUY_FILL",
				EffScore: 38.8,
			},
		},
	}

	state := BuildCanonicalPortfolioState("2026-12-08", ledger, nil)
	h, ok := state.ByTicker["NSE:KMEW"]
	if !ok {
		t.Fatal("expected NSE:KMEW in canonical state")
	}
	if math.Abs(h.EffScore-36.8) > 1e-6 {
		t.Fatalf("expected CurrEffScore 36.8 to take precedence over TodayActions, got %.1f", h.EffScore)
	}
}

func TestReconcileSynthesisWithPortfolio_SectorCapAndExitPending(t *testing.T) {
	ledger := &PaperLedgerSummary{
		AsOfDate:            "2026-12-16",
		TotalEquity:         207335,
		InvestedMarketValue: 128999,
		CashBalance:         78336,
		OpenPositions: []PaperPosition{
			// 3 OPEN in Industrials -> sector capped (3/3)
			{Ticker: "NSE:KMEW", Sector: "Industrials", Status: PaperStatusOpen, CurrPrice: 688.20, Shares: 13.8, EntryEffScore: 44.9},
			{Ticker: "NSE:APOLLO", Sector: "Industrials", Status: PaperStatusOpen, CurrPrice: 416.65, Shares: 22.0, EntryEffScore: 30.8},
			{Ticker: "NSE:UNIMECH", Sector: "Industrials", Status: PaperStatusOpen, CurrPrice: 1792.60, Shares: 5.5, EntryEffScore: 29.1},
			// 2 OPEN + 1 EXIT_PENDING in Consumer Defensive -> NOT sector capped (2/3)
			{Ticker: "NSE:HONASA", Sector: "Consumer Defensive", Status: PaperStatusOpen, CurrPrice: 527.85, Shares: 18.9, EntryEffScore: 37.1},
			{Ticker: "NSE:UNITDSPR", Sector: "Consumer Defensive", Status: PaperStatusOpen, CurrPrice: 1420.00, Shares: 7.0, EntryEffScore: 30.1},
			{Ticker: "NSE:GODREJAGRO", Sector: "Consumer Defensive", Status: PaperStatusExitPending, CurrPrice: 559.50, Shares: 17.3, EntryEffScore: 36.2},
			// 1 OPEN_PENDING in Healthcare
			{Ticker: "NSE:YATHARTH", Sector: "Healthcare", Status: PaperStatusOpenPending, AllocatedCapital: 10000, EntryEffScore: 30.3},
		},
	}

	state := BuildCanonicalPortfolioState("2026-12-16", ledger, nil)
	if !state.IsSectorCapped("Industrials") {
		t.Fatalf("expected Industrials (3 OPEN) to be sector-capped")
	}
	if state.IsSectorCapped("Consumer Defensive") {
		t.Fatalf("expected Consumer Defensive (2 OPEN + 1 EXIT_PENDING) NOT to be sector-capped; active=%d", state.SectorActiveCount("Consumer Defensive"))
	}

	facts := &SynthesisPayload{
		DeploymentStatus: "DEPLOYMENT_READY",
		TopCandidate: SynthesisTopCandidate{
			Ticker:         "NSE:SHREEJISPG",
			DeploymentGate: 30.0,
		},
		NearestCandidate: SynthesisNearestCandidate{
			Ticker: "NSE:SHREEJISPG",
		},
		CleanT21Queue: []CleanQueueEntry{
			{Ticker: "NSE:SHREEJISPG", Grade: "C", Score: 52.9, EffectiveMult: 0.50},
			{Ticker: "NSE:YATHARTH", Grade: "C", Score: 30.3, EffectiveMult: 0.50},
			{Ticker: "NSE:DABUR", Grade: "C", Score: 31.0, EffectiveMult: 0.50},
		},
	}
	lp := &LaunchpadRunwayReport{
		Candidates: []LaunchpadCandidate{
			{Ticker: "NSE:SHREEJISPG", Sector: "Industrials", State: "BASE-STRONG", ST0: 35.8, EffectiveScore: 52.9, VCPRatio: 0.67},
			{Ticker: "NSE:YATHARTH", Sector: "Healthcare", State: "BASE-STRONG", ST0: 32.0, EffectiveScore: 30.3, VCPRatio: 0.58},
			{Ticker: "NSE:DABUR", Sector: "Consumer Defensive", State: "BASE-STRONG", ST0: 31.0, EffectiveScore: 31.0, VCPRatio: 0.55},
		},
	}

	ReconcileSynthesisWithPortfolio(facts, state, lp)

	if facts.TopCandidate.Ticker != "NSE:YATHARTH" {
		t.Fatalf("expected sector-capped NSE:SHREEJISPG replaced by NSE:YATHARTH, got %s", facts.TopCandidate.Ticker)
	}
	if facts.NearestCandidate.Ticker != "NSE:YATHARTH" {
		t.Fatalf("expected NearestCandidate pivoted to NSE:YATHARTH, got %s", facts.NearestCandidate.Ticker)
	}
	if len(facts.CleanT21Queue) != 2 {
		t.Fatalf("expected 2 entries in CleanT21Queue (NSE:YATHARTH + NSE:DABUR), got %+v", facts.CleanT21Queue)
	}
	for _, q := range facts.CleanT21Queue {
		if q.Ticker == "NSE:SHREEJISPG" {
			t.Fatalf("expected sector-capped NSE:SHREEJISPG excluded from CleanT21Queue")
		}
	}
	if facts.CleanT21Queue[0].Ticker != "NSE:YATHARTH" || facts.CleanT21Queue[1].Ticker != "NSE:DABUR" {
		t.Fatalf("unexpected CleanT21Queue order/contents: %+v", facts.CleanT21Queue)
	}
}
