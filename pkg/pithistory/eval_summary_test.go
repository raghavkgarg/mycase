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
	if !strings.Contains(out, "R_eff : 0.5500") || !strings.Contains(out, "Hurdle : 54.5 pts") {
		t.Errorf("missing macro metrics in rendered output")
	}
	if !strings.Contains(out, "1 grad: TECHM") {
		t.Errorf("missing recent graduate in rendered output")
	}
	if !strings.Contains(out, "MONITOR RUNWAY") {
		t.Errorf("missing core decision in rendered output")
	}
}

func visibleRuneCount(s string) int {
	return utf8.RuneCountInString(s)
}

