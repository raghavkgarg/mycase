package pithistory

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"
)

func TestIsPivotOverextended(t *testing.T) {
	tests := []struct {
		name     string
		closePx  float64
		sma20    float64
		atr10    float64
		wantOver bool
	}{
		{"extended_above_1_5", 116.0, 100.0, 10.0, true},
		{"exact_boundary_1_5", 115.0, 100.0, 10.0, false},
		{"tight_below_1_5", 108.0, 100.0, 10.0, false},
		{"fail_open_zero_atr", 120.0, 100.0, 0.0, false},
		{"fail_open_neg_atr", 120.0, 100.0, -5.0, false},
		{"fail_open_zero_sma", 120.0, 0.0, 10.0, false},
		{"fail_open_zero_close", 0.0, 100.0, 10.0, false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, got := IsPivotOverextended(tc.closePx, tc.sma20, tc.atr10)
			if got != tc.wantOver {
				t.Errorf("IsPivotOverextended(%.1f, %.1f, %.1f) = %v, want %v",
					tc.closePx, tc.sma20, tc.atr10, got, tc.wantOver)
			}
		})
	}
}

func TestEvaluateEntryOverextensionAndQuarantineT0(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "test_hygiene.db")
	db, err := Open(dbPath)
	if err != nil {
		t.Fatalf("open test db: %v", err)
	}
	defer db.Close()

	if _, err := db.Conn().ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS prices (
			ticker VARCHAR, date DATE, open DOUBLE, high DOUBLE, low DOUBLE, close DOUBLE, volume BIGINT
		);
	`); err != nil {
		t.Fatalf("create prices table: %v", err)
	}

	// Insert 15 days of flat prices (100 -> 101 alternating) then a sharp spike to 120 on 2026-12-02 for KMEW.
	dates := []string{
		"2026-11-12", "2026-11-13", "2026-11-16", "2026-11-17", "2026-11-18",
		"2026-11-19", "2026-11-20", "2026-11-23", "2026-11-24", "2026-11-25",
		"2026-11-26", "2026-11-27", "2026-11-30", "2026-12-01", "2026-12-02",
	}
	for i, dt := range dates {
		px := 100.0
		if i%2 == 1 {
			px = 101.0
		}
		if dt == "2026-12-02" {
			px = 120.0
		}
		if _, err := db.Conn().ExecContext(ctx, `
			INSERT INTO prices (ticker, date, open, high, low, close, volume)
			VALUES ('NSE:KMEW', ?, ?, ?, ?, ?, 1000);
		`, dt, px, px, px, px); err != nil {
			t.Fatalf("insert price %s: %v", dt, err)
		}
	}

	// Single-bar ticker should fail open (atr10 == 0 / NULL).
	if _, err := db.Conn().ExecContext(ctx, `
		INSERT INTO prices (ticker, date, open, high, low, close, volume)
		VALUES ('NSE:NEWIPO', '2026-12-02', 100.0, 100.0, 100.0, 100.0, 1000);
	`); err != nil {
		t.Fatalf("insert NEWIPO: %v", err)
	}

	overMap := db.EvaluateEntryOverextension(ctx, "2026-12-02", []string{"NSE:KMEW", "NSE:NEWIPO"})
	if st, ok := overMap["NSE:KMEW"]; !ok || !st.Overextended || st.PivotZ <= MaxEntryPivotZ {
		t.Errorf("expected NSE:KMEW to be overextended (Z > 1.5), got %+v (ok=%v)", st, ok)
	}
	if st, ok := overMap["NSE:NEWIPO"]; ok && st.Overextended {
		t.Errorf("expected NSE:NEWIPO to fail open with insufficient bars, got %+v", st)
	}

	// Verify GetQuarantinedTickers (T-1) vs GetQuarantinedTickersAt (includeSpotT0=true).
	for _, dt := range []string{"2026-12-01", "2026-12-02"} {
		if _, err := db.Conn().ExecContext(ctx, `
			INSERT INTO pit_runs (as_of_date, index_name, method, regime_multiplier, total_constituents)
			VALUES (?, 'niftytotalmarket', 'earlymb', 0.97, 751);
		`, dt); err != nil {
			t.Fatalf("insert pit_run %s: %v", dt, err)
		}
	}
	// NSE:CRASH suffers institutional distribution flight (-9.0% <= -8.0%) on 2026-12-02.
	if _, err := db.Conn().ExecContext(ctx, `
		INSERT INTO pit_candidate_scores (as_of_date, index_name, method, ticker, passed_stage1, raw_score, vcp_ratio, delivery_delta)
		VALUES
			('2026-12-01', 'niftytotalmarket', 'earlymb', 'NSE:CRASH', true, 40.0, 0.90, 0.0),
			('2026-12-02', 'niftytotalmarket', 'earlymb', 'NSE:CRASH', true, 25.0, 0.90, -0.09);
	`); err != nil {
		t.Fatalf("insert candidate scores: %v", err)
	}

	tMinus1Q, err := db.GetQuarantinedTickers(ctx, "niftytotalmarket", "earlymb", "2026-12-02")
	if err != nil {
		t.Fatalf("GetQuarantinedTickers: %v", err)
	}
	if _, exists := tMinus1Q["NSE:CRASH"]; exists {
		t.Errorf("expected GetQuarantinedTickers (T-1) to exclude T0 collapse, got %v", tMinus1Q)
	}

	t0Q, err := db.GetQuarantinedTickersAt(ctx, "niftytotalmarket", "earlymb", "2026-12-02", true)
	if err != nil {
		t.Fatalf("GetQuarantinedTickersAt(true): %v", err)
	}
	if _, exists := t0Q["NSE:CRASH"]; !exists {
		t.Errorf("expected GetQuarantinedTickersAt(true) to include T0 collapse for NSE:CRASH, got %v", t0Q)
	}
}

func TestRenderCapitalDeploymentAudit_OverextDefer(t *testing.T) {
	execReport := &ExecutiveSummaryReport{
		TotalConstituents: 751,
		CashPct:           91.7,
		ActiveHoldingItems: []ActiveHoldingItem{
			{Ticker: "NSE:KMEW", Weight: 0.083, Score: 30.7, Overextended: true, PivotZ: 3.19, IsNewEntry: true},
			{Ticker: "NSE:AEROFLEX", Weight: 0.083, Score: 36.3},
		},
	}

	var buf bytes.Buffer
	RenderCapitalDeploymentAudit(&buf, execReport, nil, map[string]string{})
	out := buf.String()

	if !strings.Contains(out, "⏸ DEFERRED (OVEREXT)") || !strings.Contains(out, "OVEREXT-DEFER (Z +3.19 > +1.5)") {
		t.Errorf("expected full untrunacted OVEREXT-DEFER row for NSE:KMEW, got:\n%s", out)
	}
	if strings.Index(out, "NSE:AEROFLEX") > strings.Index(out, "NSE:KMEW") {
		t.Errorf("expected 🟢 APPROVED (NSE:AEROFLEX) sorted above ⏸ DEFERRED (NSE:KMEW), got:\n%s", out)
	}
	if !strings.Contains(out, "Deployed: 8.3% | Cash: 91.7%") {
		t.Errorf("expected deferred weight re-routed to Cash (91.7%%), got:\n%s", out)
	}
}

func TestRenderCapitalDeploymentAuditSynced_A6AndB1_1(t *testing.T) {
	execReport := &ExecutiveSummaryReport{
		TotalConstituents: 751,
	}
	paperLedger := &PaperLedgerSummary{
		TotalEquity:         100000,
		InvestedMarketValue: 40000,
		CashBalance:         60000,
		OpenPositions: []PaperPosition{
			{Ticker: "NSE:CUPID", Sector: "Consumer Defensive", Status: PaperStatusOpen, AllocatedCapital: 35000, UnrealizedPnLINR: 5000, UnrealizedRetPct: 14.29, DaysHeld: 10},
			{Ticker: "NSE:THELEELA", Sector: "Consumer Cyclical", Status: PaperStatusOpenPending, AllocatedCapital: 10000},
		},
		TodayActions: []PaperActionItem{
			{Ticker: "NSE:CUPID", EffScore: 19.0},
			{Ticker: "NSE:THELEELA", EffScore: 32.8, Reason: "BUY_SIGNAL + SECTOR_SPLIT (Consumer Cyclical 10%/10%)"},
		},
	}
	qualified := []QualifiedAuditCandidate{
		{Ticker: "NSE:KMEW", Sector: "Industrials", RawScore: 38.2, EffectiveScore: 39.2, RejectionReason: "OVEREXT-DEFER (Z +2.10 > +1.5)"},
		{Ticker: "NSE:SHADOWFAX", Sector: "Industrials", RawScore: 29.5, EffectiveScore: 30.7, RejectionReason: "Dual Gate Deficit: SPOT-DEFICIT (Spot Gap: -0.50 pt, Hurdle: 30.00)"},
	}

	var buf bytes.Buffer
	RenderCapitalDeploymentAuditSynced(&buf, execReport, nil, map[string]string{}, paperLedger, qualified)
	out := buf.String()

	b01Idx := strings.Index(out, "B0.1. QUALIFIED BUT NOT PICKED")
	if b01Idx < 0 {
		t.Fatalf("expected B0.1 section in output:\n%s", out)
	}
	topBox := out[:b01Idx]
	b01Sec := out[b01Idx:]

	if !strings.Contains(topBox, "--- B.0.0. CAPITAL DEPLOYMENT & RISK AUDIT") {
		t.Errorf("expected B.0.0 header in top section, got:\n%s", topBox)
	}
	if !strings.Contains(topBox, "Invested: 40.0% | Pending T+1: 10.0% | Free Cash: 50.0%") {
		t.Errorf("expected A6-synced header in top box, got:\n%s", topBox)
	}
	if !strings.Contains(topBox, "NSE:CUPID") || !strings.Contains(topBox, "NSE:THELEELA") {
		t.Errorf("expected A6 positions in top box, got:\n%s", topBox)
	}
	if strings.Contains(topBox, "NSE:KMEW") || strings.Contains(topBox, "NSE:SHADOWFAX") {
		t.Errorf("did not expect 0%% candidates in top box, got:\n%s", topBox)
	}
	if !strings.Contains(b01Sec, "NSE:KMEW") || !strings.Contains(b01Sec, "OVEREXT-DEFER (Z +2.10 > +1.5)") {
		t.Errorf("expected KMEW OVEREXT-DEFER in B0.1, got:\n%s", b01Sec)
	}
	if strings.Contains(b01Sec, "NSE:SHADOWFAX") {
		t.Errorf("did not expect SPOT-DEFICIT candidate (NSE:SHADOWFAX) in B0.1, got:\n%s", b01Sec)
	}
	if strings.Contains(topBox, "Execution Decision / Blo...") {
		t.Errorf("did not expect truncated Execution Decision header in top box, got:\n%s", topBox)
	}
}
