package pithistory_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/raghavkgarg/mycase/pkg/pithistory"
)

func TestNoBannedNarrativeTokensInReportOutput(t *testing.T) {
	bannedTokens := []string{
		"demonstrates",
		"clean distribution",
	}

	// 1. Render Trajectory Shifts Section
	var buf bytes.Buffer
	report := &pithistory.TrajectoryShiftReport{
		AsOfDate:     "2026-11-20",
		PrevAsOfDate: "2026-11-19",
		TotalShifts:  1,
		Gainers: []pithistory.TrajectoryShiftItem{
			{Ticker: "NSE:MCX", Sector: "Financial Services", PrevScore: 9.15, CurrScore: 20.7, ScoreShift: +11.55, ShiftDriver: "PIVOT-OVEREXT-RESOLVED (Z +1.42)"},
		},
	}
	pithistory.RenderTrajectoryShiftsReport(&buf, report)
	output := buf.String()

	for _, token := range bannedTokens {
		if strings.Contains(strings.ToLower(output), token) {
			t.Errorf("BANNED NARRATIVE TOKEN in Trajectory Report output: found %q", token)
		}
	}

	// 2. Render Counterfactual Section B2
	buf.Reset()
	secReport := &pithistory.SectorDefenseReport{
		AsOfDate: "2026-11-20",
		Hurdle:   37.97,
		CounterfactualTop5: []pithistory.CounterfactualCandidate{
			{Rank: 1, Ticker: "NSE:SHRIPISTON", Sector: "Consumer Cyclical", RawScore: 36.5, EffectiveScore: 30.63, HypoWeight: 20.0},
		},
	}
	pithistory.RenderCounterfactualTop5B2(&buf, secReport, nil)
	outputB2 := buf.String()

	for _, token := range bannedTokens {
		if strings.Contains(strings.ToLower(outputB2), token) {
			t.Errorf("BANNED NARRATIVE TOKEN in Section B2 output: found %q", token)
		}
	}

	// 3. Render Rank IC Notes in Section D7
	buf.Reset()
	t21Surv := &pithistory.RankICSummary{
		DatesEvaluated: 36,
		MeanRho:        0.0912,
		PositiveHitPct: 75.0,
		TStatistic:     1.47,
	}
	pithistory.RenderRankICNotes(&buf, t21Surv, nil, 0.05, 0.06, 0.07)
	outputD7 := buf.String()

	for _, token := range bannedTokens {
		if strings.Contains(strings.ToLower(outputD7), token) {
			t.Errorf("BANNED NARRATIVE TOKEN in Section D7 output: found %q", token)
		}
	}
}
