package pithistory_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/raghavkgarg/mycase/pkg/pithistory"
)

func TestNoHardcodedTickerFallbacksInSynthesis(t *testing.T) {
	ctx := context.Background()
	db, err := pithistory.Open(filepath.Join(t.TempDir(), "test_fallback.db"))
	if err != nil {
		t.Fatalf("failed to open test db: %v", err)
	}
	defer db.Close()

	latestRun := &pithistory.RunSummaryRow{AsOfDate: "2026-11-20"}
	prevRun := &pithistory.RunSummaryRow{AsOfDate: "2026-11-19"}
	runs := []pithistory.RunSummaryRow{*latestRun, *prevRun}

	opts := pithistory.AnalysisOptions{
		ReportTimestamp: "112026_235341",
		ReportPath:      "report/EMB_112026_235341.txt",
	}

	facts := db.BuildSynthesisFacts(
		ctx, "niftytotalmarket", "earlymb",
		latestRun, prevRun, runs,
		nil, nil, nil,
		nil, nil, nil,
		nil, nil, nil,
		nil, opts,
	)

	if facts == nil {
		t.Fatal("BuildSynthesisFacts returned nil")
	}

	bannedTickers := []string{"KPIL", "PERSISTENT", "ACUTAAS"}
	for _, ec := range facts.EliminatedCandidates {
		for _, b := range bannedTickers {
			if strings.Contains(ec.Ticker, b) {
				t.Errorf("Hardcoded fallback ticker %q leaked into EliminatedCandidates when no sector report was provided: found %s", b, ec.Ticker)
			}
		}
	}
}
