package pithistory

import (
	"bytes"
	"strings"
	"testing"
)

func TestRenderDataHealthSectionD1_BlastRadiusAndBadges(t *testing.T) {
	t.Run("clean survivors render green zero-tolerance", func(t *testing.T) {
		rep := &DataHealthReport{
			AsOfDate:            "2026-12-23",
			TotalCandidates:     750,
			SurvivorCount:       121,
			ActiveBookCount:     12,
			SurvNullLeakCount:   0,
			MissingDSORevCount:  91,
			CarriedForwardCount: 0,
			SurvivorDriftStatus: "🟢 Survivor shift -2 (-1.6%: 123 -> 121)",
		}
		latest := &RunSummaryRow{AsOfDate: "2026-12-23", TotalConstituents: 750}
		prev := &RunSummaryRow{AsOfDate: "2026-12-22", TotalConstituents: 750}
		var buf bytes.Buffer
		RenderDataHealthSectionD1(&buf, rep, latest, prev, "niftytotalmarket", 1798039000, 1798039000)
		out := buf.String()

		for _, want := range []string{
			"[D1.1 BLAST-RADIUS & FAIL-OPEN LEAK SENTRY",
			"[D1.2 TEMPORAL RECENCY, ENTROPY & LAYER-2 DRIFT SENTRY]",
			"[D1.3 PROVENANCE, UNIVERSE COVERAGE & MANUAL AUDIT]",
			"0/121 surv 🟢",
			"🟢 Survivor shift -2",
			"Sync Window: 0d",
		} {
			if !strings.Contains(out, want) {
				t.Errorf("missing %q in D1 output:\n%s", want, out)
			}
		}
	})

	t.Run("null leak, DSO bypass, HELD tag, FinServ separation, and L2 drift", func(t *testing.T) {
		rep := &DataHealthReport{
			AsOfDate:              "2026-12-23",
			TotalCandidates:       750,
			SurvivorCount:         121,
			ActiveBookCount:       12,
			SurvNullLeakCount:     1,
			SurvNullLeakDetails:   []string{"BADCO(MCap,CFO)"},
			SurvDSOBypassTickers:  []string{"SHADOWFAX", "THELEELA [HELD]"},
			MissingDSORevCount:    91,
			SurvAnnOCFDivNonFin:   []string{"SKYGOLD", "TBOTEK", "OMNI"},
			SurvAnnOCFDivFinServ:  []string{"AXISBANK"},
			SurvivorDriftStatus:   "🟡 Survivor shift -27 (-18.2%: 148 -> 121)",
			SurvivorDriftDriver:   "DSO gate +20 elim",
			PairedCandidatesCount: 750,
			FrozenRSCount:         1,
			FrozenVCPCount:        1,
			FrozenRVOLCount:       1,
			FrozenDelivCount:      6,
		}
		latest := &RunSummaryRow{AsOfDate: "2026-12-23", TotalConstituents: 750}
		prev := &RunSummaryRow{AsOfDate: "2026-12-22", TotalConstituents: 750}
		var buf bytes.Buffer
		RenderDataHealthSectionD1(&buf, rep, latest, prev, "niftytotalmarket", 1798039000, 1798039000)
		out := buf.String()

		for _, want := range []string{
			"1/121 surv 🔴 CRITICAL — BADCO(MCap,CFO)",
			"2/121 surv 🟡 — DSO bypassed (<2yr Rev w/ >=2yr AR): SHADOWFAX, THELEELA [HELD]",
			"3 non-fin surv 🟡 — TTM OCF>0 w/ AnnOCF<0: SKYGOLD, TBOTEK, OMNI | 1 FinServ (expected): AXISBANK",
			"🟡 Survivor shift -27 (-18.2%: 148 -> 121) | Primary driver: DSO gate +20 elim",
		} {
			if !strings.Contains(out, want) {
				t.Errorf("missing %q in D1 output:\n%s", want, out)
			}
		}
	})
}

func TestClassifyGateBucket(t *testing.T) {
	cases := map[string]string{
		"DSO Deterioration severe limit exceeded (+25.4% > 20.0% threshold)": "DSO gate",
		"Low Capital Efficiency (ROCE < 12.0%)":                              "ROCE/ROE gate",
		"Below 200-Day SMA ratio floor (0.94 < 0.95)":                        "SMA-200 gate",
		"Far from 52-Week High (81.1% of 52W high < 85.0% floor)":            "52W-High gate",
		"Cash Flow Quality check failed":                                     "CF-QUALITY gate",
	}
	for reason, want := range cases {
		if got := classifyGateBucket(reason); got != want {
			t.Errorf("classifyGateBucket(%q) = %q, want %q", reason, got, want)
		}
	}
}
