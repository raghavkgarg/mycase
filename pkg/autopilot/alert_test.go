package autopilot

import (
	"strings"
	"testing"

	"github.com/raghavkgarg/mycase/pkg/attribution"
	"github.com/raghavkgarg/mycase/pkg/config"
)

func TestFormatAlphaNudgeAlert(t *testing.T) {
	assessment := attribution.NudgeAssessment{
		Nudge:       true,
		Alpha:       -0.045,
		Threshold:   -0.02,
		TradingDays: 250,
	}
	a := FormatAlphaNudgeAlert("us_sp500", "US:SPY", assessment)

	if a.Level != "warn" {
		t.Errorf("Level = %q, want warn", a.Level)
	}
	if !strings.Contains(a.Body, "us_sp500") {
		t.Error("body should mention the portfolio")
	}
	if !strings.Contains(a.Body, "US:SPY") {
		t.Error("body should mention the benchmark")
	}
	if !strings.Contains(a.Body, "-4.50%") {
		t.Errorf("body should render the alpha figure, got:\n%s", a.Body)
	}
	if a.Title == "" {
		t.Error("expected a non-empty title")
	}
}

func TestSendAlphaNudgeAlerts_NoNudgeIsNoOp(t *testing.T) {
	// Nudge=false → returns nil without attempting delivery (no channels needed).
	assessment := attribution.NudgeAssessment{Nudge: false}
	err := SendAlphaNudgeAlerts("p", "US:SPY", assessment,
		config.ScheduleConfig{Notify: []string{"telegram"}}, config.AlertConfig{})
	if err != nil {
		t.Errorf("expected nil for a non-nudge assessment, got %v", err)
	}
}

func TestFormatProposalKiteAlerts(t *testing.T) {
	p := &Proposal{
		Entries: []StockChange{{Ticker: "INFY"}, {Ticker: "MISSING"}},
		Exits:   []StockChange{{Ticker: "BSE:TCS"}},
	}
	quotes := map[string]float64{
		"NSE:INFY": 1105.3,
		"BSE:TCS":  2510.0,
	}

	cmds := FormatProposalKiteAlerts(p, quotes)
	if len(cmds) != 2 {
		t.Fatalf("len(cmds) = %d, want 2: %v", len(cmds), cmds)
	}
	for _, c := range cmds {
		if strings.Contains(c, "--confirm") {
			t.Fatalf("dry-run command must never include --confirm: %s", c)
		}
	}
	if !strings.Contains(cmds[0], "--lhs NSE:INFY") || !strings.Contains(cmds[0], "--value 1105.3") {
		t.Fatalf("unexpected entry alert command: %s", cmds[0])
	}
	if !strings.Contains(cmds[1], "--lhs BSE:TCS") || !strings.Contains(cmds[1], "--value 2510") {
		t.Fatalf("unexpected exit alert command: %s", cmds[1])
	}
}

func TestFormatRegimeKiteAlert(t *testing.T) {
	cmd := FormatRegimeKiteAlert("NSE:NIFTY 50", ">", "NSE:NIFTY NEXT 50", "Regime flip")
	if strings.Contains(cmd, "--confirm") {
		t.Fatalf("dry-run command must never include --confirm: %s", cmd)
	}
	if !strings.Contains(cmd, "--lhs 'NSE:NIFTY 50'") || !strings.Contains(cmd, "--rhs 'NSE:NIFTY NEXT 50'") {
		t.Fatalf("unexpected regime alert command: %s", cmd)
	}
}
