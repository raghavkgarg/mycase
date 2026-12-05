package pithistory

import (
	"bytes"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestEvaluateDailyDecision(t *testing.T) {
	// Case 1: Hurdle cleared
	d1 := EvaluateDailyDecision(0.65, 2.5, 12.0, "NSE:LTTS (12d, Early Coil)", 0, "NSE:CUPID", 1, "NSE:CUPID @ 100.0%")
	if !strings.Contains(d1.ExecutionDirective, "MAINTAIN POSITION / DEPLOY") {
		t.Errorf("expected maintain/deploy directive when hurdleGap >= 0, got %s", d1.ExecutionDirective)
	}
	if !strings.Contains(d1.DataWarningNotice, "Optimal") {
		t.Errorf("expected optimal data warning, got %s", d1.DataWarningNotice)
	}

	// Case 1b: Fresh deployment today (selectedCount == 1, activeHoldingCount == 1)
	d1b := EvaluateDailyDecision(0.79, 1.7, 15.0, "", 0, "NSE:SHRIPISTON", 1, "NSE:SHRIPISTON @ 20.0%", 1)
	if !strings.Contains(d1b.ExecutionDirective, "Deploy NSE:SHRIPISTON @ 20.0%") {
		t.Errorf("expected fresh deployment directive 'Deploy NSE:SHRIPISTON @ 20.0%%', got %s", d1b.ExecutionDirective)
	}
	if !strings.Contains(d1b.PortfolioNote, "Deploy 1 position(s)") {
		t.Errorf("expected 'Deploy 1 position(s)' in note, got %s", d1b.PortfolioNote)
	}

	// Case 1c: Existing holding maintained (selectedCount == 0, activeHoldingCount == 1)
	d1c := EvaluateDailyDecision(0.79, 1.7, 15.0, "", 0, "NSE:SHRIPISTON", 1, "NSE:SHRIPISTON @ 20.0%", 0)
	if !strings.Contains(d1c.ExecutionDirective, "Hold NSE:SHRIPISTON @ 20.0%") {
		t.Errorf("expected maintain directive 'Hold NSE:SHRIPISTON @ 20.0%%', got %s", d1c.ExecutionDirective)
	}

	// Case 1d: Cash preservation when hurdle gap >= 0 but selectedCount == 0 and activeHoldingCount == 0
	d1d := EvaluateDailyDecision(0.79, 0.8, 15.0, "", 0, "NSE:SHRIPISTON", 0, "", 0)
	if !strings.Contains(d1d.ExecutionDirective, "100% CASH PRESERVATION") {
		t.Errorf("expected cash preservation directive when selCount == 0 and activeHoldingCount == 0, got %s", d1d.ExecutionDirective)
	}

	// Case 2: Severe Contraction (R < 0.30)
	d2 := EvaluateDailyDecision(0.25, -15.0, 8.5, "", 2, "NSE:TECHM", 0, "")
	if !strings.Contains(d2.ExecutionDirective, "100% CASH PRESERVATION") {
		t.Errorf("expected cash preservation directive when R < 0.30, got %s", d2.ExecutionDirective)
	}
	if !strings.Contains(d2.DataWarningNotice, "DATA WARNING: 2 price series stale") {
		t.Errorf("expected stale data warning notice, got %s", d2.DataWarningNotice)
	}
	if !strings.Contains(d2.MonitorNote, "Score compression wide") {
		t.Errorf("expected compression wide note, got %s", d2.MonitorNote)
	}

	// Case 3: Runway Monitoring (R >= 0.30 but hurdle gap < 0)
	d3 := EvaluateDailyDecision(0.55, -36.9, 9.1, "NSE:TIPSMUSIC (15d, Early Coil)", 0, "NSE:TECHM", 0, "")
	if !strings.Contains(d3.ExecutionDirective, "MONITOR RUNWAY") {
		t.Errorf("expected monitor runway directive, got %s", d3.ExecutionDirective)
	}
	if !strings.Contains(d3.WatchPriority, "Review PEAD coils") {
		t.Errorf("expected review PEAD coils in watch priority, got %s", d3.WatchPriority)
	}
}

func TestRenderExecutiveSummaryReport(t *testing.T) {
	report := &ExecutiveSummaryReport{
		AsOfDate:           "2026-11-09",
		REff:               0.5500,
		RegimeState:        "Expansion (Defensive)",
		HurdlePts:          54.5,
		RawVelocity:        0.0341,
		ReEntryHorizonText: "Base (~3 sessions)",
		TopCandidateText:   "NSE:TECHM (Score: 8.6, Gap: -36.9pt)",
		TopCandidateGap:    -36.9,
		ShadowModeText:     "Shadow Mode : ACTIVE (1 rescued: NSE:NAZARA via delivery_override | Live promotion armed)",
		ActiveHoldingCount: 0,
		ActiveHoldingsText: "0 holdings (100.0% Cash)",
		CashPct:            100.0,
		SectorCapsText:     "No active sector exposure (100% Cash preservation)",
		HysteresisText:     "0 buffer-guarded positions",
		Stage1Survivors:    126,
		TotalConstituents:  752,
		PassRate:           16.8,
		PrimaryBottleneck:  "Downtrend (< 200-SMA) (215 stocks, 34.3%)",
		P90Score:           19.1,
		P50Score:           7.9,
		P25Score:           4.8,
		P90P50Spread:       11.2,
		P90CompressionText: "P90 COMPRESSED (Sep high ~38 → now 19.1) — top candidates weaker in absolute terms",
		CompressionStatus:  "Sep high ~38 → now 19.1",
		NearMissCount:      11,
		PEADTrackingCount:  37,
		PEADGraduatedCount: 1,
		PEADInvalidCount:   3,
		PEADExpiredCount:   0,
		RecentGraduateText: "NSE:TECHM (15d tracked, graduated 11-06, VCP 0.76, Deliv +5.6% -> Stage-1 Runway)",
		ActionableCoils:    "NSE:TIPSMUSIC (15d, Early Coil), NSE:LTTS (13d, Early Coil), NSE:IGIL (12d, Early Coil)",
		NearMissROCEText:   "NSE:ENTERO (ROCE 11.1%, 0.9pt from hurdle), NSE:MEDPLUS (ROCE 11.4%)",
		FactorT21Text:      "T+21 IC : +0.0936 (t=2.00, 75.0% hit) INTACT  |  Lead: Pillar 4 Deliv Δ (+0.0729) > Pillar 2 VCP (+0.0680)",
		FactorT5T10Text:    "T+5/T+10: Noisy (t < 1.96) — short-horizon overtrading risk remains elevated",
		Decision: ActionDecision{
			ExecutionDirective: "👁 MONITOR RUNWAY — Awaiting hurdle clearance as velocity expands.",
			PortfolioNote:      "Maintain 100% cash / zero new allocations. Hurdle gap at -36.9pt (NSE:TECHM).",
			WatchPriority:      "Review PEAD coils (LTTS 13d, IGIL 12d) for graduation trigger before deployment.",
			DataWarningNotice:  "🟢 Optimal — All upstream price & delivery feeds synchronized.",
		},
	}

	var buf bytes.Buffer
	RenderExecutiveSummaryReport(&buf, report)
	out := buf.String()

	// Verify headers and box titles
	expectedTitles := []string{
		"0. EXECUTIVE SUMMARY & DAILY ACTION FEED",
		"MACRO REGIME & PORTFOLIO POSTURE",
		"STAGE-1 POOL HEALTH, SCORE COMPRESSION & FACTOR IC",
		"EMB LIFECYCLE CONVEYOR BELT & WORKFLOW MATRIX",
		"TODAY'S DIRECTIVE & SYSTEM HEALTH",
	}
	for _, title := range expectedTitles {
		if !strings.Contains(out, title) {
			t.Errorf("missing expected title: %q", title)
		}
	}

	// Verify alignment: Every box border and body line must be exactly 119 visible runes wide
	lines := strings.Split(out, "\n")
	for idx, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "┌") || strings.HasPrefix(trimmed, "│") || strings.HasPrefix(trimmed, "└") {
			rLen := visibleRuneLen(line)
			if rLen != 119 {
				t.Errorf("line %d has width %d (expected 119):\n%s", idx, rLen, line)
			}
		}
	}

	// Verify specific extracted contents
	if !strings.Contains(out, "R_eff : 0.5500") || !strings.Contains(out, "Hurdle : 54.50 pts") {
		t.Errorf("missing macro metrics in rendered output")
	}
	if !strings.Contains(out, "1 grad: TECHM") {
		t.Errorf("missing recent graduate in rendered output")
	}
	if !strings.Contains(out, "MONITOR RUNWAY") {
		t.Errorf("missing core decision in rendered output")
	}
}

func TestRenderExecutiveSummaryReport_ManualCheckBox(t *testing.T) {
	report := &ExecutiveSummaryReport{
		AsOfDate:           "2026-11-09",
		REff:               0.5800,
		RegimeState:        "Expansion (Defensive)",
		HurdlePts:          51.7,
		ActiveHoldingCount: 1,
		ActiveHoldingsText: "1 holding (NSE:CUPID @ 20.0%)",
		CashPct:            80.0,
		Stage1Survivors:    126,
		TotalConstituents:  752,
		PassRate:           16.8,
		Decision: ActionDecision{
			ExecutionDirective: "✅ MAINTAIN POSITION / DEPLOY — Hold NSE:CUPID @ 20.0%.",
			DataWarningNotice:  "🟢 Optimal — 751/752 active feeds synchronized (1 upstream drop, 0 phantom bars).",
			ManualCheckLines: []string{
				"⚠ [nse-split-1] Verify NSE demerger adjustment (resolve: mycase db checks --resolve nse-split-1)",
				"⚠ 1 unverified |1D|>40% spike(s) (NSE:FOO 2026-11-11 +50.0%) -> run 'mycase db audit-prices'",
			},
		},
	}

	var buf bytes.Buffer
	RenderExecutiveSummaryReport(&buf, report)
	out := buf.String()

	if !strings.Contains(out, "Manual Check   : ⚠ [nse-split-1]") {
		t.Errorf("expected Manual Check line in directive box, got:\n%s", out)
	}
	for idx, line := range strings.Split(out, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "┌") || strings.HasPrefix(trimmed, "│") || strings.HasPrefix(trimmed, "└") {
			if rLen := visibleRuneLen(line); rLen != 119 {
				t.Errorf("line %d has visible width %d (expected 119):\n%s", idx, rLen, line)
			}
		}
	}
}

func visibleRuneCount(s string) int {
	return utf8.RuneCountInString(s)
}

func TestRenderExecutiveSummaryReport_NoBoxTruncationOnLongFields(t *testing.T) {
	report := &ExecutiveSummaryReport{
		AsOfDate:           "2026-11-11",
		REff:               0.6100,
		RegimeState:        "Expansion (Defensive)",
		HurdlePts:          49.2,
		RawVelocity:        0.0541,
		ActiveHoldingCount: 0,
		CashPct:            100.0,
		Stage1Survivors:    129,
		TotalConstituents:  752,
		PassRate:           17.2,
		PrimaryBottleneck:  "Downtrend (< 200-Day SMA) (204 stocks, 27.1%)",
		P90Score:           20.1,
		P50Score:           7.4,
		P25Score:           4.7,
		P90P50Spread:       12.6,
		CompressionStatus:  "Aug ~39",
		FactorT21Text:      "T+21 IC : +0.0854 (t=1.83, 79.3% hit) UNCONFIRMED  |  Lead: Pillar 4 Deliv Δ (+0.0719) > Pillar 2 VCP (+0.0592)",
		FactorT5T10Text:    "T+5/T+10: Noisy (t < 1.96) — short-horizon overtrading risk remains elevated",
		TopInflows:         "GABRIEL (+6.8), ZYDUSLIFE (+5.6)",
		TopOutflows:        "CUPID (-41.0), TIMEX (-17.6)",
		LaunchpadAccum:     "6 BASE-ACCUM (GRANULES, PERSISTENT, TECHM, CYIENT, APLAPOLLO, HAL) on watch",
		Decision: ActionDecision{
			ExecutionDirective: "👁 MONITOR RUNWAY — Awaiting hurdle clearance as velocity expands.",
			DataWarningNotice:  "🟢 Optimal — 751/752 active feeds synchronized (1 upstream drop, 0 phantom bars).",
		},
	}

	var buf bytes.Buffer
	RenderExecutiveSummaryReport(&buf, report)
	out := buf.String()

	if !strings.Contains(out, "VCP (+0.0592)") {
		t.Errorf("expected full T+21 VCP IC without truncation, got:\n%s", out)
	}
	if !strings.Contains(out, "Gainer: GABRIEL (+6.8), ZYDUSLIFE (+5.6)") {
		t.Errorf("expected full Gainer cell without clipping, got:\n%s", out)
	}
	if !strings.Contains(out, "(CUPID -41.0, TIMEX -17.6) to catch") || strings.Contains(out, "to catch      ...") {
		t.Errorf("expected unclipped declinersCatch cell, got:\n%s", out)
	}
	if !strings.Contains(out, "6 BASE-ACCUM (GRANULES, PERSISTENT, +4) watch") {
		t.Errorf("expected clean compact BASE-ACCUM summary, got:\n%s", out)
	}
	for idx, line := range strings.Split(out, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "┌") || strings.HasPrefix(trimmed, "│") || strings.HasPrefix(trimmed, "└") {
			if rLen := visibleRuneLen(line); rLen != 119 {
				t.Errorf("line %d has visible width %d (expected 119):\n%s", idx, rLen, line)
			}
		}
	}
}

func TestRenderSectionA3_CashPreservation(t *testing.T) {
	report := &ExecutiveSummaryReport{
		AsOfDate:           "2026-11-20",
		REff:               0.7900,
		HurdlePts:          37.97,
		ActiveHoldingCount: 0,
		CashPct:            100.0,
		Stage1Survivors:    136,
		TotalConstituents:  750,
		PassRate:           18.1,
		LaunchpadStrong:    "1 BASE-STRONG: SHREEJISPG",
		PEADTrackingCount:  41,
		PEADGraduatedCount: 5,
		PEADInvalidCount:   2,
		RecentGraduateText: "NSE:BALRAMCHIN (12d tracked, graduated 11-03)",
	}

	var buf bytes.Buffer
	RenderSectionA3(&buf, report)
	out := buf.String()

	if !strings.Contains(out, "[Today's Capital] 100% Cash Preservation") {
		t.Errorf("expected 100%% Cash Preservation action rule, got:\n%s", out)
	}
	if strings.Contains(out, "SHREEJISPG") {
		t.Errorf("expected no leaked undeployed Launchpad ticker in A3 pulse when 100%% cash, got:\n%s", out)
	}
	if !strings.Contains(out, "Hurdle: 37.97pt | Active: 100.0% Cash") {
		t.Errorf("expected 'Hurdle: 37.97pt | Active: 100.0%%%% Cash' in pulse, got:\n%s", out)
	}
	if !strings.Contains(out, "41 tracking (5 grad: BALRAMCHIN") {
		t.Errorf("expected reconciled PEAD count '41 tracking (5 grad: BALRAMCHIN', got:\n%s", out)
	}
}

func TestRenderSectionA1_ActiveHoldingOwnScores(t *testing.T) {
	report := &ExecutiveSummaryReport{
		AsOfDate:           "2026-11-27",
		REff:               0.9100,
		RegimeState:        "Expansion (Aggressive)",
		HurdlePts:          32.97,
		RawVelocity:        0.0300,
		TopCandidateText:   "NSE:ACUTAAS (Raw: 35.5 / Eff: 32.3, Gap: QUALIFIED)",
		TopCandidateGap:    2.53,
		TopCandidateRaw:    35.5,
		TopCandidateEff:    32.3,
		ActiveHoldingCount: 1,
		ActiveHoldingsText: "1 holding(s) (NSE:THELEELA @ 20.0%)",
		ActiveHoldingItems: []ActiveHoldingItem{
			{Ticker: "NSE:THELEELA", Weight: 0.20, Sector: "Consumer Cyclical", Score: 31.2, RawScore: 44.9},
		},
		CashPct:        80.0,
		SectorCapsText: "Consumer Cyclical 20.0% (Cap: 25.0%, Headroom: 5.0%)",
		HysteresisText: "0 buffer-guarded positions",
	}

	var buf bytes.Buffer
	RenderSectionA1(&buf, report)
	out := buf.String()

	if !strings.Contains(out, "NSE:THELEELA @ 20.0%, Raw: 44.9 / Eff: 31.2, QUALIFIED") {
		t.Errorf("expected A1 to render THELEELA's own Raw 44.9 / Eff 31.2 scores, got:\n%s", out)
	}
	if strings.Contains(out, "35.5") || strings.Contains(out, "32.3") {
		t.Errorf("expected A1 NOT to leak ACUTAAS's 35.5 / 32.3 scores onto THELEELA, got:\n%s", out)
	}
	if !strings.Contains(out, "Cash : 80.0% [EOD]") {
		t.Errorf("expected A1 to label EOD Snapshot [EOD], got:\n%s", out)
	}
}

